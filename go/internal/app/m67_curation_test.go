package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M67 command-layer tests. The daemon is faked: the tests assert the command
// contract (preview-first, explicit confirmation, capability gate) without gRPC.

type fakeCuration struct {
	supported bool
	version   string

	editReq  *pbv1.EditLibraryMetadataRequest
	editResp *pbv1.EditLibraryMetadataResponse
	editErr  error

	artReq  *pbv1.SetLibraryArtworkRequest
	artResp *pbv1.SetLibraryArtworkResponse

	mergeReq  *pbv1.MergeLibraryDuplicatesRequest
	mergeResp *pbv1.MergeLibraryDuplicatesResponse
	mergeErr  error

	exportPages []*pbv1.ExportLibraryManifestResponse
}

func (f *fakeCuration) SupportsLibraryCuration() bool { return f.supported }
func (f *fakeCuration) DaemonVersionText() string     { return f.version }

func (f *fakeCuration) EditLibraryMetadata(_ context.Context, req *pbv1.EditLibraryMetadataRequest) (*pbv1.EditLibraryMetadataResponse, error) {
	f.editReq = req
	return f.editResp, f.editErr
}

func (f *fakeCuration) SetLibraryArtwork(_ context.Context, req *pbv1.SetLibraryArtworkRequest) (*pbv1.SetLibraryArtworkResponse, error) {
	f.artReq = req
	return f.artResp, nil
}

func (f *fakeCuration) MergeLibraryDuplicates(_ context.Context, req *pbv1.MergeLibraryDuplicatesRequest) (*pbv1.MergeLibraryDuplicatesResponse, error) {
	f.mergeReq = req
	return f.mergeResp, f.mergeErr
}

func (f *fakeCuration) ExportLibraryManifest(context.Context, *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error) {
	if len(f.exportPages) == 0 {
		return &pbv1.ExportLibraryManifestResponse{}, nil
	}
	page := f.exportPages[0]
	f.exportPages = f.exportPages[1:]
	return page, nil
}

const m67ContentID = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type m67Envelope struct {
	OK    bool                       `json:"ok"`
	Data  map[string]json.RawMessage `json:"data"`
	Error string                     `json:"error"`
	Code  string                     `json:"code"`
}

func callM67(t *testing.T, r *Router, method string, req any) m67Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal: %v", method, err)
	}
	var out []byte
	if r.started {
		out = r.Call(context.Background(), method, raw)
	} else {
		// Fake-client unit tests call the handler directly: Router.Call requires
		// a started core, which these tests deliberately avoid.
		ctx := context.Background()
		switch method {
		case "library.curation.status":
			out = r.handleLibraryCurationStatus(ctx, raw)
		case "library.curation.items":
			out = r.handleLibraryCurationItems(ctx, raw)
		case "library.curation.edit":
			out = r.handleLibraryCurationEdit(ctx, raw)
		case "library.curation.artwork":
			out = r.handleLibraryCurationArtwork(ctx, raw)
		case "library.curation.duplicates":
			out = r.handleLibraryCurationDuplicates(ctx, raw)
		default:
			t.Fatalf("unsupported test method %q", method)
		}
	}
	var env m67Envelope
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("%s: decode: %v", method, err)
	}
	return env
}

func decodeM67Data[T any](t *testing.T, env m67Envelope, key string) T {
	t.Helper()
	var out T
	raw, ok := env.Data[key]
	if !ok {
		t.Fatalf("missing %q in %s", key, string(env.Data["error"]))
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %q: %v", key, err)
	}
	return out
}

