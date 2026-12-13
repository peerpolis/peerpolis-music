package metadata

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

// Authorization states reported to the UI. They describe the credential, not the
// enable toggle: a connected account that the user disabled still reads as
// connected so the panel can offer "enable" instead of a confusing "connect".
const (
	AuthStateDisconnected       = "disconnected"
	AuthStatePending            = "pending"
	AuthStateConnected          = "connected"
	AuthStateExpired            = "expired"
	AuthStateSuspended          = "suspended"
	AuthStateInvalid            = "invalid"
	AuthStateCredentialMissing  = "credential_missing"
	AuthStateKeyringUnavailable = "keyring_unavailable"
	AuthStateCancelled          = "cancelled"
	AuthStateNone               = "none"
)

// Credential states reported inside lastfm.credential.
const (
	CredentialStateOK        = "ok"
	CredentialStateInvalid   = "invalid"
	CredentialStateSuspended = "suspended"
	CredentialStateMissing   = "missing"
)

// Auth flow tuning.
const (
	// defaultAuthFlowTTL is shorter than the 60-minute token lifetime on purpose:
	// starting over before Last.fm expires the token gives the user a clean retry
	// instead of an error 15 after a long idle browser session.
	defaultAuthFlowTTL = 30 * time.Minute
	// defaultAuthPollAfter is the UI polling interval while waiting for consent.
	defaultAuthPollAfter = 2 * time.Second
	// flowMemoTTL keeps a terminal result answerable after the token was consumed.
	flowMemoTTL = 10 * time.Minute
	// maxLastFMScrobblesPerBatch is the documented track.scrobble batch limit.
	maxLastFMScrobblesPerBatch = 50
)

// Provider names accepted by the auth commands.
const (
	ScrobbleProviderLastFM       = "lastfm"
	ScrobbleProviderListenBrainz = "listenbrainz"
)

// Auth sentinel errors. The router maps them to stable error codes.
var (
	ErrAuthProviderUnsupported = errors.New("unsupported scrobbling provider")
	ErrAuthCredentialMissing   = errors.New("no Last.fm application credential is available")
	ErrAuthKeyringUnavailable  = errors.New("no secure storage is available for the session")
	ErrAuthFlowExpired         = errors.New("authorization flow expired")
	ErrAuthTokenRejected       = errors.New("Last.fm rejected the authorization token")
	ErrAuthInvalidTokenShape   = errors.New("invalid ListenBrainz token")
)

// AppCredentialView is the secret-free projection of the application credential.
type AppCredentialView struct {
	Source  string `json:"source"`
	KeyHint string `json:"key_hint"`
	State   string `json:"state"`
}

