package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type OfflinePauseRequest struct {
	ScopeType string `json:"scope_type"`
	ScopeID   string `json:"scope_id"`
}

type OfflineResumeRequest struct {
	ScopeType  string `json:"scope_type"`
	ScopeID    string `json:"scope_id"`
	DownloadID string `json:"download_id,omitempty"`
}

func (r *Router) handleOfflinePause(ctx context.Context, reqJSON []byte) []byte {
	var req OfflinePauseRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid offline.pause request."))
	}
	norm, err := normalizeScopeForCancel(req.ScopeType)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if norm == library.OfflineScopeTrack {
		return EncodeErrorCode("not_pausable", errors.New("Only multi-track downloads can be paused."))
	}
	scopeKey := library.OfflineScopeKey(norm, req.ScopeID, "")
	ticket, ok := r.offlineMgr.Pause(norm, req.ScopeID)
	if !ok {
		if sess, found, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey); found && sess.State == "paused" {
			return EncodeOK(map[string]any{"paused": true, "scope_key": scopeKey, "already_paused": true})
		}
		return EncodeErrorCode("not_running", errors.New("This download is not running."))
	}
	if ticket != nil {
		select {
		case <-ticket.Done:
		case <-time.After(15 * time.Second):
		}
		for _, id := range ticket.Transfers {
			if r.isPlaybackTransfer(id) || r.offlineMgr.TransferReferencedByOtherScope(scopeKey, id) {
				continue
			}
			_, _, _ = r.closeOneTransfer(ctx, id, false)
		}
	}
	kept, remaining := 0, 0
	if sess, found, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey); found {
		tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
		for i := range tracks {
			switch tracks[i].State {
			case "pinned":
				kept++
			case "pending", "downloading", "paused":
				tracks[i].State = "paused"
				tracks[i].Percent = -1
				remaining++
			}
		}
		_ = r.downloadsStore.ReplaceTracks(ctx, sess.SessionID, tracks)
		_ = r.downloadsStore.SetState(ctx, sess.SessionID, "paused", "", "", 0)
		_ = r.Emit("downloads.updated", map[string]any{
			"download_id": sess.SessionID, "scope_key": scopeKey, "action": "pause", "state": "paused",
		})
	}
	return EncodeOK(map[string]any{
		"paused": true, "scope_key": scopeKey, "kept_tracks": kept,
		"remaining_tracks": remaining, "message": "Download paused.",
	})
}

func (r *Router) handleOfflineResume(ctx context.Context, reqJSON []byte) []byte {
	var req OfflineResumeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid offline.resume request."))
	}
	norm, err := normalizeScopeForCancel(req.ScopeType)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	scopeKey := library.OfflineScopeKey(norm, req.ScopeID, "")
	sess, found, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey)
	if !found || sess.State != "paused" {
		return EncodeErrorCode("nothing_to_resume", errors.New("There is nothing left to resume."))
	}
	if req.DownloadID != "" && req.DownloadID != sess.SessionID {
		return EncodeErrorCode("nothing_to_resume", errors.New("There is nothing left to resume."))
	}
	tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
	plan := &offlinePinPlan{Total: sess.TotalTracks}
	baseline := 0
	unmatched := make([]library.OfflineTrackSpec, 0)
	for _, tr := range tracks {
		spec := library.OfflineTrackSpec{
			TrackKey: tr.TrackKey, RecordingMBID: tr.RecordingMBID, Title: tr.Title,
			ArtistName: tr.ArtistName, AlbumTitle: tr.AlbumTitle, DurationMS: tr.DurationMS,
		}
		plan.Specs = append(plan.Specs, spec)
		switch tr.State {
		case "pinned":
			baseline++
		case "unmatched":
			unmatched = append(unmatched, spec)
		case "pending", "paused":
			plan.Items = append(plan.Items, library.OfflinePinItem{Spec: spec})
		}
	}
	if len(plan.Items) == 0 {
		return EncodeErrorCode("nothing_to_resume", errors.New("There is nothing left to resume."))
	}
	plan.Baseline = baseline
	plan.Unmatched = unmatched
	_ = r.downloadsStore.SetState(ctx, sess.SessionID, "active", "", "", 0)
	r.telemetry.ClearOfflineDismissed(scopeKey)
	pinItems := plan.Items
	unregisterActive := func() {}
	if norm == library.OfflineScopeAlbum && r.offlineMgr != nil && !r.offlineMgr.ScopeActive(norm, req.ScopeID) {
		plan.Items, unregisterActive = r.registerActiveOfflineAlbumDownload(norm, req.ScopeID, plan.Specs, plan.Items, offlinePinSourceInfo{})
		pinItems = plan.Items
	}
	defer unregisterActive()
	res, err := r.offlineMgr.PinItemsWithOptions(ctx, norm, req.ScopeID, pinItems, library.OfflinePinOptions{
		ExpectedTotalTracks: plan.Total,
		CompletedBaseline:   baseline,
		UnmatchedTracks:     len(unmatched),
		PreservedTracks:     preservedProgressFromSessionTracks(tracks),
	})
	if err != nil {
		if errors.Is(err, library.ErrOfflineBusy) {
			_ = r.downloadsStore.SetState(ctx, sess.SessionID, "paused", "", "", 0)
			return EncodeErrorCode("busy", errors.New("Another download is already running."))
		}
		return EncodeErrorCode("internal", errors.New("Could not resume the download."))
	}
	r.finalizeDownloadSession(ctx, &sess, plan, res)
	_ = r.Emit("offline.updated", map[string]any{
		"action": "resume", "scope_key": scopeKey, "download_id": sess.SessionID,
		"message": res.Message, "stats": res.Stats,
	})
	return EncodeOK(map[string]any{
		"resumed": true, "scope_key": scopeKey, "download_id": sess.SessionID,
		"remaining_tracks": len(plan.Items), "message": res.Message,
	})
}
