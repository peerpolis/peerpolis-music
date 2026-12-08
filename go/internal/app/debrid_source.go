package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/multiformats/go-multiaddr"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// UI M26 Debrid source-peer application manager.
//
// It owns the consent gate, the owner fill subscription/worker and the requester
// request/polling state. All secrets (provider token, minted link, headers) are
// confined to the fill worker/daemon handoff; every DTO here is safe for QML,
// logs and the debug snapshot (requester identifiers are only exposed on the
// owner activity surface, and are dropped at terminal state).

const (
	sourceActiveRequestMax    = 20
	sourceActivityMax         = 50
	sourceRequestTotalMax     = 45 * time.Minute
	sourceRequestTerminalKeep = 10 * time.Minute
	sourceUserIDRetention     = time.Hour
	sourceCompletedUserIDs    = 10
)

// debridSourcePeerDTO is one manually configured source peer (no UserID: the
// requester cannot verify one, so it is never requested from the user).
type debridSourcePeerDTO struct {
	ID            string `json:"id"`
	Label         string `json:"label,omitempty"`
	PeerID        string `json:"peer_id"`
	Multiaddr     string `json:"multiaddr,omitempty"`
	CreatedAtUnix int64  `json:"created_at_unix,omitempty"`
}

// debridSourceProviderDTO exposes the owner's own provider configuration; it is
// only ever rendered on the owner card.
type debridSourceProviderDTO struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	TokenSet    bool   `json:"token_set"`
	SourceServe bool   `json:"source_serve"`
}

// debridSourceActivityDTO is one owner-side fill activity row.
type debridSourceActivityDTO struct {
	RequestID       string `json:"request_id"`
	InfoHash        string `json:"info_hash"`
	FileIndex       int32  `json:"file_index"`
	ExpectedSize    uint64 `json:"expected_size,omitempty"`
	State           string `json:"state"`
	Category        string `json:"error_code,omitempty"`
	Copy            string `json:"error_copy,omitempty"`
	TransferID      string `json:"transfer_id,omitempty"`
	ProviderName    string `json:"provider_name,omitempty"`
	RequesterUserID string `json:"requester_user_id,omitempty"`
	RequesterPeerID string `json:"requester_peer_id,omitempty"`
	AtUnixMS        int64  `json:"at_unix_ms"`
}

// debridSourceRequestDTO is one requester-side request row.
type debridSourceRequestDTO struct {
	RequestID     string         `json:"request_id"`
	PeerID        string         `json:"peer_id"`
	InfoHash      string         `json:"info_hash"`
	FileIndex     int32          `json:"file_index"`
	ExpectedSize  uint64         `json:"expected_size,omitempty"`
	VerifiedBytes uint64         `json:"verified_bytes,omitempty"`
	State         string         `json:"state"`
	ErrorCode     string         `json:"error_code,omitempty"`
	Copy          string         `json:"error_copy,omitempty"`
	SwarmHints    []string       `json:"-"`
	CreatedAtMS   int64          `json:"created_at_ms"`
	UpdatedAtMS   int64          `json:"updated_at_ms"`
	Dismissed     bool           `json:"dismissed,omitempty"`
	Terminal      bool           `json:"terminal,omitempty"`
	PlayCandidate map[string]any `json:"play_candidate,omitempty"`
	Track         map[string]any `json:"track,omitempty"`

	// UI M26.1 honest cancellation projection. The client never claims the
	// source peer stopped when only local tracking did.
	CancelConfirmed      bool   `json:"cancel_confirmed,omitempty"`
	OwnerFillMayContinue bool   `json:"owner_fill_may_continue,omitempty"`
	RetentionContinues   bool   `json:"retention_continues,omitempty"`
	CancelOutcome        string `json:"cancel_outcome,omitempty"`
	RevokedAfterVerified bool   `json:"revoked_after_verified,omitempty"`
	HasMetainfo          bool   `json:"has_metainfo,omitempty"`
}

// debridSourceConfigDTO is the editable [source] policy/limits projection.
type debridSourceConfigDTO struct {
	Enabled                  bool     `json:"enabled"`
	Policy                   string   `json:"policy"`
	Allowlist                []string `json:"allowlist"`
	MaxFileBytes             uint64   `json:"max_file_bytes"`
	MaxConcurrentFills       uint32   `json:"max_concurrent_fills"`
	QueueSize                uint32   `json:"queue_size"`
	RequestsPerMinute        uint32   `json:"requests_per_minute"`
	MaxRequestsPerDay        uint32   `json:"max_requests_per_day"`
	DailyBudgetBytes         uint64   `json:"daily_budget_bytes"`
	DailyMaxFills            uint32   `json:"daily_max_fills"`
	RetentionSeconds         uint64   `json:"retention_seconds"`
	MaxCacheBytes            uint64   `json:"max_cache_bytes"`
	FillTimeoutSeconds       uint32   `json:"fill_timeout_seconds"`
	VerificationGraceSeconds uint64   `json:"verification_grace_seconds"`
	HistoryRetentionSeconds  uint64   `json:"history_retention_seconds"`
	HistoryMaxEntries        uint32   `json:"history_max_entries"`
}

// discoveredSourcePeerDTO is one verified signed advertisement/grant.
type discoveredSourcePeerDTO struct {
	PeerID      string   `json:"peer_id"`
	UserID      string   `json:"user_id,omitempty"`
	Addresses   []string `json:"addresses,omitempty"`
	Scope       string   `json:"scope"`
	ExpiresAtMS int64    `json:"expires_at_ms"`
	Verified    bool     `json:"verified"`
}

// debridSourceStatusDTO is the aggregate owner+requester snapshot.
type debridSourceStatusDTO struct {
	Probed             bool   `json:"probed"`
	Supported          bool   `json:"supported"`
	DaemonConnected    bool   `json:"daemon_connected"`
	LocalDaemon        bool   `json:"local_daemon"`
	Message            string `json:"message,omitempty"`
	RoleEnabled        bool   `json:"role_enabled"`
	Policy             string `json:"policy,omitempty"`
	ConfigPath         string `json:"config_path,omitempty"`
	OwnerClientEnabled bool   `json:"owner_client_enabled"`
	MaxConcurrentFills int    `json:"owner_max_concurrent_fills"`

	ActiveFills       uint32 `json:"active_fills"`
	QueuedRequests    uint32 `json:"queued_requests"`
	BytesFetchedToday uint64 `json:"bytes_fetched_today"`
	BudgetBytesToday  uint64 `json:"budget_bytes_today"`
	FillsToday        uint32 `json:"fills_today"`
	MaxFillsToday     uint32 `json:"max_fills_today"`
	CacheBytes        uint64 `json:"cache_bytes"`
	CacheMaxBytes     uint64 `json:"cache_max_bytes"`
	BudgetWarning     bool   `json:"budget_warning"`

	// MetainfoDir is the optional dual-use .torrent metadata directory.
	MetainfoDir string `json:"metainfo_dir,omitempty"`
	// UI M26.7 indexer lookup preference and local availability projection.
	IndexerLookupEnabled   bool `json:"indexer_lookup_enabled"`
	IndexerLookupAvailable bool `json:"indexer_lookup_available"`

	// Core M18.3 signed discovery projection.
	DiscoverGlobal  bool     `json:"discover_global"`
	AdvertiseGlobal bool     `json:"advertise_global"`
	DiscoveryGroups []string `json:"discovery_groups"`
	AdvertiseGroups []string `json:"advertise_groups"`
	// DiscoveryLoaded is true when the projected discovery lists are known: live
	// from the daemon, or restored from the last cache while the daemon is
	// offline. QML only replaces its confirmed selection when this is true.
	DiscoveryLoaded   bool     `json:"discovery_loaded"`
	DiscoveryEditable bool     `json:"discovery_editable"`
	DiscoveryWarnings []string `json:"discovery_warnings,omitempty"`
	// UI M26.6 group-scoped selector support gate (Core M18.4).
	GroupDiscoverySupported bool   `json:"group_discovery_supported"`
	GroupDiscoveryReason    string `json:"group_discovery_reason,omitempty"`
	// UI M26.6.1 Core M18.4.2 per-group discovery channel runtime state. The
	// status projection carries counts and channels for the card summary; the
	// selector itself reads the richer projection command. When the daemon is
	// offline the cached channels are returned with Stale=true and no per-group
	// runtime is rendered anywhere.
	GroupChannelStateSupported bool                       `json:"group_channel_state_supported"`
	GroupChannelStateReason    string                     `json:"group_channel_state_reason,omitempty"`
	GroupChannels              []discoveryGroupChannelDTO `json:"group_channels,omitempty"`
	GroupChannelCounts         discoveryRuntimeCountsDTO  `json:"group_channel_counts"`
	GroupChannelsCheckedAtMS   int64                      `json:"group_channels_checked_at_ms,omitempty"`
	GroupChannelsStale         bool                       `json:"group_channels_stale"`
	DiscoveredPeers            []discoveredSourcePeerDTO  `json:"discovered_peers,omitempty"`

	// Core M18.2 [source] configuration projection.
	SourceConfig          *debridSourceConfigDTO `json:"source_config,omitempty"`
	ConfigEditable        bool                   `json:"config_editable"`
	ConfigRestartRequired bool                   `json:"config_restart_required,omitempty"`
	ConfigWarnings        []string               `json:"config_warnings,omitempty"`

	// RequestsCancelable reports whether the connected daemon exposes Core M18.1
	// CancelDebridSource/ListDebridSourceRequests. When false the UI keeps the
	// legacy local-only "Stop waiting" action.
	RequestsCancelable bool `json:"requests_cancelable"`

	Providers []debridSourceProviderDTO `json:"providers"`
	Peers     []debridSourcePeerDTO     `json:"peers"`
	Activity  []debridSourceActivityDTO `json:"activity"`
	Requests  []debridSourceRequestDTO  `json:"requests"`
}

type debridSourceActivity struct {
	RequestID       string
	InfoHash        string
	FileIndex       int32
	ExpectedSize    uint64
	State           string
	Category        string
	TransferID      string
	ProviderName    string
	RequesterUserID string
	RequesterPeerID string
	At              time.Time
	Completed       bool
}

type debridSourceRequest struct {
	RequestID     string
	PeerID        string
	Multiaddr     string
	InfoHash      string
	FileIndex     int32
	ExpectedSize  uint64
	VerifiedBytes uint64
	State         string
	ErrorCode     string
	SwarmHints    []string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Dismissed     bool
	NextPoll      time.Time
	PollFailures  int
	Candidate     map[string]any
	Track         map[string]any
	Terminal      bool

	CancelConfirmed      bool
	OwnerFillMayContinue bool
	RetentionContinues   bool
	CancelOutcome        string
	RevokedAfterVerified bool
	HasMetainfo          bool
}

type debridSourceManager struct {
	client   *daemon.Client
	settings *config.SettingsStore
	logger   *slog.Logger
	emit     func(eventType string, payload any)
	now      func() time.Time
	worker   *resolvers.SourceFillWorker
	metainfo *resolvers.MetaInfoLookup

	mu          sync.Mutex
	registry    *resolvers.DebridProviderRegistry
	activity    []*debridSourceActivity
	requests    map[string]*debridSourceRequest
	requestIDs  []string
	activeFills int
	fillCancels map[string]context.CancelFunc
	fillXfers   map[string]string
	info        *pbv1.GetDebridSourceInfoResponse
	infoAt      time.Time

	// UI M26.1 lifecycle capability/probe state (Core M18.1 RPCs).
	lifecycleProbed    bool
	lifecycleSupported bool

	// Core M18.2 [source] configuration cache/probe state.
	sourceConfig          *pbv1.DebridSourceConfig
	sourceConfigAt        time.Time
	sourceConfigProbed    bool
	sourceConfigSupported bool
	// pendingSourceConfig is the [source] policy/limits written by config.set
	// that the running daemon applies only after a restart. It is the single
	// source of truth for config_restart_required; configRestartRequired is a
	// derived mirror kept for compatibility with existing projections.
	pendingSourceConfig   *pbv1.DebridSourceConfig
	configRestartRequired bool
	configWarnings        []string

	// Core M18.3 discovery cache/probe state.
	discoveryProbed    bool
	discoverySupported bool
	discoveryAt        time.Time
	discoveryConfig    *pbv1.GetDebridSourceDiscoveryConfigResponse
	discoveredPeers    []*pbv1.DiscoveredSourcePeer
	discoveryWarnings  []string

	wake     chan struct{}
	wg       sync.WaitGroup
	fillsWG  sync.WaitGroup
	closing  bool
	ctx      context.Context
	cancel   context.CancelFunc
	started  bool
	closedMu sync.Mutex
}

