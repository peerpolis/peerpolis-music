package metadata

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

const (
	MinScrobbleDurationMS = 30_000
	MaxScrobbleThreshold  = 240_000 // 4 minutes
	maxScrobbleAttempts   = 8
	defaultRetryBackoff   = 30 * time.Second
	maxRetryBackoff       = 6 * time.Hour
	// rateLimitBackoffFloor is used when Last.fm answers 29 (per-IP rate limit) or
	// the HTTP call returns 429: backing off for seconds would only burn more quota.
	rateLimitBackoffFloor = 15 * time.Minute
	// flushDueLimit bounds how many due rows one Flush pass considers. Last.fm rows
	// are then submitted in batches of maxLastFMScrobblesPerBatch.
	flushDueLimit = 200
)

// Deferred flush reasons reported instead of an error.
const (
	DeferredOffline            = "offline"
	DeferredSessionExpired     = "auth_expired"
	DeferredCredentialDead     = "credential_dead"
	DeferredSecretsUnavailable = "secrets_unavailable"
	DeferredKeyringNoConsent   = "keyring_unavailable"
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
	Ignored         int                        `json:"ignored,omitempty"`
	Batches         int                        `json:"batches,omitempty"`
	Orphaned        int                        `json:"orphaned,omitempty"`
	DeferredOffline bool                       `json:"deferred_offline,omitempty"`
	DeferredReason  string                     `json:"deferred_reason,omitempty"`
	Stats           library.ScrobbleQueueStats `json:"stats"`
}

// RequestBudget reports how many provider requests this process issued. It is a
// diagnostic for the shared-credential quota in the API terms, not a limiter.
type RequestBudget struct {
	Requests int64  `json:"requests"`
	Since    string `json:"since,omitempty"`
}

// ScrobbleStatus exposes safe scrobbling status without ever returning raw tokens or secrets.
type ScrobbleStatus struct {
	// Flat fields kept for compatibility with the UI Milestone 7 payload.
	ListenBrainzEnabled    bool                       `json:"listenbrainz_enabled"`
	ListenBrainzConfigured bool                       `json:"listenbrainz_configured"`
	LastFMEnabled          bool                       `json:"lastfm_enabled"`
	LastFMConfigured       bool                       `json:"lastfm_configured"`
	Offline                bool                       `json:"offline"`
	Queue                  library.ScrobbleQueueStats `json:"queue"`

	// UI Milestone 79 surfaces.
	LastFM        LastFMStatusView       `json:"lastfm"`
	ListenBrainz  ListenBrainzStatusView `json:"listenbrainz"`
	Keyring       secretstore.Status     `json:"keyring"`
	RequestBudget RequestBudget          `json:"request_budget"`
}

// ScrobblerOptions configures a pure-Go Scrobbler.
type ScrobblerOptions struct {
	ListenBrainzBaseURL string
	LastFMBaseURL       string
	HTTPClient          *RateLimitedHTTPClient
	Store               *library.ScrobbleStore
	Settings            config.ScrobbleSettings
	// Secrets is the only source of scrobbling credentials. A nil value means
	// "nothing is configured": the scrobbler then queues nothing and reports no
	// provider as configured.
	Secrets ScrobbleSecrets
	// AppCredential is the shipped Last.fm application credential.
	AppCredential AppCredential
	// OnSessionExpired and OnCredentialFailure are invoked when Last.fm reports a
	// terminal authentication problem so the UI can move to expired/suspended.
	OnSessionExpired    func(reason string)
	OnCredentialFailure func(state, reason string)
	IsOffline           func() bool
	BaseRetryBackoff    time.Duration
	Clock               func() time.Time
}

