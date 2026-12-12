package chromecast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"
	pb "github.com/vishen/go-chromecast/cast/proto"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
)

// DefaultMediaReceiverAppID is the stock receiver that accepts a media URL.
const DefaultMediaReceiverAppID = "CC1AD845"

const (
	receiverID = "receiver-0"
	senderID   = "sender-0"

	namespaceConnection = "urn:x-cast:com.google.cast.tp.connection"
	namespaceReceiver   = "urn:x-cast:com.google.cast.receiver"
	namespaceMedia      = "urn:x-cast:com.google.cast.media"

	requestTimeout   = 4 * time.Second
	launchTimeout    = 6 * time.Second
	loadTimeout      = 10 * time.Second
	controlTimeout   = 4 * time.Second
	defaultPollEvery = 2 * time.Second
)

// ConnFactory builds the CASTV2 connection (the test seam).
type ConnFactory func() vcast.Conn

// Session is the Chromecast half of the UI M66 handoff. It implements the same
// start/snapshot/pause/resume/seek/stop contract as cast.Session.
type Session struct {
	mu  sync.Mutex
	cmd sync.Mutex

	state          string
	device         cast.Device
	conn           vcast.Conn
	factory        ConnFactory
	transportID    string
	mediaSessionID int
	positionMS     int64
	durationMS     int64
	transportName  string
	lastErrorCode  string
	lastMessage    string
	startedAt      time.Time
	lastUpdate     time.Time
	failures       int
	lastPoll       time.Time

	cancelRead     context.CancelFunc
	cancelPoll     context.CancelFunc
	pollDone       chan struct{}
	onEvent        func(cast.Event)
	now            func() time.Time
	pollEvery      time.Duration
	requestTimeout time.Duration
	loadTimeout    time.Duration
	loadSent       bool
	loadRejected   bool

	pending   map[int]chan *pb.CastMessage
	requestID int
}

// NewSession builds an idle Chromecast session. A nil factory uses the real
// TLS connection.
func NewSession(onEvent func(cast.Event), now func() time.Time, factory ConnFactory) *Session {
	if now == nil {
		now = time.Now
	}
	if factory == nil {
		factory = func() vcast.Conn { return vcast.NewConnection() }
	}
	return &Session{
		state:          cast.StateIdle,
		factory:        factory,
		onEvent:        onEvent,
		now:            now,
		pollEvery:      defaultPollEvery,
		requestTimeout: requestTimeout,
		loadTimeout:    loadTimeout,
		pending:        make(map[int]chan *pb.CastMessage),
	}
}

// SetTimeouts overrides the request and load budgets (tests).
func (s *Session) SetTimeouts(request, load time.Duration) {
	s.mu.Lock()
	if request > 0 {
		s.requestTimeout = request
	}
	if load > 0 {
		s.loadTimeout = load
	}
	s.mu.Unlock()
}

func (s *Session) reqTimeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requestTimeout
}

func (s *Session) loadBudget() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadTimeout
}

// SetPollInterval overrides the renderer poll cadence (tests).
func (s *Session) SetPollInterval(every time.Duration) {
	if every <= 0 {
		return
	}
	s.mu.Lock()
	s.pollEvery = every
	s.mu.Unlock()
}

// Snapshot returns a consistent copy of the session state.
func (s *Session) Snapshot() cast.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cast.Snapshot{
		State:      s.state,
		DeviceName: s.device.Name,
		DeviceUDN:  s.device.UDN,
		PositionMS: s.positionMS,
		DurationMS: s.durationMS,
		Transport:  s.transportName,
		ErrorCode:  s.lastErrorCode,
		Message:    s.lastMessage,
		StartedAt:  s.startedAt,
		LastUpdate: s.lastUpdate,
	}
}

// Active reports whether a session is live.
func (s *Session) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state != cast.StateIdle
}

// Start connects when needed and loads the track (compatibility path).
func (s *Session) Start(ctx context.Context, req cast.StartRequest) error {
	if !req.LocalPaused {
		return cast.NewError("local_playing", "Local playback must be paused before casting.")
	}
	if !s.Connected() {
		if err := s.Connect(ctx, req.Device); err != nil {
			return err
		}
	}
	return s.Load(ctx, req)
}

