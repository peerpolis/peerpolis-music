package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// CatalogCancelRequest cancels an active progressive catalog background job.
type CatalogCancelRequest struct {
	Kind      string `json:"kind"`                 // "artist" or "album"
	ViewToken string `json:"view_token,omitempty"` // optional; empty cancels current slot job
}

type progressiveCatalogJob struct {
	token  string
	cancel context.CancelFunc
}

func (r *Router) nextCatalogToken(prefix, requested string) string {
	if token := strings.TrimSpace(requested); token != "" {
		return token
	}
	return fmt.Sprintf("%s-%d", prefix, r.catalogViewSeq.Add(1))
}

// beginProgressiveCatalogJob supersedes any active job in the requested slot
// and registers the new job with catalogWG. The caller must call
// finishCatalogJob exactly once for a non-nil job.
func (r *Router) beginProgressiveCatalogJob(kind, token string) (context.Context, *progressiveCatalogJob, bool) {
	r.mu.RLock()
	root := r.ctx
	r.mu.RUnlock()
	if root == nil {
		root = context.Background()
	}

	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	if r.catalogStopping {
		ctx, cancel := context.WithCancel(root)
		cancel()
		return ctx, nil, false
	}
	switch kind {
	case "artist":
		if r.activeArtistJob != nil && r.activeArtistJob.cancel != nil {
			r.activeArtistJob.cancel()
		}
	case "album":
		if r.activeAlbumJob != nil && r.activeAlbumJob.cancel != nil {
			r.activeAlbumJob.cancel()
		}
	}
	jobCtx, cancel := context.WithCancel(root)
	job := &progressiveCatalogJob{token: token, cancel: cancel}
	if kind == "artist" {
		r.activeArtistJob = job
	} else {
		r.activeAlbumJob = job
	}
	r.catalogWG.Add(1)
	return jobCtx, job, true
}

func (r *Router) finishCatalogJob(kind string, job *progressiveCatalogJob) {
	if job == nil {
		return
	}
	if job.cancel != nil {
		job.cancel()
	}
	r.catalogMu.Lock()
	if kind == "artist" && r.activeArtistJob == job {
		r.activeArtistJob = nil
	}
	if kind == "album" && r.activeAlbumJob == job {
		r.activeAlbumJob = nil
	}
	r.catalogMu.Unlock()
	r.catalogWG.Done()
}

func (r *Router) cancelProgressiveJob(kind, token string) bool {
	token = strings.TrimSpace(token)
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	var job *progressiveCatalogJob
	switch kind {
	case "artist":
		job = r.activeArtistJob
	case "album":
		job = r.activeAlbumJob
	default:
		return false
	}
	if job == nil {
		return false
	}
	if token != "" && job.token != token {
		return false
	}
	if job.cancel != nil {
		job.cancel()
	}
	if kind == "artist" {
		r.activeArtistJob = nil
	} else {
		r.activeAlbumJob = nil
	}
	return true
}

func (r *Router) stopProgressiveCatalog() {
	r.catalogMu.Lock()
	r.catalogStopping = true
	if r.activeArtistJob != nil {
		if r.activeArtistJob.cancel != nil {
			r.activeArtistJob.cancel()
		}
		r.activeArtistJob = nil
	}
	if r.activeAlbumJob != nil {
		if r.activeAlbumJob.cancel != nil {
			r.activeAlbumJob.cancel()
		}
		r.activeAlbumJob = nil
	}
	r.catalogMu.Unlock()
	r.catalogWG.Wait()
}

func (r *Router) handleCatalogCancel(reqJSON []byte) []byte {
	var req CatalogCancelRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.cancel request: %w", err))
		}
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "artist" && kind != "album" {
		return EncodeError(fmt.Errorf("invalid catalog.cancel kind %q", req.Kind))
	}
	canceled := r.cancelProgressiveJob(kind, req.ViewToken)
	return EncodeOK(struct {
		Canceled bool `json:"canceled"`
	}{Canceled: canceled})
}

func (r *Router) emitArtistPatch(job *progressiveCatalogJob, jobCtx context.Context, reqID, token string, patch metadata.ArtistPatch) {
	patch.MBID = reqID
	patch.ViewToken = token
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	if job == nil || r.activeArtistJob != job || jobCtx.Err() != nil {
		return
	}
	_ = r.Emit("catalog.artist.patch", patch)
}

