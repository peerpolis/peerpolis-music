package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 75: offline inventory and local file inspector tests.
//
// These tests only touch the pure-Go library stores and the command surface; no
// daemon, network or filesystem outside t.TempDir() is involved.

func startM75Router(t *testing.T) *Router {
	t.Helper()
	base := t.TempDir()
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
	}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r
}

func m75Call(t *testing.T, r *Router, method string, payload any) (map[string]any, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := r.Call(context.Background(), method, raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("%s decode: %v (%s)", method, err, string(envBytes))
	}
	if !env.OK {
		t.Fatalf("%s failed (%s): %s", method, env.Code, env.Error)
	}
	return env.Data, string(envBytes)
}

func m75CallErr(t *testing.T, r *Router, method string, payload any) string {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := r.Call(context.Background(), method, raw)
	var env struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("%s decode: %v", method, err)
	}
	if env.OK {
		t.Fatalf("%s unexpectedly succeeded: %s", method, string(envBytes))
	}
	return env.Code
}

func m75WriteFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func m75FlacBytes() []byte {
	buf := make([]byte, 64)
	copy(buf, "fLaC")
	buf[4] = 0x00 // last metadata block, streaminfo
	buf[5], buf[6], buf[7] = 0x00, 0x00, 0x12
	buf[8+10], buf[8+11], buf[8+12] = 0x00, 0xAC, 0x40 // 44100 Hz, 1 channel
	buf[8+13] = 0xF0                                   // 16-bit
	return buf
}

func m75SeedPin(t *testing.T, r *Router, scopeType, scopeID, trackKey, title, kind, libraryState, contentID, localPath string, size int64) library.OfflinePin {
	t.Helper()
	pin, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType:     scopeType,
		ScopeID:       scopeID,
		TrackKey:      trackKey,
		RecordingMBID: "",
		Title:         title,
		Artist:        "Artist " + trackKey,
		Album:         "Album " + trackKey,
		ContentID:     contentID,
		LocalPath:     localPath,
		Status:        library.OfflineStatusPinned,
		PinKind:       kind,
		LibraryState:  libraryState,
		SizeBytes:     size,
	})
	if err != nil {
		t.Fatalf("seed pin %s: %v", trackKey, err)
	}
	if libraryState != "" {
		if err := r.offlineStore.SetPinLibraryHealth(context.Background(), pin.PinID, libraryState); err != nil {
			t.Fatalf("set pin health: %v", err)
		}
		pin.LibraryState = libraryState
	}
	return pin
}

func m75SeedMirror(t *testing.T, r *Router, trackKey, contentID, localPath string, size int64) {
	t.Helper()
	_, err := r.mirrorStore.UpsertItemAndRef(context.Background(), library.MirrorItem{
		ContentID:  contentID,
		RelPath:    "Artist/Album/" + trackKey + ".opus",
		MirrorRoot: filepath.Dir(localPath),
		LocalPath:  localPath,
		SizeBytes:  size,
		PinKind:    library.PinKindDeliberate,
		State:      library.MirrorStatePresent,
		Artist:     "Artist " + trackKey,
		Album:      "Album " + trackKey,
		Title:      "Title " + trackKey,
	}, library.MirrorRef{
		ScopeType: library.OfflineScopeTrack,
		ScopeID:   trackKey,
		TrackKey:  trackKey,
		ContentID: contentID,
		PinKind:   library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatalf("seed mirror %s: %v", trackKey, err)
	}
}

func m75ItemsByKey(t *testing.T, data map[string]any) map[string]map[string]any {
	t.Helper()
	out := make(map[string]map[string]any)
	items, _ := data["items"].([]any)
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		key, _ := item["track_key"].(string)
		out[key] = item
	}
	return out
}

