package chromecast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

	requestTimeout          = 4 * time.Second
	launchTimeout           = 25 * time.Second
	loadTimeout             = 15 * time.Second
	controlTimeout          = 4 * time.Second
	defaultReconnectTimeout = 3 * time.Second
	defaultPollEvery        = 2 * time.Second
	defaultPostLoadGrace    = 15 * time.Second
	emptyMediaGracePolls    = 3
	dialRetryTimeout1       = 5 * time.Second
	dialRetryTimeout2       = 4 * time.Second
	dialRetryBackoff        = 400 * time.Millisecond
)

// ConnFactory builds the CASTV2 connection (the test seam).
type ConnFactory func() vcast.Conn

// Session is the Chromecast half of the UI M66 handoff. It implements the same
// start/snapshot/pause/resume/seek/stop contract as cast.Session.
type Session struct {
	mu  sync.Mutex
	cmd sync.Mutex

	state                 string
	device                cast.Device
	conn                  vcast.Conn
	factory               ConnFactory
	transportID           string
	receiverSessionID     string
	mediaSessionID        int
	activeMediaSessionID  int
	positionMS            int64
	durationMS            int64
	transportName         string
	lastErrorCode         string
	lastDetailedErrorCode int
	lastMessage           string
	startedAt             time.Time
	lastUpdate            time.Time
	loadCompletedAt       time.Time
	failures              int
	emptyPolls            int
	lastPoll              time.Time

	cancelRead       context.CancelFunc
	cancelPoll       context.CancelFunc
	pollDone         chan struct{}
	pollRunning      bool
	onEvent          func(cast.Event)
	now              func() time.Time
	logger           *slog.Logger
	pollEvery        time.Duration
	postLoadGrace    time.Duration
	requestTimeout   time.Duration
	launchTimeout    time.Duration
	loadTimeout      time.Duration
	reconnectTimeout time.Duration
	loadSent         bool
	loadRejected     bool
	loadConfirmed    bool
	loadInFlight     bool
	loadGen          uint64
	reconnecting     bool

	pending     map[int]chan *pb.CastMessage
	receiverCh  chan *vcast.ReceiverStatusResponse
	launchErrCh chan string
	requestID   int
}

// NewSession builds an idle Chromecast session. A nil factory uses the
// production pure-Go CASTV2 TLS transport with outbound heartbeats.
func NewSession(onEvent func(cast.Event), now func() time.Time, factory ConnFactory) *Session {
	if now == nil {
		now = time.Now
	}
	if factory == nil {
		factory = func() vcast.Conn { return NewTransport() }
	}
	return &Session{
		state:            cast.StateIdle,
		factory:          factory,
		onEvent:          onEvent,
		now:              now,
		pollEvery:        defaultPollEvery,
		postLoadGrace:    defaultPostLoadGrace,
		requestTimeout:   requestTimeout,
		launchTimeout:    launchTimeout,
		loadTimeout:      loadTimeout,
		reconnectTimeout: defaultReconnectTimeout,
		pending:          make(map[int]chan *pb.CastMessage),
		receiverCh:       make(chan *vcast.ReceiverStatusResponse, 8),
		launchErrCh:      make(chan string, 4),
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

func (s *Session) launchBudget() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.launchTimeout
}

// SetLogger attaches an optional structured logger for redacted cast lifecycle
// diagnostics (never logs URLs, filesystem paths, tokens, or raw IP addresses).
func (s *Session) SetLogger(logger *slog.Logger) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.logger = logger
	s.mu.Unlock()
}

func (s *Session) logInfo(msg string, args ...any) {
	s.mu.Lock()
	l := s.logger
	s.mu.Unlock()
	if l != nil {
		l.Info(msg, args...)
	}
}

func (s *Session) logWarn(msg string, args ...any) {
	s.mu.Lock()
	l := s.logger
	s.mu.Unlock()
	if l != nil {
		l.Warn(msg, args...)
	}
}

func (s *Session) logDebug(msg string, args ...any) {
	s.mu.Lock()
	l := s.logger
	s.mu.Unlock()
	if l != nil {
		l.Debug(msg, args...)
	}
}

// SetPollInterval overrides the renderer poll cadence (tests).
func (s *Session) SetPollInterval(every time.Duration) {
	if every <= 0 {
		return
	}
	s.mu.Lock()
	s.pollEvery = every
	if every < defaultPollEvery {
		s.postLoadGrace = every * 4
	}
	s.mu.Unlock()
}

// SessionDiagnostics is a strictly redacted read-only view of the CASTV2
// session suitable for diagnostics.get and support bundles (zero URLs/paths/IPs).
type SessionDiagnostics struct {
	State                 string
	Connected             bool
	Transport             string
	LastErrorCode         string
	LastDetailedErrorCode int
}

