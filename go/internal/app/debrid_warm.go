package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 32: opt-in provider-side warming of content downloaded locally
// from a public torrent, plus the album/content mapping that feeds playback,
// Album Sources and the Downloads manager.

var (
	errWarmDisabled      = errors.New("Debrid cloud caching is disabled")
	errWarmNoProvider    = errors.New("no Debrid provider can cache this content")
	errWarmAlreadyCached = errors.New("this content is already cached on Debrid")
	errWarmNoFileScope   = errors.New("this download has no usable torrent file mapping")
	errWarmQueueFull     = errors.New("the Debrid cloud queue is full")
)

// warmAutomaticAttempts bounds automatic submissions per mapping row.
const warmAutomaticAttempts = 3

// warmSubmissionsPerHour bounds automatic submissions per provider.
const warmSubmissionsPerHour = 6

// debridWarmDeps wires the warm coordinator.
type debridWarmDeps struct {
	content  *library.DebridContentStore
	jobs     *library.DebridCloudJobStore
	cloud    *resolvers.DebridCloudManager
	debrid   *resolvers.DebridService
	settings *config.SettingsStore
	logger   *slog.Logger
	emit     func(eventType string, payload any)
	now      func() time.Time
}

// debridWarmManager runs the bounded, serialized warming loop. Every provider
// submission still goes through DebridCloudManager; this type only decides
// whether, where and when to ask.
type debridWarmManager struct {
	deps debridWarmDeps

	kick chan struct{}
	done chan struct{}
	wg   sync.WaitGroup

	mu          sync.Mutex
	started     bool
	queued      map[string]struct{}
	inflight    map[string]struct{}
	submissions map[string][]int64
	lastSweep   time.Time
}

func newDebridWarmManager(deps debridWarmDeps) *debridWarmManager {
	if deps.logger == nil {
		deps.logger = slog.Default()
	}
	if deps.now == nil {
		deps.now = func() time.Time { return time.Now().UTC() }
	}
	return &debridWarmManager{
		deps:        deps,
		kick:        make(chan struct{}, 1),
		queued:      make(map[string]struct{}),
		inflight:    make(map[string]struct{}),
		submissions: make(map[string][]int64),
	}
}

// Start launches the single worker. It is a no-op without a mapping store.
func (m *debridWarmManager) Start(ctx context.Context) {
	if m == nil || m.deps.content == nil {
		return
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.done = make(chan struct{})
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.done:
				return
			case <-m.kick:
				m.RunOnce(ctx)
			case <-ticker.C:
				m.RunOnce(ctx)
			}
		}
	}()
}

// Stop terminates the worker.
func (m *debridWarmManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return
	}
	m.started = false
	close(m.done)
	m.mu.Unlock()
	m.wg.Wait()
}

// Enqueue records a mapping for the next worker iteration. It never blocks the
// caller (the download RPC) and deduplicates repeated completions.
func (m *debridWarmManager) Enqueue(mapID string) {
	if m == nil || strings.TrimSpace(mapID) == "" {
		return
	}
	m.mu.Lock()
	m.queued[strings.TrimSpace(mapID)] = struct{}{}
	m.mu.Unlock()
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *debridWarmManager) takeQueued() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queued) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.queued))
	for id := range m.queued {
		out = append(out, id)
	}
	m.queued = make(map[string]struct{})
	return out
}

// RunOnce processes one bounded batch: queued completions plus pending retries.
// Exported for deterministic tests.
func (m *debridWarmManager) RunOnce(ctx context.Context) {
	if m == nil || m.deps.content == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	for _, id := range m.takeQueued() {
		_, _, _ = m.runMapping(ctx, id, false)
	}
	due, err := m.deps.content.DueForRetry(ctx, m.deps.now().Unix(), 5)
	if err != nil {
		return
	}
	for _, mp := range due {
		_, _, _ = m.runMapping(ctx, mp.MapID, false)
	}
	// Retention is housekeeping, not a provider call: run it at most once per
	// six hours from the same single worker.
	now := m.deps.now()
	m.mu.Lock()
	sweepDue := m.lastSweep.IsZero() || now.Sub(m.lastSweep) >= 6*time.Hour
	if sweepDue {
		m.lastSweep = now
	}
	m.mu.Unlock()
	if sweepDue {
		_, _ = m.deps.content.Sweep(ctx, now.Unix())
	}
}

