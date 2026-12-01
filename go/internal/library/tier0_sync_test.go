package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
)

type mockTier0Daemon struct {
	connected    bool
	status       daemon.DaemonStatus
	groups       []*pbv1.GroupSummary
	createdGroup *pbv1.GroupSummary
	mounts       []*pbv1.ShareMountInfo
	manifests    []*pbv1.CatalogManifestSummary
	searchHits   []*pbv1.SearchHit
	lastAddReq   *pbv1.AddShareRequest
	remoteSrcDir map[string]string // infoHash -> source directory copied on DownloadContent
}

func (m *mockTier0Daemon) IsConnected() bool { return m.connected }
func (m *mockTier0Daemon) Status() daemon.DaemonStatus {
	return m.status
}
func (m *mockTier0Daemon) ListGroups(context.Context) ([]*pbv1.GroupSummary, error) {
	return m.groups, nil
}
func (m *mockTier0Daemon) CreateGroup(_ context.Context, req *pbv1.CreateGroupRequest) (*pbv1.CreateGroupResponse, error) {
	g := &pbv1.GroupSummary{
		GroupId:                "grp-self-auto",
		Name:                   req.GetName(),
		Tier:                   req.GetTier(),
		AllowPublicSwarmBridge: req.GetAllowPublicSwarmBridge(),
		DefaultSwarmVisibility: req.GetDefaultSwarmVisibility(),
	}
	m.createdGroup = g
	m.groups = append(m.groups, g)
	return &pbv1.CreateGroupResponse{Group: g}, nil
}
func (m *mockTier0Daemon) ListShareMounts(_ context.Context, _ string) (*pbv1.ListSharesResponse, error) {
	return &pbv1.ListSharesResponse{Mounts: m.mounts, Manifests: m.manifests}, nil
}
func (m *mockTier0Daemon) AddShareMount(_ context.Context, req *pbv1.AddShareRequest) (*pbv1.AddShareResponse, error) {
	m.lastAddReq = req
	mt := &pbv1.ShareMountInfo{
		MountId:         "mnt-tier0-1",
		GroupId:         req.GetGroupId(),
		LocalPath:       req.GetLocalPath(),
		SwarmVisibility: req.GetSwarmVisibility(),
		InfoHashV2Hex:   "localhash1111",
	}
	return &pbv1.AddShareResponse{Mount: mt}, nil
}
func (m *mockTier0Daemon) Search(_ context.Context, _ *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	return m.searchHits, nil
}
func (m *mockTier0Daemon) DownloadContent(_ context.Context, req *pbv1.DownloadContentRequest) (*pbv1.DownloadContentResponse, error) {
	src := m.remoteSrcDir[strings.ToLower(req.GetInfoHashV2Hex())]
	if src != "" {
		if err := copyDirRecursive(src, req.GetDestDir()); err != nil {
			return nil, err
		}
	}
	return &pbv1.DownloadContentResponse{Status: &pbv1.SwarmStatus{Complete: true}}, nil
}

func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