// AuthFlowView describes a pending browser authorization.
type AuthFlowView struct {
	Pending     bool   `json:"pending"`
	FlowID      string `json:"flow_id,omitempty"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	PollAfterMS int    `json:"poll_after_ms,omitempty"`
}

// LastFMStatusView is the Last.fm half of scrobble.status.
type LastFMStatusView struct {
	Enabled    bool              `json:"enabled"`
	Configured bool              `json:"configured"`
	State      string            `json:"state"`
	Account    string            `json:"account"`
	Credential AppCredentialView `json:"credential"`
	AuthFlow   AuthFlowView      `json:"auth_flow"`
}

// ListenBrainzStatusView is the ListenBrainz half of scrobble.status.
type ListenBrainzStatusView struct {
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	State      string `json:"state"`
	TokenHint  string `json:"token_hint"`
}

// AuthStatus is the auth service's contribution to scrobble.status.
type AuthStatus struct {
	LastFM  LastFMStatusView
	Keyring secretstore.Status
}

// BeginResult is returned by Begin.
type BeginResult struct {
	FlowID      string `json:"flow_id"`
	Provider    string `json:"provider"`
	State       string `json:"state"`
	AuthURL     string `json:"auth_url"`
	ExpiresAt   int64  `json:"expires_at"`
	PollAfterMS int    `json:"poll_after_ms"`
}

// CompleteResult is returned by Complete. Expected outcomes are states, not errors,
// so the UI polling loop never needs to treat "not authorized yet" as a failure.
type CompleteResult struct {
	FlowID  string `json:"flow_id"`
	State   string `json:"state"`
	Account string `json:"account,omitempty"`
	Storage string `json:"storage,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// DisconnectOptions controls what a disconnect forgets.
type DisconnectOptions struct {
	Provider             string
	PurgeQueue           bool
	ForgetUserCredential bool
}

// DisconnectResult reports what was forgotten and what was kept.
type DisconnectResult struct {
	Provider        string `json:"provider"`
	Disconnected    bool   `json:"disconnected"`
	Purged          int64  `json:"purged"`
	QueueRetained   int64  `json:"queue_retained"`
	RemoteRevoke    string `json:"remote_revoke"`
	ApplicationsURL string `json:"applications_url,omitempty"`
}

type authFlow struct {
	id        string
	token     string
	createdAt time.Time
	expiresAt time.Time
	terminal  *flowTerminal
}

type flowTerminal struct {
	state   string
	account string
	storage string
	reason  string
	at      time.Time
}

// ScrobbleAuth owns the user-authorization flows and the credential state machine.
// It is the only writer of Last.fm session keys and ListenBrainz tokens.
type ScrobbleAuth struct {
	http      *RateLimitedHTTPClient
	lfmBase   string
	authBase  string
	appCred   AppCredential
	secrets   ScrobbleSecrets
	store     secretstore.Store
	queue     *library.ScrobbleStore
	emit      func(eventType string, payload any)
	now       func() time.Time
	flowTTL   time.Duration
	pollAfter time.Duration

	mu     sync.Mutex
	flow   *authFlow
	forced string // expired | suspended | invalid (session-level failure)
	reason string
}

// ScrobbleAuthOptions configures a ScrobbleAuth.
type ScrobbleAuthOptions struct {
	HTTPClient    *RateLimitedHTTPClient
	LastFMBaseURL string
	AuthBaseURL   string
	AppCredential AppCredential
	Secrets       ScrobbleSecrets
	Store         secretstore.Store
	Queue         *library.ScrobbleStore
	Emit          func(eventType string, payload any)
	Clock         func() time.Time
	FlowTTL       time.Duration
	PollAfter     time.Duration
}

// NewScrobbleAuth creates the authorization service.
func NewScrobbleAuth(opts ScrobbleAuthOptions) *ScrobbleAuth {
	def := DefaultEndpoints()
	lfm := strings.TrimRight(strings.TrimSpace(opts.LastFMBaseURL), "/")
	if lfm == "" {
		lfm = def.LastFM
	}
	authBase := strings.TrimRight(strings.TrimSpace(opts.AuthBaseURL), "/")
	if authBase == "" {
		authBase = "https://www.last.fm"
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = NewRateLimitedHTTPClient("", nil)
	}
	clock := opts.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	flowTTL := opts.FlowTTL
	if flowTTL <= 0 {
		flowTTL = defaultAuthFlowTTL
	}
	pollAfter := opts.PollAfter
	if pollAfter <= 0 {
		pollAfter = defaultAuthPollAfter
	}
	return &ScrobbleAuth{
		http:      httpClient,
		lfmBase:   lfm,
		authBase:  authBase,
		appCred:   opts.AppCredential,
		secrets:   opts.Secrets,
		store:     opts.Store,
		queue:     opts.Queue,
		emit:      opts.Emit,
		now:       clock,
		flowTTL:   flowTTL,
		pollAfter: pollAfter,
	}
}

func (a *ScrobbleAuth) emitAuth(stage, state, reason string) {
	if a == nil || a.emit == nil {
		return
	}
	a.emit("scrobble.auth.updated", map[string]any{
		"provider": stage,
		"state":    state,
		"reason":   reason,
	})
}

// MarkSessionExpired records that Last.fm rejected the stored session so the UI
// can ask for re-authorization without a background retry storm.
func (a *ScrobbleAuth) MarkSessionExpired(reason string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.forced = AuthStateExpired
	a.reason = strings.TrimSpace(reason)
	a.mu.Unlock()
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	a.emitAuth(ScrobbleProviderLastFM, AuthStateExpired, reason)
}

// MarkCredentialFailure records a terminal application-credential failure.
func (a *ScrobbleAuth) MarkCredentialFailure(state, reason string) {
	if a == nil {
		return
	}
	switch state {
	case AuthStateSuspended, AuthStateInvalid:
	default:
		state = AuthStateInvalid
	}
	a.mu.Lock()
	a.forced = state
	a.reason = strings.TrimSpace(reason)
	a.mu.Unlock()
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	a.emitAuth(ScrobbleProviderLastFM, state, reason)
}

// ClearForcedState resets a terminal credential/session state after a successful
// connect or a manual retry.
func (a *ScrobbleAuth) ClearForcedState() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.forced = ""
	a.reason = ""
	a.mu.Unlock()
}

