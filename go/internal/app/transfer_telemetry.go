package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type telemetryRow struct {
	RowID            string `json:"row_id"`
	Kind             string `json:"kind"`
	Origin           string `json:"origin"`
	Title            string `json:"title"`
	Subtitle         string `json:"subtitle,omitempty"`
	State            string `json:"state"`
	StateText        string `json:"state_text"`
	ProgressPercent  int    `json:"progress_percent"`
	ProgressText     string `json:"progress_text,omitempty"`
	BufferDetailText string `json:"buffer_detail_text,omitempty"`
	SpeedText        string `json:"speed_text,omitempty"`
	BytesText        string `json:"bytes_text,omitempty"`
	ETAText          string `json:"eta_text,omitempty"`
	Badge            string `json:"badge"`
	Cancellable      bool   `json:"cancellable"`
	CancelCommand    string `json:"cancel_command,omitempty"`
	ScopeKey         string `json:"scope_key,omitempty"`
	AlbumKey         string `json:"album_key,omitempty"`
	TransferID       string `json:"transfer_id,omitempty"`
	PiecesRoot       string `json:"pieces_root,omitempty"`
	InfoHash         string `json:"info_hash,omitempty"`
	SourceKind       string `json:"source_kind,omitempty"`
	FileIndex        int    `json:"file_index,omitempty"`
	ErrorText        string `json:"error_text,omitempty"`
	UpdatedAtMS      int64  `json:"updated_at_ms,omitempty"`
}

type telemetrySnapshot struct {
	Probed             bool           `json:"probed"`
	DaemonConnected    bool           `json:"daemon_connected"`
	TransfersSupported bool           `json:"transfers_supported"`
	DebridSupported    bool           `json:"debrid_supported"`
	ExternalSupported  bool           `json:"external_streams_supported"`
	CapabilityMessage  string         `json:"capability_message,omitempty"`
	ActiveDownloads    int            `json:"active_downloads_count"`
	BackgroundCount    int            `json:"background_count"`
	UpdatedAtMS        int64          `json:"updated_at_ms"`
	Warmup             warmupCounters `json:"warmup"`
	// UI Milestone 60.1: persisted album inspection cache population and cold
	// inspection counters (client-local; no proto field).
	InspectCache *resolvers.InspectCacheStats `json:"inspect_cache,omitempty"`
	Rows         []telemetryRow               `json:"rows"`
}

type speedSample struct {
	value  float64
	lastAt time.Time
	lastB  int64
}

type transferTelemetryHub struct {
	mu       sync.Mutex
	now      func() time.Time
	interval time.Duration
	lastEmit time.Time
	timer    *time.Timer
	stopped  bool
	emit     func(string, any)

	watcher      *daemon.TransferWatcher
	offline      *library.OfflinePinManager
	offlineStore *library.OfflinePinStore
	prefetch     *resolvers.PrefetchManager
	albumCache   *library.AlbumCacheManager
	daemon       *daemon.Client
	metrics      *resolvers.DebridMetrics

	offlineScopes   map[string]library.OfflineProgressEvent
	dismissedScopes map[string]int64
	speeds          map[string]*speedSample
}

func newTransferTelemetryHub(
	watcher *daemon.TransferWatcher,
	offline *library.OfflinePinManager,
	offlineStore *library.OfflinePinStore,
	prefetch *resolvers.PrefetchManager,
	albumCache *library.AlbumCacheManager,
	daemonClient *daemon.Client,
	emit func(string, any),
	metrics *resolvers.DebridMetrics,
) *transferTelemetryHub {
	return &transferTelemetryHub{
		now:             func() time.Time { return time.Now().UTC() },
		interval:        500 * time.Millisecond,
		emit:            emit,
		watcher:         watcher,
		offline:         offline,
		offlineStore:    offlineStore,
		prefetch:        prefetch,
		albumCache:      albumCache,
		daemon:          daemonClient,
		metrics:         metrics,
		offlineScopes:   make(map[string]library.OfflineProgressEvent),
		dismissedScopes: make(map[string]int64),
		speeds:          make(map[string]*speedSample),
	}
}

func (h *transferTelemetryHub) WithClock(fn func() time.Time) *transferTelemetryHub {
	if h != nil && fn != nil {
		h.now = fn
	}
	return h
}

func (h *transferTelemetryHub) WithInterval(d time.Duration) *transferTelemetryHub {
	if h != nil && d > 0 {
		h.interval = d
	}
	return h
}

