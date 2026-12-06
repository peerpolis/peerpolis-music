package resolvers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestM26_2OwnerMetainfoDirFallback proves the owner worker can source metainfo
// from a hash-named .torrent in the configured local directory.
func TestM26_2OwnerMetainfoDirFallback(t *testing.T) {
	dir := t.TempDir()
	payload := m267V1Torrent("owner-dir")
	hash, _ := m267TorrentHashes(t, payload)
	if err := os.WriteFile(filepath.Join(dir, hash+".torrent"), payload, 0o600); err != nil {
		t.Fatalf("write metadata: %v", err)
	}
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil)
	worker.SetMetainfoDirProvider(func() string { return dir })
	now := time.Now().UTC()
	ev := eventWithResolvedPath(now, 0, "")
	ev.InfoHash = hash
	ev.FileSize = 0
	ev.MimeType = ""
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(control.inspectReqs) != 1 {
		t.Fatalf("inspect calls = %d", len(control.inspectReqs))
	}
	if string(control.inspectReqs[0].GetMetainfo()) != string(payload) {
		t.Fatal("owner local metainfo was not forwarded to inspect")
	}
}

func TestM26_2OwnerMetainfoDirRejectsOversizeAndMissing(t *testing.T) {
	dir := t.TempDir()
	hash := strings.Repeat("e", 40)
	tooBig := make([]byte, sourceFillMaxMetainfo+1)
	if err := os.WriteFile(filepath.Join(dir, hash+".torrent"), tooBig, 0o600); err != nil {
		t.Fatalf("write metadata: %v", err)
	}
	worker := NewSourceFillWorker(newFakeSourceControl(), nil)
	worker.SetMetainfoDirProvider(func() string { return dir })
	if got := worker.localMetainfo(hash); got != nil {
		t.Fatalf("oversize metadata must be ignored, got %d bytes", len(got))
	}
	if got := worker.localMetainfo(strings.Repeat("f", 40)); got != nil {
		t.Fatalf("missing metadata must be ignored, got %d bytes", len(got))
	}
}