func newDebridSourceManager(client *daemon.Client, settings *config.SettingsStore, logger *slog.Logger, emit func(string, any)) *debridSourceManager {
	if logger == nil {
		logger = slog.Default()
	}
	if emit == nil {
		emit = func(string, any) {}
	}
	m := &debridSourceManager{
		client:      client,
		settings:    settings,
		logger:      logger,
		emit:        emit,
		now:         func() time.Time { return time.Now().UTC() },
		requests:    make(map[string]*debridSourceRequest),
		fillCancels: make(map[string]context.CancelFunc),
		fillXfers:   make(map[string]string),
		wake:        make(chan struct{}, 1),
	}
	m.worker = resolvers.NewSourceFillWorker(client, logger)
	m.worker.SetMetainfoDirProvider(func() string {
		return m.currentSettings().DebridSource.MetainfoDir
	})
	return m
}

// Start launches the subscription and requester-polling goroutines.
func (m *debridSourceManager) Start(ctx context.Context) {
	if m == nil || m.client == nil || m.settings == nil {
		return
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.started = true
	root := m.ctx
	m.wg.Add(3)
	m.mu.Unlock()
	go m.subscriptionLoop(root)
	go m.pollLoop(root)
	go m.hydrateLoop(root)
}

// SetRegistry installs the current provider registry (provider settings changed).
func (m *debridSourceManager) SetRegistry(reg *resolvers.DebridProviderRegistry) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.registry = reg
	m.mu.Unlock()
}

// SetMetainfoLookup installs the UI M26.7 metainfo chain on the fill worker and
// keeps the lookup for status projections.
func (m *debridSourceManager) SetMetainfoLookup(lookup *resolvers.MetaInfoLookup, indexerEnabled func() bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.metainfo = lookup
	m.mu.Unlock()
	if m.worker != nil {
		m.worker.SetMetainfoLookup(lookup, indexerEnabled)
	}
}

// Notify wakes the subscription loop after a settings/daemon-status change.
func (m *debridSourceManager) Notify() {
	if m == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Close stops all goroutines and best-effort closes started fills.
func (m *debridSourceManager) Close() {
	if m == nil {
		return
	}
	m.closedMu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.closedMu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()
	m.revokeInFlight()
	m.wg.Wait()
	m.fillsWG.Wait()
}

func (m *debridSourceManager) sleepOrWake(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-m.wake:
		return true
	case <-timer.C:
		return true
	}
}

func (m *debridSourceManager) currentSettings() config.Settings {
	if m == nil || m.settings == nil {
		return config.DefaultSettings()
	}
	return m.settings.Get()
}

func (m *debridSourceManager) subscriptionWanted(ctx context.Context, refresh bool) bool {
	if ctx.Err() != nil {
		return false
	}
	if !m.currentSettings().DebridSource.OwnerClientEnabled {
		return false
	}
	if m.client == nil || !m.client.IsConnected() || !m.client.LocalDaemon() {
		return false
	}
	caps := m.client.Capabilities()
	if !caps.Probed || !caps.Supports(daemon.FeatureDebridSource) {
		return false
	}
	info, err := m.refreshInfo(ctx, refresh)
	if err != nil || info == nil || !info.GetEnabled() {
		return false
	}
	return true
}

func (m *debridSourceManager) refreshInfo(ctx context.Context, force bool) (*pbv1.GetDebridSourceInfoResponse, error) {
	m.mu.Lock()
	info, at := m.info, m.infoAt
	m.mu.Unlock()
	now := m.now()
	if !force && info != nil && now.Sub(at) < 5*time.Second {
		return info, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := m.client.GetDebridSourceInfo(callCtx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.info, m.infoAt = info, now
	m.mu.Unlock()
	return info, nil
}

func (m *debridSourceManager) subscriptionLoop(ctx context.Context) {
	defer m.wg.Done()
	backoff := time.Second
	for ctx.Err() == nil {
		if !m.subscriptionWanted(ctx, false) {
			backoff = time.Second
			if !m.sleepOrWake(ctx, time.Second) {
				return
			}
			continue
		}
		stream, err := m.client.WatchDebridSourceFills(ctx, &pbv1.WatchDebridSourceFillsRequest{})
		if err != nil {
			if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
				_ = m.sleepOrWake(ctx, 30*time.Second)
				continue
			}
			if status.Code(err) == codes.PermissionDenied {
				// Daemon role disabled: do not hammer the local socket.
				_ = m.sleepOrWake(ctx, 30*time.Second)
				continue
			}
			if !m.sleepOrWake(ctx, backoff) {
				return
			}
			backoff = minDuration(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		_ = m.consumeFills(ctx, stream)
		if ctx.Err() != nil {
			return
		}
		if !m.sleepOrWake(ctx, backoff) {
			return
		}
	}
}

func (m *debridSourceManager) consumeFills(ctx context.Context, stream interface {
	Recv() (*pbv1.DebridSourceFillEvent, error)
}) error {
	for {
		ev, err := stream.Recv()
		if err != nil {
			return err
		}
		m.onFillEvent(ctx, ev)
	}
}

func (m *debridSourceManager) onFillEvent(ctx context.Context, ev *pbv1.DebridSourceFillEvent) {
	if ev == nil || ctx.Err() != nil {
		return
	}
	if !m.currentSettings().DebridSource.OwnerClientEnabled {
		return
	}
	job, category, ok := m.worker.Begin(ev)
	if !ok {
		if category != "" {
			m.worker.Decline(ctx, ev.GetRequestId(), category)
			m.recordRejectedActivity(ev, category)
			m.emitEvent("owner_activity", ev.GetRequestId(), "failed", category)
		}
		return
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		m.worker.Finish(job)
		return
	}
	m.fillsWG.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.fillsWG.Done()
		m.runFill(ctx, ev, job)
	}()
}

func (m *debridSourceManager) runFill(ctx context.Context, ev *pbv1.DebridSourceFillEvent, job resolvers.SourceFillJob) {
	defer m.worker.Finish(job)
	limit := m.currentSettings().DebridSource.OwnerMaxConcurrentFills
	if limit < 1 {
		limit = 1
	}
	for {
		m.mu.Lock()
		if m.activeFills < limit {
			m.activeFills++
			m.mu.Unlock()
			break
		}
		m.mu.Unlock()
		if !m.sleepOrWake(ctx, 500*time.Millisecond) {
			m.worker.Decline(ctx, job.RequestID, "CANCELLED")
			return
		}
	}
	defer func() {
		m.mu.Lock()
		if m.activeFills > 0 {
			m.activeFills--
		}
		m.mu.Unlock()
	}()

	fillCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.fillCancels[job.RequestID] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.fillCancels, job.RequestID)
		m.mu.Unlock()
	}()

	activity := m.beginActivity(ev)
	outcome := m.worker.Execute(fillCtx, job, m.optedInProviders())
	if outcome.HandedOff() {
		m.finishActivity(activity, "handed_off", "", outcome.TransferID, outcome.ProviderID)
		m.mu.Lock()
		m.fillXfers[job.RequestID] = outcome.TransferID
		m.mu.Unlock()
		m.emitEvent("owner_activity", job.RequestID, "handed_off", "")
		return
	}
	category := outcome.Category
	if category == "" {
		category = "INTERNAL"
	}
	m.worker.Decline(fillCtx, job.RequestID, category)
	m.finishActivity(activity, "failed", category, "", outcome.ProviderID)
	m.emitEvent("owner_activity", job.RequestID, "failed", category)
}

func (m *debridSourceManager) optedInProviders() []resolvers.DebridProvider {
	settings := m.currentSettings()
	allowed := make(map[string]struct{}, len(settings.Debrid.Providers))
	for _, p := range settings.Debrid.Providers {
		if p.Enabled && p.SourceServe && strings.TrimSpace(p.Token) != "" {
			allowed[p.ID] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	m.mu.Lock()
	reg := m.registry
	m.mu.Unlock()
	if reg == nil {
		return nil
	}
	out := make([]resolvers.DebridProvider, 0, len(allowed))
	for _, p := range reg.Providers() {
		if _, ok := allowed[p.ID()]; ok {
			out = append(out, p)
		}
	}
	return out
}

func (m *debridSourceManager) beginActivity(ev *pbv1.DebridSourceFillEvent) *debridSourceActivity {
	a := &debridSourceActivity{
		RequestID:       strings.TrimSpace(ev.GetRequestId()),
		InfoHash:        strings.TrimSpace(ev.GetInfoHash()),
		FileIndex:       ev.GetFileIndex(),
		ExpectedSize:    ev.GetExpectedSize(),
		State:           "received",
		RequesterUserID: strings.TrimSpace(ev.GetRequesterUserId()),
		RequesterPeerID: strings.TrimSpace(ev.GetRequesterPeerId()),
		At:              m.now(),
	}
	m.mu.Lock()
	m.activity = append([]*debridSourceActivity{a}, m.activity...)
	if len(m.activity) > sourceActivityMax {
		m.activity = m.activity[:sourceActivityMax]
	}
	m.mu.Unlock()
	return a
}

func (m *debridSourceManager) recordRejectedActivity(ev *pbv1.DebridSourceFillEvent, category string) {
	m.mu.Lock()
	m.activity = append([]*debridSourceActivity{{
		RequestID:       strings.TrimSpace(ev.GetRequestId()),
		InfoHash:        strings.TrimSpace(ev.GetInfoHash()),
		FileIndex:       ev.GetFileIndex(),
		ExpectedSize:    ev.GetExpectedSize(),
		State:           "failed",
		Category:        category,
		RequesterUserID: strings.TrimSpace(ev.GetRequesterUserId()),
		RequesterPeerID: "",
		At:              m.now(),
		Completed:       true,
	}}, m.activity...)
	if len(m.activity) > sourceActivityMax {
		m.activity = m.activity[:sourceActivityMax]
	}
	m.mu.Unlock()
}

func (m *debridSourceManager) finishActivity(a *debridSourceActivity, state, category, transferID, providerID string) {
	if a == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a.State = state
	a.Category = category
	a.TransferID = transferID
	a.ProviderName = providerID
	a.RequesterPeerID = "" // peer ID is dropped at terminal state
	a.Completed = true
}

func (m *debridSourceManager) revokeInFlight() {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.fillCancels))
	for _, cancel := range m.fillCancels {
		cancels = append(cancels, cancel)
	}
	transfers := make([]string, 0, len(m.fillXfers))
	for _, id := range m.fillXfers {
		transfers = append(transfers, id)
	}
	m.fillXfers = make(map[string]string)
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if len(transfers) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range transfers {
			_ = m.worker.StopTransfer(ctx, id)
		}
	}
}

func (m *debridSourceManager) emitEvent(kind, requestID, state, category string) {
	m.emit("debrid.source.updated", map[string]any{
		"kind":       kind,
		"request_id": requestID,
		"state":      state,
		"error_code": category,
		"at_unix_ms": m.now().UnixMilli(),
	})
}

// ---------------------------------------------------------------------------
// Requester polling
// ---------------------------------------------------------------------------

func (m *debridSourceManager) pollLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.pollDue(ctx)
		}
	}
}

func (m *debridSourceManager) pollDue(ctx context.Context) {
	now := m.now()
	m.mu.Lock()
	due := make([]*debridSourceRequest, 0, len(m.requests))
	for _, req := range m.requests {
		if req.Dismissed || req.Terminal || req.RequestID == "" || now.Before(req.NextPoll) {
			continue
		}
		if now.Sub(req.CreatedAt) > sourceRequestTotalMax {
			req.Dismissed = true
			continue
		}
		copyReq := *req
		copyReq.SwarmHints = append([]string(nil), req.SwarmHints...)
		due = append(due, &copyReq)
		req.NextPoll = now.Add(nextPollInterval(now.Sub(req.CreatedAt)))
	}
	m.mu.Unlock()
	for _, req := range due {
		m.pollRequest(ctx, req)
	}
}

func nextPollInterval(age time.Duration) time.Duration {
	switch {
	case age < 30*time.Second:
		return 2 * time.Second
	case age < 5*time.Minute:
		return 5 * time.Second
	default:
		return 10 * time.Second
	}
}

