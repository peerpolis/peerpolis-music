package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DebridProviderDTO is the token-free provider projection sent to QML.
type DebridProviderDTO struct {
	ID                  string `json:"id"`
	Kind                string `json:"kind"`
	Name                string `json:"name"`
	BaseURL             string `json:"base_url,omitempty"`
	Enabled             bool   `json:"enabled"`
	PriorityOrder       int    `json:"priority_order"`
	TokenSet            bool   `json:"token_set"`
	TokenHint           string `json:"token_hint"`
	AccountLabel        string `json:"account_label,omitempty"`
	Plan                string `json:"plan,omitempty"`
	PlanExpiresAtUnix   int64  `json:"plan_expires_at_unix,omitempty"`
	CloudSupported      bool   `json:"cloud_supported"`
	CloudUnsupportedWhy string `json:"cloud_unsupported_reason,omitempty"`
	LastTestAtUnix      int64  `json:"last_test_at_unix,omitempty"`
	LastTestOK          bool   `json:"last_test_ok"`
	LastError           string `json:"last_error,omitempty"`
}

type DebridProvidersListResponse struct {
	Providers             []DebridProviderDTO `json:"providers"`
	DebridEnabled         bool                `json:"debrid_enabled"`
	PreferDebridOverSwarm bool                `json:"prefer_debrid_over_swarm"`
	Supported             bool                `json:"supported"`
	Message               string              `json:"message"`
}

type DebridProviderRequest struct {
	ID            string `json:"id,omitempty"`
	Kind          string `json:"kind,omitempty"`
	Name          string `json:"name,omitempty"`
	Token         string `json:"token,omitempty"`
	BaseURL       string `json:"base_url,omitempty"`
	Enabled       *bool  `json:"enabled,omitempty"`
	PriorityOrder int    `json:"priority_order,omitempty"`
}

type DebridToggleRequest struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type DebridReorderRequest struct {
	IDs []string `json:"ids"`
}

type DebridTestRequest struct {
	ProviderID string `json:"provider_id"`
	InfoHash   string `json:"info_hash,omitempty"`
	MagnetURI  string `json:"magnet_uri,omitempty"`
	FileIndex  int32  `json:"file_index,omitempty"`
}

type DebridInstantCache struct {
	Checked   bool   `json:"checked"`
	Cached    bool   `json:"cached"`
	FileIndex int32  `json:"file_index,omitempty"`
	SizeBytes uint64 `json:"size_bytes,omitempty"`
	Message   string `json:"message,omitempty"`
}

type DebridTestResponse struct {
	Success       bool               `json:"success"`
	ProviderID    string             `json:"provider_id"`
	AccountLabel  string             `json:"account_label,omitempty"`
	Plan          string             `json:"plan,omitempty"`
	ExpiresAtUnix int64              `json:"expires_at_unix,omitempty"`
	LatencyMS     int64              `json:"latency_ms"`
	InstantCache  DebridInstantCache `json:"instant_cache"`
	ErrorCode     string             `json:"error_code,omitempty"`
	Message       string             `json:"message,omitempty"`
}

func cloudCapableKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "realdebrid", "torbox", "alldebrid", "generic":
		return true
	}
	return false
}

func cloudUnsupportedReason(kind string) string {
	if cloudCapableKind(kind) {
		return ""
	}
	return "Cloud caching is not available for this provider."
}

func providerDTO(p config.DebridProviderSettings) DebridProviderDTO {
	return DebridProviderDTO{
		ID: p.ID, Kind: p.Kind, Name: p.Name, BaseURL: p.BaseURL, Enabled: p.Enabled,
		PriorityOrder: p.PriorityOrder, TokenSet: strings.TrimSpace(p.Token) != "",
		TokenHint: config.TokenHint(p.Token), AccountLabel: p.AccountLabel, Plan: p.Plan,
		PlanExpiresAtUnix: p.PlanExpiresAt,
		LastTestAtUnix:    p.LastTestAtUnix, LastTestOK: p.LastTestOK, LastError: p.LastError,
		CloudSupported: cloudCapableKind(p.Kind), CloudUnsupportedWhy: cloudUnsupportedReason(p.Kind),
	}
}