// SubmitManual runs the explicit per-download action synchronously so the
// command can return the job. The click is the consent for this one item; it
// still probes availability first and never re-downloads local content.
func (m *debridWarmManager) SubmitManual(ctx context.Context, mapID string) (library.DebridCloudJob, bool, error) {
	return m.runMapping(ctx, mapID, true)
}

func (m *debridWarmManager) runMapping(ctx context.Context, mapID string, manual bool) (library.DebridCloudJob, bool, error) {
	if m == nil || m.deps.content == nil || m.deps.jobs == nil || m.deps.cloud == nil || m.deps.settings == nil {
		return library.DebridCloudJob{}, false, errWarmDisabled
	}
	mapID = strings.TrimSpace(mapID)
	if mapID == "" {
		return library.DebridCloudJob{}, false, errWarmDisabled
	}
	m.mu.Lock()
	if _, busy := m.inflight[mapID]; busy {
		m.mu.Unlock()
		return library.DebridCloudJob{}, false, nil
	}
	m.inflight[mapID] = struct{}{}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.inflight, mapID)
		m.mu.Unlock()
	}()

	settings := m.deps.settings.Get()
	if !settings.Debrid.Enabled {
		if manual {
			return library.DebridCloudJob{}, false, errWarmDisabled
		}
		return library.DebridCloudJob{}, false, nil
	}
	cloud := config.NormalizeCloud(settings.Debrid.Cloud)
	if !manual && !cloud.CacheDownloadedTorrents {
		return library.DebridCloudJob{}, false, nil
	}

	mapping, ok, err := m.deps.content.Get(ctx, mapID)
	if err != nil || !ok {
		if err != nil {
			return library.DebridCloudJob{}, false, err
		}
		return library.DebridCloudJob{}, false, fmt.Errorf("debrid content mapping not found")
	}
	switch mapping.State {
	case library.DebridContentCached:
		if manual {
			return library.DebridCloudJob{}, false, errWarmAlreadyCached
		}
		return library.DebridCloudJob{}, false, nil
	case library.DebridContentSubmitted:
		if manual && mapping.JobID != "" {
			if job, jerr := m.deps.jobs.Get(ctx, mapping.JobID); jerr == nil {
				return job, false, nil
			}
		}
		return library.DebridCloudJob{}, false, nil
	case library.DebridContentCanceled:
		if !manual {
			return library.DebridCloudJob{}, false, nil
		}
	case library.DebridContentFailed:
		if !manual && mapping.Attempts >= warmAutomaticAttempts {
			return library.DebridCloudJob{}, false, nil
		}
	}
	providers := m.warmProviders(settings, mapping.ProviderID, manual)
	if len(providers) == 0 {
		if manual {
			return library.DebridCloudJob{}, false, errWarmNoProvider
		}
		return library.DebridCloudJob{}, false, nil
	}

	// A content-only mapping (recorded while Debrid was not configured) adopts
	// the first eligible provider when the user asks for a warm.
	if mapping.ProviderID == "" || !containsString(providers, mapping.ProviderID) {
		adopted, aerr := m.deps.content.EnsureProvider(ctx, mapping.MapID, providers[0])
		if aerr != nil {
			return library.DebridCloudJob{}, false, aerr
		}
		mapping = adopted
	}

	if job, found, jerr := m.deps.jobs.FindByProviderHash(ctx, mapping.ProviderID, mapping.InfoHash); jerr == nil && found {
		switch job.Status {
		case library.DebridCloudReady:
			_ = m.deps.content.LinkJob(ctx, mapping.MapID, job.JobID, job.RemoteTorrentID)
			_ = m.deps.content.SetState(ctx, mapping.MapID, library.DebridContentCached, "", m.deps.now().Unix())
			return job, false, nil
		case library.DebridCloudQueued, library.DebridCloudDownloading:
			_ = m.deps.content.LinkJob(ctx, mapping.MapID, job.JobID, job.RemoteTorrentID)
			return job, false, nil
		case library.DebridCloudError, library.DebridCloudCanceled:
			if !manual {
				state := library.DebridContentFailed
				if job.Status == library.DebridCloudCanceled {
					state = library.DebridContentCanceled
				}
				_ = m.deps.content.SetState(ctx, mapping.MapID, state, job.ErrorCode, 0)
				return job, false, nil
			}
		}
	}

	// Pre-flight: ask only the eligible, consented providers. A provider that
	// already has the content needs no job and no quota.
	for _, providerID := range providers {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		answers, perr := m.deps.debrid.CheckProviderAvailability(probeCtx, providerID, []string{mapping.InfoHash})
		cancel()
		if perr != nil {
			if errors.Is(perr, resolvers.ErrDebridAuth) {
				_ = m.deps.content.SetState(ctx, mapping.MapID, library.DebridContentFailed, "provider_auth", m.deps.now().Unix())
				if manual {
					return library.DebridCloudJob{}, false, perr
				}
				return library.DebridCloudJob{}, false, nil
			}
			m.scheduleRetry(ctx, mapping, "provider_unavailable")
			if manual {
				return library.DebridCloudJob{}, false, perr
			}
			return library.DebridCloudJob{}, false, nil
		}
		if av, ok := answers[mapping.InfoHash]; ok && av.Cached {
			_ = m.deps.content.SetState(ctx, mapping.MapID, library.DebridContentCached, "", m.deps.now().Unix())
			m.deps.logger.Info("debrid warm: content already cached", "provider_id", providerID, "map_id", mapping.MapID)
			return library.DebridCloudJob{}, false, nil
		}
	}

	if mapping.ProviderID == "" {
		return library.DebridCloudJob{}, false, errWarmNoProvider
	}
	if !manual {
		if m.providerHasAutomaticJob(ctx, mapping.ProviderID) {
			m.scheduleRetry(ctx, mapping, "waiting_for_slot")
			return library.DebridCloudJob{}, false, nil
		}
		if !m.submissionBudgetAllows(mapping.ProviderID) {
			m.scheduleRetry(ctx, mapping, "submission_budget")
			return library.DebridCloudJob{}, false, nil
		}
	}

	tracks := cloudTracksFromMapping(mapping)
	scope := scopeFilesFromMapping(mapping)
	if len(scope) == 0 && !manual {
		m.deps.logger.Info("debrid warm: no file scope, skipping", "map_id", mapping.MapID)
		return library.DebridCloudJob{}, false, nil
	}
	// UI M58: a manual warm without a recorded file set cannot know which album it
	// is caching, and silently caching the whole torrent would over-cache a
	// discography. Fail with an actionable code instead.
	if len(scope) == 0 {
		return library.DebridCloudJob{}, false, errWarmNoFileScope
	}
	origin := library.DebridCloudOriginLocalWarm
	if manual {
		origin = library.DebridCloudOriginUser
	}
	job, created, serr := m.deps.cloud.Submit(ctx, resolvers.CloudSubmitJobRequest{
		ProviderID: mapping.ProviderID, InfoHash: mapping.InfoHash, InfoHashV2: mapping.InfoHashV2,
		AlbumMBID: mapping.AlbumMBID, AlbumKey: mapping.AlbumKey, MappingID: mapping.MapID,
		AlbumTitle: mapping.AlbumTitle, ArtistName: mapping.ArtistName,
		Tracks: tracks, AutoDownloadAfterCache: false,
		Origin: origin, ScopeFiles: scope, AllowRecreate: manual,
	})
	if serr != nil {
		switch {
		case errors.Is(serr, resolvers.ErrCloudQueueFull()):
			m.scheduleRetry(ctx, mapping, "cloud_queue_full")
		case errors.Is(serr, resolvers.ErrCloudDisabled()):
			m.scheduleRetry(ctx, mapping, "debrid_disabled")
		default:
			m.scheduleRetry(ctx, mapping, "submit_failed")
		}
		if manual {
			return library.DebridCloudJob{}, false, serr
		}
		return library.DebridCloudJob{}, false, nil
	}
	if !manual {
		m.recordSubmission(mapping.ProviderID)
	}
	_ = m.deps.content.LinkJob(ctx, mapping.MapID, job.JobID, job.RemoteTorrentID)
	_ = m.deps.content.SetState(ctx, mapping.MapID, library.DebridContentSubmitted, "", m.deps.now().Unix())
	if m.deps.emit != nil {
		m.deps.emit("debrid.cloud.updated", map[string]any{
			"event": "mapping", "map_id": mapping.MapID, "state": library.DebridContentSubmitted,
		})
	}
	return job, created, nil
}

