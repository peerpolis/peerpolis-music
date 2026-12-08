package app

import (
	"context"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestM41FailedTrackOmitsPinKindWhilePinnedKeepsIt(t *testing.T) {
	r, _ := startM22Router(t)
	ctx := context.Background()

	// Seed an album download where t1 succeeded (pinned) and t2 failed, both
	// having deliberate OfflinePin rows created up-front.
	_, err := r.offlineStore.EnsurePin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-partial",
		TrackKey: "tk-1", Title: "Good Track", Artist: "Artist", Album: "Album",
		Status: library.OfflineStatusPending, PinKind: library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatal(err)
	}
	p1, _, _ := r.offlineStore.GetPin(ctx, library.OfflineScopeAlbum, "alb-m41-partial", "tk-1")
	_ = r.offlineStore.UpdatePinState(ctx, p1.PinID, library.OfflineStatusPinned, "/tmp/t1.flac", "/tmp", 123, "", "", "")

	p2, err := r.offlineStore.EnsurePin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-partial",
		TrackKey: "tk-2", Title: "Bad Track", Artist: "Artist", Album: "Album",
		Status: library.OfflineStatusPending, PinKind: library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.offlineStore.UpdatePinState(ctx, p2.PinID, library.OfflineStatusError, "", "", 0, "", "", "source error")

	sessPartial, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-partial",
		ScopeKey: "album:alb-m41-partial", Kind: "album", Title: "Partial Album",
		Subtitle: "Artist", State: "partial", TotalTracks: 2, CompletedTracks: 1, FailedTracks: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, sessPartial.SessionID, []library.DownloadSessionTrack{
		{Ordinal: 0, TrackKey: "tk-1", Title: "Good Track", ArtistName: "Artist", State: "pinned", LocalPath: "/tmp/t1.flac"},
		{Ordinal: 1, TrackKey: "tk-2", Title: "Bad Track", ArtistName: "Artist", State: "failed", ErrorText: "Peer timeout"},
	})

	// Also seed a completely failed session with 0 pinned tracks.
	pFail, err := r.offlineStore.EnsurePin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-failed",
		TrackKey: "tk-fail", Title: "Dead Track", Artist: "Artist", Album: "Failed Album",
		Status: library.OfflineStatusPending, PinKind: library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.offlineStore.UpdatePinState(ctx, pFail.PinID, library.OfflineStatusError, "", "", 0, "", "", "unavailable")

	sessFailed, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-failed",
		ScopeKey: "album:alb-m41-failed", Kind: "album", Title: "Failed Album",
		Subtitle: "Artist", State: "failed", TotalTracks: 1, FailedTracks: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, sessFailed.SessionID, []library.DownloadSessionTrack{
		{Ordinal: 0, TrackKey: "tk-fail", Title: "Dead Track", ArtistName: "Artist", State: "failed", ErrorText: "Unavailable"},
	})

	// Check downloads.items on partial session: tk-1 has pin_kind=deliberate, tk-2 has "".
	ok, itemsData, msg := m22Call(t, r, "downloads.items", map[string]any{"download_id": sessPartial.SessionID})
	if !ok {
		t.Fatalf("downloads.items(partial): %s", msg)
	}
	rawItems, _ := itemsData["items"].([]any)
	if len(rawItems) != 2 {
		t.Fatalf("expected 2 items, got %d", len(rawItems))
	}
	item0, _ := rawItems[0].(map[string]any)
	item1, _ := rawItems[1].(map[string]any)
	if got := stringValue(item0["pin_kind"]); got != library.PinKindDeliberate {
		t.Fatalf("pinned item pin_kind=%q, want deliberate", got)
	}
	if got := stringValue(item1["pin_kind"]); got != "" {
		t.Fatalf("failed item must not expose pin_kind, got %q", got)
	}

	// Check failed parent row and failed track row both omit pin_kind.
	ok, listData, msg := m22Call(t, r, "downloads.list", map[string]any{"tab": "failed"})
	if !ok {
		t.Fatalf("downloads.list(failed): %s", msg)
	}
	rows, _ := listData["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected 1 failed row, got %d", len(rows))
	}
	row0, _ := rows[0].(map[string]any)
	if got := stringValue(row0["pin_kind"]); got != "" {
		t.Fatalf("failed parent row must not expose pin_kind, got %q", got)
	}
	if subItems, _ := row0["items"].([]any); len(subItems) != 1 {
		t.Fatalf("expected 1 subitem on failed row, got %d", len(subItems))
	} else if sub0, _ := subItems[0].(map[string]any); stringValue(sub0["pin_kind"]) != "" {
		t.Fatalf("failed row subitem must not expose pin_kind, got %q", stringValue(sub0["pin_kind"]))
	}
}

func TestM41DownloadTrackActionRetryValidationAndLaunch(t *testing.T) {
	r, _ := startM22Router(t)
	ctx := context.Background()

	sess, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m41-retry",
		ScopeKey: "album:alb-m41-retry", Kind: "album", Title: "Retry Album",
		Subtitle: "Artist", State: "partial", TotalTracks: 2, CompletedTracks: 1, FailedTracks: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, sess.SessionID, []library.DownloadSessionTrack{
		{Ordinal: 0, TrackKey: "tk-ok", Title: "Track 1", ArtistName: "Artist", State: "pinned", LocalPath: "/tmp/ok.flac"},
		{Ordinal: 1, TrackKey: "tk-bad", Title: "Track 2", ArtistName: "Artist", State: "failed", ErrorText: "Network error"},
	})

	// Missing track_keys -> invalid_argument.
	ok, _, msg := m22Call(t, r, "downloads.trackAction", map[string]any{
		"download_id": sess.SessionID, "action": "retry",
	})
	if ok || msg != "invalid_argument" {
		t.Fatalf("expected invalid_argument for empty track_keys, got ok=%v msg=%q", ok, msg)
	}

	// Non-failed track -> started: false.
	ok, data, msg := m22Call(t, r, "downloads.trackAction", map[string]any{
		"download_id": sess.SessionID, "action": "retry", "track_keys": []string{"tk-ok"},
	})
	if !ok {
		t.Fatalf("unexpected error for non-failed track: %s", msg)
	}
	if data["started"] != false {
		t.Fatalf("expected started=false for already pinned track, got %+v", data)
	}

	// Failed track -> starts a targeted retry session for just 1 track.
	ok, data, msg = m22Call(t, r, "downloads.trackAction", map[string]any{
		"download_id": sess.SessionID, "action": "retry", "track_keys": []string{"tk-bad"},
	})
	if !ok {
		t.Fatalf("downloads.trackAction(retry) failed: %s", msg)
	}
	if data["started"] != true {
		t.Fatalf("expected started=true, got %+v", data)
	}
	if got, _ := data["retried"].(float64); got != 1 {
		t.Fatalf("expected retried=1, got %+v", data["retried"])
	}
	newID := stringValue(data["download_id"])
	if newID == "" {
		t.Fatalf("expected non-empty new download_id")
	}
}
