package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type m22EventCapture struct {
	mu     sync.Mutex
	events []string
}

func (c *m22EventCapture) emit(eventType, _ string) {
	c.mu.Lock()
	c.events = append(c.events, eventType)
	c.mu.Unlock()
}

func (c *m22EventCapture) has(eventType string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.events {
		if e == eventType {
			return true
		}
	}
	return false
}

func startM22Router(t *testing.T) (*Router, *m22EventCapture) {
	t.Helper()
	base := t.TempDir()
	capture := &m22EventCapture{}
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
	}, capture.emit)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, capture
}

func m22Call(t *testing.T, r *Router, method string, payload map[string]any) (bool, map[string]any, string) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal %s: %v", method, err)
	}
	env := r.Call(context.Background(), method, raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(env, &out); err != nil {
		t.Fatalf("decode %s envelope: %v (%s)", method, err, env)
	}
	return out.OK, out.Data, firstNonEmpty(out.Code, out.Error)
}

func seedM22TerminalScope(t *testing.T, r *Router, state string) string {
	t.Helper()
	key := "album:alb-1"
	ev := library.OfflineProgressEvent{
		ScopeKey: key, ScopeType: "album", ScopeID: "alb-1",
		ScopeState: state, TotalTracks: 2, CompletedTracks: 2, Percent: 100,
		UpdatedAtMS: time.Now().UTC().UnixMilli(),
	}
	if _, forward := r.telemetry.OnOffline(ev); !forward {
		t.Fatalf("seed snapshot for %s was not forwarded", key)
	}
	return key
}

func seedM22PinAndDownload(t *testing.T, r *Router) {
	t.Helper()
	ctx := context.Background()
	if _, err := r.offlineStore.UpsertPin(ctx, library.OfflinePin{
		PinID: "pin-1", ScopeType: "album", ScopeID: "alb-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: filepath.Join(t.TempDir(), "one.ogg"), SizeBytes: 10,
		Status: "pinned", PinnedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("seed pin: %v", err)
	}
	if _, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		SessionID: "dl-1", ScopeType: "album", ScopeID: "alb-1",
		ScopeKey: "album:alb-1", Kind: "album", Title: "Album",
		State: "completed", TotalTracks: 1, CompletedTracks: 1,
		StartedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix(), FinishedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("seed download session: %v", err)
	}
}

