package cast

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultSOAPTimeout bounds one AVTransport action.
	DefaultSOAPTimeout = 4 * time.Second
	maxSOAPResponse    = 64 << 10
)

// AVTransport is the typed AVTransport:1 client for one renderer.
type AVTransport struct {
	ControlURL  string
	ServiceType string
	Client      *http.Client
}

// NewAVTransport builds a transport for one discovered device.
func NewAVTransport(controlURL, serviceType string) *AVTransport {
	if strings.TrimSpace(serviceType) == "" {
		serviceType = avTransportPrefix + "1"
	}
	return &AVTransport{
		ControlURL:  controlURL,
		ServiceType: serviceType,
		Client:      NewHTTPClient(DefaultSOAPTimeout),
	}
}

// SetAVTransportURI points the renderer at one media URL with DIDL metadata.
func (t *AVTransport) SetAVTransportURI(ctx context.Context, mediaURL, metadata string) error {
	_, err := t.call(ctx, "SetAVTransportURI", [][2]string{
		{"InstanceID", "0"},
		{"CurrentURI", mediaURL},
		{"CurrentURIMetaData", metadata},
	})
	return err
}

// Play starts or resumes playback.
func (t *AVTransport) Play(ctx context.Context) error {
	_, err := t.call(ctx, "Play", [][2]string{{"InstanceID", "0"}, {"Speed", "1"}})
	return err
}

// Pause pauses playback.
func (t *AVTransport) Pause(ctx context.Context) error {
	_, err := t.call(ctx, "Pause", [][2]string{{"InstanceID", "0"}})
	return err
}

// Stop stops playback and releases the current URI.
func (t *AVTransport) Stop(ctx context.Context) error {
	_, err := t.call(ctx, "Stop", [][2]string{{"InstanceID", "0"}})
	return err
}

// Seek seeks by absolute media time (REL_TIME).
func (t *AVTransport) Seek(ctx context.Context, positionMS int64) error {
	_, err := t.call(ctx, "Seek", [][2]string{
		{"InstanceID", "0"},
		{"Unit", "REL_TIME"},
		{"Target", FormatClock(positionMS)},
	})
	return err
}

// GetTransportInfo returns the CurrentTransportState.
func (t *AVTransport) GetTransportInfo(ctx context.Context) (string, error) {
	args, err := t.call(ctx, "GetTransportInfo", [][2]string{{"InstanceID", "0"}})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(args["CurrentTransportState"]), nil
}

// GetPositionInfo returns the current position and track duration in ms.
func (t *AVTransport) GetPositionInfo(ctx context.Context) (positionMS, durationMS int64, err error) {
	args, err := t.call(ctx, "GetPositionInfo", [][2]string{{"InstanceID", "0"}})
	if err != nil {
		return 0, 0, err
	}
	positionMS, _ = ParseClock(args["RelTime"])
	durationMS, _ = ParseClock(args["TrackDuration"])
	return positionMS, durationMS, nil
}

// call performs one SOAP action and returns its response arguments.
func (t *AVTransport) call(ctx context.Context, action string, args [][2]string) (map[string]string, error) {
	client := t.Client
	if client == nil {
		client = NewHTTPClient(DefaultSOAPTimeout)
	}
	body := Envelope(t.ServiceType, action, args)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.ControlURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("cast: build %s request: %w", action, err)
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", `"`+t.ServiceType+"#"+action+`"`)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cast: %s failed: %w", action, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSOAPResponse+1))
	if err != nil {
		return nil, fmt.Errorf("cast: read %s response: %w", action, err)
	}
	if len(data) > maxSOAPResponse {
		return nil, fmt.Errorf("cast: %s response exceeds size limit", action)
	}
	values, fault, perr := ParseSOAPResponse(data)
	if fault != nil {
		return nil, fault
	}
	if perr != nil {
		return nil, fmt.Errorf("cast: %s: %w", action, perr)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cast: %s returned http %d", action, resp.StatusCode)
	}
	return values, nil
}

// FormatClock renders a position as the HH:MM:SS form REL_TIME expects. The
// seconds are floored so a renderer can never skip audio.
func FormatClock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, (total%3600)/60, total%60)
}

// ParseClock parses "H:MM:SS", "HH:MM:SS" or "HH:MM:SS.mmm" into milliseconds.
func ParseClock(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "NOT_IMPLEMENTED") {
		return 0, false
	}
	if dot := strings.IndexByte(value, '.'); dot >= 0 {
		value = value[:dot]
	}
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return 0, false
	}
	hours, err := strconv.Atoi(parts[0])
	if err != nil || hours < 0 {
		return 0, false
	}
	minutes, err := strconv.Atoi(parts[1])
	if err != nil || minutes < 0 || minutes > 59 {
		return 0, false
	}
	seconds, err := strconv.Atoi(parts[2])
	if err != nil || seconds < 0 || seconds > 59 {
		return 0, false
	}
	return int64(hours)*3_600_000 + int64(minutes)*60_000 + int64(seconds)*1_000, true
}