func (m *debridSourceManager) pollRequest(ctx context.Context, snapshot *debridSourceRequest) {
	if m.client == nil || !m.client.IsConnected() {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := m.client.GetDebridSourceStatus(callCtx, &pbv1.GetDebridSourceStatusRequest{RequestId: snapshot.RequestID})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			m.applyStatus(snapshot.RequestID, pbv1.DebridSourceState_DEBRID_SOURCE_STATE_EXPIRED, 0, nil, "", true, "")
			return
		}
		// Transport/interruption: keep the last known state (never downgrade a
		// verified request on a later poll error).
		return
	}
	terminal := resp.GetState() == pbv1.DebridSourceState_DEBRID_SOURCE_STATE_EXPIRED ||
		resp.GetState() == pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED ||
		resp.GetState() == pbv1.DebridSourceState_DEBRID_SOURCE_STATE_CANCELLED ||
		resp.GetState() == pbv1.DebridSourceState_DEBRID_SOURCE_STATE_REJECTED
	m.applyStatus(snapshot.RequestID, resp.GetState(), resp.GetVerifiedBytes(), resp.GetSwarmHints(), resp.GetErrorCode(), terminal, resp.GetCancelOutcome())
}

func (m *debridSourceManager) applyStatus(requestID string, state pbv1.DebridSourceState, verified uint64, hints []string, errorCode string, terminal bool, cancelOutcome string) {
	name := formatDebridSourceState(state)
	m.mu.Lock()
	req := m.requests[requestID]
	if req == nil {
		m.mu.Unlock()
		return
	}
	if (req.State == "VERIFIED" || req.State == "SEEDING") && name == "FAILED" {
		// Core M18 does not heartbeat after VERIFIED; a requester-side timeout must
		// never overwrite a verified request.
		m.mu.Unlock()
		return
	}
	if (req.State == "VERIFIED" || req.State == "SEEDING") && name == "CANCELLED" {
		// Core M18.1 owner revocation after verification is a real transition: the
		// retained copy is gone, so surface it as a revocation rather than a silent
		// downgrade.
		req.RevokedAfterVerified = true
	}
	req.State = name
	if verified > req.VerifiedBytes {
		req.VerifiedBytes = verified
	}
	if len(hints) > 0 {
		req.SwarmHints = append([]string(nil), hints...)
	}
	req.ErrorCode = strings.TrimSpace(errorCode)
	req.UpdatedAt = m.now()
	if cancelOutcome = strings.TrimSpace(cancelOutcome); cancelOutcome != "" {
		req.CancelOutcome = cancelOutcome
	}
	switch req.CancelOutcome {
	case "STOPPED":
		req.CancelConfirmed = true
		req.OwnerFillMayContinue = false
		req.RetentionContinues = false
	case "CONTINUES_RETENTION":
		req.CancelConfirmed = true
		req.OwnerFillMayContinue = true
		req.RetentionContinues = true
	}
	if terminal || name == "VERIFIED" || name == "EXPIRED" {
		req.Terminal = terminal
		if terminal {
			req.Terminal = true
		}
	}
	terminalNow := req.Terminal
	stateNow := req.State
	categoryNow := req.ErrorCode
	m.mu.Unlock()
	if terminalNow {
		m.emitEvent("requester_status", requestID, stateNow, categoryNow)
	} else {
		m.emitEvent("requester_status", requestID, stateNow, "")
	}
}

// lifecycleCancelable reports (and caches) whether the connected daemon exposes
// the Core M18.1 cancellation/list RPCs. Probing is one cheap List call; an
// Unimplemented response permanently disables the new actions for this process.
func (m *debridSourceManager) lifecycleCancelable(ctx context.Context) bool {
	if m == nil || m.client == nil || !m.client.IsConnected() {
		return false
	}
	m.mu.Lock()
	probed, supported := m.lifecycleProbed, m.lifecycleSupported
	m.mu.Unlock()
	if probed {
		return supported
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := m.client.ListDebridSourceRequests(callCtx, &pbv1.ListDebridSourceRequestsRequest{
		Role:  pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
		Limit: 1,
	})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			m.setLifecycleSupport(false)
			return false
		}
		// Transport/other failures stay unprobed so a later status can retry.
		return false
	}
	m.setLifecycleSupport(true)
	return true
}

func (m *debridSourceManager) setLifecycleSupport(supported bool) {
	m.mu.Lock()
	m.lifecycleProbed = true
	m.lifecycleSupported = supported
	m.mu.Unlock()
}

// hydrateLoop restores and refreshes the persisted lifecycle from the daemon so
// a client restart no longer loses request/fill history (Core M18.1).
func (m *debridSourceManager) hydrateLoop(ctx context.Context) {
	defer m.wg.Done()
	m.hydrateOnce(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.hydrateOnce(ctx)
		}
	}
}

func (m *debridSourceManager) hydrateOnce(ctx context.Context) {
	if m.client == nil || !m.client.IsConnected() {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	resp, err := m.client.ListDebridSourceRequests(callCtx, &pbv1.ListDebridSourceRequestsRequest{
		Role:  pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
		Limit: 100,
	})
	cancel()
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			m.setLifecycleSupport(false)
		}
		return
	}
	m.setLifecycleSupport(true)
	m.mergeRequesterRows(resp.GetRequests())

	callCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
	ownerResp, ownerErr := m.client.ListDebridSourceRequests(callCtx, &pbv1.ListDebridSourceRequestsRequest{
		Role:  pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_OWNER,
		Limit: 50,
	})
	cancel()
	if ownerErr == nil {
		m.mergeOwnerRows(ownerResp.GetRequests())
	}
}

// mergeRequesterRows merges persisted requester rows without disturbing local
// candidate/track context or a more precise live state.
func (m *debridSourceManager) mergeRequesterRows(rows []*pbv1.DebridSourceRequestInfo) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.GetRole() != pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER {
			continue
		}
		id := strings.TrimSpace(row.GetRequestId())
		if id == "" || strings.TrimSpace(row.GetInfoHash()) == "" {
			continue
		}
		name := formatDebridSourceState(row.GetState())
		updated := time.UnixMilli(row.GetUpdatedAtMs())
		created := time.UnixMilli(row.GetCreatedAtMs())
		existing := m.requests[id]
		if existing == nil {
			existing = &debridSourceRequest{RequestID: id}
			m.requests[id] = existing
		}
		existing.PeerID = strings.TrimSpace(row.GetPeerId())
		existing.InfoHash = strings.TrimSpace(row.GetInfoHash())
		existing.FileIndex = row.GetFileIndex()
		existing.ExpectedSize = row.GetExpectedSize()
		if row.GetVerifiedBytes() > existing.VerifiedBytes {
			existing.VerifiedBytes = row.GetVerifiedBytes()
		}
		existing.State = name
		existing.ErrorCode = strings.TrimSpace(row.GetErrorCode())
		if created.UnixMilli() > 0 {
			existing.CreatedAt = created
		}
		if updated.UnixMilli() > 0 {
			existing.UpdatedAt = updated
		}
		existing.Terminal = row.GetTerminal()
		if existing.NextPoll.IsZero() && !existing.Terminal {
			existing.NextPoll = now.Add(2 * time.Second)
		}
		if row.GetCancelConfirmed() || row.GetProviderSpendStopped() || row.GetCancelSource() != "" {
			existing.CancelConfirmed = row.GetCancelConfirmed()
			if row.GetCancelSource() != "" {
				existing.CancelOutcome = strings.ToUpper(strings.TrimSpace(row.GetCancelSource()))
			}
			if name == "CANCELLED" && !row.GetCancelConfirmed() && row.GetCancelSource() == "requester" {
				// The owner did not acknowledge: local tracking stopped only.
				existing.OwnerFillMayContinue = true
			}
		}
		order = append(order, id)
	}
	if len(order) > 0 {
		seen := make(map[string]struct{}, len(order))
		merged := make([]string, 0, len(order)+len(m.requestIDs))
		for _, id := range order {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			merged = append(merged, id)
		}
		for _, id := range m.requestIDs {
			if _, ok := seen[id]; ok {
				continue
			}
			if _, ok := m.requests[id]; !ok {
				continue
			}
			seen[id] = struct{}{}
			merged = append(merged, id)
		}
		if len(merged) > sourceActiveRequestMax*2 {
			for _, id := range merged[sourceActiveRequestMax*2:] {
				delete(m.requests, id)
			}
			merged = merged[:sourceActiveRequestMax*2]
		}
		m.requestIDs = merged
	}
}

// mergeOwnerRows restores owner activity after a client restart. Live activity
// rows are never overwritten; persisted terminal rows are only added once.
func (m *debridSourceManager) mergeOwnerRows(rows []*pbv1.DebridSourceRequestInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	known := make(map[string]struct{}, len(m.activity))
	for _, a := range m.activity {
		known[a.RequestID] = struct{}{}
	}
	for _, row := range rows {
		if row.GetRole() != pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_OWNER {
			continue
		}
		id := strings.TrimSpace(row.GetRequestId())
		if id == "" {
			continue
		}
		if _, ok := known[id]; ok {
			continue
		}
		state := formatDebridSourceState(row.GetState())
		at := time.UnixMilli(row.GetUpdatedAtMs())
		completed := row.GetTerminal()
		m.activity = append(m.activity, &debridSourceActivity{
			RequestID:       id,
			InfoHash:        strings.TrimSpace(row.GetInfoHash()),
			FileIndex:       row.GetFileIndex(),
			ExpectedSize:    row.GetExpectedSize(),
			State:           state,
			Category:        strings.TrimSpace(row.GetErrorCode()),
			RequesterUserID: strings.TrimSpace(row.GetRequesterUserId()),
			RequesterPeerID: strings.TrimSpace(row.GetRequesterPeerId()),
			At:              at,
			Completed:       completed,
		})
		known[id] = struct{}{}
	}
	if len(m.activity) > sourceActivityMax {
		m.activity = m.activity[len(m.activity)-sourceActivityMax:]
	}
}

// ---------------------------------------------------------------------------
// DTO projections
// ---------------------------------------------------------------------------

