package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// TransferObserver receives every deduplicated transfer event (state changes, first/last
// progress samples, snapshots and ends). It runs on the watcher goroutine.
type TransferObserver func(eventKind string, st *pbv1.TransferStatus)

// TransferWatcher owns the single long-lived WatchTransfers stream and an in-memory
// snapshot of active/recent transfers used by readiness and by debrid.transfers.
type TransferWatcher struct {
	client   *Client
	logger   *slog.Logger
	emit     func(eventType string, payload any)
	observer TransferObserver

	mu         sync.RWMutex
	statuses   map[string]*pbv1.TransferStatus
	lastEmit   map[string]time.Time
	active     bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	refreshReq chan struct{}
}

// NewTransferWatcher creates a watcher bound to client. emit may be nil in tests.
func NewTransferWatcher(client *Client, logger *slog.Logger, emit func(string, any)) *TransferWatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &TransferWatcher{
		client:     client,
		logger:     logger,
		emit:       emit,
		statuses:   make(map[string]*pbv1.TransferStatus),
		lastEmit:   make(map[string]time.Time),
		refreshReq: make(chan struct{}, 1),
	}
}

// WithObserver installs a synchronous observer (prefetch readiness).
func (w *TransferWatcher) WithObserver(obs TransferObserver) *TransferWatcher {
	w.observer = obs
	return w
}

// Start launches the watcher once; subsequent calls are no-ops.
func (w *TransferWatcher) Start(ctx context.Context) {
	if w == nil || w.client == nil {
		return
	}
	w.mu.Lock()
	if w.cancel != nil {
		w.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.active = true
	w.wg.Add(1)
	w.mu.Unlock()
	go w.loop(runCtx)
}

// Stop cancels the watcher and waits for the loop.
func (w *TransferWatcher) Stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	w.active = false
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.wg.Wait()
}