// Connect opens the receiver and leaves the session ready for a later LOAD.
// It is the "connect first" primitive behind the picker's device selection.
func (s *Session) Connect(ctx context.Context, device cast.Device) error {
	if ctx == nil {
		ctx = context.Background()
	}
	host, port, err := splitCastAddr(device.Addr)
	if err != nil {
		return cast.NewError("renderer_unreachable", "This device did not advertise a reachable address.")
	}
	s.mu.Lock()
	if s.conn != nil {
		s.mu.Unlock()
		return nil
	}
	if s.state != cast.StateIdle {
		s.mu.Unlock()
		return cast.NewError("already_casting", "Already casting to another device.")
	}
	s.device = device
	s.positionMS = 0
	s.durationMS = 0
	s.lastErrorCode = ""
	s.lastMessage = ""
	s.transportName = "IDLE"
	s.mediaSessionID = 0
	s.loadSent = false
	s.loadRejected = false
	s.failures = 0
	s.mu.Unlock()

	s.cmd.Lock()
	conn := s.factory()
	if conn == nil {
		s.cmd.Unlock()
		return cast.NewError("renderer_unreachable", "Could not open a connection to this device.")
	}
	if err := conn.Start(host, port); err != nil {
		s.cmd.Unlock()
		return cast.NewError("renderer_unreachable", "Could not reach this device.")
	}
	readCtx, cancelRead := context.WithCancel(context.Background())
	s.mu.Lock()
	s.conn = conn
	s.cancelRead = cancelRead
	s.mu.Unlock()
	go s.readLoop(readCtx, conn)

	if err := s.connectReceiver(ctx); err != nil {
		s.cmd.Unlock()
		_ = s.rollback()
		return err
	}
	s.cmd.Unlock()
	s.mu.Lock()
	s.startedAt = s.now()
	s.lastUpdate = s.now()
	s.mu.Unlock()
	return nil
}

// Load hands one track to the already connected receiver without reconnecting.
func (s *Session) Load(ctx context.Context, req cast.StartRequest) error {
	if !req.LocalPaused {
		return cast.NewError("local_playing", "Local playback must be paused before casting.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req.MediaURL = strings.TrimSpace(req.MediaURL)
	if req.MediaURL == "" || !strings.HasPrefix(strings.ToLower(req.MediaURL), "http://") {
		return cast.NewError("invalid_argument", "A valid media URL is required to cast.")
	}
	position := req.PositionMS
	if position < 0 {
		position = 0
	}
	if req.DurationMS > 0 && position > req.DurationMS {
		position = req.DurationMS
	}

	s.mu.Lock()
	if s.conn == nil {
		s.mu.Unlock()
		return cast.NewError("renderer_unreachable", "Not connected to a device.")
	}
	if s.state != cast.StateIdle {
		s.mu.Unlock()
		return cast.NewError("already_casting", "Already casting to another device.")
	}
	s.positionMS = position
	s.durationMS = req.DurationMS
	s.loadSent = false
	s.loadRejected = false
	s.failures = 0
	s.mu.Unlock()

	s.resetPoller()
	s.cmd.Lock()
	if err := s.ensureReceiver(ctx); err != nil {
		s.cmd.Unlock()
		return err
	}
	if err := s.load(ctx, req); err != nil {
		s.cmd.Unlock()
		if !s.rollback() {
			return cast.NewError("renderer_maybe_playing", "The TV may still be playing. Stop it on the device or wait for it to finish.")
		}
		return err
	}
	s.cmd.Unlock()

	s.mu.Lock()
	s.state = cast.StateActive
	s.transportName = "PLAYING"
	s.positionMS = position
	s.durationMS = req.DurationMS
	s.lastUpdate = s.now()
	s.lastPoll = s.now()
	device := s.device
	pollEvery := s.pollEvery
	done := make(chan struct{})
	s.pollDone = done
	pollCtx, cancelPoll := context.WithCancel(context.Background())
	s.cancelPoll = cancelPoll
	s.mu.Unlock()
	go s.pollLoop(pollCtx, pollEvery, done)
	s.emit(cast.Event{
		State:      cast.EventActive,
		DeviceName: device.Name,
		PositionMS: position,
		DurationMS: req.DurationMS,
		Transport:  "PLAYING",
	})
	return nil
}

// Connected reports a live CASTV2 connection (idle or playing).
func (s *Session) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// resetPoller stops a previous poll loop and waits briefly for it before a new
// LOAD starts a fresh one.
func (s *Session) resetPoller() {
	s.mu.Lock()
	cancel := s.cancelPoll
	done := s.pollDone
	s.cancelPoll = nil
	s.pollDone = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// connectReceiver connects to the receiver, launches the Default Media Receiver
// when needed and connects to its transport.
func (s *Session) connectReceiver(ctx context.Context) error {
	if err := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, receiverID, namespaceConnection); err != nil {
		return cast.NewError("renderer_unreachable", "Could not connect to this device.")
	}
	status, err := s.getReceiverStatus(ctx)
	if err != nil {
		return cast.NewError("renderer_unreachable", "This device did not answer the status request.")
	}
	app := findDefaultReceiver(status)
	if app == nil {
		if err := s.send(&vcast.LaunchRequest{
			PayloadHeader: vcast.LaunchHeader,
			AppId:         DefaultMediaReceiverAppID,
		}, receiverID, namespaceReceiver); err != nil {
			return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
		}
		deadline := s.now().Add(launchTimeout)
		for app == nil && s.now().Before(deadline) {
			select {
			case <-ctx.Done():
				return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
			case <-time.After(300 * time.Millisecond):
			}
			next, err := s.getReceiverStatus(ctx)
			if err == nil {
				status = next
				app = findDefaultReceiver(status)
			}
		}
	}
	if app == nil || strings.TrimSpace(app.TransportId) == "" {
		return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
	}
	s.mu.Lock()
	s.transportID = app.TransportId
	s.mu.Unlock()
	if err := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, app.TransportId, namespaceConnection); err != nil {
		return cast.NewError("renderer_unreachable", "Could not connect to the media receiver.")
	}
	return nil
}

// ensureReceiver verifies that the Default Media Receiver is still running and
// relaunches it when it closed while the target sat idle (common on TVs after a
// period with no media). It also reconnects the transport when its id changed.
func (s *Session) ensureReceiver(ctx context.Context) error {
	status, err := s.getReceiverStatus(ctx)
	if err != nil {
		return cast.NewError("renderer_unreachable", "This device did not answer the status request.")
	}
	app := findDefaultReceiver(status)
	transport := s.transport()
	if app == nil {
		if err := s.connectReceiver(ctx); err != nil {
			return err
		}
		return nil
	}
	if app.TransportId == transport {
		return nil
	}
	s.mu.Lock()
	s.transportID = app.TransportId
	s.mu.Unlock()
	if err := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, app.TransportId, namespaceConnection); err != nil {
		return cast.NewError("renderer_unreachable", "Could not connect to the media receiver.")
	}
	return nil
}

