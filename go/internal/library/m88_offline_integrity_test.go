package library

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func m88ValidOggPayload(n int) []byte {
	if n < 4 {
		n = 4
	}
	buf := bytes.Repeat([]byte("ogg-audio-"), n/10+1)
	buf = buf[:n]
	copy(buf, "OggS")
	return buf
}

func m88PinManager(t *testing.T, source *OfflineResolvedSource) (*OfflinePinManager, *OfflinePinStore, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: map[string]*OfflineResolvedSource{
		"rec-1": source,
	}}, nil, nil)
	return mgr, store, filepath.Join(tmp, "offline")
}

func m88AssertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read offline dir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestM88OfflineDownloadRejectsTruncatedAndCorruptFiles(t *testing.T) {
	t.Run("truncated short read never promotes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/ogg")
			w.Header().Set("Content-Length", "4096")
			_, _ = w.Write(m88ValidOggPayload(512))
		}))
		defer srv.Close()
		mgr, store, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 4, StreamURL: srv.URL, FileName: "one.ogg", SizeBytes: 4096,
			TransferID: "external:" + strings.Repeat("a", 40) + ":0",
		})
		ctx := context.Background()
		res, err := mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-trunc", []OfflineTrackSpec{
			{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist", AlbumTitle: "Album"},
		})
		if err != nil {
			t.Fatalf("PinTracks returned fatal error: %v", err)
		}
		if res.PinnedCount != 0 || res.ErrorCount != 1 {
			t.Fatalf("truncated result = %+v, want pinned=0 error=1", res)
		}
		pin, ok, err := store.GetPin(ctx, OfflineScopeAlbum, "alb-trunc", "rec-1")
		if err != nil || !ok {
			t.Fatalf("GetPin: ok=%v err=%v", ok, err)
		}
		if pin.Status == OfflineStatusPinned || pin.LocalPath != "" {
			t.Fatalf("truncated download was promoted: %+v", pin)
		}
		if _, err := os.Stat(filepath.Join(offlineDir, "rec-1.ogg")); !os.IsNotExist(err) {
			t.Fatalf("truncated destination file must not exist (err=%v)", err)
		}
		m88AssertNoTempFiles(t, offlineDir)

		// Direct error classification keeps the public sentinel contract.
		_, dlErr := mgr.downloadHTTPToFile(ctx, srv.URL+"/trunc", filepath.Join(offlineDir, "direct.ogg"), OfflinePin{TrackKey: "direct"}, 4096, nil, nil)
		if !errors.Is(dlErr, ErrOfflineIncompleteDownload) {
			t.Fatalf("downloadHTTPToFile error = %v, want ErrOfflineIncompleteDownload", dlErr)
		}
	})

	t.Run("all zero payload rejected", func(t *testing.T) {
		payload := make([]byte, 8192)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "8192")
			_, _ = w.Write(payload)
		}))
		defer srv.Close()
		mgr, store, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 4, StreamURL: srv.URL, FileName: "zero.ogg", SizeBytes: uint64(len(payload)),
		})
		ctx := context.Background()
		res, err := mgr.PinTracks(ctx, OfflineScopeTrack, "rec-1", []OfflineTrackSpec{
			{RecordingMBID: "rec-1", Title: "Zero", ArtistName: "Artist"},
		})
		if err != nil {
			t.Fatalf("PinTracks: %v", err)
		}
		if res.PinnedCount != 0 || res.ErrorCount != 1 {
			t.Fatalf("zero result = %+v, want error", res)
		}
		pin, _, _ := store.GetPin(ctx, OfflineScopeTrack, "rec-1", "rec-1")
		if pin.Status == OfflineStatusPinned || pin.LocalPath != "" {
			t.Fatalf("zero payload was pinned: %+v", pin)
		}
		m88AssertNoTempFiles(t, offlineDir)
	})

	t.Run("html error page rejected", func(t *testing.T) {
		payload := []byte("<html><body><h1>502 Bad Gateway</h1></body></html>")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(payload)
		}))
		defer srv.Close()
		mgr, store, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 4, StreamURL: srv.URL, FileName: "html.flac", SizeBytes: uint64(len(payload)),
		})
		ctx := context.Background()
		res, err := mgr.PinTracks(ctx, OfflineScopeTrack, "rec-1", []OfflineTrackSpec{
			{RecordingMBID: "rec-1", Title: "HTML", ArtistName: "Artist"},
		})
		if err != nil {
			t.Fatalf("PinTracks: %v", err)
		}
		if res.PinnedCount != 0 || res.ErrorCount != 1 {
			t.Fatalf("html result = %+v, want error", res)
		}
		pin, _, _ := store.GetPin(ctx, OfflineScopeTrack, "rec-1", "rec-1")
		if pin.Status == OfflineStatusPinned || pin.LocalPath != "" {
			t.Fatalf("html error page was pinned: %+v", pin)
		}
		m88AssertNoTempFiles(t, offlineDir)
		_, err = mgr.downloadHTTPToFile(ctx, srv.URL, filepath.Join(offlineDir, "direct.flac"), OfflinePin{TrackKey: "direct2"}, int64(len(payload)), nil, nil)
		if !errors.Is(err, ErrOfflineCorruptAudio) {
			t.Fatalf("direct corrupt error = %v, want ErrOfflineCorruptAudio", err)
		}
	})

	t.Run("wrong magic for known extension rejected", func(t *testing.T) {
		payload := []byte(strings.Repeat("not-a-valid-flac-header", 64))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(payload)
		}))
		defer srv.Close()
		mgr, _, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 1, StreamURL: srv.URL, FileName: "fake.flac", SizeBytes: uint64(len(payload)),
		})
		if err := os.MkdirAll(offlineDir, 0o700); err != nil {
			t.Fatalf("mkdir offline: %v", err)
		}
		_, err := mgr.downloadHTTPToFile(context.Background(), srv.URL, filepath.Join(offlineDir, "fake.flac"), OfflinePin{TrackKey: "fake"}, int64(len(payload)), nil, nil)
		if !errors.Is(err, ErrOfflineCorruptAudio) {
			t.Fatalf("wrong-magic error = %v, want ErrOfflineCorruptAudio", err)
		}
		m88AssertNoTempFiles(t, offlineDir)
	})

	t.Run("concurrent writes to same track_key are serialized and valid", func(t *testing.T) {
		payload := m88ValidOggPayload(16384)
		var active atomic.Int32
		var maxActive atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cur := active.Add(1)
			for {
				old := maxActive.Load()
				if cur <= old || maxActive.CompareAndSwap(old, cur) {
					break
				}
			}
			defer active.Add(-1)
			w.Header().Set("Content-Type", "audio/ogg")
			w.Header().Set("Content-Length", "16384")
			_, _ = w.Write(payload[:8192])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(60 * time.Millisecond)
			_, _ = w.Write(payload[8192:])
		}))
		defer srv.Close()
		mgr, _, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 4, StreamURL: srv.URL, FileName: "same.opus", SizeBytes: uint64(len(payload)),
		})
		ctx := context.Background()
		var wg sync.WaitGroup
		results := make([]PinResult, 2)
		errs := make([]error, 2)
		specs := []OfflineTrackSpec{{RecordingMBID: "rec-1", Title: "Same Track", ArtistName: "Artist", AlbumTitle: "Album"}}
		wg.Add(2)
		go func() {
			defer wg.Done()
			results[0], errs[0] = mgr.PinTracks(ctx, OfflineScopeAlbum, "alb-a", specs)
		}()
		go func() {
			defer wg.Done()
			results[1], errs[1] = mgr.PinTracks(ctx, OfflineScopePlaylist, "pl-b", specs)
		}()
		wg.Wait()
		for i := 0; i < 2; i++ {
			if errs[i] != nil {
				t.Fatalf("pin %d error: %v", i, errs[i])
			}
			if results[i].PinnedCount != 1 || results[i].ErrorCount != 0 {
				t.Fatalf("pin %d result = %+v", i, results[i])
			}
		}
		if maxActive.Load() != 1 {
			t.Fatalf("concurrent writes to the same track_key overlapped: max active = %d, want 1", maxActive.Load())
		}
		entries, _ := os.ReadDir(offlineDir)
		validFound := false
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".opus") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(offlineDir, e.Name()))
			if err != nil {
				t.Fatalf("read final file: %v", err)
			}
			if len(data) == len(payload) && string(data[:4]) == "OggS" {
				validFound = true
			}
		}
		if !validFound {
			t.Fatalf("valid final offline file missing in %s (entries=%v)", offlineDir, entries)
		}
		m88AssertNoTempFiles(t, offlineDir)
	})

	t.Run("read stall watchdog aborts dead stream", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/ogg")
			w.Header().Set("Content-Length", "8192")
			_, _ = w.Write(m88ValidOggPayload(512))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()
		defer close(release)
		mgr, _, offlineDir := m88PinManager(t, &OfflineResolvedSource{
			Tier: 4, StreamURL: srv.URL, FileName: "stall.ogg", SizeBytes: 8192,
		})
		mgr.WithReadStallTimeout(80 * time.Millisecond)
		start := time.Now()
		_, err := mgr.downloadHTTPToFile(context.Background(), srv.URL, filepath.Join(offlineDir, "stall.ogg"), OfflinePin{TrackKey: "stall"}, 8192, nil, nil)
		if err == nil {
			t.Fatal("expected stalled stream to fail")
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("stall watchdog took %s, want bounded", elapsed)
		}
		m88AssertNoTempFiles(t, offlineDir)
	})
}
