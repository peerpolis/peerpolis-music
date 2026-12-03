package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type offlinePinJob struct {
	cancel   context.CancelFunc
	scopeKey string
	keys     map[string]struct{}
}

type offlineScopeProgress struct {
	scopeType string
	scopeID   string
	scopeKey  string
	tracks    []OfflineTrackProgress
	current   int
	lastEmit  time.Time
	terminal  string
}

func newOfflineScopeProgress(scopeType, scopeID string, specs []OfflineTrackSpec) *offlineScopeProgress {
	p := &offlineScopeProgress{
		scopeType: scopeType,
		scopeID:   scopeID,
		scopeKey:  OfflineScopeKey(scopeType, scopeID, ""),
		tracks:    make([]OfflineTrackProgress, 0, len(specs)),
		current:   -1,
	}
	for i, spec := range specs {
		p.tracks = append(p.tracks, OfflineTrackProgress{
			Index:    i,
			TrackKey: canonicalSpecKey(spec),
			Title:    spec.Title,
			Phase:    "queued",
			Status:   OfflineStatusPending,
			Percent:  -1,
		})
	}
	return p
}

func (p *offlineScopeProgress) counts() (completed, failed, canceled, pending int) {
	for _, tr := range p.tracks {
		switch tr.Status {
		case OfflineStatusPinned:
			completed++
		case OfflineStatusError:
			if tr.Phase == "canceled" {
				canceled++
			} else {
				failed++
			}
		default:
			pending++
		}
	}
	return
}

