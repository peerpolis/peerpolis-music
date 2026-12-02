package metadata

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	MinScrobbleDurationMS = 30_000
	MaxScrobbleThreshold  = 240_000 // 4 minutes
	maxScrobbleAttempts   = 8
	defaultRetryBackoff   = 30 * time.Second
	maxRetryBackoff       = 6 * time.Hour
)

// ScrobbleTrack carries canonical track metadata for Now Playing & Scrobble submissions.
type ScrobbleTrack struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Artist        string `json:"artist"`
	Track         string `json:"track"`
	Album         string `json:"album,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

// ScrobbleRecordResult reports whether a play met eligibility and how many providers were queued.
type ScrobbleRecordResult struct {
	Eligible bool                       `json:"eligible"`
	Enqueued int                        `json:"enqueued"`
	Reason   string                     `json:"reason,omitempty"`
	Stats    library.ScrobbleQueueStats `json:"stats"`
}

// ScrobbleFlushResult reports the result of flushing queued scrobbles.
type ScrobbleFlushResult struct {
	Attempted       int                        `json:"attempted"`
	Sent            int                        `json:"sent"`
	Retried         int                        `json:"retried"`
	Failed          int                        `json:"failed"`
	DeferredOffline bool                       `json:"deferred_offline,omitempty"`
	Stats           library.ScrobbleQueueStats `json:"stats"`
}

// ScrobbleStatus exposes safe scrobbling status without ever returning raw tokens or secrets.
type ScrobbleStatus struct {
	ListenBrainzEnabled    bool                       `json:"listenbrainz_enabled"`
	ListenBrainzConfigured bool                       `json:"listenbrainz_configured"`
	LastFMEnabled          bool                       `json:"lastfm_enabled"`
	LastFMConfigured       bool                       `json:"lastfm_configured"`
	Offline                bool                       `json:"offline"`
	Queue                  library.ScrobbleQueueStats `json:"queue"`
}

// ScrobblerOptions configures a pure-Go Scrobbler.
type ScrobblerOptions struct {
	ListenBrainzBaseURL string
	LastFMBaseURL       string
	HTTPClient          *RateLimitedHTTPClient
	Store               *library.ScrobbleStore
	Settings            config.ScrobbleSettings
	IsOffline           func() bool
	BaseRetryBackoff    time.Duration
	Clock               func() time.Time
}

// Scrobbler handles standard eligibility checks, non-blocking Now Playing updates,
// persistence-first SQLite scrobble queuing, and exponential backoff delivery to
// ListenBrainz and optional Last.fm.
type Scrobbler struct {
	mu          sync.RWMutex
	lbBaseURL   string
	lfmBaseURL  string
	http        *RateLimitedHTTPClient
	store       *library.ScrobbleStore
	settings    config.ScrobbleSettings
	isOfflineFn func() bool
	baseBackoff time.Duration
	now         func() time.Time
}

// NewScrobbler creates a pure-Go Scrobbler.
func NewScrobbler(opts ScrobblerOptions) *Scrobbler {
	def := DefaultEndpoints()
	lbURL := strings.TrimRight(strings.TrimSpace(opts.ListenBrainzBaseURL), "/")
	if lbURL == "" {
		lbURL = def.ListenBrainz
	}
	lfmURL := strings.TrimRight(strings.TrimSpace(opts.LastFMBaseURL), "/")
	if lfmURL == "" {
		lfmURL = def.LastFM
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = NewRateLimitedHTTPClient("", nil)
	}
	backoff := opts.BaseRetryBackoff
	if backoff <= 0 {
		backoff = defaultRetryBackoff
	}
	clock := opts.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &Scrobbler{
		lbBaseURL:   lbURL,
		lfmBaseURL:  lfmURL,
		http:        httpClient,
		store:       opts.Store,
		settings:    opts.Settings,
		isOfflineFn: opts.IsOffline,
		baseBackoff: backoff,
		now:         clock,
	}
}

// UpdateSettings atomically updates scrobbling provider credentials/toggles.
func (s *Scrobbler) UpdateSettings(cfg config.ScrobbleSettings) {
	s.mu.Lock()
	s.settings = cfg
	s.mu.Unlock()
}

// IsScrobbleEligible enforces standard scrobble rules:
// track duration >= 30s AND played >= 50% of duration OR >= 240s.
func IsScrobbleEligible(durationMS, playedMS int64) bool {
	if durationMS < MinScrobbleDurationMS {
		return false
	}
	half := durationMS / 2
	return playedMS >= half || playedMS >= MaxScrobbleThreshold
}

// ComputeLastFMSignature computes the deterministic Last.fm API MD5 signature.
// Keys are sorted alphabetically excluding "format" and "callback", concatenated as key+value,
// followed by apiSecret, then MD5-hashed as lowercase hex.
func ComputeLastFMSignature(params map[string]string, apiSecret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		lk := strings.ToLower(k)
		if lk == "format" || lk == "callback" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(params[k])
	}
	b.WriteString(apiSecret)

	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (s *Scrobbler) offline() bool {
	s.mu.RLock()
	fn := s.isOfflineFn
	s.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return false
}

func (s *Scrobbler) getSettings() config.ScrobbleSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func listenBrainzConfigured(cfg config.ScrobbleSettings) bool {
	return cfg.ListenBrainzEnabled && strings.TrimSpace(cfg.ListenBrainzToken) != ""
}

func lastFMConfigured(cfg config.ScrobbleSettings) bool {
	return cfg.LastFMEnabled &&
		strings.TrimSpace(cfg.LastFMAPIKey) != "" &&
		strings.TrimSpace(cfg.LastFMAPISecret) != "" &&
		strings.TrimSpace(cfg.LastFMSessionKey) != ""
}

// NowPlaying sends best-effort "Now Playing" updates to configured providers when online.
func (s *Scrobbler) NowPlaying(ctx context.Context, track ScrobbleTrack) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.offline() {
		return nil
	}
	track.Artist = strings.TrimSpace(track.Artist)
	track.Track = strings.TrimSpace(track.Track)
	if track.Artist == "" || track.Track == "" {
		return nil
	}

	cfg := s.getSettings()
	var errs []string
	if listenBrainzConfigured(cfg) {
		if err := s.sendListenBrainz(ctx, cfg.ListenBrainzToken, "playing_now", track, 0); err != nil {
			errs = append(errs, "listenbrainz: "+err.Error())
		}
	}
	if lastFMConfigured(cfg) {
		if err := s.sendLastFMNowPlaying(ctx, cfg, track); err != nil {
			errs = append(errs, "lastfm: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// RecordPlay validates scrobble eligibility, persists eligible scrobbles into SQLite scrobble_queue
// first, and triggers a non-blocking flush when online.
func (s *Scrobbler) RecordPlay(ctx context.Context, track ScrobbleTrack, playedMS, listenedAtUnix int64) (ScrobbleRecordResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.store == nil {
		return ScrobbleRecordResult{}, errors.New("scrobble store is not initialized")
	}

	var res ScrobbleRecordResult
	if !IsScrobbleEligible(track.DurationMS, playedMS) {
		stats, _ := s.store.Stats(ctx)
		res.Eligible = false
		res.Reason = "track did not meet scrobble eligibility (>= 30s and >= 50% or >= 240s played)"
		res.Stats = stats
		return res, nil
	}

	track.Artist = strings.TrimSpace(track.Artist)
	track.Track = strings.TrimSpace(track.Track)
	if track.Artist == "" || track.Track == "" {
		return res, errors.New("scrobble requires artist and track")
	}
	if listenedAtUnix <= 0 {
		listenedAtUnix = s.now().UTC().Unix()
	}

	cfg := s.getSettings()
	res.Eligible = true

	if listenBrainzConfigured(cfg) {
		if _, err := s.store.Enqueue(ctx, library.ScrobbleRecord{
			Provider:      library.ScrobbleProviderListenBrainz,
			RecordingMBID: strings.TrimSpace(track.RecordingMBID),
			Artist:        track.Artist,
			Track:         track.Track,
			Album:         strings.TrimSpace(track.Album),
			DurationMS:    track.DurationMS,
			ListenedAt:    listenedAtUnix,
		}); err != nil {
			return res, err
		}
		res.Enqueued++
	}
	if lastFMConfigured(cfg) {
		if _, err := s.store.Enqueue(ctx, library.ScrobbleRecord{
			Provider:      library.ScrobbleProviderLastFM,
			RecordingMBID: strings.TrimSpace(track.RecordingMBID),
			Artist:        track.Artist,
			Track:         track.Track,
			Album:         strings.TrimSpace(track.Album),
			DurationMS:    track.DurationMS,
			ListenedAt:    listenedAtUnix,
		}); err != nil {
			return res, err
		}
		res.Enqueued++
	}

	if res.Enqueued > 0 && !s.offline() {
		_, _ = s.Flush(ctx)
	}

	stats, _ := s.store.Stats(ctx)
	res.Stats = stats
	return res, nil
}

// Flush attempts to deliver all due pending scrobbles from SQLite scrobble_queue,
// scheduling exponential backoff retries on transient failures.
func (s *Scrobbler) Flush(ctx context.Context) (ScrobbleFlushResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.store == nil {
		return ScrobbleFlushResult{}, errors.New("scrobble store is not initialized")
	}

	if s.offline() {
		stats, _ := s.store.Stats(ctx)
		return ScrobbleFlushResult{
			DeferredOffline: true,
			Stats:           stats,
		}, nil
	}

	now := s.now().UTC()
	due, err := s.store.ListDuePending(ctx, now.Unix(), 50)
	if err != nil {
		return ScrobbleFlushResult{}, err
	}

	cfg := s.getSettings()
	var res ScrobbleFlushResult
	for _, rec := range due {
		if ctx.Err() != nil {
			break
		}
		res.Attempted++

		tr := ScrobbleTrack{
			RecordingMBID: rec.RecordingMBID,
			Artist:        rec.Artist,
			Track:         rec.Track,
			Album:         rec.Album,
			DurationMS:    rec.DurationMS,
		}

		var (
			sendErr   error
			permanent bool
		)
		switch rec.Provider {
		case library.ScrobbleProviderListenBrainz:
			if !listenBrainzConfigured(cfg) {
				// Keep queued until user re-enables/configures ListenBrainz.
				continue
			}
			sendErr = s.sendListenBrainz(ctx, cfg.ListenBrainzToken, "single", tr, rec.ListenedAt)
			permanent = isPermanentHTTPScrobbleError(sendErr)
		case library.ScrobbleProviderLastFM:
			if !lastFMConfigured(cfg) {
				continue
			}
			sendErr, permanent = s.sendLastFMScrobble(ctx, cfg, tr, rec.ListenedAt)
		default:
			sendErr = fmt.Errorf("unsupported provider %q", rec.Provider)
			permanent = true
		}

		if sendErr == nil {
			_ = s.store.MarkSent(ctx, rec.ID)
			res.Sent++
			continue
		}

		nextAttempts := rec.Attempts + 1
		if nextAttempts >= maxScrobbleAttempts {
			permanent = true
		}
		var nextRetry int64
		if !permanent {
			delay := s.retryBackoffForAttempt(rec.Attempts)
			nextRetry = now.Add(delay).Unix()
			res.Retried++
		} else {
			res.Failed++
		}
		_ = s.store.RecordFailure(ctx, rec.ID, sanitizeScrobbleErr(sendErr, cfg), nextRetry, permanent)
	}

	stats, _ := s.store.Stats(ctx)
	res.Stats = stats
	return res, nil
}

// Status returns safe provider configuration flags and SQLite queue metrics.
func (s *Scrobbler) Status(ctx context.Context) (ScrobbleStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := s.getSettings()
	var qStats library.ScrobbleQueueStats
	if s.store != nil {
		st, err := s.store.Stats(ctx)
		if err != nil {
			return ScrobbleStatus{}, err
		}
		qStats = st
	}
	return ScrobbleStatus{
		ListenBrainzEnabled:    cfg.ListenBrainzEnabled,
		ListenBrainzConfigured: listenBrainzConfigured(cfg),
		LastFMEnabled:          cfg.LastFMEnabled,
		LastFMConfigured:       lastFMConfigured(cfg),
		Offline:                s.offline(),
		Queue:                  qStats,
	}, nil
}

func (s *Scrobbler) retryBackoffForAttempt(attempts int) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	shift := attempts
	if shift > 10 {
		shift = 10
	}
	d := s.baseBackoff << shift
	if d > maxRetryBackoff {
		return maxRetryBackoff
	}
	return d
}

func (s *Scrobbler) sendListenBrainz(ctx context.Context, token, listenType string, track ScrobbleTrack, listenedAt int64) error {
	addInfo := map[string]any{
		"media_player": "PeerPolis Music",
	}
	if strings.TrimSpace(track.RecordingMBID) != "" {
		addInfo["recording_mbid"] = strings.TrimSpace(track.RecordingMBID)
	}
	if track.DurationMS > 0 {
		addInfo["duration_ms"] = track.DurationMS
	}

	trackMeta := map[string]any{
		"artist_name":     track.Artist,
		"track_name":      track.Track,
		"additional_info": addInfo,
	}
	if strings.TrimSpace(track.Album) != "" {
		trackMeta["release_name"] = strings.TrimSpace(track.Album)
	}

	entry := map[string]any{
		"track_metadata": trackMeta,
	}
	if listenType == "single" && listenedAt > 0 {
		entry["listened_at"] = listenedAt
	}

	payload := map[string]any{
		"listen_type": listenType,
		"payload":     []map[string]any{entry},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := s.lbBaseURL + "/1/submit-listens"
	headers := map[string]string{
		"Authorization": "Token " + strings.TrimSpace(token),
	}
	_, err = s.http.Post(ctx, endpoint, "application/json", body, headers)
	return err
}

func (s *Scrobbler) sendLastFMNowPlaying(ctx context.Context, cfg config.ScrobbleSettings, track ScrobbleTrack) error {
	params := map[string]string{
		"method":  "track.updateNowPlaying",
		"artist":  track.Artist,
		"track":   track.Track,
		"api_key": strings.TrimSpace(cfg.LastFMAPIKey),
		"sk":      strings.TrimSpace(cfg.LastFMSessionKey),
	}
	if strings.TrimSpace(track.Album) != "" {
		params["album"] = strings.TrimSpace(track.Album)
	}
	if track.DurationMS > 0 {
		params["duration"] = strconv.FormatInt(track.DurationMS/1000, 10)
	}
	err, _ := s.postLastFM(ctx, params, strings.TrimSpace(cfg.LastFMAPISecret))
	return err
}

func (s *Scrobbler) sendLastFMScrobble(ctx context.Context, cfg config.ScrobbleSettings, track ScrobbleTrack, listenedAt int64) (error, bool) {
	params := map[string]string{
		"method":    "track.scrobble",
		"artist":    track.Artist,
		"track":     track.Track,
		"timestamp": strconv.FormatInt(listenedAt, 10),
		"api_key":   strings.TrimSpace(cfg.LastFMAPIKey),
		"sk":        strings.TrimSpace(cfg.LastFMSessionKey),
	}
	if strings.TrimSpace(track.Album) != "" {
		params["album"] = strings.TrimSpace(track.Album)
	}
	if strings.TrimSpace(track.RecordingMBID) != "" {
		params["mbid"] = strings.TrimSpace(track.RecordingMBID)
	}
	if track.DurationMS > 0 {
		params["duration"] = strconv.FormatInt(track.DurationMS/1000, 10)
	}
	return s.postLastFM(ctx, params, strings.TrimSpace(cfg.LastFMAPISecret))
}

func (s *Scrobbler) postLastFM(ctx context.Context, params map[string]string, apiSecret string) (error, bool) {
	sig := ComputeLastFMSignature(params, apiSecret)
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	form.Set("api_sig", sig)
	form.Set("format", "json")

	resp, err := s.http.Post(ctx, s.lfmBaseURL+"/", "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	if err != nil {
		return err, isPermanentHTTPScrobbleError(err)
	}

	var lfmErr struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
	}
	if len(resp.Body) > 0 && json.Unmarshal(resp.Body, &lfmErr) == nil && lfmErr.Error != 0 {
		// Last.fm transient codes: 11 (service offline), 16 (temporary), 29 (rate limit)
		isPermanent := lfmErr.Error == 4 || lfmErr.Error == 9 || lfmErr.Error == 10 || lfmErr.Error == 26
		return fmt.Errorf("last.fm error %d: %s", lfmErr.Error, strings.TrimSpace(lfmErr.Message)), isPermanent
	}
	return nil, false
}

func isPermanentHTTPScrobbleError(err error) bool {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == 400 || statusErr.StatusCode == 401 || statusErr.StatusCode == 403
	}
	return false
}

func sanitizeScrobbleErr(err error, cfg config.ScrobbleSettings) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, secret := range []string{
		cfg.ListenBrainzToken,
		cfg.LastFMAPIKey,
		cfg.LastFMAPISecret,
		cfg.LastFMSessionKey,
	} {
		s := strings.TrimSpace(secret)
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[REDACTED]")
		}
	}
	return msg
}
