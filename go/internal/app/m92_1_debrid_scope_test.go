package app

import (
	"context"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 92.1: zero-dead-end Debrid album scope resolution and explicit
// user auto-download honoring.

func m92_1SessionTracks() []metadata.TrackMeta {
	return []metadata.TrackMeta{
		{RecordingMBID: "m92-1-rec-1", Title: "One", ArtistName: "M92 Artist", AlbumTitle: "Coração Vagabundo", TrackNumber: 1},
		{RecordingMBID: "m92-1-rec-2", Title: "Two", ArtistName: "M92 Artist", AlbumTitle: "Coração Vagabundo", TrackNumber: 2},
	}
}

func m92_1AlbumSource(id, hash string, mutate func(*resolvers.AlbumSource)) resolvers.AlbumSource {
	src := resolvers.AlbumSource{
		SourceID: id, SourceKey: "external:hash:" + hash,
		ReleaseTitle: "M92 Artist - Coração Vagabundo [FLAC]",
		Tier:         resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
		ProviderKind: resolvers.ProviderKindTorznab, ProviderName: "Indexer",
		InfoHash:     hash,
		DebridStatus: resolvers.DebridStatusUnknown,
		Delivery:     resolvers.DeliverySwarm,
		TotalTracks:  2, MatchedTracks: 2, Percent: 100, Downloadable: true,
	}
	if mutate != nil {
		mutate(&src)
	}
	return src
}

func m92_1CreateSession(t *testing.T, r *Router, albumKey string, sources ...resolvers.AlbumSource) *sourceSession {
	t.Helper()
	sess, err := r.sourceSessions.Create(albumKey, "alb-m92-1", "tok-m92-1", m92_1SessionTracks(), resolvers.AlbumSourcesResult{
		Sources: sources,
	})
	if err != nil {
		t.Fatalf("create source session: %v", err)
	}
	return sess
}

func m92_1JobFromSubmit(t *testing.T, h *m19Router, data map[string]any) library.DebridCloudJob {
	t.Helper()
	jobMap, ok := data["job"].(map[string]any)
	if !ok {
		t.Fatalf("submit response has no job: %#v", data)
	}
	jobID, _ := jobMap["job_id"].(string)
	if jobID == "" {
		t.Fatalf("submit response job has no id: %#v", jobMap)
	}
	job, err := h.router.debridCloudStore.Get(context.Background(), jobID)
	if err != nil {
		t.Fatalf("read job %q: %v", jobID, err)
	}
	return job
}

func TestM92_1UninspectedSourceSubmitsWithProviderScope(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	hash := strings.Repeat("1", 40)

	src := m92_1AlbumSource("src_1", hash, func(s *resolvers.AlbumSource) {
		s.InspectState = "uninspected"
		s.Downloadable = false
		s.DisabledReason = "File list not inspected yet. Click Inspect Files to check tracks."
		// Provisional representative-track candidate: no resolved FileIndex.
		s.TrackCandidates = map[string]resolvers.StreamCandidate{
			"rec-provisional": {
				CandidateID: "cand-provisional", Tier: resolvers.TierExternal,
				InfoHash: hash, Visibility: "PUBLIC_OPEN",
			},
		}
	})
	sess := m92_1CreateSession(t, h.router, albumKeyFor("alb-m92-1", "", "Coração Vagabundo"), src)

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hash,
		"album_mbid": "alb-m92-1", "album_title": "Coração Vagabundo", "artist_name": "M92 Artist",
		"tracks": []map[string]any{
			{"title": "One", "artist_name": "M92 Artist"},
			{"title": "Two", "artist_name": "M92 Artist"},
		},
		"source_session_id":         sess.ID,
		"album_source_id":           "src_1",
		"auto_download_after_cache": true,
	})
	if !ok {
		t.Fatalf("uninspected source submit must not dead-end: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "provider_resolve" {
		t.Fatalf("scope = %q, want provider_resolve", scope)
	}
	job := m92_1JobFromSubmit(t, h, data)
	if job.ScopeMode != library.DebridCloudScopeMatchAlbum {
		t.Fatalf("job scope_mode = %q, want match_album", job.ScopeMode)
	}
	if len(job.SelectedFiles) != 0 {
		t.Fatalf("deferred provider scope must start with no local selection, got %+v", job.SelectedFiles)
	}
	if len(job.Tracklist) != 2 {
		t.Fatalf("job tracklist = %d, want 2", len(job.Tracklist))
	}
}

