package resolvers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// DebridCloudRuntime is the effective, validated cloud settings view.
type DebridCloudRuntime struct {
	Enabled                bool
	Mode                   string
	MaxConcurrentJobs      int
	PerProviderCap         int
	AutoDownloadAfterCache bool
}

// CloudInspectRequest is the inspection seam input.
type CloudInspectRequest struct {
	InfoHash  string
	MagnetURI string
	TimeoutMS uint32
}

// CloudInspectResult is the inspection seam output (torrent indexes, source trackers).
type CloudInspectResult struct {
	InfoHash string
	Name     string
	Trackers []string
	Files    []DebridFileEntry
}

// DebridCloudJobLedger is the narrow persistence surface used by the manager.
type DebridCloudJobLedger interface {
	Create(ctx context.Context, job library.DebridCloudJob) (library.DebridCloudJob, bool, error)
	Get(ctx context.Context, jobID string) (library.DebridCloudJob, error)
	FindByProviderHash(ctx context.Context, providerID, infoHash string) (library.DebridCloudJob, bool, error)
	FindActiveByHash(ctx context.Context, infoHash string) (library.DebridCloudJob, bool, error)
	ListByHash(ctx context.Context, infoHash string) ([]library.DebridCloudJob, error)
	List(ctx context.Context, f library.DebridCloudJobFilter) ([]library.DebridCloudJob, error)
	Counts(ctx context.Context) (library.DebridCloudCounts, error)
	CountsByProvider(ctx context.Context) (map[string]library.DebridCloudCounts, error)
	CountActive(ctx context.Context, providerID string) (int, error)
	ClaimQueued(ctx context.Context, providerID string) (library.DebridCloudJob, bool, error)
	DueDownloads(ctx context.Context, providerID string, now int64, limit int) ([]library.DebridCloudJob, error)
	MarkSubmitted(ctx context.Context, jobID, remoteID string, progress int, fileCount int, files []library.DebridCloudFile) error
	MarkSubmittedWithPollDelay(ctx context.Context, jobID, remoteID string, progress int, fileCount int, files []library.DebridCloudFile, pollDelaySeconds int64) error
	UpdateSelectedFiles(ctx context.Context, jobID string, files []library.DebridCloudFile) error
	UpdateProgress(ctx context.Context, p library.DebridCloudProgress) error
	SetWaitReason(ctx context.Context, jobID, reason string, nextPollAt int64) error
	RecordSubmitFailure(ctx context.Context, jobID string, nextPollAt int64) (int, error)
	RecordPollFailure(ctx context.Context, jobID string, nextPollAt int64) (int, error)
	SetStatus(ctx context.Context, jobID, status, code, text string) error
	SetHandoff(ctx context.Context, jobID, state, code, scopeKey string) error
	AddOpenTransfer(ctx context.Context, jobID, transferID string) error
	ClearOpenTransfers(ctx context.Context, jobID string) error
	HasOtherActiveHash(ctx context.Context, infoHash, exceptJobID string) (bool, error)
	Delete(ctx context.Context, jobID string) (bool, error)
	SweepTerminal(ctx context.Context, olderThan int64) (int, error)
	PruneOldestTerminal(ctx context.Context, maxRows int) (int, error)
}

// CloudTrackFile binds a catalog track to a matched torrent file.
type CloudTrackFile struct {
	Track   library.DebridCloudTrack
	File    DebridFileEntry
	Score   float64
	Matched bool
}

// CloudHandoffRequest is delivered to the app sink after a ready job is matched.
type CloudHandoffRequest struct {
	Job      DebridCloudJobRef
	Tracks   []library.DebridCloudTrack
	Matched  []CloudTrackFile
	Trackers []string
}

// CloudHandoffResult reports what the sink started.
type CloudHandoffResult struct {
	TransferIDs  []string
	PinnedTracks int
	AlbumScopeID string
}

// CloudHandoffSink starts a full-album download for a ready job.
type CloudHandoffSink interface {
	HandoffReady(ctx context.Context, req CloudHandoffRequest) (CloudHandoffResult, error)
}

// CloudMappingSink receives cloud job state for the UI M32 album/content mapping.
// Implementations must be non-blocking and must never persist provider secrets.
type CloudMappingSink interface {
	OnCloudJob(ctx context.Context, job library.DebridCloudJob)
	OnCloudJobDeleted(ctx context.Context, job library.DebridCloudJob)
}

// ErrCloudHandoffBusy tells the manager to retry the handoff later.
var ErrCloudHandoffBusy = errors.New("debrid cloud handoff is busy")

// CloudHandoffError carries a stable handoff error code.
type CloudHandoffError struct {
	Code string
	Err  error
}

