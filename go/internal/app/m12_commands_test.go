package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func TestCandidateCacheExpiryAndTrackBinding(t *testing.T) {
	c := newCandidateCache()
	now := time.Unix(1000, 0)
	c.WithClock(func() time.Time { return now })
	c.Put(resolvers.StreamCandidate{CandidateID: "cand-1", StreamURL: "http://127.0.0.1/stream"}, "track-1")
	if _, err := c.Get("cand-1", "track-1"); err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, err := c.Get("cand-1", "track-2"); err == nil {
		t.Fatal("expected track mismatch")
	}
	now = now.Add(11 * time.Minute)
	if _, err := c.Get("cand-1", "track-1"); err == nil {
		t.Fatal("expected expiry")
	}
}

func TestClipboardSourceUsesCacheAndStripsTrackers(t *testing.T) {
	r := &Router{candidateCache: newCandidateCache()}
	r.candidateCache.Put(resolvers.StreamCandidate{
		CandidateID:  "cand-1",
		InfoHash:     strings.Repeat("a", 40),
		MagnetURI:    "magnet:?xt=urn:btih:abc&tr=https://private.example/passkey/SECRET",
		Trackers:     []string{"https://private.example/passkey/SECRET"},
		StreamURL:    "http://127.0.0.1:17420/stream/group/pieces",
		SourceLabel:  "Local",
		ReleaseTitle: "Track One",
	}, "track-1")

	for _, field := range []string{"magnet", "infohash", "stream_url", "details"} {
		body, _ := json.Marshal(clipboardSourcePayload{CandidateID: "cand-1", Field: field})
		resp := r.handleClipboardSource(body)
		var env struct {
			OK   bool `json:"ok"`
			Data struct {
				Text string `json:"text"`
			} `json:"data"`
		}
		if err := json.Unmarshal(resp, &env); err != nil || !env.OK {
			t.Fatalf("%s: response %s", field, string(resp))
		}
		if strings.Contains(env.Data.Text, "SECRET") || strings.Contains(env.Data.Text, "private.example") {
			t.Fatalf("%s leaked tracker secret: %q", field, env.Data.Text)
		}
	}
}