func (p *offlineScopeProgress) snapshot() OfflineProgressEvent {
	completed, failed, canceled, pending := p.counts()
	total := len(p.tracks)
	sum := float64(completed) * 100
	for _, tr := range p.tracks {
		if tr.Status != OfflineStatusPinned && tr.Percent >= 0 {
			sum += float64(tr.Percent)
		}
	}
	percent := 0
	if total > 0 {
		percent = int(sum / float64(total))
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	state := OfflineScopeState(total, completed, failed, canceled, pending)
	if p.terminal != "" {
		state = p.terminal
	}
	ev := OfflineProgressEvent{
		ScopeKey:        p.scopeKey,
		ScopeType:       p.scopeType,
		ScopeID:         p.scopeID,
		ScopeState:      state,
		Percent:         percent,
		ProgressText:    OfflineProgressText(completed, total, percent),
		CompletedTracks: completed,
		FailedTracks:    failed,
		CanceledTracks:  canceled,
		TotalTracks:     total,
		Tracks:          append([]OfflineTrackProgress(nil), p.tracks...),
		UpdatedAtMS:     time.Now().UTC().UnixMilli(),
	}
	if p.current >= 0 && p.current < len(p.tracks) {
		tr := p.tracks[p.current]
		ev.Phase = tr.Phase
		ev.Status = tr.Status
		ev.TrackKey = tr.TrackKey
		ev.Title = tr.Title
		ev.TrackPercent = tr.Percent
		ev.TrackProgressText = OfflineTrackProgressText(tr.Percent)
		ev.BytesDone = tr.BytesDone
		ev.TotalBytes = tr.TotalBytes
		ev.ErrorCode = tr.ErrorCode
		ev.ErrorText = tr.ErrorText
		ev.Error = tr.ErrorText
	}
	return ev
}

// PinTracks is the backwards-compatible entrypoint used by existing callers.
func (m *OfflinePinManager) PinTracks(ctx context.Context, scopeType, scopeID string, tracks []OfflineTrackSpec) (PinResult, error) {
	items := make([]OfflinePinItem, 0, len(tracks))
	for _, tr := range tracks {
		items = append(items, OfflinePinItem{Spec: tr})
	}
	return m.PinItems(ctx, scopeType, scopeID, items)
}

// PinItems pins tracks with optional pre-resolved sources, emitting scope snapshots.
func (m *OfflinePinManager) PinItems(ctx context.Context, scopeType, scopeID string, items []OfflinePinItem) (PinResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return PinResult{}, errors.New("offline pin manager is not initialized")
	}
	root := m.rootDir()
	if root == "" || root == "." {
		return PinResult{}, errors.New("offline directory is not configured")
	}
	normScope, err := normalizeOfflineScopeType(scopeType)
	if err != nil {
		return PinResult{}, err
	}
	if len(items) == 0 {
		return PinResult{}, errors.New("offline.pin requires at least one track")
	}
	if err := osMkdirAll(root, 0o700); err != nil {
		return PinResult{}, fmt.Errorf("create offline dir: %w", err)
	}

	sid := strings.TrimSpace(scopeID)
	if sid == "" && normScope == OfflineScopeLiked {
		sid = OfflineScopeLiked
	}
	scopeKey := OfflineScopeKey(normScope, sid, "")
	if normScope == OfflineScopeTrack && sid == "" {
		sid = canonicalSpecKey(items[0].Spec)
		scopeKey = OfflineScopeKey(normScope, sid, "")
	}

	// Deduplicate by canonical track key while preserving order.
	specs := make([]OfflineTrackSpec, 0, len(items))
	sources := make(map[string]*OfflineResolvedSource)
	seen := make(map[string]bool)
	for _, item := range items {
		key := canonicalSpecKey(item.Spec)
		if key == "" || key == "track:|" || seen[key] {
			continue
		}
		seen[key] = true
		specs = append(specs, item.Spec)
		if item.Source != nil {
			sources[key] = item.Source
		}
	}
	if len(specs) == 0 {
		return PinResult{}, errors.New("offline.pin requires at least one track")
	}

	jobCtx, cancel := context.WithCancel(ctx)
	job := &offlinePinJob{cancel: cancel, scopeKey: scopeKey, keys: make(map[string]struct{}, len(specs))}
	for _, spec := range specs {
		job.keys[canonicalSpecKey(spec)] = struct{}{}
	}

	m.jobMu.Lock()
	if _, exists := m.activeJobs[scopeKey]; exists {
		m.jobMu.Unlock()
		cancel()
		return PinResult{
			ScopeType: normScope, ScopeID: sid, ScopeKey: scopeKey,
			AlreadyRunning: true,
			Message:        "Download is already running.",
		}, nil
	}
	if len(m.activeJobs) >= 2 {
		m.jobMu.Unlock()
		cancel()
		return PinResult{}, ErrOfflineBusy
	}
	m.activeJobs[scopeKey] = job
	m.jobMu.Unlock()
	defer func() {
		cancel()
		m.jobMu.Lock()
		delete(m.activeJobs, scopeKey)
		m.jobMu.Unlock()
	}()

	state := newOfflineScopeProgress(normScope, sid, specs)
	state.scopeKey = scopeKey
	result := PinResult{
		ScopeType: normScope,
		ScopeID:   sid,
		ScopeKey:  scopeKey,
		Pins:      make([]OfflinePin, 0, len(specs)),
	}

	pins := make([]OfflinePin, len(specs))
	for i, spec := range specs {
		pin, ensureErr := m.store.EnsurePin(jobCtx, OfflinePin{
			ScopeType:     normScope,
			ScopeID:       sid,
			TrackKey:      canonicalSpecKey(spec),
			RecordingMBID: spec.RecordingMBID,
			Title:         spec.Title,
			Artist:        spec.ArtistName,
			Album:         spec.AlbumTitle,
			RootPath:      root,
			Status:        OfflineStatusPending,
		})
		if ensureErr != nil {
			code, text := OfflineErrorInfo(ensureErr)
			state.tracks[i].Phase = "failed"
			state.tracks[i].Status = OfflineStatusError
			state.tracks[i].ErrorCode = code
			state.tracks[i].ErrorText = text
			state.tracks[i].Percent = -1
			result.ErrorCount++
			continue
		}
		pins[i] = pin
		if pin.Status == OfflineStatusPinned && strings.TrimSpace(pin.LocalPath) != "" {
			state.tracks[i].Phase = "skipped_pinned"
			state.tracks[i].Status = OfflineStatusPinned
			state.tracks[i].Percent = 100
			state.tracks[i].BytesDone = pin.SizeBytes
			state.tracks[i].TotalBytes = pin.SizeBytes
			result.PinnedCount++
			result.TotalBytes += pin.SizeBytes
			result.Pins = append(result.Pins, pin)
		}
	}
	m.emitSnapshot(state, true)

	canceled := false
	for i, spec := range specs {
		if jobCtx.Err() != nil {
			canceled = true
			break
		}
		if state.tracks[i].Status == OfflineStatusPinned {
			continue
		}
		pin := pins[i]
		if pin.PinID == "" {
			continue
		}
		state.current = i
		state.tracks[i].Phase = "resolving"
		state.tracks[i].Status = OfflineStatusDownloading
		state.tracks[i].Percent = -1
		state.tracks[i].ErrorCode = ""
		state.tracks[i].ErrorText = ""
		_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusDownloading, "", "", 0, "", "", "")
		m.emitSnapshot(state, true)

		src := sources[canonicalSpecKey(spec)]
		localPath, sizeBytes, groupID, piecesRoot, matErr := m.materializeTrackWithSource(
			jobCtx, pin, spec, src, root,
			func(done, total int64) {
				state.tracks[i].Phase = "downloading"
				state.tracks[i].Status = OfflineStatusDownloading
				state.tracks[i].BytesDone = done
				state.tracks[i].TotalBytes = total
				state.tracks[i].Percent = OfflinePercent(done, total)
				m.emitSnapshot(state, false)
			},
			0, 0,
		)
		if matErr != nil {
			if jobCtx.Err() != nil || errors.Is(matErr, context.Canceled) || errors.Is(matErr, ErrOfflineCanceled) {
				canceled = true
				break
			}
			code, text := OfflineErrorInfo(matErr)
			_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, groupID, piecesRoot, offlineDBErrorText(matErr))
			state.tracks[i].Phase = "failed"
			state.tracks[i].Status = OfflineStatusError
			state.tracks[i].ErrorCode = code
			state.tracks[i].ErrorText = text
			state.tracks[i].Percent = -1
			result.ErrorCount++
			pin.Status = OfflineStatusError
			pin.LastError = text
			m.emitSnapshot(state, true)
			continue
		}

		_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusPinned, localPath, root, sizeBytes, groupID, piecesRoot, "")
		pin.Status = OfflineStatusPinned
		pin.LocalPath = localPath
		pin.SizeBytes = sizeBytes
		pin.GroupID = groupID
		pin.PiecesRoot = piecesRoot
		pin.LastError = ""
		pin.PinnedAt = m.now().UTC().Unix()
		state.tracks[i].Phase = "pinned"
		state.tracks[i].Status = OfflineStatusPinned
		state.tracks[i].Percent = 100
		state.tracks[i].BytesDone = sizeBytes
		state.tracks[i].TotalBytes = sizeBytes
		state.tracks[i].ErrorCode = ""
		state.tracks[i].ErrorText = ""
		result.PinnedCount++
		result.TotalBytes += sizeBytes
		result.Pins = append(result.Pins, pin)
		m.emitSnapshot(state, true)
	}

	if jobCtx.Err() != nil || canceled {
		canceled = true
		_, _ = m.store.MarkScopeCanceled(context.Background(), normScope, sid)
		state.terminal = "canceled"
		for i := range state.tracks {
			if state.tracks[i].Status == OfflineStatusPending || state.tracks[i].Status == OfflineStatusDownloading {
				state.tracks[i].Phase = "canceled"
				state.tracks[i].Status = OfflineStatusError
				state.tracks[i].ErrorCode = "canceled"
				state.tracks[i].ErrorText = "Download canceled."
				state.tracks[i].Percent = -1
			}
		}
		result.Canceled = true
	}

	if stats, sErr := m.store.Stats(context.Background()); sErr == nil {
		result.Stats = stats
	}
	state.current = -1
	final := state.snapshot()
	result.Message = offlinePinMessage(final)
	result.ScopeKey = scopeKey
	m.emitSnapshot(state, true)
	return result, nil
}