func (m *debridSourceManager) status(ctx context.Context) debridSourceStatusDTO {
	settings := m.currentSettings()
	out := debridSourceStatusDTO{
		Probed:             false,
		Supported:          false,
		DaemonConnected:    m.client != nil && m.client.IsConnected(),
		LocalDaemon:        m.client == nil || m.client.LocalDaemon(),
		OwnerClientEnabled: settings.DebridSource.OwnerClientEnabled,
		MaxConcurrentFills: settings.DebridSource.OwnerMaxConcurrentFills,
		Providers:          make([]debridSourceProviderDTO, 0, len(settings.Debrid.Providers)),
		Peers:              make([]debridSourcePeerDTO, 0, len(settings.DebridSource.RequesterPeers)),
		Activity:           []debridSourceActivityDTO{},
		Requests:           []debridSourceRequestDTO{},
	}
	if m.client != nil {
		caps := m.client.Capabilities()
		out.Probed = caps.Probed
		out.Supported = caps.Supports(daemon.FeatureDebridSource)
		out.Message = caps.Messages()[string(daemon.FeatureDebridSource)]
	}
	if out.DaemonConnected && out.Supported {
		out.RequestsCancelable = m.lifecycleCancelable(ctx)
	}
	if out.DaemonConnected {
		if info, err := m.refreshInfo(ctx, false); err == nil && info != nil {
			out.RoleEnabled = info.GetEnabled()
			out.Policy = info.GetPolicy()
			out.ActiveFills = info.GetActiveFills()
			out.QueuedRequests = info.GetQueuedRequests()
			out.BytesFetchedToday = info.GetBytesFetchedToday()
			out.BudgetBytesToday = info.GetBudgetBytesToday()
			out.FillsToday = info.GetFillsToday()
			out.MaxFillsToday = info.GetMaxFillsToday()
			out.CacheBytes = info.GetCacheBytes()
			out.CacheMaxBytes = info.GetCacheMaxBytes()
			out.BudgetWarning = budgetNearLimit(info)
		}
		if cfg, err := m.client.GetStorageConfig(ctx); err == nil && cfg != nil {
			out.ConfigPath = strings.TrimSpace(cfg.GetConfigPath())
		}
	}
	for _, p := range settings.Debrid.Providers {
		out.Providers = append(out.Providers, debridSourceProviderDTO{
			ID: p.ID, Kind: p.Kind, Name: p.Name, Enabled: p.Enabled,
			TokenSet: strings.TrimSpace(p.Token) != "", SourceServe: p.SourceServe,
		})
	}
	for _, p := range settings.DebridSource.RequesterPeers {
		out.Peers = append(out.Peers, debridSourcePeerDTO{
			ID: p.ID, Label: p.Label, PeerID: p.PeerID, Multiaddr: p.Multiaddr, CreatedAtUnix: p.CreatedAtUnix,
		})
	}
	out.MetainfoDir = settings.DebridSource.MetainfoDir
	out.IndexerLookupEnabled = settings.DebridSource.IndexerMetainfoLookup
	m.mu.Lock()
	lookup := m.metainfo
	m.mu.Unlock()
	if lookup != nil {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		out.IndexerLookupAvailable = lookup.HasEnabledIndexers(probeCtx)
		cancel()
	}
	m.mu.Lock()
	out.ConfigRestartRequired = m.pendingSourceConfig != nil
	out.ConfigWarnings = append([]string(nil), m.configWarnings...)
	m.mu.Unlock()
	if out.DaemonConnected && out.Supported {
		cfg, peers, warnings := m.refreshDiscovery(ctx, false)
		m.mu.Lock()
		discoveryProbed, discoverySupported := m.discoveryProbed, m.discoverySupported
		m.mu.Unlock()
		out.GroupChannelStateSupported, out.GroupChannelStateReason = m.groupChannelSupport()
		if cfg != nil {
			out.DiscoverGlobal = cfg.GetDiscoverGlobal()
			out.AdvertiseGlobal = cfg.GetAdvertiseGlobal()
			out.DiscoveryGroups = append([]string{}, cfg.GetDiscoveryGroups()...)
			out.AdvertiseGroups = append([]string{}, cfg.GetAdvertiseGroups()...)
			out.DiscoveryLoaded = true
			out.DiscoveryEditable = true
			out.DiscoveryWarnings = append(out.DiscoveryWarnings, warnings...)
			out.GroupDiscoverySupported, out.GroupDiscoveryReason = m.groupDiscoverySupport()
			if out.GroupChannelStateSupported {
				out.GroupChannels = channelDTOsFromProto(cfg.GetGroupChannels())
				out.GroupChannelCounts = runtimeCountsFromChannels(out.GroupChannels)
				m.mu.Lock()
				checkedAt := m.discoveryAt
				m.mu.Unlock()
				if !checkedAt.IsZero() {
					out.GroupChannelsCheckedAtMS = checkedAt.UnixMilli()
				}
			}
			_ = peers
		} else if discoveryProbed && !discoverySupported {
			out.GroupDiscoveryReason = discoveryGroupReasonUnsupported
		}
		out.DiscoveredPeers = m.currentDiscoveredPeers()
	} else if !out.DaemonConnected {
		// Keep the last known selection visible read-only while the daemon is
		// offline; never replace it with an empty payload.
		m.mu.Lock()
		cached := m.discoveryConfig
		m.mu.Unlock()
		if cached != nil {
			out.DiscoverGlobal = cached.GetDiscoverGlobal()
			out.AdvertiseGlobal = cached.GetAdvertiseGlobal()
			out.DiscoveryGroups = append([]string{}, cached.GetDiscoveryGroups()...)
			out.AdvertiseGroups = append([]string{}, cached.GetAdvertiseGroups()...)
			out.DiscoveryLoaded = true
			out.GroupChannels = channelDTOsFromProto(cached.GetGroupChannels())
			out.GroupChannelCounts = runtimeCountsFromChannels(out.GroupChannels)
			m.mu.Lock()
			checkedAt := m.discoveryAt
			m.mu.Unlock()
			if !checkedAt.IsZero() {
				out.GroupChannelsCheckedAtMS = checkedAt.UnixMilli()
			}
			out.GroupChannelsStale = true
		}
		out.GroupChannelStateSupported, out.GroupChannelStateReason = m.groupChannelSupport()
		out.GroupDiscoveryReason = discoveryGroupReasonOffline
	}
	if out.DaemonConnected && !out.Supported {
		out.GroupChannelStateReason = discoveryGroupReasonUnsupported
	}
	if out.DaemonConnected && out.Supported {
		if cfg := m.refreshSourceConfig(ctx, false); cfg != nil {
			out.SourceConfig = sourceConfigDTOFromProto(cfg)
			out.ConfigEditable = true
		}
	}
	out.Activity = m.activityDTO()
	out.Requests = m.requestsDTO()
	return out
}

// refreshSourceConfig caches the daemon's running [source] configuration. A
// daemon without the M18.2 RPCs reports Unimplemented; the editable card is then
// hidden and the read-only TOML guidance stays.
func (m *debridSourceManager) refreshSourceConfig(ctx context.Context, force bool) *pbv1.DebridSourceConfig {
	if m == nil || m.client == nil || !m.client.IsConnected() {
		return nil
	}
	m.mu.Lock()
	cfg, at := m.sourceConfig, m.sourceConfigAt
	m.mu.Unlock()
	now := m.now()
	if !force && cfg != nil && now.Sub(at) < 5*time.Second {
		return cfg
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, err := m.client.GetDebridSourceConfig(callCtx)
	cancel()
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			m.mu.Lock()
			m.sourceConfigProbed = true
			m.sourceConfigSupported = false
			m.mu.Unlock()
			return nil
		}
		return nil
	}
	m.mu.Lock()
	m.sourceConfig = resp.GetConfig()
	m.sourceConfigAt = now
	m.sourceConfigProbed = true
	m.sourceConfigSupported = true
	// The running daemon now enforces the pending [source] policy: clear the
	// restart requirement instead of leaving it sticky forever.
	if m.pendingSourceConfig != nil && sourceConfigEqualIgnoringDiscovery(resp.GetConfig(), m.pendingSourceConfig) {
		m.pendingSourceConfig = nil
		m.configRestartRequired = false
	}
	m.mu.Unlock()
	return resp.GetConfig()
}

// sourceConfigEqualIgnoringDiscovery reports whether two [source] configs match
// on every non-discovery field. Discovery has its own writer
// (debrid.source.discovery.set), so it must not make a restart look "pending".
func sourceConfigEqualIgnoringDiscovery(a, b *pbv1.DebridSourceConfig) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ca := proto.Clone(a).(*pbv1.DebridSourceConfig)
	cb := proto.Clone(b).(*pbv1.DebridSourceConfig)
	for _, cfg := range []*pbv1.DebridSourceConfig{ca, cb} {
		cfg.DiscoverGlobal = false
		cfg.AdvertiseGlobal = false
		cfg.DiscoveryGroups = nil
		cfg.AdvertiseGroups = nil
	}
	return proto.Equal(ca, cb)
}

func sourceConfigDTOFromProto(in *pbv1.DebridSourceConfig) *debridSourceConfigDTO {
	if in == nil {
		return nil
	}
	return &debridSourceConfigDTO{
		Enabled:                  in.GetEnabled(),
		Policy:                   in.GetPolicy(),
		Allowlist:                append([]string(nil), in.GetAllowlist()...),
		MaxFileBytes:             in.GetMaxFileBytes(),
		MaxConcurrentFills:       in.GetMaxConcurrentFills(),
		QueueSize:                in.GetQueueSize(),
		RequestsPerMinute:        in.GetRequestsPerMinute(),
		MaxRequestsPerDay:        in.GetMaxRequestsPerDay(),
		DailyBudgetBytes:         in.GetDailyBudgetBytes(),
		DailyMaxFills:            in.GetDailyMaxFills(),
		RetentionSeconds:         in.GetRetentionSeconds(),
		MaxCacheBytes:            in.GetMaxCacheBytes(),
		FillTimeoutSeconds:       in.GetFillTimeoutSeconds(),
		VerificationGraceSeconds: in.GetVerificationGraceSeconds(),
		HistoryRetentionSeconds:  in.GetHistoryRetentionSeconds(),
		HistoryMaxEntries:        in.GetHistoryMaxEntries(),
	}
}

func sourceConfigProtoFromDTO(in *debridSourceConfigDTO) *pbv1.DebridSourceConfig {
	if in == nil {
		return nil
	}
	return &pbv1.DebridSourceConfig{
		Enabled:                  in.Enabled,
		Policy:                   strings.ToLower(strings.TrimSpace(in.Policy)),
		Allowlist:                append([]string(nil), in.Allowlist...),
		MaxFileBytes:             in.MaxFileBytes,
		MaxConcurrentFills:       in.MaxConcurrentFills,
		QueueSize:                in.QueueSize,
		RequestsPerMinute:        in.RequestsPerMinute,
		MaxRequestsPerDay:        in.MaxRequestsPerDay,
		DailyBudgetBytes:         in.DailyBudgetBytes,
		DailyMaxFills:            in.DailyMaxFills,
		RetentionSeconds:         in.RetentionSeconds,
		MaxCacheBytes:            in.MaxCacheBytes,
		FillTimeoutSeconds:       in.FillTimeoutSeconds,
		VerificationGraceSeconds: in.VerificationGraceSeconds,
		HistoryRetentionSeconds:  in.HistoryRetentionSeconds,
		HistoryMaxEntries:        in.HistoryMaxEntries,
	}
}

// validateSourceConfigDTO mirrors the daemon validation so obvious mistakes are
// rejected before any file is written (the daemon remains authoritative).
func validateSourceConfigDTO(cfg *debridSourceConfigDTO) (string, error) {
	if cfg == nil {
		return "invalid_argument", errors.New("The source configuration is required.")
	}
	if cfg.Policy != "open" && cfg.Policy != "allowlist" {
		return "invalid_argument", errors.New("Policy must be open or allowlist.")
	}
	for _, id := range cfg.Allowlist {
		if strings.TrimSpace(id) == "" {
			return "invalid_argument", errors.New("Allowlist entries must not be empty.")
		}
	}
	if cfg.MaxFileBytes < 1<<20 {
		return "invalid_argument", errors.New("The maximum file size must be at least 1 MiB.")
	}
	if cfg.MaxConcurrentFills < 1 || cfg.MaxConcurrentFills > 64 {
		return "invalid_argument", errors.New("Concurrent fills must be between 1 and 64.")
	}
	if cfg.QueueSize < 1 || cfg.QueueSize > 4096 {
		return "invalid_argument", errors.New("Queue size must be between 1 and 4096.")
	}
	if cfg.RequestsPerMinute < 1 || cfg.RequestsPerMinute > 600 {
		return "invalid_argument", errors.New("Requests per minute must be between 1 and 600.")
	}
	if cfg.MaxRequestsPerDay < 1 || cfg.MaxRequestsPerDay > 100000 {
		return "invalid_argument", errors.New("Requests per day must be between 1 and 100000.")
	}
	if cfg.DailyBudgetBytes == 0 {
		return "invalid_argument", errors.New("The daily budget must be greater than zero.")
	}
	if cfg.DailyMaxFills < 1 || cfg.DailyMaxFills > 100000 {
		return "invalid_argument", errors.New("Daily max fills must be between 1 and 100000.")
	}
	if cfg.RetentionSeconds < 60 || cfg.RetentionSeconds > 30*24*3600 {
		return "invalid_argument", errors.New("Retention must be between 60 and 2592000 seconds.")
	}
	if cfg.MaxCacheBytes < 1<<20 {
		return "invalid_argument", errors.New("The maximum cache size must be at least 1 MiB.")
	}
	if cfg.FillTimeoutSeconds < 60 || cfg.FillTimeoutSeconds > 6*3600 {
		return "invalid_argument", errors.New("Fill timeout must be between 60 and 21600 seconds.")
	}
	if cfg.VerificationGraceSeconds < 1 || cfg.VerificationGraceSeconds > 6*3600 {
		return "invalid_argument", errors.New("Verification grace must be between 1 and 21600 seconds.")
	}
	if cfg.HistoryRetentionSeconds < 60 || cfg.HistoryRetentionSeconds > 90*24*3600 {
		return "invalid_argument", errors.New("History retention must be between 60 and 7776000 seconds.")
	}
	if cfg.HistoryMaxEntries < 1 || cfg.HistoryMaxEntries > 100000 {
		return "invalid_argument", errors.New("History entries must be between 1 and 100000.")
	}
	return "", nil
}

type debridSourceConfigSetRequest struct {
	Config *debridSourceConfigDTO `json:"config"`
}

