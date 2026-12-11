// Package casttest provides the hermetic fake renderer used by the UI M66 tests.
//
// It is a normal package (not a _test.go file) so both go/internal/cast and
// go/internal/app tests can inject the same double, but it is imported only by
// tests. No production code depends on it.
package casttest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
)

// Call is one recorded SOAP action.
type Call struct {
	Action string
	Args   map[string]string
	At     time.Time
}

// Mode configures the fake renderer's failure behaviour.
type Mode struct {
	// FailSeekFirst rejects the first Seek with UPnP 701, then accepts.
	FailSeekFirst bool
	// RejectSeek always rejects Seek with UPnP 711.
	RejectSeek bool
	// NeverPlaying keeps reporting TRANSITIONING after Play.
	NeverPlaying bool
	// Slow delays every SOAP response.
	Slow time.Duration
}

// Renderer is a fake MediaRenderer: description XML + AVTransport SOAP.
type Renderer struct {
	Server *httptest.Server

	mu         sync.Mutex
	calls      []Call
	state      string
	positionMS int64
	durationMS int64
	uri        string
	mode       Mode
	seekTried  bool
	closed     bool
}

// NewRenderer starts a fake renderer on a loopback httptest server.
func NewRenderer() *Renderer {
	r := &Renderer{state: "STOPPED", durationMS: 240_000}
	mux := http.NewServeMux()
	mux.HandleFunc("/desc.xml", r.handleDescription)
	mux.HandleFunc("/ctl/avt", r.handleControl)
	r.Server = httptest.NewServer(mux)
	return r
}

// Close shuts the fake server down.
func (r *Renderer) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.Server.Close()
}

// Vanish simulates the device disappearing from the network.
func (r *Renderer) Vanish() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.Server.Close()
}

// SetMode replaces the failure mode.
func (r *Renderer) SetMode(m Mode) {
	r.mu.Lock()
	r.mode = m
	r.mu.Unlock()
}

// UDN returns the fake device's UDN.
func (r *Renderer) UDN() string { return "uuid:5f0a0d2e-1111-4a2b-9c3d-000000000001" }

// Name returns the fake friendly name.
func (r *Renderer) Name() string { return "Living Room TV" }

// Device returns the discovered device pointing at this server.
func (r *Renderer) Device() cast.Device {
	return cast.Device{
		UDN:            r.UDN(),
		Name:           r.Name(),
		Model:          "Fake Bravia",
		IP:             "127.0.0.1",
		DescriptionURL: r.Server.URL + "/desc.xml",
		ControlURL:     r.Server.URL + "/ctl/avt",
		ServiceType:    "urn:schemas-upnp-org:service:AVTransport:1",
		LastSeen:       time.Now(),
		MaxAge:         30 * time.Minute,
	}
}

// SSDPResponse returns the discovery reply that points at this server.
func (r *Renderer) SSDPResponse() cast.SSDPResponse {
	return cast.SSDPResponse{
		Location: r.Server.URL + "/desc.xml",
		ST:       cast.MediaRendererST,
		USN:      r.UDN() + "::" + cast.MediaRendererST,
		UDN:      r.UDN(),
		Server:   "Linux/6 UPnP/1.0 FakeRenderer/1.0",
		MaxAge:   30 * time.Minute,
	}
}

// SetPosition updates the reported position (tests advance playback).
func (r *Renderer) SetPosition(ms int64) {
	r.mu.Lock()
	r.positionMS = ms
	r.mu.Unlock()
}

// SetTransportState forces a transport state (tests simulate STOPPED etc.).
func (r *Renderer) SetTransportState(state string) {
	r.mu.Lock()
	r.state = state
	r.mu.Unlock()
}

// SetDuration updates the reported track duration.
func (r *Renderer) SetDuration(ms int64) {
	r.mu.Lock()
	r.durationMS = ms
	r.mu.Unlock()
}

// Calls returns a copy of the recorded calls.
func (r *Renderer) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Call, len(r.calls))
	copy(out, r.calls)
	return out
}

// Actions returns the recorded action names in order.
func (r *Renderer) Actions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.calls))
	for _, c := range r.calls {
		out = append(out, c.Action)
	}
	return out
}

// PlayCount counts Play actions.
func (r *Renderer) PlayCount() int {
	n := 0
	for _, a := range r.Actions() {
		if a == "Play" {
			n++
		}
	}
	return n
}

// Find returns the first recorded call for action.
func (r *Renderer) Find(action string) (Call, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if c.Action == action {
			return c, true
		}
	}
	return Call{}, false
}

// URI returns the last CurrentURI accepted.
func (r *Renderer) URI() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.uri
}