func (m *debridWarmManager) warmProviders(settings config.Settings, preferred string, manual bool) []string {
	cloud := config.NormalizeCloud(settings.Debrid.Cloud)
	out := make([]string, 0, 4)
	for _, provider := range m.deps.debrid.RegistryProviders() {
		id := provider.ID()
		if !manual && !config.CloudWarmAllowed(cloud, id) {
			continue
		}
		if _, ok := resolvers.DebridCloudProviderFor(provider); !ok {
			continue
		}
		if !provider.SupportsInstantCheck() {
			continue
		}
		out = append(out, id)
	}
	// Prefer the provider the mapping was recorded for.
	if preferred != "" && containsString(out, preferred) {
		reordered := []string{preferred}
		for _, id := range out {
			if id != preferred {
				reordered = append(reordered, id)
			}
		}
		out = reordered
	}
	return out
}

func (m *debridWarmManager) providerHasAutomaticJob(ctx context.Context, providerID string) bool {
	jobs, err := m.deps.jobs.List(ctx, library.DebridCloudJobFilter{
		ProviderID: providerID,
		Statuses:   []string{library.DebridCloudQueued, library.DebridCloudDownloading},
		Limit:      50,
	})
	if err != nil {
		return true
	}
	for _, job := range jobs {
		if job.Origin != library.DebridCloudOriginUser {
			return true
		}
	}
	return false
}

