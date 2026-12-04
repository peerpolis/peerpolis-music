package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTrackerTestStore opens a fresh migrated database and returns a TrackerStore.
func newTrackerTestStore(t *testing.T) (*DB, *TrackerStore) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "trackers.db"))
	if err != nil {
		t.Fatalf("open tracker test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, NewTrackerStore(db)
}

func wantTrackerCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected tracker error %q, got nil", wantCode)
	}
	if got := TrackerErrorCode(err); got != wantCode {
		t.Fatalf("expected tracker error code %q, got %q (%v)", wantCode, got, err)
	}
}

func mustAddTracker(t *testing.T, store *TrackerStore, raw string, enabled bool) AddResult {
	t.Helper()
	res, err := store.AddManual(context.Background(), raw, enabled)
	if err != nil {
		t.Fatalf("add manual tracker %q: %v", raw, err)
	}
	return res
}

func mustObserveTrackers(t *testing.T, store *TrackerStore, sightings []TrackerSighting, autoEnable bool) ObserveResult {
	t.Helper()
	res, err := store.ObserveTrackers(context.Background(), sightings, autoEnable)
	if err != nil {
		t.Fatalf("observe trackers: %v", err)
	}
	return res
}

func mustImportTrackers(t *testing.T, store *TrackerStore, raws []string, enabled bool) ImportResult {
	t.Helper()
	res, err := store.Import(context.Background(), raws, enabled)
	if err != nil {
		t.Fatalf("import trackers: %v", err)
	}
	return res
}

func trackerTestTime(offsetSeconds int64) time.Time {
	return time.Unix(1_800_000_000+offsetSeconds, 0).UTC()
}

type rawTrackerRow struct {
	URL           string
	DisplayURL    string
	Host          string
	HostScope     string
	Origin        string
	BoundInfoHash string
	Private       bool
	Discovered    bool
	Enabled       bool
}

func readRawTrackerRow(t *testing.T, db *DB, id string) rawTrackerRow {
	t.Helper()
	var (
		row                       rawTrackerRow
		privateInt, discoveredInt int
		enabledInt                int
	)
	err := db.SQL().QueryRow(`
		SELECT url, display_url, host, host_scope, origin, is_private, discovered, enabled, bound_infohash
		FROM trackers WHERE id = ?
	`, id).Scan(
		&row.URL,
		&row.DisplayURL,
		&row.Host,
		&row.HostScope,
		&row.Origin,
		&privateInt,
		&discoveredInt,
		&enabledInt,
		&row.BoundInfoHash,
	)
	if err != nil {
		t.Fatalf("read raw tracker row %q: %v", id, err)
	}
	row.Private = privateInt != 0
	row.Discovered = discoveredInt != 0
	row.Enabled = enabledInt != 0
	return row
}

func TestTrackerMigrationFreshDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("open fresh db: %v", err)
	}
	defer db.Close()

	for _, table := range []string{"trackers", "tracker_scan_state"} {
		var count int
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatalf("query table %q: %v", table, err)
		}
		if count != 1 {
			t.Fatalf("expected table %q to exist after migration 009", table)
		}
	}
	for _, index := range []string{
		"idx_trackers_identity",
		"idx_trackers_enabled_open",
		"idx_trackers_scan",
		"idx_trackers_bound_infohash",
	} {
		var count int
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&count); err != nil {
			t.Fatalf("query index %q: %v", index, err)
		}
		if count != 1 {
			t.Fatalf("expected index %q to exist after migration 009", index)
		}
	}

	var recorded int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '009_trackers.sql'`).Scan(&recorded); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if recorded != 1 {
		t.Fatalf("expected migration 009_trackers.sql recorded once, got %d", recorded)
	}

	var lastScan int64
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT last_scan_at_unix FROM tracker_scan_state WHERE id = 1`).Scan(&lastScan); err != nil {
		t.Fatalf("query tracker scan state: %v", err)
	}
	if lastScan != 0 {
		t.Fatalf("expected initial last_scan_at_unix 0, got %d", lastScan)
	}

	store := NewTrackerStore(db)
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts on fresh db: %v", err)
	}
	if counts != (TrackerCounts{MaxRecords: TrackerMaxRecords, MaxEnabled: TrackerMaxEnabled}) {
		t.Fatalf("unexpected fresh counts: %+v", counts)
	}
	rows, listCounts, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list on fresh db: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("expected no tracker rows on fresh db, got %d", len(rows))
	}
	if listCounts.Total != 0 || listCounts.MaxRecords != TrackerMaxRecords {
		t.Fatalf("unexpected fresh list counts: %+v", listCounts)
	}
	enabled, err := store.EnabledOpenTrackers(ctx, 0)
	if err != nil {
		t.Fatalf("enabled open trackers on fresh db: %v", err)
	}
	if len(enabled) != 0 {
		t.Fatalf("expected no enabled trackers on fresh db, got %v", enabled)
	}
}

func TestTrackerMigrationUpgradeFrom008(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade.db")

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx,
		`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at_unix INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	applied := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() == "009_trackers.sql" {
			continue
		}
		sqlBytes, readErr := migrationsFS.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			t.Fatalf("read migration %q: %v", entry.Name(), readErr)
		}
		if _, execErr := rawDB.ExecContext(ctx, string(sqlBytes)); execErr != nil {
			t.Fatalf("apply legacy migration %q: %v", entry.Name(), execErr)
		}
		if _, execErr := rawDB.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, applied_at_unix) VALUES (?, 1700000000)`, entry.Name()); execErr != nil {
			t.Fatalf("record legacy migration %q: %v", entry.Name(), execErr)
		}
		applied++
	}
	if applied != 8 {
		t.Fatalf("expected 8 legacy migrations before 009, got %d", applied)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, fetched_at_unix, expires_at_unix)
		VALUES ('mb:artist:legacy', 'musicbrainz', 'artist', '{}', 1700000000, 0)
	`); err != nil {
		t.Fatalf("seed legacy metadata row: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
		INSERT INTO offline_pins (
			pin_id, scope_type, scope_id, track_key, recording_mbid, title, artist, album,
			group_id, pieces_root, local_path, size_bytes, status, last_error, pinned_at
		) VALUES ('pin-legacy', 'track', 'legacy', 'track-key', '', 'Title', 'Artist', 'Album',
			'group', 'root', '/tmp/legacy', 10, 'pinned', '', 1700000000)
	`); err != nil {
		t.Fatalf("seed legacy offline pin: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open upgraded db: %v", err)
	}
	defer db.Close()

	var migrationCount int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '009_trackers.sql'`).Scan(&migrationCount); err != nil {
		t.Fatalf("query 009 migration: %v", err)
	}
	if migrationCount != 1 {
		t.Fatalf("expected 009 migration applied once, got %d", migrationCount)
	}
	var legacyCacheRows int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM metadata_cache WHERE cache_key = 'mb:artist:legacy'`).Scan(&legacyCacheRows); err != nil {
		t.Fatalf("query legacy metadata row: %v", err)
	}
	if legacyCacheRows != 1 {
		t.Fatalf("expected legacy metadata row preserved, got %d", legacyCacheRows)
	}
	var legacyPinRows int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM offline_pins WHERE pin_id = 'pin-legacy'`).Scan(&legacyPinRows); err != nil {
		t.Fatalf("query legacy offline pin: %v", err)
	}
	if legacyPinRows != 1 {
		t.Fatalf("expected legacy offline pin preserved, got %d", legacyPinRows)
	}

	store := NewTrackerStore(db)
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts after upgrade: %v", err)
	}
	if counts.Total != 0 {
		t.Fatalf("expected zero trackers after upgrade, got %d", counts.Total)
	}
	var lastScan int64
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT last_scan_at_unix FROM tracker_scan_state WHERE id = 1`).Scan(&lastScan); err != nil {
		t.Fatalf("query scan state after upgrade: %v", err)
	}
	if lastScan != 0 {
		t.Fatalf("expected zero initial scan state after upgrade, got %d", lastScan)
	}
}