// load sends LOAD and waits for the receiver to reach PLAYING.
func (s *Session) load(ctx context.Context, req cast.StartRequest) error {
	contentType := strings.TrimSpace(req.Track.MimeType)
	if contentType == "" {
		contentType = "audio/mpeg"
	}
	metadata := vcast.MediaMetadata{
		MetadataType: 3, // MusicTrack
		Title:        strings.TrimSpace(req.Track.Title),
		Artist:       strings.TrimSpace(req.Track.Artist),
		Subtitle:     strings.TrimSpace(req.Track.Album),
	}
	s.mu.Lock()
	s.loadSent = true
	s.mu.Unlock()
	load := &vcast.LoadMediaCommand{
		PayloadHeader: vcast.LoadHeader,
		CurrentTime:   int(req.PositionMS / 1000),
		Autoplay:      true,
		Media: vcast.MediaItem{
			ContentId:   req.MediaURL,
			ContentType: contentType,
			StreamType:  "BUFFERED",
			Metadata:    metadata,
		},
	}
	lastErr := error(nil)
	for attempt := 0; attempt < 2; attempt++ {
		loadCtx, cancel := context.WithTimeout(ctx, s.loadBudget())
		msg, err := s.sendWait(loadCtx, load, s.transport(), namespaceMedia)
		cancel()
		if err != nil {
			lastErr = err
			if attempt == 0 {
				time.Sleep(300 * time.Millisecond)
				continue
			}
			break
		}
		status, derr := decodeMediaStatus(msg)
		if derr != nil || len(status) == 0 {
			lastErr = derr
			if attempt == 0 {
				time.Sleep(300 * time.Millisecond)
				continue
			}
			break
		}
		media := status[0]
		s.adoptMedia(media)
		switch strings.ToUpper(strings.TrimSpace(media.PlayerState)) {
		case "PLAYING", "BUFFERING":
			return nil
		case "IDLE":
			reason := strings.TrimSpace(media.IdleReason)
			if attempt == 0 {
				// A receiver that was just (re)launched can miss the first LOAD.
				time.Sleep(400 * time.Millisecond)
				continue
			}
			s.mu.Lock()
			s.loadRejected = true
			s.mu.Unlock()
			message := "This device rejected the track."
			if reason != "" {
				message = fmt.Sprintf("This device rejected the track (%s).", reason)
			}
			return cast.NewError("renderer_rejected_load", message)
		}
		// Unknown state: give the receiver one short window, then retry.
		if attempt == 0 {
			select {
			case <-ctx.Done():
				return cast.NewError("renderer_not_playing", "This device did not start playing the track.")
			case <-time.After(300 * time.Millisecond):
			}
			continue
		}
		return cast.NewError("renderer_not_playing", "This device did not start playing the track.")
	}
	if lastErr != nil {
		return cast.NewError("renderer_rejected_load", "This device did not accept the track.")
	}
	return cast.NewError("renderer_rejected_load", "This device did not accept the track.")
}

