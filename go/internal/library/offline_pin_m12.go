package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

type offlinePinJob struct {
	cancel   context.CancelFunc
	scopeKey string
	keys     map[string]struct{}

	mu             sync.Mutex
	transfers      map[string]struct{}
	tempPaths      map[string]struct{}
	destPaths      map[string]struct{}
	destKeys       map[string]string
	done           chan struct{}
	closeOnce      sync.Once
	pauseRequested bool
	cancelReason   string
	skipped        map[string]string
}

func (j *offlinePinJob) addTransfer(id string) {
	if j == nil || strings.TrimSpace(id) == "" {
		return
	}
	j.mu.Lock()
	if j.transfers == nil {
		j.transfers = map[string]struct{}{}
	}
	j.transfers[id] = struct{}{}
	j.mu.Unlock()
}

func (j *offlinePinJob) addTemp(path string) {
	if j == nil || strings.TrimSpace(path) == "" {
		return
	}
	j.mu.Lock()
	if j.tempPaths == nil {
		j.tempPaths = map[string]struct{}{}
	}
	j.tempPaths[path] = struct{}{}
	j.mu.Unlock()
}

func (j *offlinePinJob) removeTemp(path string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	delete(j.tempPaths, path)
	j.mu.Unlock()
}

func (j *offlinePinJob) addDest(path string) {
	j.addDestKey(path, "")
}

func (j *offlinePinJob) addDestKey(path, trackKey string) {
	if j == nil || strings.TrimSpace(path) == "" {
		return
	}
	j.mu.Lock()
	if j.destPaths == nil {
		j.destPaths = map[string]struct{}{}
	}
	if j.destKeys == nil {
		j.destKeys = map[string]string{}
	}
	j.destPaths[path] = struct{}{}
	j.destKeys[path] = trackKey
	j.mu.Unlock()
}

func (j *offlinePinJob) destKeysLocked() map[string]string {
	out := make(map[string]string, len(j.destKeys))
	for k, v := range j.destKeys {
		out[k] = v
	}
	return out
}

func (j *offlinePinJob) transferIDs() []string {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, 0, len(j.transfers))
	for id := range j.transfers {
		out = append(out, id)
	}
	return out
}

func (j *offlinePinJob) tempList() []string {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, 0, len(j.tempPaths))
	for p := range j.tempPaths {
		out = append(out, p)
	}
	return out
}

func (j *offlinePinJob) destList() []string {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, 0, len(j.destPaths))
	for p := range j.destPaths {
		out = append(out, p)
	}
	return out
}

func (j *offlinePinJob) requestPause() {
	if j == nil {
		return
	}
	j.mu.Lock()
	j.pauseRequested = true
	j.mu.Unlock()
}