func (e *CloudHandoffError) Error() string {
	if e == nil {
		return "debrid cloud handoff failed"
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "debrid cloud handoff failed: " + e.Code
}

func (e *CloudHandoffError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// DebridCloudJobRef is the secret-free job projection used by the resolver/sink.
type DebridCloudJobRef struct {
	JobID           string
	ProviderID      string
	InfoHash        string
	InfoHashV2      string
	AlbumMBID       string
	RemoteTorrentID string
	Status          string
	ProgressPercent int
	SelectedFiles   []DebridFileEntry
}

// CloudCancelResult is the command-facing cancel outcome.
type CloudCancelResult struct {
	JobID                   string
	RemoteDeleted           bool
	RemoteDeleteError       string
	ClosedTransfers         int
	SharedTransfersRetained int
	Warnings                []string
}

// CloudDeleteResult is the command-facing delete outcome.
type CloudDeleteResult struct {
	JobID             string
	RemoteDeleted     bool
	RemoteDeleteError string
}

// CloudJobStatusResult is the command-facing status outcome.
type CloudJobStatusResult struct {
	Job            library.DebridCloudJob
	ProviderStatus string
	LiveChecked    bool
}

// CloudSubmitJobRequest is the command-facing submit input.
type CloudSubmitJobRequest struct {
	ProviderID             string
	InfoHash               string
	InfoHashV2             string
	AlbumMBID              string
	AlbumTitle             string
	ArtistName             string
	Tracks                 []library.DebridCloudTrack
	AutoDownloadAfterCache bool
	// UI M32: queue fairness and album mapping. These are internal fields; no
	// command payload can set them directly.
	Origin        string
	AlbumKey      string
	MappingID     string
	ScopeFiles    []library.DebridCloudFile
	AllowRecreate bool
	// CacheAll (UI M58) is the caller's explicit intent to cache every audio file
	// in the torrent. Without it ScopeFiles must name the files to cache, so a
	// discography can never be cached whole just because nobody supplied a scope.
	CacheAll bool
	// ScopeMode (UI M92.1) lets the caller defer album scoping to the scheduler
	// ("match_album" resolves the album's files from local cache/inspect or the
	// provider's own file list).
	ScopeMode string
}

// DebridCloudDeps wires the manager.
type DebridCloudDeps struct {
	Store          DebridCloudJobLedger
	Providers      func() []DebridProvider
	Settings       func() DebridCloudRuntime
	Metrics        *DebridMetrics
	Logger         *slog.Logger
	Inspect        func(ctx context.Context, req CloudInspectRequest) (CloudInspectResult, error)
	Emit           func(eventType string, payload any)
	ActiveTransfer func(transferID string) bool
	// CloseTransfer closes one daemon transfer (drop_cache=false). nil disables closing.
	CloseTransfer func(ctx context.Context, transferID string) bool
	// CancelHandoffScope cancels the offline scope owned by a job (app callback).
	CancelHandoffScope func(jobID, scopeKey string)
	// Mapping receives job state changes for UI M32 album/content mappings.
	// nil disables mapping notifications (resolver-only tests).
	Mapping        CloudMappingSink
	Persister      DebridMetricsPersister
	Handoff        CloudHandoffSink
	Now            func() time.Time
	Rand           func() float64
	TickEvery      time.Duration
	ReconcileEvery time.Duration
	CallTimeout    time.Duration
}

// DebridCloudManager owns every provider-side torrent. One goroutine, DB-backed queue.
type DebridCloudManager struct {
	deps DebridCloudDeps

	mu             sync.Mutex
	registry       *DebridProviderRegistry
	started        bool
	cancel         context.CancelFunc
	done           chan struct{}
	kick           chan struct{}
	authUntil      map[string]time.Time
	lastEmit       map[string]time.Time
	lastStatus     map[string]time.Time
	reconcile      time.Time
	handoffRetries map[string]int
}

// NewDebridCloudManager creates the scheduler.
func NewDebridCloudManager(deps DebridCloudDeps) *DebridCloudManager {
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	if deps.Rand == nil {
		deps.Rand = rand.Float64
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.TickEvery <= 0 {
		deps.TickEvery = time.Second
	}
	if deps.ReconcileEvery <= 0 {
		deps.ReconcileEvery = 15 * time.Minute
	}
	if deps.CallTimeout <= 0 {
		deps.CallTimeout = 15 * time.Second
	}
	return &DebridCloudManager{
		deps:           deps,
		kick:           make(chan struct{}, 1),
		authUntil:      make(map[string]time.Time),
		lastEmit:       make(map[string]time.Time),
		lastStatus:     make(map[string]time.Time),
		handoffRetries: make(map[string]int),
	}
}

// SetRegistry rebinds the shared provider registry.
func (m *DebridCloudManager) SetRegistry(reg *DebridProviderRegistry) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.registry = reg
	m.mu.Unlock()
}

func (m *DebridCloudManager) providers() []DebridProvider {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	reg := m.registry
	m.mu.Unlock()
	if reg == nil {
		if m.deps.Providers != nil {
			return m.deps.Providers()
		}
		return nil
	}
	return reg.Providers()
}

// Start launches the single scheduler goroutine.
func (m *DebridCloudManager) Start(ctx context.Context) {
	if m == nil || m.deps.Store == nil {
		return
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.started = true
	m.cancel = cancel
	m.done = make(chan struct{})
	m.mu.Unlock()

	go func() {
		defer close(m.done)
		ticker := time.NewTicker(m.deps.TickEvery)
		defer ticker.Stop()
		flushTicker := time.NewTicker(30 * time.Second)
		defer flushTicker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				m.Tick(runCtx)
			case <-m.kick:
				m.Tick(runCtx)
			case <-flushTicker.C:
				if m.deps.Metrics != nil && m.deps.Persister != nil {
					_ = m.deps.Metrics.Flush(runCtx, m.deps.Persister)
				}
			}
		}
	}()
}

// Stop cancels the loop and waits for it.
func (m *DebridCloudManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	cancel := m.cancel
	done := m.done
	started := m.started
	m.started = false
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if started && done != nil {
		<-done
	}
}

// Kick requests an immediate tick.
func (m *DebridCloudManager) Kick() {
	if m == nil {
		return
	}
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// ClearAuthCooldown clears a provider cooldown after a successful test.
func (m *DebridCloudManager) ClearAuthCooldown(providerID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.authUntil, providerID)
	m.mu.Unlock()
	m.Kick()
}

// OnProviderRemoved fails active jobs whose provider disappeared.
func (m *DebridCloudManager) OnProviderRemoved(providerID string) {
	if m == nil || m.deps.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, listErr := m.deps.Store.List(ctx, library.DebridCloudJobFilter{ProviderID: providerID, Limit: 200})
	if listErr == nil && len(rows) == 200 {
		// One extra page covers the configured active cap for one provider.
		if more, err := m.deps.Store.List(ctx, library.DebridCloudJobFilter{ProviderID: providerID, Limit: 200, Offset: 200}); err == nil {
			rows = append(rows, more...)
		}
	}
	if listErr != nil {
		return
	}
	for _, j := range rows {
		if j.Status == library.DebridCloudQueued || j.Status == library.DebridCloudDownloading || j.Status == library.DebridCloudReady {
			_ = m.deps.Store.SetStatus(ctx, j.JobID, library.DebridCloudError, "provider_removed", "The Debrid provider was removed.")
			m.emit(j.JobID, "error")
		}
	}
}

// Submit creates a job from the command layer (no network work).
func (m *DebridCloudManager) Submit(ctx context.Context, req CloudSubmitJobRequest) (library.DebridCloudJob, bool, error) {
	if m == nil || m.deps.Store == nil {
		return library.DebridCloudJob{}, false, errors.New("debrid cloud manager is not initialized")
	}
	runtime := m.runtime()
	if !runtime.Enabled {
		return library.DebridCloudJob{}, false, errCloudDisabled
	}
	providers := m.providers()
	if len(providers) == 0 {
		return library.DebridCloudJob{}, false, errCloudNoProvider
	}
	infoHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if len(infoHash) != 40 {
		return library.DebridCloudJob{}, false, errors.New("a v1 info hash is required")
	}
	// UI M58: a submit must say what it is caching. Without an explicit file scope
	// (or the explicit "cache every audio file" intent) a discography torrent would
	// be cached whole, which is exactly the defect this milestone closes.
	// UI M92.1: "match_album" defers the album file selection to the scheduler
	// (local cache/inspect first, then the provider's own file list) and still
	// never blindly caches a discography.
	req.ScopeFiles = normalizeCloudScopeFiles(req.ScopeFiles)
	scopeMode := library.NormalizeDebridCloudScopeMode(req.ScopeMode)
	switch {
	case len(req.ScopeFiles) > 0:
		scopeMode = library.DebridCloudScopeExplicit
	case req.CacheAll:
		scopeMode = library.DebridCloudScopeAll
		req.ScopeFiles = nil
	case scopeMode == library.DebridCloudScopeMatchAlbum:
		if len(req.Tracks) == 0 {
			return library.DebridCloudJob{}, false, errCloudScopeRequired
		}
		req.ScopeFiles = nil
		req.CacheAll = false
	default:
		return library.DebridCloudJob{}, false, errCloudScopeRequired
	}
	providerID := strings.TrimSpace(req.ProviderID)
	var provider DebridProvider
	for _, p := range providers {
		if providerID == "" || p.ID() == providerID {
			if _, ok := DebridCloudProviderFor(p); !ok {
				continue
			}
			if providerID != "" {
				provider = p
				break
			}
			if provider == nil {
				provider = p
			}
		}
	}
	if provider == nil {
		return library.DebridCloudJob{}, false, errCloudNoProvider
	}
	active, err := m.deps.Store.CountActive(ctx, "")
	if err != nil {
		return library.DebridCloudJob{}, false, err
	}
	if active >= 200 {
		return library.DebridCloudJob{}, false, errCloudQueueFull
	}
	activeProvider, err := m.deps.Store.CountActive(ctx, provider.ID())
	if err != nil {
		return library.DebridCloudJob{}, false, err
	}
	if activeProvider >= 50 {
		return library.DebridCloudJob{}, false, errCloudQueueFull
	}
	origin := normalizeCloudOrigin(req.Origin)
	// UI M92.1: an explicit user submission ("Download via Debrid") honors its own
	// auto_download_after_cache intent; only background origins (playback auto /
	// local warm) are gated by the global setting.
	autoDownload := req.AutoDownloadAfterCache
	if origin != library.DebridCloudOriginUser {
		autoDownload = req.AutoDownloadAfterCache && runtime.AutoDownloadAfterCache
	}
	job := library.DebridCloudJob{
		ProviderID:             provider.ID(),
		Origin:                 origin,
		AlbumKey:               strings.TrimSpace(req.AlbumKey),
		MappingID:              strings.TrimSpace(req.MappingID),
		AlbumMBID:              strings.TrimSpace(req.AlbumMBID),
		AlbumTitle:             strings.TrimSpace(req.AlbumTitle),
		ArtistName:             strings.TrimSpace(req.ArtistName),
		InfoHash:               infoHash,
		InfoHashV2:             strings.ToLower(strings.TrimSpace(req.InfoHashV2)),
		Status:                 library.DebridCloudQueued,
		Tracklist:              req.Tracks,
		SelectedFiles:          req.ScopeFiles,
		ScopeMode:              scopeMode,
		AutoDownloadAfterCache: autoDownload,
	}
	created, isNew, err := m.deps.Store.Create(ctx, job)
	if err != nil {
		return library.DebridCloudJob{}, false, err
	}
	if !isNew && req.AllowRecreate && (created.Status == library.DebridCloudError || created.Status == library.DebridCloudCanceled) {
		if _, delErr := m.deps.Store.Delete(ctx, created.JobID); delErr != nil {
			return library.DebridCloudJob{}, false, delErr
		}
		created, isNew, err = m.deps.Store.Create(ctx, job)
		if err != nil {
			return library.DebridCloudJob{}, false, err
		}
	}
	// (provider_id, info_hash) is unique, so a second album of the same discography
	// resolves to the existing job. Reuse it only when it already covers the files
	// being requested; never silently answer with a narrower selection.
	if !isNew && !cloudScopeCoversJob(created, req, scopeMode) {
		return created, false, &CloudScopeConflictError{
			JobID: created.JobID, AlbumTitle: created.AlbumTitle, AlbumMBID: created.AlbumMBID,
		}
	}
	m.Kick()
	return created, isNew, nil
}

var (
	errCloudQueueFull     = errors.New("debrid cloud job queue is full")
	errCloudNoProvider    = errors.New("no cloud-capable debrid provider is available")
	errCloudDisabled      = errors.New("debrid is disabled")
	errCloudScopeRequired = errors.New("a file scope is required to cache this torrent")
)

// MaxCloudScopeFiles bounds the explicit file selection a single cloud job may
// carry. A discography album is tens of files; the cap only stops abuse.
const MaxCloudScopeFiles = 500

// normalizeCloudScopeFiles drops invalid/duplicate indices, preserving order and
// applying MaxCloudScopeFiles.
func normalizeCloudScopeFiles(files []library.DebridCloudFile) []library.DebridCloudFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]library.DebridCloudFile, 0, len(files))
	seen := make(map[int32]bool, len(files))
	for _, f := range files {
		if f.Index < 0 || seen[f.Index] {
			continue
		}
		seen[f.Index] = true
		out = append(out, f)
		if len(out) >= MaxCloudScopeFiles {
			break
		}
	}
	return out
}