// DiagnosticsSnapshot returns a redacted copy of session health and last error.
func (s *Session) DiagnosticsSnapshot() SessionDiagnostics {
	if s == nil {
		return SessionDiagnostics{State: cast.StateIdle}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionDiagnostics{
		State:                 s.state,
		Connected:             s.conn != nil && s.transportID != "",
		Transport:             s.transportName,
		LastErrorCode:         s.lastErrorCode,
		LastDetailedErrorCode: s.lastDetailedErrorCode,
	}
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

// Active reports whether a session is actively playing or paused.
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
	s.mu.Lock()
	connected := s.conn != nil && s.transportID != ""
	sameDevice := connected && (req.Device.UDN == "" || s.device.UDN == "" || s.device.UDN == req.Device.UDN)
	s.mu.Unlock()
	if connected && !sameDevice {
		return cast.NewError("already_casting", "Already casting to another device.")
	}
	openedFresh := !connected
	if !connected {
		if err := s.Connect(ctx, req.Device); err != nil {
			return err
		}
	}
	return s.loadWithRollbackPolicy(ctx, req, openedFresh)
}

func startConn(ctx context.Context, conn vcast.Conn, host string, port int) error {
	if cs, ok := conn.(contextStarter); ok {
		return cs.StartContext(ctx, host, port)
	}
	return conn.Start(host, port)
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
	if s.conn != nil && s.transportID != "" {
		same := device.UDN == "" || s.device.UDN == "" || s.device.UDN == device.UDN
		s.mu.Unlock()
		if !same {
			return cast.NewError("already_casting", "Already casting to another device.")
		}
		return nil
	}
	if s.state != cast.StateIdle {
		s.mu.Unlock()
		return cast.NewError("already_casting", "Already casting to another device.")
	}
	existingConn := s.conn
	if existingConn != nil && device.UDN != "" && s.device.UDN != "" && s.device.UDN != device.UDN {
		// Switching to a different device when previously idle without an active app:
		// close the stale TLS socket first.
		oldCancel := s.cancelRead
		s.conn = nil
		s.cancelRead = nil
		s.failPendingLocked()
		s.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
		}
		_ = existingConn.Close()
		existingConn = nil
		s.mu.Lock()
	}
	s.device = device
	s.positionMS = 0
	s.durationMS = 0
	s.lastErrorCode = ""
	s.lastMessage = ""
	s.transportName = "IDLE"
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	s.loadSent = false
	s.loadRejected = false
	s.loadConfirmed = false
	s.failures = 0
	s.emptyPolls = 0
	s.mu.Unlock()

	s.cmd.Lock()
	if existingConn == nil {
		conn := s.factory()
		if conn == nil {
			s.cmd.Unlock()
			return cast.NewError("renderer_unreachable", "Could not open a connection to this device.")
		}
		var dialErr error
		backoff := dialRetryBackoff
		if s.reqTimeout() < 500*time.Millisecond {
			backoff = 20 * time.Millisecond
		}
		dialBudgets := [2]time.Duration{dialRetryTimeout1, dialRetryTimeout2}
		for attempt, budget := range dialBudgets {
			dialCtx, cancelDial := context.WithTimeout(ctx, budget)
			dialErr = startConn(dialCtx, conn, host, port)
			cancelDial()
			if dialErr == nil {
				break
			}
			s.logWarn("chromecast.connect.dial_failed", "attempt", attempt+1)
			if attempt == 0 && ctx.Err() == nil {
				select {
				case <-ctx.Done():
					dialErr = ctx.Err()
				case <-time.After(backoff):
				}
				if dialErr == ctx.Err() && ctx.Err() != nil {
					break
				}
				continue
			}
			break
		}
		if dialErr != nil {
			s.cmd.Unlock()
			return cast.NewError("renderer_unreachable", "Could not reach this device.")
		}
		readCtx, cancelRead := context.WithCancel(context.Background())
		s.mu.Lock()
		s.conn = conn
		s.cancelRead = cancelRead
		s.mu.Unlock()
		go s.readLoop(readCtx, conn)
	}

	if err := s.connectReceiver(ctx); err != nil {
		s.cmd.Unlock()
		s.logWarn("chromecast.connect.receiver_failed", "code", cast.ErrorCode(err))
		_ = s.rollback()
		return err
	}
	s.cmd.Unlock()
	s.mu.Lock()
	s.startedAt = s.now()
	s.lastUpdate = s.now()
	s.mu.Unlock()
	s.logInfo("chromecast.connect.ready")
	return nil
}

// Load hands one track to the already connected receiver without reconnecting.
// It seamlessly replaces media in-session across Idle, Active, and Paused states.
func (s *Session) Load(ctx context.Context, req cast.StartRequest) error {
	return s.loadWithRollbackPolicy(ctx, req, false)
}

func (s *Session) loadWithRollbackPolicy(ctx context.Context, req cast.StartRequest, rollbackOnReject bool) error {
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
	if req.Device.UDN != "" && s.device.UDN != "" && req.Device.UDN != s.device.UDN {
		s.mu.Unlock()
		return cast.NewError("already_casting", "Already casting to another device.")
	}
	s.loadGen++
	s.loadInFlight = true
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	s.positionMS = position
	s.durationMS = req.DurationMS
	s.loadSent = false
	s.loadRejected = false
	s.loadConfirmed = false
	s.failures = 0
	s.emptyPolls = 0
	s.mu.Unlock()

	s.resetPoller()
	s.cmd.Lock()
	if err := s.ensureReceiver(ctx); err != nil {
		s.mu.Lock()
		s.loadInFlight = false
		s.mu.Unlock()
		s.cmd.Unlock()
		if rollbackOnReject {
			_ = s.rollback()
		}
		return err
	}
	loadErr := s.load(ctx, req)
	s.mu.Lock()
	rejected := s.loadRejected
	sent := s.loadSent
	confirmed := s.loadConfirmed
	s.mu.Unlock()
	if loadErr != nil && sent && !confirmed && !rejected {
		// UI M66.13: Before rolling back an unconfirmed LOAD timeout, probe
		// GET_STATUS with a fresh bounded context to adopt live playback if the
		// TV actually started playing, or issue 1 clean recovery LOAD if idle.
		if recoverErr := s.verifyOrRecoverAfterLoadTimeout(req); recoverErr == nil {
			loadErr = nil
			confirmed = true
		} else {
			s.mu.Lock()
			rejected = s.loadRejected
			confirmed = s.loadConfirmed
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	s.loadInFlight = false
	s.mu.Unlock()
	if loadErr != nil {
		s.cmd.Unlock()
		s.logWarn("chromecast.load.failed", "code", cast.ErrorCode(loadErr), "rejected", rejected, "sent", sent)
		// Full rollback (STOP+CLOSE+conn.Close) only on initial Start() failure
		// or unconfirmed silent LOAD timeout (renderer_maybe_playing). When an
		// already-connected receiver explicitly rejects a track (LOAD_FAILED /
		// IDLE ERROR), keep the healthy receiver connected-idle so the user can
		// select another track immediately.
		if rollbackOnReject || (sent && !confirmed && !rejected) {
			if !s.rollback() {
				s.logWarn("chromecast.load.unconfirmed_stop", "code", "renderer_maybe_playing")
				return cast.NewError("renderer_maybe_playing", "The TV may still be playing. Stop it on the device or wait for it to finish.")
			}
			return loadErr
		}
		s.mu.Lock()
		s.state = cast.StateIdle
		s.transportName = "IDLE"
		s.lastUpdate = s.now()
		s.mu.Unlock()
		return loadErr
	}
	s.cmd.Unlock()

	s.mu.Lock()
	s.state = cast.StateActive
	if s.transportName != "BUFFERING" {
		s.transportName = "PLAYING"
	}
	if s.positionMS == 0 && position > 0 {
		s.positionMS = position
	}
	if s.durationMS <= 0 && req.DurationMS > 0 {
		s.durationMS = req.DurationMS
	}
	now := s.now()
	s.lastUpdate = now
	s.lastPoll = now
	s.loadCompletedAt = now
	device := s.device
	transportName := s.transportName
	posOut := s.positionMS
	durOut := s.durationMS
	s.ensurePollLoopLocked()
	s.mu.Unlock()
	s.logInfo("chromecast.load.started", "transport", transportName)
	s.emit(cast.Event{
		State:      cast.EventActive,
		DeviceName: device.Name,
		PositionMS: posOut,
		DurationMS: durOut,
		Transport:  transportName,
	})
	return nil
}

// Connected reports a live CASTV2 connection with an open receiver transport.
func (s *Session) Connected() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil && s.transportID != ""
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

func (s *Session) drainLaunchSignals() {
	for {
		select {
		case <-s.receiverCh:
		default:
			goto drainErr
		}
	}
drainErr:
	for {
		select {
		case <-s.launchErrCh:
		default:
			return
		}
	}
}

// connectReceiver connects to the receiver, launches the Default Media Receiver
// when needed (waking immediately on unsolicited RECEIVER_STATUS or LAUNCH_ERROR),
// and connects to its transport.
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
		s.drainLaunchSignals()
		if err := s.send(&vcast.LaunchRequest{
			PayloadHeader: vcast.LaunchHeader,
			AppId:         DefaultMediaReceiverAppID,
		}, receiverID, namespaceReceiver); err != nil {
			return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
		}
		deadline := s.now().Add(s.launchBudget())
		pollTicker := time.NewTicker(500 * time.Millisecond)
		defer pollTicker.Stop()
		for app == nil && s.now().Before(deadline) {
			remaining := deadline.Sub(s.now())
			if remaining <= 0 {
				break
			}
			select {
			case <-ctx.Done():
				return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
			case reason := <-s.launchErrCh:
				s.mu.Lock()
				s.lastErrorCode = "launch_error"
				s.lastDetailedErrorCode = 0
				s.mu.Unlock()
				msg := "This device could not start the media receiver."
				if reason != "" {
					msg = fmt.Sprintf("This device could not start the media receiver (%s).", reason)
				}
				return cast.NewError("renderer_launch_failed", msg)
			case next := <-s.receiverCh:
				if found := findDefaultReceiver(next); found != nil {
					app = found
				}
			case <-pollTicker.C:
				next, gerr := s.getReceiverStatus(ctx)
				if gerr == nil {
					if found := findDefaultReceiver(next); found != nil {
						app = found
					}
				}
			}
		}
	}
	if app == nil || strings.TrimSpace(app.TransportId) == "" {
		return cast.NewError("renderer_launch_failed", "This device could not start the media receiver.")
	}
	s.mu.Lock()
	s.transportID = app.TransportId
	s.receiverSessionID = app.SessionId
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
		s.mu.Lock()
		if app.SessionId != "" {
			s.receiverSessionID = app.SessionId
		}
		s.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	s.transportID = app.TransportId
	s.receiverSessionID = app.SessionId
	s.mu.Unlock()
	if err := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, app.TransportId, namespaceConnection); err != nil {
		return cast.NewError("renderer_unreachable", "Could not connect to the media receiver.")
	}
	return nil
}

