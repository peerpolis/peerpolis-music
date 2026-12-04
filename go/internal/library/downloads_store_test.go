package library

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestM20DownloadsStoreTabsAndBestAttempt(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Reopen proves 012 is idempotent.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, filepath.Join(t.TempDir(), "ignored.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := NewDownloadSessionStore(db).WithClock(func() time.Time { return time.Unix(1000, 0) })
	base := DownloadSession{ScopeType: "album", ScopeID: "alb-1", ScopeKey: "album:alb-1", Kind: "album", Title: "Discovery", State: "active"}
	one, err := st.Create(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTracks(ctx, one.SessionID, []DownloadSessionTrack{{TrackKey: "rec-1", Title: "One", State: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetState(ctx, one.SessionID, "failed", "network", "failed", 1001); err != nil {
		t.Fatal(err)
	}
	two, err := st.Create(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if two.AttemptCount != 2 {
		t.Fatalf("attempt = %d, want 2", two.AttemptCount)
	}
	if err := st.SetState(ctx, two.SessionID, "completed", "", "", 1002); err != nil {
		t.Fatal(err)
	}
	var mixed int
	var transfers string
	if err := db.SQL().QueryRow(`SELECT mixed_sources, transfer_ids_json FROM download_sessions WHERE session_id = ?`, two.SessionID).Scan(&mixed, &transfers); err != nil {
		t.Fatal(err)
	}
	completed, counts, err := st.List(ctx, DownloadSessionFilter{Tab: "completed", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(completed) != 1 || completed[0].SessionID != two.SessionID {
		t.Fatalf("completed = %+v", completed)
	}
	if counts.CompletedTab != 1 || counts.FailedTab != 0 {
		t.Fatalf("counts = %+v", counts)
	}
	failed, _, err := st.List(ctx, DownloadSessionFilter{Tab: "failed", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Fatalf("failed hidden attempt should not appear: %+v", failed)
	}
}

func TestM20DownloadsStoreItemsVerifyAndDelete(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := NewDownloadSessionStore(db)
	sess, err := st.Create(ctx, DownloadSession{ScopeType: "album", ScopeID: "a", ScopeKey: "album:a", Kind: "album", Title: "A", State: "completed", TotalTracks: 2})
	if err != nil {
		t.Fatal(err)
	}
	tracks := []DownloadSessionTrack{
		{TrackKey: "t1", Title: "T1", State: "pinned", LocalPath: "/tmp/t1.flac", FileSize: 10},
		{TrackKey: "t2", Title: "T2", State: "failed", ErrorCode: "network", ErrorText: "net"},
	}
	if err := st.ReplaceTracks(ctx, sess.SessionID, tracks); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListItems(ctx, sess.SessionID, 0, 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	tracks[0].VerificationState = "verified"
	if err := st.SetVerification(ctx, sess.SessionID, "verified", 0, 1200, tracks); err != nil {
		t.Fatal(err)
	}
	got, ok, _ := st.Get(ctx, sess.SessionID)
	if !ok || got.VerificationState != "verified" || len(got.Tracks) != 2 {
		t.Fatalf("got=%+v", got)
	}
	if n, err := st.DeleteTerminalByScope(ctx, "album:a"); err != nil || n != 1 {
		t.Fatalf("delete n=%d err=%v", n, err)
	}
}
