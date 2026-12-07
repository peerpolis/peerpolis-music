package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func openSearchHistoryTestStore(t *testing.T) *SearchHistoryStore {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "search_history.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewSearchHistoryStore(db)
}

func TestSearchHistoryMigration015Applies(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	var applied int
	if err := store.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '015_search_history.sql'`).Scan(&applied); err != nil {
		t.Fatalf("query migration: %v", err)
	}
	if applied != 1 {
		t.Fatalf("expected migration 015 applied once, got %d", applied)
	}

	rows, err := store.db.SQL().QueryContext(ctx, `PRAGMA table_info(search_history)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		cols[name] = true
	}
	for _, want := range []string{"query_key", "query_text", "recency_seq"} {
		if !cols[want] {
			t.Fatalf("search_history missing column %q (got %v)", want, cols)
		}
	}
}

func TestNormalizeSearchHistoryQuery(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", SearchHistoryMaxQueryRunes)
	tests := []struct {
		name        string
		raw         string
		wantDisplay string
		wantKey     string
		wantStatus  SearchHistoryStatus
	}{
		{name: "trim collapse", raw: "  Miles   Davis ", wantDisplay: "Miles Davis", wantKey: "miles davis", wantStatus: SearchHistoryOK},
		{name: "case and diacritics folded", raw: "BJÖRK", wantDisplay: "BJÖRK", wantKey: "bjork", wantStatus: SearchHistoryOK},
		{name: "diacritic variant same key", raw: "björk", wantDisplay: "björk", wantKey: "bjork", wantStatus: SearchHistoryOK},
		{name: "symbol one char", raw: "@", wantDisplay: "@", wantKey: "@", wantStatus: SearchHistoryOK},
		{name: "letter one char", raw: "a", wantDisplay: "a", wantKey: "a", wantStatus: SearchHistoryOK},
		{name: "punctuation preserved", raw: "AC/DC", wantDisplay: "AC/DC", wantKey: "ac/dc", wantStatus: SearchHistoryOK},
		{name: "quoted phrase preserved", raw: `"dark side"`, wantDisplay: `"dark side"`, wantKey: `"dark side"`, wantStatus: SearchHistoryOK},
		{name: "full width folded in key", raw: "ＡＢＣ", wantDisplay: "ＡＢＣ", wantKey: "abc", wantStatus: SearchHistoryOK},
		{name: "control chars dropped", raw: "a\u0000b", wantDisplay: "ab", wantKey: "ab", wantStatus: SearchHistoryOK},
		{name: "empty", raw: "   ", wantStatus: SearchHistoryEmpty},
		{name: "whitespace only", raw: "\t\n", wantStatus: SearchHistoryEmpty},
		{name: "too long", raw: strings.Repeat("y", SearchHistoryMaxQueryRunes+1), wantStatus: SearchHistoryTooLong},
		{name: "max length ok", raw: long, wantDisplay: long, wantKey: long, wantStatus: SearchHistoryOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key, display, status := NormalizeSearchHistoryQuery(tc.raw)
			if status != tc.wantStatus {
				t.Fatalf("status = %v, want %v", status, tc.wantStatus)
			}
			if tc.wantStatus != SearchHistoryOK {
				return
			}
			if display != tc.wantDisplay {
				t.Fatalf("display = %q, want %q", display, tc.wantDisplay)
			}
			if key != tc.wantKey {
				t.Fatalf("key = %q, want %q", key, tc.wantKey)
			}
		})
	}
}

func TestSearchHistoryRecordDedupesNormalizedVariants(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	first, err := store.Record(ctx, "  Miles   Davis ", 0)
	if err != nil || !first.Recorded {
		t.Fatalf("first record: %+v err=%v", first, err)
	}
	if first.Entry.Query != "Miles Davis" {
		t.Fatalf("display = %q", first.Entry.Query)
	}
	second, err := store.Record(ctx, "miles davis", 0)
	if err != nil || !second.Recorded {
		t.Fatalf("second record: %+v err=%v", second, err)
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one deduplicated row, got %d: %+v", len(entries), entries)
	}
	if entries[0].Query != "miles davis" {
		t.Fatalf("latest display text must win, got %q", entries[0].Query)
	}
}

