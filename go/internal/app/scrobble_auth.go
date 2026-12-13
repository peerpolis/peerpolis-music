package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

// Stable machine codes for the scrobble authorization commands. The UI branches on
// these instead of parsing messages.
const (
	codeScrobbleAppCredentialMissing = "scrobble_app_credential_missing"
	codeScrobbleKeyringUnavailable   = "scrobble_keyring_unavailable"
	codeScrobbleProviderUnsupported  = "scrobble_provider_unsupported"
	codeScrobbleAuthFailed           = "scrobble_auth_failed"
)

type scrobbleAuthBeginRequest struct {
	Provider string `json:"provider"`
}

type scrobbleAuthCompleteRequest struct {
	FlowID string `json:"flow_id"`
}

type scrobbleAuthDisconnectRequest struct {
	Provider             string `json:"provider"`
	PurgeQueue           bool   `json:"purge_queue"`
	ForgetUserCredential bool   `json:"forget_user_credential"`
}

type scrobbleAuthTokenRequest struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
}

type scrobbleQueuePurgeRequest struct {
	Provider string `json:"provider"`
	Status   string `json:"status"`
}

func scrobbleAuthErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, metadata.ErrAuthCredentialMissing):
		return codeScrobbleAppCredentialMissing
	case errors.Is(err, metadata.ErrAuthKeyringUnavailable), errors.Is(err, metadata.ErrSecretsUnavailable):
		return codeScrobbleKeyringUnavailable
	case errors.Is(err, metadata.ErrAuthProviderUnsupported):
		return codeScrobbleProviderUnsupported
	case errors.Is(err, metadata.ErrAuthInvalidTokenShape):
		return "invalid_argument"
	default:
		return codeScrobbleAuthFailed
	}
}

// handleScrobbleAuthBegin starts or resumes a Last.fm browser authorization.
func (r *Router) handleScrobbleAuthBegin(ctx context.Context, auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req scrobbleAuthBeginRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.begin request: %w", err))
		}
	}
	if strings.TrimSpace(req.Provider) == "" {
		req.Provider = metadata.ScrobbleProviderLastFM
	}
	res, err := auth.Begin(ctx, req.Provider)
	if err != nil {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	return EncodeOK(res)
}

// handleScrobbleAuthComplete performs one polling step of the auth flow. Expected
// outcomes (pending, expired) are states in an OK envelope, never errors.
func (r *Router) handleScrobbleAuthComplete(ctx context.Context, auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req scrobbleAuthCompleteRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.complete request: %w", err))
	}
	if strings.TrimSpace(req.FlowID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("scrobble.auth.complete requires flow_id"))
	}
	res, err := auth.Complete(ctx, req.FlowID)
	if err != nil {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	if res.State == metadata.AuthStateConnected {
		r.publishScrobbleAuthChange(ctx, metadata.ScrobbleProviderLastFM, res.State, res.Account)
	}
	return EncodeOK(res)
}

// handleScrobbleAuthCancel abandons a pending flow.
func (r *Router) handleScrobbleAuthCancel(auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req scrobbleAuthCompleteRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.cancel request: %w", err))
		}
	}
	return EncodeOK(auth.Cancel(req.FlowID))
}

// handleScrobbleAuthDisconnect forgets local credentials and reports what was kept.
func (r *Router) handleScrobbleAuthDisconnect(
	ctx context.Context,
	settingsStore *config.SettingsStore,
	scrobbler *metadata.Scrobbler,
	auth *metadata.ScrobbleAuth,
	reqJSON []byte,
) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	if settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req scrobbleAuthDisconnectRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.disconnect request: %w", err))
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		return EncodeErrorCode("invalid_argument", errors.New("scrobble.auth.disconnect requires provider"))
	}
	res, err := auth.Disconnect(ctx, metadata.DisconnectOptions{
		Provider:             provider,
		PurgeQueue:           req.PurgeQueue,
		ForgetUserCredential: req.ForgetUserCredential,
	})
	if err != nil {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}

	updated, mutateErr := settingsStore.Mutate(func(s *config.Settings) error {
		switch provider {
		case metadata.ScrobbleProviderLastFM:
			s.Scrobble.LastFMEnabled = false
			s.Scrobble.LastFMAccount = ""
		case metadata.ScrobbleProviderListenBrainz:
			s.Scrobble.ListenBrainzEnabled = false
		default:
			s.Scrobble.LastFMEnabled = false
			s.Scrobble.LastFMAccount = ""
			s.Scrobble.ListenBrainzEnabled = false
		}
		return nil
	})
	if mutateErr != nil {
		return EncodeError(fmt.Errorf("persist scrobble disconnect: %w", mutateErr))
	}
	if scrobbler != nil {
		scrobbler.UpdateSettings(updated.Scrobble)
	}
	r.publishScrobbleAuthChange(ctx, provider, metadata.AuthStateDisconnected, "")
	_ = r.Emit("settings.updated", config.SettingsBridgePayload(updated))
	return EncodeOK(res)
}