// Status assembles the auth half of scrobble.status.
func (a *ScrobbleAuth) Status(ctx context.Context, enabled bool) AuthStatus {
	if a == nil {
		return AuthStatus{LastFM: LastFMStatusView{State: AuthStateDisconnected}, Keyring: secretstore.Status{Backend: secretstore.BackendUnsupported}}
	}
	var keyring secretstore.Status
	if a.store != nil {
		if reporter, ok := a.store.(interface {
			Status(context.Context) secretstore.Status
		}); ok {
			keyring = reporter.Status(ctx)
		} else {
			keyring = secretstore.Status{Backend: a.store.Backend(), Available: a.store.Available(ctx)}
		}
	}

	creds, credErr := a.lastFMCredentials(ctx)
	account := a.accountName(ctx)

	a.mu.Lock()
	forced := a.forced
	flow := a.flow
	var flowView AuthFlowView
	pending := false
	if flow != nil && flow.terminal == nil && a.now().Before(flow.expiresAt) {
		pending = true
		flowView = AuthFlowView{
			Pending:     true,
			FlowID:      flow.id,
			ExpiresAt:   flow.expiresAt.Unix(),
			PollAfterMS: int(a.pollAfter / time.Millisecond),
		}
	}
	a.mu.Unlock()

	state := AuthStateDisconnected
	switch {
	case pending:
		state = AuthStatePending
	case forced != "":
		state = forced
	case !creds.Empty():
		state = AuthStateConnected
	case errors.Is(credErr, ErrSecretsUnavailable):
		state = AuthStateKeyringUnavailable
	case !a.appCred.Present() && !a.hasUserCredential(creds):
		state = AuthStateCredentialMissing
	case !keyring.Available && !keyring.FileFallbackConsent:
		state = AuthStateKeyringUnavailable
	}

	return AuthStatus{
		LastFM: LastFMStatusView{
			Enabled:    enabled,
			Configured: !creds.Empty(),
			State:      state,
			Account:    account,
			Credential: a.credentialView(creds),
			AuthFlow:   flowView,
		},
		Keyring: keyring,
	}
}

// ListenBrainzStatus reports the token half of scrobble.status.
func (a *ScrobbleAuth) ListenBrainzStatus(ctx context.Context, enabled bool) ListenBrainzStatusView {
	view := ListenBrainzStatusView{Enabled: enabled, State: AuthStateDisconnected}
	if a == nil || a.secrets == nil {
		return view
	}
	token, err := a.secrets.ListenBrainz(ctx)
	if err != nil {
		view.State = AuthStateKeyringUnavailable
		return view
	}
	if strings.TrimSpace(token) != "" {
		view.Configured = true
		view.State = AuthStateConnected
		view.TokenHint = config.TokenHint(token)
	}
	if enabled && !view.Configured {
		view.State = AuthStateDisconnected
	}
	return view
}

func (a *ScrobbleAuth) hasUserCredential(creds LastFMCredentials) bool {
	return strings.TrimSpace(creds.UserAPIKey) != "" && strings.TrimSpace(creds.UserAPISecret) != ""
}

func (a *ScrobbleAuth) credentialView(creds LastFMCredentials) AppCredentialView {
	key, _, source := creds.SigningCredential(a.appCred)
	state := CredentialStateOK
	if strings.TrimSpace(key) == "" {
		state = CredentialStateMissing
	}
	a.mu.Lock()
	switch a.forced {
	case AuthStateSuspended:
		state = CredentialStateSuspended
	case AuthStateInvalid:
		state = CredentialStateInvalid
	}
	a.mu.Unlock()
	hint := ""
	if len(key) >= 8 {
		hint = key[len(key)-4:]
	}
	return AppCredentialView{Source: source, KeyHint: hint, State: state}
}