func (m *debridWarmManager) submissionBudgetAllows(providerID string) bool {
	now := m.deps.now().Unix()
	cutoff := now - 3600
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.submissions[providerID][:0]
	for _, at := range m.submissions[providerID] {
		if at > cutoff {
			kept = append(kept, at)
		}
	}
	m.submissions[providerID] = kept
	return len(kept) < warmSubmissionsPerHour
}

func (m *debridWarmManager) recordSubmission(providerID string) {
	m.mu.Lock()
	m.submissions[providerID] = append(m.submissions[providerID], m.deps.now().Unix())
	m.mu.Unlock()
}

func (m *debridWarmManager) scheduleRetry(ctx context.Context, mapping library.DebridContentMap, code string) {
	attempts := mapping.Attempts + 1
	if attempts >= warmAutomaticAttempts {
		_ = m.deps.content.SetState(ctx, mapping.MapID, library.DebridContentFailed, code, 0)
		return
	}
	backoff := []time.Duration{0, time.Minute, 5 * time.Minute, 30 * time.Minute}
	wait := backoff[1]
	if attempts < len(backoff) {
		wait = backoff[attempts]
	}
	_ = m.deps.content.SetRetry(ctx, mapping.MapID, attempts, m.deps.now().Add(wait).Unix(), code)
}