// cloudScopeCovers reports whether an existing job's selection covers the
// requested one. An empty existing selection means the job caches every audio
// file, so it covers any subset; an empty requested selection means "cache all"
// and is only covered by another cache-all job.
func cloudScopeCovers(existing, requested []library.DebridCloudFile) bool {
	if len(existing) == 0 {
		return true
	}
	if len(requested) == 0 {
		return false
	}
	have := make(map[int32]bool, len(existing))
	for _, f := range existing {
		have[f.Index] = true
	}
	for _, f := range requested {
		if !have[f.Index] {
			return false
		}
	}
	return true
}

// cloudScopeCoversJob decides whether an existing (provider_id, info_hash) job
// may be reused for a new submit (UI M92.1). A cache-all job covers any request.
// A deferred "match_album" job is reusable only for the same album; otherwise a
// different album of the same discography must fail with a conflict instead of
// silently answering with another album's selection.
func cloudScopeCoversJob(existing library.DebridCloudJob, req CloudSubmitJobRequest, reqScopeMode string) bool {
	if existing.ScopeMode == library.DebridCloudScopeAll ||
		(existing.ScopeMode == library.DebridCloudScopeLegacy && len(existing.SelectedFiles) == 0) {
		return true
	}
	if existing.ScopeMode == library.DebridCloudScopeMatchAlbum {
		if cloudSameAlbum(existing, req) {
			return true
		}
		if reqScopeMode == library.DebridCloudScopeExplicit && len(existing.SelectedFiles) > 0 {
			return cloudScopeCovers(existing.SelectedFiles, req.ScopeFiles)
		}
		return false
	}
	if reqScopeMode == library.DebridCloudScopeMatchAlbum {
		return cloudSameAlbum(existing, req)
	}
	return cloudScopeCovers(existing.SelectedFiles, req.ScopeFiles)
}

// cloudSameAlbum reports whether two submissions refer to the same album: a
// matching non-empty AlbumMBID, otherwise equal normalized title and artist.
func cloudSameAlbum(existing library.DebridCloudJob, req CloudSubmitJobRequest) bool {
	existingMBID := strings.TrimSpace(existing.AlbumMBID)
	reqMBID := strings.TrimSpace(req.AlbumMBID)
	if existingMBID != "" && reqMBID != "" {
		return strings.EqualFold(existingMBID, reqMBID)
	}
	norm := func(raw string) string {
		return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(raw))), " ")
	}
	titleA, titleB := norm(existing.AlbumTitle), norm(req.AlbumTitle)
	if titleA == "" || titleA != titleB {
		return false
	}
	return norm(existing.ArtistName) == norm(req.ArtistName)
}

// ErrCloudScopeRequired reports that a submit did not name the files to cache.
func ErrCloudScopeRequired() error { return errCloudScopeRequired }

// CloudScopeConflictError reports that the torrent is already cached on the same
// provider with a selection that does not cover the requested files.
type CloudScopeConflictError struct {
	JobID      string
	AlbumTitle string
	AlbumMBID  string
}

func (e *CloudScopeConflictError) Error() string {
	title := strings.TrimSpace(e.AlbumTitle)
	if title == "" {
		return "debrid cloud: torrent already cached with a different file selection"
	}
	return "debrid cloud: torrent already cached for " + title
}

