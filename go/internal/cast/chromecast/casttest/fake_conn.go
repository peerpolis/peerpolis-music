// Package casttest provides the hermetic CASTV2 connection double used by the
// UI M66.1 tests. It is imported only by tests.
package casttest

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"
	pb "github.com/vishen/go-chromecast/cast/proto"
)

// Sent is one recorded CASTV2 request.
type Sent struct {
	Type          string
	SourceID      string
	DestinationID string
	Namespace     string
	RequestID     int
	Payload       map[string]any
}

// FakeConn is a scripted cast.Conn. It answers CONNECT, GET_STATUS, LAUNCH,
// LOAD and the media controls, and records every request for assertions.
type FakeConn struct {
	mu          sync.Mutex
	sent        []Sent
	replies     chan *pb.CastMessage
	repliesOpen bool
	started     bool
	closed      bool

	appID          string
	transportID    string
	sessionID      string
	playerState    string
	idleReason     string
	currentTime    float64
	duration       float64
	mediaSessionID int
	mediaPolls     int

	lastURL         string
	lastContentType string
	lastMetadata    map[string]any

	// Modes.
	FailLaunch   bool
	RejectLoad   bool
	NeverPlaying bool
	Silent       bool
	// SilentOnLoad accepts the connection and the receiver status but never
	// replies to LOAD (the receiver may still start playing).
	SilentOnLoad bool
	// ReceiverClosed simulates the Default Media Receiver closing while idle.
	ReceiverClosed bool
	// RejectLoadOnce rejects exactly one LOAD, then accepts the retry.
	RejectLoadOnce bool
	// LoadFailedCode / LoadFailedReason cause LOAD to reply with LOAD_FAILED.
	LoadFailedCode   int
	LoadFailedReason string
	// LaunchErrorReason causes LAUNCH to reply with LAUNCH_ERROR.
	LaunchErrorReason string
	// EmptyMediaPolls causes the next N media GET_STATUS calls to return status:[].
	EmptyMediaPolls int
	// StartErr, when non-nil, is returned by Start.
	StartErr error
	// DialFailCount fails the first N Start calls before succeeding.
	DialFailCount int
	// LaunchDelay delays RECEIVER_STATUS after LAUNCH (simulates cold TV boot).
	LaunchDelay time.Duration
	// LoadSilentThenPlaying drops the direct LOAD reply while transitioning the
	// receiver into PLAYING so a subsequent GET_STATUS discovers live playback.
	LoadSilentThenPlaying bool
	// ConfirmReceiverStop makes receiver-0 STOP(sessionId) close CC1AD845 and
	// reply with RECEIVER_STATUS without applications.
	ConfirmReceiverStop bool
	// ReturnZeroMediaSessionOnLoad returns mediaSessionId=0 on the next LOAD reply.
	ReturnZeroMediaSessionOnLoad bool
	// FailMediaOnceInvalidSession replies INVALID_REQUEST to the next PAUSE/PLAY/SEEK.
	FailMediaOnceInvalidSession bool
}

// NewFakeConn builds a fake connection in the STOPPED state.
func NewFakeConn() *FakeConn {
	return &FakeConn{
		replies:     make(chan *pb.CastMessage, 64),
		repliesOpen: true,
		playerState: "STOPPED",
		duration:    240,
	}
}

// Start implements cast.Conn.
func (f *FakeConn) Start(string, int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.DialFailCount > 0 {
		f.DialFailCount--
		return errors.New("transient dial failure")
	}
	if f.StartErr != nil {
		return f.StartErr
	}
	f.started = true
	return nil
}

// MsgChan implements cast.Conn.
func (f *FakeConn) MsgChan() chan *pb.CastMessage { return f.replies }

