package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 29 availability truth tests (plan §3.6). Every test is written
// against the public command surface or the tracker itself and fails on the base
// tree (the command and the projection do not exist there).

type m29EventCapture struct {
	mu       sync.Mutex
	events   []string
	payloads []string
}

func (c *m29EventCapture) emit(eventType, payloadJSON string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, eventType)
	c.payloads = append(c.payloads, payloadJSON)
}

func (c *m29EventCapture) has(eventType string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.events {
		if e == eventType {
			return true
		}
	}
	return false
}

func (c *m29EventCapture) lastPayload(eventType string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.events) - 1; i >= 0; i-- {
		if c.events[i] == eventType {
			return c.payloads[i]
		}
	}
	return ""
}

func startM29Router(t *testing.T) (*Router, *m29EventCapture) {
	t.Helper()
	base := t.TempDir()
	capture := &m29EventCapture{}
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

func seedM29Pin(t *testing.T, r *Router, key, kind, libraryState string) {
	t.Helper()
	_, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType:     library.OfflineScopeTrack,
		ScopeID:       key,
		TrackKey:      key,
		RecordingMBID: key,
		Title:         "Track " + key,
		Artist:        "Artist",
		Album:         "Album",
		LocalPath:     filepath.Join(t.TempDir(), key+".flac"),
		Status:        library.OfflineStatusPinned,
		PinKind:       kind,
		LibraryState:  libraryState,
		SizeBytes:     10,
	})
	if err != nil {
		t.Fatalf("seed pin %s: %v", key, err)
	}
}

func availabilityEntries(t *testing.T, r *Router) map[string]map[string]any {
	t.Helper()
	ok, data, errMsg := m22Call(t, r, "library.availability", map[string]any{})
	if !ok {
		t.Fatalf("library.availability failed: %s", errMsg)
	}
	rows, _ := data["entries"].([]any)
	out := make(map[string]map[string]any, len(rows))
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row == nil {
			continue
		}
		key, _ := row["track_key"].(string)
		if key != "" {
			out[key] = row
		}
	}
	return out
}

func bufferPayload(track metadata.TrackMeta, reason string, bufferedMS, durationMS int64, piecesRoot string) map[string]any {
	return map[string]any{
		"track": map[string]any{
			"recording_mbid": track.RecordingMBID,
			"title":          track.Title,
			"artist_name":    track.ArtistName,
		},
		"source": map[string]any{
			"pieces_root": piecesRoot,
			"info_hash":   "",
			"file_index":  0,
			"tier":        2,
		},
		"reason":      reason,
		"buffered_ms": bufferedMS,
		"duration_ms": durationMS,
	}
}

func TestM29AvailabilityListsDeliberatePinAsDownloadedAndAutoCacheAsCached(t *testing.T) {
	r, _ := startM29Router(t)
	seedM29Pin(t, r, "mbid-deliberate", library.PinKindDeliberate, "present")
	seedM29Pin(t, r, "mbid-autocache", library.PinKindAutoCache, "present")

	entries := availabilityEntries(t, r)
	if got := entries["mbid-deliberate"]["state"]; got != availabilityStateDownloaded {
		t.Fatalf("deliberate pin state = %v, want downloaded (entries=%+v)", got, entries)
	}
	cached := entries["mbid-autocache"]
	if got := cached["state"]; got != availabilityStateCached {
		t.Fatalf("auto-cache pin state = %v, want cached (entries=%+v)", got, entries)
	}
	encoded, _ := json.Marshal(cached)
	if strings.Contains(strings.ToLower(string(encoded)), "downloaded") {
		t.Fatalf("cached entry must never be labelled downloaded: %s", encoded)
	}
}

func TestM29AvailabilityRecordsCompletedBufferAndIgnoresPartial(t *testing.T) {
	r, capture := startM29Router(t)
	track := metadata.TrackMeta{RecordingMBID: "mbid-buffered", Title: "Buffered", ArtistName: "Artist"}

	ok, data, errMsg := m22Call(t, r, "library.availability.buffer",
		bufferPayload(track, availabilityReasonBufferFull, 200000, 200000, "aabbcc"))
	if !ok {
		t.Fatalf("buffer report rejected: %s", errMsg)
	}
	if accepted, _ := data["accepted"].(bool); !accepted {
		t.Fatalf("buffer report not accepted: %+v", data)
	}
	if !capture.has(availabilityEventType) {
		t.Fatalf("expected %s event", availabilityEventType)
	}
	if payload := capture.lastPayload(availabilityEventType); !strings.Contains(payload, availabilityStateCached) || !strings.Contains(payload, availabilityReasonBufferFull) {
		t.Fatalf("unexpected availability event payload: %s", payload)
	}
	entries := availabilityEntries(t, r)
	if got := entries["mbid-buffered"]["state"]; got != availabilityStateCached {
		t.Fatalf("completed buffer state = %v, want cached (entries=%+v)", got, entries)
	}

	// A partially buffered stream must be refused, not silently marked local.
	ok, _, partialMsg := m22Call(t, r, "library.availability.buffer",
		bufferPayload(track, availabilityReasonBufferFull, 100000, 200000, "dddddd"))
	if ok {
		t.Fatal("partial buffer must not be accepted as locally available")
	}
	if partialMsg != "invalid_argument" {
		t.Fatalf("partial rejection should be an invalid_argument refusal, got %q", partialMsg)
	}
	if got := availabilityEntries(t, r)["mbid-buffered"]["state"]; got != availabilityStateCached {
		t.Fatalf("partial report must not change the existing state, got %v", got)
	}
}