// AsCloudScopeConflict unwraps a CloudScopeConflictError.
func AsCloudScopeConflict(err error) (*CloudScopeConflictError, bool) {
	var target *CloudScopeConflictError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// ErrCloudNoProvider reports that no eligible provider exists.
func ErrCloudNoProvider() error { return errCloudNoProvider }

// ErrCloudDisabled reports that Debrid is globally disabled.
func ErrCloudDisabled() error { return errCloudDisabled }

// ListJobs returns jobs for the command layer.
func (m *DebridCloudManager) ListJobs(ctx context.Context, f library.DebridCloudJobFilter) ([]library.DebridCloudJob, error) {
	if m == nil || m.deps.Store == nil {
		return nil, errors.New("debrid cloud manager is not initialized")
	}
	return m.deps.Store.List(ctx, f)
}

// Job returns one job.
func (m *DebridCloudManager) Job(ctx context.Context, jobID string) (library.DebridCloudJob, error) {
	if m == nil || m.deps.Store == nil {
		return library.DebridCloudJob{}, errors.New("debrid cloud manager is not initialized")
	}
	return m.deps.Store.Get(ctx, jobID)
}

func (m *DebridCloudManager) runtime() DebridCloudRuntime {
	if m.deps.Settings == nil {
		return DebridCloudRuntime{Enabled: true, Mode: "manual", MaxConcurrentJobs: 2, PerProviderCap: 1}
	}
	rt := m.deps.Settings()
	if rt.Mode == "" {
		rt.Mode = "manual"
	}
	if rt.MaxConcurrentJobs <= 0 {
		rt.MaxConcurrentJobs = 2
	}
	if rt.PerProviderCap <= 0 {
		rt.PerProviderCap = 1
	}
	return rt
}

func (m *DebridCloudManager) emit(jobID, event string) {
	if m == nil || m.deps.Emit == nil {
		return
	}
	now := m.deps.Now()
	m.mu.Lock()
	last := m.lastEmit[jobID]
	terminal := event == "ready" || event == "error" || event == "canceled" || event == "deleted" || event == "stalled"
	if !terminal && now.Sub(last) < time.Second {
		m.mu.Unlock()
		return
	}
	m.lastEmit[jobID] = now
	m.mu.Unlock()
	m.deps.Emit("debrid.cloud.updated", map[string]any{
		"event": event, "job_id": jobID, "at_unix": now.Unix(),
	})
}

// Tick performs one scheduler iteration. Exported for deterministic tests.
func (m *DebridCloudManager) Tick(ctx context.Context) {
	if m == nil || m.deps.Store == nil || ctx == nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	rt := m.runtime()
	now := m.deps.Now()
	if m.reconcile.IsZero() || now.Sub(m.reconcile) >= m.deps.ReconcileEvery {
		m.reconcile = now
		m.reconcileProviders(ctx)
	}
	for _, p := range m.providers() {
		if ctx.Err() != nil {
			return
		}
		if m.inAuthCooldown(p.ID()) {
			continue
		}
		cloudProvider, ok := DebridCloudProviderFor(p)
		if !ok {
			continue
		}
		// Poll due downloads first (they already own a slot).
		due, err := m.deps.Store.DueDownloads(ctx, p.ID(), now.Unix(), rt.PerProviderCap)
		if err == nil {
			for _, job := range due {
				if ctx.Err() != nil {
					return
				}
				m.pollJob(ctx, cloudProvider, job)
			}
		}
		// Fill free slots.
		counts, err := m.deps.Store.CountsByProvider(ctx)
		if err != nil {
			continue
		}
		globalCounts, err := m.deps.Store.Counts(ctx)
		if err != nil {
			continue
		}
		free := rt.MaxConcurrentJobs - globalCounts.Downloading
		providerFree := rt.PerProviderCap - counts[p.ID()].Downloading
		if providerFree < free {
			free = providerFree
		}
		for i := 0; i < free; i++ {
			job, ok, err := m.deps.Store.ClaimQueued(ctx, p.ID())
			if err != nil || !ok {
				break
			}
			if strings.TrimSpace(job.RemoteTorrentID) != "" {
				m.pollJob(ctx, cloudProvider, job)
			} else {
				m.submitJob(ctx, cloudProvider, job)
			}
		}
	}
	m.processHandoff(ctx)
}

func (m *DebridCloudManager) inAuthCooldown(providerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.authUntil[providerID]
	return ok && m.deps.Now().Before(until)
}

func (m *DebridCloudManager) setAuthCooldown(providerID string) {
	m.mu.Lock()
	m.authUntil[providerID] = m.deps.Now().Add(30 * time.Minute)
	m.mu.Unlock()
}

func (m *DebridCloudManager) backoff(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	base := 15 * time.Second
	for i := 1; i < failures && i < 6; i++ {
		base *= 2
	}
	if base > 300*time.Second {
		base = 300 * time.Second
	}
	jitter := 1 + (m.deps.Rand()*2-1)*0.2
	return time.Duration(float64(base) * jitter)
}

func (m *DebridCloudManager) submitJob(ctx context.Context, cp DebridCloudProvider, job library.DebridCloudJob) {
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	// UI M92.1: bound the local BEP 9 probe to 8 seconds when the job can still
	// be submitted provider-side; zero-peer torrents must never block Debrid.
	scopeMode := library.NormalizeDebridCloudScopeMode(job.ScopeMode)
	inspectTimeout := 25 * time.Second
	if scopeMode == library.DebridCloudScopeExplicit || scopeMode == library.DebridCloudScopeAll || scopeMode == library.DebridCloudScopeMatchAlbum {
		inspectTimeout = 8 * time.Second
	}
	inspectCtx, inspectCancel := context.WithTimeout(ctx, inspectTimeout)
	inspect, err := m.inspect(inspectCtx, job)
	inspectCancel()
	if err != nil {
		switch {
		case errors.Is(err, daemon.ErrNotConnected):
			_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudQueued, "", "")
			_ = m.deps.Store.SetWaitReason(ctx, job.JobID, "daemon_offline", m.deps.Now().Add(30*time.Second).Unix())
			return
		case isDaemonUnsupported(err):
			_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "daemon_unsupported", "This peerpolisd build cannot inspect torrents.")
			m.emit(job.JobID, "error")
			return
		}
		// The daemon is connected but local BEP 9 failed (0 peers / timeout).
		// Debrid exists to cache exactly such torrents, so fall back to a
		// provider-side submission when the scope is known or provider-resolvable.
		switch {
		case scopeMode == library.DebridCloudScopeExplicit || (scopeMode == library.DebridCloudScopeLegacy && len(job.SelectedFiles) > 0):
			m.submitProviderSide(ctx, callCtx, cp, job, cloudFilesToEntries(job.SelectedFiles), true, 5)
			return
		case scopeMode == library.DebridCloudScopeMatchAlbum || scopeMode == library.DebridCloudScopeAll:
			// Submit the magnet only; pollJob resolves the provider's file list.
			m.submitProviderSide(ctx, callCtx, cp, job, nil, false, 2)
			return
		default:
			_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudQueued, "", "")
			attempts, recErr := m.deps.Store.RecordSubmitFailure(ctx, job.JobID, m.deps.Now().Add(m.backoff(1)).Unix())
			if recErr == nil && attempts >= 5 {
				_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_unavailable", "The provider could not be reached.")
				m.emit(job.JobID, "error")
			}
			return
		}
	}
	audio := cloudAudioFiles(inspect.Files, 15000)
	switch scopeMode {
	case library.DebridCloudScopeAll:
		// Explicit full-discography cache: every audio file is intended.
	case library.DebridCloudScopeMatchAlbum:
		selected, rerr := ResolveAlbumCloudFiles(inspect.Files, inspect.Name, job.AlbumTitle, job.ArtistName, job.AlbumTitle, job.Tracklist)
		if rerr != nil {
			m.failScopeResolution(ctx, job, cp, rerr, false)
			return
		}
		audio = selected
	default:
		if len(job.SelectedFiles) == 0 {
			// UI M58: a legacy queued row (or a job created without an explicit scope)
			// must never select a whole discography. Selecting every audio file is only
			// equivalent to "the album" when the torrent holds no more audio files than
			// the tracks we were asked to cache; otherwise fail closed and ask the user.
			if len(job.Tracklist) == 0 || len(audio) > len(job.Tracklist) {
				_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "scope_required",
					"This torrent holds more audio files than the album. Choose the album files or cache the full discography explicitly.")
				m.emit(job.JobID, "error")
				m.notifyMapping(ctx, job.JobID)
				return
			}
		}
		audio = filterCloudAudioByScope(audio, job.SelectedFiles)
	}
	if len(audio) == 0 {
		code, text := "no_audio_files", "The torrent contains no supported audio files."
		if len(job.SelectedFiles) > 0 && scopeMode != library.DebridCloudScopeAll {
			code, text = "cloud_file_unmapped", "The provider files do not match the torrent."
		}
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, code, text)
		m.emit(job.JobID, "error")
		m.notifyMapping(ctx, job.JobID)
		return
	}
	m.submitProviderSide(ctx, callCtx, cp, job, audio, true, 5)
}

// submitProviderSide submits the magnet to the Debrid provider with an optional
// audio selection, persists the remote torrent id and records the submission.
// A short poll delay (2 s) makes pollJob resolve a provider-side file list
// immediately for jobs submitted without a locally known selection.
func (m *DebridCloudManager) submitProviderSide(
	ctx context.Context, callCtx context.Context, cp DebridCloudProvider,
	job library.DebridCloudJob, audio []DebridFileEntry, selectAudio bool, pollDelaySeconds int64,
) {
	magnet := buildHybridMagnetURI(job.InfoHash, job.InfoHashV2, firstNonEmpty(job.AlbumTitle, job.ArtistName), nil)
	status, err := cp.SubmitCloudTorrent(callCtx, CloudSubmitRequest{
		ProviderID: job.ProviderID, InfoHashV1: job.InfoHash, InfoHashV2: job.InfoHashV2,
		MagnetURI: magnet, AudioFiles: audio, SelectAudio: selectAudio,
	})
	if err != nil {
		m.handleProviderError(ctx, job, err, true)
		return
	}
	files := make([]library.DebridCloudFile, 0, len(audio))
	for _, f := range audio {
		files = append(files, library.DebridCloudFile{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
	}
	if err := m.deps.Store.MarkSubmittedWithPollDelay(ctx, job.JobID, status.TorrentID, status.ProgressPercent, len(audio), files, pollDelaySeconds); err != nil {
		return
	}
	m.deps.Metrics.RecordCloud(job.ProviderID, "submitted")
	m.notifyMapping(ctx, job.JobID)
	m.emit(job.JobID, "created")
	if status.Phase == CloudPhaseReady {
		m.markReady(ctx, job, status)
	}
}

// failScopeResolution records a truthful terminal error when a provider-side
// file list cannot be scoped to the requested album, and best-effort deletes the
// waiting remote torrent so it does not linger on the user's account.
func (m *DebridCloudManager) failScopeResolution(ctx context.Context, job library.DebridCloudJob, cp DebridCloudProvider, err error, deleteRemote bool) {
	code := "no_album_in_discography"
	text := "This discography does not contain this album's tracks."
	if errors.Is(err, ErrCloudNoAudioFiles) {
		code = "no_audio_files"
		text = "The torrent contains no supported audio files."
	}
	if deleteRemote && cp != nil && strings.TrimSpace(job.RemoteTorrentID) != "" {
		delCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = cp.DeleteCloudTorrent(delCtx, CloudTorrentRef{
			ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash,
		})
		cancel()
	}
	_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, code, text)
	m.notifyMapping(ctx, job.JobID)
	m.emit(job.JobID, "error")
}

func (m *DebridCloudManager) inspect(ctx context.Context, job library.DebridCloudJob) (CloudInspectResult, error) {
	if m.deps.Inspect == nil {
		return CloudInspectResult{}, daemon.ErrNotConnected
	}
	magnet := buildHybridMagnetURI(job.InfoHash, job.InfoHashV2, firstNonEmpty(job.AlbumTitle, job.ArtistName), nil)
	return m.deps.Inspect(ctx, CloudInspectRequest{InfoHash: job.InfoHash, MagnetURI: magnet, TimeoutMS: 20000})
}

func isDaemonUnsupported(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, daemon.ErrExternalStreamsUnsupported) {
		return true
	}
	_, ok := daemon.IsFeatureUnsupported(err)
	return ok
}