// Pause pauses playback on the receiver.
func (s *Session) Pause(ctx context.Context) error {
	msg, err := s.sendMedia(ctx, vcast.PauseHeader, 0)
	if err != nil {
		return err
	}
	s.applyStatusMessage(msg)
	return nil
}

// Resume resumes playback on the receiver.
func (s *Session) Resume(ctx context.Context) error {
	msg, err := s.sendMedia(ctx, vcast.PlayHeader, 0)
	if err != nil {
		return err
	}
	s.applyStatusMessage(msg)
	return nil
}

// Seek seeks by absolute media time.
func (s *Session) Seek(ctx context.Context, positionMS int64) error {
	if positionMS < 0 {
		positionMS = 0
	}
	msg, err := s.sendMedia(ctx, vcast.SeekHeader, positionMS)
	if err != nil {
		return err
	}
	s.applyStatusMessage(msg)
	return nil
}

// Stop stops the receiver and returns its last known position.
func (s *Session) Stop(ctx context.Context) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.state == cast.StateIdle && s.conn == nil {
		last := s.positionMS
		s.mu.Unlock()
		return last, nil
	}
	s.state = cast.StateIdle
	conn := s.conn
	s.conn = nil
	transport := s.transportID
	mediaSessionID := s.mediaSessionID
	cancelRead := s.cancelRead
	cancelPoll := s.cancelPoll
	done := s.pollDone
	s.cancelRead = nil
	s.cancelPoll = nil
	last := s.positionMS
	s.mu.Unlock()

	if cancelPoll != nil {
		cancelPoll()
	}
	if cancelRead != nil {
		cancelRead()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	if conn != nil {
		s.cmd.Lock()
		if mediaSessionID != 0 && transport != "" {
			_ = conn.Send(s.nextID(), &vcast.MediaHeader{
				PayloadHeader:  vcast.StopHeader,
				MediaSessionId: mediaSessionID,
			}, senderID, transport, namespaceMedia)
		}
		if transport != "" {
			_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, transport, namespaceConnection)
		}
		_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, receiverID, namespaceConnection)
		_ = conn.Close()
		s.cmd.Unlock()
	}
	s.mu.Lock()
	s.lastUpdate = s.now()
	s.mu.Unlock()
	return last, nil
}

// Close stops any live session (core shutdown).
func (s *Session) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, _ = s.Stop(ctx)
}

// sendMedia sends one media control action and returns the MEDIA_STATUS reply.
func (s *Session) sendMedia(ctx context.Context, header vcast.PayloadHeader, positionMS int64) (*pb.CastMessage, error) {
	s.mu.Lock()
	if s.state == cast.StateIdle || s.conn == nil {
		s.mu.Unlock()
		return nil, cast.NewError("no_session", "Nothing is casting right now.")
	}
	transport := s.transportID
	mediaSessionID := s.mediaSessionID
	s.mu.Unlock()
	if transport == "" || mediaSessionID == 0 {
		return nil, cast.NewError("no_session", "Nothing is casting right now.")
	}
	req := &vcast.MediaHeader{PayloadHeader: header, MediaSessionId: mediaSessionID}
	if header.Type == vcast.SeekHeader.Type {
		req.CurrentTime = float32(positionMS) / 1000
	}
	callCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
	defer cancel()
	msg, err := s.sendWait(callCtx, req, transport, namespaceMedia)
	if err != nil {
		return nil, cast.NewError("renderer_unreachable", "This device did not answer the control request.")
	}
	return msg, nil
}