// handleScrobbleAuthSetToken stores a ListenBrainz user token in the secret store.
func (r *Router) handleScrobbleAuthSetToken(
	ctx context.Context,
	settingsStore *config.SettingsStore,
	scrobbler *metadata.Scrobbler,
	auth *metadata.ScrobbleAuth,
	reqJSON []byte,
) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req scrobbleAuthTokenRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.setToken request: %w", err))
	}
	if strings.ToLower(strings.TrimSpace(req.Provider)) != metadata.ScrobbleProviderListenBrainz {
		return EncodeErrorCode(codeScrobbleProviderUnsupported, metadata.ErrAuthProviderUnsupported)
	}
	hint, err := auth.SetListenBrainzToken(ctx, req.Token)
	if err != nil {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	updated, mutateErr := settingsStore.Mutate(func(s *config.Settings) error {
		s.Scrobble.ListenBrainzEnabled = true
		return nil
	})
	if mutateErr != nil {
		return EncodeError(fmt.Errorf("persist ListenBrainz token: %w", mutateErr))
	}
	if scrobbler != nil {
		scrobbler.UpdateSettings(updated.Scrobble)
	}
	_ = r.Emit("settings.updated", config.SettingsBridgePayload(updated))
	return EncodeOK(map[string]any{
		"configured": true,
		"token_hint": hint,
	})
}

// handleScrobbleAuthClearToken forgets the ListenBrainz token.
func (r *Router) handleScrobbleAuthClearToken(
	ctx context.Context,
	settingsStore *config.SettingsStore,
	scrobbler *metadata.Scrobbler,
	auth *metadata.ScrobbleAuth,
	reqJSON []byte,
) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		var req scrobbleAuthTokenRequest
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.clearToken request: %w", err))
		}
		if p := strings.ToLower(strings.TrimSpace(req.Provider)); p != "" && p != metadata.ScrobbleProviderListenBrainz {
			return EncodeErrorCode(codeScrobbleProviderUnsupported, metadata.ErrAuthProviderUnsupported)
		}
	}
	if err := auth.ClearListenBrainzToken(ctx); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	updated, mutateErr := settingsStore.Mutate(func(s *config.Settings) error {
		s.Scrobble.ListenBrainzEnabled = false
		return nil
	})
	if mutateErr != nil {
		return EncodeError(fmt.Errorf("persist ListenBrainz clear: %w", mutateErr))
	}
	if scrobbler != nil {
		scrobbler.UpdateSettings(updated.Scrobble)
	}
	_ = r.Emit("settings.updated", config.SettingsBridgePayload(updated))
	return EncodeOK(map[string]any{"configured": false})
}

// handleScrobbleQueuePurge deletes local scrobble rows by provider/status.
func (r *Router) handleScrobbleQueuePurge(ctx context.Context, auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req scrobbleQueuePurgeRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.queue.purge request: %w", err))
		}
	}
	purged, err := auth.PurgeQueue(ctx, req.Provider, req.Status)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	return EncodeOK(map[string]any{"purged": purged})
}

func (r *Router) publishScrobbleAuthChange(ctx context.Context, provider, state, account string) {
	payload := map[string]any{
		"provider": provider,
		"state":    state,
	}
	if strings.TrimSpace(account) != "" {
		payload["account"] = strings.TrimSpace(account)
	}
	_ = r.Emit("scrobble.auth.updated", payload)
	if scrobbler := r.currentScrobbler(); scrobbler != nil {
		if status, err := scrobbler.Status(ctx); err == nil {
			_ = r.Emit("scrobble.updated", status.Queue)
		}
	}
}

func (r *Router) currentScrobbler() *metadata.Scrobbler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.scrobbler
}