func (a *ScrobbleAuth) lastFMCredentials(ctx context.Context) (LastFMCredentials, error) {
	if a == nil || a.secrets == nil {
		return LastFMCredentials{}, nil
	}
	return a.secrets.LastFM(ctx)
}

func (a *ScrobbleAuth) accountName(ctx context.Context) string {
	if a == nil || a.store == nil {
		return ""
	}
	account, err := a.store.Get(ctx, secretstore.KeyLastFMUserAccount)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(account)
}

// Begin starts (or resumes) a Last.fm browser authorization flow.
func (a *ScrobbleAuth) Begin(ctx context.Context, provider string) (BeginResult, error) {
	if a == nil {
		return BeginResult{}, errors.New("scrobble auth is not initialized")
	}
	if strings.ToLower(strings.TrimSpace(provider)) != ScrobbleProviderLastFM {
		return BeginResult{}, ErrAuthProviderUnsupported
	}
	if err := a.preflight(ctx); err != nil {
		return BeginResult{}, err
	}
	now := a.now().UTC()

	a.mu.Lock()
	if existing := a.flow; existing != nil && existing.terminal == nil && now.Before(existing.expiresAt) {
		result := BeginResult{
			FlowID:      existing.id,
			Provider:    ScrobbleProviderLastFM,
			State:       AuthStatePending,
			AuthURL:     a.authURL(existing.token),
			ExpiresAt:   existing.expiresAt.Unix(),
			PollAfterMS: int(a.pollAfter / time.Millisecond),
		}
		a.mu.Unlock()
		return result, nil
	}
	a.mu.Unlock()

	creds, _ := a.lastFMCredentials(ctx)
	apiKey, apiSecret, _ := creds.SigningCredential(a.appCred)
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiSecret) == "" {
		return BeginResult{}, ErrAuthCredentialMissing
	}
	token, err := a.fetchToken(ctx, apiKey, apiSecret)
	if err != nil {
		return BeginResult{}, err
	}
	flow := &authFlow{
		id:        newFlowID(),
		token:     token,
		createdAt: now,
		expiresAt: now.Add(a.flowTTL),
	}
	a.mu.Lock()
	a.flow = flow
	a.mu.Unlock()

	emitState := AuthStatePending
	a.emitAuth(ScrobbleProviderLastFM, emitState, "")
	return BeginResult{
		FlowID:      flow.id,
		Provider:    ScrobbleProviderLastFM,
		State:       AuthStatePending,
		AuthURL:     a.authURL(token),
		ExpiresAt:   flow.expiresAt.Unix(),
		PollAfterMS: int(a.pollAfter / time.Millisecond),
	}, nil
}

func (a *ScrobbleAuth) preflight(ctx context.Context) error {
	if !a.appCred.Present() {
		// A user-supplied credential may still allow the flow.
		creds, err := a.lastFMCredentials(ctx)
		if err != nil || !a.hasUserCredential(creds) {
			return ErrAuthCredentialMissing
		}
	}
	if a.store == nil {
		return ErrAuthKeyringUnavailable
	}
	if !a.store.Available(ctx) {
		return ErrAuthKeyringUnavailable
	}
	return nil
}

func (a *ScrobbleAuth) authURL(token string) string {
	query := url.Values{}
	query.Set("api_key", strings.TrimSpace(a.appCred.APIKey))
	query.Set("token", strings.TrimSpace(token))
	return a.authBase + "/api/auth/?" + query.Encode()
}

func (a *ScrobbleAuth) fetchToken(ctx context.Context, apiKey, apiSecret string) (string, error) {
	params := map[string]string{
		"method":  "auth.getToken",
		"api_key": strings.TrimSpace(apiKey),
	}
	body, err := postLastFMSigned(ctx, a.http, a.lfmBase, params, apiSecret)
	if err != nil {
		return "", fmt.Errorf("last.fm auth.getToken: %w", mapAuthError(err))
	}
	var payload struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("last.fm auth.getToken: %w", err)
	}
	token := strings.TrimSpace(payload.Token)
	if token == "" {
		return "", errors.New("last.fm auth.getToken returned no token")
	}
	return token, nil
}