// buildDebridProviderConfigs returns configs for enabled providers.
func buildDebridProviderConfigs(s config.Settings, userAgent string, metrics *resolvers.DebridMetrics) []resolvers.DebridProviderConfig {
	out := make([]resolvers.DebridProviderConfig, 0, len(s.Debrid.Providers))
	for _, p := range s.Debrid.Providers {
		if !p.Enabled || strings.TrimSpace(p.Token) == "" {
			continue
		}
		out = append(out, resolvers.DebridProviderConfig{
			ID: p.ID, Kind: p.Kind, Name: p.Name, BaseURL: p.BaseURL,
			Token: p.Token, Priority: p.PriorityOrder, UserAgent: userAgent, Metrics: metrics,
		})
	}
	return out
}

// buildDebridRegistry constructs the live registry from settings.
func buildDebridRegistry(s config.Settings, userAgent string, metrics *resolvers.DebridMetrics) (*resolvers.DebridProviderRegistry, error) {
	return resolvers.NewDebridProviderRegistry(buildDebridProviderConfigs(s, userAgent, metrics))
}

func debridErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, resolvers.ErrDebridAuth):
		return "provider_auth"
	case errors.Is(err, resolvers.ErrDebridRateLimited):
		return "provider_rate_limited"
	case errors.Is(err, resolvers.ErrDebridNoCache):
		return "provider_no_cache"
	case errors.Is(err, resolvers.ErrDebridUnavailable):
		return "provider_unavailable"
	case status.Code(err) == codes.Unimplemented:
		return "unsupported_daemon"
	case status.Code(err) == codes.AlreadyExists:
		return "delivery_conflict"
	default:
		return "internal"
	}
}

func debridCapability(supported bool) (bool, string) {
	if supported {
		return true, ""
	}
	return false, daemon.FeatureDisabledMessage(daemon.FeatureDebrid)
}

func (r *Router) handleDebridProvidersList(store *config.SettingsStore, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	settings := store.Get()
	providers := make([]DebridProviderDTO, 0, len(settings.Debrid.Providers))
	for _, p := range settings.Debrid.Providers {
		providers = append(providers, providerDTO(p))
	}
	supported := daemonClient != nil && daemonClient.IsConnected() && daemonClient.SupportsDebridStreams()
	return EncodeOK(DebridProvidersListResponse{
		Providers: providers, DebridEnabled: settings.Debrid.Enabled,
		PreferDebridOverSwarm: settings.Playback.PreferDebridOverSwarm,
		Supported:             supported, Message: daemon.FeatureDisabledMessage(daemon.FeatureDebrid),
	})
}