// Close implements cast.Conn. The channel is intentionally left open: the
// session ends its read loop through its own context, which keeps a concurrent
// Send from panicking on a closed channel.
func (f *FakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// SetDebug implements cast.Conn.
func (f *FakeConn) SetDebug(bool) {}

// LocalAddr implements cast.Conn.
func (f *FakeConn) LocalAddr() (string, error) { return "127.0.0.1", nil }

// RemoteAddr implements cast.Conn.
func (f *FakeConn) RemoteAddr() (string, error) { return "192.168.1.60", nil }

// RemotePort implements cast.Conn.
func (f *FakeConn) RemotePort() (string, error) { return "8009", nil }

// Send implements cast.Conn.
func (f *FakeConn) Send(requestID int, payload vcast.Payload, sourceID, destinationID, namespace string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	kind, _ := body["type"].(string)

	f.mu.Lock()
	f.sent = append(f.sent, Sent{
		Type:          kind,
		SourceID:      sourceID,
		DestinationID: destinationID,
		Namespace:     namespace,
		RequestID:     requestID,
		Payload:       body,
	})
	closed := f.closed
	silent := f.Silent
	f.mu.Unlock()
	if closed {
		return errors.New("connection closed")
	}
	if silent {
		return nil
	}
	if kind == "LOAD" && f.SilentOnLoad {
		return nil
	}
	if kind == "LOAD" && f.LoadSilentThenPlaying {
		f.mu.Lock()
		media, _ := body["media"].(map[string]any)
		f.lastURL, _ = media["contentId"].(string)
		f.lastContentType, _ = media["contentType"].(string)
		f.lastMetadata, _ = media["metadata"].(map[string]any)
		f.mediaSessionID++
		if current, ok := body["currentTime"].(float64); ok {
			f.currentTime = current
		}
		f.playerState = "PLAYING"
		f.idleReason = ""
		f.mu.Unlock()
		return nil
	}

	switch kind {
	case "CONNECT", "CLOSE":
		return nil
	case "GET_STATUS":
		if destinationID == "receiver-0" {
			f.push(f.receiverStatus(requestID))
		} else {
			f.mu.Lock()
			f.mediaPolls++
			empty := f.EmptyMediaPolls > 0
			if empty {
				f.EmptyMediaPolls--
			}
			transportID := f.transportID
			f.mu.Unlock()
			if empty {
				f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", map[string]any{
					"type":      "MEDIA_STATUS",
					"requestId": requestID,
					"status":    []any{},
				}))
			} else {
				f.push(f.mediaStatus(requestID))
			}
		}
	case "LAUNCH":
		f.mu.Lock()
		launchErr := f.LaunchErrorReason
		delay := f.LaunchDelay
		failLaunch := f.FailLaunch
		if launchErr == "" && !failLaunch && delay <= 0 {
			f.appID = "CC1AD845"
			f.transportID = "transport-1"
			f.sessionID = "session-1"
			f.ReceiverClosed = false
		}
		f.mu.Unlock()
		if launchErr != "" {
			f.push(castMessageWithMeta("receiver-0", "sender-0", "urn:x-cast:com.google.cast.receiver", map[string]any{
				"type":      "LAUNCH_ERROR",
				"requestId": requestID,
				"reason":    launchErr,
			}))
		} else if delay > 0 && !failLaunch {
			go func(reqID int, wait time.Duration) {
				time.Sleep(wait)
				f.mu.Lock()
				if f.closed {
					f.mu.Unlock()
					return
				}
				f.appID = "CC1AD845"
				f.transportID = "transport-1"
				f.sessionID = "session-1"
				f.ReceiverClosed = false
				f.mu.Unlock()
				f.push(f.receiverStatus(reqID))
			}(requestID, delay)
		} else {
			f.push(f.receiverStatus(requestID))
		}
	case "LOAD":
		f.mu.Lock()
		loadFailedCode := f.LoadFailedCode
		loadFailedReason := f.LoadFailedReason
		transportID := f.transportID
		if loadFailedCode != 0 || loadFailedReason != "" {
			f.mu.Unlock()
			payload := map[string]any{
				"type":      "LOAD_FAILED",
				"requestId": requestID,
			}
			if loadFailedCode != 0 {
				payload["detailedErrorCode"] = loadFailedCode
			}
			if loadFailedReason != "" {
				payload["reason"] = loadFailedReason
			}
			f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", payload))
			return nil
		}
		media, _ := body["media"].(map[string]any)
		f.lastURL, _ = media["contentId"].(string)
		f.lastContentType, _ = media["contentType"].(string)
		f.lastMetadata, _ = media["metadata"].(map[string]any)
		f.mediaSessionID++
		zeroSessionReply := f.ReturnZeroMediaSessionOnLoad
		if zeroSessionReply {
			f.ReturnZeroMediaSessionOnLoad = false
		}
		if current, ok := body["currentTime"].(float64); ok {
			f.currentTime = current
		}
		if f.RejectLoad {
			f.playerState = "IDLE"
			f.idleReason = "ERROR"
		} else if f.RejectLoadOnce {
			f.RejectLoadOnce = false
			f.playerState = "IDLE"
			f.idleReason = "ERROR"
		} else if f.NeverPlaying {
			f.playerState = "BUFFERING"
			f.idleReason = ""
		} else if zeroSessionReply {
			f.playerState = "BUFFERING"
			f.idleReason = ""
		} else {
			f.playerState = "PLAYING"
			f.idleReason = ""
		}
		dur := f.duration
		cur := f.currentTime
		st := f.playerState
		f.mu.Unlock()
		if zeroSessionReply {
			status := vcast.MediaStatusResponse{
				PayloadHeader: vcast.PayloadHeader{Type: "MEDIA_STATUS", RequestId: requestID},
				Status: []vcast.Media{{
					MediaSessionId: 0,
					PlayerState:    st,
					CurrentTime:    float32(cur),
					Media:          vcast.MediaItem{Duration: float32(dur)},
				}},
			}
			f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", status))
			return nil
		}
		f.push(f.mediaStatus(requestID))
	case "PAUSE":
		f.mu.Lock()
		failInvalid := f.FailMediaOnceInvalidSession
		if failInvalid {
			f.FailMediaOnceInvalidSession = false
		}
		transportID := f.transportID
		f.mu.Unlock()
		if failInvalid {
			f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", map[string]any{
				"type":      "INVALID_REQUEST",
				"requestId": requestID,
				"reason":    "INVALID_MEDIA_SESSION_ID",
			}))
			return nil
		}
		f.setState("PAUSED", "")
		f.push(f.mediaStatus(requestID))
	case "PLAY":
		f.mu.Lock()
		failInvalid := f.FailMediaOnceInvalidSession
		if failInvalid {
			f.FailMediaOnceInvalidSession = false
		}
		transportID := f.transportID
		f.mu.Unlock()
		if failInvalid {
			f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", map[string]any{
				"type":      "INVALID_REQUEST",
				"requestId": requestID,
				"reason":    "INVALID_MEDIA_SESSION_ID",
			}))
			return nil
		}
		f.setState("PLAYING", "")
		f.push(f.mediaStatus(requestID))
	case "SEEK":
		f.mu.Lock()
		failInvalid := f.FailMediaOnceInvalidSession
		if failInvalid {
			f.FailMediaOnceInvalidSession = false
		}
		transportID := f.transportID
		if !failInvalid {
			if current, ok := body["currentTime"].(float64); ok {
				f.currentTime = current
			}
		}
		f.mu.Unlock()
		if failInvalid {
			f.push(castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", map[string]any{
				"type":      "INVALID_REQUEST",
				"requestId": requestID,
				"reason":    "INVALID_MEDIA_SESSION_ID",
			}))
			return nil
		}
		f.push(f.mediaStatus(requestID))
	case "STOP":
		if destinationID == "receiver-0" {
			f.mu.Lock()
			confirm := f.ConfirmReceiverStop
			if confirm {
				f.appID = ""
				f.transportID = ""
				f.sessionID = ""
				f.playerState = "IDLE"
				f.idleReason = "CANCELLED"
			}
			f.mu.Unlock()
			if confirm {
				f.push(f.receiverStatus(requestID))
			}
			return nil
		}
		f.setState("IDLE", "CANCELLED")
		f.push(f.mediaStatus(requestID))
	default:
		// Unknown payloads are ignored; the session never sends one.
	}
	return nil
}