func TestTrackerMigrationCheckConstraints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "constraints.db"))
	if err != nil {
		t.Fatalf("open constraints db: %v", err)
	}
	defer db.Close()

	const (
		validURL  = "https://tracker.invalid/announce"
		validHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)
	insert := func(args ...any) error {
		_, execErr := db.SQL().ExecContext(ctx, `
			INSERT INTO trackers (
				id, url_hash, url, display_url, scheme, host, host_scope, origin,
				is_private, discovered, enabled, bound_infohash, seen_count,
				first_seen_at_unix, last_seen_at_unix
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, args...)
		return execErr
	}
	valid := func(id, urlHash string) []any {
		return []any{id, urlHash, validURL, validURL, "https", "tracker.invalid", "public", "manual", 0, 0, 0, "", 1, 0, 0}
	}

	if err := insert(valid("valid-row", "hash-valid")...); err != nil {
		t.Fatalf("expected valid tracker row insert to succeed: %v", err)
	}

	cases := []struct {
		name string
		args []any
	}{
		{
			name: "private enabled",
			args: []any{"c1", "h1", "", "[private tracker]", "https", "tracker.invalid", "public", "magnet", 1, 1, 1, validHash, 1, 0, 0},
		},
		{
			name: "private with raw url",
			args: []any{"c2", "h2", validURL, "[private tracker]", "https", "tracker.invalid", "public", "magnet", 1, 1, 0, validHash, 1, 0, 0},
		},
		{
			name: "private without binding",
			args: []any{"c3", "h3", "", "[private tracker]", "https", "tracker.invalid", "public", "magnet", 1, 1, 0, "", 1, 0, 0},
		},
		{
			name: "non-public enabled",
			args: []any{"c4", "h4", "http://127.0.0.1:6969/announce", "http://127.0.0.1:6969/announce", "http", "127.0.0.1:6969", "loopback", "magnet", 0, 1, 1, "", 1, 0, 0},
		},
		{
			name: "invalid origin",
			args: []any{"c5", "h5", validURL, validURL, "https", "tracker.invalid", "public", "bogus", 0, 0, 0, "", 1, 0, 0},
		},
		{
			name: "invalid host scope",
			args: []any{"c6", "h6", validURL, validURL, "https", "tracker.invalid", "wat", "manual", 0, 0, 0, "", 1, 0, 0},
		},
		{
			name: "invalid private flag",
			args: []any{"c7", "h7", validURL, validURL, "https", "tracker.invalid", "public", "manual", 2, 0, 0, "", 1, 0, 0},
		},
		{
			name: "invalid enabled flag",
			args: []any{"c8", "h8", validURL, validURL, "https", "tracker.invalid", "public", "manual", 0, 0, 2, "", 1, 0, 0},
		},
		{
			name: "open without url",
			args: []any{"c9", "h9", "", "", "https", "tracker.invalid", "public", "manual", 0, 0, 0, "", 1, 0, 0},
		},
	}
	for _, tc := range cases {
		if err := insert(tc.args...); err == nil {
			t.Fatalf("expected DB CHECK to reject %q insert", tc.name)
		}
	}
}

func TestTrackerNormalizeTrackerURL(t *testing.T) {
	t.Parallel()
	type validCase struct {
		name          string
		raw           string
		wantCanonical string
		wantScheme    string
		wantHost      string
		wantScope     string
		wantPrivate   bool
	}
	validCases := []validCase{
		{
			name:          "uppercase scheme host and default https port",
			raw:           "HTTPS://Tracker.Example:443/announce/",
			wantCanonical: "https://tracker.example/announce",
			wantScheme:    "https",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "default http port stripped",
			raw:           "http://Tracker.Example:80/announce",
			wantCanonical: "http://tracker.example/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "non-default port preserved",
			raw:           "http://tracker.example:8080/announce",
			wantCanonical: "http://tracker.example:8080/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example:8080",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "udp port preserved",
			raw:           "udp://tracker.example:6969/announce",
			wantCanonical: "udp://tracker.example:6969/announce",
			wantScheme:    "udp",
			wantHost:      "tracker.example:6969",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "udp no inventing default port",
			raw:           "udp://tracker.example/announce",
			wantCanonical: "udp://tracker.example/announce",
			wantScheme:    "udp",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "ipv6 with port",
			raw:           "http://[2001:DB8::1]:8080/announce",
			wantCanonical: "http://[2001:db8::1]:8080/announce",
			wantScheme:    "http",
			wantHost:      "[2001:db8::1]:8080",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "ipv6 default port stripped",
			raw:           "https://[2001:db8::2]:443/announce",
			wantCanonical: "https://[2001:db8::2]/announce",
			wantScheme:    "https",
			wantHost:      "[2001:db8::2]",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "query order preserved",
			raw:           "http://tracker.example/announce?b=2&a=1",
			wantCanonical: "http://tracker.example/announce?b=2&a=1",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "fragment stripped",
			raw:           "http://tracker.example/announce#fragment",
			wantCanonical: "http://tracker.example/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "all trailing slashes stripped",
			raw:           "http://tracker.example/announce///",
			wantCanonical: "http://tracker.example/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "root path normalizes empty",
			raw:           "http://tracker.example/",
			wantCanonical: "http://tracker.example",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "path case preserved",
			raw:           "http://tracker.example/Announce",
			wantCanonical: "http://tracker.example/Announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "trailing dns dot stripped",
			raw:           "http://Tracker.Example./announce",
			wantCanonical: "http://tracker.example/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
		},
		{
			name:          "userinfo classified private",
			raw:           "http://user:SUPERSECRET@tracker.example/announce",
			wantCanonical: "http://user:SUPERSECRET@tracker.example/announce",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
			wantPrivate:   true,
		},
		{
			name:          "sensitive query classified private",
			raw:           "http://tracker.example/announce?passkey=SUPERSECRET",
			wantCanonical: "http://tracker.example/announce?passkey=SUPERSECRET",
			wantScheme:    "http",
			wantHost:      "tracker.example",
			wantScope:     TrackerHostScopePublic,
			wantPrivate:   true,
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			norm, err := NormalizeTrackerURL(tc.raw)
			if err != nil {
				t.Fatalf("normalize %q: %v", tc.raw, err)
			}
			if norm.Canonical != tc.wantCanonical {
				t.Fatalf("canonical: got %q, want %q", norm.Canonical, tc.wantCanonical)
			}
			if norm.Scheme != tc.wantScheme {
				t.Fatalf("scheme: got %q, want %q", norm.Scheme, tc.wantScheme)
			}
			if norm.Host != tc.wantHost {
				t.Fatalf("host: got %q, want %q", norm.Host, tc.wantHost)
			}
			if norm.HostScope != tc.wantScope {
				t.Fatalf("host scope: got %q, want %q", norm.HostScope, tc.wantScope)
			}
			if norm.Private != tc.wantPrivate {
				t.Fatalf("private: got %v, want %v", norm.Private, tc.wantPrivate)
			}
			if len(norm.URLHash) != 64 || norm.URLHash != TrackerURLHash(norm.Canonical) {
				t.Fatalf("url hash mismatch: %q", norm.URLHash)
			}
			// Normalization must be idempotent.
			again, err := NormalizeTrackerURL(norm.Canonical)
			if err != nil {
				t.Fatalf("normalize canonical %q: %v", norm.Canonical, err)
			}
			if again.Canonical != norm.Canonical || again.HostScope != norm.HostScope || again.Private != norm.Private {
				t.Fatalf("normalization not idempotent: first=%+v second=%+v", norm, again)
			}
		})
	}

	invalidCases := []struct {
		name     string
		raw      string
		wantCode string
	}{
		{name: "empty", raw: "", wantCode: TrackerCodeURLEmpty},
		{name: "whitespace", raw: "   ", wantCode: TrackerCodeURLEmpty},
		{name: "websocket", raw: "ws://tracker.example/announce", wantCode: TrackerCodeSchemeUnsupported},
		{name: "secure websocket", raw: "wss://tracker.example/announce", wantCode: TrackerCodeSchemeUnsupported},
		{name: "ftp", raw: "ftp://tracker.example/announce", wantCode: TrackerCodeSchemeUnsupported},
		{name: "file", raw: "file:///tmp/tracker", wantCode: TrackerCodeSchemeUnsupported},
		{name: "relative", raw: "tracker.example/announce", wantCode: TrackerCodeURLInvalid},
		{name: "missing host", raw: "http:///announce", wantCode: TrackerCodeURLInvalid},
		{name: "port out of range", raw: "http://tracker.example:99999/announce", wantCode: TrackerCodeURLInvalid},
		{name: "udp port zero", raw: "udp://tracker.example:0/announce", wantCode: TrackerCodeURLInvalid},
		{name: "non numeric port", raw: "http://tracker.example:abc/announce", wantCode: TrackerCodeURLInvalid},
		{name: "control newline", raw: "http://tracker.example/an\nnounce", wantCode: TrackerCodeURLInvalid},
		{name: "control nul", raw: "http://tracker.example/an\x00nounce", wantCode: TrackerCodeURLInvalid},
		{
			name:     "overlong",
			raw:      "http://tracker.example/" + strings.Repeat("a", TrackerMaxURLBytes+8),
			wantCode: TrackerCodeURLTooLong,
		},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			_, err := NormalizeTrackerURL(tc.raw)
			wantTrackerCode(t, err, tc.wantCode)
		})
	}
}

func TestTrackerTrailingDotLocalhostScope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw       string
		wantHost  string
		wantScope string
	}{
		{raw: "http://localhost.:6969/announce", wantHost: "localhost:6969", wantScope: TrackerHostScopeLoopback},
		{raw: "http://LOCALHOST/announce", wantHost: "localhost", wantScope: TrackerHostScopeLoopback},
		{raw: "udp://localhost.:80/announce", wantHost: "localhost:80", wantScope: TrackerHostScopeLoopback},
	}
	for _, tc := range cases {
		norm, err := NormalizeTrackerURL(tc.raw)
		if err != nil {
			t.Fatalf("normalize %q: %v", tc.raw, err)
		}
		if norm.Host != tc.wantHost {
			t.Fatalf("normalize %q host: got %q, want %q", tc.raw, norm.Host, tc.wantHost)
		}
		if norm.HostScope != tc.wantScope {
			t.Fatalf("normalize %q scope: got %q, want %q", tc.raw, norm.HostScope, tc.wantScope)
		}
		if norm.Private {
			t.Fatalf("normalize %q unexpectedly private", tc.raw)
		}
	}
}

func TestTrackerHostScopeTable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		host      string
		wantScope string
	}{
		{host: "tracker.example", wantScope: TrackerHostScopePublic},
		{host: "tracker.example.invalid", wantScope: TrackerHostScopePublic},
		{host: "tracker.example:8080", wantScope: TrackerHostScopePublic},
		{host: "8.8.8.8", wantScope: TrackerHostScopePublic},
		{host: "2001:4860:4860::8888", wantScope: TrackerHostScopePublic},
		{host: "127.0.0.1", wantScope: TrackerHostScopeLoopback},
		{host: "127.1.2.3", wantScope: TrackerHostScopeLoopback},
		{host: "[::1]", wantScope: TrackerHostScopeLoopback},
		{host: "::1", wantScope: TrackerHostScopeLoopback},
		{host: "localhost", wantScope: TrackerHostScopeLoopback},
		{host: "localhost.", wantScope: TrackerHostScopeLoopback},
		{host: "10.0.0.5", wantScope: TrackerHostScopePrivate},
		{host: "172.16.0.1", wantScope: TrackerHostScopePrivate},
		{host: "192.168.1.10", wantScope: TrackerHostScopePrivate},
		{host: "fd12:3456:789a::1", wantScope: TrackerHostScopePrivate},
		{host: "fc00::1", wantScope: TrackerHostScopePrivate},
		{host: "169.254.169.254", wantScope: TrackerHostScopeLinkLocal},
		{host: "fe80::1", wantScope: TrackerHostScopeLinkLocal},
		{host: "0.0.0.0", wantScope: TrackerHostScopeUnspecified},
		{host: "::", wantScope: TrackerHostScopeUnspecified},
		{host: "2130706433", wantScope: TrackerHostScopeUnspecified},
		{host: "0x7f000001", wantScope: TrackerHostScopeUnspecified},
		{host: "0177.0.0.1", wantScope: TrackerHostScopeUnspecified},
		{host: "127.1", wantScope: TrackerHostScopeUnspecified},
		{host: "1.2.3.4.5", wantScope: TrackerHostScopeUnspecified},
		{host: "999.1.1.1", wantScope: TrackerHostScopeUnspecified},
		{host: "::ffff:127.0.0.1", wantScope: TrackerHostScopeLoopback},
		{host: "::ffff:10.0.0.1", wantScope: TrackerHostScopePrivate},
		{host: "::ffff:8.8.8.8", wantScope: TrackerHostScopeUnspecified},
		{host: "", wantScope: TrackerHostScopeUnspecified},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			if got := HostScope(tc.host); got != tc.wantScope {
				t.Fatalf("HostScope(%q): got %q, want %q", tc.host, got, tc.wantScope)
			}
		})
	}
}

func TestTrackerPrivateClassification(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		raw         string
		wantPrivate bool
	}{
		{name: "userinfo", raw: "http://user:pass@tracker.example/announce", wantPrivate: true},
		{name: "passkey query", raw: "http://tracker.example/announce?passkey=abc123", wantPrivate: true},
		{name: "key query", raw: "http://tracker.example/announce?key=abc", wantPrivate: true},
		{name: "token query", raw: "http://tracker.example/announce?token=abc", wantPrivate: true},
		{name: "apikey query", raw: "http://tracker.example/announce?apikey=abc", wantPrivate: true},
		{name: "torrent_pass query", raw: "http://tracker.example/announce?torrent_pass=abc", wantPrivate: true},
		{name: "announce_key query", raw: "http://tracker.example/announce?announce_key=abc", wantPrivate: true},
		{name: "32 hex path segment", raw: "http://tracker.example/0123456789abcdef0123456789abcdef/announce", wantPrivate: true},
		{name: "uuid path segment", raw: "http://tracker.example/123e4567-e89b-12d3-a456-426614174000/announce", wantPrivate: true},
		{name: "20 mixed alnum path segment", raw: "http://tracker.example/abcdef1234567890abcd/announce", wantPrivate: true},
		{name: "explicit passkey segment with value", raw: "http://tracker.example/announce/passkey/abc", wantPrivate: true},
		{name: "explicit key segment with value", raw: "http://tracker.example/key/shortvalue", wantPrivate: true},
		{name: "short token after announce", raw: "http://tracker.example/announce/abc12345", wantPrivate: true},
		{name: "32 hex host token", raw: "http://0123456789abcdef0123456789abcdef.tracker.example/announce", wantPrivate: true},
		{name: "mixed alnum host token", raw: "http://abcdef1234567890abcdef.tracker.example/announce", wantPrivate: true},
		{name: "uuid host token", raw: "http://123e4567-e89b-12d3-a456-426614174000.tracker.example/announce", wantPrivate: true},
		{name: "plain announce open", raw: "http://tracker.example/announce", wantPrivate: false},
		{name: "udp announce open", raw: "udp://tracker.example:6969/announce", wantPrivate: false},
		{name: "public query open", raw: "http://tracker.example/announce?mode=normal&x=1", wantPrivate: false},
		{name: "host only open", raw: "https://tracker.example", wantPrivate: false},
		{name: "announce.php open", raw: "http://tracker.example/announce.php", wantPrivate: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPrivateTracker(tc.raw); got != tc.wantPrivate {
				t.Fatalf("IsPrivateTracker(%q): got %v, want %v", tc.raw, got, tc.wantPrivate)
			}
			norm, err := NormalizeTrackerURL(tc.raw)
			if err != nil {
				t.Fatalf("normalize %q: %v", tc.raw, err)
			}
			if norm.Private != tc.wantPrivate {
				t.Fatalf("NormalizeTrackerURL(%q).Private: got %v, want %v", tc.raw, norm.Private, tc.wantPrivate)
			}
		})
	}

	if IsPrivateTracker("") || IsPrivateTracker(":::") || IsPrivateTracker(strings.Repeat("a", TrackerMaxURLBytes+1)) {
		t.Fatal("expected invalid input not to be classified private")
	}
}

func TestTrackerPrivateDisplayRedacted(t *testing.T) {
	t.Parallel()
	raw := "https://user:SUPERSECRET@tracker.invalid/announce/0123456789abcdef0123456789abcdef?passkey=SUPERSECRET2"
	norm, err := NormalizeTrackerURL(raw)
	if err != nil {
		t.Fatalf("normalize private url: %v", err)
	}
	if !norm.Private {
		t.Fatal("expected userinfo tracker classified private")
	}
	if !strings.Contains(norm.Canonical, "SUPERSECRET") {
		t.Fatal("expected canonical (hash input) to retain credential material in memory")
	}
	if strings.Contains(norm.DisplayURL, "SUPERSECRET") || strings.Contains(norm.Host, "SUPERSECRET") {
		t.Fatalf("display/host leaked credentials: display=%q host=%q", norm.DisplayURL, norm.Host)
	}
	if norm.DisplayURL != "https://tracker.invalid" {
		t.Fatalf("unexpected private display url: %q", norm.DisplayURL)
	}
	if strings.Contains(norm.DisplayURL, "/announce") || strings.Contains(norm.DisplayURL, "passkey") {
		t.Fatalf("private display url leaked path or query: %q", norm.DisplayURL)
	}
	if norm.URLHash != TrackerURLHash(norm.Canonical) || len(norm.URLHash) != 64 {
		t.Fatalf("unexpected url hash: %q", norm.URLHash)
	}

	hostTokenRaw := "https://abcdef1234567890abcdef.tracker.invalid/announce"
	hostTokenNorm, err := NormalizeTrackerURL(hostTokenRaw)
	if err != nil {
		t.Fatalf("normalize host-token url: %v", err)
	}
	if !hostTokenNorm.Private {
		t.Fatal("expected host token tracker classified private")
	}
	if hostTokenNorm.Host != privateTrackerRedaction || hostTokenNorm.DisplayURL != privateTrackerRedaction {
		t.Fatalf("expected host token redacted, got host=%q display=%q", hostTokenNorm.Host, hostTokenNorm.DisplayURL)
	}
}

func TestTrackerStoreAddManualCRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	res := mustAddTracker(t, store, "https://t1.tracker.invalid/announce", true)
	if !res.Created || !res.Tracker.Enabled || res.CapReached {
		t.Fatalf("unexpected first add: %+v", res)
	}
	rec := res.Tracker
	if rec.Origin != TrackerOriginManual || rec.Discovered || rec.Private || rec.Local {
		t.Fatalf("unexpected first add flags: %+v", rec)
	}
	if rec.SeenCount != 0 || rec.FirstSeenAtUnix != now.Unix() || rec.LastSeenAtUnix != now.Unix() {
		t.Fatalf("unexpected first add counters: %+v", rec)
	}
	if rec.URL != "https://t1.tracker.invalid/announce" || rec.DisplayURL != rec.URL {
		t.Fatalf("unexpected first add url fields: %+v", rec)
	}
	if rec.ID != TrackerURLHash(rec.URL) {
		t.Fatalf("expected open id to equal url hash: id=%q hash=%q", rec.ID, TrackerURLHash(rec.URL))
	}
	if res.Counts.Total != 1 || res.Counts.Enabled != 1 {
		t.Fatalf("unexpected first add counts: %+v", res.Counts)
	}

	got, err := store.Get(ctx, rec.ID)
	if err != nil {
		t.Fatalf("get tracker: %v", err)
	}
	if got != rec {
		t.Fatalf("get mismatch: got %+v want %+v", got, rec)
	}

	// Duplicate add promotes/updates without duplicating or inflating counters.
	now = trackerTestTime(1)
	dup := mustAddTracker(t, store, "https://t1.tracker.invalid/announce", false)
	if dup.Created {
		t.Fatal("expected duplicate add not to create a row")
	}
	if dup.Tracker.Enabled {
		t.Fatal("expected duplicate add to apply requested disabled state")
	}
	if dup.Tracker.SeenCount != 0 || dup.Tracker.FirstSeenAtUnix != rec.FirstSeenAtUnix {
		t.Fatalf("expected counters preserved on promotion: %+v", dup.Tracker)
	}
	if dup.Counts.Total != 1 {
		t.Fatalf("expected one row after duplicate add, got %d", dup.Counts.Total)
	}
	// Re-enable through add.
	enabledAgain := mustAddTracker(t, store, "https://t1.tracker.invalid/announce", true)
	if !enabledAgain.Tracker.Enabled || enabledAgain.Created {
		t.Fatalf("unexpected re-enable through add: %+v", enabledAgain)
	}

	second := mustAddTracker(t, store, "https://t2.tracker.invalid/announce", false)
	if second.Tracker.Enabled {
		t.Fatal("expected second tracker to be stored disabled")
	}

	rows, counts, err := store.List(ctx, false)
	if err != nil {
		t.Fatalf("list trackers: %v", err)
	}
	if len(rows) != 2 || counts.Total != 2 || counts.Enabled != 1 {
		t.Fatalf("unexpected list after adds: rows=%d counts=%+v", len(rows), counts)
	}
	if !rows[0].Enabled || rows[0].ID != rec.ID {
		t.Fatalf("expected enabled tracker first in list: %+v", rows[0])
	}

	if err := store.Remove(ctx, rec.ID); err != nil {
		t.Fatalf("remove tracker: %v", err)
	}
	if _, err := store.Get(ctx, rec.ID); TrackerErrorCode(err) != TrackerCodeNotFound {
		t.Fatalf("expected tracker_not_found after remove, got %v", err)
	}
	wantTrackerCode(t, store.Remove(ctx, rec.ID), TrackerCodeNotFound)
	remaining, counts, err := store.List(ctx, false)
	if err != nil {
		t.Fatalf("list after remove: %v", err)
	}
	if len(remaining) != 1 || counts.Total != 1 {
		t.Fatalf("unexpected list after remove: rows=%d counts=%+v", len(remaining), counts)
	}
}

func TestTrackerStoreAddManualRejects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, store := newTrackerTestStore(t)

	privateCases := []string{
		"https://tracker.invalid/announce?passkey=SUPERSECRET",
		"https://user:SUPERSECRET@tracker.invalid/announce",
	}
	for _, raw := range privateCases {
		_, err := store.AddManual(ctx, raw, true)
		wantTrackerCode(t, err, TrackerCodePrivateForbidden)
		if err != nil && strings.Contains(err.Error(), "SUPERSECRET") {
			t.Fatalf("private add error leaked credential: %v", err)
		}
	}

	localCases := []string{
		"http://127.0.0.1:6969/announce",
		"http://192.168.1.5/announce",
		"http://169.254.169.254/announce",
		"http://[fd00::1]:6969/announce",
		"http://2130706433/announce",
		"http://0x7f000001/announce",
	}
	for _, raw := range localCases {
		_, err := store.AddManual(ctx, raw, true)
		wantTrackerCode(t, err, TrackerCodeLocalForbidden)
		if err != nil && strings.Contains(err.Error(), "127.0.0.1") {
			t.Fatalf("local add error leaked host: %v", err)
		}
	}

	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts after rejected adds: %v", err)
	}
	if counts.Total != 0 {
		t.Fatalf("expected no rows after rejected adds, got %d (%s)", counts.Total, db.Path())
	}
}

func TestTrackerStorePromotionPreservesCounters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	raw := "https://promote.tracker.invalid/announce"
	obs := mustObserveTrackers(t, store, []TrackerSighting{{URL: raw, Origin: TrackerOriginMagnet}}, false)
	if obs.Added != 1 {
		t.Fatalf("expected one observed row, got %+v", obs)
	}
	now = trackerTestTime(10)
	obs = mustObserveTrackers(t, store, []TrackerSighting{{URL: raw, Origin: TrackerOriginMagnet}}, false)
	if obs.Updated != 1 || obs.Added != 0 {
		t.Fatalf("expected repeated sighting to update one row, got %+v", obs)
	}
	obsRows, _, err := store.List(ctx, false)
	if err != nil {
		t.Fatalf("list observed rows: %v", err)
	}
	if len(obsRows) != 1 {
		t.Fatalf("expected one observed row, got %d", len(obsRows))
	}
	discoveredID := obsRows[0].ID
	if !obsRows[0].Discovered || obsRows[0].SeenCount != 2 || obsRows[0].Origin != TrackerOriginMagnet {
		t.Fatalf("unexpected discovered row before promotion: %+v", obsRows[0])
	}

	promoted := mustAddTracker(t, store, raw, true)
	if promoted.Created {
		t.Fatal("expected promotion of existing discovered row, not creation")
	}
	if promoted.Tracker.Discovered || promoted.Tracker.Origin != TrackerOriginManual || !promoted.Tracker.Enabled {
		t.Fatalf("unexpected promoted row: %+v", promoted.Tracker)
	}
	if promoted.Tracker.SeenCount != 2 {
		t.Fatalf("expected promotion to preserve seen_count, got %d", promoted.Tracker.SeenCount)
	}
	if promoted.Tracker.ID != discoveredID {
		t.Fatalf("expected promotion to keep identity: %q != %q", promoted.Tracker.ID, discoveredID)
	}
	counts := promoted.Counts
	if counts.Total != 1 || counts.Discovered != 0 || counts.Enabled != 1 {
		t.Fatalf("unexpected counts after promotion: %+v", counts)
	}

	// A later observation never re-originates or re-enables a reviewed row.
	now = trackerTestTime(20)
	obs = mustObserveTrackers(t, store, []TrackerSighting{{URL: raw, Origin: TrackerOriginInspect}}, false)
	if obs.Updated != 1 {
		t.Fatalf("expected later observation to update counters, got %+v", obs)
	}
	records, _, err := store.List(ctx, false)
	if err != nil {
		t.Fatalf("list after later observation: %v", err)
	}
	if len(records) != 1 || records[0].Origin != TrackerOriginManual || !records[0].Enabled || records[0].Discovered {
		t.Fatalf("later observation mutated reviewed row: %+v", records[0])
	}
}

func TestTrackerStoreObservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, store := newTrackerTestStore(t)
	now := trackerTestTime(100)
	store.WithClock(func() time.Time { return now })

	open1 := "https://open1.tracker.invalid/announce"
	open2 := "https://open2.tracker.invalid/announce"
	privateURL := "https://tracker.invalid/announce?passkey=SUPERSECRET"
	infoHash40 := strings.Repeat("a", 40)
	infoHash64 := strings.Repeat("b", 64)

	batch := []TrackerSighting{
		{URL: open1, Origin: TrackerOriginMagnet},
		{URL: open2, Origin: TrackerOriginMetainfo},
		{URL: privateURL, Origin: TrackerOriginMagnet, InfoHash: infoHash40},
		{URL: privateURL, Origin: TrackerOriginMagnet, InfoHash: infoHash64},
		{URL: privateURL, Origin: TrackerOriginMagnet},
		{URL: privateURL, Origin: TrackerOriginMagnet, InfoHash: "not-a-valid-infohash"},
		{URL: "ws://tracker.invalid/announce", Origin: TrackerOriginMagnet},
		{URL: open1, Origin: TrackerOriginMagnet},
		{URL: "https://unknown-origin.tracker.invalid/announce", Origin: "bogus"},
	}
	obs := mustObserveTrackers(t, store, batch, false)
	if obs.Added != 4 || obs.PrivateAdded != 2 || obs.Updated != 0 || obs.Skipped != 4 {
		t.Fatalf("unexpected observation result: %+v", obs)
	}

	rows, counts, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list after observation: %v", err)
	}
	if counts.Total != 4 || counts.Private != 2 || counts.Discovered != 4 || counts.DiscoveredOpen != 2 || counts.Enabled != 0 {
		t.Fatalf("unexpected counts after observation: %+v", counts)
	}
	if len(rows) != 4 {
		t.Fatalf("expected four observed rows, got %d", len(rows))
	}
	for _, rec := range rows {
		if !rec.Discovered || rec.Enabled {
			t.Fatalf("expected discovered disabled rows only: %+v", rec)
		}
		if rec.Private && rec.Local {
			t.Fatalf("expected private row not counted local: %+v", rec)
		}
	}

	// The private rows store no raw URL and bind to a normalized infohash.
	privateHashes := map[string]bool{infoHash40: true, infoHash64: true}
	privateRows := 0
	for _, rec := range rows {
		if !rec.Private {
			continue
		}
		privateRows++
		raw := readRawTrackerRow(t, db, rec.ID)
		if raw.URL != "" {
			t.Fatalf("private row stored a raw url: %q", raw.URL)
		}
		if raw.DisplayURL != "https://tracker.invalid" || raw.Host != "tracker.invalid" {
			t.Fatalf("unexpected private display/host: %+v", raw)
		}
		if !privateHashes[raw.BoundInfoHash] {
			t.Fatalf("unexpected private binding: %q", raw.BoundInfoHash)
		}
		if raw.Private != true || raw.Discovered != true || raw.Enabled != false {
			t.Fatalf("unexpected private row flags: %+v", raw)
		}
		expectedID := privateTrackerID(TrackerURLHash(privateURLNormalized(t, privateURL)), raw.BoundInfoHash)
		if rec.ID != expectedID {
			t.Fatalf("unexpected private id: got %q want %q", rec.ID, expectedID)
		}
	}
	if privateRows != 2 {
		t.Fatalf("expected two private rows, got %d", privateRows)
	}

	// Repeated observation increments counters once per row; batch duplicates
	// never inflate them.
	now = trackerTestTime(200)
	obs = mustObserveTrackers(t, store, []TrackerSighting{
		{URL: open1, Origin: TrackerOriginMagnet},
		{URL: open1, Origin: TrackerOriginMagnet},
		{URL: open2, Origin: TrackerOriginInspect},
	}, false)
	if obs.Updated != 2 || obs.Added != 0 {
		t.Fatalf("unexpected repeated observation result: %+v", obs)
	}
	rows, _, err = store.List(ctx, false)
	if err != nil {
		t.Fatalf("list after repeated observation: %v", err)
	}
	byURL := map[string]TrackerRecord{}
	for _, rec := range rows {
		byURL[rec.URL] = rec
	}
	if got := byURL[open1].SeenCount; got != 2 {
		t.Fatalf("expected open1 seen_count 2, got %d", got)
	}
	if got := byURL[open2].SeenCount; got != 2 {
		t.Fatalf("expected open2 seen_count 2, got %d", got)
	}
	if got := byURL[open2].LastSeenAtUnix; got != trackerTestTime(200).Unix() {
		t.Fatalf("expected open2 last_seen advanced, got %d", got)
	}
}

// privateURLNormalized returns the canonical form used for the private identity hash.
func privateURLNormalized(t *testing.T, raw string) string {
	t.Helper()
	norm, err := NormalizeTrackerURL(raw)
	if err != nil {
		t.Fatalf("normalize private fixture: %v", err)
	}
	return norm.Canonical
}

func TestTrackerStoreObservationAutoEnableAndContainment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	pub := "https://auto.tracker.invalid/announce"
	loopback := "http://127.0.0.1:6969/announce"
	privateURL := "https://tracker.invalid/announce?passkey=SUPERSECRET"
	infoHash := strings.Repeat("c", 40)

	res := mustObserveTrackers(t, store, []TrackerSighting{
		{URL: pub, Origin: TrackerOriginMagnet},
		{URL: loopback, Origin: TrackerOriginInspect},
		{URL: privateURL, Origin: TrackerOriginInspect, InfoHash: infoHash},
	}, true)
	if res.Added != 3 || res.PrivateAdded != 1 || res.DisabledByCap != 0 {
		t.Fatalf("unexpected auto-enable observation result: %+v", res)
	}

	rows, counts, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list auto-enabled rows: %v", err)
	}
	byKey := map[string]TrackerRecord{}
	for _, rec := range rows {
		if rec.Private {
			byKey["private"] = rec
			continue
		}
		byKey[rec.URL] = rec
	}
	if !byKey[pub].Enabled || !byKey[pub].Discovered {
		t.Fatalf("expected public discovered row auto-enabled: %+v", byKey[pub])
	}
	if byKey[loopback].Enabled {
		t.Fatalf("expected loopback row never auto-enabled: %+v", byKey[loopback])
	}
	if byKey[loopback].HostScope != TrackerHostScopeLoopback || !byKey[loopback].Local {
		t.Fatalf("expected loopback scope/local flags: %+v", byKey[loopback])
	}
	if byKey["private"].Enabled {
		t.Fatalf("expected private row never auto-enabled: %+v", byKey["private"])
	}
	if counts.Enabled != 1 || counts.Local != 1 || counts.Private != 1 {
		t.Fatalf("unexpected auto-enable counts: %+v", counts)
	}

	// Enabling local/private/disabled rows through SetEnabled is rejected.
	wantTrackerCode(t, setEnabledErr(store, byKey[loopback].ID, true), TrackerCodeLocalForbidden)
	wantTrackerCode(t, setEnabledErr(store, byKey["private"].ID, true), TrackerCodePrivate)
	_, _, missingErr := store.SetEnabled(ctx, "missing-id", true)
	wantTrackerCode(t, missingErr, TrackerCodeNotFound)
}

func setEnabledErr(store *TrackerStore, id string, enabled bool) error {
	_, _, err := store.SetEnabled(context.Background(), id, enabled)
	return err
}

func TestTrackerStorePrivateNoRawURLLeak(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	privateURL := "https://user:SUPERSECRET@tracker.invalid/announce/0123456789abcdef0123456789abcdef?passkey=SUPERSECRET2"
	infoHash := strings.Repeat("d", 40)
	obs := mustObserveTrackers(t, store, []TrackerSighting{{URL: privateURL, Origin: TrackerOriginInspect, InfoHash: infoHash}}, false)
	if obs.Added != 1 || obs.PrivateAdded != 1 {
		t.Fatalf("unexpected private observation result: %+v", obs)
	}

	records, _, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list private rows: %v", err)
	}
	if len(records) != 1 || !records[0].Private {
		t.Fatalf("expected one private row, got %+v", records)
	}
	encoded, err := json.Marshal(records)
	if err != nil {
		t.Fatalf("marshal private records: %v", err)
	}
	for _, forbidden := range []string{"SUPERSECRET", "passkey", "user:", "/announce", "0123456789abcdef"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("private record JSON leaked %q: %s", forbidden, string(encoded))
		}
	}

	var leaked int
	if err := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM trackers
		WHERE url LIKE '%SUPERSECRET%'
		   OR display_url LIKE '%SUPERSECRET%'
		   OR host LIKE '%SUPERSECRET%'
		   OR bound_infohash LIKE '%SUPERSECRET%'
	`).Scan(&leaked); err != nil {
		t.Fatalf("scan for leaked secret: %v", err)
	}
	if leaked != 0 {
		t.Fatalf("database retained %d rows with credential material", leaked)
	}

	// Private rows are removable but never toggled or copied.
	wantTrackerCode(t, setEnabledErr(store, records[0].ID, false), TrackerCodePrivate)
	if err := store.Remove(ctx, records[0].ID); err != nil {
		t.Fatalf("remove private row: %v", err)
	}
}

