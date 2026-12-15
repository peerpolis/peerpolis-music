package cast

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Session states as reported by Snapshot.
const (
	StateIdle   = "idle"
	StateActive = "active"
	StatePaused = "paused"
)

// Event states pushed to the caller while a session is live.
const (
	EventActive = "active"
	EventPaused = "paused"
	EventIdle   = "idle"
	EventLost   = "lost"
	EventEnded  = "ended"
)

// Reason values carried by Event.EndedReason.
const (
	EndedTrackEnd = "track_end"
	EndedDevice   = "device_stopped"
	EndedNoMedia  = "no_media"
)

// Error is a stable, user-presentable cast failure.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return "cast error"
	}
	return e.Message
}

// NewError builds a cast Error.
func NewError(code, message string) *Error { return &Error{Code: code, Message: message} }

// ErrorCode returns the stable code of err, or "" when err is not a cast Error.
func ErrorCode(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Transport kinds. An empty Kind is treated as DLNA so devices built before
// UI M66.1 keep working.
const (
	KindDLNA       = "dlna"
	KindChromecast = "chromecast"
)

// Device is one discovered renderer.
type Device struct {
	// Kind selects the transport: "dlna" or "chromecast". Empty means DLNA.
	Kind string `json:"kind,omitempty"`
	// UDN is the stable DLNA UDN or the Chromecast mDNS TXT "id".
	UDN string `json:"udn"`
	// Addr is the CASTV2 "host:port" for Chromecast devices; empty for DLNA.
	Addr           string    `json:"-"`
	Name           string    `json:"name"`
	Model          string    `json:"model,omitempty"`
	IP             string    `json:"ip,omitempty"`
	DescriptionURL string    `json:"-"`
	ControlURL     string    `json:"-"`
	ServiceType    string    `json:"-"`
	LastSeen       time.Time `json:"last_seen"`
	MaxAge         time.Duration
}

// TransportKind returns Kind, defaulting to DLNA for legacy devices.
func (d Device) TransportKind() string {
	if d.Kind == "" {
		return KindDLNA
	}
	return d.Kind
}

// StartRequest is one handoff request. LocalPaused must be true: the caller
// (the C++ orchestrator) pauses local playback first, which is what makes
// simultaneous double playback structurally impossible.
type StartRequest struct {
	Device Device
	// Track carries the display metadata. DLNA uses Metadata (DIDL); Chromecast
	// uses Track to build the Default Media Receiver metadata.
	Track       Track
	MediaURL    string
	Metadata    string
	PositionMS  int64
	DurationMS  int64
	LocalPaused bool
}

// Snapshot is the current session state.
type Snapshot struct {
	State      string
	DeviceName string
	DeviceUDN  string
	PositionMS int64
	DurationMS int64
	Transport  string
	ErrorCode  string
	Message    string
	FallbackMS int64
	StartedAt  time.Time
	LastUpdate time.Time
}

// Event is pushed on every observable session transition.
type Event struct {
	State       string
	DeviceName  string
	PositionMS  int64
	DurationMS  int64
	Transport   string
	ErrorCode   string
	Message     string
	FallbackMS  int64
	EndedReason string
}

// Session owns at most one renderer. It is the Go half of the UI M66 handoff.
type Session struct {
	mu  sync.Mutex
	cmd sync.Mutex

	state         string
	device        Device
	transport     *AVTransport
	positionMS    int64
	durationMS    int64
	transportName string
	fallbackMS    int64
	lastErrorCode string
	lastMessage   string
	startedAt     time.Time
	lastUpdate    time.Time
	failures      int
	lastPoll      time.Time

	cancel   context.CancelFunc
	pollDone chan struct{}
	emitting bool

	onEvent   func(Event)
	now       func() time.Time
	pollEvery time.Duration
}

// NewSession builds an idle session. onEvent may be nil.
func NewSession(onEvent func(Event), now func() time.Time) *Session {
	if now == nil {
		now = time.Now
	}
	return &Session{
		state:     StateIdle,
		onEvent:   onEvent,
		now:       now,
		pollEvery: 2 * time.Second,
	}
}

// SetPollInterval overrides the renderer poll cadence (tests).
func (s *Session) SetPollInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	s.mu.Lock()
	s.pollEvery = d
	s.mu.Unlock()
}

// Snapshot returns a consistent copy of the session state.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{
		State:      s.state,
		DeviceName: s.device.Name,
		DeviceUDN:  s.device.UDN,
		PositionMS: s.positionMS,
		DurationMS: s.durationMS,
		Transport:  s.transportName,
		ErrorCode:  s.lastErrorCode,
		Message:    s.lastMessage,
		FallbackMS: s.fallbackMS,
		StartedAt:  s.startedAt,
		LastUpdate: s.lastUpdate,
	}
}