// handleDebridSourceConfigSet validates and writes the [source] table through
// the daemon. The response is always explicit that a restart is required.
func (r *Router) handleDebridSourceConfigSet(ctx context.Context, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceConfigSetRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.config.set request."))
	}
	if code, verr := validateSourceConfigDTO(req.Config); verr != nil {
		return EncodeErrorCode(code, verr)
	}
	// The daemon rewrites the whole [source] TOML table from this request. Keep
	// the live discovery fields in it, otherwise saving policy/limits wipes the
	// persisted group discovery lists on the next restart.
	protoCfg := sourceConfigProtoFromDTO(req.Config)
	liveDiscovery, _, _ := m.refreshDiscovery(ctx, true)
	m.mu.Lock()
	discoveryProbed, discoverySupported := m.discoveryProbed, m.discoverySupported
	m.mu.Unlock()
	if liveDiscovery != nil {
		protoCfg.DiscoverGlobal = liveDiscovery.GetDiscoverGlobal()
		protoCfg.AdvertiseGlobal = liveDiscovery.GetAdvertiseGlobal()
		protoCfg.DiscoveryGroups = append([]string(nil), liveDiscovery.GetDiscoveryGroups()...)
		protoCfg.AdvertiseGroups = append([]string(nil), liveDiscovery.GetAdvertiseGroups()...)
	} else if m.client.IsConnected() && !(discoveryProbed && !discoverySupported) {
		// The daemon exposes discovery but this probe failed transiently. Refuse
		// the write instead of risking a silent discovery wipe.
		return EncodeErrorCode("source_unreachable", errors.New("Could not read the current discovery preferences; try again."))
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := m.client.SetDebridSourceConfig(callCtx, protoCfg)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return EncodeErrorCode("unsupported", errors.New("This peerpolisd version cannot edit the source configuration."))
		}
		if status.Code(err) == codes.InvalidArgument {
			return EncodeErrorCode("invalid_argument", errors.New("peerpolisd rejected the source configuration."))
		}
		return EncodeErrorCode("source_unreachable", errors.New("Could not reach peerpolisd to save the source configuration."))
	}
	now := m.now()
	m.mu.Lock()
	m.sourceConfig = resp.GetConfig()
	m.sourceConfigAt = now
	m.sourceConfigProbed = true
	m.sourceConfigSupported = true
	m.configRestartRequired = resp.GetRestartRequired()
	if resp.GetRestartRequired() {
		m.pendingSourceConfig = proto.Clone(resp.GetConfig()).(*pbv1.DebridSourceConfig)
	} else {
		m.pendingSourceConfig = nil
	}
	m.configWarnings = append([]string(nil), resp.GetWarnings()...)
	m.mu.Unlock()
	m.emitEvent("owner_info", "", "config", "")
	return EncodeOK(map[string]any{
		"status":           m.status(ctx),
		"config":           sourceConfigDTOFromProto(resp.GetConfig()),
		"restart_required": resp.GetRestartRequired(),
		"warnings":         append([]string(nil), resp.GetWarnings()...),
	})
}

// refreshDiscovery caches verified signed advertisements and discovery flags.
func (m *debridSourceManager) refreshDiscovery(ctx context.Context, force bool) (*pbv1.GetDebridSourceDiscoveryConfigResponse, []*pbv1.DiscoveredSourcePeer, []string) {
	if m == nil || m.client == nil || !m.client.IsConnected() {
		return nil, nil, nil
	}
	m.mu.Lock()
	cfg, at, peers, warnings := m.discoveryConfig, m.discoveryAt, m.discoveredPeers, m.discoveryWarnings
	m.mu.Unlock()
	now := m.now()
	if !force && cfg != nil && now.Sub(at) < 5*time.Second {
		return cfg, peers, append([]string(nil), warnings...)
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	cfgResp, err := m.client.GetDebridSourceDiscoveryConfig(callCtx)
	if err != nil {
		cancel()
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			m.mu.Lock()
			m.discoveryProbed = true
			m.discoverySupported = false
			m.mu.Unlock()
		}
		return nil, nil, nil
	}
	listResp, listErr := m.client.ListDiscoveredSourcePeers(callCtx, true)
	cancel()
	newPeers := peers
	if listErr == nil && listResp != nil {
		newPeers = listResp.GetPeers()
	}
	newWarnings := append([]string(nil), cfgResp.GetWarnings()...)
	m.mu.Lock()
	m.discoveryConfig = cfgResp
	m.discoveredPeers = newPeers
	m.discoveryWarnings = newWarnings
	m.discoveryAt = now
	m.discoveryProbed = true
	m.discoverySupported = true
	m.mu.Unlock()
	return cfgResp, newPeers, newWarnings
}

func (m *debridSourceManager) currentDiscoveredPeers() []discoveredSourcePeerDTO {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]discoveredSourcePeerDTO, 0, len(m.discoveredPeers))
	for _, p := range m.discoveredPeers {
		if p == nil {
			continue
		}
		scope := strings.TrimPrefix(p.GetScope().String(), "DEBRID_SOURCE_AD_SCOPE_")
		out = append(out, discoveredSourcePeerDTO{
			PeerID:      p.GetPeerId(),
			UserID:      p.GetUserId(),
			Addresses:   append([]string(nil), p.GetAddresses()...),
			Scope:       scope,
			ExpiresAtMS: p.GetExpiresAtMs(),
			Verified:    p.GetVerified(),
		})
	}
	return out
}

type debridSourceDiscoverySetRequest struct {
	DiscoverGlobal  bool     `json:"discover_global"`
	AdvertiseGlobal bool     `json:"advertise_global"`
	DiscoveryGroups []string `json:"discovery_groups,omitempty"`
	AdvertiseGroups []string `json:"advertise_groups,omitempty"`
}

// handleDebridSourceDiscoverySet applies signed-discovery preferences live.
//
// Every write is a full-state write: the two global booleans plus both group
// arrays. An omitted/null array means "keep the current list" (legacy callers);
// an explicit empty array means clear. The UI always sends both arrays, so a
// global toggle can never silently clear group-scoped discovery.
func (r *Router) handleDebridSourceDiscoverySet(ctx context.Context, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceDiscoverySetRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.discovery.set request."))
	}
	discoveryGroups := normalizeDiscoveryGroupIDs(req.DiscoveryGroups)
	advertiseGroups := normalizeDiscoveryGroupIDs(req.AdvertiseGroups)
	if len(discoveryGroups) > discoveryMaxGroupIDs || len(advertiseGroups) > discoveryMaxGroupIDs {
		return EncodeErrorCode("invalid_argument", errors.New("Select at most 32 groups per list."))
	}
	if req.DiscoveryGroups == nil || req.AdvertiseGroups == nil {
		if !m.client.IsConnected() {
			return EncodeErrorCode("source_unavailable", errors.New("peerpolisd is offline; discovery preferences cannot be saved."))
		}
		current, _, _ := m.refreshDiscovery(ctx, true)
		if current == nil {
			return EncodeErrorCode("source_unreachable", errors.New("Could not read the current discovery preferences; retry."))
		}
		if req.DiscoveryGroups == nil {
			discoveryGroups = normalizeDiscoveryGroupIDs(current.GetDiscoveryGroups())
		}
		if req.AdvertiseGroups == nil {
			advertiseGroups = normalizeDiscoveryGroupIDs(current.GetAdvertiseGroups())
		}
	}
	pending := m.pendingSourceConfigSnapshot()
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := m.client.SetDebridSourceDiscoveryConfig(callCtx, req.DiscoverGlobal, req.AdvertiseGlobal,
		discoveryGroups, advertiseGroups)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return EncodeErrorCode("unsupported", errors.New("This peerpolisd version does not support signed discovery."))
		}
		return EncodeErrorCode("source_unreachable", errors.New("Could not reach peerpolisd to save discovery preferences."))
	}
	m.cacheAppliedDiscovery(resp)
	warnings := append([]string(nil), resp.GetWarnings()...)
	if pending != nil {
		caps := m.client.Capabilities()
		preserves, known := daemon.DiscoverySavePreservesPendingSourceConfig(caps.DaemonVersion)
		if !known || !preserves {
			reapplyWarnings, reapplyErr := m.reapplyPendingSourceConfig(ctx, resp)
			warnings = append(warnings, reapplyWarnings...)
			if reapplyErr != nil {
				m.logger.Warn("re-apply pending source config after discovery save failed", "err", reapplyErr)
			}
		}
	}
	response := map[string]any{
		"discover_global":  resp.GetDiscoverGlobal(),
		"advertise_global": resp.GetAdvertiseGlobal(),
		"discovery_groups": append([]string(nil), resp.GetDiscoveryGroups()...),
		"advertise_groups": append([]string(nil), resp.GetAdvertiseGroups()...),
		"group_channels":   channelDTOsFromProto(resp.GetGroupChannels()),
		"warnings":         warnings,
		"status":           m.status(ctx),
	}
	// UI M26.6.1: refresh the selector projection from the applied set response
	// (which carries the new runtime channels) so QML updates badges without a
	// second fetch. Older daemons without Core M18.4 group support have nothing
	// to project, so omission there is not a warning.
	if supported, _ := m.groupDiscoverySupport(); supported {
		optionsCtx, optionsCancel := context.WithTimeout(ctx, 10*time.Second)
		options, optionsErr := m.discoveryGroupOptionsFrom(optionsCtx, discoveryConfigFromSetResponse(resp), m.now().UnixMilli())
		optionsCancel()
		if optionsErr != nil {
			warnings = append(warnings, "Discovery was saved, but the selector state could not be refreshed. Reopen the selector or refresh.")
			response["warnings"] = warnings
		} else {
			response["options"] = options
		}
	}
	return EncodeOK(response)
}

// cacheAppliedDiscovery stores the applied discovery state so the status built
// right after a save is the new state, never a stale cache entry.
func (m *debridSourceManager) cacheAppliedDiscovery(resp *pbv1.SetDebridSourceDiscoveryConfigResponse) *pbv1.GetDebridSourceDiscoveryConfigResponse {
	if resp == nil {
		return nil
	}
	cfg := &pbv1.GetDebridSourceDiscoveryConfigResponse{
		DiscoverGlobal:  resp.GetDiscoverGlobal(),
		AdvertiseGlobal: resp.GetAdvertiseGlobal(),
		DiscoveryGroups: append([]string{}, resp.GetDiscoveryGroups()...),
		AdvertiseGroups: append([]string{}, resp.GetAdvertiseGroups()...),
		GroupChannels:   cloneGroupChannelProtos(resp.GetGroupChannels()),
		Warnings:        append([]string{}, resp.GetWarnings()...),
	}
	m.mu.Lock()
	m.discoveryConfig = cfg
	m.discoveryAt = m.now()
	m.discoveryProbed = true
	m.discoverySupported = true
	m.discoveryWarnings = append([]string(nil), resp.GetWarnings()...)
	m.mu.Unlock()
	return cfg
}

// cloneGroupChannelProtos copies the discovery channel messages so the cache and
// the set response cannot alias each other.
func cloneGroupChannelProtos(in []*pbv1.DebridSourceGroupChannel) []*pbv1.DebridSourceGroupChannel {
	out := make([]*pbv1.DebridSourceGroupChannel, 0, len(in))
	for _, ch := range in {
		if ch == nil {
			continue
		}
		out = append(out, proto.Clone(ch).(*pbv1.DebridSourceGroupChannel))
	}
	return out
}

// pendingSourceConfigSnapshot returns the [source] policy/limits awaiting a
// restart, or nil when the running daemon already matches the saved config.
func (m *debridSourceManager) pendingSourceConfigSnapshot() *pbv1.DebridSourceConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingSourceConfig == nil {
		return nil
	}
	return proto.Clone(m.pendingSourceConfig).(*pbv1.DebridSourceConfig)
}

// reapplyPendingSourceConfig re-writes the pending [source] policy with the
// freshly applied discovery fields. Pre-Core-M18.4.1 daemons (< 0.29.0)
// re-render the whole [source] table from the running config on discovery save,
// which would otherwise silently revert a policy change awaiting restart.
func (m *debridSourceManager) reapplyPendingSourceConfig(ctx context.Context, applied *pbv1.SetDebridSourceDiscoveryConfigResponse) ([]string, error) {
	pending := m.pendingSourceConfigSnapshot()
	if pending == nil {
		return nil, nil
	}
	pending.DiscoverGlobal = applied.GetDiscoverGlobal()
	pending.AdvertiseGlobal = applied.GetAdvertiseGlobal()
	pending.DiscoveryGroups = append([]string(nil), applied.GetDiscoveryGroups()...)
	pending.AdvertiseGroups = append([]string(nil), applied.GetAdvertiseGroups()...)
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := m.client.SetDebridSourceConfig(callCtx, pending)
	if err != nil {
		return []string{"Discovery was saved, but the pending [source] policy change could not be re-applied. Re-save Source policy & limits after restarting peerpolisd."}, err
	}
	now := m.now()
	m.mu.Lock()
	m.sourceConfig = resp.GetConfig()
	m.sourceConfigAt = now
	m.sourceConfigProbed = true
	m.sourceConfigSupported = true
	m.configRestartRequired = resp.GetRestartRequired()
	if resp.GetRestartRequired() {
		m.pendingSourceConfig = proto.Clone(resp.GetConfig()).(*pbv1.DebridSourceConfig)
	} else {
		m.pendingSourceConfig = nil
	}
	m.configWarnings = append([]string(nil), resp.GetWarnings()...)
	m.mu.Unlock()
	return nil, nil
}