func TestTrackerStoreEnabledCap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	ids := make([]string, 0, TrackerMaxEnabled)
	for i := 0; i < TrackerMaxEnabled; i++ {
		res := mustAddTracker(t, store, fmt.Sprintf("https://cap%02d.tracker.invalid/announce", i), true)
		if !res.Tracker.Enabled || res.CapReached {
			t.Fatalf("unexpected add at position %d: %+v", i, res)
		}
		ids = append(ids, res.Tracker.ID)
	}
	over := mustAddTracker(t, store, "https://cap-over.tracker.invalid/announce", true)
	if !over.CapReached {
		t.Fatal("expected cap_reached on the 33rd enabled add")
	}
	if over.Tracker.Enabled {
		t.Fatal("expected 33rd enabled add stored disabled")
	}
	if over.Counts.Enabled != TrackerMaxEnabled || over.Counts.Total != TrackerMaxEnabled+1 {
		t.Fatalf("unexpected counts at enabled cap: %+v", over.Counts)
	}

	now = trackerTestTime(1)
	wantTrackerCode(t, setEnabledErr(store, over.Tracker.ID, true), TrackerCodeEnabledLimit)

	if _, _, err := store.SetEnabled(ctx, ids[0], false); err != nil {
		t.Fatalf("disable enabled tracker: %v", err)
	}
	if _, _, err := store.SetEnabled(ctx, over.Tracker.ID, true); err != nil {
		t.Fatalf("enable after freeing capacity: %v", err)
	}
	if _, _, err := store.SetEnabled(ctx, over.Tracker.ID, true); err != nil {
		t.Fatalf("idempotent enable: %v", err)
	}
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts after cap recovery: %v", err)
	}
	if counts.Enabled != TrackerMaxEnabled {
		t.Fatalf("expected enabled count %d, got %d", TrackerMaxEnabled, counts.Enabled)
	}
}

