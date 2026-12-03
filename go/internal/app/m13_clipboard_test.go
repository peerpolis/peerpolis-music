package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type clipboardEnvelope struct {
	OK   bool   `json:"ok"`
	Code string `json:"code"`
	Data struct {
		Text  string `json:"text"`
		Label string `json:"label"`
	} `json:"data"`
}

func decodeClipboard(t *testing.T, raw []byte) clipboardEnvelope {
	t.Helper()
	var env clipboardEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode %s: %v", string(raw), err)
	}
	return env
}

func TestClipboardMBIDRejectsSyntheticLocalIDs(t *testing.T) {
	r := &Router{}
	cases := []struct {
		name string
		raw  []byte
		call func([]byte) []byte
	}{
		{
			name: "track",
			raw:  []byte(`{"recording_mbid":"local:track:abc","field":"mbid"}`),
			call: r.handleClipboardTrack,
		},
		{
			name: "album",
			raw:  []byte(`{"album_mbid":"local:album:artist|release","field":"mbid"}`),
			call: r.handleClipboardAlbum,
		},
		{
			name: "artist",
			raw:  []byte(`{"artist_mbid":"local:artist:abc","field":"mbid"}`),
			call: r.handleClipboardArtist,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := decodeClipboard(t, tc.call(tc.raw))
			if env.OK || env.Code != "not_a_mbid" {
				t.Fatalf("expected not_a_mbid, got ok=%v code=%q text=%q", env.OK, env.Code, env.Data.Text)
			}
		})
	}
}

func TestClipboardSourceRejectsFileStreamURL(t *testing.T) {
	r := &Router{candidateCache: newCandidateCache()}
	r.candidateCache.Put(resolvers.StreamCandidate{
		CandidateID: "offline:pin-1",
		Tier:        1,
		StreamURL:   "file:///home/user/Music/PeerPolis/private-track.flac",
		SourceLabel: "Offline Pinned",
	}, "track-1")

	env := decodeClipboard(t, r.handleClipboardSource([]byte(`{"candidate_id":"offline:pin-1","field":"stream_url"}`)))
	if env.OK || env.Code != "unsafe_url" {
		t.Fatalf("file:// stream URL was copyable: ok=%v code=%q text=%q", env.OK, env.Code, env.Data.Text)
	}
}

func TestClipboardSourceMagnetAndDetailsStayTrackerFree(t *testing.T) {
	r := &Router{candidateCache: newCandidateCache()}
	r.candidateCache.Put(resolvers.StreamCandidate{
		CandidateID:  "cand-1",
		InfoHash:     strings.Repeat("a", 40),
		MagnetURI:    "magnet:?xt=urn:btih:" + strings.Repeat("a", 40) + "&tr=https://private.example/passkey/SECRET&x.pe=1.2.3.4:6881",
		Trackers:     []string{"https://private.example/passkey/SECRET"},
		StreamURL:    "http://127.0.0.1:17420/stream/group/pieces",
		SourceLabel:  "Local",
		ReleaseTitle: "Track One",
		GroupName:    "Private Circle",
		PiecesRoot:   "pieces-root",
	}, "track-1")

	for _, field := range []string{"magnet", "infohash", "stream_url", "details"} {
		env := decodeClipboard(t, r.handleClipboardSource([]byte(`{"candidate_id":"cand-1","field":"`+field+`"}`)))
		if !env.OK {
			t.Fatalf("%s: %s", field, env.Code)
		}
		for _, secret := range []string{"SECRET", "private.example", "x.pe", "passkey", "127.0.0.1:6881"} {
			if strings.Contains(env.Data.Text, secret) {
				t.Fatalf("%s leaked %q: %q", field, secret, env.Data.Text)
			}
		}
	}
}

func TestClipboardTrackInfoOmitsEmptyArtist(t *testing.T) {
	r := &Router{}
	env := decodeClipboard(t, r.handleClipboardTrack([]byte(`{"title":"Untitled","artist_name":"","field":"info"}`)))
	if !env.OK {
		t.Fatalf("info copy failed: %s", env.Code)
	}
	if env.Data.Text != "Untitled" {
		t.Fatalf("text = %q, want %q", env.Data.Text, "Untitled")
	}
}
