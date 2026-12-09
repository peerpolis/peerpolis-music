package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 58: the Choose Source and Sources cache actions must scope the
// provider-side selection to the album (or the exact track), and the command must
// refuse an unscoped request instead of caching a whole discography.

// m58UnusedProvider is a provider double that is never expected to be called:
// these tests exercise the submit/validation path, which is DB-only.
func m58UnusedProvider(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func m58Candidate(fileIndex int32, infoHash string) resolvers.StreamCandidate {
	cid := resolvers.StreamCandidate{
		CandidateID: "cand-m58-" + infoHash[:4] + "-" + strings.TrimSpace(string(rune('a'+fileIndex))),
		Tier:        resolvers.TierExternal,
		InfoHash:    infoHash,
		FileIndex:   &fileIndex,
		FileName:    "Discography/track.flac",
		SizeBytes:   1000,
	}
	return cid
}

func m58JobFiles(t *testing.T, h *m19Router, data map[string]any) []library.DebridCloudFile {
	t.Helper()
	job, ok := data["job"].(map[string]any)
	if !ok {
		t.Fatalf("response has no job: %#v", data)
	}
	jobID, _ := job["job_id"].(string)
	got, err := h.router.debridCloud.Job(context.Background(), jobID)
	if err != nil {
		t.Fatalf("read job %q: %v", jobID, err)
	}
	return got.SelectedFiles
}

func m58FileIndexes(files []library.DebridCloudFile) []int32 {
	out := make([]int32, 0, len(files))
	for _, f := range files {
		out = append(out, f.Index)
	}
	return out
}

func TestM58DebridCloudSubmitScopesAlbumFromCandidates(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	infoHash := strings.Repeat("d", 40)

	trackKeyA := "track:a|one"
	trackKeyB := "track:a|two"
	candA := m58Candidate(5, infoHash)
	candB := m58Candidate(6, infoHash)
	h.router.candidateCache.Put(candA, trackKeyA)
	h.router.candidateCache.Put(candB, trackKeyB)

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": infoHash, "album_title": "Album",
		"tracks":              []map[string]any{{"title": "One"}, {"title": "Two"}},
		"track_candidate_ids": map[string]string{trackKeyA: candA.CandidateID, trackKeyB: candB.CandidateID},
	})
	if !ok {
		t.Fatalf("submit: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "candidates" {
		t.Fatalf("scope = %q, want candidates", scope)
	}
	if count, _ := data["scope_files_count"].(float64); int(count) != 2 {
		t.Fatalf("scope_files_count = %v, want 2", data["scope_files_count"])
	}
	if got := m58FileIndexes(m58JobFiles(t, h, data)); len(got) != 2 || got[0] != 5 || got[1] != 6 {
		t.Fatalf("job selection = %v, want [5 6]", got)
	}
}

func TestM58DebridCloudSubmitRejectsUnscoped(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))

	ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("e", 40),
		"tracks": []map[string]any{{"title": "One"}},
	})
	if ok || code != "scope_required" {
		t.Fatalf("unscoped submit must be rejected with scope_required, ok=%v code=%s", ok, code)
	}
}

func TestM58DebridCloudSubmitRejectsUnresolvedCandidates(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))

	ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("f", 40),
		"tracks":              []map[string]any{{"title": "One"}},
		"track_candidate_ids": map[string]string{"track:a|one": "cand-not-in-cache"},
	})
	if ok || code != "scope_unresolved" {
		t.Fatalf("unknown candidate must be scope_unresolved, ok=%v code=%s", ok, code)
	}
}

func TestM58DebridCloudSubmitRejectsCandidateFromAnotherTorrent(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	trackKey := "track:a|one"
	cand := m58Candidate(3, strings.Repeat("1", 40))
	h.router.candidateCache.Put(cand, trackKey)

	ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("2", 40),
		"tracks":              []map[string]any{{"title": "One"}},
		"track_candidate_ids": map[string]string{trackKey: cand.CandidateID},
	})
	if ok || code != "scope_unresolved" {
		t.Fatalf("candidate from another torrent must be rejected, ok=%v code=%s", ok, code)
	}
}