func TestTrackerStoreRecordCapAndEviction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	sightings := make([]TrackerSighting, 0, TrackerMaxRecords)
	for i := 0; i < TrackerMaxRecords; i++ {
		sightings = append(sightings, TrackerSighting{
			URL:    fmt.Sprintf("https://evict%03d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		})
	}
	obs := mustObserveTrackers(t, store, sightings, false)
	if obs.Added != TrackerMaxRecords {
		t.Fatalf("expected %d observed rows, got %+v", TrackerMaxRecords, obs)
	}
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts at record cap: %v", err)
	}
	if counts.Total != TrackerMaxRecords {
		t.Fatalf("expected record cap %d, got %d", TrackerMaxRecords, counts.Total)
	}

	added := mustAddTracker(t, store, "https://manual-evicts.tracker.invalid/announce", false)
	if !added.Created {
		t.Fatal("expected manual add to succeed by evicting a discovered disabled row")
	}
	counts = added.Counts
	if counts.Total != TrackerMaxRecords {
		t.Fatalf("expected total to stay at cap, got %d", counts.Total)
	}
	var observedLeft int
	if err := storeCountQuery(t, store, `SELECT COUNT(1) FROM trackers WHERE origin = 'magnet'`, &observedLeft); err != nil {
		t.Fatalf("count observed rows: %v", err)
	}
	if observedLeft != TrackerMaxRecords-1 {
		t.Fatalf("expected one discovered row evicted, %d observed rows remain", observedLeft)
	}

	// A database full of reviewed/manual rows cannot evict; adds and imports report
	// the cap instead of silently discarding user data.
	_, fullStore := newTrackerTestStore(t)
	fullStore.WithClock(func() time.Time { return now })
	for i := 0; i < TrackerMaxRecords; i++ {
		mustAddTracker(t, fullStore, fmt.Sprintf("https://full%03d.tracker.invalid/announce", i), false)
	}
	_, err = fullStore.AddManual(ctx, "https://over-cap.tracker.invalid/announce", false)
	wantTrackerCode(t, err, TrackerCodeLimit)
	obs = mustObserveTrackers(t, fullStore, []TrackerSighting{{
		URL:    "https://observed-over-cap.tracker.invalid/announce",
		Origin: TrackerOriginMagnet,
	}}, false)
	if obs.Added != 0 || obs.Skipped != 1 {
		t.Fatalf("expected observation at full reviewed cap to be skipped, got %+v", obs)
	}
	imp := mustImportTrackers(t, fullStore, []string{
		"https://import-over-cap-1.tracker.invalid/announce",
		"https://import-over-cap-2.tracker.invalid/announce",
	}, false)
	if imp.Imported != 0 || imp.RecordCapReached != 2 {
		t.Fatalf("expected import at full reviewed cap to report record cap, got %+v", imp)
	}
}

func TestTrackerStoreObservationFlood(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	manual := mustAddTracker(t, store, "https://flood-manual.tracker.invalid/announce", false)
	flood := make([]TrackerSighting, 0, 100)
	for i := 0; i < 100; i++ {
		flood = append(flood, TrackerSighting{
			URL:    fmt.Sprintf("https://flood%03d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		})
	}
	obs := mustObserveTrackers(t, store, flood, false)
	if obs.Added != 100 {
		t.Fatalf("expected 100 added flood rows, got %+v", obs)
	}

	// Fill the store to the cap with discovered rows; the manual row must survive
	// every eviction pass.
	for i := 100; i < TrackerMaxRecords; i++ {
		mustObserveTrackers(t, store, []TrackerSighting{{
			URL:    fmt.Sprintf("https://flood%03d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		}}, false)
	}
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts after flood fill: %v", err)
	}
	if counts.Total != TrackerMaxRecords {
		t.Fatalf("expected bounded store at %d, got %d", TrackerMaxRecords, counts.Total)
	}
	over := make([]TrackerSighting, 0, 20)
	for i := 0; i < 20; i++ {
		over = append(over, TrackerSighting{
			URL:    fmt.Sprintf("https://overflow%03d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		})
	}
	obs = mustObserveTrackers(t, store, over, false)
	counts, err = store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts after flood overflow: %v", err)
	}
	if counts.Total != TrackerMaxRecords {
		t.Fatalf("expected store to remain bounded, got %d", counts.Total)
	}
	if _, err := store.Get(ctx, manual.Tracker.ID); err != nil {
		t.Fatalf("manual row was evicted by flood: %v", err)
	}
}

func TestTrackerStoreScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(10)
	store.WithClock(func() time.Time { return now })

	p1 := "https://scan1.tracker.invalid/announce"
	p2 := "https://scan2.tracker.invalid/announce"
	p3 := "https://scan3.tracker.invalid/announce"
	p4 := "https://scan4.tracker.invalid/announce"
	privateURL := "https://tracker.invalid/announce?passkey=SUPERSECRET"
	infoHash := strings.Repeat("e", 40)
	loopback := "http://127.0.0.1:6969/announce"

	now = trackerTestTime(100)
	mustObserveTrackers(t, store, []TrackerSighting{
		{URL: p1, Origin: TrackerOriginMagnet},
		{URL: p2, Origin: TrackerOriginMagnet},
		{URL: privateURL, Origin: TrackerOriginInspect, InfoHash: infoHash},
		{URL: loopback, Origin: TrackerOriginMetainfo},
	}, false)
	now = trackerTestTime(101)
	mustObserveTrackers(t, store, []TrackerSighting{{URL: p3, Origin: TrackerOriginMagnet}}, false)
	now = trackerTestTime(102)
	mustObserveTrackers(t, store, []TrackerSighting{{URL: p1, Origin: TrackerOriginMagnet}}, false)
	now = trackerTestTime(103)
	rows, _, err := store.List(ctx, false)
	if err != nil {
		t.Fatalf("list scan rows: %v", err)
	}
	p1ID := ""
	for _, rec := range rows {
		if rec.URL == p1 {
			p1ID = rec.ID
		}
	}
	if p1ID == "" {
		t.Fatal("expected p1 row")
	}
	if _, _, err := store.SetEnabled(ctx, p1ID, true); err != nil {
		t.Fatalf("enable scan row: %v", err)
	}
	now = trackerTestTime(104)
	mustObserveTrackers(t, store, []TrackerSighting{{URL: p4, Origin: TrackerOriginMagnet}}, true)

	now = trackerTestTime(110)
	first, err := store.Scan(ctx)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if first.LastScanAtUnix != 0 || first.ScannedAtUnix != trackerTestTime(110).Unix() {
		t.Fatalf("unexpected first scan timestamps: %+v", first)
	}
	if first.Found != 2 || first.New != 2 {
		t.Fatalf("expected found/new 2, got %+v", first)
	}
	if first.AlreadyEnabled != 1 {
		t.Fatalf("expected one discovered enabled row, got %+v", first)
	}
	if first.Private != 1 || first.Local != 1 || first.Total != 6 {
		t.Fatalf("unexpected scan totals: %+v", first)
	}

	now = trackerTestTime(120)
	second, err := store.Scan(ctx)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if second.LastScanAtUnix != trackerTestTime(110).Unix() || second.ScannedAtUnix != trackerTestTime(120).Unix() {
		t.Fatalf("unexpected second scan timestamps: %+v", second)
	}
	if second.Found != 2 || second.New != 0 {
		t.Fatalf("expected second scan new=0 found=2, got %+v", second)
	}

	now = trackerTestTime(121)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL:    "https://scan5.tracker.invalid/announce",
		Origin: TrackerOriginMagnet,
	}}, false)
	now = trackerTestTime(130)
	third, err := store.Scan(ctx)
	if err != nil {
		t.Fatalf("third scan: %v", err)
	}
	if third.LastScanAtUnix != trackerTestTime(120).Unix() || third.New != 1 || third.Found != 3 {
		t.Fatalf("unexpected third scan: %+v", third)
	}
}

func TestTrackerStoreEnableAllOpenDiscovered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	mustObserveTrackers(t, store, []TrackerSighting{
		{URL: "https://all1.tracker.invalid/announce", Origin: TrackerOriginMagnet},
		{URL: "https://all2.tracker.invalid/announce", Origin: TrackerOriginMagnet},
		{URL: "https://all3.tracker.invalid/announce", Origin: TrackerOriginMagnet},
		{URL: "http://127.0.0.1:6969/announce", Origin: TrackerOriginMagnet},
		{URL: "https://tracker.invalid/announce?passkey=SUPERSECRET", Origin: TrackerOriginInspect, InfoHash: strings.Repeat("f", 40)},
	}, false)
	now = trackerTestTime(1)
	mustObserveTrackers(t, store, []TrackerSighting{
		{URL: "https://all4.tracker.invalid/announce", Origin: TrackerOriginMagnet},
	}, true)
	mustAddTracker(t, store, "https://all-manual-disabled.tracker.invalid/announce", false)

	res, err := store.EnableAllOpenDiscovered(ctx, 0)
	if err != nil {
		t.Fatalf("enable all open discovered: %v", err)
	}
	if res.Enabled != 3 || res.AlreadyEnabled != 1 || res.LocalSkipped != 1 || res.CapReached {
		t.Fatalf("unexpected enable-all result: %+v", res)
	}
	if res.Counts.Enabled != 4 || res.Counts.DiscoveredOpenDisabled != 0 || res.Counts.DiscoveredOpenEnabled != 1 {
		t.Fatalf("unexpected enable-all counts: %+v", res.Counts)
	}

	// Reviewed rows are never re-enabled by observation.
	now = trackerTestTime(2)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL:    "https://all-manual-disabled.tracker.invalid/announce",
		Origin: TrackerOriginMagnet,
	}}, true)
	manualRecord, err := store.Get(ctx, TrackerURLHash("https://all-manual-disabled.tracker.invalid/announce"))
	if err != nil {
		t.Fatalf("get reviewed manual row: %v", err)
	}
	if manualRecord.Enabled || manualRecord.Discovered {
		t.Fatalf("reviewed manual row mutated by observation: %+v", manualRecord)
	}

	repeat, err := store.EnableAllOpenDiscovered(ctx, 0)
	if err != nil {
		t.Fatalf("repeat enable all: %v", err)
	}
	if repeat.Enabled != 0 || repeat.AlreadyEnabled != 1 || repeat.LocalSkipped != 1 {
		t.Fatalf("unexpected repeat enable-all result: %+v", repeat)
	}

	// limit bounds a single pass.
	_, limitedStore := newTrackerTestStore(t)
	limitedStore.WithClock(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		mustObserveTrackers(t, limitedStore, []TrackerSighting{{
			URL:    fmt.Sprintf("https://limited%d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		}}, false)
	}
	limited, err := limitedStore.EnableAllOpenDiscovered(ctx, 2)
	if err != nil {
		t.Fatalf("limited enable all: %v", err)
	}
	if limited.Enabled != 2 || limited.CapReached {
		t.Fatalf("unexpected limited enable-all result: %+v", limited)
	}

	// Capacity exhaustion reports cap_reached and never exceeds 32.
	_, cappedStore := newTrackerTestStore(t)
	cappedStore.WithClock(func() time.Time { return now })
	for i := 0; i < TrackerMaxEnabled; i++ {
		mustAddTracker(t, cappedStore, fmt.Sprintf("https://capped%02d.tracker.invalid/announce", i), true)
	}
	for i := 0; i < 3; i++ {
		mustObserveTrackers(t, cappedStore, []TrackerSighting{{
			URL:    fmt.Sprintf("https://capped-pending%d.tracker.invalid/announce", i),
			Origin: TrackerOriginMagnet,
		}}, false)
	}
	capped, err := cappedStore.EnableAllOpenDiscovered(ctx, 0)
	if err != nil {
		t.Fatalf("capped enable all: %v", err)
	}
	if capped.Enabled != 0 || !capped.CapReached || capped.Counts.Enabled != TrackerMaxEnabled {
		t.Fatalf("unexpected capped enable-all result: %+v", capped)
	}
}

func TestTrackerStoreEnabledOpenTrackersOrdering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	now = trackerTestTime(100)
	mustAddTracker(t, store, "https://manual1.tracker.invalid/announce", true)
	now = trackerTestTime(101)
	import1 := mustImportTrackers(t, store, []string{"https://import1.tracker.invalid/announce"}, true)
	if import1.Imported != 1 {
		t.Fatalf("expected one imported row, got %+v", import1)
	}
	now = trackerTestTime(200)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "https://discovered1.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, true)
	now = trackerTestTime(201)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "https://discovered2.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, true)
	now = trackerTestTime(202)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "https://discovered-disabled.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, false)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "http://127.0.0.1:6969/announce", Origin: TrackerOriginMagnet,
	}}, true)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL:    "https://tracker.invalid/announce?passkey=SUPERSECRET",
		Origin: TrackerOriginInspect, InfoHash: strings.Repeat("1", 40),
	}}, true)
	// Duplicate manual add must not produce a second row.
	mustAddTracker(t, store, "https://manual1.tracker.invalid/announce", true)

	want := []string{
		"https://import1.tracker.invalid/announce",
		"https://manual1.tracker.invalid/announce",
		"https://discovered2.tracker.invalid/announce",
		"https://discovered1.tracker.invalid/announce",
	}
	got, err := store.EnabledOpenTrackers(ctx, 0)
	if err != nil {
		t.Fatalf("enabled open trackers: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected enabled open ordering: got %v want %v", got, want)
	}

	limited, err := store.EnabledOpenTrackers(ctx, 2)
	if err != nil {
		t.Fatalf("limited enabled open trackers: %v", err)
	}
	if !slices.Equal(limited, want[:2]) {
		t.Fatalf("unexpected limited enabled open trackers: %v", limited)
	}
	overLimit, err := store.EnabledOpenTrackers(ctx, 1000)
	if err != nil {
		t.Fatalf("over-limit enabled open trackers: %v", err)
	}
	if len(overLimit) != len(want) {
		t.Fatalf("expected limit capped to available rows, got %v", overLimit)
	}
	for _, raw := range overLimit {
		if strings.Contains(raw, "127.0.0.1") || strings.Contains(raw, "passkey") {
			t.Fatalf("enabled open trackers leaked non-public row: %q", raw)
		}
	}
}