func (f *FakeConn) setState(state, reason string) {
	f.mu.Lock()
	f.playerState = state
	f.idleReason = reason
	f.mu.Unlock()
}

// SetState forces a player state (tests simulate end-of-track and stop).
func (f *FakeConn) SetState(state, reason string) { f.setState(state, reason) }

// SetReceiverClosed simulates the receiver app closing while the session idles.
func (f *FakeConn) SetReceiverClosed(closed bool) {
	f.mu.Lock()
	f.ReceiverClosed = closed
	f.mu.Unlock()
}

// SetSilent stops replying (tests simulate a vanished device).
func (f *FakeConn) SetSilent(silent bool) {
	f.mu.Lock()
	f.Silent = silent
	f.mu.Unlock()
}

// SetCurrentTime forces the reported position in seconds.
func (f *FakeConn) SetCurrentTime(seconds float64) {
	f.mu.Lock()
	f.currentTime = seconds
	f.mu.Unlock()
}

// SetEmptyMediaPolls configures the next n media GET_STATUS calls to return status:[].
func (f *FakeConn) SetEmptyMediaPolls(n int) {
	f.mu.Lock()
	f.EmptyMediaPolls = n
	f.mu.Unlock()
}

// MediaSessionID returns the current mediaSessionId.
func (f *FakeConn) MediaSessionID() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mediaSessionID
}

// SetMediaSessionID overrides the reported mediaSessionId (tests).
func (f *FakeConn) SetMediaSessionID(id int) {
	f.mu.Lock()
	f.mediaSessionID = id
	f.mu.Unlock()
}

// MediaStatusPollCount returns the number of media GET_STATUS polls received.
func (f *FakeConn) MediaStatusPollCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mediaPolls
}

