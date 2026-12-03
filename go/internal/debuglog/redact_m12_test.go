package debuglog

import (
	"strings"
	"testing"
)

func TestCandidateSecretsRedacted(t *testing.T) {
	raw := []byte(`{"candidate_id":"ext:p:https://user:pass@host/path?token=SECRET","stream_url":"http://127.0.0.1/stream","download_url":"https://indexer.example/path/APIKEY?token=SECRET","magnet_uri":"magnet:?xt=urn:btih:x&tr=https://private/passkey/SECRET","trackers":["https://private/passkey/SECRET"],"local_path":"/home/user/private.flac","file_path":"/home/user/private.flac"}`)
	out := SanitizeJSONBytes(raw, 4096)
	for _, secret := range []string{"SECRET", "APIKEY", "user:pass", "private.example", "/home/user"} {
		if strings.Contains(out, secret) {
			t.Fatalf("sanitized output leaked %q: %s", secret, out)
		}
	}
}