// TestM67TagEditPreviewAndCommit proves the preview-first contract, the client-side
// validation and the capability gate.
func TestM67TagEditPreviewAndCommit(t *testing.T) {
	t.Parallel()
	fake := &fakeCuration{
		supported: true,
		version:   "0.56.0",
		editResp: &pbv1.EditLibraryMetadataResponse{
			Applied: false,
			Changes: []*pbv1.LibraryFieldChange{{Field: "title", OldValue: "Old", NewValue: "New"}},
			Item:    &pbv1.LibraryItemInfo{ContentId: m67ContentID, Title: "Old", Artist: "Artist", Album: "Album"},
		},
	}
	var events int
	r := &Router{curationClient: fake, emitter: func(string, string) { events++ }}

	// 1. Preview: apply=false, no event.
	env := callM67(t, r, "library.curation.edit", map[string]any{
		"content_id": m67ContentID,
		"fields":     map[string]any{"title": "New"},
		"apply":      false,
	})
	if !env.OK {
		t.Fatalf("preview failed: %s (%s)", env.Error, env.Code)
	}
	if fake.editReq.GetApply() {
		t.Fatal("preview sent apply=true")
	}
	changes := decodeM67Data[[]map[string]any](t, env, "changes")
	if len(changes) != 1 || changes[0]["field"] != "title" || changes[0]["old_value"] != "Old" || changes[0]["new_value"] != "New" {
		t.Fatalf("changes = %#v", changes)
	}
	if events != 0 {
		t.Fatalf("preview emitted %d events", events)
	}

	// 2. Commit: apply=true, one refresh event.
	fake.editResp = &pbv1.EditLibraryMetadataResponse{
		Applied: true,
		Changes: []*pbv1.LibraryFieldChange{{Field: "title", OldValue: "Old", NewValue: "New"}},
		Item:    &pbv1.LibraryItemInfo{ContentId: m67ContentID, Title: "New"},
	}
	env = callM67(t, r, "library.curation.edit", map[string]any{
		"content_id": m67ContentID,
		"fields":     map[string]any{"title": "New"},
		"apply":      true,
	})
	if !env.OK || !fake.editReq.GetApply() || events != 1 {
		t.Fatalf("commit: ok=%t apply=%t events=%d", env.OK, fake.editReq.GetApply(), events)
	}

	// 3. Validation: empty title, no fields, bad content id.
	for name, req := range map[string]any{
		"empty title":    map[string]any{"content_id": m67ContentID, "fields": map[string]any{"title": "  "}},
		"no fields":      map[string]any{"content_id": m67ContentID, "fields": map[string]any{}},
		"bad content id": map[string]any{"content_id": "nope", "fields": map[string]any{"title": "x"}},
		"year range":     map[string]any{"content_id": m67ContentID, "fields": map[string]any{"year": 10000}},
	} {
		env := callM67(t, r, "library.curation.edit", req)
		if env.OK || env.Code != "invalid_argument" {
			t.Fatalf("%s: ok=%t code=%q", name, env.OK, env.Code)
		}
	}

	// 4. Capability gate.
	fake.supported = false
	env = callM67(t, r, "library.curation.edit", map[string]any{
		"content_id": m67ContentID,
		"fields":     map[string]any{"title": "x"},
	})
	if env.OK || env.Code != "unsupported" || !strings.Contains(env.Error, "0.56.0") {
		t.Fatalf("gate: ok=%t code=%q error=%q", env.OK, env.Code, env.Error)
	}
}

