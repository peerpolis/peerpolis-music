package debuglog

import (
	"strings"
	"testing"
)

func TestM38YouTubeRedaction(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{
		"youtube.probe",
		"youtube.config.get",
		"youtube.config.set",
		"youtube.download.start",
		"youtube.jobs",
		"youtube.job",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("IsSensitiveCommand(%q) = false, want true", cmd)
		}
	}

	raw := `{"stream_url":"https://rr3---sn.googlevideo.com/videoplayback?sig=SECRET123&token=TOK","binary_path":"/home/user/bin/yt-dlp","user_agent":"CustomAgent"}`
	redacted := SanitizeJSONBytes([]byte(raw), 4096)
	for _, secret := range []string{"googlevideo.com", "SECRET123", "TOK", "/home/user/bin/yt-dlp", "CustomAgent"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("SanitizeJSONBytes leaked %q in %q", secret, redacted)
		}
	}
	if textRedacted := SanitizeText("https://host/p?sig=SECRET123&token=TOK"); strings.Contains(textRedacted, "SECRET123") || strings.Contains(textRedacted, "TOK") {
		t.Fatalf("SanitizeText leaked query secrets in %q", textRedacted)
	}
}
