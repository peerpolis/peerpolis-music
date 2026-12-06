package resolvers

import (
	"fmt"
	"strings"
	"testing"
)

// m267V1Torrent returns a minimal valid v1 bencoded .torrent payload.
func m267V1Torrent(name string) []byte {
	if name == "" {
		name = "test"
	}
	pieces := strings.Repeat("a", 20)
	return []byte(fmt.Sprintf("d4:infod6:lengthi12345e4:name%d:%s6:pieces20:%see", len(name), name, pieces))
}

// m267HybridTorrent returns a minimal bencoded v1+v2 hybrid payload.
func m267HybridTorrent(name string) []byte {
	if name == "" {
		name = "test"
	}
	pieces := strings.Repeat("b", 20)
	info := fmt.Sprintf("d9:file treede12:meta versioni2e4:name%d:%s6:pieces20:%se", len(name), name, pieces)
	return []byte("d4:info" + info + "e")
}

// m267V2OnlyTorrent returns a minimal bencoded v2-only payload.
func m267V2OnlyTorrent(name string) []byte {
	if name == "" {
		name = "test"
	}
	info := fmt.Sprintf("d9:file treede12:meta versioni2e4:name%d:%se", len(name), name)
	return []byte("d4:info" + info + "e")
}

// m267TorrentHashes returns the parsed v1/v2 hashes of raw, failing the test on
// malformed input.
func m267TorrentHashes(t *testing.T, raw []byte) (string, string) {
	t.Helper()
	v1, v2, err := TorrentInfoHashes(raw)
	if err != nil {
		t.Fatalf("torrent fixture did not parse: %v", err)
	}
	return v1, v2
}