// TestM67DuplicateReviewMerge proves detection always runs as a dry run, that a merge
// requires an explicit selection and that the canonical override is forwarded.
func TestM67DuplicateReviewMerge(t *testing.T) {
	t.Parallel()
	fake := &fakeCuration{
		supported: true,
		version:   "0.56.0",
		mergeResp: &pbv1.MergeLibraryDuplicatesResponse{
			GroupsFound: 1,
			Groups: []*pbv1.DuplicateGroup{{
				GroupId:            "dup_1",
				Kind:               "encoding_duplicate",
				CanonicalContentId: m67ContentID,
				Deletable:          true,
				ReclaimableBytes:   1024,
				Members: []*pbv1.DuplicateGroupMember{
					{ContentId: m67ContentID, RelPath: "Artist/Album/01.flac", Indexed: true, Canonical: true, SizeBytes: 2048},
					{ContentId: "sha256:bbbb", RelPath: "Other/01.mp3", Indexed: true, SizeBytes: 1024},
				},
			}},
		},
	}
	r := &Router{curationClient: fake}

	// Dry run with no explicit selection: the daemon must scan everything.
	env := callM67(t, r, "library.curation.duplicates", map[string]any{"apply": false})
	if !env.OK {
		t.Fatalf("detect failed: %s", env.Error)
	}
	if fake.mergeReq.GetApply() || !fake.mergeReq.GetAll() {
		t.Fatalf("detect request = apply:%t all:%t", fake.mergeReq.GetApply(), fake.mergeReq.GetAll())
	}
	groups := decodeM67Data[[]map[string]any](t, env, "groups")
	if len(groups) != 1 || groups[0]["group_id"] != "dup_1" {
		t.Fatalf("groups = %#v", groups)
	}
	members, _ := groups[0]["members"].([]any)
	if len(members) != 2 {
		t.Fatalf("members = %#v", members)
	}

	// Merge without a selection is refused before the daemon call.
	env = callM67(t, r, "library.curation.duplicates", map[string]any{"apply": true})
	if env.OK || env.Code != "invalid_argument" {
		t.Fatalf("merge without selection: ok=%t code=%q", env.OK, env.Code)
	}

	// Merge with a selection forwards apply/group_ids/canonical.
	fake.mergeResp = &pbv1.MergeLibraryDuplicatesResponse{Merged: 1, BytesReclaimed: 1024}
	env = callM67(t, r, "library.curation.duplicates", map[string]any{
		"apply":                true,
		"group_ids":            []string{"dup_1"},
		"canonical_content_id": m67ContentID,
	})
	if !env.OK {
		t.Fatalf("merge failed: %s", env.Error)
	}
	if !fake.mergeReq.GetApply() || fake.mergeReq.GetAll() || len(fake.mergeReq.GetGroupIds()) != 1 ||
		fake.mergeReq.GetGroupIds()[0] != "dup_1" || fake.mergeReq.GetCanonicalContentId() != m67ContentID {
		t.Fatalf("merge request = %+v", fake.mergeReq)
	}
	merged := decodeM67Data[uint32](t, env, "merged")
	if merged != 1 {
		t.Fatalf("merged = %d", merged)
	}
}

// TestM67PlaylistExport proves the curation UI reuses the existing client playlist
// export (no daemon, no duplicate implementation).
func TestM67PlaylistExport(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	ctx := context.Background()

	playlist, err := router.libraryStore.CreatePlaylist(ctx, "Curation Export", "")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if _, err := router.libraryStore.AddTrackToPlaylist(ctx, playlist.ID, library.LibraryTrack{
		RecordingMBID: "22222222222222222222222222222222",
		Title:         "Curated Song",
		ArtistName:    "Curated Artist",
		AlbumTitle:    "Curated Album",
		DurationMS:    200000,
	}); err != nil {
		t.Fatalf("add track: %v", err)
	}

	for _, format := range []string{"m3u", "json"} {
		env := callM67(t, router, "library.playlists.export", map[string]any{
			"playlist_id": playlist.ID,
			"format":      format,
		})
		if !env.OK {
			t.Fatalf("%s export failed: %s", format, env.Error)
		}
		content := decodeM67Data[string](t, env, "content")
		if !strings.Contains(content, "Curated Song") {
			t.Fatalf("%s export missing track: %q", format, content)
		}
	}

	// The curation status advertises that export is reused, not reimplemented.
	env := callM67(t, router, "library.curation.status", map[string]any{})
	if !env.OK {
		t.Fatalf("status failed: %s", env.Error)
	}
	reused := decodeM67Data[bool](t, env, "playlist_export_reused")
	if !reused {
		t.Fatal("status does not advertise playlist export reuse")
	}
}
