package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type m32ProviderServer struct {
	srv               *httptest.Server
	cached            atomic.Bool
	availabilityCalls atomic.Int32
	submitCalls       atomic.Int32
}

func newM32ProviderServer(t *testing.T) *m32ProviderServer {
	t.Helper()
	p := &m32ProviderServer{}
	p.cached.Store(false)
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/availability":
			p.availabilityCalls.Add(1)
			hashes := strings.Split(r.URL.Query().Get("hashes"), ",")
			results := map[string]any{}
			for _, h := range hashes {
				h = strings.ToLower(strings.TrimSpace(h))
				if h == "" {
					continue
				}
				results[h] = map[string]any{
					"cached": p.cached.Load(),
					"files": []map[string]any{
						{"index": 3, "path": "01 - One.flac", "size": 100},
					},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		case r.Method == http.MethodPost && r.URL.Path == "/cloud/torrents":
			p.submitCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"torrent_id": "remote-m32", "status": "queued"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/cloud/torrents/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"torrent_id": "remote-m32", "status": "queued"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/cloud/torrents/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func m32EnableWarm(t *testing.T, h *m19Router, providerIDs ...string) {
	t.Helper()
	ok, _, errText, _ := h.call(t, "debrid.cloud.settings.set", map[string]any{
		"cache_downloaded_torrents": true,
		"cache_provider_ids":        providerIDs,
	})
	if !ok {
		t.Fatalf("enable warm: %s", errText)
	}
}

func m32RecordMapping(t *testing.T, h *m19Router, albumKey, hash string) string {
	t.Helper()
	sess := &library.DownloadSession{
		SessionID: "dl_m32", ScopeType: library.OfflineScopeAlbum, ScopeID: albumKey,
		ScopeKey:  library.OfflineScopeKey(library.OfflineScopeAlbum, albumKey, ""),
		AlbumMBID: albumKey, ArtistName: "Artist", Title: "Album",
		SourceRelease: "Album (FLAC)", SourceKind: "user", State: "completed",
	}
	plan := &offlinePinPlan{
		Source: offlinePinSourceInfo{
			AlbumKey: albumKey, ReleaseTitle: "Album (FLAC)", Tier: resolvers.TierExternal,
			Visibility: "PUBLIC_OPEN",
		},
		Content: map[string]offlinePinContent{
			"rec-1": {
				TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One",
				ArtistName: "Artist", AlbumTitle: "Album", InfoHash: hash,
				FileIndex: 3, FileName: "01 - One.flac", SizeBytes: 100,
				Tier: resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
			},
		},
	}
	tracks := []library.DownloadSessionTrack{{
		TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One",
		ArtistName: "Artist", AlbumTitle: "Album", State: "pinned",
	}}
	h.router.recordCompletedDownloadMapping(context.Background(), sess, plan, tracks, "completed", 1)
	mapping, ok, err := h.router.debridContentStore.LatestByAlbum(context.Background(), albumKey)
	if err != nil || !ok {
		t.Fatalf("mapping not recorded: %v %v", ok, err)
	}
	if mapping.InfoHash != hash {
		t.Fatalf("mapping hash = %q", mapping.InfoHash)
	}
	return mapping.MapID
}

func m32Mapping(t *testing.T, h *m19Router, mapID string) library.DebridContentMap {
	t.Helper()
	mapping, ok, err := h.router.debridContentStore.Get(context.Background(), mapID)
	if err != nil || !ok {
		t.Fatalf("get mapping: %v %v", ok, err)
	}
	return mapping
}

// Failing-first: with the warm switch off, no provider call may happen.
func TestM32WarmOffSendsNothing(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	_ = saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()

	hash := strings.Repeat("a", 40)
	mapID := m32RecordMapping(t, h, "album-off", hash)
	if got := m32Mapping(t, h, mapID).State; got != library.DebridContentMapped {
		t.Fatalf("state = %q, want mapped", got)
	}
	h.router.debridWarm.RunOnce(context.Background())
	if n := p.availabilityCalls.Load(); n != 0 {
		t.Fatalf("availability calls = %d, want 0", n)
	}
	if n := p.submitCalls.Load(); n != 0 {
		t.Fatalf("submit calls = %d, want 0", n)
	}
}

func TestM32WarmAlreadyCachedSkipsSubmission(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	p.cached.Store(true)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()
	m32EnableWarm(t, h, providerID)

	hash := strings.Repeat("b", 40)
	mapID := m32RecordMapping(t, h, "album-cached", hash)
	h.router.debridWarm.RunOnce(context.Background())

	if n := p.submitCalls.Load(); n != 0 {
		t.Fatalf("submit calls = %d, want 0", n)
	}
	mapping := m32Mapping(t, h, mapID)
	if mapping.State != library.DebridContentCached || mapping.CheckedAt == 0 {
		t.Fatalf("mapping = state %q checked_at %d", mapping.State, mapping.CheckedAt)
	}
	if _, found, _ := h.router.debridCloudStore.FindByProviderHash(context.Background(), providerID, hash); found {
		t.Fatal("a cloud job was created for already-cached content")
	}
}

func TestM32WarmSubmitsOnceAndForcesAutoDownloadOff(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()
	m32EnableWarm(t, h, providerID)
	if ok, _, errText, _ := h.call(t, "debrid.cloud.settings.set", map[string]any{"auto_download_after_cache": true}); !ok {
		t.Fatalf("enable auto download: %s", errText)
	}

	hash := strings.Repeat("c", 40)
	mapID := m32RecordMapping(t, h, "album-warm", hash)
	h.router.debridWarm.RunOnce(context.Background())
	job, found, err := h.router.debridCloudStore.FindByProviderHash(context.Background(), providerID, hash)
	if err != nil || !found {
		t.Fatalf("job not found: %v %v", found, err)
	}
	if job.Origin != library.DebridCloudOriginLocalWarm {
		t.Fatalf("origin = %q", job.Origin)
	}
	if job.AutoDownloadAfterCache {
		t.Fatal("local warm job must not auto-download after cache")
	}
	if job.MappingID != mapID || job.AlbumKey != "album-warm" {
		t.Fatalf("job mapping = %q album_key = %q", job.MappingID, job.AlbumKey)
	}
	if len(job.SelectedFiles) != 1 || job.SelectedFiles[0].Index != 3 {
		t.Fatalf("scope files = %+v", job.SelectedFiles)
	}
	h.router.debridWarm.RunOnce(context.Background())
	counts, _ := h.router.debridCloudStore.Counts(context.Background())
	if counts.Total != 1 {
		t.Fatalf("job count after second run = %d, want 1", counts.Total)
	}
}

func TestM32ManualMappingSubmissionIsUserOriginAndDeduped(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()

	hash := strings.Repeat("d", 40)
	mapID := m32RecordMapping(t, h, "album-manual", hash)
	ok, data, errText, _ := h.call(t, "debrid.cloud.submit", map[string]any{"mapping_id": mapID})
	if !ok {
		t.Fatalf("manual submit: %s", errText)
	}
	if dedup, _ := data["deduplicated"].(bool); dedup {
		t.Fatal("first manual submit must not be deduplicated")
	}
	job, found, _ := h.router.debridCloudStore.FindByProviderHash(context.Background(), providerID, hash)
	if !found {
		t.Fatal("job not created")
	}
	if job.Origin != library.DebridCloudOriginUser || job.AutoDownloadAfterCache {
		t.Fatalf("job origin = %q auto = %v", job.Origin, job.AutoDownloadAfterCache)
	}
	if got := m32Mapping(t, h, mapID).State; got != library.DebridContentSubmitted {
		t.Fatalf("mapping state = %q", got)
	}
	ok, data, errText, _ = h.call(t, "debrid.cloud.submit", map[string]any{"mapping_id": mapID})
	if !ok {
		t.Fatalf("second manual submit: %s", errText)
	}
	if dedup, _ := data["deduplicated"].(bool); !dedup {
		t.Fatal("second manual submit must reuse the existing job")
	}
	counts, _ := h.router.debridCloudStore.Counts(context.Background())
	if counts.Total != 1 {
		t.Fatalf("job count = %d, want 1", counts.Total)
	}
}

func TestM32DownloadRowExposesMappingAndAction(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()
	m32EnableWarm(t, h, providerID)

	sess, err := h.router.downloadsStore.Create(context.Background(), library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "album-row", AlbumMBID: "album-row",
		ArtistName: "Artist", Title: "Album", SourceKind: "user", State: "completed",
		Kind: library.OfflineScopeAlbum,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	hash := strings.Repeat("e", 40)
	mapID := m32RecordMapping(t, h, "album-row", hash)
	_ = sess

	ok, data, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "completed"})
	if !ok {
		t.Fatalf("downloads.list: %s", errText)
	}
	rows, _ := data["rows"].([]any)
	found := false
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row == nil {
			continue
		}
		if id, _ := row["debrid_map_id"].(string); id == mapID {
			found = true
			actions, _ := row["actions"].(map[string]any)
			if actions == nil || actions["cache_on_debrid"] != true {
				t.Fatalf("cache_on_debrid action missing: %+v", actions)
			}
			if state, _ := row["debrid_map_state"].(string); state != library.DebridContentMapped {
				t.Fatalf("debrid_map_state = %q", state)
			}
		}
	}
	if !found {
		t.Fatalf("no downloads row exposed mapping %q", mapID)
	}
}

func TestM32IneligibleContentIsNeverMapped(t *testing.T) {
	plan := &offlinePinPlan{Content: map[string]offlinePinContent{}}
	recordPlanContent(plan, library.OfflineTrackSpec{Title: "One", RecordingMBID: "rec-1"}, resolvers.StreamCandidate{
		Tier: resolvers.TierPrivateGroup, Visibility: "ISOLATED", InfoHash: strings.Repeat("f", 40),
	})
	recordPlanContent(plan, library.OfflineTrackSpec{Title: "Two"}, resolvers.StreamCandidate{
		Tier: resolvers.TierExternal, Visibility: "PUBLIC_OPEN", Delivery: resolvers.DeliveryArchive,
		InfoHash: strings.Repeat("1", 40),
	})
	if len(plan.Content) != 0 {
		t.Fatalf("ineligible content captured: %+v", plan.Content)
	}
}

func TestM32SettingsRoundTripAndValidation(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)

	m32EnableWarm(t, h, providerID)
	ok, data, errText, _ := h.call(t, "debrid.cloud.settings", nil)
	if !ok {
		t.Fatalf("settings: %s", errText)
	}
	if enabled, _ := data["cache_downloaded_torrents"].(bool); !enabled {
		t.Fatal("cache_downloaded_torrents not persisted")
	}
	ids, _ := data["cache_provider_ids"].([]any)
	if len(ids) != 1 || ids[0] != providerID {
		t.Fatalf("cache_provider_ids = %+v", ids)
	}
	candidates, _ := data["cache_candidates"].([]any)
	if len(candidates) != 1 {
		t.Fatalf("cache_candidates = %+v", candidates)
	}
	ok, _, _, code := h.call(t, "debrid.cloud.settings.set", map[string]any{
		"cache_provider_ids": []string{"unknown-provider"},
	})
	if ok || code != "invalid_argument" {
		t.Fatalf("unknown provider accepted: ok=%v code=%s", ok, code)
	}
}

