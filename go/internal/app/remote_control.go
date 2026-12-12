package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
)

// UI Milestone 70: client-local remote playback commands.
//
// This file owns the target side of Core M38: the local master switch, the
// bounded controller allow-list, the consent dialog answers and the bridge from
// the daemon stream to the Qt player. It never opens a stream itself (the
// daemon client owns that) and never executes playback (the app emits a
// `remote.command` event and Qt calls `remote.player.result` back).

const (
	remoteControlConsentDays = 90
	remoteControlMaxPending  = 8
)

type remoteConsentDTO struct {
	TokenID         string   `json:"token_id"`
	Label           string   `json:"label"`
	Scopes          []string `json:"scopes"`
	GrantedAtUnixMS int64    `json:"granted_at_unix_ms"`
	ExpiresAtUnixMS int64    `json:"expires_at_unix_ms"`
}

type remoteDaemonDTO struct {
	ConsoleEnabled bool     `json:"console_enabled"`
	Bind           string   `json:"bind,omitempty"`
	LANURLs        []string `json:"lan_urls,omitempty"`
	TLSEnabled     bool     `json:"tls_enabled"`
	LANExposed     bool     `json:"lan_exposed"`
	PlayersOnline  uint32   `json:"players_online"`
}

type remoteControlDTO struct {
	Enabled           bool               `json:"enabled"`
	ShowCommandToasts bool               `json:"show_command_toasts"`
	Capability        bool               `json:"capability"`
	CapabilityMessage string             `json:"capability_message,omitempty"`
	Daemon            *remoteDaemonDTO   `json:"daemon,omitempty"`
	Consents          []remoteConsentDTO `json:"consents"`
	Lease             daemon.RemoteLease `json:"lease"`
}

type remoteControlSetRequest struct {
	Enabled           *bool `json:"enabled"`
	ShowCommandToasts *bool `json:"show_command_toasts"`
}

type remoteConsentGrantRequest struct {
	RequestID string   `json:"request_id"`
	Scopes    []string `json:"scopes"`
}

type remoteConsentDenyRequest struct {
	RequestID string `json:"request_id"`
}

type remoteConsentRevokeRequest struct {
	TokenID string `json:"token_id"`
}

type remoteStatePublishRequest struct {
	Playing    bool   `json:"playing"`
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Volume     uint32 `json:"volume"`
	Revision   uint64 `json:"revision"`
}

type remoteOwnerInputRequest struct {
	Action string `json:"action"`
}

type remoteCommandResultRequest struct {
	CommandID string `json:"command_id"`
	Status    string `json:"status"`
	ErrorCode string `json:"error_code"`
}

// remotePlayerEventHandler receives stream events on the daemon client
// goroutine. It only records bounded state and emits an event; it never blocks.
type remotePlayerEventHandler struct{ router *Router }

func (h remotePlayerEventHandler) OnRemoteCommand(cmd daemon.RemoteCommand) {
	_ = h.router.Emit("remote.player.command", cmd)
}

func (h remotePlayerEventHandler) OnRemoteConsentRequest(req daemon.RemoteConsentRequest) {
	h.router.storeRemoteRequest(req)
	_ = h.router.Emit("remote.player.consentRequest", req)
}

func (h remotePlayerEventHandler) OnRemoteLease(lease daemon.RemoteLease) {
	h.router.mu.Lock()
	h.router.remoteLease = lease
	h.router.mu.Unlock()
	_ = h.router.Emit("remote.player.lease", lease)
}

// storeRemoteRequest keeps at most remoteControlMaxPending prompts, dropping
// expired ones first.
func (r *Router) storeRemoteRequest(req daemon.RemoteConsentRequest) {
	now := time.Now().UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.remoteRequests == nil {
		r.remoteRequests = make(map[string]daemon.RemoteConsentRequest, 4)
	}
	for id, pending := range r.remoteRequests {
		if pending.ExpiresAtMS > 0 && pending.ExpiresAtMS <= now {
			delete(r.remoteRequests, id)
		}
	}
	if len(r.remoteRequests) >= remoteControlMaxPending {
		for id := range r.remoteRequests {
			delete(r.remoteRequests, id)
			break
		}
	}
	r.remoteRequests[req.RequestID] = req
}

func (r *Router) takeRemoteRequest(requestID string) (daemon.RemoteConsentRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	req, ok := r.remoteRequests[requestID]
	if !ok {
		return daemon.RemoteConsentRequest{}, false
	}
	delete(r.remoteRequests, requestID)
	if req.ExpiresAtMS > 0 && req.ExpiresAtMS <= time.Now().UnixMilli() {
		return daemon.RemoteConsentRequest{}, false
	}
	return req, true
}

func (r *Router) remoteLeaseSnapshot() daemon.RemoteLease {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.remoteLease
}