func TestM22OfflineDismissRemovesSnapshotOnly(t *testing.T) {
	r, capture := startM22Router(t)
	ctx := context.Background()
	key := seedM22TerminalScope(t, r, "done")
	seedM22PinAndDownload(t, r)

	pinsBefore, err := r.offlineStore.ListPins(ctx, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, countsBefore, err := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}

	ok, data, msg := m22Call(t, r, "offline.dismiss", map[string]any{
		"scope_type": "album", "scope_id": "alb-1",
	})
	if !ok {
		t.Fatalf("offline.dismiss failed: %s", msg)
	}
	if data["dismissed"] != true || data["scope_key"] != key {
		t.Fatalf("dismiss data=%+v", data)
	}
	if _, exists := r.telemetry.OfflineSnapshot(key); exists {
		t.Fatalf("snapshot %s still retained after dismiss", key)
	}
	if !capture.has("offline.updated") {
		t.Fatalf("offline.updated was not emitted")
	}

	pinsAfter, err := r.offlineStore.ListPins(ctx, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, countsAfter, err := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(pinsBefore) != len(pinsAfter) || len(pinsAfter) != 1 {
		t.Fatalf("offline pins changed: before=%d after=%d", len(pinsBefore), len(pinsAfter))
	}
	if countsBefore.CompletedTab != countsAfter.CompletedTab || countsAfter.CompletedTab != 1 {
		t.Fatalf("downloads changed: counts %+v->%+v", countsBefore, countsAfter)
	}
}

func TestM22OfflineDismissRejectsNonTerminal(t *testing.T) {
	r, _ := startM22Router(t)
	seedM22TerminalScope(t, r, "downloading")
	ok, _, msg := m22Call(t, r, "offline.dismiss", map[string]any{
		"scope_type": "album", "scope_id": "alb-1",
	})
	if ok {
		t.Fatalf("dismiss of a downloading scope must fail")
	}
	if msg != "not_terminal" {
		t.Fatalf("expected not_terminal, got %q", msg)
	}
	if _, exists := r.telemetry.OfflineSnapshot("album:alb-1"); !exists {
		t.Fatalf("non-terminal snapshot was removed")
	}
}

func TestM22OfflineDismissIdempotent(t *testing.T) {
	r, _ := startM22Router(t)
	seedM22TerminalScope(t, r, "canceled")
	if ok, _, msg := m22Call(t, r, "offline.dismiss", map[string]any{"scope_type": "album", "scope_id": "alb-1"}); !ok {
		t.Fatalf("first dismiss: %s", msg)
	}
	ok, data, msg := m22Call(t, r, "offline.dismiss", map[string]any{"scope_type": "album", "scope_id": "alb-1"})
	if !ok {
		t.Fatalf("second dismiss: %s", msg)
	}
	if data["already_dismissed"] != true || data["dismissed"] != false {
		t.Fatalf("second dismiss data=%+v", data)
	}
}

func TestM22OfflineDismissRejectsBadScope(t *testing.T) {
	r, _ := startM22Router(t)
	ok, _, msg := m22Call(t, r, "offline.dismiss", map[string]any{"scope_type": "bogus", "scope_id": "x"})
	if ok || msg != "invalid_argument" {
		t.Fatalf("bad scope: ok=%v msg=%q", ok, msg)
	}
	ok, _, msg = m22Call(t, r, "offline.dismiss", map[string]any{})
	if ok || msg != "unsupported offline scope_type" && msg != "invalid_argument" {
		t.Fatalf("empty scope: ok=%v msg=%q", ok, msg)
	}
}

func TestM22HubTombstoneAndMonotonic(t *testing.T) {
	r, _ := startM22Router(t)
	key := "album:alb-1"
	base := time.Now().UTC().UnixMilli()
	older := library.OfflineProgressEvent{ScopeKey: key, ScopeState: "downloading", UpdatedAtMS: base - 100}
	newer := library.OfflineProgressEvent{ScopeKey: key, ScopeState: "done", UpdatedAtMS: base}
	if _, forward := r.telemetry.OnOffline(older); !forward {
		t.Fatal("first event must be forwarded")
	}
	if ev, forward := r.telemetry.OnOffline(newer); !forward || ev.ScopeState != "done" {
		t.Fatal("newer event must replace")
	}
	if ev, forward := r.telemetry.OnOffline(older); forward || ev.ScopeState != "done" {
		t.Fatal("regressive event must be dropped")
	}
	if _, removed := r.telemetry.DismissOfflineScope(key); !removed {
		t.Fatal("dismiss must remove the snapshot")
	}
	stale := library.OfflineProgressEvent{ScopeKey: key, ScopeState: "done", UpdatedAtMS: base}
	if _, forward := r.telemetry.OnOffline(stale); forward {
		t.Fatal("late duplicate after dismiss must be suppressed")
	}
	r.telemetry.ClearOfflineDismissed(key)
	if snap, ok := r.telemetry.OfflineSnapshot(key); ok {
		t.Fatalf("snapshot unexpectedly retained after dismiss: %+v", snap)
	}
	r.telemetry.mu.Lock()
	_, tombstoned := r.telemetry.dismissedScopes[key]
	r.telemetry.mu.Unlock()
	if tombstoned {
		t.Fatalf("tombstone not cleared")
	}
	if got, forward := r.telemetry.OnOffline(stale); !forward {
		t.Fatalf("cleared tombstone must accept the event (got=%+v)", got)
	}
}

func TestM22AlbumSourcesRequiresKey(t *testing.T) {
	r, _ := startM22Router(t)
	ok, _, msg := m22Call(t, r, "album.sources.resolve", map[string]any{
		"include_external": false,
		"tracks": []map[string]any{{
			"recording_mbid": "rec-1", "title": "One", "artist_name": "Artist", "album_title": "Album",
		}},
	})
	if ok {
		t.Fatalf("resolve with no album key must fail")
	}
	if msg != "invalid_argument" {
		t.Fatalf("expected invalid_argument, got %q", msg)
	}
}

func TestM22AlbumSourcesForceRefreshBypassesCache(t *testing.T) {
	r, _ := startM22Router(t)
	payload := map[string]any{
		"album_mbid": "alb-cache", "album_title": "Album", "artist_name": "Artist",
		"client_token": "t1", "include_external": false,
		"tracks": []map[string]any{{
			"recording_mbid": "rec-1", "title": "One", "artist_name": "Artist", "album_title": "Album",
		}},
	}
	ok, first, msg := m22Call(t, r, "album.sources.resolve", payload)
	if !ok {
		t.Fatalf("first resolve: %s", msg)
	}
	if first["cached"] == true {
		t.Fatalf("first resolve unexpectedly cached")
	}
	ok, second, msg := m22Call(t, r, "album.sources.resolve", payload)
	if !ok {
		t.Fatalf("second resolve: %s", msg)
	}
	if second["cached"] != true {
		t.Fatalf("second resolve should reuse cache, got %+v", second["cached"])
	}
	payload["force_refresh"] = true
	payload["client_token"] = "t2"
	ok, third, msg := m22Call(t, r, "album.sources.resolve", payload)
	if !ok {
		t.Fatalf("force resolve: %s", msg)
	}
	if third["cached"] == true {
		t.Fatalf("force_refresh should bypass the result cache")
	}
}
