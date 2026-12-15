package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOfflinePinScopeProgressAndPinnedMaps(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	payload := []byte(strings.Repeat("audio-bytes-", 4096))
	copy(payload, "OggS")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "49152")
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 3; i++ {
			_, _ = w.Write(payload[:16384])
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(30 * time.Millisecond)
		}
	}))
	defer srv.Close()

	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": {Tier: 1, StreamURL: srv.URL + "/one", FileName: "one.ogg", SizeBytes: 49152},
		"rec-2": {Tier: 1, StreamURL: srv.URL + "/two", FileName: "two.ogg", SizeBytes: 49152},
	}}, nil, func(eventType string, payload any) {})
	var mu sync.Mutex
	var events []OfflineProgressEvent
	mgr.WithEmitter(func(eventType string, payload any) {
		if eventType != "offline.progress" {
			return
		}
		if ev, ok := payload.(OfflineProgressEvent); ok {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}
	})
	res, err := mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-1", []OfflineTrackSpec{
		{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"},
		{RecordingMBID: "rec-2", Title: "Two", ArtistName: "Artist"},
	})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	if res.PinnedCount != 2 || res.ErrorCount != 0 || res.ScopeKey != "album:alb-1" {
		t.Fatalf("unexpected result: %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 {
		t.Fatalf("expected progress events, got %d", len(events))
	}
	last := events[len(events)-1]
	if last.ScopeKey != "album:alb-1" || last.ScopeState != "done" || last.CompletedTracks != 2 || last.TotalTracks != 2 {
		t.Fatalf("unexpected final event: %+v", last)
	}
	if len(last.Tracks) != 2 {
		t.Fatalf("expected track snapshots, got %+v", last.Tracks)
	}

	scopeTracks, err := store.PinnedScopeTracks(ctx)
	if err != nil || len(scopeTracks["album:alb-1"]) == 0 {
		t.Fatalf("scope tracks: %+v err=%v", scopeTracks, err)
	}
	summary, err := store.IsScopePinned(ctx, OfflineScopeAlbum, "alb-1")
	if err != nil || !summary.IsPinned || summary.PinnedCount != 2 {
		t.Fatalf("scope not fully pinned: %+v err=%v", summary, err)
	}
}

func TestOfflinePinCancelMarksUnfinished(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
	}))
	defer srv.Close()
	defer close(block)

	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": {Tier: 1, StreamURL: srv.URL + "/one", FileName: "one.ogg"},
	}}, nil, nil)
	done := make(chan PinResult, 1)
	go func() {
		res, _ := mgr.PinTracks(ctx, OfflineScopeTrack, "rec-1", []OfflineTrackSpec{{RecordingMBID: "rec-1", Title: "One"}})
		done <- res
	}()
	time.Sleep(80 * time.Millisecond)
	if !mgr.Cancel(OfflineScopeTrack, "rec-1") {
		t.Fatal("expected cancel to find active scope")
	}
	select {
	case res := <-done:
		if !res.Canceled {
			t.Fatalf("expected canceled result: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not return")
	}
	scopeTracks, _ := store.PinnedScopeTracks(ctx)
	if len(scopeTracks["track:rec-1"]) != 0 {
		t.Fatalf("canceled row should not be pinned: %+v", scopeTracks)
	}
	pins, _ := store.ListPins(ctx, OfflineScopeTrack, "rec-1", "")
	if len(pins) != 1 || pins[0].LastError != "canceled" {
		t.Fatalf("expected canceled error row, got %+v", pins)
	}
}