type debridSourceGrantCreateRequest struct {
	TTLSeconds uint64 `json:"ttl_seconds,omitempty"`
}

func (r *Router) handleDebridSourceGrantCreate(ctx context.Context, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceGrantCreateRequest
	if len(bytesTrim(reqJSON)) > 0 {
		if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.grant.create request."))
		}
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := m.client.CreateSourcePeerGrant(callCtx, ttl)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return EncodeErrorCode("unsupported", errors.New("This peerpolisd version does not support source peer grants."))
		}
		return EncodeErrorCode("source_unreachable", errors.New("Could not create the source peer grant."))
	}
	return EncodeOK(map[string]any{
		"grant":         resp.GetGrant(),
		"expires_at_ms": resp.GetExpiresAtMs(),
	})
}

type debridSourceGrantImportRequest struct {
	Grant string `json:"grant"`
}

func (r *Router) handleDebridSourceGrantImport(ctx context.Context, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceGrantImportRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.grant.import request."))
	}
	if strings.TrimSpace(req.Grant) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Paste a source peer grant first."))
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := m.client.ImportSourcePeerGrant(callCtx, strings.TrimSpace(req.Grant))
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return EncodeErrorCode("unsupported", errors.New("This peerpolisd version does not support source peer grants."))
		}
		if status.Code(err) == codes.InvalidArgument {
			return EncodeErrorCode("invalid_argument", errors.New("The source peer grant is invalid or expired."))
		}
		return EncodeErrorCode("source_unreachable", errors.New("Could not verify the source peer grant."))
	}
	m.refreshDiscovery(ctx, true)
	return EncodeOK(map[string]any{
		"peer":   resp.GetPeer(),
		"status": m.status(ctx),
	})
}

func budgetNearLimit(info *pbv1.GetDebridSourceInfoResponse) bool {
	if info == nil {
		return false
	}
	if b := info.GetBudgetBytesToday(); b > 0 && info.GetBytesFetchedToday()*5 >= b*4 {
		return true
	}
	if m := info.GetMaxFillsToday(); m > 0 && info.GetFillsToday()*5 >= m*4 {
		return true
	}
	return false
}

func (m *debridSourceManager) activityDTO() []debridSourceActivityDTO {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]debridSourceActivityDTO, 0, len(m.activity))
	completed := 0
	for _, a := range m.activity {
		dto := debridSourceActivityDTO{
			RequestID:       a.RequestID,
			InfoHash:        a.InfoHash,
			FileIndex:       a.FileIndex,
			ExpectedSize:    a.ExpectedSize,
			State:           a.State,
			Category:        a.Category,
			Copy:            sourceCategoryCopy(a.Category),
			TransferID:      a.TransferID,
			ProviderName:    a.ProviderName,
			RequesterUserID: a.RequesterUserID,
			RequesterPeerID: a.RequesterPeerID,
			AtUnixMS:        a.At.UnixMilli(),
		}
		// Retention: keep user IDs only for a bounded recent window so the owner can
		// still build an allowlist; peer IDs are always dropped at terminal state.
		if a.Completed {
			completed++
			if completed > sourceCompletedUserIDs || now.Sub(a.At) > sourceUserIDRetention {
				dto.RequesterUserID = ""
			}
			dto.RequesterPeerID = ""
		}
		out = append(out, dto)
	}
	return out
}

func (m *debridSourceManager) requestsDTO() []debridSourceRequestDTO {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]debridSourceRequestDTO, 0, len(m.requestIDs))
	for _, id := range m.requestIDs {
		req := m.requests[id]
		if req == nil {
			continue
		}
		out = append(out, m.requestDTO(req))
	}
	return out
}

func (m *debridSourceManager) requestDTO(req *debridSourceRequest) debridSourceRequestDTO {
	copyText := sourceCategoryCopy(req.ErrorCode)
	if req.RevokedAfterVerified {
		copyText = "The source peer revoked the retained copy."
	}
	dto := debridSourceRequestDTO{
		RequestID:     req.RequestID,
		PeerID:        req.PeerID,
		InfoHash:      req.InfoHash,
		FileIndex:     req.FileIndex,
		ExpectedSize:  req.ExpectedSize,
		VerifiedBytes: req.VerifiedBytes,
		State:         req.State,
		ErrorCode:     req.ErrorCode,
		Copy:          copyText,
		CreatedAtMS:   req.CreatedAt.UnixMilli(),
		UpdatedAtMS:   req.UpdatedAt.UnixMilli(),
		Dismissed:     req.Dismissed,
		Terminal:      req.Terminal,

		CancelConfirmed:      req.CancelConfirmed,
		OwnerFillMayContinue: req.OwnerFillMayContinue,
		RetentionContinues:   req.RetentionContinues,
		CancelOutcome:        req.CancelOutcome,
		RevokedAfterVerified: req.RevokedAfterVerified,
		HasMetainfo:          req.HasMetainfo,
	}
	dto.PlayCandidate = buildSourcePlayCandidate(req)
	if req.Track != nil {
		dto.Track = req.Track
	}
	return dto
}

// buildSourcePlayCandidate prepares the external-swarm candidate QML hands to
// AudioController::selectStreamCandidate when the request is VERIFIED. Only
// public data leaves this function; no link/header/token exists in it.
func buildSourcePlayCandidate(req *debridSourceRequest) map[string]any {
	if req == nil || (req.State != "VERIFIED" && req.State != "SEEDING") {
		return nil
	}
	candidate := make(map[string]any, 24)
	for k, v := range req.Candidate {
		candidate[k] = v
	}
	idx := req.FileIndex
	candidate["candidate_id"] = "source:" + req.RequestID
	candidate["tier"] = 4
	candidate["delivery"] = resolvers.DeliverySwarm
	candidate["visibility"] = "PUBLIC_OPEN"
	candidate["info_hash"] = req.InfoHash
	candidate["file_index"] = idx
	candidate["size_bytes"] = req.ExpectedSize
	candidate["source_label"] = "Source peer"
	candidate["debrid_provider_id"] = ""
	candidate["debrid_provider_name"] = ""
	candidate["debrid_provider_kind"] = ""
	candidate["debrid_status"] = ""
	candidate["stream_url"] = ""
	if magnet := resolvers.BuildSourcePeerPlayMagnet(req.InfoHash, req.SwarmHints); magnet != "" {
		candidate["magnet_uri"] = magnet
	}
	return candidate
}

// ---------------------------------------------------------------------------
// Command handlers
// ---------------------------------------------------------------------------

type debridSourceConsentRequest struct {
	Enabled            bool `json:"enabled"`
	MaxConcurrentFills *int `json:"max_concurrent_fills,omitempty"`
}

type debridSourcePeerRequest struct {
	ID        string `json:"id,omitempty"`
	Label     string `json:"label,omitempty"`
	PeerID    string `json:"peer_id"`
	Multiaddr string `json:"multiaddr,omitempty"`
}

type debridSourcePeerRemoveRequest struct {
	ID string `json:"id"`
}

type debridSourceRequestCreate struct {
	PeerID       string         `json:"peer_id"`
	Multiaddr    string         `json:"multiaddr,omitempty"`
	InfoHash     string         `json:"info_hash"`
	FileIndex    int32          `json:"file_index"`
	ExpectedSize uint64         `json:"expected_size,omitempty"`
	Candidate    map[string]any `json:"candidate,omitempty"`
	Track        map[string]any `json:"track,omitempty"`
	// MetainfoPath is an optional local .torrent chosen by the user for a
	// metadata-dead torrent. The client reads it and sends the bytes to the
	// daemon; the path itself never leaves this process.
	MetainfoPath string `json:"metainfo_path,omitempty"`
}

type debridSourceServeRequest struct {
	ProviderID string `json:"provider_id"`
	Enabled    bool   `json:"enabled"`
}

type debridSourceDismissRequest struct {
	RequestID string `json:"request_id"`
}

func (r *Router) handleDebridSourceStatus(ctx context.Context) []byte {
	m := r.debridSource
	if m == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	return EncodeOK(m.status(ctx))
}

func (r *Router) handleDebridSourceConsentSet(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceConsentRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.consent.set request."))
	}
	_, err := store.Mutate(func(s *config.Settings) error {
		s.DebridSource.OwnerClientEnabled = req.Enabled
		if req.MaxConcurrentFills != nil {
			v := *req.MaxConcurrentFills
			if v < config.DebridSourceConcurrencyMin {
				v = config.DebridSourceConcurrencyMin
			} else if v > config.DebridSourceConcurrencyMax {
				v = config.DebridSourceConcurrencyMax
			}
			s.DebridSource.OwnerMaxConcurrentFills = v
		}
		return nil
	})
	if err != nil {
		return EncodeError(err)
	}
	if req.Enabled {
		m.Notify()
	} else {
		m.revokeInFlight()
	}
	m.emitEvent("owner_info", "", "consent", "")
	return EncodeOK(m.status(ctx))
}

func (r *Router) handleDebridSourceServeSet(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceServeRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.serve.set request."))
	}
	providerID := strings.TrimSpace(req.ProviderID)
	if providerID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("provider_id is required."))
	}
	found := false
	_, err := store.Mutate(func(s *config.Settings) error {
		for i := range s.Debrid.Providers {
			if s.Debrid.Providers[i].ID == providerID {
				s.Debrid.Providers[i].SourceServe = req.Enabled
				found = true
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return EncodeError(err)
	}
	if !found {
		return EncodeErrorCode("not_found", errors.New("Debrid provider not found."))
	}
	return EncodeOK(m.status(ctx))
}

func (r *Router) handleDebridSourcePeerSave(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourcePeerRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.peers.save request."))
	}
	peerID, multiaddrValue, err := validateSourcePeerAddress(req.PeerID, req.Multiaddr)
	if err != nil {
		return EncodeErrorCode("invalid_peer", err)
	}
	label := strings.TrimSpace(req.Label)
	if len([]rune(label)) > config.DebridSourcePeerLabelMax {
		label = string([]rune(label)[:config.DebridSourcePeerLabelMax])
	}
	id := strings.TrimSpace(req.ID)
	var peers []config.DebridSourcePeer
	_, err = store.Mutate(func(s *config.Settings) error {
		if id == "" {
			id = newSourcePeerID()
		}
		updated := make([]config.DebridSourcePeer, 0, len(s.DebridSource.RequesterPeers)+1)
		replaced := false
		for _, p := range s.DebridSource.RequesterPeers {
			if p.ID == id || strings.EqualFold(p.PeerID, peerID) {
				updated = append(updated, config.DebridSourcePeer{
					ID: id, Label: label, PeerID: peerID, Multiaddr: multiaddrValue,
					CreatedAtUnix: firstNonZero(p.CreatedAtUnix, m.now().Unix()),
				})
				replaced = true
				continue
			}
			updated = append(updated, p)
		}
		if !replaced {
			if len(updated) >= config.DebridSourceMaxPeers {
				return errors.New("the source-peer list is full")
			}
			updated = append(updated, config.DebridSourcePeer{
				ID: id, Label: label, PeerID: peerID, Multiaddr: multiaddrValue,
				CreatedAtUnix: m.now().Unix(),
			})
		}
		s.DebridSource.RequesterPeers = updated
		peers = updated
		return nil
	})
	if err != nil {
		return EncodeErrorCode("peer_limit", errors.New("Could not save the source peer: "+err.Error()))
	}
	_ = ctx
	return EncodeOK(map[string]any{"peers": peersDTO(peers)})
}

func (r *Router) handleDebridSourcePeerRemove(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourcePeerRemoveRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.peers.remove request."))
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return EncodeErrorCode("invalid_argument", errors.New("id is required."))
	}
	var peers []config.DebridSourcePeer
	_, err := store.Mutate(func(s *config.Settings) error {
		kept := make([]config.DebridSourcePeer, 0, len(s.DebridSource.RequesterPeers))
		for _, p := range s.DebridSource.RequesterPeers {
			if p.ID == id {
				continue
			}
			kept = append(kept, p)
		}
		s.DebridSource.RequesterPeers = kept
		peers = kept
		return nil
	})
	if err != nil {
		return EncodeError(err)
	}
	_ = ctx
	return EncodeOK(map[string]any{"peers": peersDTO(peers)})
}