func cloudTracksFromMapping(mapping library.DebridContentMap) []library.DebridCloudTrack {
	tracks := make([]library.DebridCloudTrack, 0, len(mapping.Files))
	for _, f := range mapping.Files {
		if strings.TrimSpace(f.Title) == "" {
			continue
		}
		tracks = append(tracks, library.DebridCloudTrack{
			RecordingMBID: f.RecordingMBID, Title: f.Title, ArtistName: f.ArtistName,
			AlbumTitle: f.AlbumTitle, TrackNumber: f.TrackNumber, DiscNumber: f.DiscNumber,
		})
		if len(tracks) >= 100 {
			break
		}
	}
	return tracks
}

func scopeFilesFromMapping(mapping library.DebridContentMap) []library.DebridCloudFile {
	out := make([]library.DebridCloudFile, 0, len(mapping.Files))
	for _, f := range mapping.Files {
		if f.FileIndex < 0 {
			continue
		}
		out = append(out, library.DebridCloudFile{Index: f.FileIndex, Path: f.FilePath, SizeBytes: f.SizeBytes})
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// debridContentSink keeps the mapping in sync with cloud-job state.
type debridContentSink struct {
	content *library.DebridContentStore
	now     func() time.Time
}

func newDebridContentSink(store *library.DebridContentStore) *debridContentSink {
	return &debridContentSink{content: store, now: func() time.Time { return time.Now().UTC() }}
}

func (s *debridContentSink) OnCloudJob(ctx context.Context, job library.DebridCloudJob) {
	if s == nil || s.content == nil || strings.TrimSpace(job.MappingID) == "" {
		return
	}
	switch job.Status {
	case library.DebridCloudReady:
		_ = s.content.LinkJob(ctx, job.MappingID, job.JobID, job.RemoteTorrentID)
		entries := make([]resolvers.DebridFileEntry, 0, len(job.SelectedFiles))
		for _, f := range job.SelectedFiles {
			entries = append(entries, resolvers.DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
		}
		for _, match := range resolvers.MatchDebridJobTracks(job, entries) {
			_, _ = s.content.RecordFileHint(ctx, library.DebridFileHint{
				ProviderID: job.ProviderID, InfoHash: job.InfoHash, InfoHashV2: job.InfoHashV2,
				TrackKey:      library.CanonicalTrackKey(match.Track.RecordingMBID, match.Track.ArtistName, match.Track.Title),
				RecordingMBID: match.Track.RecordingMBID, Title: match.Track.Title,
				ArtistName: match.Track.ArtistName, AlbumTitle: match.Track.AlbumTitle,
				FileIndex: match.File.Index, FilePath: match.File.Path, SizeBytes: match.File.SizeBytes,
			})
		}
		_ = s.content.SetState(ctx, job.MappingID, library.DebridContentCached, "", s.now().Unix())
	case library.DebridCloudError:
		state := library.DebridContentFailed
		if job.ErrorCode == "remote_deleted" {
			state = library.DebridContentStale
		}
		_ = s.content.SetState(ctx, job.MappingID, state, job.ErrorCode, 0)
	case library.DebridCloudCanceled:
		_ = s.content.SetState(ctx, job.MappingID, library.DebridContentCanceled, "", 0)
	}
}

func (s *debridContentSink) OnCloudJobDeleted(ctx context.Context, job library.DebridCloudJob) {
	if s == nil || s.content == nil || strings.TrimSpace(job.MappingID) == "" {
		return
	}
	_ = s.content.SetState(ctx, job.MappingID, library.DebridContentStale, "remote_deleted", 0)
}

// debridPlaybackRecorder persists non-secret playback hints into the mapping.
type debridPlaybackRecorder struct {
	content *library.DebridContentStore
}

func (r *debridPlaybackRecorder) RecordDebridFileHint(ctx context.Context, hint library.DebridFileHint) error {
	if r == nil || r.content == nil {
		return nil
	}
	_, err := r.content.RecordFileHint(ctx, hint)
	return err
}

func (r *debridPlaybackRecorder) MarkDebridContentUnavailable(ctx context.Context, providerID, infoHash, reason string) error {
	if r == nil || r.content == nil {
		return nil
	}
	return r.content.MarkHashUnavailable(ctx, providerID, infoHash, reason)
}