func TestM92_1FailedInspectSourceSubmitsWithProviderScope(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	hash := strings.Repeat("2", 40)

	src := m92_1AlbumSource("src_1", hash, func(s *resolvers.AlbumSource) {
		s.InspectState = "failed"
		s.Downloadable = false
		s.DisabledReason = "Could not read torrent file list (no peers responded). Retry Inspect Files."
		s.TrackCandidates = nil
	})
	sess := m92_1CreateSession(t, h.router, albumKeyFor("alb-m92-1", "", "Coração Vagabundo"), src)

	// No explicit tracks: the live session's tracklist is copied for deferred
	// provider matching.
	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hash,
		"album_mbid": "alb-m92-1", "album_title": "Coração Vagabundo", "artist_name": "M92 Artist",
		"source_session_id": sess.ID,
		"album_source_id":   "src_1",
	})
	if !ok {
		t.Fatalf("failed-inspect source submit must not dead-end: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "provider_resolve" {
		t.Fatalf("scope = %q, want provider_resolve", scope)
	}
	job := m92_1JobFromSubmit(t, h, data)
	if job.ScopeMode != library.DebridCloudScopeMatchAlbum {
		t.Fatalf("job scope_mode = %q, want match_album", job.ScopeMode)
	}
	if len(job.Tracklist) != 2 {
		t.Fatalf("job tracklist = %d, want the 2 session tracks copied", len(job.Tracklist))
	}
}

func TestM92_1ExplicitUserAutoDownloadHonoredDespiteGlobalDefaultFalse(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	if h.router.settingsStore.Get().Debrid.Cloud.AutoDownloadAfterCache {
		t.Fatal("fixture expects the default global auto_download_after_cache=false")
	}

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("3", 40),
		"album_title": "Album", "artist_name": "Artist",
		"tracks":                    []map[string]any{{"title": "One", "artist_name": "Artist"}},
		"files":                     []map[string]any{{"index": 1, "path": "Album/01.flac", "size_bytes": 100}},
		"auto_download_after_cache": true,
	})
	if !ok {
		t.Fatalf("submit: %s (%s)", errText, code)
	}
	job := m92_1JobFromSubmit(t, h, data)
	if !job.AutoDownloadAfterCache {
		t.Fatal("explicit user auto_download_after_cache=true must be persisted despite global default false")
	}
	if job.Origin != library.DebridCloudOriginUser {
		t.Fatalf("origin = %q, want user", job.Origin)
	}

	// Background origins stay gated by the global setting.
	background, _, err := h.router.debridCloud.Submit(context.Background(), resolvers.CloudSubmitJobRequest{
		ProviderID: providerID, InfoHash: strings.Repeat("4", 40),
		AlbumTitle: "Album B", ArtistName: "Artist",
		Tracks:                 []library.DebridCloudTrack{{Title: "X", ArtistName: "Artist"}},
		ScopeFiles:             []library.DebridCloudFile{{Index: 1, Path: "Album/b.flac", SizeBytes: 10}},
		Origin:                 library.DebridCloudOriginPlaybackAuto,
		AutoDownloadAfterCache: true,
	})
	if err != nil {
		t.Fatalf("background submit: %v", err)
	}
	if background.AutoDownloadAfterCache {
		t.Fatal("playback_auto origin must stay gated by global auto_download_after_cache=false")
	}
}