func TestM29AvailabilityRecordsCompletedTransferForKnownTrack(t *testing.T) {
	r, _ := startM29Router(t)
	track := metadata.TrackMeta{RecordingMBID: "mbid-transfer", Title: "Transferred", ArtistName: "Artist"}
	piecesRoot := strings.Repeat("ab", 32)
	r.availability.NoteResolvedSource(track, availabilityBufferSource{PiecesRoot: piecesRoot, Tier: 2})

	r.availability.OnTransfer("STATE_CHANGED", &pbv1.TransferStatus{
		TransferId:       "group-transfer-1",
		PiecesRoot:       piecesRoot,
		State:            pbv1.TransferState_TRANSFER_STATE_SEEDING,
		BytesDownloaded:  500,
		TotalBytes:       500,
		BufferReadyBytes: 500,
	})

	entries := availabilityEntries(t, r)
	entry := entries["mbid-transfer"]
	if got := entry["state"]; got != availabilityStateCached {
		t.Fatalf("completed transfer state = %v, want cached (entries=%+v)", got, entries)
	}
	if reason, _ := entry["reason"].(string); reason != availabilityReasonTransferDone {
		t.Fatalf("completed transfer reason = %q, want %q", reason, availabilityReasonTransferDone)
	}

	// A still-running transfer never creates an availability entry.
	other := metadata.TrackMeta{RecordingMBID: "mbid-partial-transfer", Title: "Partial", ArtistName: "Artist"}
	otherRoot := strings.Repeat("cd", 32)
	r.availability.NoteResolvedSource(other, availabilityBufferSource{PiecesRoot: otherRoot, Tier: 2})
	r.availability.OnTransfer("PROGRESS", &pbv1.TransferStatus{
		TransferId:       "group-transfer-2",
		PiecesRoot:       otherRoot,
		State:            pbv1.TransferState_TRANSFER_STATE_DOWNLOADING,
		BytesDownloaded:  100,
		TotalBytes:       500,
		BufferReadyBytes: 100,
	})
	if _, found := availabilityEntries(t, r)["mbid-partial-transfer"]; found {
		t.Fatal("a partially downloaded transfer must not be locally available")
	}
}

func TestM29AvailabilityDropsSessionCacheOnDaemonDisconnect(t *testing.T) {
	r, capture := startM29Router(t)
	seedM29Pin(t, r, "mbid-digital", library.PinKindDeliberate, "present")
	track := metadata.TrackMeta{RecordingMBID: "mbid-ghost", Title: "Ghost", ArtistName: "Artist"}
	if _, ok := r.availability.NoteBuffered(track, availabilityBufferSource{PiecesRoot: "ee"}, availabilityReasonBufferFull); !ok {
		t.Fatal("expected cached entry before disconnect")
	}

	r.availability.OnDaemonStatus(daemon.DaemonStatus{Connected: false})

	entries := availabilityEntries(t, r)
	if _, found := entries["mbid-ghost"]; found {
		t.Fatal("cached session entry must be dropped when the daemon disconnects")
	}
	if got := entries["mbid-digital"]["state"]; got != availabilityStateDownloaded {
		t.Fatalf("durable downloaded pin must survive a daemon disconnect, got %v", got)
	}
	if payload := capture.lastPayload(availabilityEventType); !strings.Contains(payload, availabilityReasonDaemonGone) {
		t.Fatalf("expected daemon_disconnected removal event, got %s", payload)
	}
}

func TestM29AvailabilityMissingLibraryStateDoesNotLie(t *testing.T) {
	r, _ := startM29Router(t)
	seedM29Pin(t, r, "mbid-missing", library.PinKindDeliberate, "missing")
	// Legacy row with no library_state: the local path does not exist.
	_, err := r.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "mbid-legacy-gone", TrackKey: "mbid-legacy-gone",
		Title: "Legacy", Artist: "Artist", Status: library.OfflineStatusPinned,
		PinKind: library.PinKindDeliberate, LocalPath: filepath.Join(t.TempDir(), "gone.flac"),
	})
	if err != nil {
		t.Fatalf("seed legacy pin: %v", err)
	}
	entries := availabilityEntries(t, r)
	if _, found := entries["mbid-missing"]; found {
		t.Fatal("missing daemon library state must not show a local badge")
	}
	if _, found := entries["mbid-legacy-gone"]; found {
		t.Fatal("a vanished legacy local file must not show a local badge")
	}
}

func TestM29AvailabilityJoinsDaemonPinKinds(t *testing.T) {
	tracker := newAvailabilityTracker(nil)
	clientPin := library.OfflinePin{
		TrackKey: "mbid-join", RecordingMBID: "mbid-join", Title: "Join", Artist: "Artist",
		Status: library.OfflineStatusPinned, PinKind: library.PinKindAutoCache,
		DaemonPinID: "dp-1", ContentID: "sha256:aa", LibraryState: "present",
	}
	daemonPins := []*pbv1.LibraryPinInfo{{
		PinId: "dp-1", ContentId: "sha256:aa", PinKind: "deliberate",
		Item: &pbv1.LibraryItemInfo{State: "present", ContentId: "sha256:aa"},
	}}
	entries := tracker.Snapshot(daemonPins, []library.OfflinePin{clientPin})
	if len(entries) != 1 || entries[0].State != availabilityStateDownloaded {
		t.Fatalf("daemon pin kind must refine the client kind, got %+v", entries)
	}

	// Unmatched daemon pins cannot be attributed to a row and must be skipped.
	unmatched := tracker.Snapshot([]*pbv1.LibraryPinInfo{{
		PinId: "dp-other", ContentId: "sha256:bb", PinKind: "deliberate",
		Item: &pbv1.LibraryItemInfo{State: "present"},
	}}, nil)
	if len(unmatched) != 0 {
		t.Fatalf("unmatched daemon pins must not be projected, got %+v", unmatched)
	}
}