// sourceRequestMetainfo returns hash-verified metainfo bytes for a source
// request (UI M26.7 chain). Priority: the user's .torrent (fatal if wrong), the
// dual-use hash-named metadata folder, the client auto-cache, the candidate's
// indexer download URL, then the bounded indexer lookup. Every candidate blob is
// verified against infoHash; only a user-supplied-file failure is fatal, so an
// unresolvable dead torrent still degrades to today's hash-only request.
func (r *Router) sourceRequestMetainfo(ctx context.Context, req debridSourceRequestCreate, infoHash string) ([]byte, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	dir := ""
	indexerEnabled := false
	if r != nil && r.settingsStore != nil {
		settings := r.settingsStore.Get()
		dir = settings.DebridSource.MetainfoDir
		indexerEnabled = settings.DebridSource.IndexerMetainfoLookup && !settings.Network.OfflineModeForced && !r.cfg.OfflineMode
	}
	lookup := r.metainfoLookup

	userPath := strings.TrimSpace(req.MetainfoPath)
	if userPath != "" {
		if len(userPath) > 4096 {
			return nil, errors.New("The torrent file path is too long.")
		}
		raw, err := readSourceMetainfoFile(userPath)
		if err != nil {
			return nil, err
		}
		if _, _, verifyErr := resolvers.VerifyTorrentMetainfo(raw, hash); verifyErr != nil {
			return nil, errors.New("The torrent file does not match the requested info hash.")
		}
		if lookup != nil {
			lookup.Cache().Put(raw, hash)
		}
		return raw, nil
	}

	// Local folder and cache: no network, no indexer exposure.
	if lookup != nil && hash != "" {
		if raw := lookup.ResolveLocal(hash, dir); len(raw) > 0 {
			return raw, nil
		}
	}

	if r == nil || r.debridSource == nil || r.debridSource.client == nil {
		return nil, nil
	}
	downloadURL, _ := req.Candidate["download_url"].(string)
	if strings.TrimSpace(downloadURL) != "" {
		fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		raw, err := resolvers.FetchTorrentFileBytes(fetchCtx, &http.Client{Timeout: 15 * time.Second}, downloadURL)
		cancel()
		if err == nil && len(raw) > 0 && len(raw) <= resolvers.MaxSourceMetainfoBytes {
			if _, _, verifyErr := resolvers.VerifyTorrentMetainfo(raw, hash); verifyErr == nil {
				if lookup != nil {
					lookup.Cache().Put(raw, hash)
				}
				return raw, nil
			}
			r.debridSource.logger.Debug("source request download_url metainfo rejected")
		} else {
			r.debridSource.logger.Debug("source request indexer metainfo unavailable")
		}
	}

	if lookup != nil && indexerEnabled && hash != "" {
		originID, titleHint := candidateInfoHashHint(req.Candidate)
		lookupCtx, cancel := context.WithTimeout(ctx, resolvers.MetaInfoLookupRequesterTimeout)
		result := lookup.LookupIndexers(lookupCtx, resolvers.MetaInfoLookupRequest{
			InfoHash:         hash,
			TitleHint:        titleHint,
			OriginProviderID: originID,
		})
		cancel()
		if len(result.Bytes) > 0 {
			return result.Bytes, nil
		}
	}
	return nil, nil
}

// candidateInfoHashHint returns the origin Torznab provider and the selected
// release title. The title is only used when the selected candidate itself came
// from a Torznab indexer (so that indexer already saw it).
func candidateInfoHashHint(candidate map[string]any) (providerID, title string) {
	kind, _ := candidate["provider_kind"].(string)
	if strings.TrimSpace(kind) != resolvers.ProviderKindTorznab {
		return "", ""
	}
	providerID, _ = candidate["provider_id"].(string)
	title, _ = candidate["release_title"].(string)
	return strings.TrimSpace(providerID), strings.TrimSpace(title)
}

// readSourceMetainfoFile reads a user-chosen .torrent with a hard 2 MiB cap.
func readSourceMetainfoFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, errors.New("The torrent file could not be read.")
	}
	if info.Size() <= 0 || info.Size() > resolvers.MaxSourceMetainfoBytes {
		return nil, errors.New("The torrent file must be between 1 byte and 2 MiB.")
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || len(raw) > resolvers.MaxSourceMetainfoBytes {
		return nil, errors.New("The torrent file could not be read.")
	}
	return raw, nil
}

type debridSourceMetainfoDirRequest struct {
	Path string `json:"path,omitempty"`
}

// handleDebridSourceMetainfoDirSet stores the optional owner-side directory used
// as a local .torrent source for dead torrents. The directory path is local
// configuration and never leaves the client.
func (r *Router) handleDebridSourceMetainfoDirSet(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceMetainfoDirRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.metainfo_dir.set request."))
	}
	dir := strings.TrimSpace(req.Path)
	if len(dir) > 4096 {
		return EncodeErrorCode("invalid_argument", errors.New("The metadata directory path is too long."))
	}
	if dir != "" && !filepath.IsAbs(dir) {
		return EncodeErrorCode("invalid_argument", errors.New("The metadata directory must be an absolute path."))
	}
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.DebridSource.MetainfoDir = dir
		return nil
	}); err != nil {
		return EncodeError(err)
	}
	m.emitEvent("owner_info", "", "metainfo_dir", "")
	return EncodeOK(m.status(ctx))
}

type debridSourceIndexerLookupRequest struct {
	Enabled bool `json:"enabled"`
}

// handleDebridSourceIndexerLookupSet stores the UI M26.7 preference that lets
// the client ask the user's configured Torznab indexers for missing metainfo.
// The setting is client-local; it never changes the daemon role.
func (r *Router) handleDebridSourceIndexerLookupSet(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceIndexerLookupRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.indexer_lookup.set request."))
	}
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.DebridSource.IndexerMetainfoLookup = req.Enabled
		return nil
	}); err != nil {
		return EncodeError(err)
	}
	m.emitEvent("owner_info", "", "indexer_lookup", "")
	return EncodeOK(m.status(ctx))
}

func (r *Router) handleDebridSourceRequest(ctx context.Context, store *config.SettingsStore, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil || store == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceRequestCreate
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.request request."))
	}
	if !m.client.IsConnected() {
		return EncodeErrorCode("not_connected", errors.New("Connect to peerpolisd to request a source peer."))
	}
	if caps := m.client.Capabilities(); caps.Probed && !caps.Supports(daemon.FeatureDebridSource) {
		return EncodeErrorCode("unsupported_daemon", errors.New(caps.Messages()[string(daemon.FeatureDebridSource)]))
	}
	infoHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if len(infoHash) != 40 || !isHexString(infoHash) {
		if len(infoHash) == 64 {
			return EncodeErrorCode("v2_only_unsupported", errors.New("Source peers cannot fetch v2-only torrents yet; choose a v1 source."))
		}
		return EncodeErrorCode("invalid_hash", errors.New("Source requests need a v1 info hash."))
	}
	if req.FileIndex < 0 {
		return EncodeErrorCode("invalid_argument", errors.New("file_index must be zero or greater."))
	}
	if req.ExpectedSize > 8<<30 {
		return EncodeErrorCode("invalid_argument", errors.New("The requested file is too large for a source request."))
	}
	peerID, multiaddrValue, err := validateSourcePeerAddress(req.PeerID, req.Multiaddr)
	if err != nil && strings.TrimSpace(req.PeerID) != "" {
		return EncodeErrorCode("invalid_peer", err)
	}
	// A manual-list entry may supply the peer ID implicitly from the UI selection.
	if peerID == "" {
		return EncodeErrorCode("invalid_peer", errors.New("Choose a source peer first."))
	}
	m.mu.Lock()
	active := 0
	for _, existing := range m.requests {
		if !existing.Dismissed && !existing.Terminal {
			active++
		}
	}
	m.mu.Unlock()
	if active >= sourceActiveRequestMax {
		return EncodeErrorCode("request_limit", fmt.Errorf("Too many active source requests (max %d).", sourceActiveRequestMax))
	}
	timeoutMS := m.currentSettings().DebridSource.RequestTimeoutMS
	metainfo, metaErr := r.sourceRequestMetainfo(ctx, req, infoHash)
	if metaErr != nil {
		return EncodeErrorCode("invalid_metainfo", metaErr)
	}
	callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	resp, err := m.client.RequestDebridSource(callCtx, &pbv1.RequestDebridSourceRequest{
		PeerId:       peerID,
		Multiaddr:    multiaddrValue,
		InfoHash:     infoHash,
		FileIndex:    req.FileIndex,
		ExpectedSize: req.ExpectedSize,
		TimeoutMs:    timeoutMS,
		Metainfo:     metainfo,
	})
	if err != nil {
		code, copyText := debridSourceRequestError(err)
		return EncodeErrorCode(code, errors.New(copyText))
	}
	now := m.now()
	record := &debridSourceRequest{
		RequestID:    strings.TrimSpace(resp.GetRequestId()),
		PeerID:       peerID,
		Multiaddr:    multiaddrValue,
		InfoHash:     infoHash,
		FileIndex:    req.FileIndex,
		ExpectedSize: req.ExpectedSize,
		State:        formatDebridSourceState(resp.GetState()),
		CreatedAt:    now,
		UpdatedAt:    now,
		NextPoll:     now.Add(2 * time.Second),
		Candidate:    sanitizeSourceCandidate(req.Candidate),
		Track:        sanitizeSourceTrack(req.Track),
		HasMetainfo:  len(metainfo) > 0,
	}
	if record.RequestID == "" {
		return EncodeErrorCode("source_unavailable", errors.New("peerpolisd returned an empty request id."))
	}
	m.mu.Lock()
	if _, exists := m.requests[record.RequestID]; !exists {
		m.requestIDs = append([]string{record.RequestID}, m.requestIDs...)
		if len(m.requestIDs) > sourceActiveRequestMax*2 {
			last := m.requestIDs[len(m.requestIDs)-1]
			m.requestIDs = m.requestIDs[:len(m.requestIDs)-1]
			delete(m.requests, last)
		}
	}
	m.requests[record.RequestID] = record
	m.mu.Unlock()
	m.emitEvent("requester_status", record.RequestID, record.State, "")
	return EncodeOK(map[string]any{
		"request":  m.requestDTO(record),
		"requests": m.requestsDTO(),
	})
}

type debridSourceCancelRequest struct {
	RequestID string `json:"request_id"`
}

