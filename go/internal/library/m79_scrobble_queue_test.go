package library

import (
	"context"
	"path/filepath"
	"testing"
)

func newM79Store(t *testing.T) (*DB, *ScrobbleStore) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, NewScrobbleStore(db)
}

func TestM79ScrobbleQueueSchemaAndPurge(t *testing.T) {
	ctx := context.Background()
	db, store := newM79Store(t)

	// The M79 columns exist after migration 027.
	for _, column := range []string{"account_tag", "ignore_reason"} {
		var count int
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM pragma_table_info('scrobble_queue') WHERE name = ?`, column,
		).Scan(&count); err != nil {
			t.Fatalf("read table info: %v", err)
		}
		if count != 1 {
			t.Fatalf("expected column %q on scrobble_queue", column)
		}
	}

	// Enqueue rows for both providers, tag the Last.fm ones, then purge selectively.
	lfm, err := store.Enqueue(ctx, ScrobbleRecord{
		Provider:   ScrobbleProviderLastFM,
		Artist:     "Artist",
		Track:      "Track",
		ListenedAt: 1_770_000_000,
	})
	if err != nil {
		t.Fatalf("enqueue lastfm: %v", err)
	}
	if _, err := store.Enqueue(ctx, ScrobbleRecord{
		Provider:   ScrobbleProviderListenBrainz,
		Artist:     "Artist",
		Track:      "Track",
		ListenedAt: 1_770_000_001,
	}); err != nil {
		t.Fatalf("enqueue listenbrainz: %v", err)
	}
	tagged, err := store.AssignAccountTag(ctx, ScrobbleProviderLastFM, "abcd1234")
	if err != nil || tagged != 1 {
		t.Fatalf("AssignAccountTag = %d, %v", tagged, err)
	}
	due, err := store.ListDuePending(ctx, 1_770_000_010, 10)
	if err != nil {
		t.Fatalf("ListDuePending: %v", err)
	}
	if len(due) != 2 {
		t.Fatalf("expected 2 due rows, got %d", len(due))
	}
	for _, row := range due {
		if row.Provider == ScrobbleProviderLastFM && row.AccountTag != "abcd1234" {
			t.Fatalf("expected the Last.fm row to be tagged, got %+v", row)
		}
	}

	// MarkIgnored is terminal and carries a reason.
	if err := store.MarkIgnored(ctx, lfm.ID, "timestamp_too_old"); err != nil {
		t.Fatalf("MarkIgnored: %v", err)
	}
	failed, err := store.ListFailed(ctx, 10)
	if err != nil {
		t.Fatalf("ListFailed: %v", err)
	}
	if len(failed) != 1 || failed[0].IgnoreReason != "timestamp_too_old" || failed[0].Status != ScrobbleStatusFailed {
		t.Fatalf("unexpected failed rows: %+v", failed)
	}

	// Purge by provider removes only that provider's rows.
	purged, err := store.Purge(ctx, ScrobbleProviderListenBrainz, "")
	if err != nil || purged != 1 {
		t.Fatalf("Purge(lastfm) = %d, %v", purged, err)
	}
	if stats, _ := store.Stats(ctx); stats.PendingCount != 0 || stats.FailedCount != 1 {
		t.Fatalf("unexpected stats after purge: %+v", stats)
	}

	// Purge with no filters empties the queue.
	all, err := store.Purge(ctx, "", "")
	if err != nil || all != 1 {
		t.Fatalf("Purge(all) = %d, %v", all, err)
	}
	if stats, _ := store.Stats(ctx); stats.SentCount+stats.PendingCount+stats.FailedCount != 0 {
		t.Fatalf("queue must be empty, got %+v", stats)
	}

	// An unsupported filter is rejected instead of silently deleting everything.
	if _, err := store.Purge(ctx, "lastfm", "bogus"); err == nil {
		t.Fatalf("expected an error for an unknown status filter")
	}
	if _, err := store.Purge(ctx, "bogus", ""); err == nil {
		t.Fatalf("expected an error for an unknown provider filter")
	}
}

func TestM79ScrobbleQueueRerunsRenamedMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "existing.db")

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO scrobble_queue (provider, recording_mbid, artist, track, album,
		    duration_ms, listened_at, attempts, next_retry_at, last_error, status)
		 VALUES ('lastfm', '', 'A', 'T', '', 200000, 1770000000, 0, 0, '', 'pending')`,
	); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	_ = db.Close()

	// Re-opening applies nothing twice and preserves the legacy row with an empty tag.
	db2, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	store := NewScrobbleStore(db2)
	due, err := store.ListDuePending(ctx, 1_770_000_100, 10)
	if err != nil {
		t.Fatalf("ListDuePending: %v", err)
	}
	if len(due) != 1 || due[0].AccountTag != "" {
		t.Fatalf("legacy row must survive with an empty account tag, got %+v", due)
	}
	if _, err := store.AssignAccountTag(ctx, ScrobbleProviderLastFM, "deadbeef"); err != nil {
		t.Fatalf("AssignAccountTag: %v", err)
	}
	due, _ = store.ListDuePending(ctx, 1_770_000_100, 10)
	if len(due) != 1 || due[0].AccountTag != "deadbeef" {
		t.Fatalf("legacy row must be tagged lazily, got %+v", due)
	}
}