func (h *transferTelemetryHub) Stop() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.stopped = true
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.mu.Unlock()
}

func (h *transferTelemetryHub) OnTransfer(_ string, st *pbv1.TransferStatus) {
	if h == nil || st == nil {
		return
	}
	h.mu.Lock()
	h.trackSpeedLocked(st.GetTransferId(), int64(st.GetBytesDownloaded()), int64(st.GetDownloadBps()))
	h.mu.Unlock()
	if h.metrics != nil {
		h.metrics.ObserveTransfer(st)
	}
	h.schedule(false)
}

func (h *transferTelemetryHub) OnPrefetch(_ string, _ any) {
	h.schedule(false)
}

func (h *transferTelemetryHub) OnAlbumCache(_ string, _ any) {
	h.schedule(false)
}

// OnOffline stores the scope snapshot and returns an enriched copy for the ABI
// event. The second return value is false when the event must not be forwarded
// (a dismissed scope's late event, or a regressive snapshot older than the one
// already retained).
func (h *transferTelemetryHub) OnOffline(ev library.OfflineProgressEvent) (library.OfflineProgressEvent, bool) {
	if h == nil {
		return ev, true
	}
	h.mu.Lock()
	if h.isDismissedLocked(ev) {
		h.mu.Unlock()
		return ev, false
	}
	if existing, ok := h.offlineScopes[ev.ScopeKey]; ok && existing.UpdatedAtMS > ev.UpdatedAtMS {
		h.mu.Unlock()
		return existing, false
	}
	if ev.Phase == "downloading" {
		sample := h.speeds["offline:"+ev.ScopeKey]
		if sample == nil {
			sample = &speedSample{}
			h.speeds["offline:"+ev.ScopeKey] = sample
		}
		h.updateSpeed(sample, ev.BytesDone, h.now())
		ev.SpeedText = formatSpeedText(sample.value)
	} else if ev.Phase == "pinned" || ev.Phase == "failed" || ev.Phase == "canceled" {
		delete(h.speeds, "offline:"+ev.ScopeKey)
	}
	h.offlineScopes[ev.ScopeKey] = ev
	h.mu.Unlock()
	h.schedule(ev.Phase != "downloading")
	return ev, true
}

// maxDismissedOfflineScopes bounds the memory-only dismissal tombstones.
const maxDismissedOfflineScopes = 64

// isDismissedLocked reports whether ev belongs to a dismissed run. A later
// event (new run) clears the tombstone and is accepted.
func (h *transferTelemetryHub) isDismissedLocked(ev library.OfflineProgressEvent) bool {
	threshold, ok := h.dismissedScopes[ev.ScopeKey]
	if !ok {
		return false
	}
	if ev.UpdatedAtMS > threshold {
		delete(h.dismissedScopes, ev.ScopeKey)
		return false
	}
	return true
}