type castImage struct {
	URL string `json:"url"`
}

type musicTrackMetadata struct {
	MetadataType int         `json:"metadataType"`
	Title        string      `json:"title,omitempty"`
	Artist       string      `json:"artist,omitempty"`
	AlbumName    string      `json:"albumName,omitempty"`
	AlbumArtist  string      `json:"albumArtist,omitempty"`
	Subtitle     string      `json:"subtitle,omitempty"`
	TrackNumber  int         `json:"trackNumber,omitempty"`
	Images       []castImage `json:"images,omitempty"`
}

type castMediaItem struct {
	ContentId   string             `json:"contentId"`
	ContentType string             `json:"contentType"`
	StreamType  string             `json:"streamType"`
	Duration    float64            `json:"duration,omitempty"`
	Metadata    musicTrackMetadata `json:"metadata"`
}

type castLoadMediaCommand struct {
	vcast.PayloadHeader
	Media       castMediaItem `json:"media"`
	CurrentTime float64       `json:"currentTime"`
	Autoplay    bool          `json:"autoplay"`
}

// load sends LOAD and waits for the receiver to reach PLAYING or BUFFERING.
// It inspects explicit LOAD_FAILED / LOAD_CANCELLED / INVALID_REQUEST /
// INVALID_PLAYER_STATE replies before decoding MEDIA_STATUS so real receiver
// errors surface their detailedErrorCode and reason.
func (s *Session) load(ctx context.Context, req cast.StartRequest) error {
	contentType := cast.InferAudioMIME(req.Track.MimeType, "", req.MediaURL)
	title := strings.TrimSpace(req.Track.Title)
	artist := strings.TrimSpace(req.Track.Artist)
	album := strings.TrimSpace(req.Track.Album)
	albumArtist := strings.TrimSpace(req.Track.AlbumArtist)
	subtitle := album
	if subtitle == "" {
		subtitle = artist
	}
	metadata := musicTrackMetadata{
		MetadataType: 3, // MusicTrack
		Title:        title,
		Artist:       artist,
		AlbumName:    album,
		AlbumArtist:  albumArtist,
		Subtitle:     subtitle,
	}
	if req.Track.TrackNumber > 0 {
		metadata.TrackNumber = req.Track.TrackNumber
	}
	if artURL := strings.TrimSpace(req.Track.ArtURL); artURL != "" {
		lowerArt := strings.ToLower(artURL)
		if strings.HasPrefix(lowerArt, "http://") || strings.HasPrefix(lowerArt, "https://") {
			metadata.Images = []castImage{{URL: artURL}}
		}
	}
	durMS := req.Track.DurationMS
	if durMS <= 0 {
		durMS = req.DurationMS
	}
	var durSec float64
	if durMS > 0 {
		durSec = float64(durMS) / 1000.0
	}
	posSec := float64(req.PositionMS) / 1000.0
	if posSec < 0 {
		posSec = 0
	}
	s.mu.Lock()
	s.loadSent = true
	s.mu.Unlock()
	load := &castLoadMediaCommand{
		PayloadHeader: vcast.LoadHeader,
		CurrentTime:   posSec,
		Autoplay:      true,
		Media: castMediaItem{
			ContentId:   req.MediaURL,
			ContentType: contentType,
			StreamType:  "BUFFERED",
			Duration:    durSec,
			Metadata:    metadata,
		},
	}
	lastErr := error(nil)
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 && ctx.Err() == nil {
			// On a cold-launched receiver the WebView may have refreshed its
			// transportId; verify and reconnect before issuing the retry LOAD.
			_ = s.ensureReceiver(ctx)
		}
		loadCtx, cancel := context.WithTimeout(ctx, s.loadBudget())
		msg, err := s.sendWait(loadCtx, load, s.transport(), namespaceMedia)
		cancel()
		if err != nil {
			lastErr = err
			if attempt == 0 && ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-time.After(300 * time.Millisecond):
				}
				continue
			}
			break
		}
		if rejectErr, errCode, detailedCode := parseLoadError(msg); rejectErr != nil {
			s.mu.Lock()
			s.loadRejected = true
			s.lastErrorCode = errCode
			s.lastDetailedErrorCode = detailedCode
			s.mu.Unlock()
			return rejectErr
		}
		status, derr := decodeMediaStatus(msg)
		if derr != nil || len(status) == 0 {
			lastErr = derr
			if attempt == 0 && ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-time.After(300 * time.Millisecond):
				}
				continue
			}
			break
		}
		media := status[0]
		s.adoptMedia(media)
		switch strings.ToUpper(strings.TrimSpace(media.PlayerState)) {
		case "PLAYING", "BUFFERING":
			s.mu.Lock()
			s.loadConfirmed = true
			s.activeMediaSessionID = media.MediaSessionId
			s.transportName = strings.ToUpper(strings.TrimSpace(media.PlayerState))
			s.lastErrorCode = ""
			s.lastDetailedErrorCode = 0
			s.mu.Unlock()
			return nil
		case "IDLE":
			reason := strings.TrimSpace(media.IdleReason)
			if attempt == 0 && ctx.Err() == nil {
				// A receiver that was just (re)launched can miss the first LOAD.
				select {
				case <-ctx.Done():
				case <-time.After(400 * time.Millisecond):
				}
				continue
			}
			s.mu.Lock()
			s.loadRejected = true
			s.lastErrorCode = "renderer_rejected_load"
			s.lastDetailedErrorCode = 0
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

// verifyOrRecoverAfterLoadTimeout probes GET_STATUS with a fresh bounded
// context after an unconfirmed LOAD timeout. If the TV actually started playing
// (PLAYING/BUFFERING), it adopts the live session immediately (zero error).
// If the TV is IDLE/empty with CC1AD845 still running, it runs one clean
// recovery LOAD after re-ensuring the receiver transport.
func (s *Session) verifyOrRecoverAfterLoadTimeout(req cast.StartRequest) error {
	probeBudget := s.reqTimeout()
	if probeBudget > 3*time.Second {
		probeBudget = 3 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), probeBudget)
	defer cancel()

	status, err := s.getMediaStatus(probeCtx)
	if err != nil {
		return err
	}
	if len(status) > 0 {
		media := status[0]
		ps := strings.ToUpper(strings.TrimSpace(media.PlayerState))
		if ps == "PLAYING" || ps == "BUFFERING" {
			s.adoptMedia(media)
			s.mu.Lock()
			s.loadConfirmed = true
			if media.MediaSessionId != 0 {
				s.activeMediaSessionID = media.MediaSessionId
			}
			s.transportName = ps
			s.lastErrorCode = ""
			s.lastDetailedErrorCode = 0
			s.mu.Unlock()
			s.logInfo("chromecast.load.adopted_live", "transport", ps)
			return nil
		}
		if ps != "IDLE" {
			// Unknown or test-synthetic non-CASTV2 state (e.g. FakeConn "STOPPED"):
			// cannot confirm either playing or cleanly idle.
			return errors.New("unconfirmed media state")
		}
	}

	// Receiver answered cleanly with IDLE or empty status: verify CC1AD845 is
	// alive and try one clean recovery LOAD.
	recvStatus, rerr := s.getReceiverStatus(probeCtx)
	if rerr != nil || findDefaultReceiver(recvStatus) == nil {
		return errors.New("receiver not running")
	}
	s.logInfo("chromecast.load.retry_after_idle_probe")
	retryBudget := s.loadBudget()
	if retryBudget > 10*time.Second {
		retryBudget = 10 * time.Second
	}
	retryCtx, cancelRetry := context.WithTimeout(context.Background(), retryBudget)
	defer cancelRetry()
	if err := s.ensureReceiver(retryCtx); err != nil {
		return err
	}
	return s.loadSingleAttempt(retryCtx, req)
}