func (m *DebridCloudManager) handleProviderError(ctx context.Context, job library.DebridCloudJob, err error, submit bool) {
	switch {
	case errors.Is(err, ErrDebridAuth):
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_auth", "The provider rejected the stored credentials.")
		m.setAuthCooldown(job.ProviderID)
		m.emit(job.JobID, "error")
	case errors.Is(err, ErrDebridCloudUnsupported):
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "cloud_unsupported", "This provider does not support server-side caching.")
		m.emit(job.JobID, "error")
	case errors.Is(err, ErrDebridCloudNotFound):
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "remote_deleted", "The provider no longer has this torrent.")
		m.emit(job.JobID, "error")
	case errors.Is(err, ErrDebridCloudFileUnmapped):
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "cloud_file_unmapped", "The provider files do not match the torrent.")
		m.emit(job.JobID, "error")
	case isDebridRejected(err):
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_rejected", "The provider rejected this torrent.")
		m.emit(job.JobID, "error")
	case errors.Is(err, ErrDebridRateLimited):
		next := m.rateLimitedNext(err)
		if submit {
			_, _ = m.deps.Store.RecordSubmitFailure(ctx, job.JobID, next)
		} else {
			_, _ = m.deps.Store.RecordPollFailure(ctx, job.JobID, next)
		}
	case errors.Is(err, ErrDebridUnavailable):
		if submit {
			attempts, recErr := m.deps.Store.RecordSubmitFailure(ctx, job.JobID, m.deps.Now().Add(m.backoff(1)).Unix())
			if recErr == nil && attempts >= 5 {
				_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_unavailable", "The provider could not be reached.")
				m.emit(job.JobID, "error")
			}
		} else {
			failures, recErr := m.deps.Store.RecordPollFailure(ctx, job.JobID, m.deps.Now().Add(m.backoff(1)).Unix())
			if recErr == nil && failures >= 8 {
				_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_unavailable", "The provider could not be reached.")
				m.emit(job.JobID, "error")
			}
		}
	default:
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "internal", "The cloud cache job failed.")
		m.emit(job.JobID, "error")
	}
	m.notifyMapping(ctx, job.JobID)
}

func (m *DebridCloudManager) rateLimitedNext(err error) int64 {
	wait := 30 * time.Second
	var rl *DebridRateLimitError
	if errors.As(err, &rl) && rl.RetryAfter > 0 {
		wait = time.Duration(rl.RetryAfter) * time.Second
		if wait < 5*time.Second {
			wait = 5 * time.Second
		}
		if wait > 300*time.Second {
			wait = 300 * time.Second
		}
	}
	return m.deps.Now().Add(wait).Unix()
}