func TestM58DebridCloudSubmitAcceptsExplicitFiles(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("3", 40),
		"tracks": []map[string]any{{"title": "One"}},
		"files":  []map[string]any{{"index": 3, "path": "Album/01.flac", "size_bytes": 1000}},
	})
	if !ok {
		t.Fatalf("submit: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "files" {
		t.Fatalf("scope = %q, want files", scope)
	}
	if got := m58FileIndexes(m58JobFiles(t, h, data)); len(got) != 1 || got[0] != 3 {
		t.Fatalf("job selection = %v, want [3]", got)
	}
}

func TestM58DebridCloudSubmitReportsCacheAll(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("4", 40),
		"tracks":    []map[string]any{{"title": "One"}},
		"cache_all": true,
	})
	if !ok {
		t.Fatalf("submit: %s (%s)", errText, code)
	}
	if scope, _ := data["scope"].(string); scope != "all" {
		t.Fatalf("scope = %q, want all", scope)
	}
	if count, _ := data["scope_files_count"].(float64); int(count) != 0 {
		t.Fatalf("cache-all job must carry no explicit selection, got %v", data["scope_files_count"])
	}
}

func TestM58DebridCloudSubmitRejectsOversizedScope(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))

	files := make([]map[string]any, 0, resolvers.MaxCloudScopeFiles+1)
	for i := 0; i <= resolvers.MaxCloudScopeFiles; i++ {
		files = append(files, map[string]any{"index": i})
	}
	ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("5", 40),
		"tracks": []map[string]any{{"title": "One"}},
		"files":  files,
	})
	if ok || code != "invalid_argument" {
		t.Fatalf("oversized scope must be invalid_argument, ok=%v code=%s", ok, code)
	}
}

func TestM58DebridCloudSubmitScopeConflictCode(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	infoHash := strings.Repeat("6", 40)

	ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": infoHash, "album_title": "Album A",
		"tracks": []map[string]any{{"title": "One"}},
		"files":  []map[string]any{{"index": 1}},
	})
	if !ok {
		t.Fatalf("first submit: %s (%s)", errText, code)
	}
	if job, _ := data["job"].(map[string]any); job == nil {
		t.Fatalf("first submit returned no job")
	}

	ok, _, errText, code = h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": infoHash, "album_title": "Album B",
		"tracks": []map[string]any{{"title": "Two"}},
		"files":  []map[string]any{{"index": 2}},
	})
	if ok || code != "scope_conflict" {
		t.Fatalf("second album must conflict, ok=%v code=%s", ok, code)
	}
	if !strings.Contains(errText, "Album A") {
		t.Fatalf("conflict message should name the cached album, got %q", errText)
	}
}

func TestM58MaybeAutoCacheScopesToCandidateFiles(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
	if _, _, _, code := h.call(t, "debrid.cloud.settings.set", map[string]any{"mode": "auto"}); code != "" {
		t.Fatalf("set auto mode failed: %s", code)
	}

	fileIndex := int32(4)
	candidate := resolvers.StreamCandidate{
		CandidateID: "cand-m58-auto", Tier: resolvers.TierExternal,
		InfoHash: strings.Repeat("7", 40), DebridProviderID: providerID,
		DebridStatus:       resolvers.DebridStatusNotCached,
		FileIndex:          &fileIndex,
		AllowedFileIndices: []int32{4, 5},
	}
	track := metadata.TrackMeta{Title: "Track", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1}
	jobID, ok := h.router.maybeAutoCache(context.Background(), candidate, track)
	if !ok || jobID == "" {
		t.Fatalf("auto-cache should queue a scoped job")
	}
	job, err := h.router.debridCloud.Job(context.Background(), jobID)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}
	if got := m58FileIndexes(job.SelectedFiles); len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Fatalf("auto-cache selection = %v, want [4 5]", got)
	}

	// A candidate with no file identity cannot be scoped; auto mode must not guess.
	anonymous := resolvers.StreamCandidate{
		CandidateID: "cand-m58-anon", Tier: resolvers.TierExternal,
		InfoHash: strings.Repeat("8", 40), DebridProviderID: providerID,
		DebridStatus: resolvers.DebridStatusNotCached,
	}
	if jobID, ok := h.router.maybeAutoCache(context.Background(), anonymous, track); ok || jobID != "" {
		t.Fatalf("auto-cache must not queue an unscoped job (job=%q)", jobID)
	}
}