// remoteControlState builds the DTO rendered by Settings and the player chip.
func (r *Router) remoteControlState(daemonClient *daemon.Client, store *config.SettingsStore) remoteControlDTO {
	settings := config.Settings{}
	if store != nil {
		settings = store.Get()
	}
	dto := remoteControlDTO{
		Enabled:           settings.RemoteControl.Enabled,
		ShowCommandToasts: settings.RemoteControl.ShowCommandToasts,
		Consents:          remoteConsentDTOs(settings.RemoteControl.Consents),
		Lease:             r.remoteLeaseSnapshot(),
	}
	dto.Capability, dto.CapabilityMessage = remoteControlCapability(daemonClient)
	if daemonClient != nil {
		if rc := daemonClient.Status().RemoteControl; rc != nil {
			dto.Daemon = &remoteDaemonDTO{
				ConsoleEnabled: rc.Enabled,
				Bind:           rc.Bind,
				LANURLs:        append([]string(nil), rc.LANURLs...),
				TLSEnabled:     rc.TLSEnabled,
				LANExposed:     rc.LANExposed,
				PlayersOnline:  rc.PlayersOnline,
			}
		}
	}
	return dto
}

func remoteControlCapability(daemonClient *daemon.Client) (bool, string) {
	if daemonClient == nil {
		return false, "peerpolisd is not connected. Remote playback control needs a running daemon."
	}
	if !daemonClient.IsConnected() {
		return false, "peerpolisd is not connected. Remote playback control needs a running daemon."
	}
	if daemonClient.SupportsFeature(context.Background(), daemon.FeatureRemotePlayer) {
		return true, ""
	}
	return false, daemon.FeatureMessageForVersion(daemon.FeatureRemotePlayer, daemonClient.Status().Version)
}

func remoteConsentDTOs(in []config.RemoteControlConsent) []remoteConsentDTO {
	out := make([]remoteConsentDTO, 0, len(in))
	for _, c := range in {
		out = append(out, remoteConsentDTO{
			TokenID:         c.TokenID,
			Label:           c.Label,
			Scopes:          append([]string(nil), c.Scopes...),
			GrantedAtUnixMS: c.GrantedAtUnixMS,
			ExpiresAtUnixMS: c.ExpiresAtUnixMS,
		})
	}
	return out
}

func remoteGrantsFromSettings(in []config.RemoteControlConsent) []daemon.RemoteConsentGrant {
	out := make([]daemon.RemoteConsentGrant, 0, len(in))
	for _, c := range in {
		out = append(out, daemon.RemoteConsentGrant{
			TokenID:   c.TokenID,
			Label:     c.Label,
			Scopes:    append([]string(nil), c.Scopes...),
			GrantedAt: time.UnixMilli(c.GrantedAtUnixMS),
			ExpiresAt: time.UnixMilli(c.ExpiresAtUnixMS),
		})
	}
	return out
}

func (r *Router) handleRemoteControlGet(daemonClient *daemon.Client, store *config.SettingsStore, _ []byte) []byte {
	return EncodeOK(r.remoteControlState(daemonClient, store))
}

