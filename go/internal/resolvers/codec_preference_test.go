package resolvers

import "testing"

// The configured OPUS preference must be reflected regardless of the order the
// provider lists formats (a list like ["m4a", "webm"] previously reported M4A).
func TestBestYouTubeCodecPrefersOpusRegardlessOfOrder(t *testing.T) {
	cases := []struct {
		formats []string
		want    string
	}{
		{[]string{"m4a", "webm"}, "OPUS"},
		{[]string{"m4a", "opus"}, "OPUS"},
		{[]string{"aac", "webm"}, "OPUS"},
		{[]string{"m4a"}, "M4A"},
		{[]string{"mp3"}, "MP3"},
		{nil, "OPUS"},
	}
	for _, tc := range cases {
		if got := bestYouTubeCodec(tc.formats); got != tc.want {
			t.Fatalf("bestYouTubeCodec(%v) = %s, want %s", tc.formats, got, tc.want)
		}
	}
}
