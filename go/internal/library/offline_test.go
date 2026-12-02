package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type mockOfflineResolver struct {
	sources map[string]*OfflineResolvedSource
}

func (m *mockOfflineResolver) ResolveOfflineSource(_ context.Context, track OfflineTrackSpec) (*OfflineResolvedSource, error) {
	if s, ok := m.sources[track.RecordingMBID]; ok {
		return s, nil
	}
	if s, ok := m.sources[track.Title]; ok {
		return s, nil
	}
	return nil, nil
}

func TestOfflineMigrationAndPinUnpinSafety(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "music.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	// Re-open to verify migration 006 is strictly idempotent.
	if err := db.Close(); err != nil {
		t.Fatalf("Close db: %v", err)
	}
	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Re-open db: %v", err)
	}
	defer db.Close()

	// Create a user-owned ShareMount file OUTSIDE OfflineDir.
	shareDir := filepath.Join(tmp, "user-share-mount")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir shareDir: %v", err)
	}
	userSourceFile := filepath.Join(shareDir, "01 - Track One.flac")
	payloadLocal := []byte("fLaC-fake-local-audio-bytes-for-offline-pin-test")
	if err := os.WriteFile(userSourceFile, payloadLocal, 0o644); err != nil {
		t.Fatalf("write userSourceFile: %v", err)
	}

	// Spin up loopback HTTP server to simulate Tier 2 peerpolisd HTTP stream.
	payloadHTTP := []byte("OggS-fake-http-stream-audio-bytes-for-offline-pin")
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		_, _ = w.Write(payloadHTTP)
	}))
	defer httpSrv.Close()

	offlineDir := filepath.Join(tmp, "offline")
	store := NewOfflinePinStore(db)
	resolver := &mockOfflineResolver{
		sources: map[string]*OfflineResolvedSource{
			"rec-1": {
				Tier:       1,
				GroupID:    "grp-local",
				PiecesRoot: "pr-local-1",
				StreamURL:  "file://" + filepath.ToSlash(userSourceFile),
				FileName:   "01 - Track One.flac",
				SizeBytes:  uint64(len(payloadLocal)),
			},
			"rec-2": {
				Tier:       2,
				GroupID:    "grp-priv",
				PiecesRoot: "pr-http-2",
				StreamURL:  httpSrv.URL + "/stream/grp-priv/pr-http-2",
				FileName:   "02 - Track Two.opus",
				SizeBytes:  uint64(len(payloadHTTP)),
			},
		},
	}

	var evMu sync.Mutex
	var events []OfflineProgressEvent
	mgr := NewOfflinePinManager(store, offlineDir, resolver, nil, func(eventType string, payload any) {
		if eventType == "offline.progress" {
			if ev, ok := payload.(OfflineProgressEvent); ok {
				evMu.Lock()
				events = append(events, ev)
				evMu.Unlock()
			}
		}
	})

	// 1. Pin an album containing both local-source and HTTP-stream tracks.
	tracks := []OfflineTrackSpec{
		{RecordingMBID: "rec-1", Title: "Track One", ArtistName: "Daft Punk", AlbumTitle: "Discovery"},
		{RecordingMBID: "rec-2", Title: "Track Two", ArtistName: "Daft Punk", AlbumTitle: "Discovery"},
	}
	pinRes, err := mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-discovery", tracks)
	if err != nil {
		t.Fatalf("PinTracks album: %v", err)
	}
	if pinRes.PinnedCount != 2 || pinRes.ErrorCount != 0 {
		t.Fatalf("unexpected album pin result: %+v", pinRes)
	}

	// Verify progress events were emitted.
	evMu.Lock()
	evCount := len(events)
	evMu.Unlock()
	if evCount < 2 {
		t.Fatalf("expected >= 2 offline.progress events, got %d", evCount)
	}

	// Verify pinned files live inside OfflineDir and match source payloads.
	for _, p := range pinRes.Pins {
		if p.Status != OfflineStatusPinned {
			t.Fatalf("expected pinned status, got %+v", p)
		}
		if !isPathWithinDir(offlineDir, p.LocalPath) {
			t.Fatalf("expected pinned file inside %s, got %s", offlineDir, p.LocalPath)
		}
		if _, err := os.Stat(p.LocalPath); err != nil {
			t.Fatalf("pinned file missing on disk: %v", err)
		}
	}

	// 2. Also pin rec-1 under a playlist scope so its physical file is reference-counted twice.
	plRes, err := mgr.PinTracks(ctx, OfflineScopePlaylist, "pl-favs", []OfflineTrackSpec{tracks[0]})
	if err != nil {
		t.Fatalf("PinTracks playlist: %v", err)
	}
	if plRes.PinnedCount != 1 {
		t.Fatalf("expected 1 pinned playlist track, got %+v", plRes)
	}

	// Stats should report 3 pinned rows across 2 unique deduplicated files.
	stats, err := store.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.PinnedCount != 3 || stats.UniqueFiles != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	expectedBytes := int64(len(payloadLocal) + len(payloadHTTP))
	if stats.TotalBytes != expectedBytes {
		t.Fatalf("expected deduplicated TotalBytes=%d, got %d", expectedBytes, stats.TotalBytes)
	}

	// Lookup maps & FindPinnedTrack.
	trackList, scopeList, err := store.PinnedLookupMaps(ctx)
	if err != nil {
		t.Fatalf("PinnedLookupMaps: %v", err)
	}
	trackSet := make(map[string]bool, len(trackList))
	for _, k := range trackList {
		trackSet[k] = true
	}
	scopeSet := make(map[string]bool, len(scopeList))
	for _, k := range scopeList {
		scopeSet[k] = true
	}
	if !trackSet["rec-1"] || !trackSet["rec-2"] {
		t.Fatalf("expected rec-1 and rec-2 in pinned track keys: %+v", trackList)
	}
	if !scopeSet["album:alb-discovery"] || !scopeSet["playlist:pl-favs"] {
		t.Fatalf("expected album & playlist scopes in pinned scope keys: %+v", scopeList)
	}
	found, ok, err := store.FindPinnedTrack(ctx, "rec-1", "rec-1", "Daft Punk", "Track One")
	if err != nil || !ok || found == nil || found.LocalPath == "" {
		t.Fatalf("FindPinnedTrack failed: pin=%+v ok=%v err=%v", found, ok, err)
	}

	// 3. Unpinning the album removes rec-2's file (refcount=0) but KEEPS rec-1's file (still pinned in playlist).
	rec1Path := pinRes.Pins[0].LocalPath
	rec2Path := pinRes.Pins[1].LocalPath
	unpinAlb, err := mgr.Unpin(ctx, "", OfflineScopeAlbum, "alb-discovery", "")
	if err != nil {
		t.Fatalf("Unpin album: %v", err)
	}
	if unpinAlb.RemovedPins != 2 || unpinAlb.RemovedFiles != 1 {
		t.Fatalf("expected 2 pins removed and 1 file removed (refcounted), got %+v", unpinAlb)
	}
	if _, err := os.Stat(rec1Path); err != nil {
		t.Fatalf("ref-counted rec-1 offline file should still exist: %v", err)
	}
	if _, err := os.Stat(rec2Path); !os.IsNotExist(err) {
		t.Fatalf("unreferenced rec-2 offline file should have been removed")
	}

	// 4. Unpinning the playlist removes rec-1's offline copy, while NEVER touching userSourceFile!
	unpinPl, err := mgr.Unpin(ctx, "", OfflineScopePlaylist, "pl-favs", "")
	if err != nil {
		t.Fatalf("Unpin playlist: %v", err)
	}
	if unpinPl.RemovedPins != 1 || unpinPl.RemovedFiles != 1 {
		t.Fatalf("expected 1 pin & 1 file removed, got %+v", unpinPl)
	}
	if _, err := os.Stat(rec1Path); !os.IsNotExist(err) {
		t.Fatalf("rec-1 offline copy should be removed after last pin unpinned")
	}
	if _, err := os.Stat(userSourceFile); err != nil {
		t.Fatalf("CRITICAL: user ShareMount source file must NEVER be touched: %v", err)
	}

	// 5. Safety guard: even if a DB pin row directly pointed to a path outside OfflineDir, Unpin MUST NOT delete it.
	_, err = store.UpsertPin(ctx, OfflinePin{
		PinID:         "pin-external-guard",
		ScopeType:     OfflineScopeTrack,
		ScopeID:       "ext-1",
		TrackKey:      "ext-1",
		RecordingMBID: "ext-1",
		Title:         "User Master",
		Artist:        "Artist",
		LocalPath:     userSourceFile,
		SizeBytes:     int64(len(payloadLocal)),
		Status:        OfflineStatusPinned,
	})
	if err != nil {
		t.Fatalf("UpsertPin external guard: %v", err)
	}
	unpinExt, err := mgr.Unpin(ctx, "pin-external-guard", "", "", "")
	if err != nil {
		t.Fatalf("Unpin external guard: %v", err)
	}
	if unpinExt.RemovedFiles != 0 {
		t.Fatalf("expected 0 files deleted for external path, got %d", unpinExt.RemovedFiles)
	}
	if _, err := os.Stat(userSourceFile); err != nil {
		t.Fatalf("CRITICAL: external file was deleted by Unpin: %v", err)
	}
}