func (r *Renderer) handleDescription(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	fmt.Fprintf(w, `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>%s</friendlyName>
    <manufacturer>PeerPolis Tests</manufacturer>
    <modelName>Fake Bravia</modelName>
    <UDN>%s</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/scpd/avt.xml</SCPDURL>
        <controlURL>/ctl/avt</controlURL>
        <eventSubURL>/evt/avt</eventSubURL>
      </service>
    </serviceList>
  </device>
</root>`, r.Name(), r.UDN())
}

func (r *Renderer) handleControl(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	action := cast.ParseSOAPAction(req.Header.Get("SOAPACTION"))
	if action == "" {
		http.Error(w, "missing SOAPACTION", http.StatusBadRequest)
		return
	}
	body := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := req.Body.Read(buf)
		if n > 0 {
			body = append(body, buf[:n]...)
		}
		if err != nil {
			break
		}
		if len(body) > 64<<10 {
			break
		}
	}
	args, _, err := cast.ParseSOAPResponse(body)
	if err != nil {
		args = map[string]string{}
	}

	r.mu.Lock()
	mode := r.mode
	if mode.Slow > 0 {
		r.mu.Unlock()
		time.Sleep(mode.Slow)
		r.mu.Lock()
	}
	r.calls = append(r.calls, Call{Action: action, Args: args, At: time.Now()})
	closed := r.closed
	r.mu.Unlock()
	if closed {
		// The listener is already closed; the client sees a transport error.
		return
	}

	switch action {
	case "SetAVTransportURI":
		r.mu.Lock()
		r.uri = args["CurrentURI"]
		r.state = "STOPPED"
		r.positionMS = 0
		r.seekTried = false
		r.mu.Unlock()
		writeAction(w, action, "")
	case "Seek":
		r.mu.Lock()
		reject := mode.RejectSeek
		failFirst := mode.FailSeekFirst && !r.seekTried
		r.seekTried = true
		if !reject && !failFirst {
			if ms, ok := cast.ParseClock(args["Target"]); ok {
				r.positionMS = ms
			}
		}
		r.mu.Unlock()
		switch {
		case reject:
			writeFault(w, 711, "Illegal seek target")
		case failFirst:
			writeFault(w, 701, "Transition not available")
		default:
			writeAction(w, action, "")
		}
	case "Play":
		r.mu.Lock()
		never := mode.NeverPlaying
		if never {
			r.state = "TRANSITIONING"
		} else {
			r.state = "PLAYING"
		}
		r.mu.Unlock()
		writeAction(w, action, "")
	case "Pause":
		r.mu.Lock()
		r.state = "PAUSED_PLAYBACK"
		r.mu.Unlock()
		writeAction(w, action, "")
	case "Stop":
		r.mu.Lock()
		r.state = "STOPPED"
		r.mu.Unlock()
		writeAction(w, action, "")
	case "GetTransportInfo":
		r.mu.Lock()
		state := r.state
		r.mu.Unlock()
		writeAction(w, action, "<CurrentTransportState>"+state+"</CurrentTransportState>"+
			"<CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>")
	case "GetPositionInfo":
		r.mu.Lock()
		pos, dur := r.positionMS, r.durationMS
		r.mu.Unlock()
		writeAction(w, action, "<Track>1</Track><TrackDuration>"+cast.FormatClock(dur)+"</TrackDuration>"+
			"<TrackURI></TrackURI><RelTime>"+cast.FormatClock(pos)+"</RelTime><AbsTime>"+cast.FormatClock(pos)+"</AbsTime>")
	default:
		writeFault(w, 401, "Invalid Action")
	}
}

func writeAction(w http.ResponseWriter, action, inner string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">%s</u:%sResponse></s:Body></s:Envelope>`, action, inner, action)
}

func writeFault(w http.ResponseWriter, code int, description string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.WriteHeader(http.StatusInternalServerError)
	fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>%s</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code, description)
}

// Searcher is a fake cast.Searcher returning canned replies.
type Searcher struct {
	Responses []cast.SSDPResponse
	Err       error
	Windows   []time.Duration
	mu        sync.Mutex
}

// Add appends one canned SSDP response.
func (s *Searcher) Add(resp cast.SSDPResponse) {
	s.mu.Lock()
	s.Responses = append(s.Responses, resp)
	s.mu.Unlock()
}

// Search implements cast.Searcher.
func (s *Searcher) Search(_ context.Context, window time.Duration) ([]cast.SSDPResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Windows = append(s.Windows, window)
	if s.Err != nil {
		return nil, s.Err
	}
	return append([]cast.SSDPResponse(nil), s.Responses...), nil
}

// WindowsSeen returns the discovery windows requested.
func (s *Searcher) WindowsSeen() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.Windows...)
}

// Count returns the number of canned replies.
func (s *Searcher) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Responses)
}