func (m *DebridCloudManager) pollJob(ctx context.Context, cp DebridCloudProvider, job library.DebridCloudJob) {
	callCtx, cancel := context.WithTimeout(ctx, m.deps.CallTimeout)
	defer cancel()
	refFor := func(j library.DebridCloudJob) CloudTorrentRef {
		return CloudTorrentRef{
			ProviderID: j.ProviderID, TorrentID: j.RemoteTorrentID, InfoHash: j.InfoHash,
			AudioFiles: cloudFilesToEntries(j.SelectedFiles),
		}
	}
	status, err := cp.GetCloudTorrentStatus(callCtx, refFor(job))
	if err != nil {
		m.handleProviderError(ctx, job, err, false)
		return
	}
	// UI M92.1: a deferred job ("match_album"/"all") had no local file list at
	// submit time. Resolve the selection from the provider's own file list,
	// persist it, and select it provider-side; re-poll once so an instant-cached
	// torrent transitions straight to ready.
	if len(job.SelectedFiles) == 0 && len(status.ProviderFiles) > 0 &&
		(job.ScopeMode == library.DebridCloudScopeMatchAlbum || job.ScopeMode == library.DebridCloudScopeAll) {
		var selected []DebridFileEntry
		var rerr error
		if job.ScopeMode == library.DebridCloudScopeAll {
			selected = cloudAudioFiles(status.ProviderFiles, 15000)
			if len(selected) == 0 {
				rerr = ErrCloudNoAudioFiles
			}
		} else {
			selected, rerr = ResolveAlbumCloudFiles(status.ProviderFiles, status.Name, job.AlbumTitle, job.ArtistName, job.AlbumTitle, job.Tracklist)
		}
		if rerr != nil {
			m.failScopeResolution(ctx, job, cp, rerr, true)
			return
		}
		cloudFiles := make([]library.DebridCloudFile, 0, len(selected))
		for _, f := range selected {
			cloudFiles = append(cloudFiles, library.DebridCloudFile{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
		}
		if err := m.deps.Store.UpdateSelectedFiles(ctx, job.JobID, cloudFiles); err != nil {
			m.handleProviderError(ctx, job, ErrDebridUnavailable, false)
			return
		}
		job.SelectedFiles = cloudFiles
		job.FileCount = len(cloudFiles)
		if status.NeedsSelection {
			if selector, ok := cp.(DebridCloudFileSelector); ok {
				if serr := selector.SelectCloudTorrentFiles(callCtx, refFor(job), selected); serr != nil {
					m.handleProviderError(ctx, job, serr, false)
					return
				}
				if refreshed, rerr := cp.GetCloudTorrentStatus(callCtx, refFor(job)); rerr == nil {
					status = refreshed
				}
			}
		}
	}
	switch status.Phase {
	case CloudPhaseReady:
		m.markReady(ctx, job, status)
	case CloudPhaseError:
		_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_rejected", "The provider reported a failure for this torrent.")
		m.notifyMapping(ctx, job.JobID)
		m.emit(job.JobID, "error")
	case CloudPhaseDownloading, CloudPhaseQueued:
		moved := status.ProgressPercent > job.ProgressPercent
		if err := m.deps.Store.UpdateProgress(ctx, library.DebridCloudProgress{
			JobID: job.JobID, Progress: status.ProgressPercent, Seeders: status.Seeders,
			SpeedBps: int64(status.SpeedBps), Moved: moved,
			NextPoll: m.deps.Now().Add(5 * time.Second).Unix(),
		}); err == nil {
			m.emit(job.JobID, "progress")
		}
	}
}

func (m *DebridCloudManager) markReady(ctx context.Context, job library.DebridCloudJob, status CloudTorrentStatus) {
	_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudReady, "", "")
	files := job.SelectedFiles
	if len(status.Files) > 0 {
		files = make([]library.DebridCloudFile, 0, len(status.Files))
		for _, f := range status.Files {
			files = append(files, library.DebridCloudFile{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
		}
	}
	if len(files) > 0 {
		// UI M92.1: an instant-ready submit only knows its remote id from status.
		_ = m.deps.Store.MarkSubmitted(ctx, job.JobID, firstNonEmpty(status.TorrentID, job.RemoteTorrentID), 100, len(files), files)
	}
	m.deps.Metrics.RecordCloud(job.ProviderID, "ready")
	if job.AutoDownloadAfterCache && m.deps.Handoff != nil {
		_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffQueued, "", "")
	}
	m.notifyMapping(ctx, job.JobID)
	m.emit(job.JobID, "ready")
	m.Kick()
}

func cloudFilesToEntries(files []library.DebridCloudFile) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for _, f := range files {
		out = append(out, DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
	}
	return out
}

// HashHasLiveTransfers reports whether any recorded transfer id for the hash is live.
func (m *DebridCloudManager) HashHasLiveTransfers(ctx context.Context, infoHash string) (bool, error) {
	if m == nil || m.deps.Store == nil || m.deps.ActiveTransfer == nil {
		return false, nil
	}
	jobs, err := m.deps.Store.ListByHash(ctx, infoHash)
	if err != nil {
		return false, err
	}
	for _, j := range jobs {
		for _, id := range j.OpenTransferIDs {
			if m.deps.ActiveTransfer(id) {
				return true, nil
			}
		}
	}
	return false, nil
}

// Cancel stops a job, deletes the provider torrent and closes owned transfers.
func (m *DebridCloudManager) Cancel(ctx context.Context, jobID string) (CloudCancelResult, error) {
	result := CloudCancelResult{JobID: jobID}
	if m == nil || m.deps.Store == nil {
		return result, errors.New("debrid cloud manager is not initialized")
	}
	job, err := m.deps.Store.Get(ctx, jobID)
	if err != nil {
		return result, err
	}
	if job.Status != library.DebridCloudQueued && job.Status != library.DebridCloudDownloading && job.Status != library.DebridCloudReady {
		return result, errCloudInvalidState
	}
	if job.Status == library.DebridCloudReady && job.HandoffState != library.DebridCloudHandoffQueued && job.HandoffState != library.DebridCloudHandoffRunning {
		live, liveErr := m.HashHasLiveTransfers(ctx, job.InfoHash)
		if liveErr != nil {
			return result, liveErr
		}
		if live {
			return result, errCloudTransferActive
		}
	}
	if job.HandoffScopeKey != "" && (job.HandoffState == library.DebridCloudHandoffQueued || job.HandoffState == library.DebridCloudHandoffRunning || job.HandoffState == library.DebridCloudHandoffDone) {
		m.cancelHandoffScope(job)
	}
	_ = m.deps.Store.SetStatus(ctx, jobID, library.DebridCloudCanceled, "", "")
	m.deps.Metrics.RecordCloud(job.ProviderID, "canceled")
	m.notifyMapping(ctx, jobID)
	m.emit(jobID, "canceled")
	if strings.TrimSpace(job.RemoteTorrentID) != "" {
		if cp, ok := m.providerByID(job.ProviderID); ok {
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := cp.DeleteCloudTorrent(callCtx, CloudTorrentRef{ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash})
			cancel()
			if err != nil {
				result.RemoteDeleteError = "provider_unavailable"
			} else {
				result.RemoteDeleted = true
			}
		}
	}
	shared, _ := m.deps.Store.HasOtherActiveHash(ctx, job.InfoHash, jobID)
	if !shared && job.HandoffState != library.DebridCloudHandoffDone {
		for _, id := range job.OpenTransferIDs {
			if m.closeTransfer(ctx, id) {
				result.ClosedTransfers++
			}
		}
		_ = m.deps.Store.ClearOpenTransfers(ctx, jobID)
	} else if len(job.OpenTransferIDs) > 0 {
		result.SharedTransfersRetained = len(job.OpenTransferIDs)
	}
	m.Kick()
	return result, nil
}

var (
	errCloudInvalidState   = errors.New("debrid cloud job is in the wrong state")
	errCloudTransferActive = errors.New("a transfer is still using this cached torrent")
)

// ErrCloudQueueFull is returned by Submit when admission caps are reached.
func ErrCloudQueueFull() error { return errCloudQueueFull }

// ErrCloudInvalidState exposes the invalid-state sentinel for the app mapping.
func ErrCloudInvalidState() error { return errCloudInvalidState }

// ErrCloudTransferActive exposes the transfer-active sentinel for the app mapping.
func ErrCloudTransferActive() error { return errCloudTransferActive }

func (m *DebridCloudManager) cancelHandoffScope(job library.DebridCloudJob) {
	if m.deps.CancelHandoffScope != nil {
		m.deps.CancelHandoffScope(job.JobID, job.HandoffScopeKey)
	}
}

func (m *DebridCloudManager) closeTransfer(ctx context.Context, transferID string) bool {
	closed := false
	if m.deps.CloseTransfer != nil {
		closed = m.deps.CloseTransfer(ctx, transferID)
	}
	if closed && m.deps.Metrics != nil {
		m.deps.Metrics.UnregisterTransfer(transferID)
	}
	return closed
}

func (m *DebridCloudManager) providerByID(providerID string) (DebridCloudProvider, bool) {
	for _, p := range m.providers() {
		if p.ID() == providerID {
			return DebridCloudProviderFor(p)
		}
	}
	return nil, false
}

// Delete removes a terminal job (after best-effort remote deletion).
func (m *DebridCloudManager) Delete(ctx context.Context, jobID string) (CloudDeleteResult, error) {
	result := CloudDeleteResult{JobID: jobID}
	if m == nil || m.deps.Store == nil {
		return result, errors.New("debrid cloud manager is not initialized")
	}
	job, err := m.deps.Store.Get(ctx, jobID)
	if err != nil {
		return result, err
	}
	if job.Status == library.DebridCloudQueued || job.Status == library.DebridCloudDownloading {
		return result, errCloudJobActive
	}
	if job.Status == library.DebridCloudReady {
		if job.HandoffState == library.DebridCloudHandoffQueued || job.HandoffState == library.DebridCloudHandoffRunning {
			return result, errCloudTransferActive
		}
		live, liveErr := m.HashHasLiveTransfers(ctx, job.InfoHash)
		if liveErr != nil {
			return result, liveErr
		}
		if live {
			return result, errCloudTransferActive
		}
	}
	if strings.TrimSpace(job.RemoteTorrentID) != "" {
		if cp, ok := m.providerByID(job.ProviderID); ok {
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := cp.DeleteCloudTorrent(callCtx, CloudTorrentRef{ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash})
			cancel()
			if err != nil {
				result.RemoteDeleteError = "provider_unavailable"
			} else {
				result.RemoteDeleted = true
			}
		}
	}
	_ = m.deps.Store.ClearOpenTransfers(ctx, jobID)
	if m.deps.Mapping != nil {
		m.deps.Mapping.OnCloudJobDeleted(ctx, job)
	}
	if _, err := m.deps.Store.Delete(ctx, jobID); err != nil {
		return result, err
	}
	m.deps.Metrics.RecordCloud(job.ProviderID, "deleted")
	m.emit(jobID, "deleted")
	m.Kick()
	return result, nil
}

var (
	errCloudJobActive         = errors.New("cancel the job before deleting it")
	errCloudStatusRateLimited = errors.New("cloud status was checked too recently")
)

// ErrCloudStatusRateLimited reports the 5-second live-check floor.
func ErrCloudStatusRateLimited() error { return errCloudStatusRateLimited }

func isDebridRejected(err error) bool {
	var rej *DebridRejectedError
	return errors.As(err, &rej)
}

// ErrCloudJobActive exposes the active-job sentinel for the app mapping.
func ErrCloudJobActive() error { return errCloudJobActive }

// Status returns one job and optionally performs a live provider check.
func (m *DebridCloudManager) Status(ctx context.Context, jobID string, live bool) (CloudJobStatusResult, error) {
	job, err := m.Job(ctx, jobID)
	if err != nil {
		return CloudJobStatusResult{}, err
	}
	out := CloudJobStatusResult{Job: job, ProviderStatus: "unknown"}
	if !live || strings.TrimSpace(job.RemoteTorrentID) == "" {
		return out, nil
	}
	m.mu.Lock()
	last := m.lastStatus[job.ProviderID]
	if !last.IsZero() && m.deps.Now().Sub(last) < 5*time.Second {
		m.mu.Unlock()
		return out, errCloudStatusRateLimited
	}
	m.lastStatus[job.ProviderID] = m.deps.Now()
	m.mu.Unlock()
	cp, ok := m.providerByID(job.ProviderID)
	if !ok {
		return out, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, err := cp.GetCloudTorrentStatus(callCtx, CloudTorrentRef{
		ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash,
		AudioFiles: cloudFilesToEntries(job.SelectedFiles),
	})
	if err != nil {
		if errors.Is(err, ErrDebridCloudNotFound) {
			out.ProviderStatus = "missing"
			return out, nil
		}
		return out, err
	}
	out.LiveChecked = true
	out.ProviderStatus = string(status.Phase)
	return out, nil
}

func (m *DebridCloudManager) reconcileProviders(ctx context.Context) {
	if m == nil || m.deps.Store == nil {
		return
	}
	_, _ = m.deps.Store.SweepTerminal(ctx, m.deps.Now().AddDate(0, 0, -30).Unix())
	_, _ = m.deps.Store.PruneOldestTerminal(ctx, 1000)
	known := make(map[string]struct{})
	for _, p := range m.providers() {
		known[p.ID()] = struct{}{}
	}
	all := make([]library.DebridCloudJob, 0, 200)
	for offset := 0; offset < 1000; offset += 200 {
		page, err := m.deps.Store.List(ctx, library.DebridCloudJobFilter{Limit: 200, Offset: offset})
		if err != nil {
			return
		}
		all = append(all, page...)
		if len(page) < 200 {
			break
		}
	}
	seenProviders := make(map[string]struct{})
	for _, job := range all {
		seenProviders[job.ProviderID] = struct{}{}
	}
	for providerID := range seenProviders {
		if _, ok := known[providerID]; ok {
			continue
		}
		for _, job := range all {
			if job.ProviderID != providerID {
				continue
			}
			if job.Status == library.DebridCloudQueued || job.Status == library.DebridCloudDownloading || job.Status == library.DebridCloudReady {
				_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_removed", "The Debrid provider was removed.")
			}
		}
	}
	for _, p := range m.providers() {
		if ctx.Err() != nil {
			return
		}
		active := false
		for _, job := range all {
			if job.ProviderID != p.ID() {
				continue
			}
			switch job.Status {
			case library.DebridCloudQueued, library.DebridCloudDownloading, library.DebridCloudReady:
				active = true
			}
		}
		if !active {
			continue
		}
		cp, ok := DebridCloudProviderFor(p)
		if !ok {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		remotes, err := cp.ListCloudTorrents(callCtx)
		cancel()
		if err != nil {
			if errors.Is(err, ErrDebridAuth) {
				m.setAuthCooldown(p.ID())
				for _, job := range all {
					if job.ProviderID == p.ID() && job.Status == library.DebridCloudDownloading {
						_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "provider_auth", "The provider rejected the stored credentials.")
					}
				}
			}
			continue
		}
		byRemote := make(map[string]CloudTorrentStatus, len(remotes))
		byHash := make(map[string]CloudTorrentStatus, len(remotes))
		for _, r := range remotes {
			if r.TorrentID != "" {
				byRemote[r.TorrentID] = r
			}
			if r.InfoHash != "" {
				byHash[r.InfoHash] = r
			}
		}
		for _, job := range all {
			if job.ProviderID != p.ID() {
				continue
			}
			if job.Status == library.DebridCloudQueued && job.RemoteTorrentID == "" {
				continue
			}
			remote, ok := byRemote[job.RemoteTorrentID]
			if !ok && job.InfoHash != "" {
				remote, ok = byHash[job.InfoHash]
			}
			if !ok {
				if job.RemoteTorrentID != "" && job.Status != library.DebridCloudCanceled && job.Status != library.DebridCloudError {
					_ = m.deps.Store.SetStatus(ctx, job.JobID, library.DebridCloudError, "remote_deleted", "The provider no longer has this torrent.")
					m.emit(job.JobID, "error")
				}
				continue
			}
			if remote.Phase == CloudPhaseReady && job.Status == library.DebridCloudDownloading {
				// UI M92.1: a deferred-scope job that reached ready during a
				// reconcile (e.g. after a restart) still needs its provider file
				// list resolved before handoff; route it through the full poll.
				if len(job.SelectedFiles) == 0 && (job.ScopeMode == library.DebridCloudScopeMatchAlbum || job.ScopeMode == library.DebridCloudScopeAll) {
					m.pollJob(ctx, cp, job)
				} else {
					m.markReady(ctx, job, remote)
				}
			}
		}
	}
}

// processHandoff runs at most one queued handoff per tick.
func (m *DebridCloudManager) processHandoff(ctx context.Context) {
	if m == nil || m.deps.Handoff == nil || m.deps.Store == nil {
		return
	}
	jobs, err := m.deps.Store.List(ctx, library.DebridCloudJobFilter{Statuses: []string{library.DebridCloudReady}, Limit: 200})
	if err != nil {
		return
	}
	for _, job := range jobs {
		if job.Status != library.DebridCloudReady || job.HandoffState != library.DebridCloudHandoffQueued {
			continue
		}
		m.runHandoff(ctx, job)
		return
	}
}

func (m *DebridCloudManager) runHandoff(ctx context.Context, job library.DebridCloudJob) {
	_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffRunning, "", "")
	files := cloudFilesToEntries(job.SelectedFiles)
	var trackers []string
	if len(files) > 0 {
		// UI M92.1: the persisted selection is authoritative and needs zero local
		// BEP 9. A manager with no inspect seam at all has no daemon attached yet.
		if m.deps.Inspect == nil {
			_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffQueued, "daemon_offline", "")
			return
		}
	} else {
		inspect, err := m.inspect(ctx, job)
		if err != nil {
			switch {
			case errors.Is(err, daemon.ErrNotConnected):
				_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffQueued, "daemon_offline", "")
				return
			case isDaemonUnsupported(err):
				m.handoffFailed(ctx, job, "unsupported_daemon", false)
				return
			default:
				// UI M92.1: local BEP 9 failed (0 peers); the provider already has
				// the file list, so fetch it server-side instead of failing.
				cp, ok := m.providerByID(job.ProviderID)
				if !ok {
					m.handoffFailed(ctx, job, "cloud_file_unmapped", false)
					return
				}
				callCtx, cancel := context.WithTimeout(ctx, m.deps.CallTimeout)
				status, serr := cp.GetCloudTorrentStatus(callCtx, CloudTorrentRef{
					ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash,
				})
				cancel()
				if serr != nil || len(status.ProviderFiles) == 0 {
					m.handoffFailed(ctx, job, "cloud_file_unmapped", false)
					return
				}
				files = status.ProviderFiles
			}
		} else {
			files = inspect.Files
			trackers = inspect.Trackers
		}
	}
	matched := matchJobTracks(job, files)
	if len(matched) == 0 {
		_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffDone, "no_matched_tracks", "")
		m.emit(job.JobID, "handoff")
		return
	}
	if len(matched) > maxHandoffTracks {
		matched = matched[:maxHandoffTracks]
	}
	ref := DebridCloudJobRef{
		JobID: job.JobID, ProviderID: job.ProviderID, InfoHash: job.InfoHash,
		InfoHashV2: job.InfoHashV2, AlbumMBID: job.AlbumMBID, RemoteTorrentID: job.RemoteTorrentID,
		Status: job.Status, ProgressPercent: job.ProgressPercent,
		SelectedFiles: cloudFilesToEntries(job.SelectedFiles),
	}
	result, err := m.deps.Handoff.HandoffReady(ctx, CloudHandoffRequest{
		Job: ref, Tracks: job.Tracklist, Matched: matched, Trackers: trackers,
	})
	if err != nil {
		if errors.Is(err, ErrCloudHandoffBusy) {
			m.mu.Lock()
			m.handoffRetries[job.JobID]++
			retries := m.handoffRetries[job.JobID]
			m.mu.Unlock()
			if retries >= 3 {
				m.handoffFailed(ctx, job, "handoff_busy", false)
				return
			}
			_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffQueued, "handoff_busy", "")
			return
		}
		code := "handoff_open_failed"
		var che *CloudHandoffError
		if errors.As(err, &che) && che.Code != "" {
			code = che.Code
		}
		m.handoffFailed(ctx, job, code, true)
		return
	}
	current, getErr := m.deps.Store.Get(ctx, job.JobID)
	if getErr != nil || current.Status != library.DebridCloudReady || current.HandoffState != library.DebridCloudHandoffRunning {
		return
	}
	for _, id := range result.TransferIDs {
		_ = m.deps.Store.AddOpenTransfer(ctx, job.JobID, id)
	}
	_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffDone, "", result.AlbumScopeID)
	m.emit(job.JobID, "handoff")
}