func (r *Router) emitAlbumPatch(job *progressiveCatalogJob, jobCtx context.Context, reqID, token string, patch metadata.AlbumPatch) {
	patch.MBID = reqID
	if strings.TrimSpace(patch.ReleaseGroupMBID) == "" {
		patch.ReleaseGroupMBID = reqID
	}
	patch.ViewToken = token
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	if job == nil || r.activeAlbumJob != job || jobCtx.Err() != nil {
		return
	}
	_ = r.Emit("catalog.album.patch", patch)
}

func (r *Router) handleCatalogArtistProgressive(ctx context.Context, agg *metadata.MetadataAggregator, req EntityIDRequest) []byte {
	id := req.resolvedID()
	token := r.nextCatalogToken("artist", req.ViewToken)
	settings := agg.Settings()
	needsEnrich := !strings.HasPrefix(id, "local:") && settings.MusicBrainzEnabled && !agg.IsOffline()

	// Supersede the previous artist slot immediately when a progressive request
	// starts, before the Stage 1 MusicBrainz lookup.
	r.cancelProgressiveJob("artist", "")

	artist, err := agg.GetArtistStage1(ctx, id)
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.artist: %w", err))
	}
	if strings.HasPrefix(artist.MBID, "local:") {
		needsEnrich = false
	}
	followed := false
	if r.libraryStore != nil {
		if v, ferr := r.libraryStore.IsArtistFollowed(ctx, artist.MBID, artist.Name); ferr == nil {
			followed = v
		}
	}
	if !needsEnrich {
		return EncodeOK(struct {
			*metadata.ArtistMeta
			IsFollowed bool   `json:"is_followed"`
			Enriching  bool   `json:"enriching"`
			ViewToken  string `json:"view_token"`
		}{ArtistMeta: artist, IsFollowed: followed, Enriching: false, ViewToken: token})
	}

	jobCtx, job, ok := r.beginProgressiveCatalogJob("artist", token)
	if !ok {
		return EncodeError(errors.New("catalog.artist: core is stopping"))
	}
	resp := EncodeOK(struct {
		*metadata.ArtistMeta
		IsFollowed bool   `json:"is_followed"`
		Enriching  bool   `json:"enriching"`
		ViewToken  string `json:"view_token"`
	}{ArtistMeta: artist, IsFollowed: followed, Enriching: true, ViewToken: token})

	go func() {
		defer r.finishCatalogJob("artist", job)
		agg.EnrichArtistProgressive(jobCtx, artist, token, func(patch metadata.ArtistPatch) {
			r.emitArtistPatch(job, jobCtx, id, token, patch)
		})
	}()
	return resp
}

func (r *Router) handleCatalogAlbumProgressive(ctx context.Context, agg *metadata.MetadataAggregator, req EntityIDRequest) []byte {
	id := req.resolvedID()
	token := r.nextCatalogToken("album", req.ViewToken)

	jobCtx, job, ok := r.beginProgressiveCatalogJob("album", token)
	if !ok {
		return EncodeError(errors.New("catalog.album: core is stopping"))
	}
	album, doneCh, err := agg.GetAlbumProgressive(jobCtx, id, token, func(patch metadata.AlbumPatch) {
		r.emitAlbumPatch(job, jobCtx, id, token, patch)
	})
	if err != nil {
		r.finishCatalogJob("album", job)
		return EncodeError(fmt.Errorf("catalog.album: %w", err))
	}
	saved := false
	if r.libraryStore != nil {
		if v, serr := r.libraryStore.IsAlbumSaved(ctx, album.ReleaseGroupMBID, album.ArtistName, album.Title); serr == nil {
			saved = v
		}
	}
	enriching := false
	select {
	case <-doneCh:
		enriching = false
	default:
		enriching = true
	}
	resp := EncodeOK(struct {
		*metadata.AlbumMeta
		IsSaved   bool   `json:"is_saved"`
		Enriching bool   `json:"enriching"`
		ViewToken string `json:"view_token"`
	}{AlbumMeta: album, IsSaved: saved, Enriching: enriching, ViewToken: token})

	if enriching {
		go func() {
			<-doneCh
			r.finishCatalogJob("album", job)
		}()
	} else {
		r.finishCatalogJob("album", job)
	}
	return resp
}