// DismissOfflineScope removes one retained offline snapshot from the telemetry
// hub. It is memory-only: offline pins, files, and download history are never
// touched. The removed event's timestamp becomes a tombstone so a late
// duplicate progress event cannot resurrect the card.
func (h *transferTelemetryHub) DismissOfflineScope(scopeKey string) (library.OfflineProgressEvent, bool) {
	if h == nil || strings.TrimSpace(scopeKey) == "" {
		return library.OfflineProgressEvent{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ev, ok := h.offlineScopes[scopeKey]
	if !ok {
		return library.OfflineProgressEvent{}, false
	}
	delete(h.offlineScopes, scopeKey)
	delete(h.speeds, "offline:"+scopeKey)
	threshold := ev.UpdatedAtMS
	if threshold <= 0 {
		threshold = h.now().UnixMilli()
	}
	if len(h.dismissedScopes) >= maxDismissedOfflineScopes {
		var oldestKey string
		var oldest int64
		for k, v := range h.dismissedScopes {
			if oldestKey == "" || v < oldest {
				oldestKey, oldest = k, v
			}
		}
		if oldestKey != "" {
			delete(h.dismissedScopes, oldestKey)
		}
	}
	h.dismissedScopes[scopeKey] = threshold
	return ev, true
}

// ClearOfflineDismissed removes the tombstone for a scope when a new run starts
// (pin, retry, resume), so the new run's first event is always forwarded.
func (h *transferTelemetryHub) ClearOfflineDismissed(scopeKey string) {
	if h == nil || strings.TrimSpace(scopeKey) == "" {
		return
	}
	h.mu.Lock()
	delete(h.dismissedScopes, scopeKey)
	h.mu.Unlock()
}

func (h *transferTelemetryHub) Snapshot(ctx context.Context) telemetrySnapshot {
	if h == nil {
		return telemetrySnapshot{}
	}
	now := h.now()
	out := telemetrySnapshot{
		Probed:          false,
		DaemonConnected: false,
		UpdatedAtMS:     now.UnixMilli(),
		Rows:            make([]telemetryRow, 0, 16),
	}
	if h.daemon != nil {
		caps := h.daemon.Capabilities()
		out.Probed = caps.Probed
		out.DaemonConnected = h.daemon.IsConnected()
		out.TransfersSupported = caps.Supports(daemon.FeatureTransfers)
		out.DebridSupported = caps.Supports(daemon.FeatureDebrid)
		out.ExternalSupported = caps.Supports(daemon.FeatureExternalStreams)
		if !out.TransfersSupported {
			out.CapabilityMessage = daemon.FeatureDisabledMessage(daemon.FeatureTransfers)
		}
	}

	h.mu.Lock()
	offlineEvents := make(map[string]library.OfflineProgressEvent, len(h.offlineScopes))
	for k, v := range h.offlineScopes {
		offlineEvents[k] = v
	}
	speeds := make(map[string]*speedSample, len(h.speeds))
	for k, v := range h.speeds {
		cp := *v
		speeds[k] = &cp
	}
	h.mu.Unlock()

	for _, ev := range offlineEvents {
		if ev.ScopeState == "done" || ev.ScopeState == "error" || ev.ScopeState == "canceled" {
			// Keep terminal rows only for a short tombstone window.
			if now.Sub(time.UnixMilli(ev.UpdatedAtMS)) > 5*time.Second {
				continue
			}
		}
		title := ev.Title
		if title == "" && len(ev.Tracks) > 0 {
			title = ev.Tracks[0].Title
		}
		if title == "" {
			title = ev.ScopeID
		}
		row := telemetryRow{
			RowID: "offline:" + ev.ScopeKey, Kind: "download", Origin: "user",
			Title: title, Subtitle: ev.ProgressText,
			State: ev.ScopeState, StateText: stateText(ev.ScopeState),
			ProgressPercent: ev.Percent, ProgressText: ev.ProgressText,
			SpeedText: ev.SpeedText, Badge: "Offline",
			Cancellable:   ev.ScopeState == "starting" || ev.ScopeState == "resolving" || ev.ScopeState == "downloading" || ev.ScopeState == "finalizing",
			CancelCommand: "offline.cancel", ScopeKey: ev.ScopeKey,
			ErrorText:   ev.ErrorText,
			UpdatedAtMS: ev.UpdatedAtMS,
		}
		if row.Cancellable {
			out.ActiveDownloads++
		}
		if row.ProgressPercent >= 0 {
			row.ProgressText = fmt.Sprintf("%d%%", row.ProgressPercent)
		}
		out.Rows = append(out.Rows, row)
	}

	if h.watcher != nil && h.watcher.Active() {
		prefetchTitles := make(map[string]resolvers.PrefetchWarm)
		if h.prefetch != nil {
			for _, w := range h.prefetch.Status(0) {
				prefetchTitles[w.TransferID] = w
			}
		}
		for _, st := range h.watcher.Snapshot("") {
			if st == nil {
				continue
			}
			row := telemetryRow{
				RowID: "stream:" + st.GetTransferId(), Kind: "stream", Origin: "stream",
				Title: basenameOr(st.GetFilePath(), "Transfer"),
				State: strings.ToLower(daemon.FormatTransferState(st.GetState())),
				Badge: "Stream", TransferID: st.GetTransferId(),
				PiecesRoot: st.GetPiecesRoot(), InfoHash: st.GetInfoHash(),
				SourceKind: daemon.FormatTransferSourceKind(st.GetSourceKind()),
				FileIndex:  int(st.GetFileIndex()), UpdatedAtMS: st.GetUpdatedAtMs(),
				ErrorText: sanitizeTelemetryText(st.GetErrorMessage()),
			}
			if w, ok := prefetchTitles[st.GetTransferId()]; ok {
				row.Origin = "prefetch"
				row.Badge = prefetchBadge(w)
				row.Kind = "prefetch"
				if w.TrackKey != "" {
					row.Title = w.TrackKey
				}
			}
			total := int64(st.GetTotalBytes())
			ready := int64(st.GetBufferReadyBytes())
			row.ProgressPercent = library.OfflinePercent(ready, total)
			row.BytesText = formatBytesText(int64(st.GetBytesDownloaded()), total)
			sample := speeds[st.GetTransferId()]
			if sample != nil && now.Sub(sample.lastAt) < 2*time.Second {
				row.SpeedText = formatSpeedText(sample.value)
			}
			remaining := total - int64(st.GetBytesDownloaded())
			if remaining > 0 && sample != nil && sample.value > 0 {
				row.ETAText = formatETAText(remaining, sample.value)
			}
			if row.ProgressPercent >= 0 {
				row.ProgressText = fmt.Sprintf("%d%%", row.ProgressPercent)
				row.BufferDetailText = "Buffering " + row.ProgressText
				if row.SpeedText != "" {
					row.BufferDetailText += " • " + row.SpeedText
				}
			} else if row.State == "buffering" {
				row.BufferDetailText = "Buffering…"
			}
			row.StateText = stateText(row.State)
			if row.State == "buffering" || row.State == "downloading" {
				row.Cancellable = false
			}
			out.Rows = append(out.Rows, row)
		}
	}

	if h.albumCache != nil {
		if jobs, err := h.albumCache.Status(ctx, ""); err == nil {
			for _, job := range jobs {
				if job.State != library.AlbumCacheStateQueued && job.State != library.AlbumCacheStateRunning {
					continue
				}
				percent := library.OfflinePercent(job.BytesDone, job.BytesTotal)
				out.Rows = append(out.Rows, telemetryRow{
					RowID: "album:" + job.AlbumKey, Kind: "album_cache", Origin: "auto",
					Title: job.AlbumKey, State: job.State, StateText: stateText(job.State),
					ProgressPercent: percent, Badge: "Auto-cache",
					Cancellable: true, CancelCommand: "cache.album.cancel", AlbumKey: job.AlbumKey,
					ProgressText: fmt.Sprintf("%d/%d tracks", job.CompletedTracks, job.TotalTracks),
					BytesText:    formatBytesText(job.BytesDone, job.BytesTotal),
					ErrorText:    sanitizeTelemetryText(job.LastError),
				})
				out.BackgroundCount++
			}
		}
	}

	if h.prefetch != nil {
		matched := make(map[string]bool)
		for _, row := range out.Rows {
			if row.Kind == "prefetch" {
				matched[row.TransferID] = true
			}
		}
		for _, w := range h.prefetch.Status(0) {
			if w.TransferID != "" && matched[w.TransferID] {
				continue
			}
			if w.WarmState == "ready" || w.WarmState == "resolved" || w.WarmState == "opening" || w.WarmState == "warming" {
				out.Rows = append(out.Rows, telemetryRow{
					RowID: "prefetch:" + fmt.Sprint(w.TrackKey), Kind: "prefetch", Origin: "prefetch",
					Title: w.TrackKey, State: w.WarmState, StateText: stateText(w.WarmState),
					ProgressPercent: library.OfflinePercent(int64(w.BufferReadyBytes), int64(w.TotalBytes)),
					Badge:           prefetchBadge(w), PiecesRoot: w.CandidateID,
					BytesText: formatBytesText(int64(w.BufferReadyBytes), int64(w.TotalBytes)),
				})
				out.BackgroundCount++
			}
		}
	}

	if len(out.Rows) > 50 {
		out.Rows = out.Rows[:50]
	}
	return out
}

func (h *transferTelemetryHub) schedule(force bool) {
	if h == nil || h.emit == nil {
		return
	}
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return
	}
	now := h.now()
	if force || h.lastEmit.IsZero() || now.Sub(h.lastEmit) >= h.interval {
		h.lastEmit = now
		h.mu.Unlock()
		h.emitSnapshot()
		return
	}
	if h.timer == nil {
		delay := h.interval - now.Sub(h.lastEmit)
		h.timer = time.AfterFunc(delay, func() {
			h.mu.Lock()
			if h.stopped {
				h.timer = nil
				h.mu.Unlock()
				return
			}
			h.timer = nil
			h.lastEmit = h.now()
			h.mu.Unlock()
			h.emitSnapshot()
		})
	}
	h.mu.Unlock()
}

func (h *transferTelemetryHub) emitSnapshot() {
	if h == nil || h.emit == nil {
		return
	}
	snap := h.Snapshot(context.Background())
	h.emit("transfers.updated", snap)
}

func (h *transferTelemetryHub) trackSpeedLocked(id string, downloaded, bps int64) {
	if id == "" {
		return
	}
	s := h.speeds[id]
	if s == nil {
		s = &speedSample{}
		h.speeds[id] = s
	}
	if bps > 0 {
		if s.value == 0 {
			s.value = float64(bps)
		} else {
			s.value = 0.6*s.value + 0.4*float64(bps)
		}
		s.lastAt = h.now()
	}
	if downloaded > 0 {
		s.lastB = downloaded
	}
}

func (h *transferTelemetryHub) updateSpeed(s *speedSample, done int64, now time.Time) {
	if s == nil {
		return
	}
	if s.lastAt.IsZero() {
		s.lastAt = now
		s.lastB = done
		return
	}
	dt := now.Sub(s.lastAt).Seconds()
	if dt <= 0 {
		return
	}
	delta := done - s.lastB
	if delta < 0 {
		delta = 0
	}
	rate := float64(delta) / dt
	if s.value == 0 {
		s.value = rate
	} else {
		s.value = 0.6*s.value + 0.4*rate
	}
	s.lastAt = now
	s.lastB = done
}

func stateText(state string) string {
	switch strings.ToLower(state) {
	case "starting", "queued":
		return "Queued"
	case "resolving", "opening":
		return "Resolving"
	case "downloading", "warming", "running":
		return "Downloading"
	case "buffering":
		return "Buffering"
	case "streaming":
		return "Streaming"
	case "seeding":
		return "Seeding"
	case "completed", "done", "pinned", "ready", "resolved", "warmed":
		return "Completed"
	case "partial":
		return "Partially downloaded"
	case "error", "failed":
		return "Failed"
	case "canceled":
		return "Canceled"
	default:
		parts := strings.Fields(strings.ReplaceAll(state, "_", " "))
		for i, part := range parts {
			if part == "" {
				continue
			}
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
		return strings.Join(parts, " ")
	}
}

func formatBytesText(done, total int64) string {
	if total <= 0 {
		if done <= 0 {
			return ""
		}
		return formatBytesIEC(done)
	}
	return formatBytesIEC(done) + " / " + formatBytesIEC(total)
}

func formatSpeedText(bps float64) string {
	if bps <= 0 {
		return ""
	}
	return formatBytesIEC(int64(bps)) + "/s"
}

func formatETAText(remaining int64, bps float64) string {
	if remaining <= 0 || bps <= 0 {
		return ""
	}
	sec := int64(float64(remaining) / bps)
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm %ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh %dm", sec/3600, (sec%3600)/60)
}

func formatBytesIEC(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}

func sanitizeTelemetryText(s string) string {
	return strings.TrimSpace(debuglog.SanitizeText(s))
}

func basenameOr(path, fallback string) string {
	if b := filepath.Base(strings.TrimSpace(path)); b != "" && b != "." && b != string(filepath.Separator) {
		return b
	}
	return fallback
}

// prefetchBadge labels album warmup entries without exposing album metadata.
func prefetchBadge(w resolvers.PrefetchWarm) string {
	if strings.EqualFold(strings.TrimSpace(w.QueueKind), "album") {
		return "Album warmup"
	}
	return "Next track"
}

// OfflineSnapshot returns the latest progress event for a scope.
func (h *transferTelemetryHub) OfflineSnapshot(scopeKey string) (library.OfflineProgressEvent, bool) {
	if h == nil {
		return library.OfflineProgressEvent{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ev, ok := h.offlineScopes[scopeKey]
	return ev, ok
}

// AggregateDownloadBPS sums the latest speed samples.
func (h *transferTelemetryHub) AggregateDownloadBPS() int64 {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var total int64
	for _, s := range h.speeds {
		total += int64(s.value)
	}
	return total
}

// OfflineScopes returns all retained offline progress events.
func (h *transferTelemetryHub) OfflineScopes() []library.OfflineProgressEvent {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]library.OfflineProgressEvent, 0, len(h.offlineScopes))
	for _, ev := range h.offlineScopes {
		out = append(out, ev)
	}
	return out
}