func (j *offlinePinJob) paused() bool {
	if j == nil {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.pauseRequested
}

func (j *offlinePinJob) finish() {
	if j == nil {
		return
	}
	j.closeOnce.Do(func() { close(j.done) })
}

type offlineScopeProgress struct {
	scopeType     string
	scopeID       string
	scopeKey      string
	tracks        []OfflineTrackProgress
	current       int
	lastEmit      time.Time
	terminal      string
	baseline      int
	expectedTotal int
	unmatched     int
}

func newOfflineScopeProgress(scopeType, scopeID string, specs []OfflineTrackSpec, opts OfflinePinOptions) *offlineScopeProgress {
	total := len(specs)
	if opts.ExpectedTotalTracks > total {
		total = opts.ExpectedTotalTracks
	}
	p := &offlineScopeProgress{
		scopeType:     scopeType,
		scopeID:       scopeID,
		scopeKey:      OfflineScopeKey(scopeType, scopeID, ""),
		tracks:        make([]OfflineTrackProgress, 0, len(specs)+len(opts.PreservedTracks)),
		current:       -1,
		baseline:      opts.CompletedBaseline,
		expectedTotal: total,
		unmatched:     opts.UnmatchedTracks,
	}
	inSpecs := make(map[string]bool, len(specs))
	for i, spec := range specs {
		k := canonicalSpecKey(spec)
		inSpecs[k] = true
		p.tracks = append(p.tracks, OfflineTrackProgress{
			Index:    i,
			TrackKey: k,
			Title:    spec.Title,
			Phase:    "queued",
			Status:   OfflineStatusPending,
			Percent:  -1,
		})
	}
	// Preserve previously recorded tracks (e.g., pinned or non-retried failed rows)
	// when retrying a subset of tracks in a multi-track scope, deducting preserved
	// pinned items from baseline so CompletedTracks is never double-counted (UI M46).
	if len(opts.PreservedTracks) > 0 {
		preservedPinned := 0
		for _, pt := range opts.PreservedTracks {
			if inSpecs[pt.TrackKey] {
				continue
			}
			pt.Index = len(p.tracks)
			if pt.Status == OfflineStatusPinned {
				preservedPinned++
			}
			p.tracks = append(p.tracks, pt)
		}
		if preservedPinned > 0 {
			p.baseline -= preservedPinned
			if p.baseline < 0 {
				p.baseline = 0
			}
		}
	}
	return p
}

func (p *offlineScopeProgress) counts() (completed, failed, canceled, pending int) {
	completed = p.baseline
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
	completed, failed, canceled, _ := p.counts()
	total := p.expectedTotal
	if total <= 0 {
		total = len(p.tracks)
	}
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
	state := "downloading"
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
	return m.PinItemsWithOptions(ctx, scopeType, scopeID, items, OfflinePinOptions{})
}

// PinItemsWithOptions is PinItems plus album-level progress metadata.
func (m *OfflinePinManager) PinItemsWithOptions(ctx context.Context, scopeType, scopeID string, items []OfflinePinItem, opts OfflinePinOptions) (PinResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return PinResult{}, errors.New("offline pin manager is not initialized")
	}
	remoteMirror := m.isRemoteMirrorMode()
	root := m.rootDir()
	if remoteMirror {
		if !m.mirror.Enabled() {
			return PinResult{}, ErrMirrorDisabled
		}
		root = m.mirror.MirrorDir()
		if root == "" || root == "." {
			return PinResult{}, errors.New("mirror directory is not configured")
		}
	} else {
		if root == "" || root == "." {
			return PinResult{}, errors.New("offline directory is not configured")
		}
	}
	normScope, err := normalizeOfflineScopeType(scopeType)
	if err != nil {
		return PinResult{}, err
	}
	if len(items) == 0 {
		return PinResult{}, errors.New("offline.pin requires at least one track")
	}
	if !remoteMirror {
		if err := osMkdirAll(root, 0o700); err != nil {
			return PinResult{}, fmt.Errorf("create offline dir: %w", err)
		}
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

	specs := make([]OfflineTrackSpec, 0, len(items))
	sources := make(map[string]*OfflineResolvedSource)
	openers := make(map[string]OfflineSourceOpener)
	skipCodes := make(map[string]string)
	seen := make(map[string]bool)
	if opts.SkipTracks != nil {
		for k, v := range opts.SkipTracks {
			skipCodes[k] = v
		}
	}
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
		if item.Opener != nil {
			openers[key] = item.Opener
		}
		if item.SkipCode != "" {
			skipCodes[key] = item.SkipCode
		}
	}
	if len(specs) == 0 {
		return PinResult{}, errors.New("offline.pin requires at least one track")
	}

	jobCtx, cancel := context.WithCancel(ctx)
	job := &offlinePinJob{
		cancel: cancel, scopeKey: scopeKey, keys: make(map[string]struct{}, len(specs)),
		transfers: map[string]struct{}{}, tempPaths: map[string]struct{}{},
		destPaths: map[string]struct{}{}, destKeys: map[string]string{}, done: make(chan struct{}),
		skipped: skipCodes,
	}
	for _, spec := range specs {
		job.keys[canonicalSpecKey(spec)] = struct{}{}
	}
	defer job.finish()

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
	pendingReason := m.takePendingCancelLocked(scopeKey)
	m.jobMu.Unlock()
	if pendingReason != "" {
		job.mu.Lock()
		job.cancelReason = pendingReason
		if pendingReason == "pause" {
			job.pauseRequested = true
		}
		job.mu.Unlock()
		cancel()
	}
	var releaseOnce sync.Once
	releaseActiveJob := func() {
		releaseOnce.Do(func() {
			cancel()
			m.jobMu.Lock()
			delete(m.activeJobs, scopeKey)
			m.jobMu.Unlock()
		})
	}
	defer releaseActiveJob()

	state := newOfflineScopeProgress(normScope, sid, specs, opts)
	state.scopeKey = scopeKey
	result := PinResult{
		ScopeType: normScope, ScopeID: sid, ScopeKey: scopeKey,
		Pins: make([]OfflinePin, 0, len(specs)),
	}
	notifyTrack := func(spec OfflineTrackSpec, st string, src *OfflineResolvedSource, done, total int64, localPath, errCode string) {
		m.notifyTrack(OfflineTrackUpdate{
			ScopeType: normScope, ScopeID: sid, ScopeKey: scopeKey,
			TrackKey: canonicalSpecKey(spec), RecordingMBID: spec.RecordingMBID,
			Title: spec.Title, ArtistName: spec.ArtistName, AlbumTitle: spec.AlbumTitle,
			State: st, Source: src, BytesDone: done, TotalBytes: total,
			LocalPath: localPath, ErrorCode: errCode,
		})
	}
	for _, spec := range specs {
		notifyTrack(spec, "pending", nil, 0, 0, "", "")
	}

	pins := make([]OfflinePin, len(specs))
	pinKind := NormalizePinKind(opts.PinKind)
	for i, spec := range specs {
		pin, ensureErr := m.store.EnsurePin(jobCtx, OfflinePin{
			ScopeType: normScope, ScopeID: sid,
			TrackKey: canonicalSpecKey(spec), RecordingMBID: spec.RecordingMBID,
			Title: spec.Title, Artist: spec.ArtistName, Album: spec.AlbumTitle,
			RootPath: root, Status: OfflineStatusPending, PinKind: pinKind,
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
		// UI M27.1: a pinned row whose canonical library file was observed
		// missing is not "already downloaded"; re-materialize it.
		if pin.Status == OfflineStatusPinned && strings.TrimSpace(pin.LocalPath) != "" &&
			!strings.EqualFold(strings.TrimSpace(pin.LibraryState), "missing") {
			notifyTrack(spec, "pinned", nil, pin.SizeBytes, pin.SizeBytes, pin.LocalPath, "")
			state.tracks[i].Phase = "skipped_pinned"
			state.tracks[i].Status = OfflineStatusPinned
			state.tracks[i].Percent = 100
			state.tracks[i].BytesDone = pin.SizeBytes
			state.tracks[i].TotalBytes = pin.SizeBytes
			state.tracks[i].ErrorCode = ""
			state.tracks[i].ErrorText = ""
			result.PinnedCount++
			result.TotalBytes += pin.SizeBytes
			result.Pins = append(result.Pins, pin)
		} else if !m.isRemoteMirrorMode() &&
			pin.Status == OfflineStatusError &&
			!strings.EqualFold(strings.TrimSpace(pin.LibraryState), "missing") &&
			pinKind == PinKindDeliberate {
			if existing, ok, _ := m.store.FindPresentDeliberatePinByTrack(jobCtx, pin.TrackKey, pin.RecordingMBID, pin.Artist, pin.Title); ok && existing != nil {
				_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusPinned, existing.LocalPath, existing.RootPath, existing.SizeBytes, existing.GroupID, existing.PiecesRoot, "")
				if refreshed, rOK, _ := m.store.GetPin(jobCtx, pin.ScopeType, pin.ScopeID, pin.TrackKey); rOK {
					pin = refreshed
				} else {
					pin.Status = OfflineStatusPinned
					pin.LocalPath = existing.LocalPath
					pin.SizeBytes = existing.SizeBytes
					pin.LastError = ""
				}
				state.tracks[i].Phase = "skipped_pinned"
				state.tracks[i].Status = OfflineStatusPinned
				state.tracks[i].Percent = 100
				state.tracks[i].BytesDone = pin.SizeBytes
				state.tracks[i].TotalBytes = pin.SizeBytes
				state.tracks[i].ErrorCode = ""
				state.tracks[i].ErrorText = ""
				result.PinnedCount++
				result.TotalBytes += pin.SizeBytes
				result.Pins = append(result.Pins, pin)
			}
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
		if code := job.skipCode(canonicalSpecKey(spec)); code != "" {
			notifyTrack(spec, "error", nil, 0, 0, "", code)
			state.tracks[i].Phase = "skipped"
			state.tracks[i].Status = OfflineStatusError
			state.tracks[i].ErrorCode = code
			state.tracks[i].ErrorText = "Skipped."
			state.tracks[i].Percent = -1
			_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, "", "", code)
			result.ErrorCount++
			m.emitSnapshot(state, true)
			continue
		}
		state.current = i
		state.tracks[i].Phase = "resolving"
		state.tracks[i].Status = OfflineStatusDownloading
		state.tracks[i].Percent = -1
		state.tracks[i].ErrorCode = ""
		state.tracks[i].ErrorText = ""
		_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusDownloading, "", "", 0, "", "", "")
		notifyTrack(spec, "opening", nil, 0, 0, "", "")
		m.emitSnapshot(state, true)

		key := canonicalSpecKey(spec)
		src := sources[key]
		if src == nil && openers[key] != nil {
			opened, openErr := openers[key](jobCtx, spec)
			if openErr != nil {
				if jobCtx.Err() != nil {
					canceled = true
					break
				}
				code, text := OfflineErrorInfo(openErr)
				notifyTrack(spec, "error", nil, 0, 0, "", code)
				_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, "", "", offlineDBErrorText(openErr))
				state.tracks[i].Phase = "failed"
				state.tracks[i].Status = OfflineStatusError
				state.tracks[i].ErrorCode = code
				state.tracks[i].ErrorText = text
				state.tracks[i].Percent = -1
				result.ErrorCount++
				m.emitSnapshot(state, true)
				continue
			}
			src = opened
		}
		if src == nil && m.resolver != nil {
			resolved, resolveErr := m.resolver.ResolveOfflineSource(jobCtx, spec)
			if resolveErr != nil {
				if jobCtx.Err() != nil {
					canceled = true
					break
				}
				code, text := OfflineErrorInfo(resolveErr)
				notifyTrack(spec, "error", nil, 0, 0, "", code)
				_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, "", "", offlineDBErrorText(resolveErr))
				state.tracks[i].Phase = "failed"
				state.tracks[i].Status = OfflineStatusError
				state.tracks[i].ErrorCode = code
				state.tracks[i].ErrorText = text
				state.tracks[i].Percent = -1
				result.ErrorCount++
				m.emitSnapshot(state, true)
				continue
			}
			src = resolved
		}
		if src == nil {
			notifyTrack(spec, "error", nil, 0, 0, "", "no_source")
			_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, "", "", "no_source: no downloadable source")
			state.tracks[i].Phase = "failed"
			state.tracks[i].Status = OfflineStatusError
			state.tracks[i].ErrorCode = "no_source"
			state.tracks[i].ErrorText = "No downloadable source found."
			state.tracks[i].Percent = -1
			result.ErrorCount++
			m.emitSnapshot(state, true)
			continue
		}
		if src.TransferID != "" {
			job.addTransfer(src.TransferID)
		}
		notifyTrack(spec, "opening", src, 0, int64(src.SizeBytes), "", "")
		state.tracks[i].SourceTier = src.Tier
		prov := ProvenanceForOfflineSource(src)
		if label := SourceLabelForOfflineSource(src); label != "" {
			state.tracks[i].SourceLabel = label
		} else {
			state.tracks[i].SourceLabel = sourceLabelForTier(src.Tier)
		}
		if prov != (OfflinePinProvenance{}) {
			_ = m.store.UpdatePinProvenance(jobCtx, pin.PinID, prov)
		}
		localPath, sizeBytes, groupID, piecesRoot, matErr := m.materializeTrackWithSourceJob(
			jobCtx, pin, spec, src, root, job,
			func(done, total int64) {
				state.tracks[i].Phase = "downloading"
				state.tracks[i].Status = OfflineStatusDownloading
				state.tracks[i].BytesDone = done
				state.tracks[i].TotalBytes = total
				state.tracks[i].Percent = OfflinePercent(done, total)
				notifyTrack(spec, "downloading", src, done, total, "", "")
				m.emitSnapshot(state, false)
			},
		)
		if matErr != nil {
			if jobCtx.Err() != nil || errors.Is(matErr, context.Canceled) || errors.Is(matErr, ErrOfflineCanceled) {
				canceled = true
				break
			}
			code, text := OfflineErrorInfo(matErr)
			notifyTrack(spec, "error", src, 0, int64(src.SizeBytes), "", code)
			_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusError, "", "", 0, groupID, piecesRoot, offlineDBErrorText(matErr))
			state.tracks[i].Phase = "failed"
			state.tracks[i].Status = OfflineStatusError
			state.tracks[i].ErrorCode = code
			state.tracks[i].ErrorText = text
			state.tracks[i].Percent = -1
			result.ErrorCount++
			pin.Status = OfflineStatusError
			pin.LastError = text
			m.closeFailedTransfer(jobCtx, src.TransferID)
			m.emitSnapshot(state, true)
			continue
		}

		_ = m.store.UpdatePinState(jobCtx, pin.PinID, OfflineStatusPinned, localPath, root, sizeBytes, groupID, piecesRoot, "")
		qual := QualityForOfflineSource(src)
		if probed := ProbeAudioFile(localPath); probed.Codec != "" || probed.BitrateKbps > 0 ||
			probed.SampleRateHz > 0 || probed.BitDepth > 0 || probed.Channels > 0 {
			qual = MergeOfflineAudioQuality(qual, probed)
		}
		if prov != (OfflinePinProvenance{}) || qual.Codec != "" || qual.BitrateKbps > 0 ||
			qual.SampleRateHz > 0 || qual.BitDepth > 0 || qual.Channels > 0 {
			_ = m.store.UpdatePinProvenanceAndQuality(jobCtx, pin.PinID, prov, qual)
		}
		if refreshed, ok, gErr := m.store.GetPin(jobCtx, pin.ScopeType, pin.ScopeID, pin.TrackKey); gErr == nil && ok {
			pin = refreshed
		} else {
			pin.Status = OfflineStatusPinned
			pin.LocalPath = localPath
			pin.RootPath = root
			pin.SizeBytes = sizeBytes
			pin.GroupID = groupID
			pin.PiecesRoot = piecesRoot
			pin.LastError = ""
			pin.PinnedAt = m.now().UTC().Unix()
		}
		_, _ = m.store.ReconcilePinnedMatchingRows(jobCtx, pin)
		notifyTrack(spec, "pinned", src, sizeBytes, sizeBytes, localPath, "")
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

	if canceled && job.paused() {
		state.terminal = "paused"
		if state.current >= 0 && state.current < len(state.tracks) {
			if state.tracks[state.current].Status != OfflineStatusPinned {
				state.tracks[state.current].Phase = "paused"
				state.tracks[state.current].Status = OfflineStatusPending
				state.tracks[state.current].Percent = -1
				if pins[state.current].PinID != "" {
					_ = m.store.UpdatePinState(context.Background(), pins[state.current].PinID, OfflineStatusPending, "", "", 0, "", "", "")
				}
			}
		}
		result.Paused = true
	} else if jobCtx.Err() != nil || canceled {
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
	} else {
		completed, failed, canceledN, pending := state.counts()
		unmatched := opts.UnmatchedTracks
		switch {
		case completed == state.expectedTotal && state.expectedTotal > 0 && failed == 0 && canceledN == 0 && pending == 0:
			state.terminal = "done"
		case completed == 0 && failed > 0:
			state.terminal = "error"
		case failed > 0 || canceledN > 0 || unmatched > 0 || (completed+failed+canceledN+unmatched < state.expectedTotal):
			state.terminal = "partial"
		default:
			state.terminal = "done"
		}
	}

	if stats, sErr := m.store.Stats(context.Background()); sErr == nil {
		result.Stats = stats
	}
	state.current = -1
	final := state.snapshot()
	result.Tracks = append([]OfflineTrackProgress(nil), final.Tracks...)
	result.UnmatchedCount = opts.UnmatchedTracks
	result.Message = offlinePinMessage(final)
	result.ScopeKey = scopeKey
	// Release activeJobs before emitting the terminal snapshot so an immediate
	// offline.dismiss upon receiving done/partial/error/canceled never observes
	// ScopeActive() == true.
	releaseActiveJob()
	m.emitSnapshot(state, true)
	return result, nil
}

