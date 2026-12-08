package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestM46ReconcilePinnedMatchingRowsHealsAlbumErrorPin(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := Open(context.Background(), filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	ctx := context.Background()

	// Seed an album scope with one pinned track and one failed track ("network error").
	trackOnePath := filepath.Join(dir, "01.flac")
	trackTwoPath := filepath.Join(dir, "02.flac")
	if err := os.WriteFile(trackOnePath, []byte("track1-audio"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trackTwoPath, []byte("track2-audio"), 0o640); err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: trackOnePath, SizeBytes: 12, Status: OfflineStatusPinned,
		PinKind: PinKindDeliberate, LibraryState: "present",
	}); err != nil {
		t.Fatalf("upsert rec-1: %v", err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-1", TrackKey: "rec-2",
		RecordingMBID: "rec-2", Title: "Two", Artist: "Artist", Album: "Album",
		Status: OfflineStatusError, LastError: "network: Network error while downloading.",
		PinKind: PinKindDeliberate,
	}); err != nil {
		t.Fatalf("upsert rec-2: %v", err)
	}

	// Track 2 is later downloaded under a track scope (even keyed by artist|title without MBID).
	singlePin, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: CanonicalTrackKey("", "Artist", "Two"),
		TrackKey: CanonicalTrackKey("", "Artist", "Two"),
		Title:    "Two", Artist: "Artist", Album: "Album",
		LocalPath: trackTwoPath, SizeBytes: 12, Status: OfflineStatusPinned,
		PinKind: PinKindDeliberate, LibraryState: "present",
	})
	if err != nil {
		t.Fatalf("upsert single track pin: %v", err)
	}

	affected, err := store.ReconcilePinnedMatchingRows(ctx, singlePin)
	if err != nil {
		t.Fatalf("ReconcilePinnedMatchingRows: %v", err)
	}
	if len(affected) != 1 || affected[0] != "album:alb-1" {
		t.Fatalf("affected = %v, want [album:alb-1]", affected)
	}

	healed, ok, err := store.GetPin(ctx, OfflineScopeAlbum, "alb-1", "rec-2")
	if err != nil || !ok {
		t.Fatalf("GetPin healed failed: ok=%v err=%v", ok, err)
	}
	if healed.Status != OfflineStatusPinned || healed.LastError != "" || healed.LocalPath != trackTwoPath {
		t.Fatalf("healed pin = %+v, want pinned with empty error and %s", healed, trackTwoPath)
	}
}

func TestM46PinItemsWithOptionsPreservesScopeTracksOnSubsetRetry(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := Open(context.Background(), filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	ctx := context.Background()

	f1 := filepath.Join(dir, "f1.flac")
	f2 := filepath.Join(dir, "f2.flac")
	_ = os.WriteFile(f1, []byte("one"), 0o640)
	_ = os.WriteFile(f2, []byte("two"), 0o640)

	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-sub", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: f1, SizeBytes: 3, Status: OfflineStatusPinned, LibraryState: "present",
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewOfflinePinManager(store, t.TempDir(), &m27_1RepinResolver{
		src: &OfflineResolvedSource{Tier: 1, StreamURL: "file://" + f2, SizeBytes: 3},
	}, nil, nil)
	var lastEv OfflineProgressEvent
	mgr.WithEmitter(func(evType string, payload any) {
		if evType == "offline.progress" {
			if ev, ok := payload.(OfflineProgressEvent); ok {
				lastEv = ev
			}
		}
	})

	preserved := []OfflineTrackProgress{
		{Index: 0, TrackKey: "rec-1", Title: "One", Phase: "pinned", Status: OfflineStatusPinned, Percent: 100},
		{Index: 1, TrackKey: "rec-2", Title: "Two", Phase: "failed", Status: OfflineStatusError, Percent: -1, ErrorText: "Network error while downloading."},
	}
	res, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "alb-sub", []OfflinePinItem{
		{Spec: OfflineTrackSpec{TrackKey: "rec-2", RecordingMBID: "rec-2", Title: "Two", ArtistName: "Artist"}},
	}, OfflinePinOptions{
		ExpectedTotalTracks: 2,
		CompletedBaseline:   1,
		PreservedTracks:     preserved,
	})
	if err != nil || res.ErrorCount != 0 {
		t.Fatalf("PinItemsWithOptions err=%v res=%+v", err, res)
	}
	if lastEv.CompletedTracks != 2 || lastEv.TotalTracks != 2 || lastEv.Percent != 100 || lastEv.ScopeState != "done" {
		t.Fatalf("final event = %+v", lastEv)
	}
	if len(lastEv.Tracks) != 2 {
		t.Fatalf("len(Tracks) = %d, want 2: %+v", len(lastEv.Tracks), lastEv.Tracks)
	}
}