// pollLoop samples the receiver until the session ends.
func (s *Session) pollLoop(ctx context.Context, every time.Duration, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.pollOnce(ctx) {
				return
			}
		}
	}
}

// pollOnce samples the receiver once. It returns false when the session ended.
func (s *Session) pollOnce(ctx context.Context) bool {
	callCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
	defer cancel()
	status, err := s.getMediaStatus(callCtx)
	if err != nil {
		s.mu.Lock()
		s.failures++
		failures := s.failures
		last := s.positionMS
		since := s.now().Sub(s.lastPoll)
		duration := s.durationMS
		name := s.device.Name
		s.mu.Unlock()
		if failures < 5 {
			return true
		}
		fallback := last
		if since > 0 {
			fallback += since.Milliseconds()
		}
		if since > 5*time.Second {
			fallback = last + 5000
		}
		if duration > 0 && fallback > duration {
			fallback = duration
		}
		s.endSession(cast.Event{
			State:      cast.EventLost,
			DeviceName: name,
			PositionMS: fallback,
			DurationMS: duration,
			ErrorCode:  "renderer_lost",
			Message:    "Lost the cast device.",
			FallbackMS: fallback,
		})
		return false
	}
	s.mu.Lock()
	s.failures = 0
	s.lastPoll = s.now()
	s.mu.Unlock()
	if len(status) == 0 {
		s.endSession(cast.Event{State: cast.EventEnded, EndedReason: cast.EndedNoMedia})
		return false
	}
	s.handleMedia(status[0])
	return s.Active()
}

// handleMedia applies one MEDIA_STATUS entry and emits changes.
func (s *Session) handleMedia(media vcast.Media) {
	s.mu.Lock()
	previousPosition := s.positionMS
	s.mu.Unlock()
	s.adoptMedia(media)
	positionMoved := s.Snapshot().PositionMS/1000 != previousPosition/1000
	state := strings.ToUpper(strings.TrimSpace(media.PlayerState))
	switch state {
	case "PLAYING":
		s.mu.Lock()
		changed := s.state != cast.StateActive || s.transportName != "PLAYING" || positionMoved
		s.state = cast.StateActive
		s.transportName = "PLAYING"
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.mu.Unlock()
		if changed {
			s.emit(cast.Event{State: cast.EventActive, DeviceName: name, PositionMS: position, DurationMS: duration, Transport: "PLAYING"})
		}
	case "PAUSED":
		s.mu.Lock()
		changed := s.state != cast.StatePaused || positionMoved
		s.state = cast.StatePaused
		s.transportName = "PAUSED"
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.mu.Unlock()
		if changed {
			s.emit(cast.Event{State: cast.EventPaused, DeviceName: name, PositionMS: position, DurationMS: duration, Transport: "PAUSED"})
		}
	case "BUFFERING":
		s.mu.Lock()
		s.transportName = "BUFFERING"
		s.mu.Unlock()
	case "IDLE":
		reason := cast.EndedDevice
		switch strings.ToUpper(strings.TrimSpace(media.IdleReason)) {
		case "FINISHED":
			reason = cast.EndedTrackEnd
		case "CANCELLED", "INTERRUPTED":
			reason = cast.EndedDevice
		}
		s.mu.Lock()
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.mu.Unlock()
		ev := cast.Event{
			State:       cast.EventEnded,
			DeviceName:  name,
			PositionMS:  position,
			DurationMS:  duration,
			EndedReason: reason,
		}
		if reason == cast.EndedTrackEnd {
			// Keep the receiver connected: the queue can LOAD the next track on
			// the same session (Spotify-like continuation).
			s.endTrack(ev)
			return
		}
		s.endSession(ev)
	}
}

// endTrack finishes the current media but keeps the CASTV2 connection alive for
// the next LOAD.
func (s *Session) endTrack(ev cast.Event) {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = "IDLE"
	if ev.PositionMS > 0 {
		s.positionMS = ev.PositionMS
	}
	s.lastUpdate = s.now()
	name := s.device.Name
	cancelPoll := s.cancelPoll
	s.cancelPoll = nil
	s.mu.Unlock()
	if cancelPoll != nil {
		cancelPoll()
	}
	if ev.DeviceName == "" {
		ev.DeviceName = name
	}
	s.emit(ev)
}