func TestM75OfflineInventoryList(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()

	// (a) deliberate pin, daemon-observed present.
	a := m75SeedPin(t, r, library.OfflineScopeAlbum, "album:a", "track:a", "Alpha", library.PinKindDeliberate, "present", "sha256:"+strings.Repeat("a", 64), "", 100)
	// (b) auto-cache pin, present.
	m75SeedPin(t, r, library.OfflineScopeAlbum, "album:b", "track:b", "Bravo", library.PinKindAutoCache, "present", "sha256:"+strings.Repeat("b", 64), "", 200)
	// (c) legacy local file present on disk, never observed by the daemon.
	cPath := m75WriteFile(t, dir, "c.flac", m75FlacBytes())
	m75SeedPin(t, r, library.OfflineScopeTrack, "track:c", "track:c", "Charlie", library.PinKindDeliberate, "", "", cPath, 64)
	// (d) pending download.
	pending, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "album:d", TrackKey: "track:d",
		Title: "Delta", Artist: "Artist track:d", Status: library.OfflineStatusDownloading,
		PinKind: library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pending
	// (e) observed missing.
	m75SeedPin(t, r, library.OfflineScopeAlbum, "album:e", "track:e", "Echo", library.PinKindDeliberate, "missing", "sha256:"+strings.Repeat("e", 64), "", 500)
	// (f) two scopes pointing at the same content: deduped, counted once.
	shared := "sha256:" + strings.Repeat("f", 64)
	m75SeedPin(t, r, library.OfflineScopeAlbum, "album:f", "track:f", "Foxtrot", library.PinKindDeliberate, "present", shared, "", 1000)
	m75SeedPin(t, r, library.OfflineScopePlaylist, "pl:f", "track:f", "Foxtrot", library.PinKindDeliberate, "present", shared, "", 1000)
	// (g) mirror-only row.
	gPath := m75WriteFile(t, dir, "g.opus", []byte("opus-bytes"))
	m75SeedMirror(t, r, "track:g", "sha256:"+strings.Repeat("g", 64), gPath, 300)

	data, raw := m75Call(t, r, "library.offline.inventory", map[string]any{"limit": 50})
	items := m75ItemsByKey(t, data)
	if len(items) != 7 {
		t.Fatalf("expected 7 inventory tracks, got %d: %v", len(items), items)
	}
	stateOf := func(key string) string {
		item, ok := items[key]
		if !ok {
			t.Fatalf("missing inventory item %q", key)
		}
		state, _ := item["state"].(string)
		return state
	}
	if got := stateOf("track:a"); got != library.OfflineStateAvailableHere {
		t.Fatalf("track:a state = %q, want available_here", got)
	}
	if got := stateOf("track:b"); got != library.OfflineStateAvailableHere {
		t.Fatalf("track:b state = %q, want available_here", got)
	}
	if kind, _ := items["track:b"]["pin_kind"].(string); kind != library.PinKindAutoCache {
		t.Fatalf("track:b pin_kind = %q, want auto_cache", kind)
	}
	if got := stateOf("track:c"); got != library.OfflineStateAvailableHere {
		t.Fatalf("track:c state = %q, want available_here", got)
	}
	if got := stateOf("track:d"); got != library.OfflineStatePending {
		t.Fatalf("track:d state = %q, want pending", got)
	}
	if got := stateOf("track:e"); got != library.OfflineStateMissing {
		t.Fatalf("track:e state = %q, want missing", got)
	}
	if got := stateOf("track:f"); got != library.OfflineStateAvailableHere {
		t.Fatalf("track:f state = %q, want available_here", got)
	}
	if got := stateOf("track:g"); got != library.OfflineStateAvailableHere {
		t.Fatalf("track:g state = %q, want available_here", got)
	}
	// Dedupe: two scopes for track:f must not double the size.
	if size, _ := items["track:f"]["size_bytes"].(float64); size != 1000 {
		t.Fatalf("track:f size = %v, want 1000 (deduped by content)", size)
	}
	if versions, _ := items["track:f"]["versions"].(float64); versions != 1 {
		t.Fatalf("track:f versions = %v, want 1", versions)
	}
	if origin, _ := items["track:g"]["origin"].(string); origin != offlineOriginMirror {
		t.Fatalf("track:g origin = %q, want mirror", origin)
	}
	summary, _ := data["summary"].(map[string]any)
	if summary["available_here"].(float64) != 5 || summary["pending"].(float64) != 1 || summary["missing"].(float64) != 1 {
		t.Fatalf("unexpected summary: %v", summary)
	}
	if summary["tracks"].(float64) != 7 {
		t.Fatalf("summary tracks = %v, want 7", summary["tracks"])
	}
	// The payload must stay path-, URL- and hash-free.
	assertNoOfflineLeak(t, raw, dir, a.LocalPath, cPath, gPath)
}