func TestTrackerStoreListAtomicUnderConcurrentObservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	store.WithClock(func() time.Time { return trackerTestTime(0) })

	const observations = 40
	done := make(chan error, 1)
	go func() {
		for i := 0; i < observations; i++ {
			_, err := store.ObserveTrackers(ctx, []TrackerSighting{{
				URL:    fmt.Sprintf("https://race%03d.tracker.invalid/announce", i),
				Origin: TrackerOriginMagnet,
			}}, false)
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	checkList := func() {
		rows, counts, err := store.List(ctx, true)
		if err != nil {
			t.Fatalf("list during concurrent observation: %v", err)
		}
		if counts.Total != len(rows) {
			t.Fatalf("list counts disagree with rows: total=%d rows=%d", counts.Total, len(rows))
		}
		if enabled := countRecords(rows, func(r TrackerRecord) bool { return r.Enabled }); enabled != counts.Enabled {
			t.Fatalf("enabled count mismatch: %d != %d", enabled, counts.Enabled)
		}
		if private := countRecords(rows, func(r TrackerRecord) bool { return r.Private }); private != counts.Private {
			t.Fatalf("private count mismatch: %d != %d", private, counts.Private)
		}
		discoveredOpen := countRecords(rows, func(r TrackerRecord) bool {
			return r.Discovered && !r.Private && r.HostScope == TrackerHostScopePublic
		})
		if discoveredOpen != counts.DiscoveredOpen {
			t.Fatalf("discovered_open count mismatch: %d != %d", discoveredOpen, counts.DiscoveredOpen)
		}
	}

	// Guarantee at least one list read happens while observation is in flight.
	checkList()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("concurrent observation failed: %v", err)
			}
			rows, counts, listErr := store.List(ctx, true)
			if listErr != nil {
				t.Fatalf("final list: %v", listErr)
			}
			if counts.Total != len(rows) {
				t.Fatalf("final list counts disagree: total=%d rows=%d", counts.Total, len(rows))
			}
			return
		default:
		}
		checkList()
	}
}