// Active reports whether the watcher loop is running.
func (w *TransferWatcher) Active() bool {
	if w == nil {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.active
}

// Refresh asks the loop to re-seed from GetTransferStatus.
func (w *TransferWatcher) Refresh() {
	if w == nil {
		return
	}
	select {
	case w.refreshReq <- struct{}{}:
	default:
	}
}

// Snapshot returns copies of the current statuses, optionally filtered by transfer id.
func (w *TransferWatcher) Snapshot(transferID string) []*pbv1.TransferStatus {
	if w == nil {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]*pbv1.TransferStatus, 0, len(w.statuses))
	for id, st := range w.statuses {
		if transferID != "" && id != transferID {
			continue
		}
		out = append(out, cloneTransferStatus(st))
	}
	// Stable order: most recently updated first, then id.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			a, b := out[j-1], out[j]
			if a.GetUpdatedAtMs() > b.GetUpdatedAtMs() || (a.GetUpdatedAtMs() == b.GetUpdatedAtMs() && a.GetTransferId() <= b.GetTransferId()) {
				break
			}
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// StatusFor returns a copy of one transfer status.
func (w *TransferWatcher) StatusFor(transferID string) (*pbv1.TransferStatus, bool) {
	if w == nil || transferID == "" {
		return nil, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	st, ok := w.statuses[transferID]
	if !ok {
		return nil, false
	}
	return cloneTransferStatus(st), true
}

// Upsert records a status and emits an event subject to throttling.
func (w *TransferWatcher) Upsert(kind string, st *pbv1.TransferStatus) {
	if w == nil || st == nil || st.GetTransferId() == "" {
		return
	}
	id := st.GetTransferId()
	now := time.Now()
	w.mu.Lock()
	prev := w.statuses[id]
	changed := prev == nil || prev.GetState() != st.GetState()
	if kind == "" {
		kind = "PROGRESS"
	}
	if kind == "PROGRESS" && !changed {
		if last, ok := w.lastEmit[id]; ok && now.Sub(last) < time.Second {
			w.statuses[id] = cloneTransferStatus(st)
			w.mu.Unlock()
			return
		}
	}
	w.statuses[id] = cloneTransferStatus(st)
	w.lastEmit[id] = now
	if kind == "ENDED" {
		delete(w.statuses, id)
		delete(w.lastEmit, id)
	}
	w.mu.Unlock()

	if w.observer != nil {
		w.observer(kind, cloneTransferStatus(st))
	}
	if w.emit != nil {
		w.emit("debrid.transfer.updated", map[string]any{
			"event_kind": kind,
			"status":     TransferStatusJSON(st),
		})
	}
}

// TransferStatusJSON projects TransferStatus with stable snake_case keys and no secrets.
func TransferStatusJSON(st *pbv1.TransferStatus) map[string]any {
	if st == nil {
		return nil
	}
	return map[string]any{
		"transfer_id":        st.GetTransferId(),
		"group_id":           st.GetGroupId(),
		"pieces_root":        st.GetPiecesRoot(),
		"info_hash":          st.GetInfoHash(),
		"file_index":         st.GetFileIndex(),
		"file_path":          st.GetFilePath(),
		"source_kind":        FormatTransferSourceKind(st.GetSourceKind()),
		"state":              FormatTransferState(st.GetState()),
		"bytes_downloaded":   st.GetBytesDownloaded(),
		"total_bytes":        st.GetTotalBytes(),
		"buffer_ready_bytes": st.GetBufferReadyBytes(),
		"download_bps":       st.GetDownloadBps(),
		"upload_bps":         st.GetUploadBps(),
		"seeders":            st.GetSeeders(),
		"peers":              st.GetPeers(),
		"error_message":      st.GetErrorMessage(),
		"updated_at_ms":      st.GetUpdatedAtMs(),
		"source_kind_raw":    int32(st.GetSourceKind()),
	}
}

func cloneTransferStatus(st *pbv1.TransferStatus) *pbv1.TransferStatus {
	if st == nil {
		return nil
	}
	if cloned, ok := proto.Clone(st).(*pbv1.TransferStatus); ok {
		return cloned
	}
	return nil
}

func (w *TransferWatcher) loop(ctx context.Context) {
	defer w.wg.Done()
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		if w.client == nil || !w.client.IsConnected() {
			if !sleepOrDone(ctx, time.Second) {
				return
			}
			continue
		}
		if err := w.refresh(ctx); err != nil {
			if isUnsupportedErr(err) {
				// A reconnect or daemon upgrade can add support later; retry after a pause.
				w.logger.Debug("transfer telemetry unsupported by peerpolisd")
				if !sleepOrDone(ctx, 30*time.Second) {
					return
				}
				continue
			}
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		stream, err := w.client.WatchTransfers(ctx, &pbv1.WatchTransfersRequest{MinIntervalMs: 750})
		if err != nil {
			if isUnsupportedErr(err) {
				w.logger.Debug("transfer watch unsupported by peerpolisd")
				if !sleepOrDone(ctx, 30*time.Second) {
					return
				}
				continue
			}
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		backoff = time.Second
		for {
			ev, recvErr := stream.Recv()
			if recvErr != nil {
				if isUnsupportedErr(recvErr) {
					return
				}
				break
			}
			if ev != nil && ev.GetStatus() != nil {
				w.Upsert(FormatTransferEventKind(ev.GetKind()), ev.GetStatus())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = nextBackoff(backoff)
		case <-w.refreshReq:
		}
	}
}

func (w *TransferWatcher) refresh(ctx context.Context) error {
	resp, err := w.client.GetTransferStatus(ctx, &pbv1.GetTransferStatusRequest{})
	if err != nil {
		return err
	}
	for _, st := range resp.GetTransfers() {
		w.Upsert("SNAPSHOT", st)
	}
	return nil
}

func isUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := IsFeatureUnsupported(err); ok {
		return true
	}
	return status.Code(err) == codes.Unimplemented
}

func nextBackoff(cur time.Duration) time.Duration {
	next := cur * 2
	if next > 15*time.Second {
		next = 15 * time.Second
	}
	return next
}

func sleepOrDone(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// ErrCloseTransferUnsupported reports that the connected daemon predates core M14
// CloseTransfer. Album warmup is resolve-only in UI M15 and must not rely on this
// method; the wrapper exists as the only sanctioned close seam for future callers.
var ErrCloseTransferUnsupported = errors.New("connected daemon does not support CloseTransfer")

// CloseTransfer executes DaemonService.CloseTransfer. Callers must send exactly one
// identifier (transfer_id, or info_hash plus file_index for a file-scoped close) and
// must leave DropCache false when they only want to stop passive warmth. File-scoped
// closes mark the file closed while the shared swarm survives; see the UI M15 review.
func (c *Client) CloseTransfer(ctx context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error) {
	if c == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.CloseTransferRequest{}
	}
	resp, err := svc.CloseTransfer(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			st := c.Status()
			return nil, fmt.Errorf("%w (connected daemon version=%q at %s): %v",
				ErrCloseTransferUnsupported, st.Version, st.GRPCAddr, err)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned empty CloseTransfer response")
	}
	return resp, nil
}