func (r *Router) handleRemoteControlSet(daemonClient *daemon.Client, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req remoteControlSetRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.set request."))
	}
	if req.Enabled == nil && req.ShowCommandToasts == nil {
		return EncodeErrorCode("invalid_argument", errors.New("remote.player.set requires enabled or show_command_toasts."))
	}
	updated, err := store.Mutate(func(s *config.Settings) error {
		if req.Enabled != nil {
			s.RemoteControl.Enabled = *req.Enabled
		}
		if req.ShowCommandToasts != nil {
			s.RemoteControl.ShowCommandToasts = *req.ShowCommandToasts
		}
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if req.Enabled != nil && daemonClient != nil {
		daemonClient.SetRemotePlayerEnabled(*req.Enabled)
	}
	dto := r.remoteControlState(daemonClient, store)
	_ = r.Emit("remote.player.updated", dto)
	_ = updated
	return EncodeOK(dto)
}

func (r *Router) handleRemoteConsentGrant(daemonClient *daemon.Client, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req remoteConsentGrantRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.consentGrant request."))
	}
	pending, ok := r.takeRemoteRequest(strings.TrimSpace(req.RequestID))
	if !ok {
		return EncodeErrorCode("request_expired", errors.New("That consent request expired. Ask to control again."))
	}
	scopes := normalizeRemoteConsentScopes(req.Scopes)
	now := time.Now()
	consent := config.RemoteControlConsent{
		TokenID:         pending.ControllerToken,
		Label:           pending.ControllerLabel,
		Scopes:          scopes,
		GrantedAtUnixMS: now.UnixMilli(),
		ExpiresAtUnixMS: now.Add(remoteControlConsentDays * 24 * time.Hour).UnixMilli(),
	}
	updated, err := store.Mutate(func(s *config.Settings) error {
		next := make([]config.RemoteControlConsent, 0, len(s.RemoteControl.Consents)+1)
		next = append(next, consent)
		for _, c := range s.RemoteControl.Consents {
			if c.TokenID != consent.TokenID {
				next = append(next, c)
			}
		}
		s.RemoteControl.Consents = next
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if daemonClient != nil {
		daemonClient.SetRemotePlayerGrants(remoteGrantsFromSettings(updated.RemoteControl.Consents))
		daemonClient.DecideRemoteConsent(pending.RequestID, true, scopes)
	}
	dto := r.remoteControlState(daemonClient, store)
	_ = r.Emit("remote.player.updated", dto)
	return EncodeOK(map[string]any{"granted": true, "consents": dto.Consents})
}

func (r *Router) handleRemoteConsentDeny(daemonClient *daemon.Client, store *config.SettingsStore, reqJSON []byte) []byte {
	var req remoteConsentDenyRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.consentDeny request."))
	}
	pending, ok := r.takeRemoteRequest(strings.TrimSpace(req.RequestID))
	if !ok {
		return EncodeErrorCode("request_expired", errors.New("That consent request already expired."))
	}
	if daemonClient != nil {
		daemonClient.DecideRemoteConsent(pending.RequestID, false, nil)
	}
	return EncodeOK(map[string]any{"granted": false})
}

func (r *Router) handleRemoteConsentRevoke(daemonClient *daemon.Client, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req remoteConsentRevokeRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.consentRevoke request."))
	}
	tokenID := strings.TrimSpace(req.TokenID)
	if tokenID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("remote.player.consentRevoke requires token_id."))
	}
	updated, err := store.Mutate(func(s *config.Settings) error {
		next := make([]config.RemoteControlConsent, 0, len(s.RemoteControl.Consents))
		for _, c := range s.RemoteControl.Consents {
			if c.TokenID != tokenID {
				next = append(next, c)
			}
		}
		s.RemoteControl.Consents = next
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if daemonClient != nil {
		daemonClient.SetRemotePlayerGrants(remoteGrantsFromSettings(updated.RemoteControl.Consents))
	}
	dto := r.remoteControlState(daemonClient, store)
	_ = r.Emit("remote.player.updated", dto)
	return EncodeOK(map[string]any{"revoked": true, "consents": dto.Consents})
}

func (r *Router) handleRemoteConsentRevokeAll(daemonClient *daemon.Client, store *config.SettingsStore, _ []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	_, err := store.Mutate(func(s *config.Settings) error {
		s.RemoteControl.Consents = []config.RemoteControlConsent{}
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if daemonClient != nil {
		daemonClient.SetRemotePlayerGrants(nil)
	}
	dto := r.remoteControlState(daemonClient, store)
	_ = r.Emit("remote.player.updated", dto)
	return EncodeOK(map[string]any{"revoked": true, "consents": dto.Consents})
}

func normalizeRemoteConsentScopes(raw []string) []string {
	scopes := make([]string, 0, 2)
	hasTransport := false
	hasVolume := false
	for _, s := range raw {
		switch strings.TrimSpace(s) {
		case "transport":
			hasTransport = true
		case "volume":
			hasVolume = true
		}
	}
	if !hasTransport {
		hasTransport = true
	}
	scopes = append(scopes, "transport")
	if hasVolume {
		scopes = append(scopes, "volume")
	}
	return scopes
}

func (r *Router) handleRemoteStatePublish(daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil {
		return EncodeOK(map[string]any{"ignored": true})
	}
	var req remoteStatePublishRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.statePublish request."))
	}
	daemonClient.SetRemotePlayerState(daemon.RemotePlayerState{
		Playing:    req.Playing,
		Title:      req.Title,
		Artist:     req.Artist,
		PositionMS: req.PositionMS,
		DurationMS: req.DurationMS,
		Volume:     req.Volume,
		Revision:   req.Revision,
	})
	return EncodeOK(map[string]any{"published": true})
}

func (r *Router) handleRemoteOwnerInput(daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil {
		return EncodeOK(map[string]any{"ignored": true})
	}
	var req remoteOwnerInputRequest
	_ = json.Unmarshal(reqJSON, &req)
	daemonClient.SendRemoteOwnerInput(strings.TrimSpace(req.Action))
	return EncodeOK(map[string]any{"sent": true})
}

func (r *Router) handleRemoteCommandResult(daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil {
		return EncodeOK(map[string]any{"ignored": true})
	}
	var req remoteCommandResultRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid remote.player.result request."))
	}
	daemonClient.CompleteRemoteCommand(strings.TrimSpace(req.CommandID), strings.TrimSpace(req.Status), strings.TrimSpace(req.ErrorCode))
	return EncodeOK(map[string]any{"sent": true})
}
