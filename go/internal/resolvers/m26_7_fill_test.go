package resolvers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// m267ScriptedControl wraps the existing fake control with a scripted inspect
// sequence: errs[i] / resps[i] apply to the i-th call.
type m267ScriptedControl struct {
	*fakeSourceControl
	inspectStep int
	errs        []error
	resps       []*pbv1.InspectExternalTorrentResponse
}

func newM267ScriptedControl() *m267ScriptedControl {
	return &m267ScriptedControl{fakeSourceControl: newFakeSourceControl()}
}

func (c *m267ScriptedControl) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	c.mu.Lock()
	c.inspectReqs = append(c.inspectReqs, req)
	step := c.inspectStep
	c.inspectStep++
	c.mu.Unlock()
	if step < len(c.errs) && c.errs[step] != nil {
		return nil, c.errs[step]
	}
	if step < len(c.resps) && c.resps[step] != nil {
		return c.resps[step], nil
	}
	return c.inspectResp, nil
}

func m267OwnerEvent(now time.Time, hash string) *pbv1.DebridSourceFillEvent {
	ev := eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_NONE, "")
	ev.InfoHash = hash
	ev.FileSize = 0
	ev.MimeType = ""
	ev.ExpectedSize = 0
	return ev
}

func TestM26_7OwnerLookupRescuesDeadTorrent(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("rescued")
	hash, _ := m267TorrentHashes(t, raw)
	srv := m267TorrentServer(t, raw)
	provider := &m267FakeSearchProvider{id: "tz", result: InfoHashSearchResult{
		Candidates: []InfoHashCandidate{{DownloadURL: srv.URL + "/dl/1"}}, Queries: 1,
	}}
	control := newM267ScriptedControl()
	control.errs = []error{errors.New("no metadata"), nil}
	worker := NewSourceFillWorker(control, nil)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	worker.SetMetainfoLookup(lookup, func() bool { return true })

	now := time.Now().UTC()
	job, category, ok := worker.Begin(m267OwnerEvent(now, hash))
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "" || outcome.TransferID == "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(control.inspectReqs) != 2 {
		t.Fatalf("inspect calls = %d, want 2", len(control.inspectReqs))
	}
	if len(control.inspectReqs[0].GetMetainfo()) != 0 {
		t.Fatal("first inspect must not carry metainfo")
	}
	if string(control.inspectReqs[1].GetMetainfo()) != string(raw) {
		t.Fatal("second inspect did not receive the verified lookup bytes")
	}
}

func TestM26_7OwnerLookupFailureKeepsMetaInfoUnavailable(t *testing.T) {
	t.Parallel()
	hash := "0123456789abcdef0123456789abcdef01234567"
	provider := &m267FakeSearchProvider{id: "tz", result: InfoHashSearchResult{Queries: 1}}
	control := newM267ScriptedControl()
	control.errs = []error{errors.New("no metadata")}
	worker := NewSourceFillWorker(control, nil)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	worker.SetMetainfoLookup(lookup, func() bool { return true })

	job, category, ok := worker.Begin(m267OwnerEvent(time.Now().UTC(), hash))
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "METAINFO_UNAVAILABLE" {
		t.Fatalf("category = %q, want METAINFO_UNAVAILABLE", outcome.Category)
	}
}

func TestM26_7OwnerInspectSuccessSkipsIndexers(t *testing.T) {
	t.Parallel()
	hash := "2123456789abcdef0123456789abcdef01234567"
	provider := &m267FakeSearchProvider{id: "tz"}
	control := newM267ScriptedControl()
	worker := NewSourceFillWorker(control, nil)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	worker.SetMetainfoLookup(lookup, func() bool { return true })

	job, category, ok := worker.Begin(m267OwnerEvent(time.Now().UTC(), hash))
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if provider.callCount() != 0 {
		t.Fatal("alive-torrent inspect must not trigger an indexer query")
	}
}

func TestM26_7OwnerLookupSkippedNearExpiry(t *testing.T) {
	t.Parallel()
	hash := "3123456789abcdef0123456789abcdef01234567"
	provider := &m267FakeSearchProvider{id: "tz"}
	control := newM267ScriptedControl()
	control.errs = []error{errors.New("no metadata")}
	worker := NewSourceFillWorker(control, nil)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	worker.SetMetainfoLookup(lookup, func() bool { return true })

	now := time.Now().UTC()
	ev := m267OwnerEvent(now, hash)
	ev.ExpiresAtMs = now.Add(5 * time.Second).UnixMilli()
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "METAINFO_UNAVAILABLE" {
		t.Fatalf("category = %q", outcome.Category)
	}
	if provider.callCount() != 0 {
		t.Fatal("near-expiry fill must not start a lookup")
	}
}

func TestM26_7OwnerEventMetainfoVerified(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("event-verified")
	hash, _ := m267TorrentHashes(t, raw)
	control := newM267ScriptedControl()
	worker := NewSourceFillWorker(control, nil)
	ev := m267OwnerEvent(time.Now().UTC(), hash)
	ev.Metainfo = raw
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(control.inspectReqs) != 1 || string(control.inspectReqs[0].GetMetainfo()) != string(raw) {
		t.Fatal("verified event metainfo was not forwarded")
	}
}

func TestM26_7OwnerEventMetainfoMismatchRejected(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("event-good")
	hash, _ := m267TorrentHashes(t, raw)
	other := m267V1Torrent("event-other")
	control := newM267ScriptedControl()
	worker := NewSourceFillWorker(control, nil)
	ev := m267OwnerEvent(time.Now().UTC(), hash)
	ev.Metainfo = other
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "INVALID_METAINFO" {
		t.Fatalf("category = %q", outcome.Category)
	}
	if len(control.inspectReqs) != 0 {
		t.Fatal("mismatched event metainfo reached the daemon")
	}
}

func TestM26_7OwnerFolderSkipsMismatchedTorrent(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("folder-good")
	hash, _ := m267TorrentHashes(t, raw)
	other := m267V1Torrent("folder-other")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hash+".torrent"), other, 0o600); err != nil {
		t.Fatalf("write folder: %v", err)
	}
	control := newM267ScriptedControl()
	worker := NewSourceFillWorker(control, nil)
	worker.SetMetainfoDirProvider(func() string { return dir })
	job, category, ok := worker.Begin(m267OwnerEvent(time.Now().UTC(), hash))
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}})
	if outcome.Category != "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if string(control.inspectReqs[0].GetMetainfo()) != "" {
		t.Fatal("mismatched folder entry was forwarded")
	}
}