// Scrobbler handles standard eligibility checks, non-blocking Now Playing updates,
// persistence-first SQLite scrobble queuing, and batched exponential-backoff
// delivery to ListenBrainz and Last.fm.
type Scrobbler struct {
	mu            sync.RWMutex
	lbBaseURL     string
	lfmBaseURL    string
	http          *RateLimitedHTTPClient
	store         *library.ScrobbleStore
	settings      config.ScrobbleSettings
	secrets       ScrobbleSecrets
	appCred       AppCredential
	onSessionGone func(reason string)
	onCredDead    func(state, reason string)
	isOfflineFn   func() bool
	baseBackoff   time.Duration
	now           func() time.Time

	budgetMu   sync.Mutex
	requests   int64
	budgetFrom time.Time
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
		lbBaseURL:     lbURL,
		lfmBaseURL:    lfmURL,
		http:          httpClient,
		store:         opts.Store,
		settings:      opts.Settings,
		secrets:       opts.Secrets,
		appCred:       opts.AppCredential,
		onSessionGone: opts.OnSessionExpired,
		onCredDead:    opts.OnCredentialFailure,
		isOfflineFn:   opts.IsOffline,
		baseBackoff:   backoff,
		now:           clock,
		budgetFrom:    clock(),
	}
}

// UpdateSettings atomically updates scrobbling provider toggles.
func (s *Scrobbler) UpdateSettings(cfg config.ScrobbleSettings) {
	s.mu.Lock()
	s.settings = cfg
	s.mu.Unlock()
	if s.secrets != nil {
		s.secrets.Invalidate()
	}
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
// followed by apiSecret, then MD5-hashed as lowercase hex. Sorting the literal
// parameter names is what makes array notation (artist[10] before artist[1]) match
// the documented ASCII ordering.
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

func (s *Scrobbler) secretsView() ScrobbleSecrets {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.secrets
}

func (s *Scrobbler) appCredential() AppCredential {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.appCred
}

// lastFMSelection resolves the signing credential and session for a Last.fm call.
// ok is false when the user has not connected Last.fm.
func (s *Scrobbler) lastFMSelection(ctx context.Context) (creds LastFMCredentials, apiKey, apiSecret, state string, ok bool) {
	view := s.secretsView()
	if view == nil {
		return LastFMCredentials{}, "", "", CredentialStateMissing, false
	}
	creds, err := view.LastFM(ctx)
	if err != nil {
		return LastFMCredentials{}, "", "", DeferredSecretsUnavailable, false
	}
	key, secret, source := creds.SigningCredential(s.appCredential())
	if creds.Empty() || strings.TrimSpace(key) == "" || strings.TrimSpace(secret) == "" {
		return creds, key, secret, CredentialStateMissing, false
	}
	return creds, key, secret, source, true
}

// listenBrainzToken resolves the stored user token.
func (s *Scrobbler) listenBrainzToken(ctx context.Context) (string, bool) {
	view := s.secretsView()
	if view == nil {
		return "", false
	}
	token, err := view.ListenBrainz(ctx)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// accountTagFor derives the non-reversible account label stored on queue rows.
func accountTagFor(sessionKey string) string {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(sessionKey))
	return hex.EncodeToString(sum[:4])
}

func (s *Scrobbler) noteRequest() {
	s.budgetMu.Lock()
	s.requests++
	s.budgetMu.Unlock()
}

// requestBudget snapshot.
func (s *Scrobbler) requestBudget() RequestBudget {
	s.budgetMu.Lock()
	defer s.budgetMu.Unlock()
	since := ""
	if !s.budgetFrom.IsZero() {
		since = s.budgetFrom.UTC().Format(time.RFC3339)
	}
	return RequestBudget{Requests: s.requests, Since: since}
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
	if cfg.ListenBrainzEnabled {
		if token, ok := s.listenBrainzToken(ctx); ok {
			if err := s.sendListenBrainz(ctx, token, "playing_now", track, 0); err != nil {
				errs = append(errs, "listenbrainz: "+err.Error())
			}
		}
	}
	if cfg.LastFMEnabled {
		if creds, apiKey, apiSecret, _, ok := s.lastFMSelection(ctx); ok {
			if err := s.sendLastFMNowPlaying(ctx, apiKey, apiSecret, creds.Session, track); err != nil {
				errs = append(errs, "lastfm: "+err.Error())
			}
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

	if cfg.ListenBrainzEnabled {
		if _, ok := s.listenBrainzToken(ctx); ok {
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
	}
	if cfg.LastFMEnabled {
		creds, _, _, _, ok := s.lastFMSelection(ctx)
		if ok {
			if _, err := s.store.Enqueue(ctx, library.ScrobbleRecord{
				Provider:      library.ScrobbleProviderLastFM,
				RecordingMBID: strings.TrimSpace(track.RecordingMBID),
				Artist:        track.Artist,
				Track:         track.Track,
				Album:         strings.TrimSpace(track.Album),
				DurationMS:    track.DurationMS,
				ListenedAt:    listenedAtUnix,
				AccountTag:    accountTagFor(creds.Session),
			}); err != nil {
				return res, err
			}
			res.Enqueued++
		}
	}

	if res.Enqueued > 0 && !s.offline() {
		_, _ = s.Flush(ctx)
	}

	stats, _ := s.store.Stats(ctx)
	res.Stats = stats
	return res, nil
}

// Flush attempts to deliver pending scrobbles from SQLite scrobble_queue.
//
// Last.fm rows are submitted in batches of up to 50 (the documented limit), which
// keeps a shared application credential inside the API request budget. ListenBrainz
// rows are submitted one per request, as before.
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
			DeferredReason:  DeferredOffline,
			Stats:           stats,
		}, nil
	}

	now := s.now().UTC()
	due, err := s.store.ListDuePending(ctx, now.Unix(), flushDueLimit)
	if err != nil {
		return ScrobbleFlushResult{}, err
	}

	cfg := s.getSettings()
	res := ScrobbleFlushResult{}
	lbToken, lbOK := s.listenBrainzToken(ctx)
	lbConfigured := cfg.ListenBrainzEnabled && lbOK

	lfmCreds, lfmKey, lfmSecret, lfmState, lfmOK := s.lastFMSelection(ctx)
	lfmConfigured := cfg.LastFMEnabled && lfmOK
	currentTag := accountTagFor(lfmCreds.Session)

	// Deferred reasons are reported instead of silently pretending rows were sent.
	if cfg.ListenBrainzEnabled && !lbOK && len(due) > 0 {
		res.DeferredReason = DeferredSecretsUnavailable
	}
	if cfg.LastFMEnabled && !lfmOK {
		switch lfmState {
		case DeferredSecretsUnavailable:
			res.DeferredReason = DeferredSecretsUnavailable
		case CredentialStateMissing:
			// Not connected: rows stay queued, which is the honest state.
		}
	}

	stopLastFM := false
	lastFMQueue := make([]library.ScrobbleRecord, 0, len(due))
	for _, rec := range due {
		if ctx.Err() != nil {
			break
		}
		if rec.Provider == library.ScrobbleProviderLastFM {
			lastFMQueue = append(lastFMQueue, rec)
			continue
		}
		if rec.Provider != library.ScrobbleProviderListenBrainz {
			res.Attempted++
			_ = s.store.RecordFailure(ctx, rec.ID, "unsupported provider", 0, true)
			res.Failed++
			continue
		}
		res.Attempted++
		if !lbConfigured {
			// Keep queued until the user re-enables/configures ListenBrainz.
			continue
		}
		sendErr := s.sendListenBrainz(ctx, lbToken, "single", ScrobbleTrack{
			RecordingMBID: rec.RecordingMBID,
			Artist:        rec.Artist,
			Track:         rec.Track,
			Album:         rec.Album,
			DurationMS:    rec.DurationMS,
		}, rec.ListenedAt)
		if sendErr == nil {
			_ = s.store.MarkSent(ctx, rec.ID)
			res.Sent++
			continue
		}
		nextAttempts := rec.Attempts + 1
		delay := s.retryBackoffForAttempt(rec.Attempts)
		permanent := isPermanentHTTPScrobbleError(sendErr) || nextAttempts >= maxScrobbleAttempts
		nextRetry := int64(0)
		if !permanent {
			nextRetry = now.Add(delay).Unix()
			res.Retried++
		} else {
			res.Failed++
		}
		_ = s.store.RecordFailure(ctx, rec.ID, s.sanitizeErr(sendErr, lbToken, lfmKey, lfmSecret, lfmCreds.Session), nextRetry, permanent)
	}

	if len(lastFMQueue) > 0 {
		if lfmConfigured {
			// Tag untagged rows once so a later account switch cannot misattribute them.
			_, _ = s.store.AssignAccountTag(ctx, library.ScrobbleProviderLastFM, currentTag)
			for start := 0; start < len(lastFMQueue) && !stopLastFM; start += maxLastFMScrobblesPerBatch {
				end := start + maxLastFMScrobblesPerBatch
				if end > len(lastFMQueue) {
					end = len(lastFMQueue)
				}
				batch := lastFMQueue[start:end]
				res.Attempted += len(batch)
				stopLastFM = s.flushLastFMBatch(ctx, batch, lfmKey, lfmSecret, lfmCreds.Session, currentTag, now, &res)
			}
		}
	}

	stats, _ := s.store.Stats(ctx)
	res.Stats = stats
	return res, nil
}

// flushLastFMBatch submits one track.scrobble request for up to 50 rows and applies
// the per-row outcome. It returns true when further Last.fm attempts must stop for
// this flush (expired session, dead credential, rate limit).
func (s *Scrobbler) flushLastFMBatch(
	ctx context.Context,
	batch []library.ScrobbleRecord,
	apiKey, apiSecret, sessionKey, currentTag string,
	now time.Time,
	res *ScrobbleFlushResult,
) bool {
	rows := make([]lastFMBatchRow, 0, len(batch))
	deliverable := make([]library.ScrobbleRecord, 0, len(batch))
	for _, rec := range batch {
		if rec.AccountTag != "" && currentTag != "" && rec.AccountTag != currentTag {
			// Recorded under another account: never deliver it as this one.
			res.Orphaned++
			continue
		}
		rows = append(rows, lastFMBatchRow{
			Artist:        rec.Artist,
			Track:         rec.Track,
			Album:         rec.Album,
			RecordingMBID: rec.RecordingMBID,
			DurationMS:    rec.DurationMS,
			ListenedAt:    rec.ListenedAt,
		})
		deliverable = append(deliverable, rec)
	}
	if len(rows) == 0 {
		return false
	}

	params := buildLastFMBatchParams(rows, apiKey, sessionKey)
	s.noteRequest()
	body, err := postLastFMSigned(ctx, s.http, s.lfmBaseURL, params, apiSecret)
	res.Batches++
	if err != nil {
		code, isAPI := lastFMErrorCode(err)
		if isAPI {
			switch {
			case IsLastFMSessionExpired(code):
				res.DeferredReason = DeferredSessionExpired
				if s.onSessionGone != nil {
					s.onSessionGone(fmt.Sprintf("last.fm error %d", code))
				}
				return true
			case IsLastFMCredentialDead(code):
				state := AuthStateInvalid
				if code == lastFMErrSuspendedAPIKey {
					state = AuthStateSuspended
				}
				res.DeferredReason = DeferredCredentialDead
				if s.onCredDead != nil {
					s.onCredDead(state, fmt.Sprintf("last.fm error %d", code))
				}
				return true
			case code == lastFMErrRateLimited:
				res.DeferredReason = "rate_limited"
				delay := s.retryBackoffForAttempt(0)
				if delay < rateLimitBackoffFloor {
					delay = rateLimitBackoffFloor
				}
				nextRetry := now.Add(delay).Unix()
				for _, rec := range deliverable {
					_ = s.store.RecordFailure(ctx, rec.ID, "last.fm rate limit exceeded", nextRetry, false)
					res.Retried++
				}
				return true
			}
		}
		permanent := isPermanentHTTPScrobbleError(err)
		nextRetry := int64(0)
		if !permanent {
			nextRetry = now.Add(s.retryBackoffForAttempt(batchAttempts(deliverable))).Unix()
			res.Retried += len(deliverable)
		} else {
			res.Failed += len(deliverable)
		}
		msg := s.sanitizeErr(err, apiKey, apiSecret, sessionKey)
		for _, rec := range deliverable {
			_ = s.store.RecordFailure(ctx, rec.ID, msg, nextRetry, permanent)
		}
		return false
	}

	outcome := parseLastFMBatchResponse(body, len(deliverable))
	for i, rec := range deliverable {
		code := 0
		if i < len(outcome.Ignored) {
			code = outcome.Ignored[i]
		}
		if code != 0 {
			_ = s.store.MarkIgnored(ctx, rec.ID, LastFMIgnoredReason(code))
			res.Ignored++
			continue
		}
		_ = s.store.MarkSent(ctx, rec.ID)
		res.Sent++
	}
	return false
}

func batchAttempts(rows []library.ScrobbleRecord) int {
	maxAttempts := 0
	for _, rec := range rows {
		if rec.Attempts > maxAttempts {
			maxAttempts = rec.Attempts
		}
	}
	return maxAttempts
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
	// "Configured" means the user authorized the provider (a session/token exists),
	// independent of whether a signing credential is currently available: the
	// credential state is reported separately so the UI can explain the difference.
	creds := LastFMCredentials{}
	if view := s.secretsView(); view != nil {
		if stored, err := view.LastFM(ctx); err == nil {
			creds = stored
		}
	}
	lbToken, lbOK := s.listenBrainzToken(ctx)
	state := AuthStateDisconnected
	if !creds.Empty() {
		state = AuthStateConnected
	}
	lbState := AuthStateDisconnected
	if lbOK {
		lbState = AuthStateConnected
	}
	return ScrobbleStatus{
		ListenBrainzEnabled:    cfg.ListenBrainzEnabled,
		ListenBrainzConfigured: cfg.ListenBrainzEnabled && lbOK,
		LastFMEnabled:          cfg.LastFMEnabled,
		LastFMConfigured:       cfg.LastFMEnabled && !creds.Empty(),
		Offline:                s.offline(),
		Queue:                  qStats,
		LastFM: LastFMStatusView{
			Enabled:    cfg.LastFMEnabled,
			Configured: !creds.Empty(),
			State:      state,
		},
		ListenBrainz: ListenBrainzStatusView{
			Enabled:    cfg.ListenBrainzEnabled,
			Configured: lbOK,
			State:      lbState,
			TokenHint:  config.TokenHint(lbToken),
		},
		RequestBudget: s.requestBudget(),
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
		d = maxRetryBackoff
	}
	// +/-20% jitter keeps a fleet of clients from retrying in lockstep, which
	// matters when they share one application credential's request budget.
	jitter := time.Duration(rand.Int63n(int64(d)/5+1)) - d/10
	return d + jitter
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
	s.noteRequest()
	_, err = s.http.Post(ctx, endpoint, "application/json", body, headers)
	return err
}

func (s *Scrobbler) sendLastFMNowPlaying(ctx context.Context, apiKey, apiSecret, sessionKey string, track ScrobbleTrack) error {
	params := map[string]string{
		"method":  "track.updateNowPlaying",
		"artist":  track.Artist,
		"track":   track.Track,
		"api_key": strings.TrimSpace(apiKey),
		"sk":      strings.TrimSpace(sessionKey),
	}
	if strings.TrimSpace(track.Album) != "" {
		params["album"] = strings.TrimSpace(track.Album)
	}
	if track.DurationMS > 0 {
		params["duration"] = strconv.FormatInt(track.DurationMS/1000, 10)
	}
	s.noteRequest()
	_, err := postLastFMSigned(ctx, s.http, s.lfmBaseURL, params, apiSecret)
	return err
}

func isPermanentHTTPScrobbleError(err error) bool {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == 400 || statusErr.StatusCode == 401 || statusErr.StatusCode == 403
	}
	return false
}

// sanitizeErr removes every live credential value from an error string before it
// can reach the queue's last_error, a log or a diagnostic bundle.
func (s *Scrobbler) sanitizeErr(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	app := s.appCredential()
	candidates := []string{app.APISecret, app.APIKey}
	candidates = append(candidates, secrets...)
	for _, secret := range candidates {
		trimmed := strings.TrimSpace(secret)
		if len(trimmed) < 4 {
			continue
		}
		msg = strings.ReplaceAll(msg, trimmed, "[REDACTED]")
		// Form bodies and URLs are frequently logged percent-encoded.
		msg = strings.ReplaceAll(msg, url.QueryEscape(trimmed), "[REDACTED]")
	}
	return msg
}

// SanitizeSecrets is the exported redaction helper used by the command layer.
func SanitizeSecrets(msg string, secrets ...string) string {
	for _, secret := range secrets {
		trimmed := strings.TrimSpace(secret)
		if len(trimmed) < 4 {
			continue
		}
		msg = strings.ReplaceAll(msg, trimmed, "[REDACTED]")
		msg = strings.ReplaceAll(msg, url.QueryEscape(trimmed), "[REDACTED]")
	}
	return msg
}
