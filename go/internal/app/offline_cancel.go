package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type OfflineCancelRequest struct {
	ScopeType         string `json:"scope_type"`
	ScopeID           string `json:"scope_id"`
	DiscardDownloaded bool   `json:"discard_downloaded,omitempty"`
	CancelCloudJobs   *bool  `json:"cancel_cloud_jobs,omitempty"`
	DropCache         bool   `json:"drop_cache,omitempty"`
	Reason            string `json:"reason,omitempty"`
}

func (r *Router) cancelOfflineScope(ctx context.Context, req OfflineCancelRequest) map[string]any {
	mgr := r.offlineMgr
	store := r.offlineStore
	if mgr == nil || store == nil {
		return map[string]any{"canceled": false, "reason": "not_running"}
	}
	norm, err := normalizeScopeForCancel(strings.ToLower(strings.TrimSpace(req.ScopeType)))
	if err != nil {
		return map[string]any{"canceled": false, "reason": "invalid_argument", "error": err.Error()}
	}
	sid := strings.TrimSpace(req.ScopeID)
	if sid == "" && norm == library.OfflineScopeLiked {
		sid = library.OfflineScopeLiked
	}
	scopeKey := library.OfflineScopeKey(norm, sid, "")
	discard := req.DiscardDownloaded
	dropCache := discard && (req.DropCache || req.DiscardDownloaded)
	warnings := make([]string, 0)
	closed := make([]string, 0)
	alreadyClosed := 0
	skippedPlayback := 0

	session, hasSession, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey)
	ticket, active := mgr.BeginCancel(norm, sid, false)
	if active && ticket != nil {
		select {
		case <-ticket.Done:
		case <-time.After(15 * time.Second):
			warnings = append(warnings, "cancel_timeout")
		}
		for _, id := range ticket.Transfers {
			if r.isPlaybackTransfer(id) {
				skippedPlayback++
				warnings = append(warnings, "transfer_in_use")
				continue
			}
			if mgr.TransferReferencedByOtherScope(scopeKey, id) {
				warnings = append(warnings, "transfer_shared_by_download")
				continue
			}
			closedID, wasClosed, warn := r.closeOneTransfer(ctx, id, dropCache)
			if closedID != "" {
				closed = append(closed, closedID)
			}
			if wasClosed {
				alreadyClosed++
			}
			if warn != "" {
				warnings = append(warnings, warn)
			}
		}
		for _, p := range ticket.TempPaths {
			_ = os.Remove(p)
		}
		r.removeOrphanDestinations(ticket.DestPaths, ticket.DestKeys, scopeKey)
	} else {
		canceledRows, _ := store.MarkScopeCanceled(ctx, norm, sid)
		if canceledRows == 0 && !hasSession {
			return map[string]any{"canceled": false, "reason": "not_running", "scope_key": scopeKey}
		}
	}

	cloudCanceled, cloudWarnings := r.cancelLinkedCloudJobs(ctx, scopeKey, sid, sessionPtr(session, hasSession), req.CancelCloudJobs)
	warnings = append(warnings, cloudWarnings...)

	discarded := 0
	var reclaimed int64
	if discard {
		unp, uErr := mgr.Unpin(ctx, "", norm, sid, "")
		if uErr != nil {
			warnings = append(warnings, "discard_busy")
		} else {
			discarded = unp.RemovedPins
			reclaimed = unp.ReclaimedBytes
		}
	}
	kept := 0
	if pins, err := store.ListPins(ctx, norm, sid, library.OfflineStatusPinned); err == nil {
		kept = len(pins)
	}
	r.finalizeCanceledSession(ctx, scopeKey)
	stats, _ := store.Stats(ctx)
	res := map[string]any{
		"canceled": true, "scope_key": scopeKey, "state": "canceled",
		"already_terminal": false, "kept_tracks": kept,
		"canceled_tracks": 0, "discarded_tracks": discarded,
		"closed_transfers": closed, "already_closed_transfers": alreadyClosed,
		"skipped_playback_transfers": skippedPlayback,
		"canceled_cloud_jobs":        cloudCanceled, "reclaimed_bytes": reclaimed,
		"warnings": warnings, "stats": stats,
		"message": "Download canceled.",
	}
	if kept > 0 {
		res["message"] = fmt.Sprintf("Download canceled: %d tracks kept offline.", kept)
	}
	_ = r.Emit("offline.updated", map[string]any{
		"action": "cancel", "scope_key": scopeKey, "scope_type": norm, "scope_id": sid,
		"canceled": true, "kept_tracks": kept, "stats": stats, "message": res["message"],
	})
	return res
}

