package resolvers

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 58: a cloud cache submission must name the torrent files it covers,
// so choosing "current album" on a discography can never cache the whole catalogue.

func m58Scope(indices ...int32) []library.DebridCloudFile {
	out := make([]library.DebridCloudFile, 0, len(indices))
	for _, idx := range indices {
		out = append(out, library.DebridCloudFile{Index: idx, Path: "Discography/" + strconv.Itoa(int(idx)) + ".flac", SizeBytes: 1000})
	}
	return out
}

func m58Tracks(n int) []library.DebridCloudTrack {
	out := make([]library.DebridCloudTrack, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, library.DebridCloudTrack{Title: "Track " + strconv.Itoa(i), ArtistName: "Artist", TrackNumber: i + 1})
	}
	return out
}

func m58DiscographyInspect(fileCount int32) func(context.Context, CloudInspectRequest) (CloudInspectResult, error) {
	return func(_ context.Context, req CloudInspectRequest) (CloudInspectResult, error) {
		files := make([]DebridFileEntry, 0, fileCount)
		for i := int32(0); i < fileCount; i++ {
			files = append(files, DebridFileEntry{Index: i, Path: "Discography/" + strconv.Itoa(int(i)) + ".flac", SizeBytes: 1000})
		}
		return CloudInspectResult{InfoHash: req.InfoHash, Name: "Discography", Files: files}, nil
	}
}

func TestM58CloudSubmitRequiresScope(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)

	_, _, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: strings.Repeat("a", 40), Tracks: m58Tracks(2),
	})
	if !errors.Is(err, ErrCloudScopeRequired()) {
		t.Fatalf("unscoped submit must be rejected, got %v", err)
	}
	if provider.submitCalls != 0 {
		t.Fatalf("rejected submit must not reach the provider")
	}
}

func TestM58CloudSubmitNormalizesScope(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)

	job, _, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: strings.Repeat("a", 40), Tracks: m58Tracks(2),
		ScopeFiles: []library.DebridCloudFile{
			{Index: 3}, {Index: 3}, {Index: -1}, {Index: 4},
		},
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(job.SelectedFiles) != 2 || job.SelectedFiles[0].Index != 3 || job.SelectedFiles[1].Index != 4 {
		t.Fatalf("scope not normalized: %+v", job.SelectedFiles)
	}
}

func TestM58CloudSubmitRejectsConflictingScope(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)
	infoHash := strings.Repeat("a", 40)

	job, created, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), ScopeFiles: m58Scope(1, 2),
	})
	if err != nil || !created {
		t.Fatalf("first submit: created=%v err=%v", created, err)
	}

	// Another album of the same torrent: the unique (provider, info_hash) row would
	// silently answer with album A's files, so this must be an explicit conflict.
	if _, _, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), ScopeFiles: m58Scope(3, 4),
	}); err == nil {
		t.Fatal("disjoint scope must conflict")
	} else if conflict, ok := AsCloudScopeConflict(err); !ok || conflict.JobID != job.JobID {
		t.Fatalf("expected conflict for job %s, got %v", job.JobID, err)
	}

	// "Cache everything" must not merge into an album-scoped job either.
	if _, _, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), CacheAll: true,
	}); err == nil {
		t.Fatal("cache-all must conflict with an album-scoped job")
	} else if _, ok := AsCloudScopeConflict(err); !ok {
		t.Fatalf("expected scope conflict, got %v", err)
	}

	// A subset of the existing selection is a legitimate reuse.
	got, deduped, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), ScopeFiles: m58Scope(2),
	})
	if err != nil || deduped {
		t.Fatalf("subset reuse: deduped=%v err=%v", deduped, err)
	}
	if got.JobID != job.JobID {
		t.Fatalf("subset reuse must return the same job")
	}
}