// SetRunningReceiver seeds CC1AD845 as already running (for reconnect tests).
func (f *FakeConn) SetRunningReceiver(transportID, sessionID string) {
	f.mu.Lock()
	f.appID = "CC1AD845"
	f.transportID = transportID
	f.sessionID = sessionID
	f.ReceiverClosed = false
	f.mu.Unlock()
}

// PushRaw injects an unsolicited CASTV2 message onto MsgChan().
func (f *FakeConn) PushRaw(sourceID, destinationID, namespace string, payload any) {
	f.push(castMessageWithMeta(sourceID, destinationID, namespace, payload))
}

// SimulateEOF closes MsgChan() to simulate an unexpected TLS EOF / dead socket.
func (f *FakeConn) SimulateEOF() {
	f.mu.Lock()
	if f.repliesOpen {
		f.repliesOpen = false
		close(f.replies)
	}
	f.mu.Unlock()
}

func (f *FakeConn) push(msg *pb.CastMessage) {
	if msg == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.repliesOpen {
		return
	}
	select {
	case f.replies <- msg:
	default:
	}
}

func (f *FakeConn) receiverStatus(requestID int) *pb.CastMessage {
	f.mu.Lock()
	appID, transportID, sessionID := f.appID, f.transportID, f.sessionID
	closed := f.ReceiverClosed
	f.mu.Unlock()
	if closed {
		appID, transportID, sessionID = "", "", ""
	}
	status := vcast.ReceiverStatusResponse{
		PayloadHeader: vcast.PayloadHeader{Type: "RECEIVER_STATUS", RequestId: requestID},
	}
	if appID != "" {
		status.Status.Applications = []vcast.Application{{AppId: appID, TransportId: transportID, SessionId: sessionID}}
	}
	return castMessageWithMeta("receiver-0", "sender-0", "urn:x-cast:com.google.cast.receiver", status)
}

func (f *FakeConn) mediaStatus(requestID int) *pb.CastMessage {
	f.mu.Lock()
	state, reason, current, duration := f.playerState, f.idleReason, f.currentTime, f.duration
	sessionID := f.mediaSessionID
	transportID := f.transportID
	f.mu.Unlock()
	if sessionID == 0 {
		sessionID = 1
	}
	status := vcast.MediaStatusResponse{
		PayloadHeader: vcast.PayloadHeader{Type: "MEDIA_STATUS", RequestId: requestID},
		Status: []vcast.Media{{
			MediaSessionId: sessionID,
			PlayerState:    state,
			CurrentTime:    float32(current),
			IdleReason:     reason,
			Media:          vcast.MediaItem{Duration: float32(duration)},
		}},
	}
	return castMessageWithMeta(transportID, "sender-0", "urn:x-cast:com.google.cast.media", status)
}

func castMessage(payload any) *pb.CastMessage {
	return castMessageWithMeta("", "", "", payload)
}

func castMessageWithMeta(sourceID, destinationID, namespace string, payload any) *pb.CastMessage {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	text := string(raw)
	protocol := pb.CastMessage_CASTV2_1_0
	payloadType := pb.CastMessage_STRING
	msg := &pb.CastMessage{
		ProtocolVersion: &protocol,
		PayloadType:     &payloadType,
		PayloadUtf8:     &text,
	}
	if sourceID != "" {
		s := sourceID
		msg.SourceId = &s
	}
	if destinationID != "" {
		d := destinationID
		msg.DestinationId = &d
	}
	if namespace != "" {
		ns := namespace
		msg.Namespace = &ns
	}
	return msg
}

// Sent returns a copy of the recorded requests.
func (f *FakeConn) Sent() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Sent, len(f.sent))
	copy(out, f.sent)
	return out
}

// Types returns the recorded request types in order.
func (f *FakeConn) Types() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.sent))
	for _, sent := range f.sent {
		out = append(out, sent.Type)
	}
	return out
}

// Find returns the first recorded request of the given type.
func (f *FakeConn) Find(kind string) (Sent, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, sent := range f.sent {
		if sent.Type == kind {
			return sent, true
		}
	}
	return Sent{}, false
}

// URL returns the last loaded content id.
func (f *FakeConn) URL() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastURL
}

// ContentType returns the last loaded content type.
func (f *FakeConn) ContentType() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastContentType
}

// Metadata returns the last loaded media metadata.
func (f *FakeConn) Metadata() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]any, len(f.lastMetadata))
	for key, value := range f.lastMetadata {
		out[key] = value
	}
	return out
}

// CurrentTime returns the last reported position in seconds.
func (f *FakeConn) CurrentTime() float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.currentTime
}

// Started reports whether Start was called.
func (f *FakeConn) Started() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started
}

// Closed reports whether Close was called.
func (f *FakeConn) Closed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}