// adoptMedia stores the receiver-reported session id, time and duration.
func (s *Session) adoptMedia(media vcast.Media) {
	position := int64(media.CurrentTime * 1000)
	if position < 0 {
		position = 0
	}
	s.mu.Lock()
	s.mediaSessionID = media.MediaSessionId
	s.positionMS = position
	if media.Media.Duration > 0 {
		s.durationMS = int64(media.Media.Duration * 1000)
	}
	s.lastUpdate = s.now()
	s.mu.Unlock()
}

// applyStatusMessage decodes a control reply and applies it.
func (s *Session) applyStatusMessage(msg *pb.CastMessage) {
	status, err := decodeMediaStatus(msg)
	if err != nil || len(status) == 0 {
		return
	}
	s.handleMedia(status[0])
}

// endSession emits a terminal event and returns to idle.
func (s *Session) endSession(ev cast.Event) {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = ""
	if ev.PositionMS > 0 {
		s.positionMS = ev.PositionMS
	}
	if ev.ErrorCode != "" {
		s.lastErrorCode = ev.ErrorCode
		s.lastMessage = ev.Message
	}
	s.lastUpdate = s.now()
	conn := s.conn
	s.conn = nil
	cancelRead := s.cancelRead
	cancelPoll := s.cancelPoll
	s.cancelRead = nil
	s.cancelPoll = nil
	name := s.device.Name
	s.mu.Unlock()

	if cancelPoll != nil {
		cancelPoll()
	}
	if cancelRead != nil {
		cancelRead()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if ev.DeviceName == "" {
		ev.DeviceName = name
	}
	s.emit(ev)
}

// rollback tears down a partially started session. It reports whether the
// remote was confirmed stopped (true when there was nothing to stop); when the
// STOP cannot be confirmed the caller must not resume local playback.
func (s *Session) rollback() bool {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = ""
	transport := s.transportID
	mediaSessionID := s.mediaSessionID
	conn := s.conn
	s.conn = nil
	cancelRead := s.cancelRead
	cancelPoll := s.cancelPoll
	s.cancelRead = nil
	s.cancelPoll = nil
	s.mu.Unlock()

	stopped := true
	if conn != nil {
		if s.loadSent && mediaSessionID == 0 && !s.loadRejected {
			// LOAD was sent but the receiver never reported a media session; it may
			// be playing and cannot be addressed by STOP.
			stopped = false
		} else {
			stopped = s.stopRemote(conn, transport, mediaSessionID)
		}
		if transport != "" {
			_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, transport, namespaceConnection)
		}
		_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, receiverID, namespaceConnection)
	}
	if cancelPoll != nil {
		cancelPoll()
	}
	if cancelRead != nil {
		cancelRead()
	}
	if conn != nil {
		_ = conn.Close()
	}
	return stopped
}

// stopRemote sends STOP and waits briefly for the receiver to report IDLE.
// A timeout or send error means the remote may still be playing.
func (s *Session) stopRemote(conn vcast.Conn, transport string, mediaSessionID int) bool {
	if conn == nil || transport == "" || mediaSessionID == 0 {
		return true
	}
	id := s.nextID()
	reply := make(chan *pb.CastMessage, 1)
	s.mu.Lock()
	s.pending[id] = reply
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	if err := conn.Send(id, &vcast.MediaHeader{
		PayloadHeader:  vcast.StopHeader,
		MediaSessionId: mediaSessionID,
	}, senderID, transport, namespaceMedia); err != nil {
		return false
	}
	select {
	case msg := <-reply:
		status, err := decodeMediaStatus(msg)
		if err != nil || len(status) == 0 {
			return true
		}
		return strings.EqualFold(strings.TrimSpace(status[0].PlayerState), "IDLE")
	case <-time.After(1500 * time.Millisecond):
		return false
	}
}

// readLoop dispatches every CASTV2 message for the session lifetime.
func (s *Session) readLoop(ctx context.Context, conn vcast.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-conn.MsgChan():
			if !ok {
				return
			}
			s.dispatch(msg)
		}
	}
}

