package resolvers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM32ClaimQueuedPrefersUserOrigin(t *testing.T) {
	store := m19OpenStore(t)
	ctx := context.Background()
	base := time.Unix(1_730_000_000, 0).UTC().Unix()
	warm, _, err := store.Create(ctx, library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("a", 40), Status: library.DebridCloudQueued,
		Origin: library.DebridCloudOriginLocalWarm, CreatedAt: base - 60,
	})
	if err != nil {
		t.Fatalf("create warm: %v", err)
	}
	user, _, err := store.Create(ctx, library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("b", 40), Status: library.DebridCloudQueued,
		Origin: library.DebridCloudOriginUser, CreatedAt: base,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	got, ok, err := store.ClaimQueued(ctx, "p1")
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if got.JobID != user.JobID {
		t.Fatalf("claimed %q, want user job %q (warm was %q)", got.JobID, user.JobID, warm.JobID)
	}
	second, ok, err := store.ClaimQueued(ctx, "p1")
	if err != nil || !ok {
		t.Fatalf("claim 2: %v %v", ok, err)
	}
	if second.JobID != warm.JobID {
		t.Fatalf("second claim = %q, want warm job %q", second.JobID, warm.JobID)
	}
}

func TestM32SubmitDoesNotRecreateTerminalJobForAutomatic(t *testing.T) {
	store := m19OpenStore(t)
	ctx := context.Background()
	hash := strings.Repeat("c", 40)
	canceled, _, err := store.Create(ctx, library.DebridCloudJob{
		ProviderID: "p1", InfoHash: hash, Status: library.DebridCloudCanceled,
		Origin: library.DebridCloudOriginLocalWarm,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)

	got, created, err := mgr.Submit(ctx, CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: hash, AllowRecreate: false,
		Origin: library.DebridCloudOriginLocalWarm, CacheAll: true,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if created || got.JobID != canceled.JobID || got.Status != library.DebridCloudCanceled {
		t.Fatalf("automatic submit resurrected a terminal job: created=%v job=%+v", created, got)
	}

	got, created, err = mgr.Submit(ctx, CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: hash, AllowRecreate: true,
		Origin: library.DebridCloudOriginUser, CacheAll: true,
	})
	if err != nil {
		t.Fatalf("manual submit: %v", err)
	}
	if !created || got.JobID == canceled.JobID {
		t.Fatalf("explicit user submit must recreate: created=%v job=%q canceled=%q", created, got.JobID, canceled.JobID)
	}
	if got.Origin != library.DebridCloudOriginUser {
		t.Fatalf("origin = %q", got.Origin)
	}
	if got.AutoDownloadAfterCache {
		t.Fatal("warm submit must force auto-download off")
	}
}

func TestM32ScopeFilesNarrowSubmission(t *testing.T) {
	store := m19OpenStore(t)
	ctx := context.Background()
	job, _, err := store.Create(ctx, library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("d", 40), Status: library.DebridCloudQueued,
		Origin:        library.DebridCloudOriginLocalWarm,
		SelectedFiles: []library.DebridCloudFile{{Index: 2, Path: "Album/02 - Two.flac", SizeBytes: 200}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	inspect := func(ctx context.Context, req CloudInspectRequest) (CloudInspectResult, error) {
		return CloudInspectResult{InfoHash: req.InfoHash, Files: []DebridFileEntry{
			{Index: 1, Path: "Album/01 - One.flac", SizeBytes: 100},
			{Index: 2, Path: "Album/02 - Two.flac", SizeBytes: 200},
			{Index: 3, Path: "Album/03 - Three.flac", SizeBytes: 300},
		}}, nil
	}
	mgr := m19Manager(t, store, []DebridProvider{provider}, inspect)
	cp, ok := DebridCloudProviderFor(provider)
	if !ok {
		t.Fatal("fake provider is not cloud capable")
	}
	mgr.submitJob(ctx, cp, job)
	if len(provider.lastSubmitted) != 1 || provider.lastSubmitted[0].Index != 2 {
		t.Fatalf("submitted files = %+v, want only file index 2", provider.lastSubmitted)
	}
	updated, err := store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if updated.FileCount != 1 || len(updated.SelectedFiles) != 1 || updated.SelectedFiles[0].Index != 2 {
		t.Fatalf("persisted scope = count %d files %+v", updated.FileCount, updated.SelectedFiles)
	}
}

func TestM32ScopeFilesUnmappedFailsClosed(t *testing.T) {
	store := m19OpenStore(t)
	ctx := context.Background()
	job, _, err := store.Create(ctx, library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("e", 40), Status: library.DebridCloudQueued,
		SelectedFiles: []library.DebridCloudFile{{Index: 9, Path: "Album/09 - Nine.flac", SizeBytes: 900}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	inspect := func(ctx context.Context, req CloudInspectRequest) (CloudInspectResult, error) {
		return CloudInspectResult{InfoHash: req.InfoHash, Files: []DebridFileEntry{
			{Index: 1, Path: "Album/01 - One.flac", SizeBytes: 100},
		}}, nil
	}
	mgr := m19Manager(t, store, []DebridProvider{provider}, inspect)
	cp, _ := DebridCloudProviderFor(provider)
	mgr.submitJob(ctx, cp, job)
	if len(provider.lastSubmitted) != 0 {
		t.Fatalf("unmapped scope submitted files: %+v", provider.lastSubmitted)
	}
	updated, err := store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if updated.Status != library.DebridCloudError || updated.ErrorCode != "cloud_file_unmapped" {
		t.Fatalf("status = %s code = %s", updated.Status, updated.ErrorCode)
	}
}

func TestM32OpenCandidateUsesFileHintWithoutInspect(t *testing.T) {
	hash := strings.Repeat("f", 40)
	provider := &m19FakeCloudProvider{
		id: "p1", status: CloudPhaseReady, linkURL: "https://cdn.example/track.flac",
	}
	bridge := &m19FakeBridge{
		files:     []*pbv1.ExternalTorrentFile{{FileIndex: 3, Path: "Album/03 - Three.flac", SizeBytes: 300}},
		streamURL: "http://127.0.0.1:9999/stream",
	}
	svc := NewDebridService(bridge, NewTrackMatcher())
	svc.SetRegistry(m19Registry(t, provider))
	idx := int32(3)
	res, err := svc.OpenCandidate(context.Background(), StreamCandidate{
		CandidateID: "map:1:rec-3", Tier: TierExternal, Delivery: DeliveryDebrid,
		InfoHash: hash, FileIndex: &idx, FileName: "Album/03 - Three.flac", SizeBytes: 300,
		DebridProviderID: "p1", DebridStatus: DebridStatusCached, Visibility: "PUBLIC_OPEN",
	}, metadata.TrackMeta{RecordingMBID: "rec-3", Title: "Three", ArtistName: "Artist"}, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if bridge.inspectCalls != 0 {
		t.Fatalf("hinted candidate inspected the torrent %d time(s)", bridge.inspectCalls)
	}
	if res.Candidate.SizeBytes != 300 || res.MatchedFilePath != "Album/03 - Three.flac" {
		t.Fatalf("result = %+v", res.Candidate)
	}

	// Without a hint the existing inspect path is kept.
	res, err = svc.OpenCandidate(context.Background(), StreamCandidate{
		CandidateID: "map:2:rec-3", Tier: TierExternal, Delivery: DeliveryDebrid,
		InfoHash: hash, DebridProviderID: "p1", DebridStatus: DebridStatusCached,
	}, metadata.TrackMeta{RecordingMBID: "rec-3", Title: "Three", ArtistName: "Artist"}, "")
	if err != nil {
		t.Fatalf("open without hint: %v", err)
	}
	if bridge.inspectCalls != 1 {
		t.Fatalf("missing hint inspect count = %d, want 1", bridge.inspectCalls)
	}
	if res.Candidate.StreamURL == "" {
		t.Fatal("missing stream url")
	}
}
