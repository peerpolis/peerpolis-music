package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestM46ReconcileRetainedOfflineScopesUpdatesAlbumPercentAndClearsError(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dir := t.TempDir()
	db, err := library.Open(ctx, filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	offlineStore := library.NewOfflinePinStore(db)
	downloadsStore := library.NewDownloadSessionStore(db)
	telemetry := newTransferTelemetryHub(nil, nil, offlineStore, nil, nil, nil, nil, nil)

	f1 := filepath.Join(dir, "01.flac")
	f2 := filepath.Join(dir, "02.flac")
	if err := os.WriteFile(f1, []byte("audio1"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("audio2"), 0o640); err != nil {
		t.Fatal(err)
	}

	// Track 1 is pinned on album, Track 2 originally had an album error pin, then got downloaded via track scope.
	_, _ = offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m46", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: f1, SizeBytes: 6, Status: library.OfflineStatusPinned, LibraryState: "present",
	})
	_, _ = offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m46", TrackKey: "rec-2",
		RecordingMBID: "rec-2", Title: "Two", Artist: "Artist", Album: "Album",
		Status: library.OfflineStatusError, LastError: "network: Network error while downloading.",
	})
	_, _ = offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "rec-2", TrackKey: "rec-2",
		RecordingMBID: "rec-2", Title: "Two", Artist: "Artist", Album: "Album",
		LocalPath: f2, SizeBytes: 6, Status: library.OfflineStatusPinned, LibraryState: "present",
	})

	// Retained partial snapshot stuck at 1/2 (50%) with Track 2 error.
	stale := library.OfflineProgressEvent{
		ScopeKey:        "album:alb-m46",
		ScopeType:       library.OfflineScopeAlbum,
		ScopeID:         "alb-m46",
		ScopeState:      "partial",
		Percent:         50,
		ProgressText:    "1/2 • 50%",
		CompletedTracks: 1,
		FailedTracks:    1,
		TotalTracks:     2,
		UpdatedAtMS:     1000,
		Tracks: []library.OfflineTrackProgress{
			{Index: 0, TrackKey: "rec-1", Title: "One", Phase: "pinned", Status: library.OfflineStatusPinned, Percent: 100},
			{Index: 1, TrackKey: "rec-2", Title: "Two", Phase: "failed", Status: library.OfflineStatusError, Percent: -1, ErrorCode: "network", ErrorText: "Network error while downloading."},
		},
	}
	telemetry.OnOffline(stale)

	var emitted []library.OfflineProgressEvent
	r := &Router{
		started:        true,
		offlineStore:   offlineStore,
		downloadsStore: downloadsStore,
		telemetry:      telemetry,
		emitter: func(eventType string, payloadJSON string) {
			if eventType == "offline.progress" {
				var ev library.OfflineProgressEvent
				if err := json.Unmarshal([]byte(payloadJSON), &ev); err == nil {
					emitted = append(emitted, ev)
				}
			}
		},
	}

	r.reconcileRetainedOfflineScopes(ctx, "album:alb-m46")

	got, ok := telemetry.OfflineSnapshot("album:alb-m46")
	if !ok {
		t.Fatal("expected retained snapshot for album:alb-m46")
	}
	if got.CompletedTracks != 2 || got.FailedTracks != 0 || got.Percent != 100 || got.ScopeState != "done" {
		t.Fatalf("reconciled snapshot = %+v, want 2/2 100%% done", got)
	}
	if got.Tracks[1].Phase != "pinned" || got.Tracks[1].ErrorText != "" {
		t.Fatalf("track 2 after reconcile = %+v, want pinned with empty error", got.Tracks[1])
	}
	if len(emitted) == 0 {
		t.Fatal("expected reconciled offline.progress event to be emitted")
	}
}
