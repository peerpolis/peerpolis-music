package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type PrefetchCancelRequest struct {
	RequestToken uint64 `json:"request_token"`
}

type PrefetchStatusRequest struct {
	RequestToken uint64 `json:"request_token,omitempty"`
}

func (r *Router) handleStreamPrefetch(manager *resolvers.PrefetchManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeOK(map[string]any{"request_token": 0, "accepted": false, "reason": "disabled"})
	}
	var req resolvers.PrefetchRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	warm, accepted, reason := manager.Submit(req)
	resp := map[string]any{
		"request_token": req.RequestToken,
		"accepted":      accepted,
		"queue_kind":    strings.ToLower(strings.TrimSpace(req.QueueKind)),
		"warm":          warm,
	}
	if reason != "" {
		resp["reason"] = reason
	}
	return EncodeOK(resp)
}

func (r *Router) handleStreamPrefetchCancel(manager *resolvers.PrefetchManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeOK(map[string]any{"canceled": false})
	}
	var req PrefetchCancelRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	return EncodeOK(map[string]any{"canceled": manager.Cancel(req.RequestToken)})
}

func (r *Router) handleStreamPrefetchStatus(manager *resolvers.PrefetchManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeOK(map[string]any{"entries": []any{}})
	}
	var req PrefetchStatusRequest
	if len(bytesTrim(reqJSON)) > 0 {
		if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
	}
	return EncodeOK(map[string]any{"entries": manager.Status(req.RequestToken)})
}

// AlbumCacheRequest is the payload of cache.album.
type AlbumCacheRequest struct {
	AlbumKey   string                     `json:"album_key,omitempty"`
	AlbumMBID  string                     `json:"album_mbid,omitempty"`
	ArtistName string                     `json:"artist_name,omitempty"`
	AlbumTitle string                     `json:"album_title,omitempty"`
	Mode       string                     `json:"mode,omitempty"`
	Tracks     []library.OfflineTrackSpec `json:"tracks,omitempty"`
}

type AlbumCacheStatusRequest struct {
	AlbumKey string `json:"album_key,omitempty"`
}

type AlbumCacheCancelRequest struct {
	AlbumKey string `json:"album_key"`
}

func (r *Router) handleCacheAlbum(manager *library.AlbumCacheManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeErrorCode("internal", errors.New("album cache is not initialized"))
	}
	var req AlbumCacheRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	albumKey := strings.TrimSpace(req.AlbumKey)
	if albumKey == "" {
		albumKey = library.CanonicalAlbumKey(req.AlbumMBID, req.ArtistName, req.AlbumTitle)
	}
	if albumKey == "" || albumKey == "album:|" {
		return EncodeErrorCode("invalid_argument", errors.New("album_key or album_mbid or artist+album title is required"))
	}
	job := library.AlbumCacheJob{
		AlbumKey: albumKey, AlbumMBID: strings.TrimSpace(req.AlbumMBID),
		ArtistName: strings.TrimSpace(req.ArtistName), AlbumTitle: strings.TrimSpace(req.AlbumTitle),
	}
	tracks := make([]library.OfflineTrackSpec, 0, len(req.Tracks))
	skipped := 0
	for _, tr := range req.Tracks {
		if strings.TrimSpace(tr.TrackKey) == "" && strings.TrimSpace(tr.RecordingMBID) == "" && strings.TrimSpace(tr.Title) == "" {
			skipped++
			continue
		}
		tracks = append(tracks, tr)
	}
	created, err := manager.Enqueue(context.Background(), job, tracks)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	return EncodeOK(map[string]any{
		"album_key":      albumKey,
		"queued":         len(tracks),
		"already_queued": !created,
		"skipped_pinned": skipped,
		"state":          library.AlbumCacheStateQueued,
	})
}

func (r *Router) handleCacheAlbumStatus(manager *library.AlbumCacheManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeOK(map[string]any{"items": []any{}})
	}
	var req AlbumCacheStatusRequest
	if len(bytesTrim(reqJSON)) > 0 {
		if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
	}
	items, err := manager.Status(context.Background(), req.AlbumKey)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	return EncodeOK(map[string]any{"items": items})
}

func (r *Router) handleCacheAlbumCancel(manager *library.AlbumCacheManager, reqJSON []byte) []byte {
	if manager == nil {
		return EncodeOK(map[string]any{"canceled": false})
	}
	var req AlbumCacheCancelRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.AlbumKey) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("album_key is required"))
	}
	if err := manager.Cancel(context.Background(), req.AlbumKey); err != nil {
		return EncodeErrorCode("not_found", err)
	}
	return EncodeOK(map[string]any{"canceled": true})
}