// migrateLegacyScrobbleSecrets moves credentials found in a pre-M79 settings.json
// into the secret store exactly once.
//
// The legacy values were already at rest in a 0600 settings.json, so when no OS
// keyring is available the 0600 file backend is used without asking again: moving
// them there is not a security downgrade, and refusing would lose a working
// configuration. If every backend fails, nothing is cleared and the next start
// retries with the values still on disk.
func (r *Router) migrateLegacyScrobbleSecrets(ctx context.Context, settingsStore *config.SettingsStore, store secretstore.Store, secrets *metadata.CachedSecrets) {
	if settingsStore == nil || store == nil {
		return
	}
	legacy := settingsStore.Get().Scrobble.TakeLegacySecrets()
	if !legacy.Present() {
		return
	}

	if !store.Available(ctx) {
		if _, err := settingsStore.Mutate(func(s *config.Settings) error {
			s.Scrobble.AllowFileSecretFallback = true
			return nil
		}); err != nil {
			r.logWarn("scrobble secrets: cannot enable the local fallback for migration", "error", err)
			return
		}
		if !store.Available(ctx) {
			r.logWarn("scrobble secrets: no backend can store the existing credentials; keeping them on disk")
			return
		}
	}

	pending := []struct {
		key   string
		value string
	}{
		{secretstore.KeyLastFMSession, legacy.LastFMSessionKey},
		{secretstore.KeyLastFMUserAPIKey, legacy.LastFMAPIKey},
		{secretstore.KeyLastFMUserAPISecret, legacy.LastFMAPISecret},
		{secretstore.KeyListenBrainzToken, legacy.ListenBrainzToken},
	}
	migrated := 0
	for _, item := range pending {
		if strings.TrimSpace(item.value) == "" {
			continue
		}
		if err := store.Put(ctx, item.key, item.value); err != nil {
			r.logWarn("scrobble secrets: migration write failed; keeping the legacy values on disk", "error", err)
			return
		}
		migrated++
	}
	if migrated == 0 {
		return
	}
	if _, err := settingsStore.Mutate(func(s *config.Settings) error {
		s.Scrobble.LegacySecrets = config.LegacyScrobbleSecrets{}
		return nil
	}); err != nil {
		r.logWarn("scrobble secrets: migrated credentials but could not rewrite settings.json", "error", err)
	}
	if secrets != nil {
		secrets.Invalidate()
	}
	r.logInfo("scrobble secrets migrated out of settings.json", "count", migrated, "backend", store.Backend())
}

func (r *Router) logWarn(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Warn(msg, args...)
	}
}

func (r *Router) logInfo(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Info(msg, args...)
	}
}

// scrobbleAuthValue returns the auth service under the router lock.
func (r *Router) scrobbleAuthValue() *metadata.ScrobbleAuth {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.scrobbleAuth
}

// scrobblePresence projects which credentials are stored, without any value.
func (r *Router) scrobblePresence() config.ScrobblePresence {
	scrobbler := r.currentScrobbler()
	if scrobbler == nil {
		return config.ScrobblePresence{}
	}
	status, err := scrobbler.Status(context.Background())
	if err != nil {
		return config.ScrobblePresence{}
	}
	return config.ScrobblePresence{
		ListenBrainzConfigured: status.ListenBrainzConfigured,
		LastFMConfigured:       status.LastFM.Configured,
		LastFMSessionStored:    status.LastFM.Configured,
	}
}

// handleScrobbleAuthSetUserCredential stores a user-supplied Last.fm app credential.
func (r *Router) handleScrobbleAuthSetUserCredential(
	ctx context.Context,
	auth *metadata.ScrobbleAuth,
	reqJSON []byte,
) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	var req struct {
		Provider  string `json:"provider"`
		APIKey    string `json:"api_key"`
		APISecret string `json:"api_secret"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.setUserCredential request: %w", err))
	}
	if p := strings.ToLower(strings.TrimSpace(req.Provider)); p != "" && p != metadata.ScrobbleProviderLastFM {
		return EncodeErrorCode(codeScrobbleProviderUnsupported, metadata.ErrAuthProviderUnsupported)
	}
	if err := auth.SetLastFMUserCredential(ctx, req.APIKey, req.APISecret); err != nil {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	return EncodeOK(map[string]any{"stored": true, "source": metadata.AppCredentialSourceUser})
}

// handleScrobbleAuthClearUserCredential forgets a user-supplied app credential.
func (r *Router) handleScrobbleAuthClearUserCredential(ctx context.Context, auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if auth == nil {
		return EncodeError(errors.New("scrobble auth is not initialized"))
	}
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		var req struct {
			Provider string `json:"provider"`
		}
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid scrobble.auth.clearUserCredential request: %w", err))
		}
	}
	if err := auth.ClearLastFMUserCredential(ctx); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
		return EncodeErrorCode(scrobbleAuthErrorCode(err), err)
	}
	return EncodeOK(map[string]any{"stored": false})
}