func (r *Router) handleDebridProvidersSave(ctx context.Context, store *config.SettingsStore, resolver *resolvers.StreamResolver, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req DebridProviderRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid debrid.providers.save request: %w", err))
	}
	current := store.Get()
	var existing *config.DebridProviderSettings
	for i := range current.Debrid.Providers {
		if req.ID != "" && current.Debrid.Providers[i].ID == req.ID {
			existing = &current.Debrid.Providers[i]
			break
		}
	}
	if req.ID != "" && existing == nil {
		return EncodeErrorCode("not_found", errors.New("provider not found"))
	}

	kind := config.NormalizeProviderKind(req.Kind)
	if kind == "" && existing != nil {
		kind = existing.Kind
	}
	if kind == "" {
		return EncodeErrorCode("invalid_argument", errors.New("provider kind is required"))
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL == "" && existing != nil {
		baseURL = existing.BaseURL
	}
	if err := resolvers.ValidateProviderBaseURL(baseURL); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if kind == "generic" && strings.TrimSpace(baseURL) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("generic providers require base_url"))
	}

	token := strings.TrimSpace(req.Token)
	if token == "" && existing != nil {
		token = existing.Token
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}
	if enabled && token == "" {
		return EncodeErrorCode("invalid_argument", errors.New("enabling a provider requires a token"))
	}

	saved := config.DebridProviderSettings{
		ID: req.ID, Kind: kind, Name: strings.TrimSpace(req.Name), BaseURL: baseURL,
		Token: token, Enabled: enabled,
	}
	if existing != nil {
		saved.ID = existing.ID
		saved.AccountLabel = existing.AccountLabel
		saved.LastTestAtUnix = existing.LastTestAtUnix
		saved.LastTestOK = existing.LastTestOK
		saved.LastError = existing.LastError
		saved.PriorityOrder = existing.PriorityOrder
		// UI M26: editing a provider must not silently revoke its source-fill opt-in.
		saved.SourceServe = existing.SourceServe
		if saved.Name == "" {
			saved.Name = existing.Name
		}
	} else {
		saved.ID = generateDebridProviderID(current, kind, baseURL)
	}
	if req.PriorityOrder > 0 {
		saved.PriorityOrder = req.PriorityOrder
	}
	if saved.PriorityOrder <= 0 {
		saved.PriorityOrder = normalizeNewPriority(current.Debrid.Providers, 0)
	}
	if saved.Name == "" {
		saved.Name = kind
	}

	updated, err := store.Mutate(func(next *config.Settings) error {
		if existing != nil {
			for i := range next.Debrid.Providers {
				if next.Debrid.Providers[i].ID == saved.ID {
					next.Debrid.Providers[i] = saved
					return nil
				}
			}
			return errors.New("provider disappeared during save")
		}
		next.Debrid.Providers = append(next.Debrid.Providers, saved)
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	oldToken := ""
	if existing != nil {
		oldToken = existing.Token
	}
	r.refreshDebridAfterSettingsChange(ctx, store, resolver, r.debridAvailability, oldToken != "" && oldToken != saved.Token, saved.ID)
	_ = r.Emit("debrid.providers.updated", map[string]any{"action": "save", "provider_id": saved.ID})
	return EncodeOK(map[string]any{"provider": providerDTO(saved), "debrid_enabled": updated.Debrid.Enabled})
}

func normalizeNewPriority(existing []config.DebridProviderSettings, requested int) int {
	if requested > 0 {
		return requested
	}
	max := 0
	for _, p := range existing {
		if p.PriorityOrder > max {
			max = p.PriorityOrder
		}
	}
	return max + 10
}

func generateDebridProviderID(s config.Settings, kind, baseURL string) string {
	host := "default"
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		host = strings.NewReplacer(".", "-", ":", "-").Replace(strings.ToLower(u.Hostname()))
	}
	prefix := kind + "-" + host + "-"
	used := make(map[string]struct{}, len(s.Debrid.Providers))
	for _, p := range s.Debrid.Providers {
		used[p.ID] = struct{}{}
	}
	for i := 1; i < 1000; i++ {
		id := fmt.Sprintf("%s%d", prefix, i)
		if _, ok := used[id]; !ok {
			return id
		}
	}
	return prefix + "x"
}

func (r *Router) handleDebridProvidersRemove(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.ID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("id is required"))
	}
	found := false
	_, err := store.Mutate(func(next *config.Settings) error {
		out := next.Debrid.Providers[:0]
		for _, p := range next.Debrid.Providers {
			if p.ID == req.ID {
				found = true
				continue
			}
			out = append(out, p)
		}
		next.Debrid.Providers = out
		return nil
	})
	if err != nil {
		return EncodeError(err)
	}
	if !found {
		return EncodeErrorCode("not_found", errors.New("provider not found"))
	}
	if r.debridCloud != nil {
		r.debridCloud.OnProviderRemoved(req.ID)
	}
	r.refreshDebridAfterSettingsChange(ctx, store, r.resolver, r.debridAvailability, true, req.ID)
	_ = r.Emit("debrid.providers.updated", map[string]any{"action": "remove", "provider_id": req.ID})
	return EncodeOK(map[string]any{"removed": true})
}