func countRecords(records []TrackerRecord, match func(TrackerRecord) bool) int {
	count := 0
	for _, rec := range records {
		if match(rec) {
			count++
		}
	}
	return count
}

func TestTrackerStoreConcurrentObservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	store.WithClock(func() time.Time { return trackerTestTime(0) })

	const workers = 8
	const urlsPerWorker = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sightings := make([]TrackerSighting, 0, urlsPerWorker)
			for i := 0; i < urlsPerWorker; i++ {
				sightings = append(sightings, TrackerSighting{
					URL:    fmt.Sprintf("https://conc%02d.tracker.invalid/announce", i),
					Origin: TrackerOriginMagnet,
				})
			}
			if _, err := store.ObserveTrackers(ctx, sightings, false); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent observation: %v", err)
	}

	rows, counts, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list after concurrent observation: %v", err)
	}
	if len(rows) != urlsPerWorker || counts.Total != urlsPerWorker {
		t.Fatalf("expected %d identities, got rows=%d total=%d", urlsPerWorker, len(rows), counts.Total)
	}
	for _, rec := range rows {
		if rec.SeenCount != workers {
			t.Fatalf("expected seen_count %d for %q, got %d", workers, rec.DisplayURL, rec.SeenCount)
		}
	}
}

func TestTrackerStoreCounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	mustAddTracker(t, store, "https://counts-manual-enabled.tracker.invalid/announce", true)
	mustAddTracker(t, store, "https://counts-manual-disabled.tracker.invalid/announce", false)
	mustImportTrackers(t, store, []string{"https://counts-import-enabled.tracker.invalid/announce"}, true)
	mustObserveTrackers(t, store, []TrackerSighting{
		{URL: "https://counts-open-discovered.tracker.invalid/announce", Origin: TrackerOriginMagnet},
		{URL: "https://tracker.invalid/announce?passkey=SUPERSECRET", Origin: TrackerOriginInspect, InfoHash: strings.Repeat("2", 40)},
		{URL: "http://127.0.0.1:6969/announce", Origin: TrackerOriginMetainfo},
	}, false)
	mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "https://counts-open-auto.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, true)

	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	want := TrackerCounts{
		Total:                  7,
		Enabled:                3,
		Private:                1,
		Local:                  1,
		Discovered:             4,
		DiscoveredOpen:         2,
		DiscoveredOpenEnabled:  1,
		DiscoveredOpenDisabled: 1,
		MaxRecords:             TrackerMaxRecords,
		MaxEnabled:             TrackerMaxEnabled,
	}
	if counts != want {
		t.Fatalf("unexpected counts: got %+v want %+v", counts, want)
	}
}