func TestM32CachedMappingFeedsAlbumSources(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()

	hash := strings.Repeat("2", 40)
	mapID := m32RecordMapping(t, h, "album-source", hash)
	if err := h.router.debridContentStore.SetState(context.Background(), mapID, library.DebridContentCached, "", nowUnix()); err != nil {
		t.Fatalf("set cached: %v", err)
	}
	res, refs := h.router.injectCachedDebridSources(context.Background(), "album-source",
		[]metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist", AlbumTitle: "Album"}},
		resolvers.AlbumSourcesResult{})
	if len(res.Sources) != 1 {
		t.Fatalf("sources = %d", len(res.Sources))
	}
	src := res.Sources[0]
	if src.SourceID != "map_"+mapID || !src.Downloadable || src.DebridStatus != resolvers.DebridStatusCached {
		t.Fatalf("synthetic source = %+v", src)
	}
	if src.ProviderID != providerID {
		t.Fatalf("provider = %q", src.ProviderID)
	}
	cand, ok := src.TrackCandidates["rec-1"]
	if !ok || cand.FileIndex == nil || *cand.FileIndex != 3 || cand.Delivery != resolvers.DeliveryDebrid {
		t.Fatalf("candidate = %+v", cand)
	}
	if refs[hash].MapID != mapID {
		t.Fatalf("refs = %+v", refs)
	}

	// An expired mapping is not injected.
	if err := h.router.debridContentStore.SetState(context.Background(), mapID, library.DebridContentCached, "", nowUnix()-int64(library.DebridContentCachedTTL.Seconds())-60); err != nil {
		t.Fatalf("expire: %v", err)
	}
	res, _ = h.router.injectCachedDebridSources(context.Background(), "album-source",
		[]metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One"}}, resolvers.AlbumSourcesResult{})
	if len(res.Sources) != 0 {
		t.Fatalf("expired mapping still injected: %d", len(res.Sources))
	}
}

func TestM32AuthProbeStopsAutomaticRetries(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/availability" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	providerID = saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()
	m32EnableWarm(t, h, providerID)

	hash := strings.Repeat("3", 40)
	mapID := m32RecordMapping(t, h, "album-auth", hash)
	h.router.debridWarm.RunOnce(context.Background())
	mapping := m32Mapping(t, h, mapID)
	if mapping.State != library.DebridContentFailed || mapping.ErrorCode != "provider_auth" {
		t.Fatalf("mapping = state %q code %q", mapping.State, mapping.ErrorCode)
	}
	h.router.debridWarm.RunOnce(context.Background())
	if mapping := m32Mapping(t, h, mapID); mapping.State != library.DebridContentFailed {
		t.Fatalf("auth failure retried: %q", mapping.State)
	}
}