func TestTier0MigrationDeterministicExportAndTargetValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "m3-existing.db")

	// Seed an existing M1-M3 DB without 004_tier0_sync.sql and verify seamless upgrade.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at_unix INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, mig := range []string{"001_metadata_cache.sql", "002_user_library.sql", "003_external_addons.sql"} {
		sqlBytes, err := migrationsFS.ReadFile("migrations/" + mig)
		if err != nil {
			t.Fatalf("read %s: %v", mig, err)
		}
		if _, err := rawDB.ExecContext(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("exec %s: %v", mig, err)
		}
		if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at_unix) VALUES (?, 1700000000)`, mig); err != nil {
			t.Fatalf("record %s: %v", mig, err)
		}
	}
	_ = rawDB.Close()

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	defer db.Close()

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	store := NewLibraryStore(db).WithClock(func() time.Time { return baseTime })

	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{RecordingMBID: "rec-b", Title: "Track B", ArtistName: "Artist"}); err != nil {
		t.Fatalf("like rec-b: %v", err)
	}
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{RecordingMBID: "rec-a", Title: "Track A", ArtistName: "Artist"}); err != nil {
		t.Fatalf("like rec-a: %v", err)
	}
	pl, err := store.CreatePlaylist(ctx, "Roadtrip", "Hi-res FLAC")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, pl.ID, LibraryTrack{RecordingMBID: "rec-a", Title: "Track A", ArtistName: "Artist"}); err != nil {
		t.Fatalf("AddTrackToPlaylist: %v", err)
	}

	syncDir := filepath.Join(tmp, "tier0-sync")
	mgr := NewTier0SyncManager(store, nil, syncDir, filepath.Join(tmp, "remote")).
		WithDeviceID("dev-alpha").
		WithClock(func() time.Time { return baseTime })

	snap1, err := mgr.ExportLocalSnapshot(ctx)
	if err != nil {
		t.Fatalf("ExportLocalSnapshot #1: %v", err)
	}
	likedBytes1, err := os.ReadFile(filepath.Join(syncDir, "liked_songs.json"))
	if err != nil {
		t.Fatalf("read liked_songs.json: %v", err)
	}

	// Re-exporting unchanged state must yield identical entity bytes and identical content digest.
	snap2, err := mgr.ExportLocalSnapshot(ctx)
	if err != nil {
		t.Fatalf("ExportLocalSnapshot #2: %v", err)
	}
	likedBytes2, err := os.ReadFile(filepath.Join(syncDir, "liked_songs.json"))
	if err != nil {
		t.Fatalf("read liked_songs.json #2: %v", err)
	}
	if snap1.Index.ContentDigest == "" || snap1.Index.ContentDigest != snap2.Index.ContentDigest {
		t.Fatalf("non-deterministic digest: %q vs %q", snap1.Index.ContentDigest, snap2.Index.ContentDigest)
	}
	if string(likedBytes1) != string(likedBytes2) {
		t.Fatal("expected byte-identical deterministic liked_songs.json")
	}

	// Strict target validation: reject non-SELF groups, bridge-enabled groups, and non-ISOLATED visibility.
	validSelf := &pbv1.GroupSummary{GroupId: "grp-self", Tier: pbv1.GroupTier_GROUP_TIER_SELF, AllowPublicSwarmBridge: false}
	if err := ValidateTier0Target(validSelf, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED); err != nil {
		t.Fatalf("expected valid GROUP_TIER_SELF + ISOLATED to pass: %v", err)
	}
	for _, tc := range []struct {
		name  string
		group *pbv1.GroupSummary
		vis   pbv1.SwarmVisibility
	}{
		{"private_group", &pbv1.GroupSummary{GroupId: "grp-priv", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE}, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
		{"dyadic_group", &pbv1.GroupSummary{GroupId: "grp-dyadic", Tier: pbv1.GroupTier_GROUP_TIER_DYADIC}, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
		{"public_group", &pbv1.GroupSummary{GroupId: "grp-pub", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC}, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
		{"self_with_hybrid", validSelf, pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL},
		{"self_with_public_open", validSelf, pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN},
		{"self_with_bridge_flag", &pbv1.GroupSummary{GroupId: "grp-self-bad", Tier: pbv1.GroupTier_GROUP_TIER_SELF, AllowPublicSwarmBridge: true}, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
	} {
		if err := ValidateTier0Target(tc.group, tc.vis); err == nil {
			t.Fatalf("expected ValidateTier0Target to reject %s", tc.name)
		}
	}

	// Verify standalone shareable playlist export writes an isolated playlist.json directory.
	sharedExp, err := store.ExportShareablePlaylistManifest(ctx, pl.ID, filepath.Join(tmp, "shared"))
	if err != nil {
		t.Fatalf("ExportShareablePlaylistManifest: %v", err)
	}
	if sharedExp.TrackCount != 1 || filepath.Base(sharedExp.ManifestPath) != "playlist.json" {
		t.Fatalf("unexpected shareable manifest: %+v", sharedExp)
	}
	if _, err := os.Stat(sharedExp.ManifestPath); err != nil {
		t.Fatalf("expected manifest file at %q: %v", sharedExp.ManifestPath, err)
	}
}

func TestTier0ConcurrentTwoDeviceMergeConvergesDeterministically(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmp := t.TempDir()

	dbA, err := Open(ctx, filepath.Join(tmp, "deviceA.db"))
	if err != nil {
		t.Fatalf("open dbA: %v", err)
	}
	defer dbA.Close()

	dbB, err := Open(ctx, filepath.Join(tmp, "deviceB.db"))
	if err != nil {
		t.Fatalf("open dbB: %v", err)
	}
	defer dbB.Close()

	tA := time.Unix(1700000100, 0).UTC()
	tB := time.Unix(1700000100, 0).UTC()
	storeA := NewLibraryStore(dbA).WithClock(func() time.Time { return tA })
	storeB := NewLibraryStore(dbB).WithClock(func() time.Time { return tB })

	dirA := filepath.Join(tmp, "syncA")
	dirB := filepath.Join(tmp, "syncB")
	mgrA := NewTier0SyncManager(storeA, nil, dirA, filepath.Join(tmp, "remA")).WithDeviceID("dev-a").WithClock(func() time.Time { return tA })
	mgrB := NewTier0SyncManager(storeB, nil, dirB, filepath.Join(tmp, "remB")).WithDeviceID("dev-b").WithClock(func() time.Time { return tB })

	// Shared baseline on Device A, synced to Device B.
	tr1 := LibraryTrack{RecordingMBID: "rec-1", Title: "Shared Track 1", ArtistName: "Daft Punk", DurationMS: 200000}
	tr2 := LibraryTrack{RecordingMBID: "rec-2", Title: "Shared Track 2", ArtistName: "Daft Punk", DurationMS: 210000}
	_, _, _ = storeA.ToggleLikedSong(ctx, tr1)
	plShared, err := storeA.CreatePlaylist(ctx, "Shared Mix", "Initial")
	if err != nil {
		t.Fatalf("CreatePlaylist baseline: %v", err)
	}
	_, _ = storeA.AddTrackToPlaylist(ctx, plShared.ID, tr1)
	_, _ = storeA.AddTrackToPlaylist(ctx, plShared.ID, tr2)
	if _, err := mgrA.ExportLocalSnapshot(ctx); err != nil {
		t.Fatalf("export baseline A: %v", err)
	}
	if _, err := mgrB.MergeSnapshotDirectory(ctx, dirA); err != nil {
		t.Fatalf("seed baseline B: %v", err)
	}

	// Concurrent offline edits on Device A (t = 1700000200):
	// - Unlikes tr1 (tombstone), likes tr3
	// - Removes tr1 from Shared Mix, adds tr3, renames Shared Mix -> "Renamed on A"
	tA = time.Unix(1700000200, 0).UTC()
	tr3 := LibraryTrack{RecordingMBID: "rec-3", Title: "Added On A", ArtistName: "Justice", DurationMS: 190000}
	_, _, _ = storeA.ToggleLikedSong(ctx, tr1) // unlike -> tombstone at 200
	_, _, _ = storeA.ToggleLikedSong(ctx, tr3) // like at 200
	_, _ = storeA.RemoveTrackFromPlaylist(ctx, plShared.ID, 0, 0)
	_, _ = storeA.AddTrackToPlaylist(ctx, plShared.ID, tr3)
	_, _ = storeA.RenamePlaylist(ctx, plShared.ID, "Renamed on A", "Updated by A")

	// Concurrent offline edits on Device B (t = 1700000180):
	// - Likes tr4, saves an album, follows an artist
	// - Adds tr4 to Shared Mix, creates a new playlist "Only On B"
	tB = time.Unix(1700000180, 0).UTC()
	tr4 := LibraryTrack{RecordingMBID: "rec-4", Title: "Added On B", ArtistName: "Air", DurationMS: 220000}
	_, _, _ = storeB.ToggleLikedSong(ctx, tr4)
	_, _, _ = storeB.ToggleSavedAlbum(ctx, SavedAlbum{ReleaseGroupMBID: "rg-air", Title: "Moon Safari", ArtistName: "Air"})
	_, _, _ = storeB.ToggleFollowedArtist(ctx, FollowedArtist{MBID: "art-air", Name: "Air"})
	_, _ = storeB.AddTrackToPlaylist(ctx, plShared.ID, tr4)
	plBOnly, err := storeB.CreatePlaylist(ctx, "Only On B", "Offline B")
	if err != nil {
		t.Fatalf("CreatePlaylist B: %v", err)
	}
	_, _ = storeB.AddTrackToPlaylist(ctx, plBOnly.ID, tr4)

	// Export both offline snapshots and cross-merge symmetrically (B -> A and A -> B).
	if _, err := mgrA.ExportLocalSnapshot(ctx); err != nil {
		t.Fatalf("export A offline: %v", err)
	}
	if _, err := mgrB.ExportLocalSnapshot(ctx); err != nil {
		t.Fatalf("export B offline: %v", err)
	}
	if _, err := mgrA.MergeSnapshotDirectory(ctx, dirB); err != nil {
		t.Fatalf("merge B into A: %v", err)
	}
	if _, err := mgrB.MergeSnapshotDirectory(ctx, dirA); err != nil {
		t.Fatalf("merge A into B: %v", err)
	}

	// Verify both devices converged to the exact same state without clobbering either side.
	for name, st := range map[string]*LibraryStore{"Device A": storeA, "Device B": storeB} {
		liked, err := st.ListLikedSongs(ctx, "", 50, 0)
		if err != nil {
			t.Fatalf("%s ListLikedSongs: %v", name, err)
		}
		if len(liked) != 2 {
			t.Fatalf("%s expected 2 liked songs (rec-3, rec-4; rec-1 tombstoned), got %+v", name, liked)
		}
		if has1, _ := st.IsTrackLiked(ctx, "rec-1"); has1 {
			t.Fatalf("%s unexpectedly resurrected tombstoned rec-1", name)
		}

		plAfter, err := st.GetPlaylist(ctx, plShared.ID)
		if err != nil || plAfter.Name != "Renamed on A" {
			t.Fatalf("%s Shared Mix metadata mismatch: %+v err=%v", name, plAfter, err)
		}
		tracksAfter, err := st.GetPlaylistTracks(ctx, plShared.ID)
		if err != nil || len(tracksAfter) != 3 {
			t.Fatalf("%s expected 3 merged tracks (rec-2, rec-3, rec-4; rec-1 removed), got %+v err=%v", name, tracksAfter, err)
		}
		gotKeys := []string{tracksAfter[0].TrackKey, tracksAfter[1].TrackKey, tracksAfter[2].TrackKey}
		if gotKeys[0] != "rec-2" || gotKeys[1] != "rec-3" || gotKeys[2] != "rec-4" {
			t.Fatalf("%s unexpected merged track order: %v", name, gotKeys)
		}

		if _, err := st.GetPlaylist(ctx, plBOnly.ID); err != nil {
			t.Fatalf("%s missing playlist created on B: %v", name, err)
		}
		albums, _ := st.ListSavedAlbums(ctx)
		artists, _ := st.ListFollowedArtists(ctx)
		if len(albums) != 1 || len(artists) != 1 {
			t.Fatalf("%s expected 1 saved album and 1 followed artist, got %d / %d", name, len(albums), len(artists))
		}
	}

	// Re-export both converged databases and confirm their content digests match identically!
	convA, err := mgrA.ExportLocalSnapshot(ctx)
	if err != nil {
		t.Fatalf("re-export A: %v", err)
	}
	convB, err := mgrB.ExportLocalSnapshot(ctx)
	if err != nil {
		t.Fatalf("re-export B: %v", err)
	}
	if convA.Index.ContentDigest != convB.Index.ContentDigest {
		t.Fatalf("converged content digests diverged: A=%q B=%q", convA.Index.ContentDigest, convB.Index.ContentDigest)
	}
}

func TestTier0RunSyncCreatesSelfGroupPullsRemoteAndMountsIsolated(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmp := t.TempDir()

	// Prepare a remote device snapshot directory to simulate another device's manifest in GROUP_TIER_SELF.
	remoteDB, err := Open(ctx, filepath.Join(tmp, "remote.db"))
	if err != nil {
		t.Fatalf("open remote db: %v", err)
	}
	defer remoteDB.Close()
	remoteStore := NewLibraryStore(remoteDB)
	_, _, _ = remoteStore.ToggleLikedSong(ctx, LibraryTrack{RecordingMBID: "rec-remote-1", Title: "From Phone", ArtistName: "Bicep"})
	remoteSyncDir := filepath.Join(tmp, "remote-export")
	remoteMgr := NewTier0SyncManager(remoteStore, nil, remoteSyncDir, filepath.Join(tmp, "unused")).WithDeviceID("dev-phone")
	if _, err := remoteMgr.ExportLocalSnapshot(ctx); err != nil {
		t.Fatalf("export remote snapshot: %v", err)
	}

	// Local device runs RunSync against mockTier0Daemon with no pre-existing Self-Group.
	localDB, err := Open(ctx, filepath.Join(tmp, "local.db"))
	if err != nil {
		t.Fatalf("open local db: %v", err)
	}
	defer localDB.Close()
	localStore := NewLibraryStore(localDB)

	mockD := &mockTier0Daemon{
		connected: true,
		status:    daemon.DaemonStatus{Connected: true, UserID: "user-self", NodePeerID: "dev-desktop"},
		manifests: []*pbv1.CatalogManifestSummary{
			{ManifestId: "mf-phone", GroupId: "grp-self-auto", InfoHashV2Hex: "remotehash9999"},
		},
		remoteSrcDir: map[string]string{
			"remotehash9999": remoteSyncDir,
		},
	}

	localSyncDir := filepath.Join(tmp, "local-tier0-sync")
	localMgr := NewTier0SyncManager(localStore, mockD, localSyncDir, filepath.Join(tmp, "staging"))

	res, err := localMgr.RunSync(ctx)
	if err != nil {
		t.Fatalf("RunSync failed: %v", err)
	}
	if !res.CreatedGroup || !res.Mounted || !res.Exported {
		t.Fatalf("unexpected RunSync flags: %+v", res)
	}
	if mockD.createdGroup == nil || mockD.createdGroup.GetTier() != pbv1.GroupTier_GROUP_TIER_SELF || mockD.createdGroup.GetAllowPublicSwarmBridge() {
		t.Fatalf("Self-Group must be created as GROUP_TIER_SELF with allow_public_swarm_bridge=false: %+v", mockD.createdGroup)
	}
	if mockD.lastAddReq == nil || mockD.lastAddReq.GetSwarmVisibility() != pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED || mockD.lastAddReq.GetGenerateHybrid() {
		t.Fatalf("Tier 0 mount must be strictly SWARM_VISIBILITY_ISOLATED: %+v", mockD.lastAddReq)
	}
	if res.Merge.LikedMerged != 1 || res.Status.LikedCount != 1 {
		t.Fatalf("expected remote liked song to merge into local DB: %+v", res)
	}
}