func TestTrackerParseTrackerImport(t *testing.T) {
	t.Parallel()
	infoHash := strings.Repeat("a", 40)
	overlong := "http://tracker.invalid/" + strings.Repeat("z", TrackerMaxURLBytes+8)
	text := strings.Join([]string{
		"https://Tracker.Invalid/announce?b=2&a=1",
		"https://t2.tracker.invalid/announce",
		"https://t2.tracker.invalid/announce",
		"https://tracker.invalid/announce?passkey=SUPERSECRET",
		"http://127.0.0.1:6969/announce",
		"http://192.168.0.10/announce",
		"not a tracker url",
		"ws://tracker.invalid/announce",
		overlong,
		"https://magnet-target.tracker.invalid/announce,udp://udp-target.tracker.invalid:6969/announce",
		fmt.Sprintf("magnet:?xt=urn:btih:%s&tr=%s&tr=%s", infoHash,
			"https%3A%2F%2Fmagnet1.tracker.invalid%2Fannounce",
			"udp%3A%2F%2Fmagnet2.tracker.invalid%3A6969%2Fannounce"),
		"magnet:?xt=urn:btih:" + infoHash,
	}, "\n")

	urls, invalid, private, local := ParseTrackerImport(text)
	want := []string{
		"https://tracker.invalid/announce?b=2&a=1",
		"https://t2.tracker.invalid/announce",
		"https://magnet-target.tracker.invalid/announce",
		"udp://udp-target.tracker.invalid:6969/announce",
		"https://magnet1.tracker.invalid/announce",
		"udp://magnet2.tracker.invalid:6969/announce",
	}
	if !slices.Equal(urls, want) {
		t.Fatalf("unexpected parsed urls: got %v want %v", urls, want)
	}
	if invalid != 4 {
		t.Fatalf("expected 4 invalid inputs, got %d", invalid)
	}
	if private != 1 {
		t.Fatalf("expected 1 private input, got %d", private)
	}
	if local != 2 {
		t.Fatalf("expected 2 local inputs, got %d", local)
	}
	joined := strings.Join(urls, "\n")
	for _, forbidden := range []string{"SUPERSECRET", "127.0.0.1", "192.168.0.10", "passkey"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("parsed urls leaked %q: %s", forbidden, joined)
		}
	}

	if urls, invalid, private, local := ParseTrackerImport("   \n  "); len(urls) != 0 || invalid != 0 || private != 0 || local != 0 {
		t.Fatalf("expected empty import to parse nothing, got urls=%v invalid=%d private=%d local=%d", urls, invalid, private, local)
	}

	// Input cap: only the first 32 unique public URLs are parsed.
	var builder strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&builder, "https://cap%02d.tracker.invalid/announce\n", i)
	}
	cappedURLs, cappedInvalid, cappedPrivate, cappedLocal := ParseTrackerImport(builder.String())
	if len(cappedURLs) != TrackerMaxImportURLs || cappedInvalid != 0 || cappedPrivate != 0 || cappedLocal != 0 {
		t.Fatalf("expected import parse cap %d, got urls=%d invalid=%d private=%d local=%d",
			TrackerMaxImportURLs, len(cappedURLs), cappedInvalid, cappedPrivate, cappedLocal)
	}
}

