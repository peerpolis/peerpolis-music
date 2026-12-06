package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// UI Milestone 27.1 — a pin whose canonical file was observed missing must be
// re-materialized instead of being skipped as "already downloaded".

type m27_1RepinResolver struct {
	src *OfflineResolvedSource
}

func (r *m27_1RepinResolver) ResolveOfflineSource(context.Context, OfflineTrackSpec) (*OfflineResolvedSource, error) {
	return r.src, nil
}

type m27_1RepinPinner struct {
	calls int
	path  string
}

func (p *m27_1RepinPinner) PinOfflineTrack(context.Context, OfflineTrackSpec, OfflineResolvedSource, string, string, string) (*OfflineLibraryItem, error) {
	p.calls++
	return &OfflineLibraryItem{
		PinID: "dp-1", ContentID: "sha256:ccc", AbsPath: p.path,
		RelPath: "Artist/Album/01.flac", State: "present", SizeBytes: 12,
	}, nil
}

func (p *m27_1RepinPinner) UnpinOfflineTracks(context.Context, []string, []string) error {
	return nil
}

func (p *m27_1RepinPinner) ResolveOfflineLibraryItem(context.Context, string) (*OfflineLibraryItem, error) {
	return nil, nil
}

func TestM27_1OfflinePinRepinsMissingTrack(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(context.Background(), filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	ctx := context.Background()

	canonical := filepath.Join(dir, "library", "Artist", "Album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, []byte("canonical"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		Status: OfflineStatusPinned, PinKind: PinKindDeliberate,
		LocalPath: "/library/dead/01.flac", ContentID: "sha256:aaa",
		DaemonPinID: "dp-old", RelPath: "Artist/Album/01.flac", LibraryState: "missing",
	}); err != nil {
		t.Fatalf("upsert pin: %v", err)
	}

	pinner := &m27_1RepinPinner{path: canonical}
	mgr := NewOfflinePinManager(store, t.TempDir(), &m27_1RepinResolver{src: &OfflineResolvedSource{
		Tier: 1, GroupID: "g1", PiecesRoot: "pieces", SizeBytes: 12,
	}}, nil, nil).WithLibraryPinner(pinner)

	res, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "rg-1", []OfflinePinItem{{
		Spec: OfflineTrackSpec{TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"},
	}}, OfflinePinOptions{ExpectedTotalTracks: 1})
	if err != nil {
		t.Fatalf("pin items: %v", err)
	}
	if pinner.calls != 1 {
		t.Fatalf("library pinner calls = %d, want 1", pinner.calls)
	}
	if res.PinnedCount != 1 {
		t.Fatalf("pinned count = %d, want 1", res.PinnedCount)
	}
	pins, err := store.ListPins(ctx, OfflineScopeAlbum, "rg-1", "")
	if err != nil || len(pins) != 1 {
		t.Fatalf("list pins: %v %+v", err, pins)
	}
	if pins[0].LibraryState != "present" {
		t.Fatalf("library_state = %q, want present", pins[0].LibraryState)
	}
	if pins[0].LocalPath != canonical {
		t.Fatalf("local path = %q, want %q", pins[0].LocalPath, canonical)
	}
}

// A present pinned row must still be skipped (no gratuitous re-download).
func TestM27_1OfflinePinSkipsPresentTrack(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(context.Background(), filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	ctx := context.Background()

	present := filepath.Join(dir, "library", "01.flac")
	if err := os.MkdirAll(filepath.Dir(present), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(present, []byte("canonical"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		Status: OfflineStatusPinned, PinKind: PinKindDeliberate,
		LocalPath: present, ContentID: "sha256:aaa", LibraryState: "present",
	}); err != nil {
		t.Fatalf("upsert pin: %v", err)
	}
	pinner := &m27_1RepinPinner{path: present}
	mgr := NewOfflinePinManager(store, t.TempDir(), &m27_1RepinResolver{src: &OfflineResolvedSource{
		Tier: 1, GroupID: "g1", PiecesRoot: "pieces", SizeBytes: 12,
	}}, nil, nil).WithLibraryPinner(pinner)
	if _, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "rg-1", []OfflinePinItem{{
		Spec: OfflineTrackSpec{TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"},
	}}, OfflinePinOptions{ExpectedTotalTracks: 1}); err != nil {
		t.Fatalf("pin items: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if pinner.calls != 0 {
		t.Fatalf("present pin was re-downloaded (%d library pins)", pinner.calls)
	}
}