// dispatch routes a reply to its waiter or applies an unsolicited status.
func (s *Session) dispatch(msg *pb.CastMessage) {
	if msg == nil || msg.PayloadUtf8 == nil {
		return
	}
	body := []byte(*msg.PayloadUtf8)
	var head struct {
		Type      string `json:"type"`
		RequestID int    `json:"requestId"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		return
	}
	if head.RequestID != 0 {
		s.mu.Lock()
		ch := s.pending[head.RequestID]
		s.mu.Unlock()
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
			return
		}
	}
	if head.Type == "MEDIA_STATUS" {
		var resp vcast.MediaStatusResponse
		if err := json.Unmarshal(body, &resp); err == nil {
			if len(resp.Status) > 0 {
				s.handleMedia(resp.Status[0])
			}
		}
	}
}

// getReceiverStatus asks the receiver-0 endpoint for its status.
func (s *Session) getReceiverStatus(ctx context.Context) (*vcast.ReceiverStatusResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
	defer cancel()
	msg, err := s.sendWait(reqCtx, &vcast.PayloadHeader{Type: "GET_STATUS"}, receiverID, namespaceReceiver)
	if err != nil {
		return nil, err
	}
	if msg == nil || msg.PayloadUtf8 == nil {
		return nil, errors.New("empty receiver status")
	}
	var resp vcast.ReceiverStatusResponse
	if err := json.Unmarshal([]byte(*msg.PayloadUtf8), &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// getMediaStatus asks the media transport for its status.
func (s *Session) getMediaStatus(ctx context.Context) ([]vcast.Media, error) {
	transport := s.transport()
	if transport == "" {
		return nil, errors.New("no media receiver")
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
	defer cancel()
	msg, err := s.sendWait(reqCtx, &vcast.PayloadHeader{Type: "GET_STATUS"}, transport, namespaceMedia)
	if err != nil {
		return nil, err
	}
	return decodeMediaStatus(msg)
}

// send writes a payload without waiting for a reply (CONNECT/LAUNCH/CLOSE).
func (s *Session) send(payload vcast.Payload, destination, namespace string) error {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}
	id := s.nextID()
	payload.SetRequestId(id)
	return conn.Send(id, payload, senderID, destination, namespace)
}

// sendWait writes a payload and waits for the matching reply.
func (s *Session) sendWait(ctx context.Context, payload vcast.Payload, destination, namespace string) (*pb.CastMessage, error) {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return nil, errors.New("not connected")
	}
	id := s.nextID()
	payload.SetRequestId(id)
	reply := make(chan *pb.CastMessage, 1)
	s.mu.Lock()
	s.pending[id] = reply
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	if err := conn.Send(id, payload, senderID, destination, namespace); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case msg := <-reply:
		return msg, nil
	}
}

func (s *Session) nextID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requestID++
	return s.requestID
}

func (s *Session) transport() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transportID
}

func (s *Session) emit(ev cast.Event) {
	s.mu.Lock()
	cb := s.onEvent
	s.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
}

// decodeMediaStatus unmarshals a MEDIA_STATUS payload.
func decodeMediaStatus(msg *pb.CastMessage) ([]vcast.Media, error) {
	if msg == nil || msg.PayloadUtf8 == nil {
		return nil, errors.New("empty media status")
	}
	var resp vcast.MediaStatusResponse
	if err := json.Unmarshal([]byte(*msg.PayloadUtf8), &resp); err != nil {
		return nil, err
	}
	return resp.Status, nil
}

// findDefaultReceiver returns the Default Media Receiver app when present.
func findDefaultReceiver(status *vcast.ReceiverStatusResponse) *vcast.Application {
	if status == nil {
		return nil
	}
	for i := range status.Status.Applications {
		app := status.Status.Applications[i]
		if app.AppId == DefaultMediaReceiverAppID && strings.TrimSpace(app.TransportId) != "" {
			candidate := app
			return &candidate
		}
	}
	return nil
}

// splitCastAddr validates "host:port" and returns the dial target.
func splitCastAddr(raw string) (string, int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0, errors.New("missing address")
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
		portText = ""
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || !isLANAddr(addr) {
		return "", 0, errors.New("address is not on the local network")
	}
	port := defaultCastPort
	if portText != "" {
		parsed, err := strconv.Atoi(portText)
		if err != nil || parsed <= 0 || parsed > 65535 {
			return "", 0, errors.New("invalid port")
		}
		port = parsed
	}
	return addr.String(), port, nil
}