func (r *Router) handleDebridProvidersToggle(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req DebridToggleRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.ID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("id is required"))
	}
	var dto DebridProviderDTO
	found := false
	_, err := store.Mutate(func(next *config.Settings) error {
		for i := range next.Debrid.Providers {
			if next.Debrid.Providers[i].ID != req.ID {
				continue
			}
			found = true
			if req.Enabled && strings.TrimSpace(next.Debrid.Providers[i].Token) == "" {
				return errors.New("enabling a provider requires a token")
			}
			next.Debrid.Providers[i].Enabled = req.Enabled
			dto = providerDTO(next.Debrid.Providers[i])
			return nil
		}
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if !found {
		return EncodeErrorCode("not_found", errors.New("provider not found"))
	}
	r.refreshDebridAfterSettingsChange(ctx, store, r.resolver, r.debridAvailability, false, req.ID)
	_ = r.Emit("debrid.providers.updated", map[string]any{"action": "toggle", "provider_id": req.ID, "enabled": req.Enabled})
	return EncodeOK(map[string]any{"provider": dto})
}

func (r *Router) handleDebridProvidersReorder(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req DebridReorderRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	updated, err := store.Mutate(func(next *config.Settings) error {
		if len(req.IDs) != len(next.Debrid.Providers) {
			return errors.New("ids must be a permutation of the configured providers")
		}
		index := make(map[string]config.DebridProviderSettings, len(next.Debrid.Providers))
		for _, p := range next.Debrid.Providers {
			index[p.ID] = p
		}
		out := make([]config.DebridProviderSettings, 0, len(req.IDs))
		seen := make(map[string]struct{}, len(req.IDs))
		for i, id := range req.IDs {
			p, ok := index[id]
			if !ok {
				return fmt.Errorf("unknown provider id %q", id)
			}
			if _, dup := seen[id]; dup {
				return fmt.Errorf("duplicate provider id %q", id)
			}
			seen[id] = struct{}{}
			p.PriorityOrder = (i + 1) * 10
			out = append(out, p)
		}
		next.Debrid.Providers = out
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	r.refreshDebridAfterSettingsChange(ctx, store, r.resolver, r.debridAvailability, false, "")
	_ = r.Emit("debrid.providers.updated", map[string]any{"action": "reorder"})
	providers := make([]DebridProviderDTO, 0, len(updated.Debrid.Providers))
	for _, p := range updated.Debrid.Providers {
		providers = append(providers, providerDTO(p))
	}
	return EncodeOK(map[string]any{"providers": providers})
}

func (r *Router) handleDebridTest(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req DebridTestRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.ProviderID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("provider_id is required"))
	}
	settings := store.Get()
	var providerCfg config.DebridProviderSettings
	found := false
	for _, p := range settings.Debrid.Providers {
		if p.ID == req.ProviderID {
			providerCfg, found = p, true
			break
		}
	}
	if !found {
		return EncodeErrorCode("not_found", errors.New("provider not found"))
	}
	p, err := resolvers.NewDebridProvider(resolvers.DebridProviderConfig{
		ID: providerCfg.ID, Kind: providerCfg.Kind, Name: providerCfg.Name,
		BaseURL: providerCfg.BaseURL, Token: providerCfg.Token,
		Priority: providerCfg.PriorityOrder, UserAgent: metadata.DefaultUserAgent(version.Release()),
		Metrics: r.debridMetrics,
	})
	if err != nil || p == nil {
		return EncodeErrorCode("invalid_argument", errors.New("provider is not configured"))
	}
	testCtx, cancel := context.WithTimeout(ctx, 10_000_000_000)
	defer cancel()
	started := nowUnixMilli()
	account, aerr := p.TestAccount(testCtx)
	resp := DebridTestResponse{ProviderID: req.ProviderID, LatencyMS: nowUnixMilli() - started}
	if aerr != nil {
		resp.Success = false
		resp.ErrorCode = debridErrorCode(aerr)
		resp.Message = "Provider credential test failed."
	} else {
		resp.Success = true
		resp.AccountLabel = account.Label
		resp.Plan = account.Plan
		resp.ExpiresAtUnix = account.ExpiresAtUnix
	}
	if hash := strings.ToLower(strings.TrimSpace(req.InfoHash)); len(hash) > 0 {
		if len(hash) != 40 {
			resp.InstantCache = DebridInstantCache{Checked: false, Message: "A v1 info hash is required"}
		} else if aerr == nil && p.SupportsInstantCheck() {
			availability, cerr := p.CheckAvailability(testCtx, []string{hash})
			if cerr != nil {
				resp.InstantCache = DebridInstantCache{Checked: true, Message: "Availability check failed"}
			} else {
				av := availability[hash]
				resp.InstantCache = DebridInstantCache{Checked: true, Cached: av.Cached, FileIndex: req.FileIndex}
				if len(av.Files) > 0 {
					resp.InstantCache.SizeBytes = av.Files[0].SizeBytes
				}
			}
		}
	}
	// Persist the test result without ever persisting the token.
	_, _ = store.Mutate(func(next *config.Settings) error {
		for i := range next.Debrid.Providers {
			if next.Debrid.Providers[i].ID != req.ProviderID {
				continue
			}
			next.Debrid.Providers[i].LastTestAtUnix = nowUnix()
			next.Debrid.Providers[i].LastTestOK = resp.Success
			if resp.Success {
				next.Debrid.Providers[i].AccountLabel = resp.AccountLabel
				next.Debrid.Providers[i].Plan = resp.Plan
				next.Debrid.Providers[i].PlanExpiresAt = resp.ExpiresAtUnix
				next.Debrid.Providers[i].LastError = ""
			} else {
				next.Debrid.Providers[i].LastError = "credential test failed"
			}
			break
		}
		return nil
	})
	if resp.Success && r.debridCloud != nil {
		r.debridCloud.ClearAuthCooldown(req.ProviderID)
	}
	return EncodeOK(resp)
}

func (r *Router) handleDebridTransfers(ctx context.Context, resolver *resolvers.StreamResolver, watcher *daemon.TransferWatcher, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsTransfers() {
		return EncodeErrorCode("unsupported_daemon", errors.New(daemon.FeatureDisabledMessage(daemon.FeatureTransfers)))
	}
	var req pbv1.GetTransferStatusRequest
	if trimmed := bytesTrim(reqJSON); len(trimmed) > 0 {
		var payload struct {
			TransferID string `json:"transfer_id,omitempty"`
		}
		if err := json.Unmarshal(trimmed, &payload); err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
		req.TransferId = payload.TransferID
	}
	statuses := []*pbv1.TransferStatus{}
	if watcher != nil && watcher.Active() {
		statuses = watcher.Snapshot(req.GetTransferId())
	}
	if len(statuses) == 0 {
		callCtx, cancel := context.WithTimeout(ctx, 5_000_000_000)
		resp, err := daemonClient.GetTransferStatus(callCtx, &req)
		cancel()
		if err != nil {
			return EncodeErrorCode(debridErrorCode(err), err)
		}
		statuses = resp.GetTransfers()
	}
	out := make([]map[string]any, 0, len(statuses))
	for _, st := range statuses {
		out = append(out, daemon.TransferStatusJSON(st))
	}
	return EncodeOK(map[string]any{
		"transfers":      out,
		"watcher_active": watcher != nil && watcher.Active(),
		"source_kinds":   []string{"PEERPOLIS_GROUP", "EXTERNAL_TORRENT", "DEBRID_HYBRID"},
	})
}

// refreshDebridAfterSettingsChange rebuilds the live registry and invalidates account caches.
func (r *Router) refreshDebridAfterSettingsChange(ctx context.Context, store *config.SettingsStore, resolver *resolvers.StreamResolver, availability *library.DebridAvailabilityStore, tokenChanged bool, providerID string) {
	if store == nil {
		return
	}
	settings := store.Get()
	reg, err := buildDebridRegistry(settings, metadata.DefaultUserAgent(version.Release()), r.debridMetrics)
	if err != nil {
		r.logger.Warn("debrid registry rebuild failed", "error", err)
		reg = &resolvers.DebridProviderRegistry{}
	}
	if resolver != nil {
		resolver.SetDebridRegistry(reg)
		resolver.SetDebridPreferences(settings.Debrid.Enabled, settings.Playback.PreferDebridOverSwarm)
	}
	if r.debridCloud != nil {
		r.debridCloud.SetRegistry(reg)
		r.debridCloud.Kick()
	}
	if r.debridSource != nil {
		r.debridSource.SetRegistry(reg)
	}
	if providerID != "" && tokenChanged {
		if resolver != nil {
			if svc := resolver.DebridService(); svc != nil {
				svc.InvalidateProvider(ctx, providerID)
			}
		}
		if availability != nil {
			_ = availability.DeleteProvider(ctx, providerID)
		}
	}
}

// helpers shared by app handlers
func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func nowUnix() int64      { return timeNow().Unix() }
func nowUnixMilli() int64 { return timeNow().UnixMilli() }

var timeNow = func() time.Time { return time.Now().UTC() }