func TestM92_1PartialMergeSourceIDCollisionFallsBackByHash(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	hashA := strings.Repeat("a", 40)
	hashB := strings.Repeat("b", 40)
	hashMissing := strings.Repeat("c", 40)
	idxA := int32(2)
	idxB := int32(7)

	srcA := m92_1AlbumSource("src_54", hashA, func(s *resolvers.AlbumSource) {
		s.TrackCandidates = map[string]resolvers.StreamCandidate{
			"rec-a": {
				CandidateID: "cand-a", Tier: resolvers.TierExternal, InfoHash: hashA,
				FileIndex: &idxA, FileName: "Album/a.flac", SizeBytes: 100, Visibility: "PUBLIC_OPEN",
			},
		}
	})
	srcB := m92_1AlbumSource("src_1", hashB, func(s *resolvers.AlbumSource) {
		s.TrackCandidates = map[string]resolvers.StreamCandidate{
			"rec-b": {
				CandidateID: "cand-b", Tier: resolvers.TierExternal, InfoHash: hashB,
				FileIndex: &idxB, FileName: "Album/b.flac", SizeBytes: 200, Visibility: "PUBLIC_OPEN",
			},
		}
	})
	sess := m92_1CreateSession(t, h.router, albumKeyFor("alb-m92-1", "", "Coração Vagabundo"), srcA, srcB)

	// The colliding source id ("src_54") actually belongs to hashA; the request
	// names the hash of src_1, so resolution falls back to the source carrying it.
	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hashB,
		"tracks":            []map[string]any{{"title": "One", "artist_name": "Artist"}},
		"source_session_id": sess.ID,
		"album_source_id":   "src_54",
	})
	if !ok {
		t.Fatalf("partial-merge collision must resolve by hash: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "session" {
		t.Fatalf("scope = %q, want session", scope)
	}
	job := m92_1JobFromSubmit(t, h, data)
	if got := m58FileIndexes(job.SelectedFiles); len(got) != 1 || got[0] != 7 {
		t.Fatalf("resolved selection = %v, want [7] from the hash-matched source", got)
	}
	if job.ScopeMode != library.DebridCloudScopeExplicit {
		t.Fatalf("scope_mode = %q, want explicit", job.ScopeMode)
	}

	// Unknown source ids still fail closed.
	ok, _, _, code = h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hashB,
		"tracks":            []map[string]any{{"title": "One", "artist_name": "Artist"}},
		"source_session_id": sess.ID,
		"album_source_id":   "src_missing",
	})
	if ok || code != "scope_unresolved" {
		t.Fatalf("unknown source id: ok=%v code=%s, want scope_unresolved", ok, code)
	}

	// A hash absent from the session is not resolved by the fallback either.
	ok, _, _, code = h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hashMissing,
		"tracks":            []map[string]any{{"title": "One", "artist_name": "Artist"}},
		"source_session_id": sess.ID,
		"album_source_id":   "src_54",
	})
	if ok || code != "scope_unresolved" {
		t.Fatalf("absent hash: ok=%v code=%s, want scope_unresolved", ok, code)
	}

	// Single-file FLAC+CUE album images are rejected with their own honest code.
	idxC := int32(0)
	srcC := m92_1AlbumSource("src_1", hashA, func(s *resolvers.AlbumSource) {
		s.SingleFileImage = true
		s.InspectState = "inspected"
		s.TrackCandidates = map[string]resolvers.StreamCandidate{
			"rec-c": {
				CandidateID: "cand-c", Tier: resolvers.TierExternal, InfoHash: hashA,
				FileIndex: &idxC, FileName: "Album/image.flac", SizeBytes: 900, Visibility: "PUBLIC_OPEN",
			},
		}
	})
	sessC := m92_1CreateSession(t, h.router, albumKeyFor("alb-m92-1-single", "", "Coração Vagabundo"), srcC)
	ok, _, _, code = h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": hashA,
		"tracks":            []map[string]any{{"title": "One", "artist_name": "Artist"}},
		"source_session_id": sessC.ID,
		"album_source_id":   "src_1",
	})
	if ok || code != "single_file_image" {
		t.Fatalf("single-file image: ok=%v code=%s, want single_file_image", ok, code)
	}
}