func (s *Session) loadSingleAttempt(ctx context.Context, req cast.StartRequest) error {
	contentType := cast.InferAudioMIME(req.Track.MimeType, "", req.MediaURL)
	title := strings.TrimSpace(req.Track.Title)
	artist := strings.TrimSpace(req.Track.Artist)
	album := strings.TrimSpace(req.Track.Album)
	albumArtist := strings.TrimSpace(req.Track.AlbumArtist)
	subtitle := album
	if subtitle == "" {
		subtitle = artist
	}
	metadata := musicTrackMetadata{
		MetadataType: 3,
		Title:        title,
		Artist:       artist,
		AlbumName:    album,
		AlbumArtist:  albumArtist,
		Subtitle:     subtitle,
	}
	if req.Track.TrackNumber > 0 {
		metadata.TrackNumber = req.Track.TrackNumber
	}
	if artURL := strings.TrimSpace(req.Track.ArtURL); artURL != "" {
		lowerArt := strings.ToLower(artURL)
		if strings.HasPrefix(lowerArt, "http://") || strings.HasPrefix(lowerArt, "https://") {
			metadata.Images = []castImage{{URL: artURL}}
		}
	}
	durMS := req.Track.DurationMS
	if durMS <= 0 {
		durMS = req.DurationMS
	}
	var durSec float64
	if durMS > 0 {
		durSec = float64(durMS) / 1000.0
	}
	posSec := float64(req.PositionMS) / 1000.0
	if posSec < 0 {
		posSec = 0
	}
	load := &castLoadMediaCommand{
		PayloadHeader: vcast.LoadHeader,
		CurrentTime:   posSec,
		Autoplay:      true,
		Media: castMediaItem{
			ContentId:   req.MediaURL,
			ContentType: contentType,
			StreamType:  "BUFFERED",
			Duration:    durSec,
			Metadata:    metadata,
		},
	}
	msg, err := s.sendWait(ctx, load, s.transport(), namespaceMedia)
	if err != nil {
		return err
	}
	if rejectErr, errCode, detailedCode := parseLoadError(msg); rejectErr != nil {
		s.mu.Lock()
		s.loadRejected = true
		s.lastErrorCode = errCode
		s.lastDetailedErrorCode = detailedCode
		s.mu.Unlock()
		return rejectErr
	}
	status, derr := decodeMediaStatus(msg)
	if derr != nil || len(status) == 0 {
		return errors.New("empty recovery media status")
	}
	media := status[0]
	s.adoptMedia(media)
	ps := strings.ToUpper(strings.TrimSpace(media.PlayerState))
	if ps == "PLAYING" || ps == "BUFFERING" {
		s.mu.Lock()
		s.loadConfirmed = true
		if media.MediaSessionId != 0 {
			s.activeMediaSessionID = media.MediaSessionId
		}
		s.transportName = ps
		s.lastErrorCode = ""
		s.lastDetailedErrorCode = 0
		s.mu.Unlock()
		return nil
	}
	return errors.New("recovery load did not start playback")
}

