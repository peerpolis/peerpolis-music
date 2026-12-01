package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestParseLRCTimestampsAndMultiTagLines(t *testing.T) {
	t.Parallel()

	raw := `
[ar:Daft Punk]
[ti:Around the World]
[offset:50]
[00:10.50]First line
[00:20.00][01:05.125]Repeated chorus
[00:15.25]Inserted middle line
`
	lines := ParseLRC(raw)
	if len(lines) != 4 {
		t.Fatalf("expected 4 parsed lyric lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].TimestampMS != 10550 || lines[0].Text != "First line" {
		t.Fatalf("line 0 mismatch: %+v", lines[0])
	}
	if lines[1].TimestampMS != 15300 || lines[1].Text != "Inserted middle line" {
		t.Fatalf("line 1 mismatch: %+v", lines[1])
	}
	if lines[2].TimestampMS != 20050 || lines[2].Text != "Repeated chorus" {
		t.Fatalf("line 2 mismatch: %+v", lines[2])
	}
	if lines[3].TimestampMS != 65175 || lines[3].Text != "Repeated chorus" {
		t.Fatalf("line 3 mismatch: %+v", lines[3])
	}
}

func TestLRCLIBClientPermanentCacheAndFallback(t *testing.T) {
	t.Parallel()

	var getHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/get":
			getHits.Add(1)
			if r.URL.Query().Get("track_name") == "Instrumental Jam" {
				_, _ = w.Write([]byte(`{"id":2,"instrumental":true,"plainLyrics":"","syncedLyrics":""}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"id": 1,
				"trackName": "One More Time",
				"artistName": "Daft Punk",
				"instrumental": false,
				"plainLyrics": "One more time\nWe gonna celebrate",
				"syncedLyrics": "[00:01.00]One more time\n[00:04.50]We gonna celebrate"
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "lrc.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	client := NewLRCLIBClient(srv.URL+"/api", NewRateLimitedHTTPClient("0.3.0-test", srv.Client()), library.NewMetadataCache(db))

	q := LyricsQuery{
		RecordingMBID: "rec-1",
		ArtistName:    "Daft Punk",
		TrackName:     "One More Time",
		AlbumName:     "Discovery",
		DurationSec:   320,
	}
	lyrics, err := client.GetLyrics(context.Background(), q)
	if err != nil {
		t.Fatalf("GetLyrics failed: %v", err)
	}
	if lyrics.IsInstrumental || len(lyrics.SyncedLines) != 2 || lyrics.SyncedLines[1].TimestampMS != 4500 {
		t.Fatalf("unexpected lyrics: %+v", lyrics)
	}

	// Second call hits permanent SQLite cache (no additional HTTP hit).
	lyrics2, err := client.GetLyrics(context.Background(), q)
	if err != nil || len(lyrics2.SyncedLines) != 2 {
		t.Fatalf("cached GetLyrics failed: %+v err=%v", lyrics2, err)
	}
	if getHits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to permanent cache, got %d", getHits.Load())
	}

	// Instrumental track
	inst, err := client.GetLyrics(context.Background(), LyricsQuery{
		ArtistName: "Daft Punk",
		TrackName:  "Instrumental Jam",
	})
	if err != nil || !inst.IsInstrumental {
		t.Fatalf("expected instrumental lyrics, got %+v err=%v", inst, err)
	}
}