// enqueueAlbumAutoCache is called from library.history.record after a successful play.
// It requires an album MBID: local-tag-only albums cannot produce a canonical tracklist.
// The optional playback source hint is persisted on the durable job so the background
// warm planner can prefer the exact source that already played.
func enqueueAlbumAutoCache(ctx context.Context, manager *library.AlbumCacheManager, store *config.SettingsStore, logger *slog.Logger, recorded library.PlayHistoryEntry, hint library.AlbumSourceHint, skip ...func(albumKey, albumMBID string) bool) {
	if manager == nil || store == nil {
		return
	}
	settings := store.Get()
	if !settings.Playback.AlbumAutoCache {
		return
	}
	mbid := strings.TrimSpace(recorded.AlbumMBID)
	if mbid == "" {
		return
	}
	albumKey := library.CanonicalAlbumKey(mbid, recorded.ArtistName, recorded.AlbumTitle)
	if albumKey == "" {
		return
	}
	for _, shouldSkip := range skip {
		if shouldSkip != nil && shouldSkip(albumKey, mbid) {
			return
		}
	}
	_, _, err := manager.EnqueueAuto(ctx, library.AlbumCacheJob{
		AlbumKey: albumKey, AlbumMBID: mbid,
		ArtistName: recorded.ArtistName, AlbumTitle: recorded.AlbumTitle,
	}, hint)
	if err != nil && logger != nil {
		// Recording the listener history itself already succeeded; a failed cache enqueue
		// must never be silent, but must never fail the play-history command either.
		logger.Warn("album auto-cache enqueue failed", "album_key", albumKey, "error", err)
	}
}

// albumTracklistAdapter resolves canonical album tracks for the auto-cache worker.
type albumTracklistAdapter struct {
	agg *metadata.MetadataAggregator
}

func (a *albumTracklistAdapter) AlbumTracks(ctx context.Context, albumMBID string) ([]library.OfflineTrackSpec, error) {
	if a == nil || a.agg == nil {
		return nil, errors.New("metadata aggregator is not initialized")
	}
	album, err := a.agg.GetAlbum(ctx, albumMBID)
	if err != nil || album == nil {
		return nil, errors.New("album tracklist unavailable")
	}
	out := make([]library.OfflineTrackSpec, 0, len(album.Tracks))
	for _, tr := range album.Tracks {
		out = append(out, library.OfflineTrackSpec{
			TrackKey:      library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title),
			RecordingMBID: tr.RecordingMBID,
			Title:         tr.Title,
			ArtistName:    firstNonEmpty(tr.ArtistName, album.ArtistName),
			AlbumTitle:    firstNonEmpty(tr.AlbumTitle, album.Title),
			DurationMS:    tr.DurationMS,
		})
	}
	return out, nil
}

// albumWarmAdapter resolves a loopback URL for one album track.
type albumWarmAdapter struct {
	resolver *resolvers.StreamResolver
}

func (a *albumWarmAdapter) ResolveWarmURL(ctx context.Context, spec library.OfflineTrackSpec) (string, error) {
	if a == nil || a.resolver == nil {
		return "", errors.New("stream resolver is not initialized")
	}
	track := metadata.TrackMeta{
		RecordingMBID: spec.RecordingMBID,
		Title:         spec.Title,
		ArtistName:    spec.ArtistName,
		AlbumTitle:    spec.AlbumTitle,
		DurationMS:    spec.DurationMS,
	}
	include := true
	res, err := a.resolver.Resolve(ctx, track, resolvers.ResolveOptions{
		IncludeExternal: &include, MaxCandidates: 5,
	})
	if err != nil || res.Best == nil {
		return "", errors.New("no playable source for album cache")
	}
	if strings.TrimSpace(res.Best.StreamURL) != "" {
		return res.Best.StreamURL, nil
	}
	if res.Best.Tier >= resolvers.TierExternal {
		// Album warm-up runs in the background: never inject managed trackers.
		opened, oerr := a.resolver.OpenBestCandidate(resolvers.WithManagedTrackersDisabled(ctx), []resolvers.StreamCandidate{*res.Best}, track, "", 2)
		if oerr != nil {
			return "", oerr
		}
		return opened.Candidate.StreamURL, nil
	}
	return "", errors.New("resolved source has no stream_url")
}