func parseLoadError(msg *pb.CastMessage) (*cast.Error, string, int) {
	if msg == nil || msg.PayloadUtf8 == nil {
		return nil, "", 0
	}
	var head struct {
		Type              string `json:"type"`
		Reason            string `json:"reason"`
		DetailedErrorCode int    `json:"detailedErrorCode"`
	}
	if err := json.Unmarshal([]byte(*msg.PayloadUtf8), &head); err != nil {
		return nil, "", 0
	}
	kind := strings.ToUpper(strings.TrimSpace(head.Type))
	switch kind {
	case "LOAD_FAILED", "LOAD_CANCELLED", "INVALID_REQUEST", "INVALID_PLAYER_STATE":
		code := strings.ToLower(kind)
		reason := strings.TrimSpace(head.Reason)
		switch {
		case reason != "" && head.DetailedErrorCode != 0:
			return cast.NewError("renderer_rejected_load", fmt.Sprintf("This device rejected the track (%s, code %d).", reason, head.DetailedErrorCode)), code, head.DetailedErrorCode
		case head.DetailedErrorCode != 0:
			return cast.NewError("renderer_rejected_load", fmt.Sprintf("This device rejected the track (code %d).", head.DetailedErrorCode)), code, head.DetailedErrorCode
		case reason != "":
			return cast.NewError("renderer_rejected_load", fmt.Sprintf("This device rejected the track (%s).", reason)), code, 0
		default:
			return cast.NewError("renderer_rejected_load", fmt.Sprintf("This device rejected the track (%s).", kind)), code, 0
		}
	}
	return nil, "", 0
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

// Stop stops the receiver and closes the CASTV2 connection, returning the last
// known playback position.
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
	s.transportName = ""
	conn := s.conn
	s.conn = nil
	transport := s.transportID
	s.transportID = ""
	s.receiverSessionID = ""
	mediaSessionID := s.mediaSessionID
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	s.loadInFlight = false
	s.emptyPolls = 0
	cancelRead := s.cancelRead
	cancelPoll := s.cancelPoll
	done := s.pollDone
	s.cancelRead = nil
	s.cancelPoll = nil
	s.pollDone = nil
	s.pollRunning = false
	last := s.positionMS
	s.failPendingLocked()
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
// UI M66.13: if the session is connected but mediaSessionID drifted or state
// went stale, probes GET_STATUS once to re-adopt live playback, and retries
// once on INVALID_REQUEST / INVALID_MEDIA_SESSION_ID / INVALID_PLAYER_STATE.
func (s *Session) sendMedia(ctx context.Context, header vcast.PayloadHeader, positionMS int64) (*pb.CastMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	conn := s.conn
	transport := s.transportID
	state := s.state
	mediaSessionID := s.mediaSessionID
	s.mu.Unlock()
	if conn == nil || transport == "" {
		return nil, cast.NewError("no_session", "Nothing is casting right now.")
	}
	if state == cast.StateIdle || mediaSessionID == 0 {
		s.logInfo("chromecast.transport.resync_before_send", "action", header.Type)
		if !s.resyncMediaSession(ctx) {
			return nil, cast.NewError("no_session", "Nothing is casting right now.")
		}
		s.mu.Lock()
		transport = s.transportID
		mediaSessionID = s.mediaSessionID
		s.mu.Unlock()
		if transport == "" || mediaSessionID == 0 {
			return nil, cast.NewError("no_session", "Nothing is casting right now.")
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		req := &vcast.MediaHeader{PayloadHeader: header, MediaSessionId: mediaSessionID}
		if header.Type == vcast.SeekHeader.Type {
			req.CurrentTime = float32(positionMS) / 1000
		}
		callCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
		msg, err := s.sendWait(callCtx, req, transport, namespaceMedia)
		cancel()
		if err != nil {
			s.logWarn("chromecast.transport.failed", "action", header.Type, "attempt", attempt+1)
			return nil, cast.NewError("renderer_unreachable", "This device did not answer the control request.")
		}
		if rejectErr, errCode, _ := parseLoadError(msg); rejectErr != nil {
			s.logWarn("chromecast.transport.rejected", "action", header.Type, "code", errCode, "attempt", attempt+1)
			if attempt == 0 && (errCode == "invalid_request" || errCode == "invalid_player_state") {
				if s.resyncMediaSession(ctx) {
					s.mu.Lock()
					transport = s.transportID
					mediaSessionID = s.mediaSessionID
					s.mu.Unlock()
					if transport != "" && mediaSessionID != 0 {
						continue
					}
				}
			}
			return nil, rejectErr
		}
		return msg, nil
	}
	return nil, cast.NewError("renderer_unreachable", "This device did not answer the control request.")
}

// resyncMediaSession probes GET_STATUS once and adopts any active/paused/buffering
// media session, ensuring the poll loop is live.
func (s *Session) resyncMediaSession(ctx context.Context) bool {
	status, err := s.getMediaStatus(ctx)
	if err != nil || len(status) == 0 {
		return false
	}
	media := status[0]
	ps := strings.ToUpper(strings.TrimSpace(media.PlayerState))
	if ps != "PLAYING" && ps != "PAUSED" && ps != "BUFFERING" {
		return false
	}
	s.adoptMedia(media)
	s.mu.Lock()
	if media.MediaSessionId != 0 {
		s.activeMediaSessionID = media.MediaSessionId
	}
	if ps == "PAUSED" {
		s.state = cast.StatePaused
	} else {
		s.state = cast.StateActive
	}
	s.transportName = ps
	s.emptyPolls = 0
	s.ensurePollLoopLocked()
	s.mu.Unlock()
	return s.mediaSessionID != 0
}

// ensurePollLoopLocked guarantees a single pollLoop goroutine is running while
// the session is connected and active/paused. Caller MUST hold s.mu.
func (s *Session) ensurePollLoopLocked() {
	if s.conn == nil || s.state == cast.StateIdle || s.pollRunning {
		return
	}
	done := make(chan struct{})
	pollCtx, cancelPoll := context.WithCancel(context.Background())
	s.pollDone = done
	s.cancelPoll = cancelPoll
	s.pollRunning = true
	every := s.pollEvery
	go s.pollLoop(pollCtx, every, done)
}

// pollLoop samples the receiver until the session ends.
func (s *Session) pollLoop(ctx context.Context, every time.Duration, done chan struct{}) {
	defer func() {
		s.mu.Lock()
		if s.pollDone == done {
			s.pollRunning = false
			s.cancelPoll = nil
			s.pollDone = nil
		}
		s.mu.Unlock()
		close(done)
	}()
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

// pollOnce samples the receiver once. It returns false when the session ended
// or transitioned to connected-idle.
func (s *Session) pollOnce(ctx context.Context) bool {
	s.mu.Lock()
	inFlight := s.loadInFlight
	s.mu.Unlock()
	if inFlight {
		return true
	}

	callCtx, cancel := context.WithTimeout(ctx, s.reqTimeout())
	defer cancel()
	status, err := s.getMediaStatus(callCtx)
	if err != nil {
		s.mu.Lock()
		if s.conn == nil || s.reconnecting {
			s.mu.Unlock()
			return false
		}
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
		fallback := computeFallback(last, since, duration)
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
	if len(status) == 0 {
		if s.loadInFlight {
			s.mu.Unlock()
			return true
		}
		if s.postLoadGrace > 0 && !s.loadCompletedAt.IsZero() && s.now().Sub(s.loadCompletedAt) < s.postLoadGrace {
			s.mu.Unlock()
			return true
		}
		s.emptyPolls++
		empty := s.emptyPolls
		pos, dur, name := s.positionMS, s.durationMS, s.device.Name
		s.mu.Unlock()
		if empty < emptyMediaGracePolls {
			return true
		}
		// After 3 consecutive empty MEDIA_STATUS replies, verify whether CC1AD845
		// is still running before declaring the receiver gone.
		recvStatus, rerr := s.getReceiverStatus(callCtx)
		if rerr == nil && findDefaultReceiver(recvStatus) != nil {
			s.transitionConnectedIdle()
			return false
		}
		s.mu.Lock()
		s.transportID = ""
		s.receiverSessionID = ""
		s.mediaSessionID = 0
		s.activeMediaSessionID = 0
		s.emptyPolls = 0
		s.mu.Unlock()
		s.endTrack(cast.Event{
			State:       cast.EventEnded,
			DeviceName:  name,
			PositionMS:  pos,
			DurationMS:  dur,
			EndedReason: cast.EndedDevice,
		})
		return false
	}
	s.emptyPolls = 0
	s.mu.Unlock()
	s.handleMedia(status[0])
	return s.Active()
}

func computeFallback(last int64, since time.Duration, duration int64) int64 {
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
	return fallback
}

// transitionConnectedIdle stops media polling while keeping the healthy CASTV2
// TLS connection and receiver transport alive for subsequent LOAD calls, and
// notifies the UI so controls stay truthful.
func (s *Session) transitionConnectedIdle() {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = "IDLE"
	s.emptyPolls = 0
	s.lastUpdate = s.now()
	name := s.device.Name
	pos, dur := s.positionMS, s.durationMS
	cancelPoll := s.cancelPoll
	s.cancelPoll = nil
	s.pollRunning = false
	s.mu.Unlock()
	if cancelPoll != nil {
		cancelPoll()
	}
	s.logInfo("chromecast.session.connected_idle")
	s.emit(cast.Event{
		State:      cast.EventIdle,
		DeviceName: name,
		PositionMS: pos,
		DurationMS: dur,
		Transport:  "IDLE",
	})
}

// handleMedia applies one MEDIA_STATUS entry and emits changes.
func (s *Session) handleMedia(media vcast.Media) {
	s.mu.Lock()
	if s.loadInFlight {
		s.mu.Unlock()
		return
	}
	if s.activeMediaSessionID != 0 && media.MediaSessionId != 0 && media.MediaSessionId < s.activeMediaSessionID {
		// Late MEDIA_STATUS from an older superseded track: ignore so rapid
		// Next/Previous cannot trigger spurious track-end cascades.
		s.mu.Unlock()
		return
	}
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
		s.emptyPolls = 0
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.ensurePollLoopLocked()
		s.mu.Unlock()
		if changed {
			s.emit(cast.Event{State: cast.EventActive, DeviceName: name, PositionMS: position, DurationMS: duration, Transport: "PLAYING"})
		}
	case "PAUSED":
		s.mu.Lock()
		changed := s.state != cast.StatePaused || s.transportName != "PAUSED" || positionMoved
		s.state = cast.StatePaused
		s.transportName = "PAUSED"
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.ensurePollLoopLocked()
		s.mu.Unlock()
		if changed {
			s.emit(cast.Event{State: cast.EventPaused, DeviceName: name, PositionMS: position, DurationMS: duration, Transport: "PAUSED"})
		}
	case "BUFFERING":
		s.mu.Lock()
		changed := s.state != cast.StateActive || s.transportName != "BUFFERING"
		s.state = cast.StateActive
		s.transportName = "BUFFERING"
		s.emptyPolls = 0
		position, duration, name := s.positionMS, s.durationMS, s.device.Name
		s.ensurePollLoopLocked()
		s.mu.Unlock()
		if changed {
			s.emit(cast.Event{State: cast.EventActive, DeviceName: name, PositionMS: position, DurationMS: duration, Transport: "BUFFERING"})
		}
	case "IDLE":
		idleReason := strings.ToUpper(strings.TrimSpace(media.IdleReason))
		if idleReason == "" {
			// Transient empty idleReason during load/buffering handoff: absorb without
			// tearing down playback or closing the receiver.
			return
		}
		reason := cast.EndedDevice
		switch idleReason {
		case "FINISHED":
			reason = cast.EndedTrackEnd
		case "CANCELLED", "INTERRUPTED", "ERROR":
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
		// Keep the CASTV2 TLS connection alive while the receiver remains open
		// (only CLOSE or explicit Stop() tears down the socket).
		s.endTrack(ev)
	}
}

// endTrack finishes the current media but keeps the CASTV2 connection alive for
// the next LOAD.
func (s *Session) endTrack(ev cast.Event) {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = "IDLE"
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	if ev.PositionMS > 0 {
		s.positionMS = ev.PositionMS
	}
	s.lastUpdate = s.now()
	name := s.device.Name
	cancelPoll := s.cancelPoll
	s.cancelPoll = nil
	s.pollRunning = false
	s.mu.Unlock()
	if cancelPoll != nil {
		cancelPoll()
	}
	if ev.DeviceName == "" {
		ev.DeviceName = name
	}
	s.logInfo("chromecast.track.ended", "reason", ev.EndedReason)
	s.emit(ev)
}

// adoptMedia stores the receiver-reported session id, time and duration.
func (s *Session) adoptMedia(media vcast.Media) {
	position := int64(media.CurrentTime * 1000)
	if position < 0 {
		position = 0
	}
	ps := strings.ToUpper(strings.TrimSpace(media.PlayerState))
	s.mu.Lock()
	if media.MediaSessionId != 0 {
		s.mediaSessionID = media.MediaSessionId
		if s.activeMediaSessionID == 0 || s.loadInFlight ||
			(media.MediaSessionId > s.activeMediaSessionID && (ps == "PLAYING" || ps == "PAUSED" || ps == "BUFFERING")) {
			s.activeMediaSessionID = media.MediaSessionId
		}
	}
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

// endSession emits a terminal event and closes the connection.
func (s *Session) endSession(ev cast.Event) {
	s.mu.Lock()
	s.state = cast.StateIdle
	s.transportName = ""
	s.transportID = ""
	s.receiverSessionID = ""
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	s.loadInFlight = false
	s.emptyPolls = 0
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
	s.pollRunning = false
	name := s.device.Name
	s.failPendingLocked()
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
	s.transportID = ""
	receiverSessionID := s.receiverSessionID
	s.receiverSessionID = ""
	mediaSessionID := s.mediaSessionID
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	s.loadInFlight = false
	loadSent := s.loadSent
	loadRejected := s.loadRejected
	loadConfirmed := s.loadConfirmed
	conn := s.conn
	s.conn = nil
	cancelRead := s.cancelRead
	cancelPoll := s.cancelPoll
	s.cancelRead = nil
	s.cancelPoll = nil
	s.pollRunning = false
	s.mu.Unlock()

	stopped := true
	if conn != nil {
		if loadSent && !loadConfirmed && mediaSessionID == 0 && !loadRejected {
			// UI M66.13: LOAD never returned a mediaSessionId. Send receiver-level
			// STOP(sessionId) on receiver-0 so a responsive idle/stuck TV can
			// confirm CC1AD845 closed cleanly instead of false renderer_maybe_playing.
			stopped = s.stopReceiver(conn, receiverSessionID)
		} else {
			stopped = s.stopRemote(conn, transport, mediaSessionID)
		}
		if transport != "" {
			_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, transport, namespaceConnection)
		}
		_ = conn.Send(s.nextID(), &vcast.PayloadHeader{Type: "CLOSE"}, senderID, receiverID, namespaceConnection)
	}
	s.mu.Lock()
	s.failPendingLocked()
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
	return stopped
}

type receiverStopRequest struct {
	vcast.PayloadHeader
	SessionId string `json:"sessionId"`
}

// stopReceiver sends receiver-level STOP(sessionId) on receiver-0 and waits
// briefly for RECEIVER_STATUS confirming CC1AD845 is no longer running.
func (s *Session) stopReceiver(conn vcast.Conn, receiverSessionID string) bool {
	if conn == nil || strings.TrimSpace(receiverSessionID) == "" {
		return false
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
	req := &receiverStopRequest{
		PayloadHeader: vcast.PayloadHeader{Type: "STOP", RequestId: id},
		SessionId:     receiverSessionID,
	}
	if err := conn.Send(id, req, senderID, receiverID, namespaceReceiver); err != nil {
		return false
	}
	wait := 2 * time.Second
	if reqBudget := s.reqTimeout() * 2; reqBudget > 0 && reqBudget < wait {
		wait = reqBudget
	}
	select {
	case msg := <-reply:
		if msg == nil || msg.PayloadUtf8 == nil {
			return false
		}
		var resp vcast.ReceiverStatusResponse
		if err := json.Unmarshal([]byte(*msg.PayloadUtf8), &resp); err != nil {
			return false
		}
		if !strings.EqualFold(strings.TrimSpace(resp.Type), "RECEIVER_STATUS") {
			return false
		}
		confirmed := findDefaultReceiver(&resp) == nil
		s.logInfo("chromecast.rollback.receiver_stop", "confirmed", confirmed)
		return confirmed
	case <-time.After(wait):
		s.logWarn("chromecast.rollback.receiver_stop_timeout")
		return false
	}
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
		if msg == nil {
			return false
		}
		status, err := decodeMediaStatus(msg)
		if err != nil || len(status) == 0 {
			return true
		}
		return strings.EqualFold(strings.TrimSpace(status[0].PlayerState), "IDLE")
	case <-time.After(1500 * time.Millisecond):
		return false
	}
}

// readLoop dispatches every CASTV2 message for the session lifetime and detects
// unexpected transport EOF / heartbeat timeouts immediately.
func (s *Session) readLoop(ctx context.Context, conn vcast.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-conn.MsgChan():
			if !ok {
				if ctx.Err() == nil {
					go s.handleUnexpectedDisconnect(conn)
				}
				return
			}
			s.dispatch(msg)
		}
	}
}

// handleUnexpectedDisconnect cleans up a dropped socket, attempts 1 bounded
// reconnect (3 s dial + GET_STATUS to re-adopt running CC1AD845), and emits
// EventLost if the receiver is unreachable.
func (s *Session) handleUnexpectedDisconnect(dropped vcast.Conn) {
	if dropped == nil {
		return
	}
	s.mu.Lock()
	if s.conn != dropped || s.reconnecting {
		s.mu.Unlock()
		return
	}
	s.reconnecting = true
	wasState := s.state
	device := s.device
	lastPos := s.positionMS
	since := s.now().Sub(s.lastPoll)
	duration := s.durationMS
	timeout := s.reconnectTimeout
	s.conn = nil
	oldCancelRead := s.cancelRead
	s.cancelRead = nil
	s.failPendingLocked()
	s.mu.Unlock()

	if oldCancelRead != nil {
		oldCancelRead()
	}
	_ = dropped.Close()

	reconnected := false
	if host, port, err := splitCastAddr(device.Addr); err == nil {
		s.cmd.Lock()
		newConn := s.factory()
		if newConn != nil && newConn != dropped {
			dialCtx, cancelDial := context.WithTimeout(context.Background(), timeout)
			derr := startConn(dialCtx, newConn, host, port)
			if derr == nil {
				readCtx, cancelRead := context.WithCancel(context.Background())
				s.mu.Lock()
				s.conn = newConn
				s.cancelRead = cancelRead
				s.mu.Unlock()
				go s.readLoop(readCtx, newConn)

				if serr := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, receiverID, namespaceConnection); serr == nil {
					if status, gerr := s.getReceiverStatus(dialCtx); gerr == nil {
						if app := findDefaultReceiver(status); app != nil {
							s.mu.Lock()
							s.transportID = app.TransportId
							s.receiverSessionID = app.SessionId
							s.mu.Unlock()
							if cerr := s.send(&vcast.PayloadHeader{Type: "CONNECT"}, app.TransportId, namespaceConnection); cerr == nil {
								reconnected = true
								if wasState != cast.StateIdle {
									if ms, merr := s.getMediaStatus(dialCtx); merr == nil && len(ms) > 0 {
										s.adoptMedia(ms[0])
										ps := strings.ToUpper(strings.TrimSpace(ms[0].PlayerState))
										s.mu.Lock()
										switch ps {
										case "PAUSED":
											s.state = cast.StatePaused
											s.transportName = "PAUSED"
										case "PLAYING", "BUFFERING":
											s.state = cast.StateActive
											s.transportName = ps
										}
										s.mu.Unlock()
									}
								}
							}
						}
					}
				}
				if !reconnected {
					s.mu.Lock()
					if s.conn == newConn {
						s.conn = nil
						s.cancelRead = nil
						s.failPendingLocked()
					}
					s.mu.Unlock()
					cancelRead()
					_ = newConn.Close()
				}
			}
			cancelDial()
		}
		s.cmd.Unlock()
	}

	s.mu.Lock()
	s.reconnecting = false
	var emitEv *cast.Event
	if reconnected && s.state != cast.StateIdle {
		// UI M66.13: pollLoop may have exited while s.reconnecting was true.
		// Restart it under the single-owner invariant and push a fresh sync event.
		s.ensurePollLoopLocked()
		evState := cast.EventActive
		if s.state == cast.StatePaused {
			evState = cast.EventPaused
		}
		emitEv = &cast.Event{
			State:      evState,
			DeviceName: s.device.Name,
			PositionMS: s.positionMS,
			DurationMS: s.durationMS,
			Transport:  s.transportName,
		}
	}
	s.mu.Unlock()
	if reconnected {
		s.logInfo("chromecast.reconnect.succeeded", "resumed_active", emitEv != nil)
		if emitEv != nil {
			s.emit(*emitEv)
		}
		return
	}
	s.logWarn("chromecast.reconnect.failed", "code", "renderer_lost")

	fallback := lastPos
	if wasState == cast.StateActive {
		fallback = computeFallback(lastPos, since, duration)
	}
	s.endSession(cast.Event{
		State:      cast.EventLost,
		DeviceName: device.Name,
		PositionMS: fallback,
		DurationMS: duration,
		ErrorCode:  "renderer_lost",
		Message:    "Lost the cast device.",
		FallbackMS: fallback,
	})
}

// dispatch routes a reply to its waiter or handles unsolicited protocol events
// (CLOSE, LAUNCH_ERROR, RECEIVER_STATUS, MEDIA_STATUS).
func (s *Session) dispatch(msg *pb.CastMessage) {
	if msg == nil || msg.PayloadUtf8 == nil {
		return
	}
	body := []byte(*msg.PayloadUtf8)
	var head struct {
		Type      string `json:"type"`
		RequestID int    `json:"requestId"`
		Reason    string `json:"reason"`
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

	ns := msg.GetNamespace()
	src := msg.GetSourceId()
	switch strings.ToUpper(strings.TrimSpace(head.Type)) {
	case "CLOSE":
		if ns == "" || ns == namespaceConnection {
			s.handleCloseMessage(src)
		}
	case "LAUNCH_ERROR":
		reason := strings.TrimSpace(head.Reason)
		select {
		case s.launchErrCh <- reason:
		default:
		}
	case "RECEIVER_STATUS":
		var resp vcast.ReceiverStatusResponse
		if err := json.Unmarshal(body, &resp); err == nil {
			s.handleReceiverStatus(&resp)
		}
	case "MEDIA_STATUS":
		var resp vcast.MediaStatusResponse
		if err := json.Unmarshal(body, &resp); err == nil {
			if len(resp.Status) > 0 {
				s.handleMedia(resp.Status[0])
			}
		}
	}
}

func (s *Session) handleCloseMessage(sourceID string) {
	s.mu.Lock()
	conn := s.conn
	transportID := s.transportID
	wasActive := s.state != cast.StateIdle
	pos, dur, name := s.positionMS, s.durationMS, s.device.Name
	if sourceID == receiverID {
		s.mu.Unlock()
		go s.handleUnexpectedDisconnect(conn)
		return
	}
	if transportID != "" && sourceID == transportID {
		s.transportID = ""
		s.receiverSessionID = ""
		s.mediaSessionID = 0
		s.activeMediaSessionID = 0
		s.mu.Unlock()
		s.logInfo("chromecast.receiver.closed")
		if wasActive {
			s.endTrack(cast.Event{
				State:       cast.EventEnded,
				DeviceName:  name,
				PositionMS:  pos,
				DurationMS:  dur,
				EndedReason: cast.EndedDevice,
			})
		}
		return
	}
	s.mu.Unlock()
}

func (s *Session) handleReceiverStatus(resp *vcast.ReceiverStatusResponse) {
	if resp == nil {
		return
	}
	// Wake any connectReceiver launch waiter immediately.
	select {
	case s.receiverCh <- resp:
	default:
		select {
		case <-s.receiverCh:
		default:
		}
		select {
		case s.receiverCh <- resp:
		default:
		}
	}

	app := findDefaultReceiver(resp)
	s.mu.Lock()
	if s.transportID == "" {
		s.mu.Unlock()
		return
	}
	if app != nil {
		if app.TransportId != "" && app.TransportId != s.transportID {
			s.transportID = app.TransportId
		}
		if app.SessionId != "" {
			s.receiverSessionID = app.SessionId
		}
		s.mu.Unlock()
		return
	}
	// Default Media Receiver exited or was preempted by another app on the TV.
	s.transportID = ""
	s.receiverSessionID = ""
	s.mediaSessionID = 0
	s.activeMediaSessionID = 0
	wasActive := s.state != cast.StateIdle
	pos, dur, name := s.positionMS, s.durationMS, s.device.Name
	s.mu.Unlock()
	if wasActive {
		s.endTrack(cast.Event{
			State:       cast.EventEnded,
			DeviceName:  name,
			PositionMS:  pos,
			DurationMS:  dur,
			EndedReason: cast.EndedDevice,
		})
	}
}

func (s *Session) failPendingLocked() {
	for id, ch := range s.pending {
		select {
		case ch <- nil:
		default:
		}
		delete(s.pending, id)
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
		if msg == nil {
			return nil, errors.New("connection closed")
		}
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
		return "", 0, errors.New("non-LAN address")
	}
	port := defaultCastPort
	if portText != "" {
		n, perr := strconv.Atoi(portText)
		if perr != nil || n <= 0 || n > 65535 {
			return "", 0, errors.New("invalid port")
		}
		port = n
	}
	return addr.Unmap().String(), port, nil
}
