package app

import (
	"context"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func preservedProgressFromSessionTracks(tracks []library.DownloadSessionTrack) []library.OfflineTrackProgress {
	if len(tracks) == 0 {
		return nil
	}
	out := make([]library.OfflineTrackProgress, 0, len(tracks))
	for i, tr := range tracks {
		pt := library.OfflineTrackProgress{
			Index:       i,
			TrackKey:    tr.TrackKey,
			Title:       tr.Title,
			BytesDone:   tr.BytesDone,
			TotalBytes:  tr.BytesTotal,
			ErrorCode:   tr.ErrorCode,
			ErrorText:   tr.ErrorText,
			SourceTier:  tr.SourceTier,
			SourceLabel: tr.SourceLabel,
			Percent:     tr.Percent,
		}
		switch tr.State {
		case "pinned":
			pt.Phase = "pinned"
			pt.Status = library.OfflineStatusPinned
			pt.Percent = 100
			pt.ErrorCode = ""
			pt.ErrorText = ""
		case "canceled":
			pt.Phase = "canceled"
			pt.Status = library.OfflineStatusError
			if pt.Percent < 0 {
				pt.Percent = -1
			}
		case "failed", "unmatched":
			pt.Phase = "failed"
			if tr.State == "unmatched" {
				pt.Phase = "unmatched"
			}
			pt.Status = library.OfflineStatusError
			if pt.Percent < 0 {
				pt.Percent = -1
			}
		default:
			pt.Phase = "queued"
			pt.Status = library.OfflineStatusPending
			if pt.Percent < 0 {
				pt.Percent = -1
			}
		}
		out = append(out, pt)
	}
	return out
}

func (r *Router) reconcileSessionTracksWithPins(ctx context.Context, sess *library.DownloadSession, tracks []library.DownloadSessionTrack) ([]library.DownloadSessionTrack, bool) {
	if r == nil || r.offlineStore == nil || len(tracks) == 0 {
		return tracks, false
	}
	changed := false
	for i := range tracks {
		tr := &tracks[i]
		if tr.State == "pinned" {
			pin, found, err := r.offlineStore.GetPin(ctx, sess.ScopeType, sess.ScopeID, tr.TrackKey)
			if err == nil && found && !pinMissingFromLibrary(pin) && tr.ErrorText == "" {
				continue
			}
		}
		foundPin, ok, _ := r.offlineStore.FindPresentDeliberatePinByTrack(ctx, tr.TrackKey, tr.RecordingMBID, tr.ArtistName, tr.Title)
		if !ok || foundPin == nil {
			continue
		}
		if tr.State != "pinned" || tr.ErrorText != "" || tr.LocalPath == "" {
			tr.State = "pinned"
			tr.Percent = 100
			tr.ErrorCode = ""
			tr.ErrorText = ""
			tr.LocalPath = foundPin.LocalPath
			tr.FileSize = foundPin.SizeBytes
			if tr.BytesTotal <= 0 && foundPin.SizeBytes > 0 {
				tr.BytesTotal = foundPin.SizeBytes
			}
			if tr.BytesDone < tr.BytesTotal {
				tr.BytesDone = tr.BytesTotal
			}
			tr.VerificationState = "verified"
			if sess != nil && sess.ScopeType != "" && sess.ScopeID != "" {
				if p, hasRow, _ := r.offlineStore.GetPin(ctx, sess.ScopeType, sess.ScopeID, tr.TrackKey); hasRow && (p.Status != library.OfflineStatusPinned || p.LastError != "" || pinMissingFromLibrary(p)) {
					_ = r.offlineStore.UpdatePinState(ctx, p.PinID, library.OfflineStatusPinned, foundPin.LocalPath, foundPin.RootPath, foundPin.SizeBytes, foundPin.GroupID, foundPin.PiecesRoot, "")
				}
			}
			changed = true
		}
	}
	if !changed || r.downloadsStore == nil || sess == nil {
		return tracks, changed
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, sess.SessionID, tracks)
	completed, failed, unmatched, pending := 0, 0, 0, 0
	for i := range tracks {
		switch tracks[i].State {
		case "pinned":
			completed++
		case "failed", "canceled":
			failed++
		case "unmatched":
			unmatched++
		default:
			pending++
		}
	}
	_ = r.downloadsStore.UpdateProgress(ctx, sess.SessionID, completed, failed, unmatched, pending, sess.BytesDone, sess.BytesTotal)
	nextState := sess.State
	if sess.State != "active" && sess.State != "paused" && sess.State != "canceled" {
		switch {
		case failed == 0 && unmatched == 0 && pending == 0 && completed > 0:
			nextState = "completed"
		case completed > 0 && (failed > 0 || unmatched > 0 || pending > 0):
			nextState = "partial"
		case completed == 0 && failed > 0:
			nextState = "failed"
		}
		if nextState != sess.State {
			_ = r.downloadsStore.SetState(ctx, sess.SessionID, nextState, "", "", sess.FinishedAt)
		}
	}
	_ = r.Emit("downloads.updated", map[string]any{
		"download_id": sess.SessionID,
		"scope_key":   sess.ScopeKey,
		"action":      "reconcile",
		"state":       nextState,
	})
	return tracks, true
}

func (r *Router) reconcileRetainedOfflineScopes(ctx context.Context, scopeKeys ...string) {
	if r == nil || r.telemetry == nil || r.offlineStore == nil {
		return
	}
	scopes := r.telemetry.OfflineScopes()
	if len(scopes) == 0 {
		return
	}
	wanted := make(map[string]bool, len(scopeKeys))
	for _, k := range scopeKeys {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			wanted[trimmed] = true
		}
	}

	// Build fast availability lookup for tracks verified as "downloaded" in session/library.
	downloadedByKey := map[string]bool{}
	if r.availability != nil {
		pins, _ := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
		for _, entry := range r.availability.Snapshot(nil, pins) {
			if entry.State == availabilityStateDownloaded {
				if entry.TrackKey != "" {
					downloadedByKey[entry.TrackKey] = true
				}
				if entry.RecordingMBID != "" {
					downloadedByKey[entry.RecordingMBID] = true
				}
			}
		}
	}

	for _, ev := range scopes {
		if len(wanted) > 0 && !wanted[ev.ScopeKey] {
			continue
		}
		changed := false
		// Optional track metadata map from downloadsStore to recover full artist/MBID.
		sessionMetaByKey := map[string]library.DownloadSessionTrack{}
		if r.downloadsStore != nil {
			if sess, ok, _ := r.downloadsStore.FindLatestByScope(ctx, ev.ScopeKey); ok {
				if sessTracks, err := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000); err == nil {
					_, _ = r.reconcileSessionTracksWithPins(ctx, &sess, sessTracks)
					for _, st := range sessTracks {
						sessionMetaByKey[st.TrackKey] = st
					}
				}
			}
		}

		for i := range ev.Tracks {
			tr := &ev.Tracks[i]
			if tr.Status == library.OfflineStatusPinned && tr.ErrorText == "" {
				continue
			}
			var mbid, artist, title string
			title = tr.Title
			if st, ok := sessionMetaByKey[tr.TrackKey]; ok {
				mbid = st.RecordingMBID
				artist = st.ArtistName
				if title == "" {
					title = st.Title
				}
			}
			if mbid == "" && !strings.HasPrefix(tr.TrackKey, "track:") {
				mbid = tr.TrackKey
			}
			presentPin, ok, _ := r.offlineStore.FindPresentDeliberatePinByTrack(ctx, tr.TrackKey, mbid, artist, title)
			isAvail := downloadedByKey[tr.TrackKey] || (mbid != "" && downloadedByKey[mbid])
			if (ok && presentPin != nil) || isAvail {
				tr.Status = library.OfflineStatusPinned
				tr.Phase = "pinned"
				tr.Percent = 100
				tr.ErrorCode = ""
				tr.ErrorText = ""
				if ok && presentPin != nil && presentPin.SizeBytes > 0 {
					tr.BytesDone = presentPin.SizeBytes
					tr.TotalBytes = presentPin.SizeBytes
				}
				changed = true
			}
		}

		scopePinnedCount := 0
		if pins, err := r.offlineStore.ListPins(ctx, ev.ScopeType, ev.ScopeID, library.OfflineStatusPinned); err == nil {
			seenPinKeys := make(map[string]bool, len(pins))
			for _, p := range pins {
				if strings.TrimSpace(p.LocalPath) == "" || pinMissingFromLibrary(p) {
					continue
				}
				k := strings.TrimSpace(p.TrackKey)
				if k == "" {
					k = library.CanonicalTrackKey(p.RecordingMBID, p.Artist, p.Title)
				}
				if !seenPinKeys[k] {
					seenPinKeys[k] = true
					scopePinnedCount++
				}
			}
		}

		completed, failed, canceled, pending := 0, 0, 0, 0
		for _, tr := range ev.Tracks {
			switch tr.Status {
			case library.OfflineStatusPinned:
				completed++
			case library.OfflineStatusError:
				if tr.Phase == "canceled" {
					canceled++
				} else {
					failed++
				}
			default:
				pending++
			}
		}
		if scopePinnedCount > completed {
			completed = scopePinnedCount
		}
		total := ev.TotalTracks
		if total <= 0 {
			total = len(ev.Tracks)
		}
		if completed > total && total > 0 {
			completed = total
		}
		sum := float64(completed) * 100
		for _, tr := range ev.Tracks {
			if tr.Status != library.OfflineStatusPinned && tr.Percent >= 0 {
				sum += float64(tr.Percent)
			}
		}
		percent := 0
		if total > 0 {
			percent = int(sum / float64(total))
			if percent > 100 {
				percent = 100
			}
			if percent < 0 {
				percent = 0
			}
		}
		if completed != ev.CompletedTracks || failed != ev.FailedTracks || canceled != ev.CanceledTracks || percent != ev.Percent {
			changed = true
		}

		active := r.offlineMgr != nil && r.offlineMgr.ScopeActive(ev.ScopeType, ev.ScopeID)
		nextState := ev.ScopeState
		if !active {
			if total > 0 && completed == total && failed == 0 && canceled == 0 && pending == 0 {
				nextState = "done"
			} else if completed > 0 && (failed > 0 || canceled > 0 || completed < total) {
				if ev.ScopeState != "canceled" {
					nextState = "partial"
				}
			} else if completed == 0 && failed > 0 {
				nextState = "error"
			}
		}
		if nextState != ev.ScopeState {
			changed = true
		}
		if !changed {
			continue
		}

		ev.CompletedTracks = completed
		ev.FailedTracks = failed
		ev.CanceledTracks = canceled
		ev.Percent = percent
		ev.ProgressText = library.OfflineProgressText(completed, total, percent)
		ev.ScopeState = nextState
		nowMS := time.Now().UTC().UnixMilli()
		if nowMS <= ev.UpdatedAtMS {
			nowMS = ev.UpdatedAtMS + 1
		}
		ev.UpdatedAtMS = nowMS
		if updated, forward := r.telemetry.OnOffline(ev); forward {
			_ = r.Emit("offline.progress", updated)
		}
	}
}
