package resolvers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// eventWithResolvedPath builds a Core M18.1 fill event whose file identity was
// already resolved by the daemon (no inspect needed).
func eventWithResolvedPath(now time.Time, source pbv1.DebridSourceMetadataSource, path string) *pbv1.DebridSourceFillEvent {
	return &pbv1.DebridSourceFillEvent{
		RequestId:       "sr_resolved",
		RequesterUserId: "u_test",
		RequesterPeerId: "12D3KooWtest",
		InfoHash:        strings.Repeat("b", 40),
		FileIndex:       2,
		ExpectedSize:    2222,
		CreatedAtMs:     now.Add(-time.Second).UnixMilli(),
		ExpiresAtMs:     now.Add(20 * time.Minute).UnixMilli(),
		FilePath:        path,
		FileSize:        2222,
		MimeType:        "audio/flac",
		MetadataSource:  source,
	}
}

func TestM18_1FillUsesDaemonResolvedPathWithoutInspect(t *testing.T) {
	now := time.Now().UTC()
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil)
	provider := &fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file", MimeType: "audio/flac", SizeBytes: 2222}}
	provider.link.Headers = map[string]string{"X-Test": "1"}

	job, category, ok := worker.Begin(eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_REQUEST, "Album/02 - Song.flac"))
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{provider})
	if outcome.Category != "" || outcome.TransferID == "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(control.inspectReqs) != 0 {
		t.Fatalf("resolved event must not call InspectExternalTorrent, got %d calls", len(control.inspectReqs))
	}
	if provider.lastReq.FilePath != "Album/02 - Song.flac" || provider.lastReq.SizeBytes != 2222 {
		t.Fatalf("provider link request = %+v", provider.lastReq)
	}
	if len(control.openReqs) != 1 {
		t.Fatalf("open requests = %d", len(control.openReqs))
	}
	open := control.openReqs[0]
	if open.GetFilePath() != "Album/02 - Song.flac" || open.GetSizeBytes() != 2222 || open.GetMimeType() != "audio/flac" {
		t.Fatalf("open request not resolved from event: %+v", open)
	}
}

func TestM18_1FillRejectsResolvedSourceWithoutPath(t *testing.T) {
	now := time.Now().UTC()
	worker := NewSourceFillWorker(newFakeSourceControl(), nil)
	ev := eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_MANIFEST_CACHE, "")
	if _, category, ok := worker.Begin(ev); ok || category != "INVALID_METAINFO" {
		t.Fatalf("Begin = ok=%v category=%q, want INVALID_METAINFO", ok, category)
	}
}

func TestM18_1FillDeclinesMetaInfoUnavailableWithoutProviderCall(t *testing.T) {
	now := time.Now().UTC()
	control := newFakeSourceControl()
	control.inspectErr = errors.New("no metadata")
	worker := NewSourceFillWorker(control, nil)
	ev := eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_NONE, "")
	ev.FileSize = 0
	ev.MimeType = ""
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	provider := &fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{provider})
	if outcome.Category != "METAINFO_UNAVAILABLE" {
		t.Fatalf("category = %q, want METAINFO_UNAVAILABLE", outcome.Category)
	}
	if provider.calls != 0 {
		t.Fatalf("provider must not be called when metadata is unavailable")
	}
}

func TestM18_1FillFallsBackToInspectWithMetainfo(t *testing.T) {
	now := time.Now().UTC()
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil)
	ev := eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_NONE, "")
	ev.FileSize = 0
	ev.MimeType = ""
	ev.Metainfo = m267V1Torrent("event-metainfo")
	ev.InfoHash, _ = m267TorrentHashes(t, ev.Metainfo)
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	provider := &fakeSourceProvider{id: "p1", link: DebridLink{URL: "https://provider.example/file"}}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{provider})
	if outcome.Category != "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(control.inspectReqs) != 1 {
		t.Fatalf("inspect calls = %d", len(control.inspectReqs))
	}
	if string(control.inspectReqs[0].GetMetainfo()) != string(ev.Metainfo) {
		t.Fatal("metainfo was not forwarded to InspectExternalTorrent")
	}
}

func TestM18_1FillLegacyEventStillUsesProviderUnavailable(t *testing.T) {
	now := time.Now().UTC()
	control := newFakeSourceControl()
	control.inspectErr = errors.New("network unavailable")
	worker := NewSourceFillWorker(control, nil)
	ev := eventWithResolvedPath(now, pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_UNSPECIFIED, "")
	ev.FileSize = 0
	ev.MimeType = ""
	job, category, ok := worker.Begin(ev)
	if !ok {
		t.Fatalf("Begin failed: %s", category)
	}
	outcome := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "p1"}})
	if outcome.Category != "PROVIDER_UNAVAILABLE" {
		t.Fatalf("legacy category = %q, want PROVIDER_UNAVAILABLE", outcome.Category)
	}
}