func (j *offlinePinJob) skipCode(key string) string {
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.skipped == nil {
		return ""
	}
	return j.skipped[key]
}

func sourceLabelForTier(tier int) string {
	switch tier {
	case 1:
		return "Local"
	case 2:
		return "Private Group"
	case 3:
		return "Public Group"
	case 4:
		return "External"
	default:
		return ""
	}
}

func offlinePinMessage(ev OfflineProgressEvent) string {
	switch ev.ScopeState {
	case "done":
		return fmt.Sprintf("Download complete: %d/%d tracks.", ev.CompletedTracks, ev.TotalTracks)
	case "partial":
		return fmt.Sprintf("Partial download: %d of %d tracks are available offline.", ev.CompletedTracks, ev.TotalTracks)
	case "canceled":
		return fmt.Sprintf("Download canceled: %d tracks kept offline.", ev.CompletedTracks)
	case "paused":
		return fmt.Sprintf("Download paused: %d of %d tracks are available offline.", ev.CompletedTracks, ev.TotalTracks)
	case "error":
		return "Download failed."
	default:
		return "Download stopped."
	}
}

// CancelTicket is the snapshot returned by BeginCancel/Pause.
type CancelTicket struct {
	ScopeKey  string
	Done      <-chan struct{}
	Transfers []string
	TempPaths []string
	DestPaths []string
	DestKeys  map[string]string
	Paused    bool
}

