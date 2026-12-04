package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestM20PinPartialExpectedTotalAndUnpinBytes(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	payload := []byte(strings.Repeat("audio", 1024))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": {Tier: 1, StreamURL: srv.URL + "/1", FileName: "1.ogg", SizeBytes: uint64(len(payload)), TransferID: "external:" + strings.Repeat("a", 40) + ":0"},
		"rec-2": {Tier: 1, StreamURL: srv.URL + "/2", FileName: "2.ogg", SizeBytes: uint64(len(payload))},
	}}, nil, nil)
	var events []OfflineProgressEvent
	var mu sync.Mutex
	mgr.WithEmitter(func(eventType string, payload any) {
		if ev, ok := payload.(OfflineProgressEvent); ok {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		}
	})
	res, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "alb-1", []OfflinePinItem{
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-1", Title: "One", ArtistName: "A"}},
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-2", Title: "Two", ArtistName: "A"}},
	}, OfflinePinOptions{ExpectedTotalTracks: 3, UnmatchedTracks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.PinnedCount != 2 || res.UnmatchedCount != 1 {
		t.Fatalf("res=%+v", res)
	}
	mu.Lock()
	last := events[len(events)-1]
	mu.Unlock()
	if last.ScopeState != "partial" || last.TotalTracks != 3 || last.CompletedTracks != 2 {
		t.Fatalf("last=%+v", last)
	}
	unp, err := mgr.Unpin(ctx, "", OfflineScopeAlbum, "alb-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if unp.RemovedPins != 2 || unp.RemovedFiles != 2 || unp.ReclaimedBytes == 0 {
		t.Fatalf("unpin=%+v", unp)
	}
}

func TestM20CancelTicketTempAndTransfer(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		for i := 0; i < 10; i++ {
			select {
			case <-block:
				return
			default:
			}
			_, _ = w.Write([]byte(strings.Repeat("x", 256)))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer srv.Close()
	offlineDir := filepath.Join(tmp, "offline")
	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, offlineDir, &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": {Tier: 4, StreamURL: srv.URL + "/1", FileName: "1.ogg", TransferID: "external:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa:0"},
	}}, nil, nil)
	done := make(chan PinResult, 1)
	go func() {
		res, _ := mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-1", []OfflineTrackSpec{{RecordingMBID: "rec-1", Title: "One"}})
		done <- res
	}()
	time.Sleep(80 * time.Millisecond)
	ticket, ok := mgr.BeginCancel(OfflineScopeAlbum, "alb-1", false)
	if !ok || ticket == nil {
		t.Fatal("expected ticket")
	}
	select {
	case <-ticket.Done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not finish")
	}
	close(block)
	select {
	case res := <-done:
		if !res.Canceled {
			t.Fatalf("expected canceled: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pin did not return")
	}
	found := false
	for _, id := range ticket.Transfers {
		if strings.HasPrefix(id, "external:") {
			found = true
		}
	}
	if !found {
		t.Fatalf("transfers=%v", ticket.Transfers)
	}
	entries, _ := os.ReadDir(offlineDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("left temp %s", e.Name())
		}
	}
}

func TestM20PauseTicket(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, _ := Open(ctx, filepath.Join(tmp, "music.db"))
	defer db.Close()
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
	}))
	defer srv.Close()
	defer close(block)
	mgr := NewOfflinePinManager(NewOfflinePinStore(db), filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": {Tier: 1, StreamURL: srv.URL + "/1"},
	}}, nil, nil)
	done := make(chan PinResult, 1)
	go func() {
		res, _ := mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-2", []OfflineTrackSpec{{RecordingMBID: "rec-1", Title: "One"}})
		done <- res
	}()
	time.Sleep(80 * time.Millisecond)
	if ticket, ok := mgr.Pause(OfflineScopeAlbum, "alb-2"); !ok || ticket == nil {
		t.Fatal("expected pause ticket")
	}
	select {
	case res := <-done:
		if !res.Paused {
			t.Fatalf("expected paused: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pause did not finish")
	}
}