func assertNoOfflineLeak(t *testing.T, raw, dir string, paths ...string) {
	t.Helper()
	for _, needle := range []string{`\\`, "file://", "http://", "https://", "magnet:", "sha256:", "info_hash", "token=", "passkey"} {
		if strings.Contains(raw, needle) {
			t.Fatalf("offline inventory payload leaked %q: %s", needle, raw)
		}
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if strings.Contains(raw, path) || (dir != "" && strings.Contains(raw, dir)) {
			t.Fatalf("offline inventory payload leaked a filesystem path: %s", raw)
		}
	}
}

func TestM75PlayingTrackLocalFiles(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()
	trackKey := "track:playing"
	lossless := m75WriteFile(t, dir, "lossless.flac", m75FlacBytes())
	lossy := m75WriteFile(t, dir, "lossy.opus", []byte("opus-bytes"))
	mirrored := m75WriteFile(t, dir, "mirrored.opus", []byte("mirrored-bytes"))

	pin := m75SeedPin(t, r, library.OfflineScopeTrack, trackKey, trackKey, "Playing", library.PinKindDeliberate, "present", "sha256:"+strings.Repeat("1", 64), lossless, 64)
	m75SeedPin(t, r, library.OfflineScopeAlbum, "album:p", trackKey, "Playing", library.PinKindAutoCache, "present", "sha256:"+strings.Repeat("2", 64), lossy, 10)
	m75SeedMirror(t, r, trackKey, "sha256:"+strings.Repeat("3", 64), mirrored, 15)

	data, raw := m75Call(t, r, "library.files.track", map[string]any{
		"track_key":           trackKey,
		"title":               "Playing",
		"artist":              "Artist " + trackKey,
		"active_candidate_id": "offline:" + pin.PinID,
	})
	files, _ := data["files"].([]any)
	if len(files) != 3 {
		t.Fatalf("expected 3 local files, got %d: %v", len(files), files)
	}
	active, _ := data["active"].(map[string]any)
	activeID, _ := active["file_id"].(string)
	if activeID == "" || active["determined_by"] != "candidate_id" {
		t.Fatalf("active file not resolved: %v", active)
	}
	activeCount := 0
	var activeFile map[string]any
	for _, rawFile := range files {
		file, _ := rawFile.(map[string]any)
		if file["active"] == true {
			activeCount++
			activeFile = file
			if file["file_id"] != activeID {
				t.Fatalf("active flag/file_id mismatch: %v vs %s", file, activeID)
			}
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly one active file, got %d", activeCount)
	}
	if activeFile["pin_kind"] != library.PinKindDeliberate {
		t.Fatalf("active file pin kind = %v", activeFile["pin_kind"])
	}
	quality, _ := activeFile["quality"].(map[string]any)
	if quality["codec"] != "FLAC" {
		t.Fatalf("active file codec = %v, want FLAC (local probe)", quality["codec"])
	}
	if size, _ := activeFile["size_bytes"].(float64); size != 64 {
		t.Fatalf("active file size = %v, want 64", size)
	}
	assertNoOfflineLeak(t, raw, dir, lossless, lossy, mirrored)

	// An empty or unrelated candidate id must never invent an active file.
	data, _ = m75Call(t, r, "library.files.track", map[string]any{
		"track_key":           trackKey,
		"active_candidate_id": "youtube:none",
	})
	active, _ = data["active"].(map[string]any)
	if active["determined_by"] != "none" {
		t.Fatalf("unexpected active for unrelated candidate: %v", active)
	}
}

func TestM75EmptyOfflineState(t *testing.T) {
	r := startM75Router(t)
	data, raw := m75Call(t, r, "library.offline.summary", map[string]any{})
	if data["empty"] != true {
		t.Fatalf("empty inventory must report empty=true: %v", data)
	}
	summary, _ := data["summary"].(map[string]any)
	if summary["tracks"].(float64) != 0 {
		t.Fatalf("empty summary tracks = %v", summary["tracks"])
	}
	suggestions, _ := data["suggestions"].([]any)
	if len(suggestions) == 0 {
		t.Fatalf("empty state must suggest how to download")
	}
	freshness, _ := data["freshness"].(map[string]any)
	if freshness["daemon_connected"] != false {
		t.Fatalf("daemon must report disconnected: %v", freshness)
	}
	if strings.Contains(raw, "/") {
		t.Fatalf("empty summary leaked a path: %s", raw)
	}

	inventory, _ := m75Call(t, r, "library.offline.inventory", map[string]any{})
	items, _ := inventory["items"].([]any)
	if len(items) != 0 {
		t.Fatalf("empty inventory returned items: %v", items)
	}
	devices, _ := inventory["devices"].([]any)
	if len(devices) != 1 {
		t.Fatalf("expected only the self device without a remote daemon, got %v", devices)
	}
}

func TestM75InventoryPaginationStable(t *testing.T) {
	r := startM75Router(t)
	const total = 120
	for i := 0; i < total; i++ {
		key := "track:" + strings.Repeat("x", 3) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26))
		title := "Title " + key
		if _, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
			ScopeType: library.OfflineScopeTrack, ScopeID: key, TrackKey: key,
			Title: title, Artist: "Artist " + string(rune('a'+i%26)), Status: library.OfflineStatusPinned,
			PinKind: library.PinKindDeliberate, LibraryState: "present", SizeBytes: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seen := make(map[string]bool, total)
	cursor := ""
	pages := 0
	for {
		payload := map[string]any{"limit": 10}
		if cursor != "" {
			payload["cursor"] = cursor
		}
		data, _ := m75Call(t, r, "library.offline.inventory", payload)
		items, _ := data["items"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			key, _ := item["track_key"].(string)
			if seen[key] {
				t.Fatalf("duplicate track %q across pages", key)
			}
			seen[key] = true
		}
		page, _ := data["page"].(map[string]any)
		next, _ := page["next_cursor"].(string)
		hasMore, _ := page["has_more"].(bool)
		pages++
		if pages > 100 {
			t.Fatal("pagination did not terminate")
		}
		if !hasMore || next == "" || len(items) == 0 {
			break
		}
		cursor = next
	}
	if len(seen) < total {
		t.Fatalf("pagination returned %d of %d tracks", len(seen), total)
	}
	// Without a Core M42-capable daemon an unknown device cannot be resolved.
	if code := m75CallErr(t, r, "library.offline.inventory", map[string]any{"device": "moon"}); code != "unsupported" && code != "not_found" {
		t.Fatalf("bad device code = %q", code)
	}
	if code := m75CallErr(t, r, "library.offline.inventory", map[string]any{"cursor": "!!!"}); code != "invalid_argument" {
		t.Fatalf("bad cursor code = %q", code)
	}
}