// Active reports whether a renderer session is live.
func (s *Session) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state != StateIdle
}

// Connect is the logical "select this device" step for DLNA: there is no
// receiver application to launch, so the target is armed and the first Load
// opens the AVTransport session.
func (s *Session) Connect(ctx context.Context, device Device) error {
	return nil
}

// Load loads a track into the target. When already active or paused on the
// same DLNA renderer, it cleanly stops the previous AVTransport first so track
// switches work seamlessly in-session.
func (s *Session) Load(ctx context.Context, req StartRequest) error {
	if !req.LocalPaused {
		return NewError("local_playing", "Local playback must be paused before casting.")
	}
	s.mu.Lock()
	active := s.state != StateIdle
	sameDevice := active && (req.Device.UDN == "" || s.device.UDN == "" || s.device.UDN == req.Device.UDN)
	s.mu.Unlock()
	if active {
		if !sameDevice {
			return NewError("already_casting", "Already casting to another device.")
		}
		if _, err := s.Stop(ctx); err != nil {
			return err
		}
	}
	return s.Start(ctx, req)
}

// Connected reports a live persistent session. DLNA's AVTransport session is
// per-track, so it is always false here.
func (s *Session) Connected() bool { return false }

// Start runs the full handoff: SetAVTransportURI, Seek, Play, verify PLAYING.
// On any failure it best-effort Stops the renderer and returns a cast Error
// carrying the fallback position the caller must resume locally.
func (s *Session) Start(ctx context.Context, req StartRequest) error {
	if !req.LocalPaused {
		return NewError("local_playing", "Local playback must be paused before casting.")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req.MediaURL = strings.TrimSpace(req.MediaURL)
	if req.MediaURL == "" || !strings.HasPrefix(strings.ToLower(req.MediaURL), "http://") {
		return NewError("invalid_argument", "A valid media URL is required to cast.")
	}
	if req.Device.ControlURL == "" {
		return NewError("renderer_unreachable", "This device did not advertise a playback control endpoint.")
	}
	position := req.PositionMS
	if position < 0 {
		position = 0
	}
	if req.DurationMS > 0 && position > req.DurationMS {
		position = req.DurationMS
	}

	s.mu.Lock()
	if s.state != StateIdle {
		s.mu.Unlock()
		return NewError("already_casting", "Already casting to another device.")
	}
	s.device = req.Device
	s.positionMS = position
	s.durationMS = req.DurationMS
	s.fallbackMS = position
	s.lastErrorCode = ""
	s.lastMessage = ""
	s.startedAt = s.now()
	s.lastUpdate = s.startedAt
	s.state = StateIdle // still idle until verified
	s.mu.Unlock()

	transport := NewAVTransport(req.Device.ControlURL, req.Device.ServiceType)
	if err := s.startSequence(ctx, transport, req, position); err != nil {
		// Roll back: never leave a renderer playing a track we failed to adopt.
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = transport.Stop(stopCtx)
		cancel()
		code := ErrorCode(err)
		if code == "" {
			code = "renderer_unreachable"
		}
		message := err.Error()
		if _, isCast := faultCodeOf(err); isCast {
			message = "This device could not start the track."
		}
		s.mu.Lock()
		s.state = StateIdle
		s.transport = nil
		s.lastErrorCode = code
		s.lastMessage = message
		s.fallbackMS = position
		s.device = req.Device
		s.mu.Unlock()
		return NewError(code, message)
	}

	s.mu.Lock()
	s.state = StateActive
	s.transport = transport
	s.positionMS = position
	s.transportName = "PLAYING"
	s.lastUpdate = s.now()
	s.startedAt = s.now()
	s.lastPoll = s.now()
	s.failures = 0
	pollCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.pollDone = make(chan struct{})
	pollEvery := s.pollEvery
	device := s.device
	s.mu.Unlock()

	go s.pollLoop(pollCtx, transport, device.Name, pollEvery)
	s.emit(Event{
		State:      EventActive,
		DeviceName: device.Name,
		PositionMS: position,
		DurationMS: req.DurationMS,
		Transport:  "PLAYING",
	})
	return nil
}

// startSequence is the wire order, including the seek-before-play fallback.
func (s *Session) startSequence(ctx context.Context, transport *AVTransport, req StartRequest, position int64) error {
	if err := transport.SetAVTransportURI(ctx, req.MediaURL, req.Metadata); err != nil {
		return NewError("renderer_unreachable", "This device could not accept the track.")
	}
	seekErr := transport.Seek(ctx, position)
	seekFailedEarly := false
	if seekErr != nil {
		if f, ok := FaultError(seekErr); ok && seekTransitionFault(f.Code) {
			seekFailedEarly = true
		} else {
			return NewError("renderer_rejected_seek", "This device did not accept the playback position.")
		}
	}
	if err := transport.Play(ctx); err != nil {
		return NewError("renderer_not_playing", "This device did not start playing the track.")
	}
	if seekFailedEarly {
		if err := transport.Seek(ctx, position); err != nil {
			return NewError("renderer_rejected_seek", "This device did not accept the playback position.")
		}
		if got, _, perr := transport.GetPositionInfo(ctx); perr == nil {
			if diff := got - position; diff < -2000 || diff > 2000 {
				// A renderer that ignored the second seek: fail rather than play
				// from the wrong second.
				return NewError("renderer_rejected_seek", "This device did not accept the playback position.")
			}
		}
	}
	return waitForPlaying(ctx, transport)
}

// waitForPlaying verifies the renderer actually reached PLAYING.
func waitForPlaying(ctx context.Context, transport *AVTransport) error {
	for attempt := 0; attempt < 2; attempt++ {
		state, err := transport.GetTransportInfo(ctx)
		if err == nil {
			switch strings.ToUpper(strings.TrimSpace(state)) {
			case "PLAYING":
				return nil
			case "TRANSITIONING", "PAUSED_PLAYBACK":
				// retry once below
			}
		}
		if attempt == 0 {
			select {
			case <-ctx.Done():
				return NewError("renderer_not_playing", "This device did not start playing the track.")
			case <-time.After(400 * time.Millisecond):
			}
		}
	}
	return NewError("renderer_not_playing", "This device did not start playing the track.")
}

func seekTransitionFault(code int) bool {
	switch code {
	case 701, 710, 711:
		return true
	}
	return false
}

// faultCodeOf reports whether err is a UPnP fault.
func faultCodeOf(err error) (int, bool) {
	if f, ok := FaultError(err); ok {
		return f.Code, true
	}
	return 0, false
}

// Pause pauses the renderer.
func (s *Session) Pause(ctx context.Context) error {
	transport, name, err := s.commandTransport()
	if err != nil {
		return err
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	if err := transport.Pause(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.state = StatePaused
	s.transportName = "PAUSED"
	s.lastUpdate = s.now()
	s.mu.Unlock()
	s.emit(Event{State: EventPaused, DeviceName: name, PositionMS: s.currentPosition(), DurationMS: s.currentDuration(), Transport: "PAUSED"})
	return nil
}

// Resume resumes the renderer.
func (s *Session) Resume(ctx context.Context) error {
	transport, name, err := s.commandTransport()
	if err != nil {
		return err
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	if err := transport.Play(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.state = StateActive
	s.transportName = "PLAYING"
	s.lastUpdate = s.now()
	s.mu.Unlock()
	s.emit(Event{State: EventActive, DeviceName: name, PositionMS: s.currentPosition(), DurationMS: s.currentDuration(), Transport: "PLAYING"})
	return nil
}

// Seek seeks the renderer by absolute media time.
func (s *Session) Seek(ctx context.Context, positionMS int64) error {
	if positionMS < 0 {
		positionMS = 0
	}
	transport, _, err := s.commandTransport()
	if err != nil {
		return err
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	if err := transport.Seek(ctx, positionMS); err != nil {
		return err
	}
	s.mu.Lock()
	s.positionMS = positionMS
	s.lastUpdate = s.now()
	s.mu.Unlock()
	return nil
}

// Stop stops the renderer and returns its last known position.
func (s *Session) Stop(ctx context.Context) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.state == StateIdle {
		last := s.positionMS
		s.mu.Unlock()
		return last, nil
	}
	s.state = StateIdle
	transport := s.transport
	s.transport = nil
	cancel := s.cancel
	done := s.pollDone
	s.cancel = nil
	last := s.positionMS
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	if transport != nil {
		s.cmd.Lock()
		if pos, _, err := transport.GetPositionInfo(ctx); err == nil && pos >= 0 {
			last = pos
		}
		_ = transport.Stop(ctx)
		s.cmd.Unlock()
	}
	s.mu.Lock()
	s.positionMS = last
	s.lastUpdate = s.now()
	s.mu.Unlock()
	return last, nil
}

// Close stops any live session (used on core shutdown).
func (s *Session) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, _ = s.Stop(ctx)
}

// pollLoop samples the renderer until the session ends.
func (s *Session) pollLoop(ctx context.Context, transport *AVTransport, deviceName string, every time.Duration) {
	defer func() {
		s.mu.Lock()
		if s.pollDone != nil {
			close(s.pollDone)
			s.pollDone = nil
		}
		s.mu.Unlock()
	}()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.pollOnce(ctx, transport, deviceName) {
				return
			}
		}
	}
}

// pollOnce performs one sample. It returns false when the session must end.
func (s *Session) pollOnce(ctx context.Context, transport *AVTransport, deviceName string) bool {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	s.cmd.Lock()
	state, err := transport.GetTransportInfo(callCtx)
	var pos int64
	if err == nil {
		pos, _, _ = transport.GetPositionInfo(callCtx)
	}
	s.cmd.Unlock()
	if err != nil {
		s.mu.Lock()
		s.failures++
		failures := s.failures
		last := s.positionMS
		since := s.now().Sub(s.lastPoll)
		duration := s.durationMS
		s.mu.Unlock()
		if failures < 3 {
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
		s.endSession(Event{
			State:      EventLost,
			DeviceName: deviceName,
			PositionMS: fallback,
			DurationMS: duration,
			ErrorCode:  "renderer_lost",
			Message:    "Lost the cast device.",
			FallbackMS: fallback,
		})
		return false
	}

	normalized := canonicalDLNATransport(state)
	s.mu.Lock()
	s.failures = 0
	s.lastPoll = s.now()
	previousPos := s.positionMS
	changed := normalized != s.transportName
	s.transportName = normalized
	s.positionMS = pos
	s.lastUpdate = s.now()
	duration := s.durationMS
	switch normalized {
	case "PAUSED":
		s.state = StatePaused
	case "PLAYING":
		s.state = StateActive
	}
	s.mu.Unlock()

	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "STOPPED":
		reason := EndedDevice
		if duration > 0 && pos >= duration-2000 {
			reason = EndedTrackEnd
		} else if pos >= int64(2*time.Second/time.Millisecond) && duration > 0 && pos >= duration-5000 {
			reason = EndedTrackEnd
		}
		s.endSession(Event{
			State:       EventEnded,
			DeviceName:  deviceName,
			PositionMS:  pos,
			DurationMS:  duration,
			EndedReason: reason,
		})
		return false
	case "NO_MEDIA_PRESENT":
		s.endSession(Event{
			State:       EventEnded,
			DeviceName:  deviceName,
			PositionMS:  0,
			DurationMS:  duration,
			EndedReason: EndedNoMedia,
		})
		return false
	case "PAUSED_PLAYBACK", "PAUSED":
		if changed {
			s.emit(Event{State: EventPaused, DeviceName: deviceName, PositionMS: pos, DurationMS: duration, Transport: "PAUSED"})
		}
	case "PLAYING":
		if changed || pos/1000 != previousPos/1000 {
			s.emit(Event{State: EventActive, DeviceName: deviceName, PositionMS: pos, DurationMS: duration, Transport: "PLAYING"})
		}
	}
	return true
}

// canonicalDLNATransport maps UPnP AVTransport states onto the canonical cast
// transport vocabulary shared with Chromecast ("PLAYING", "PAUSED",
// "BUFFERING", "IDLE").
func canonicalDLNATransport(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PLAYING":
		return "PLAYING"
	case "PAUSED_PLAYBACK", "PAUSED":
		return "PAUSED"
	case "TRANSITIONING", "BUFFERING":
		return "BUFFERING"
	case "STOPPED", "NO_MEDIA_PRESENT", "IDLE":
		return "IDLE"
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
}

// endSession emits a terminal event and returns the session to idle.
func (s *Session) endSession(ev Event) {
	s.mu.Lock()
	s.state = StateIdle
	s.transport = nil
	s.positionMS = ev.PositionMS
	s.lastUpdate = s.now()
	if ev.ErrorCode != "" {
		s.lastErrorCode = ev.ErrorCode
		s.lastMessage = ev.Message
	}
	if ev.FallbackMS > 0 {
		s.fallbackMS = ev.FallbackMS
	}
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.emit(ev)
}

func (s *Session) commandTransport() (*AVTransport, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateIdle || s.transport == nil {
		return nil, "", NewError("no_session", "Nothing is casting right now.")
	}
	return s.transport, s.device.Name, nil
}

func (s *Session) currentPosition() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.positionMS
}

func (s *Session) currentDuration() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.durationMS
}

func (s *Session) emit(ev Event) {
	s.mu.Lock()
	cb := s.onEvent
	s.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
}