func TestM58CloudSubmitCacheAllJobCoversAlbumScope(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)
	infoHash := strings.Repeat("a", 40)

	all, created, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), CacheAll: true,
	})
	if err != nil || !created {
		t.Fatalf("cache-all submit: created=%v err=%v", created, err)
	}
	if len(all.SelectedFiles) != 0 {
		t.Fatalf("cache-all job must carry no explicit selection, got %+v", all.SelectedFiles)
	}

	got, deduped, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), ScopeFiles: m58Scope(1),
	})
	if err != nil || deduped || got.JobID != all.JobID {
		t.Fatalf("album scope must be covered by a cache-all job: deduped=%v err=%v", deduped, err)
	}
}

func TestM58CloudSubmitScopesProviderSelectionToTheAlbum(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, m58DiscographyInspect(40))
	infoHash := strings.Repeat("a", 40)

	job, _, err := mgr.Submit(context.Background(), CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: infoHash, Tracks: m58Tracks(2), ScopeFiles: m58Scope(5, 6),
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	mgr.Tick(context.Background())

	if provider.submitCalls != 1 {
		t.Fatalf("expected one provider submission, got %d", provider.submitCalls)
	}
	if len(provider.lastSubmitted) != 2 || provider.lastSubmitted[0].Index != 5 || provider.lastSubmitted[1].Index != 6 {
		t.Fatalf("provider selection not scoped to the album: %+v", provider.lastSubmitted)
	}
	got, err := store.Get(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.FileCount != 2 {
		t.Fatalf("job file_count = %d, want 2", got.FileCount)
	}
}

func TestM58LegacyUnscopedJobNeverSelectsTheWholeDiscography(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	// A queued row persisted before UI M58 (or by a caller that bypassed Submit)
	// carries no selection. It must not become a 40-album cache.
	job, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("b", 40), Status: library.DebridCloudQueued,
		Tracklist: m58Tracks(2),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	mgr := m19Manager(t, store, []DebridProvider{provider}, m58DiscographyInspect(40))
	mgr.Tick(context.Background())

	if provider.submitCalls != 0 {
		t.Fatalf("scope-less discography job must not reach the provider")
	}
	got, err := store.Get(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Status != library.DebridCloudError || got.ErrorCode != "scope_required" {
		t.Fatalf("expected error/scope_required, got %s/%s", got.Status, got.ErrorCode)
	}
}

func TestM58LegacyUnscopedJobAcceptsSingleAlbumTorrent(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	// Two audio files and two requested tracks: selecting everything is exactly the
	// album, so a legacy row stays valid.
	job, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("c", 40), Status: library.DebridCloudQueued,
		Tracklist: m58Tracks(2),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	mgr := m19Manager(t, store, []DebridProvider{provider}, m58DiscographyInspect(2))
	mgr.Tick(context.Background())

	if provider.submitCalls != 1 {
		t.Fatalf("single-album legacy job must be submitted, got %d", provider.submitCalls)
	}
	if len(provider.lastSubmitted) != 2 {
		t.Fatalf("expected both album files, got %+v", provider.lastSubmitted)
	}
	got, err := store.Get(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Status == library.DebridCloudError {
		t.Fatalf("unexpected error state: %s/%s", got.ErrorCode, got.ErrorText)
	}
}

func TestM58FileInAlbumSelection(t *testing.T) {
	album := StreamCandidate{AllowedFileIndices: []int32{4, 5, 6}}
	cases := []struct {
		name      string
		candidate StreamCandidate
		index     int
		want      bool
	}{
		{"no selection always passes", StreamCandidate{}, 99, true},
		{"inside the album", album, 5, true},
		{"outside the album", album, 7, false},
		{"negative index outside", album, -1, false},
	}
	for _, tc := range cases {
		if got := fileInAlbumSelection(tc.candidate, tc.index); got != tc.want {
			t.Fatalf("%s: fileInAlbumSelection(%d) = %v, want %v", tc.name, tc.index, got, tc.want)
		}
	}
}