func offlinePinMessage(ev OfflineProgressEvent) string {
	switch ev.ScopeState {
	case "done":
		return fmt.Sprintf("Download complete: %d/%d tracks.", ev.CompletedTracks, ev.TotalTracks)
	case "partial":
		return fmt.Sprintf("Download finished with %d failed tracks.", ev.FailedTracks)
	case "canceled":
		return fmt.Sprintf("Download canceled: %d tracks kept offline.", ev.CompletedTracks)
	case "error":
		return "Download failed."
	default:
		return "Download stopped."
	}
}

// Cancel requests cancellation of one active scope. It returns false when nothing is running.
func (m *OfflinePinManager) Cancel(scopeType, scopeID string) bool {
	if m == nil {
		return false
	}
	key := OfflineScopeKey(scopeType, scopeID, "")
	m.jobMu.Lock()
	job := m.activeJobs[key]
	m.jobMu.Unlock()
	if job == nil {
		return false
	}
	job.cancel()
	return true
}

// ScopeActive reports whether a scope has an in-flight pin job.
func (m *OfflinePinManager) ScopeActive(scopeType, scopeID string) bool {
	if m == nil {
		return false
	}
	key := OfflineScopeKey(scopeType, scopeID, "")
	m.jobMu.Lock()
	defer m.jobMu.Unlock()
	_, ok := m.activeJobs[key]
	return ok
}

// TrackActive reports whether any active job still contains the track.
func (m *OfflinePinManager) TrackActive(trackKey string) bool {
	if m == nil || strings.TrimSpace(trackKey) == "" {
		return false
	}
	m.jobMu.Lock()
	defer m.jobMu.Unlock()
	for _, job := range m.activeJobs {
		if _, ok := job.keys[trackKey]; ok {
			return true
		}
	}
	return false
}

func (m *OfflinePinManager) emitSnapshot(state *offlineScopeProgress, force bool) {
	if m == nil || m.emit == nil || state == nil {
		return
	}
	now := m.now()
	if !force && now.Sub(state.lastEmit) < 500*time.Millisecond {
		return
	}
	state.lastEmit = now
	m.emitProgress(state.snapshot())
}

func canonicalSpecKey(spec OfflineTrackSpec) string {
	tk := strings.TrimSpace(spec.TrackKey)
	if tk != "" {
		return tk
	}
	return CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)
}

// osMkdirAll is a var seam for tests that need to simulate a permission failure.
var osMkdirAll = os.MkdirAll

// WithClock installs a deterministic clock (also used by the progress throttle).
func (m *OfflinePinManager) WithClock(fn func() time.Time) *OfflinePinManager {
	if m != nil && fn != nil {
		m.now = fn
	}
	return m
}