func TestSearchHistoryKeepsOneCharacterAndSymbolQueries(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	for _, q := range []string{"@", "a", "1", "!!!", "AC/DC", "U2"} {
		res, err := store.Record(ctx, q, 0)
		if err != nil || !res.Recorded {
			t.Fatalf("record %q: %+v err=%v", q, res, err)
		}
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 6 {
		t.Fatalf("expected 6 rows, got %d: %+v", len(entries), entries)
	}
}

func TestSearchHistoryCapEvictsOldest(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	for i := 0; i < 25; i++ {
		res, err := store.Record(ctx, "query "+string(rune('a'+i%26))+" "+itoa(i), 0)
		if err != nil || !res.Recorded {
			t.Fatalf("record %d: %+v err=%v", i, res, err)
		}
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != SearchHistoryCap {
		t.Fatalf("expected cap %d, got %d", SearchHistoryCap, len(entries))
	}
	if !strings.HasSuffix(entries[0].Query, "24") {
		t.Fatalf("newest entry should be query 24, got %q", entries[0].Query)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Query, " 0") || strings.HasSuffix(e.Query, " 4") {
			t.Fatalf("evicted entry still present: %q", e.Query)
		}
	}

	// Re-recording an evicted query brings it back as the newest entry.
	res, err := store.Record(ctx, "query a 0", 0)
	if err != nil || !res.Recorded {
		t.Fatalf("re-record: %+v err=%v", res, err)
	}
	entries, err = store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != SearchHistoryCap || entries[0].Query != "query a 0" {
		t.Fatalf("re-recorded entry must be newest, got %+v", entries[:1])
	}
}

func TestSearchHistoryReorderOnRerecord(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()
	for _, q := range []string{"alpha", "beta", "gamma"} {
		if _, err := store.Record(ctx, q, 0); err != nil {
			t.Fatalf("record %q: %v", q, err)
		}
	}
	if _, err := store.Record(ctx, "alpha", 0); err != nil {
		t.Fatalf("re-record alpha: %v", err)
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want := []string{"alpha", "gamma", "beta"}
	if len(entries) != len(want) {
		t.Fatalf("got %d rows, want %d", len(entries), len(want))
	}
	for i := range want {
		if entries[i].Query != want[i] {
			t.Fatalf("order[%d] = %q, want %q (all=%+v)", i, entries[i].Query, want[i], entries)
		}
	}
}

func TestSearchHistoryRejectsEmptyAndTooLongOnly(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	empty, err := store.Record(ctx, "   ", 0)
	if err != nil {
		t.Fatalf("record empty: %v", err)
	}
	if empty.Recorded || empty.Reason != "empty" {
		t.Fatalf("empty query result = %+v", empty)
	}
	long, err := store.Record(ctx, strings.Repeat("z", SearchHistoryMaxQueryRunes+1), 0)
	if err != nil {
		t.Fatalf("record too long: %v", err)
	}
	if long.Recorded || long.Reason != "too_long" {
		t.Fatalf("too-long query result = %+v", long)
	}
	one, err := store.Record(ctx, "a", 0)
	if err != nil || !one.Recorded {
		t.Fatalf("one-character query must be recorded: %+v err=%v", one, err)
	}
}

func TestSearchHistoryRemoveIsIdempotent(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()
	for _, q := range []string{"alpha", "beta"} {
		if _, err := store.Record(ctx, q, 0); err != nil {
			t.Fatalf("record %q: %v", q, err)
		}
	}
	removed, err := store.Remove(ctx, "ALPHA")
	if err != nil || !removed {
		t.Fatalf("remove alpha: removed=%v err=%v", removed, err)
	}
	removed, err = store.Remove(ctx, "alpha")
	if err != nil || removed {
		t.Fatalf("second remove: removed=%v err=%v", removed, err)
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 || entries[0].Query != "beta" {
		t.Fatalf("remaining entries = %+v", entries)
	}
}

func TestSearchHistoryClearDeletesRows(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()
	for _, q := range []string{"alpha", "beta", "gamma"} {
		if _, err := store.Record(ctx, q, 0); err != nil {
			t.Fatalf("record %q: %v", q, err)
		}
	}
	cleared, err := store.Clear(ctx)
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if cleared != 3 {
		t.Fatalf("cleared = %d, want 3", cleared)
	}
	var count int
	if err := store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM search_history`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected zero stored rows after clear, got %d", count)
	}
}

func TestSearchHistoryClearGenerationDropsStaleRecords(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()
	if _, err := store.Record(ctx, "alpha", 0); err != nil {
		t.Fatalf("record: %v", err)
	}
	oldGen := store.Generation()
	if oldGen == 0 {
		t.Fatalf("store generation must start above the unknown sentinel")
	}
	if _, err := store.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	newGen := store.Generation()
	if newGen <= oldGen {
		t.Fatalf("generation did not advance: old=%d new=%d", oldGen, newGen)
	}
	stale, err := store.Record(ctx, "alpha", oldGen)
	if err != nil {
		t.Fatalf("stale record: %v", err)
	}
	if stale.Recorded || stale.Reason != "cleared" {
		t.Fatalf("stale record result = %+v", stale)
	}
	entries, err := store.List(ctx, 0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("cleared history must stay empty, entries=%+v err=%v", entries, err)
	}
	fresh, err := store.Record(ctx, "beta", newGen)
	if err != nil || !fresh.Recorded {
		t.Fatalf("fresh record must be accepted: %+v err=%v", fresh, err)
	}
}

func TestSearchHistoryRemoveGenerationDropsStaleRecord(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()
	if _, err := store.Record(ctx, "alpha", 0); err != nil {
		t.Fatalf("record: %v", err)
	}
	oldGen := store.Generation()
	if _, err := store.Remove(ctx, "alpha"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	newGen := store.Generation()
	stale, err := store.Record(ctx, "alpha", oldGen)
	if err != nil || stale.Recorded || stale.Reason != "cleared" {
		t.Fatalf("stale record after remove = %+v err=%v", stale, err)
	}
	entries, err := store.List(ctx, 0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("removed entry must not come back, entries=%+v err=%v", entries, err)
	}
	if _, err := store.Record(ctx, "beta", newGen); err != nil {
		t.Fatalf("fresh record: %v", err)
	}
}

func TestSearchHistoryConcurrentRecordKeepsCap(t *testing.T) {
	t.Parallel()
	store := openSearchHistoryTestStore(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := store.Record(ctx, "concurrent "+itoa(i), 0); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent record: %v", err)
	}
	entries, err := store.List(ctx, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != SearchHistoryCap {
		t.Fatalf("expected %d rows after concurrent writes, got %d", SearchHistoryCap, len(entries))
	}
}

func TestSearchHistoryMigrationOnExisting014Database(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "upgrade.db")

	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx,
		`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at_unix INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "015_" {
			continue
		}
		sqlBytes, readErr := migrationsFS.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			t.Fatalf("read migration %q: %v", entry.Name(), readErr)
		}
		if _, execErr := rawDB.ExecContext(ctx, string(sqlBytes)); execErr != nil {
			t.Fatalf("apply migration %q: %v", entry.Name(), execErr)
		}
		if _, recErr := rawDB.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, applied_at_unix) VALUES (?, 1700000000)`, entry.Name()); recErr != nil {
			t.Fatalf("record migration %q: %v", entry.Name(), recErr)
		}
	}
	_ = rawDB.Close()

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer db.Close()
	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '015_search_history.sql'`).Scan(&applied); err != nil {
		t.Fatalf("query 015: %v", err)
	}
	if applied != 1 {
		t.Fatalf("expected 015 applied on upgrade, got %d", applied)
	}
	store := NewSearchHistoryStore(db)
	if res, err := store.Record(ctx, "upgrade", 0); err != nil || !res.Recorded {
		t.Fatalf("record on upgraded db: %+v err=%v", res, err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