// BeginCancel/Pause ticket captures the job state before cancellation.
func (m *OfflinePinManager) BeginCancel(scopeType, scopeID string, pause bool) (*CancelTicket, bool) {
	if m == nil {
		return nil, false
	}
	key := OfflineScopeKey(scopeType, scopeID, "")
	m.jobMu.Lock()
	job := m.activeJobs[key]
	if job == nil {
		if m.pendingCancels == nil {
			m.pendingCancels = map[string]string{}
		}
		if pause {
			m.pendingCancels[key] = "pause"
		} else {
			m.pendingCancels[key] = "cancel"
		}
		m.jobMu.Unlock()
		return nil, false
	}
	m.jobMu.Unlock()
	job.mu.Lock()
	job.cancelReason = "cancel"
	if pause {
		job.cancelReason = "pause"
		job.pauseRequested = true
	}
	ticket := &CancelTicket{
		ScopeKey: key, Done: job.done, Transfers: job.transferIDsLocked(),
		TempPaths: job.tempListLocked(), DestPaths: job.destListLocked(),
		DestKeys: job.destKeysLocked(), Paused: pause,
	}
	job.mu.Unlock()
	job.cancel()
	return ticket, true
}

func (j *offlinePinJob) transferIDsLocked() []string {
	out := make([]string, 0, len(j.transfers))
	for id := range j.transfers {
		out = append(out, id)
	}
	return out
}