// handleDebridSourceRequestCancel cancels a requester-side request through Core
// M18.1 CancelDebridSource and projects the daemon's honest outcome. It never
// reports a stop that the source peer did not confirm.
func (r *Router) handleDebridSourceRequestCancel(ctx context.Context, reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceCancelRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.request.cancel request."))
	}
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("request_id is required."))
	}
	m.mu.Lock()
	record := m.requests[requestID]
	m.mu.Unlock()
	if record == nil {
		return EncodeErrorCode("not_found", errors.New("Source request not found."))
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := m.client.CancelDebridSource(callCtx, &pbv1.CancelDebridSourceRequest{
		RequestId: requestID,
		Role:      pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
	})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return EncodeErrorCode("unsupported", errors.New("This peerpolisd version cannot cancel source requests; use Stop waiting instead."))
		}
		switch status.Code(err) {
		case codes.NotFound:
			m.applyStatus(requestID, pbv1.DebridSourceState_DEBRID_SOURCE_STATE_EXPIRED, 0, nil, "", true, "")
			return EncodeOK(map[string]any{"requests": m.requestsDTO()})
		case codes.FailedPrecondition:
			// The request already reached a terminal state on the daemon; refresh
			// the truthful state instead of surfacing a cancel failure.
			statusCtx, statusCancel := context.WithTimeout(ctx, 5*time.Second)
			if statusResp, statusErr := m.client.GetDebridSourceStatus(statusCtx, &pbv1.GetDebridSourceStatusRequest{RequestId: requestID}); statusErr == nil {
				terminal := isTerminalDebridSourceState(statusResp.GetState())
				m.applyStatus(requestID, statusResp.GetState(), statusResp.GetVerifiedBytes(), statusResp.GetSwarmHints(), statusResp.GetErrorCode(), terminal, statusResp.GetCancelOutcome())
			}
			statusCancel()
			return EncodeOK(map[string]any{"requests": m.requestsDTO()})
		default:
			return EncodeErrorCode("source_unreachable", errors.New("Could not reach peerpolisd to cancel the request."))
		}
	}
	var outcome *pbv1.DebridSourceCancelOutcome
	for _, candidate := range resp.GetOutcomes() {
		if candidate.GetRole() == pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER {
			outcome = candidate
			break
		}
	}
	if outcome == nil && len(resp.GetOutcomes()) > 0 {
		outcome = resp.GetOutcomes()[0]
	}
	now := m.now()
	m.mu.Lock()
	if rec := m.requests[requestID]; rec != nil {
		rec.State = formatDebridSourceState(outcome.GetState())
		rec.ErrorCode = strings.TrimSpace(outcome.GetErrorCode())
		rec.CancelConfirmed = outcome.GetCancelConfirmed()
		rec.OwnerFillMayContinue = outcome.GetOwnerFillMayContinue()
		rec.RetentionContinues = outcome.GetRetentionContinues()
		switch {
		case outcome.GetRetentionContinues():
			rec.CancelOutcome = "CONTINUES_RETENTION"
		case outcome.GetCancelConfirmed():
			rec.CancelOutcome = "STOPPED"
		default:
			rec.CancelOutcome = "LOCAL_ONLY"
		}
		rec.Terminal = isTerminalDebridSourceState(outcome.GetState()) || rec.State == "CANCELLED"
		rec.UpdatedAt = now
	}
	var requestCopy *debridSourceRequestDTO
	if rec := m.requests[requestID]; rec != nil {
		dto := m.requestDTO(rec)
		requestCopy = &dto
	}
	requests := m.requestsDTOLocked()
	m.mu.Unlock()
	m.emitEvent("requester_status", requestID, "CANCELLED", "")
	payload := map[string]any{"requests": requests}
	if requestCopy != nil {
		payload["request"] = *requestCopy
	}
	return EncodeOK(payload)
}

func isTerminalDebridSourceState(state pbv1.DebridSourceState) bool {
	switch state {
	case pbv1.DebridSourceState_DEBRID_SOURCE_STATE_EXPIRED,
		pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED,
		pbv1.DebridSourceState_DEBRID_SOURCE_STATE_CANCELLED,
		pbv1.DebridSourceState_DEBRID_SOURCE_STATE_REJECTED:
		return true
	default:
		return false
	}
}

func (r *Router) handleDebridSourceRequestDismiss(reqJSON []byte) []byte {
	m := r.debridSource
	if m == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	var req debridSourceDismissRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.request.dismiss request."))
	}
	requestID := strings.TrimSpace(req.RequestID)
	m.mu.Lock()
	if record := m.requests[requestID]; record != nil {
		record.Dismissed = true
	}
	requests := m.requestsDTOLocked()
	m.mu.Unlock()
	return EncodeOK(map[string]any{"requests": requests})
}

func (r *Router) handleDebridSourceActivityClear() []byte {
	m := r.debridSource
	if m == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	m.mu.Lock()
	m.activity = nil
	m.mu.Unlock()
	return EncodeOK(map[string]any{"activity": []any{}})
}

func (r *Router) handleDebridSourcePeersList() []byte {
	m := r.debridSource
	if m == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	settings := m.currentSettings()
	return EncodeOK(map[string]any{"peers": peersDTO(settings.DebridSource.RequesterPeers)})
}

func (r *Router) handleDebridSourceRequestsList() []byte {
	m := r.debridSource
	if m == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	return EncodeOK(map[string]any{"requests": m.requestsDTO()})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// requestsDTOLocked projects requests while the caller holds m.mu.
func (m *debridSourceManager) requestsDTOLocked() []debridSourceRequestDTO {
	out := make([]debridSourceRequestDTO, 0, len(m.requestIDs))
	for _, id := range m.requestIDs {
		if req := m.requests[id]; req != nil {
			out = append(out, m.requestDTO(req))
		}
	}
	return out
}

func peersDTO(peers []config.DebridSourcePeer) []debridSourcePeerDTO {
	out := make([]debridSourcePeerDTO, 0, len(peers))
	for _, p := range peers {
		out = append(out, debridSourcePeerDTO{ID: p.ID, Label: p.Label, PeerID: p.PeerID, Multiaddr: p.Multiaddr, CreatedAtUnix: p.CreatedAtUnix})
	}
	return out
}

func sanitizeSourceCandidate(raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	allowed := map[string]bool{
		"candidate_id": true, "tier": true, "availability_tier": true, "source_label": true,
		"provider_id": true, "provider_kind": true, "provider_name": true, "provider_priority": true,
		"group_id": true, "group_name": true, "visibility": true, "info_hash": true,
		"info_hash_v2_hex": true, "pieces_root": true, "magnet_uri": true, "download_url": true,
		"trackers": true, "file_index": true, "release_title": true, "file_name": true,
		"mime_type": true, "codec": true, "bitrate_kbps": true, "size_bytes": true,
		"seeders": true, "leechers": true, "active_peers": true, "complete": true,
		"delivery": true, "debrid_status": true, "debrid_provider_id": true,
	}
	out := make(map[string]any, len(allowed))
	for k, v := range raw {
		if allowed[k] {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeSourceTrack(raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	allowed := map[string]bool{
		"track_key": true, "recording_mbid": true, "title": true, "artist_name": true,
		"album_title": true, "album_mbid": true, "track_number": true, "disc_number": true,
		"duration_ms": true,
	}
	out := make(map[string]any, len(allowed))
	for k, v := range raw {
		if allowed[k] {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validateSourcePeerAddress strictly validates a libp2p peer ID and optional
// multiaddr. Multiaddrs must reference the same peer and must not target
// loopback/private/link-local/unspecified addresses.
func validateSourcePeerAddress(rawPeerID, rawMultiaddr string) (string, string, error) {
	peerIDText := strings.TrimSpace(rawPeerID)
	maText := strings.TrimSpace(rawMultiaddr)
	if peerIDText == "" {
		return "", "", errors.New("peer_id is required.")
	}
	decoded, err := peer.Decode(peerIDText)
	if err != nil {
		return "", "", errors.New("That is not a valid libp2p peer ID.")
	}
	canonicalPeerID := decoded.String()
	if maText == "" {
		return canonicalPeerID, "", nil
	}
	if len(maText) > 512 {
		return "", "", errors.New("The multiaddr is too long.")
	}
	ma, err := multiaddr.NewMultiaddr(maText)
	if err != nil {
		return "", "", errors.New("That is not a valid multiaddr.")
	}
	foundPeer := false
	for _, component := range ma {
		switch component.Code() {
		case multiaddr.P_P2P:
			embedded, decodeErr := peer.Decode(component.Value())
			if decodeErr != nil || embedded.String() != canonicalPeerID {
				return "", "", errors.New("The multiaddr does not belong to this peer ID.")
			}
			foundPeer = true
		case multiaddr.P_IP4, multiaddr.P_IP6:
			ip := net.ParseIP(component.Value())
			if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
				ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
				return "", "", errors.New("The multiaddr must use a public unicast address.")
			}
		}
	}
	if !foundPeer {
		return "", "", errors.New("The multiaddr must contain /p2p/<peer_id>.")
	}
	return canonicalPeerID, ma.String(), nil
}

// debridSourceRequestError maps a RequestDebridSource failure to a closed code
// and user copy. The raw gRPC message is never shown.
func debridSourceRequestError(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	message := strings.ToUpper(status.Convert(err).Message())
	for _, token := range []string{
		"UNAUTHORIZED", "POLICY_DENIED", "QUOTA_EXCEEDED", "BUDGET_EXHAUSTED",
		"INVALID_HASH", "INVALID_METAINFO", "METAINFO_UNAVAILABLE", "FILE_TOO_LARGE", "QUEUE_FULL",
		"SOURCE_OWNER_OFFLINE", "PROVIDER_UNAVAILABLE", "PROVIDER_RATE_LIMITED",
		"PROVIDER_NO_CACHE", "TIMEOUT", "CANCELLED", "INTERNAL",
		"UNVERIFIED", "INTERRUPTED", "ALREADY_TERMINAL", "NOT_CANCELLABLE", "UNSUPPORTED",
	} {
		if containsCategoryToken(message, token) {
			return strings.ToLower(token), sourceCategoryCopy(token)
		}
	}
	switch status.Code(err) {
	case codes.PermissionDenied:
		return "policy_denied", sourceCategoryCopy("POLICY_DENIED")
	case codes.Unauthenticated:
		return "unauthorized", sourceCategoryCopy("UNAUTHORIZED")
	case codes.ResourceExhausted:
		return "quota_exceeded", sourceCategoryCopy("QUOTA_EXCEEDED")
	case codes.InvalidArgument:
		return "invalid_hash", sourceCategoryCopy("INVALID_HASH")
	case codes.DeadlineExceeded:
		return "timeout", sourceCategoryCopy("TIMEOUT")
	case codes.Canceled:
		return "cancelled", sourceCategoryCopy("CANCELLED")
	case codes.Unavailable:
		return "source_unreachable", "The source peer is unreachable right now."
	default:
		return "source_unreachable", "The source peer is unreachable, or it rejected the handshake."
	}
}

func containsCategoryToken(message, token string) bool {
	idx := strings.Index(message, token)
	for idx >= 0 {
		beforeOK := idx == 0 || !isCategoryWordByte(message[idx-1])
		after := idx + len(token)
		afterOK := after >= len(message) || !isCategoryWordByte(message[after])
		if beforeOK && afterOK {
			return true
		}
		next := strings.Index(message[idx+1:], token)
		if next < 0 {
			break
		}
		idx = idx + 1 + next
	}
	return false
}

func isCategoryWordByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// sourceCategoryCopy is the single source of truth for requester-facing error
// copy. It never interpolates provider detail.
func sourceCategoryCopy(category string) string {
	switch strings.ToUpper(strings.TrimSpace(category)) {
	case "":
		return ""
	case "UNAUTHORIZED":
		return "The source peer could not verify this device (certificate or clock)."
	case "POLICY_DENIED":
		return "The source peer does not accept requests from this account (allowlist)."
	case "QUOTA_EXCEEDED":
		return "This account hit the source peer's per-requester quota."
	case "BUDGET_EXHAUSTED":
		return "The source peer reached its daily provider budget."
	case "INVALID_HASH":
		return "The torrent hash was rejected."
	case "INVALID_METAINFO":
		return "The requested file did not match the torrent."
	case "METAINFO_UNAVAILABLE":
		return "No verified torrent metadata is available for this file, so the source peer cannot fetch or share it."
	case "UNVERIFIED":
		return "The source peer fetched the file but could not verify it against the torrent, so it is not shared."
	case "INTERRUPTED":
		return "The source peer restarted and lost this request."
	case "ALREADY_TERMINAL":
		return "This request already finished."
	case "NOT_CANCELLABLE":
		return "This request can no longer be cancelled."
	case "UNSUPPORTED":
		return "This peerpolisd version does not support this action."
	case "FILE_TOO_LARGE":
		return "The file is above the source peer's size limit."
	case "QUEUE_FULL":
		return "The source peer's queue is full."
	case "SOURCE_OWNER_OFFLINE":
		return "The source peer's client is not running right now."
	case "PROVIDER_UNAVAILABLE":
		return "The source peer could not fetch this file through its provider."
	case "PROVIDER_RATE_LIMITED":
		return "The source peer's provider is rate-limiting requests."
	case "PROVIDER_NO_CACHE":
		return "The source peer's provider does not have this file."
	case "TIMEOUT":
		return "The request timed out."
	case "CANCELLED":
		return "The request was cancelled."
	case "INTERNAL":
		return "The source peer could not complete the request."
	default:
		return "The source peer could not complete the request."
	}
}

func formatDebridSourceState(state pbv1.DebridSourceState) string {
	return strings.TrimPrefix(state.String(), "DEBRID_SOURCE_STATE_")
}

func isHexString(raw string) bool {
	_, err := hex.DecodeString(raw)
	return err == nil
}

func newSourcePeerID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("sp_%d", time.Now().UnixNano())
	}
	return "sp_" + hex.EncodeToString(b[:])
}

func firstNonZero(v, fallback int64) int64 {
	if v > 0 {
		return v
	}
	return fallback
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