func sessionPtr(s library.DownloadSession, ok bool) *library.DownloadSession {
	if !ok {
		return nil
	}
	return &s
}

func (r *Router) closeOneTransfer(ctx context.Context, id string, dropCache bool) (string, bool, string) {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() {
		return "", false, "not_connected"
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		resp, err := r.daemonClient.CloseTransfer(callCtx, &pbv1.CloseTransferRequest{TransferId: id, DropCache: dropCache})
		cancel()
		if err == nil && resp != nil {
			if resp.GetAlreadyClosed() {
				return "", true, ""
			}
			return id, false, ""
		}
		lastErr = err
		if status.Code(err) != codes.NotFound {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	switch {
	case errors.Is(lastErr, daemon.ErrCloseTransferUnsupported):
		return "", false, "close_unsupported"
	case status.Code(lastErr) == codes.NotFound:
		return "", false, "transfer_not_found"
	default:
		return "", false, "transfer_close_failed"
	}
}

func (r *Router) removeOrphanDestinations(paths []string, keys map[string]string, scopeKey string) {
	if r.offlineStore == nil || r.offlineMgr == nil {
		return
	}
	root := r.offlineMgr.OfflineDir()
	for _, p := range paths {
		if !withinDir(root, p) {
			continue
		}
		key := ""
		if keys != nil {
			key = keys[p]
		}
		if key != "" && !library.IsManagedPinFileName(filepath.Base(p), key) {
			continue
		}
		refs, _ := r.offlineStore.CountReferencesToLocalPath(context.Background(), p)
		if refs > 0 {
			continue
		}
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
			_ = os.Remove(p)
		}
	}
}

func withinDir(dir, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (r *Router) cancelLinkedCloudJobs(ctx context.Context, scopeKey, scopeID string, session *library.DownloadSession, mode *bool) ([]string, []string) {
	if r.debridCloud == nil {
		return nil, nil
	}
	jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: 200})
	if err != nil {
		return nil, []string{"cloud_list_failed"}
	}
	canceled := make([]string, 0)
	warnings := make([]string, 0)
	for _, job := range jobs {
		linked := job.HandoffScopeKey == scopeKey
		if session != nil && session.CloudJobID != "" && session.CloudJobID == job.JobID {
			linked = true
		}
		albumJob := job.AlbumMBID != "" && job.AlbumMBID == scopeID
		shouldCancel := linked
		if mode != nil {
			if !*mode {
				if linked {
					_ = r.suppressCloudHandoff(ctx, job)
				}
				continue
			}
			shouldCancel = linked || albumJob
		}
		if !shouldCancel {
			continue
		}
		if _, err := r.debridCloud.Cancel(ctx, job.JobID); err != nil {
			if errors.Is(err, resolvers.ErrCloudTransferActive()) {
				warnings = append(warnings, "cloud_transfer_active")
			} else {
				warnings = append(warnings, "cloud_cancel_failed")
			}
			_ = r.suppressCloudHandoff(ctx, job)
			continue
		}
		canceled = append(canceled, job.JobID)
	}
	return canceled, warnings
}

func (r *Router) suppressCloudHandoff(ctx context.Context, job library.DebridCloudJob) error {
	if r.debridCloudStore == nil {
		return nil
	}
	return r.debridCloudStore.SetHandoff(ctx, job.JobID, library.DebridCloudHandoffCanceled, "suppressed", job.HandoffScopeKey)
}

func (r *Router) finalizeCanceledSession(ctx context.Context, scopeKey string) {
	if r.downloadsStore == nil {
		return
	}
	sess, ok, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey)
	if !ok {
		return
	}
	tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
	completed, canceled := 0, 0
	for i := range tracks {
		switch tracks[i].State {
		case "pinned":
			completed++
		case "pending", "downloading", "paused", "failed":
			if tracks[i].State == "failed" {
				canceled++
			} else {
				tracks[i].State = "canceled"
				tracks[i].ErrorCode = "canceled"
				tracks[i].ErrorText = "Download canceled."
				canceled++
			}
		default:
			if tracks[i].State == "canceled" {
				canceled++
			}
		}
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, sess.SessionID, tracks)
	_ = r.downloadsStore.UpdateProgress(ctx, sess.SessionID, completed, 0, sess.UnmatchedTracks, 0, sess.BytesDone, sess.BytesTotal)
	_ = r.downloadsStore.SetState(ctx, sess.SessionID, "canceled", "", "Download canceled.", nowUnix())
	_ = r.Emit("downloads.updated", map[string]any{
		"download_id": sess.SessionID, "scope_key": scopeKey,
		"action": "cancel", "state": "canceled",
	})
}