func (j *offlinePinJob) tempListLocked() []string {
	out := make([]string, 0, len(j.tempPaths))
	for p := range j.tempPaths {
		out = append(out, p)
	}
	return out
}

func (j *offlinePinJob) destListLocked() []string {
	out := make([]string, 0, len(j.destPaths))
	for p := range j.destPaths {
		out = append(out, p)
	}
	return out
}

func (m *OfflinePinManager) takePendingCancelLocked(scopeKey string) string {
	if m.pendingCancels == nil {
		return ""
	}
	reason := m.pendingCancels[scopeKey]
	delete(m.pendingCancels, scopeKey)
	return reason
}

// Cancel requests cancellation of one active scope. It returns false when nothing is running.
func (m *OfflinePinManager) Cancel(scopeType, scopeID string) bool {
	ticket, ok := m.BeginCancel(scopeType, scopeID, false)
	return ok && ticket != nil
}

// Pause requests a pause of one active multi-track scope.
func (m *OfflinePinManager) Pause(scopeType, scopeID string) (*CancelTicket, bool) {
	return m.BeginCancel(scopeType, scopeID, true)
}

// SkipTrack marks a pending track in an active scope as skipped.
func (m *OfflinePinManager) SkipTrack(scopeType, scopeID, trackKey string) bool {
	if m == nil || strings.TrimSpace(trackKey) == "" {
		return false
	}
	key := OfflineScopeKey(scopeType, scopeID, "")
	m.jobMu.Lock()
	job := m.activeJobs[key]
	m.jobMu.Unlock()
	if job == nil {
		return false
	}
	job.mu.Lock()
	if job.skipped == nil {
		job.skipped = map[string]string{}
	}
	job.skipped[trackKey] = "skipped"
	job.mu.Unlock()
	return true
}

// TransferReferencedByOtherScope reports whether another active job still needs id.
func (m *OfflinePinManager) TransferReferencedByOtherScope(scopeKey, transferID string) bool {
	if m == nil || strings.TrimSpace(transferID) == "" {
		return false
	}
	m.jobMu.Lock()
	defer m.jobMu.Unlock()
	for key, job := range m.activeJobs {
		if key == scopeKey {
			continue
		}
		for _, id := range job.transferIDs() {
			if id == transferID {
				return true
			}
		}
	}
	return false
}

// WithTransferCloser installs the app-side failed-transfer cleanup callback.
func (m *OfflinePinManager) WithTransferCloser(fn func(ctx context.Context, transferID string) error) *OfflinePinManager {
	if m != nil {
		m.transferCloser = fn
	}
	return m
}

func (m *OfflinePinManager) closeFailedTransfer(ctx context.Context, id string) {
	if m == nil || m.transferCloser == nil || strings.TrimSpace(id) == "" {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.transferCloser(closeCtx, id)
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