// Complete performs one auth.getSession attempt for flowID.
//
// It is idempotent: a repeated call after success returns the memoized terminal
// result without consuming the single-use token again.
func (a *ScrobbleAuth) Complete(ctx context.Context, flowID string) (CompleteResult, error) {
	if a == nil {
		return CompleteResult{State: AuthStateNone}, nil
	}
	flowID = strings.TrimSpace(flowID)
	now := a.now().UTC()

	a.mu.Lock()
	flow := a.flow
	if flow == nil || flow.id != flowID {
		a.mu.Unlock()
		return CompleteResult{State: AuthStateNone}, nil
	}
	if flow.terminal != nil && now.Sub(flow.terminal.at) < flowMemoTTL {
		terminal := *flow.terminal
		a.mu.Unlock()
		return CompleteResult{
			FlowID:  flow.id,
			State:   terminal.state,
			Account: terminal.account,
			Storage: terminal.storage,
			Reason:  terminal.reason,
		}, nil
	}
	if flow.terminal == nil && !now.Before(flow.expiresAt) {
		flow.terminal = &flowTerminal{state: AuthStateExpired, reason: "local_deadline", at: now}
		terminal := *flow.terminal
		a.mu.Unlock()
		a.emitAuth(ScrobbleProviderLastFM, AuthStateExpired, terminal.reason)
		return CompleteResult{FlowID: flowID, State: terminal.state, Reason: terminal.reason}, nil
	}
	token := flow.token
	a.mu.Unlock()

	creds, credErr := a.lastFMCredentials(ctx)
	if credErr != nil && !errors.Is(credErr, ErrSecretsUnavailable) {
		return CompleteResult{FlowID: flowID, State: AuthStatePending, Reason: "secrets_unreadable"}, credErr
	}
	apiKey, apiSecret, _ := creds.SigningCredential(a.appCred)

	params := map[string]string{
		"method":  "auth.getSession",
		"api_key": strings.TrimSpace(apiKey),
		"token":   token,
	}
	body, err := postLastFMSigned(ctx, a.http, a.lfmBase, params, apiSecret)
	if err != nil {
		code, isAPI := lastFMErrorCode(err)
		switch {
		case isAPI && code == lastFMErrTokenUnauth:
			// The user has not pressed "Allow" yet; this is the normal polling answer.
			return CompleteResult{FlowID: flowID, State: AuthStatePending}, nil
		case isAPI && code == lastFMErrTokenExpired:
			return a.finishFlow(flowID, AuthStateExpired, "", "", "token_expired"), nil
		case isAPI && code == lastFMErrAuthFailed:
			return a.finishFlow(flowID, AuthStateExpired, "", "", "token_rejected"), nil
		case isAPI && IsLastFMCredentialDead(code):
			state := AuthStateInvalid
			if code == lastFMErrSuspendedAPIKey {
				state = AuthStateSuspended
			}
			a.MarkCredentialFailure(state, fmt.Sprintf("last.fm error %d", code))
			return a.finishFlow(flowID, state, "", "", "credential_rejected"), nil
		default:
			return CompleteResult{FlowID: flowID, State: AuthStatePending, Reason: "network"}, mapAuthError(err)
		}
	}

	var payload struct {
		Session struct {
			Name string `json:"name"`
			Key  string `json:"key"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return CompleteResult{FlowID: flowID, State: AuthStatePending, Reason: "malformed"}, err
	}
	sessionKey := strings.TrimSpace(payload.Session.Key)
	account := strings.TrimSpace(payload.Session.Name)
	if !isLastFMHex32(sessionKey) {
		return CompleteResult{FlowID: flowID, State: AuthStatePending, Reason: "malformed"}, ErrAuthTokenRejected
	}

	if a.store == nil {
		return a.finishFlow(flowID, AuthStateKeyringUnavailable, "", "", "no_secret_store"), nil
	}
	if err := a.store.Put(ctx, secretstore.KeyLastFMSession, sessionKey); err != nil {
		state := AuthStateKeyringUnavailable
		reason := "secret_store_write_failed"
		if errors.Is(err, secretstore.ErrNoConsent) {
			reason = "no_consent"
		}
		return a.finishFlow(flowID, state, "", "", reason), nil
	}
	if account != "" {
		_ = a.store.Put(ctx, secretstore.KeyLastFMUserAccount, account)
	}
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	a.ClearForcedState()
	storage := a.store.Backend()
	result := a.finishFlow(flowID, AuthStateConnected, account, storage, "")
	a.emitAuth(ScrobbleProviderLastFM, AuthStateConnected, "")
	return result, nil
}

func (a *ScrobbleAuth) finishFlow(flowID, state, account, storage, reason string) CompleteResult {
	now := a.now().UTC()
	a.mu.Lock()
	if a.flow != nil && a.flow.id == flowID {
		a.flow.terminal = &flowTerminal{state: state, account: account, storage: storage, reason: reason, at: now}
	}
	a.mu.Unlock()
	if state != AuthStateConnected && reason != "" {
		a.emitAuth(ScrobbleProviderLastFM, state, reason)
	}
	return CompleteResult{FlowID: flowID, State: state, Account: account, Storage: storage, Reason: reason}
}

// Cancel abandons a pending flow. It is idempotent.
func (a *ScrobbleAuth) Cancel(flowID string) CompleteResult {
	if a == nil {
		return CompleteResult{State: AuthStateCancelled}
	}
	a.mu.Lock()
	if a.flow != nil && (strings.TrimSpace(flowID) == "" || a.flow.id == strings.TrimSpace(flowID)) {
		a.flow = nil
	}
	a.mu.Unlock()
	return CompleteResult{FlowID: flowID, State: AuthStateCancelled}
}

// Disconnect forgets local credentials. Last.fm has no revoke endpoint, so the
// result reports that revoking the authorization itself is a user action.
func (a *ScrobbleAuth) Disconnect(ctx context.Context, opts DisconnectOptions) (DisconnectResult, error) {
	provider := strings.ToLower(strings.TrimSpace(opts.Provider))
	result := DisconnectResult{Provider: provider, Disconnected: true}
	if a == nil {
		return result, errors.New("scrobble auth is not initialized")
	}
	switch provider {
	case ScrobbleProviderLastFM, ScrobbleProviderListenBrainz, "all":
	default:
		return result, ErrAuthProviderUnsupported
	}

	var firstErr error
	forgetLastFM := provider == ScrobbleProviderLastFM || provider == "all"
	forgetLB := provider == ScrobbleProviderListenBrainz || provider == "all"

	if forgetLastFM && a.store != nil {
		for _, key := range []string{secretstore.KeyLastFMSession, secretstore.KeyLastFMUserAccount} {
			if err := a.store.Delete(ctx, key); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if opts.ForgetUserCredential {
			for _, key := range []string{secretstore.KeyLastFMUserAPIKey, secretstore.KeyLastFMUserAPISecret} {
				if err := a.store.Delete(ctx, key); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	if forgetLB && a.store != nil {
		if err := a.store.Delete(ctx, secretstore.KeyListenBrainzToken); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	if forgetLastFM {
		a.mu.Lock()
		a.flow = nil
		a.forced = ""
		a.reason = ""
		a.mu.Unlock()
	}

	if opts.PurgeQueue && a.queue != nil {
		status := library.ScrobbleStatusPending
		if opts.ForgetUserCredential {
			status = ""
		}
		purged, err := a.queue.Purge(ctx, providerOrAll(provider), status)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		result.Purged = purged
	}
	if a.queue != nil {
		if stats, err := a.queue.Stats(ctx); err == nil {
			result.QueueRetained = stats.PendingCount
		}
	}
	if forgetLastFM {
		result.RemoteRevoke = "user_action_required"
		result.ApplicationsURL = a.authBase + "/settings/applications"
	}
	a.emitAuth(providerOrAll(provider), AuthStateDisconnected, "")
	return result, firstErr
}

func providerOrAll(provider string) string {
	switch provider {
	case ScrobbleProviderLastFM, ScrobbleProviderListenBrainz:
		return provider
	default:
		return ""
	}
}

// SetListenBrainzToken validates and stores a user token.
func (a *ScrobbleAuth) SetListenBrainzToken(ctx context.Context, token string) (string, error) {
	if a == nil || a.store == nil {
		return "", ErrAuthKeyringUnavailable
	}
	token = strings.TrimSpace(token)
	if !isListenBrainzToken(token) {
		return "", ErrAuthInvalidTokenShape
	}
	if !a.store.Available(ctx) {
		return "", ErrAuthKeyringUnavailable
	}
	if err := a.store.Put(ctx, secretstore.KeyListenBrainzToken, token); err != nil {
		if errors.Is(err, secretstore.ErrNoConsent) {
			return "", ErrAuthKeyringUnavailable
		}
		return "", err
	}
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	a.emitAuth(ScrobbleProviderListenBrainz, AuthStateConnected, "")
	return config.TokenHint(token), nil
}

// ClearListenBrainzToken forgets the stored user token.
func (a *ScrobbleAuth) ClearListenBrainzToken(ctx context.Context) error {
	if a == nil || a.store == nil {
		return ErrAuthKeyringUnavailable
	}
	err := a.store.Delete(ctx, secretstore.KeyListenBrainzToken)
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	a.emitAuth(ScrobbleProviderListenBrainz, AuthStateDisconnected, "")
	return err
}

// PurgeQueue deletes local scrobble rows. An empty provider means every provider;
// an empty status means every status.
func (a *ScrobbleAuth) PurgeQueue(ctx context.Context, provider, status string) (int64, error) {
	if a == nil || a.queue == nil {
		return 0, errors.New("scrobble queue is not initialized")
	}
	purged, err := a.queue.Purge(ctx, providerOrAll(strings.ToLower(strings.TrimSpace(provider))), strings.TrimSpace(status))
	if err != nil {
		return 0, err
	}
	if a.emit != nil {
		a.emit("scrobble.updated", map[string]any{"purged": purged})
	}
	return purged, nil
}

func mapAuthError(err error) error {
	code, ok := lastFMErrorCode(err)
	if !ok {
		return err
	}
	switch {
	case IsLastFMCredentialDead(code):
		return fmt.Errorf("last.fm credential rejected: %w", err)
	default:
		return err
	}
}

// isListenBrainzToken accepts the token shape ListenBrainz issues (a UUID-like
// string) without over-constraining it to a specific length.
func isListenBrainzToken(token string) bool {
	if len(token) < 8 || len(token) > 128 {
		return false
	}
	for _, r := range token {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func newFlowID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("f_%d", time.Now().UnixNano())
	}
	return "f_" + hex.EncodeToString(buf[:])
}

// SetLastFMUserCredential stores a user-supplied Last.fm application credential.
// It is the documented fallback for builds with no shipped credential and for
// users who prefer their own API account. The values are validated for the
// 32-hex shape Last.fm issues so a typo fails here instead of as error 13 later.
func (a *ScrobbleAuth) SetLastFMUserCredential(ctx context.Context, apiKey, apiSecret string) error {
	if a == nil || a.store == nil {
		return ErrAuthKeyringUnavailable
	}
	apiKey = strings.TrimSpace(apiKey)
	apiSecret = strings.TrimSpace(apiSecret)
	if !isLastFMHex32(apiKey) || !isLastFMHex32(apiSecret) {
		return ErrAuthInvalidTokenShape
	}
	if !a.store.Available(ctx) {
		return ErrAuthKeyringUnavailable
	}
	if err := a.store.Put(ctx, secretstore.KeyLastFMUserAPIKey, apiKey); err != nil {
		if errors.Is(err, secretstore.ErrNoConsent) {
			return ErrAuthKeyringUnavailable
		}
		return err
	}
	if err := a.store.Put(ctx, secretstore.KeyLastFMUserAPISecret, apiSecret); err != nil {
		return err
	}
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	return nil
}

// ClearLastFMUserCredential forgets a user-supplied application credential.
func (a *ScrobbleAuth) ClearLastFMUserCredential(ctx context.Context) error {
	if a == nil || a.store == nil {
		return ErrAuthKeyringUnavailable
	}
	var firstErr error
	for _, key := range []string{secretstore.KeyLastFMUserAPIKey, secretstore.KeyLastFMUserAPISecret} {
		if err := a.store.Delete(ctx, key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if a.secrets != nil {
		a.secrets.Invalidate()
	}
	return firstErr
}
