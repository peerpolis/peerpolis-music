package app

import (
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func TestAlbumSourcesSessionExpiryAndCandidateLookup(t *testing.T) {
	now := time.Unix(2000, 0)
	st := newSourceSessionStore().WithClock(func() time.Time { return now })
	tracks := []metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist", AlbumTitle: "Album"}}
	res := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
		SourceID: "src_1", ReleaseTitle: "Album", Tier: 4, TotalTracks: 1, MatchedTracks: 1, Percent: 100,
		TrackCandidates: map[string]resolvers.StreamCandidate{"rec-1": {CandidateID: "c1", InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
	}}}
	sess, err := st.Create("album:alb-1", "alb-1", "tok", tracks, res)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(sess.ID); err != nil {
		t.Fatalf("get: %v", err)
	}
	if c, ok := sess.CandidateForTrack("src_1", "rec-1"); !ok || c.CandidateID != "c1" {
		t.Fatalf("candidate = %+v ok=%v", c, ok)
	}
	now = now.Add(31 * time.Minute)
	if _, err := st.Get(sess.ID); err == nil {
		t.Fatal("expected expiry")
	}
}

func TestAlbumSourcesSessionCapacity(t *testing.T) {
	now := time.Unix(3000, 0)
	st := newSourceSessionStore().WithClock(func() time.Time { return now })
	tracks := []metadata.TrackMeta{{RecordingMBID: "r", Title: "T", ArtistName: "A"}}
	for i := 0; i < 20; i++ {
		cands := map[string]resolvers.StreamCandidate{}
		for j := 0; j < 100; j++ {
			cands["rec-"+string(rune('a'+j%26))] = resolvers.StreamCandidate{CandidateID: "c"}
		}
		res := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{SourceID: "s", TrackCandidates: cands}}}
		_, _ = st.Create("album:"+string(rune('a'+i)), "", "t", tracks, res)
	}
	st.mu.Lock()
	if len(st.sessions) > albumSourceSessionMax {
		t.Fatalf("sessions=%d", len(st.sessions))
	}
	st.mu.Unlock()
}