func TestTrackerStoreImport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	dup := mustAddTracker(t, store, "https://import-dup.tracker.invalid/announce", false)
	res := mustImportTrackers(t, store, []string{
		"https://import-new.tracker.invalid/announce",
		"https://import-dup.tracker.invalid/announce",
		"https://import-new.tracker.invalid/announce",
		"https://tracker.invalid/announce?passkey=SUPERSECRET",
		"http://127.0.0.1:6969/announce",
		"not a url",
		"   ",
	}, true)
	if res.Imported != 1 {
		t.Fatalf("expected one imported row, got %+v", res)
	}
	if res.Duplicates != 2 {
		t.Fatalf("expected two duplicates, got %+v", res)
	}
	if res.PrivateSkipped != 1 || res.LocalSkipped != 1 || res.InvalidSkipped != 1 {
		t.Fatalf("unexpected import skip counts: %+v", res)
	}
	if res.DisabledByCap != 0 || res.RecordCapReached != 0 {
		t.Fatalf("unexpected import cap counts: %+v", res)
	}
	dupAfter, err := store.Get(ctx, dup.Tracker.ID)
	if err != nil {
		t.Fatalf("get duplicate row: %v", err)
	}
	if dupAfter.Enabled || dupAfter.Origin != TrackerOriginManual {
		t.Fatalf("import modified existing user state: %+v", dupAfter)
	}
	if res.Counts.Total != 2 || res.Counts.Enabled != 1 {
		t.Fatalf("unexpected import counts: %+v", res.Counts)
	}
	importedRow, err := store.Get(ctx, TrackerURLHash("https://import-new.tracker.invalid/announce"))
	if err != nil {
		t.Fatalf("get imported row: %v", err)
	}
	if importedRow.Origin != TrackerOriginImport || importedRow.Discovered || !importedRow.Enabled {
		t.Fatalf("unexpected imported row: %+v", importedRow)
	}

	// Enabled cap during import stores additional rows disabled and counts them.
	_, cappedStore := newTrackerTestStore(t)
	cappedStore.WithClock(func() time.Time { return now })
	for i := 0; i < TrackerMaxEnabled; i++ {
		mustAddTracker(t, cappedStore, fmt.Sprintf("https://import-cap%02d.tracker.invalid/announce", i), true)
	}
	capped := mustImportTrackers(t, cappedStore, []string{
		"https://import-cap-over.tracker.invalid/announce",
	}, true)
	if capped.Imported != 1 || capped.DisabledByCap != 1 {
		t.Fatalf("unexpected capped import result: %+v", capped)
	}
	overRow, err := cappedStore.Get(ctx, TrackerURLHash("https://import-cap-over.tracker.invalid/announce"))
	if err != nil {
		t.Fatalf("get capped import row: %v", err)
	}
	if overRow.Enabled {
		t.Fatalf("expected import-capped row stored disabled: %+v", overRow)
	}
}

func TestTrackerStoreClockDeterminism(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(500)
	store.WithClock(func() time.Time { return now })

	res := mustAddTracker(t, store, "https://clock.tracker.invalid/announce", false)
	if res.Tracker.FirstSeenAtUnix != trackerTestTime(500).Unix() || res.Tracker.LastSeenAtUnix != trackerTestTime(500).Unix() {
		t.Fatalf("unexpected manual timestamps: %+v", res.Tracker)
	}

	now = trackerTestTime(600)
	obs := mustObserveTrackers(t, store, []TrackerSighting{{
		URL: "https://clock-observed.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, false)
	if obs.Added != 1 {
		t.Fatalf("unexpected clock observation result: %+v", obs)
	}
	observed, err := store.Get(ctx, TrackerURLHash("https://clock-observed.tracker.invalid/announce"))
	if err != nil {
		t.Fatalf("get clock observed row: %v", err)
	}
	if observed.FirstSeenAtUnix != trackerTestTime(600).Unix() || observed.LastSeenAtUnix != trackerTestTime(600).Unix() {
		t.Fatalf("unexpected observed timestamps: %+v", observed)
	}

	now = trackerTestTime(700)
	if _, err := store.ObserveTrackers(ctx, []TrackerSighting{{
		URL: "https://clock-observed.tracker.invalid/announce", Origin: TrackerOriginMagnet,
	}}, false); err != nil {
		t.Fatalf("repeat clock observation: %v", err)
	}
	observed, err = store.Get(ctx, TrackerURLHash("https://clock-observed.tracker.invalid/announce"))
	if err != nil {
		t.Fatalf("get repeated clock row: %v", err)
	}
	if observed.FirstSeenAtUnix != trackerTestTime(600).Unix() || observed.LastSeenAtUnix != trackerTestTime(700).Unix() {
		t.Fatalf("unexpected repeated timestamps: %+v", observed)
	}

	now = trackerTestTime(800)
	if _, err := store.Scan(ctx); err != nil {
		t.Fatalf("clock scan: %v", err)
	}
	var lastScan int64
	if err := dbScanState(t, store, &lastScan); err != nil {
		t.Fatalf("read clock scan state: %v", err)
	}
	if lastScan != trackerTestTime(800).Unix() {
		t.Fatalf("expected scan timestamp 800, got %d", lastScan)
	}
}

func dbScanState(t *testing.T, store *TrackerStore, lastScan *int64) error {
	t.Helper()
	return store.db.SQL().QueryRow(`SELECT last_scan_at_unix FROM tracker_scan_state WHERE id = 1`).Scan(lastScan)
}

func storeCountQuery(t *testing.T, store *TrackerStore, query string, dest *int) error {
	t.Helper()
	return store.db.SQL().QueryRow(query).Scan(dest)
}

func TestTrackerStoreLocalRowsNeverEnabledOrReturned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)
	now := trackerTestTime(0)
	store.WithClock(func() time.Time { return now })

	localURLs := []string{
		"http://127.0.0.1:6969/announce",
		"http://10.1.2.3:6969/announce",
		"http://169.254.1.1:6969/announce",
		"http://[fe80::1]:6969/announce",
		"http://[fd00::2]:6969/announce",
		"http://2130706433/announce",
		"http://0x7f000001/announce",
	}
	for i, raw := range localURLs {
		obs := mustObserveTrackers(t, store, []TrackerSighting{{
			URL: raw, Origin: TrackerOriginMagnet,
		}}, true)
		if obs.Added != 1 || obs.DisabledByCap != 0 {
			t.Fatalf("unexpected local observation %d result: %+v", i, obs)
		}
	}
	rows, counts, err := store.List(ctx, true)
	if err != nil {
		t.Fatalf("list local rows: %v", err)
	}
	if len(rows) != len(localURLs) || counts.Local != len(localURLs) {
		t.Fatalf("unexpected local row counts: rows=%d counts=%+v", len(rows), counts)
	}
	for _, rec := range rows {
		if rec.Enabled {
			t.Fatalf("local row was enabled: %+v", rec)
		}
		if rec.HostScope == TrackerHostScopePublic || !rec.Local {
			t.Fatalf("expected non-public scope and local flag: %+v", rec)
		}
	}
	enabled, err := store.EnabledOpenTrackers(ctx, 0)
	if err != nil {
		t.Fatalf("enabled open after local observation: %v", err)
	}
	if len(enabled) != 0 {
		t.Fatalf("expected no enabled open trackers, got %v", enabled)
	}
	// Toggle and bulk-enable are rejected/skipped for local rows.
	for _, rec := range rows {
		wantTrackerCode(t, setEnabledErr(store, rec.ID, true), TrackerCodeLocalForbidden)
		wantTrackerCode(t, setEnabledErr(store, rec.ID, false), TrackerCodeLocalForbidden)
	}
	bulk, err := store.EnableAllOpenDiscovered(ctx, 0)
	if err != nil {
		t.Fatalf("enable all on local rows: %v", err)
	}
	if bulk.Enabled != 0 || bulk.LocalSkipped != len(localURLs) {
		t.Fatalf("expected enable-all to skip local rows, got %+v", bulk)
	}
}

func TestTrackerStoreErrorsDoNotLeakInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, store := newTrackerTestStore(t)

	cases := []struct {
		name string
		raw  string
		code string
	}{
		{name: "unsupported scheme", raw: "ws://tracker.invalid/SUPERSECRETPASSKEY", code: TrackerCodeSchemeUnsupported},
		{name: "private add", raw: "https://tracker.invalid/announce?passkey=SUPERSECRETPASSKEY", code: TrackerCodePrivateForbidden},
		{name: "local add", raw: "http://127.0.0.1:6969/SUPERSECRETPASSKEY", code: TrackerCodeLocalForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.AddManual(ctx, tc.raw, true)
			wantTrackerCode(t, err, tc.code)
			if strings.Contains(err.Error(), "SUPERSECRET") ||
				strings.Contains(err.Error(), "127.0.0.1") ||
				strings.Contains(err.Error(), "/announce") ||
				strings.Contains(err.Error(), "passkey") {
				t.Fatalf("error leaked URL material: %v", err)
			}
		})
	}
	_, err := store.AddManual(ctx, "", true)
	wantTrackerCode(t, err, TrackerCodeURLEmpty)
	if TrackerErrorCode(fmt.Errorf("plain")) != "" {
		t.Fatal("expected empty tracker error code for non-tracker errors")
	}
}