// UI M92.1: matches the 100-track cap accepted by debrid.cloud.submit.
const maxHandoffTracks = 100

func (m *DebridCloudManager) handoffFailed(ctx context.Context, job library.DebridCloudJob, code string, countFailure bool) {
	_ = m.deps.Store.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffError, code, "")
	if countFailure {
		m.deps.Metrics.RecordCloud(job.ProviderID, "handoff_failed")
	}
	m.emit(job.JobID, "handoff")
}

// matchJobTracks matches the stored tracklist against the torrent files using
// the shared album matcher (UI M91 heuristic), with a single-album numeric-prefix
// pairing fallback so non-Latin / stripped-title releases still hand off.
func matchJobTracks(job library.DebridCloudJob, files []DebridFileEntry) []CloudTrackFile {
	if len(files) == 0 || len(job.Tracklist) == 0 {
		return nil
	}
	protoFiles := make([]*pbv1.ExternalTorrentFile, 0, len(files))
	byIndex := make(map[int32]DebridFileEntry, len(files))
	for i, f := range files {
		if f.Index < 0 {
			f.Index = int32(i)
		}
		protoFiles = append(protoFiles, &pbv1.ExternalTorrentFile{FileIndex: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
		if _, exists := byIndex[f.Index]; !exists {
			byIndex[f.Index] = f
		}
	}
	tracks := make([]metadata.TrackMeta, 0, len(job.Tracklist))
	for _, t := range job.Tracklist {
		tracks = append(tracks, metadata.TrackMeta{
			RecordingMBID: t.RecordingMBID, Title: t.Title, ArtistName: t.ArtistName,
			AlbumTitle: t.AlbumTitle, TrackNumber: t.TrackNumber, DiscNumber: t.DiscNumber,
			DurationMS: t.DurationMS,
		})
	}
	outcome := MatchAlbumTracksWithTorrentName(protoFiles, job.ArtistName, job.AlbumTitle, job.AlbumTitle, job.AlbumTitle, tracks, "")
	out := make([]CloudTrackFile, 0, len(tracks))
	matchedTrack := make(map[int]bool, len(tracks))
	usedFiles := make(map[int32]bool, len(tracks))
	for ti, track := range job.Tracklist {
		match, ok := outcome.Matches[ti]
		if !ok {
			continue
		}
		f, exists := byIndex[match.FileIndex]
		if !exists {
			continue
		}
		out = append(out, CloudTrackFile{Track: track, File: f, Score: match.Score, Matched: true})
		matchedTrack[ti] = true
		usedFiles[f.Index] = true
	}
	if !outcome.IsDiscography && len(matchedTrack) < len(job.Tracklist) {
		// Single-album numeric-prefix pairing: when every audio file carries a
		// distinct "<track>" prefix (01.flac..N.flac) and the file count equals
		// the tracklist, pair the remaining tracks by disc/track number.
		type numberedFile struct {
			file  DebridFileEntry
			disc  int
			track int
		}
		audioCount := 0
		numbered := make([]numberedFile, 0, len(files))
		distinct := map[string]bool{}
		allNumbered := true
		for _, f := range files {
			if !IsDebridAudioPath(f.Path) {
				continue
			}
			audioCount++
			base := path.Base(strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/"))
			stem := strings.TrimSuffix(base, path.Ext(base))
			disc, trackNum, _ := parseTrackPrefix(stem)
			if trackNum <= 0 {
				allNumbered = false
				continue
			}
			if disc <= 0 {
				disc = 1
			}
			key := fmt.Sprintf("%d:%d", disc, trackNum)
			if distinct[key] {
				allNumbered = false
				continue
			}
			distinct[key] = true
			numbered = append(numbered, numberedFile{file: f, disc: disc, track: trackNum})
		}
		if allNumbered && audioCount == len(job.Tracklist) && len(numbered) == audioCount {
			for ti, track := range job.Tracklist {
				if matchedTrack[ti] {
					continue
				}
				wantDisc := track.DiscNumber
				if wantDisc <= 0 {
					wantDisc = 1
				}
				wantNum := track.TrackNumber
				if wantNum <= 0 {
					wantNum = ti + 1
				}
				for _, nf := range numbered {
					if usedFiles[nf.file.Index] {
						continue
					}
					if nf.disc != wantDisc || nf.track != wantNum {
						continue
					}
					out = append(out, CloudTrackFile{Track: track, File: nf.file, Score: 1, Matched: true})
					usedFiles[nf.file.Index] = true
					break
				}
			}
		}
	}
	return out
}

// MatchDebridJobTracks exposes track matching for diagnostics and tests.
func MatchDebridJobTracks(job library.DebridCloudJob, files []DebridFileEntry) []CloudTrackFile {
	return matchJobTracks(job, files)
}

// CloudCandidateForJobTrack builds a synthesized candidate for the handoff sink.
func CloudCandidateForJobTrack(job DebridCloudJobRef, file CloudTrackFile, trackers []string) StreamCandidate {
	magnet := buildHybridMagnetURI(job.InfoHash, job.InfoHashV2, "", nil)
	idx := file.File.Index
	return StreamCandidate{
		CandidateID:      fmt.Sprintf("cloud:%s:%d", job.JobID, file.File.Index),
		Tier:             TierExternal,
		AvailabilityTier: metadata.AvailabilityExternal,
		Visibility:       "PUBLIC_OPEN",
		InfoHash:         job.InfoHash,
		InfoHashV2Hex:    job.InfoHashV2,
		MagnetURI:        magnet,
		Trackers:         trackers,
		FileIndex:        &idx,
		FileName:         file.File.Path,
		SizeBytes:        file.File.SizeBytes,
		DebridProviderID: job.ProviderID,
		DebridStatus:     DebridStatusCached,
		Delivery:         DeliveryDebrid,
	}
}

// normalizeCloudOrigin clamps an internal origin value. An empty or unknown
// origin is a user submission: only internal call sites can request otherwise.
func normalizeCloudOrigin(origin string) string {
	switch strings.ToLower(strings.TrimSpace(origin)) {
	case library.DebridCloudOriginPlaybackAuto:
		return library.DebridCloudOriginPlaybackAuto
	case library.DebridCloudOriginLocalWarm:
		return library.DebridCloudOriginLocalWarm
	default:
		return library.DebridCloudOriginUser
	}
}

// filterCloudAudioByScope narrows a torrent's audio files to the requested
// file scope. An empty scope keeps every audio file (legacy behaviour).
func filterCloudAudioByScope(audio []DebridFileEntry, scope []library.DebridCloudFile) []DebridFileEntry {
	if len(scope) == 0 {
		return audio
	}
	out := make([]DebridFileEntry, 0, len(scope))
	for _, f := range audio {
		for _, want := range scope {
			if want.Index == f.Index {
				out = append(out, f)
				break
			}
			if normalizedBasename(want.Path) != "" && normalizedBasename(want.Path) == normalizedBasename(f.Path) &&
				(want.SizeBytes == 0 || f.SizeBytes == 0 || want.SizeBytes == f.SizeBytes) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// notifyMapping pushes the current job state to the mapping sink.
func (m *DebridCloudManager) notifyMapping(ctx context.Context, jobID string) {
	if m == nil || m.deps.Mapping == nil || m.deps.Store == nil {
		return
	}
	job, err := m.deps.Store.Get(ctx, jobID)
	if err != nil {
		return
	}
	m.deps.Mapping.OnCloudJob(ctx, job)
}