func TestM75InventoryRedaction(t *testing.T) {
	r := startM75Router(t)
	secretDir := filepath.Join(t.TempDir(), "home-alice", "private-mirror")
	path := m75WriteFile(t, secretDir, "secret-track.flac", m75FlacBytes())
	trackKey := "track:secret"
	m75SeedPin(t, r, library.OfflineScopeTrack, trackKey, trackKey, "Secret", library.PinKindDeliberate, "", "", path, 64)

	responses := make([]string, 0, 4)
	_, raw := m75Call(t, r, "library.offline.inventory", map[string]any{})
	responses = append(responses, raw)
	_, raw = m75Call(t, r, "library.offline.summary", nil)
	responses = append(responses, raw)
	_, raw = m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Secret"})
	responses = append(responses, raw)
	_, raw = m75Call(t, r, "offline.list", nil)
	responses = append(responses, raw)

	for _, body := range responses {
		for _, needle := range []string{"private-mirror", "home-alice", path, "file://", "sha256:", "magnet:", "info_hash"} {
			if strings.Contains(body, needle) {
				t.Fatalf("response leaked %q: %s", needle, body)
			}
		}
	}
}

func TestM75VerifyUpdatesFreshness(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()
	path := m75WriteFile(t, dir, "verify.flac", m75FlacBytes())
	trackKey := "track:verify"
	m75SeedPin(t, r, library.OfflineScopeTrack, trackKey, trackKey, "Verify", library.PinKindDeliberate, "", "", path, 64)

	data, _ := m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Verify"})
	files, _ := data["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("expected one file, got %v", files)
	}
	file, _ := files[0].(map[string]any)
	fileID, _ := file["file_id"].(string)

	verified, _ := m75Call(t, r, "library.files.verify", map[string]any{
		"file_id": fileID, "track_key": trackKey, "title": "Verify",
	})
	if verified["state"] != library.OfflineStateAvailableHere {
		t.Fatalf("verify present file = %v", verified)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	again, _ := m75Call(t, r, "library.files.verify", map[string]any{
		"file_id": fileID, "track_key": trackKey, "title": "Verify",
	})
	if again["state"] != library.OfflineStateMissing {
		t.Fatalf("verify deleted file = %v", again)
	}
	if code := m75CallErr(t, r, "library.files.verify", map[string]any{"file_id": "f_doesnotexist", "track_key": trackKey, "title": "Verify"}); code != "not_found" {
		t.Fatalf("unknown file code = %q", code)
	}
}

func TestM75InventoryRejectsBadRequests(t *testing.T) {
	r := startM75Router(t)
	if code := m75CallErr(t, r, "library.files.track", map[string]any{}); code != "invalid_argument" {
		t.Fatalf("empty files.track code = %q", code)
	}
	if code := m75CallErr(t, r, "library.files.track", map[string]any{
		"track_key": "track:x", "active_candidate_id": strings.Repeat("a", offlineInventoryCandidateMax+1),
	}); code != "invalid_argument" {
		t.Fatalf("long candidate code = %q", code)
	}
}

func TestM75StaleAndFailedVerificationAreNotAvailable(t *testing.T) {
	r := startM75Router(t)
	staleKey := "track:stale"
	stale := m75SeedPin(t, r, library.OfflineScopeAlbum, "album:stale", staleKey,
		"Stale", library.PinKindDeliberate, "present", "sha256:"+strings.Repeat("5", 64), "", 10)
	// Age the observation past the staleness window; with no local file and no
	// daemon confirmation it must not stay "available".
	old := time.Now().Add(-30 * 24 * time.Hour).Unix()
	if _, err := r.db.SQL().ExecContext(context.Background(),
		`UPDATE offline_pins SET library_verified_at = ? WHERE pin_id = ?`, old, stale.PinID); err != nil {
		t.Fatalf("backdate verification: %v", err)
	}
	failed, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "album:failed", TrackKey: "track:failed",
		Title: "Failed", Artist: "Artist", Status: library.OfflineStatusError,
		PinKind: library.PinKindDeliberate, LastError: "download failed",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = failed

	data, _ := m75Call(t, r, "library.offline.inventory", map[string]any{})
	items := m75ItemsByKey(t, data)
	if state, _ := items[staleKey]["state"].(string); state != library.OfflineStateStale {
		t.Fatalf("stale row state = %q, want stale", state)
	}
	if state, _ := items["track:failed"]["state"].(string); state != library.OfflineStateMissing {
		t.Fatalf("failed download state = %q, want missing", state)
	}
	if reason, _ := items["track:failed"]["state_reason"].(string); reason != library.OfflineReasonDownloadFailed {
		t.Fatalf("failed download reason = %q", reason)
	}
}
