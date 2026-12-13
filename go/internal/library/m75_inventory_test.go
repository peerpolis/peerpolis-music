package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// UI Milestone 75: classifier, keyset indexes, and pin-kind preservation.

func TestM75ClassifyOfflineStatePrecedence(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Hour)
	old := now.Add(-30 * 24 * time.Hour)

	cases := []struct {
		name   string
		ev     OfflineEvidence
		state  string
		reason string
	}{
		{"missing beats everything", OfflineEvidence{
			PinStatus: OfflineStatusPinned, LibraryState: "missing", LocalFileKnown: true, LocalFilePresent: true,
		}, OfflineStateMissing, OfflineReasonObservedMissing},
		{"corrupt mirror is missing", OfflineEvidence{
			MirrorState: "corrupt", VerifiedAt: recent,
		}, OfflineStateMissing, OfflineReasonMirrorCorrupt},
		{"downloading is pending", OfflineEvidence{
			PinStatus: OfflineStatusDownloading,
		}, OfflineStatePending, OfflineReasonDownloading},
		{"paused wins over unknown", OfflineEvidence{
			PinStatus: OfflineStatusPending, Paused: true,
		}, OfflineStatePaused, OfflineReasonPaused},
		{"verified local file", OfflineEvidence{
			PinStatus: OfflineStatusPinned, LocalFileKnown: true, LocalFilePresent: true, VerifiedAt: recent,
		}, OfflineStateAvailableHere, OfflineReasonDeliberatePin},
		{"auto cache keeps its reason", OfflineEvidence{
			PinKind: PinKindAutoCache, LibraryState: "present", VerifiedAt: recent,
		}, OfflineStateAvailableHere, OfflineReasonAutoCache},
		{"remote daemon present", OfflineEvidence{
			DaemonState: "present", DaemonRemote: true, VerifiedAt: recent,
		}, OfflineStateAvailableOnDevice, OfflineReasonRemoteDaemonPin},
		{"local daemon present is here", OfflineEvidence{
			DaemonState: "present", VerifiedAt: recent,
		}, OfflineStateAvailableHere, OfflineReasonDaemonLibrary},
		{"old verification without evidence is stale", OfflineEvidence{
			VerifiedAt: old,
		}, OfflineStateStale, OfflineReasonVerificationOld},
		{"nothing known is unknown", OfflineEvidence{}, OfflineStateUnknown, OfflineReasonNeverObserved},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, reason := ClassifyOfflineState(tc.ev, now)
			if state != tc.state || reason != tc.reason {
				t.Fatalf("ClassifyOfflineState(%+v) = (%q,%q), want (%q,%q)", tc.ev, state, reason, tc.state, tc.reason)
			}
		})
	}
}

func TestM75EnsurePinPreservesPinKind(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m75.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	store := NewOfflinePinStore(db)

	for _, kind := range []string{PinKindAutoCache, PinKindPrefetch, PinKindDeliberate} {
		key := "track:ensure:" + kind
		pin, err := store.EnsurePin(ctx, OfflinePin{
			ScopeType: OfflineScopeAlbum,
			ScopeID:   "album:ensure",
			TrackKey:  key,
			Title:     "Title " + kind,
			Artist:    "Artist",
			PinKind:   kind,
		})
		if err != nil {
			t.Fatalf("ensure %s: %v", kind, err)
		}
		if pin.PinKind != kind {
			t.Fatalf("EnsurePin stored pin_kind %q, want %q", pin.PinKind, kind)
		}
	}
}

func TestM75InventoryIndexesExist(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m75.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	want := map[string]bool{
		"idx_offline_pins_content_id":        false,
		"idx_offline_pins_daemon_pin":        false,
		"idx_offline_pins_sort":              false,
		"idx_offline_pins_verify":            false,
		"idx_library_mirror_items_sort":      false,
		"idx_library_mirror_refs_track_kind": false,
	}
	rows, err := db.SQL().QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index'`)
	if err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for name, found := range want {
		if !found {
			t.Fatalf("missing index %s", name)
		}
	}
}

func TestM75InventoryQueryPlanUsesIndexes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m75.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	store := NewOfflinePinStore(db)
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "album:a", TrackKey: "track:a",
		Title: "Alpha", Artist: "Artist", Status: OfflineStatusPinned,
		PinKind: PinKindDeliberate, LibraryState: "present",
	}); err != nil {
		t.Fatal(err)
	}

	queries := []struct {
		name  string
		query string
		index string
	}{
		{
			name: "offline pins page",
			query: `EXPLAIN QUERY PLAN
				SELECT pin_id FROM offline_pins
				WHERE 1 = 1
				  AND (lower(artist), lower(title), track_key) > ('', '', '')
				ORDER BY lower(artist), lower(title), track_key LIMIT 10`,
			index: "idx_offline_pins_sort",
		},
		{
			// The mirror page joins refs to items; the item side is an indexed
			// primary-key lookup and only the bounded mirror set is sorted.
			name: "mirror refs page",
			query: `EXPLAIN QUERY PLAN
				SELECT r.track_key FROM library_mirror_refs r
				JOIN library_mirror_items i ON i.content_id = r.content_id
				ORDER BY lower(i.artist), lower(i.title), r.track_key LIMIT 10`,
			index: "library_mirror_items",
		},
	}
	for _, tc := range queries {
		rows, err := db.SQL().QueryContext(ctx, tc.query)
		if err != nil {
			t.Fatalf("%s explain: %v", tc.name, err)
		}
		var detail string
		found := false
		for rows.Next() {
			var id, parent, notUsed int
			if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
				rows.Close()
				t.Fatalf("%s scan plan: %v", tc.name, err)
			}
			if strings.Contains(detail, tc.index) {
				found = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatalf("%s plan rows: %v", tc.name, err)
		}
		rows.Close()
		if !found {
			t.Fatalf("%s query plan does not use %s (last detail: %q)", tc.name, tc.index, detail)
		}
	}
}
