package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 67: library curation command layer.
//
// The Go core owns validation, the capability gate and the gRPC calls; QML is
// presentation only. Every mutation is preview-first (`apply=false`) and only merges
// after the caller explicitly confirms.

const (
	curationItemsDefaultLimit = 50
	curationItemsMaxLimit     = 200
	curationItemsMaxScan      = 2000
	curationItemsPageSize     = 500
	curationArtworkMaxBytes   = 4 << 20
)

// curationRPCClient is the daemon surface this milestone needs. It is an interface so
// the command layer can be tested hermetically with a fake daemon.
type curationRPCClient interface {
	SupportsLibraryCuration() bool
	DaemonVersionText() string
	EditLibraryMetadata(context.Context, *pbv1.EditLibraryMetadataRequest) (*pbv1.EditLibraryMetadataResponse, error)
	SetLibraryArtwork(context.Context, *pbv1.SetLibraryArtworkRequest) (*pbv1.SetLibraryArtworkResponse, error)
	MergeLibraryDuplicates(context.Context, *pbv1.MergeLibraryDuplicatesRequest) (*pbv1.MergeLibraryDuplicatesResponse, error)
	ExportLibraryManifest(context.Context, *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error)
}

// daemonCurationClient adapts *daemon.Client to the command interface.
type daemonCurationClient struct{ client *daemon.Client }

func (d daemonCurationClient) SupportsLibraryCuration() bool {
	return d.client.SupportsLibraryCuration()
}
func (d daemonCurationClient) DaemonVersionText() string { return d.client.DaemonVersionText() }

func (d daemonCurationClient) EditLibraryMetadata(ctx context.Context, req *pbv1.EditLibraryMetadataRequest) (*pbv1.EditLibraryMetadataResponse, error) {
	return d.client.EditLibraryMetadata(ctx, req)
}

func (d daemonCurationClient) SetLibraryArtwork(ctx context.Context, req *pbv1.SetLibraryArtworkRequest) (*pbv1.SetLibraryArtworkResponse, error) {
	return d.client.SetLibraryArtwork(ctx, req)
}

func (d daemonCurationClient) MergeLibraryDuplicates(ctx context.Context, req *pbv1.MergeLibraryDuplicatesRequest) (*pbv1.MergeLibraryDuplicatesResponse, error) {
	return d.client.MergeLibraryDuplicates(ctx, req)
}

func (d daemonCurationClient) ExportLibraryManifest(ctx context.Context, req *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error) {
	return d.client.ExportLibraryManifest(ctx, req)
}

// curation returns the configured client (tests) or the live daemon adapter.
func (r *Router) curation() curationRPCClient {
	if r.curationClient != nil {
		return r.curationClient
	}
	if r.daemonClient == nil {
		return nil
	}
	return daemonCurationClient{client: r.daemonClient}
}

// curationUnavailable builds the user-facing gate message.
func curationUnavailable(client curationRPCClient) string {
	if client == nil {
		return "Connect to peerpolisd 0.56.0 or newer to curate the library."
	}
	return daemon.FeatureMessageForVersion(daemon.FeatureLibraryCuration, client.DaemonVersionText())
}

// curationItem is one curation target shown by the UI.
type curationItem struct {
	ContentID   string `json:"content_id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	AlbumArtist string `json:"album_artist"`
	Album       string `json:"album"`
	TrackNo     int    `json:"track_no"`
	DiscNo      int    `json:"disc_no"`
	Year        int    `json:"year"`
	RelPath     string `json:"rel_path"`
	State       string `json:"state"`
}

// curationEditFields mirrors the editable Core M36 fields; nil means unchanged.
type curationEditFields struct {
	Artist      *string `json:"artist,omitempty"`
	AlbumArtist *string `json:"album_artist,omitempty"`
	Album       *string `json:"album,omitempty"`
	Title       *string `json:"title,omitempty"`
	TrackNo     *uint32 `json:"track_no,omitempty"`
	DiscNo      *uint32 `json:"disc_no,omitempty"`
	Year        *uint32 `json:"year,omitempty"`
}

type curationEditRequest struct {
	ContentID string             `json:"content_id"`
	Fields    curationEditFields `json:"fields"`
	Apply     bool               `json:"apply"`
}

type curationArtworkRequest struct {
	ContentID string `json:"content_id"`
	LocalPath string `json:"local_path"`
	Remove    bool   `json:"remove"`
	Apply     bool   `json:"apply"`
}

type curationDuplicatesRequest struct {
	Apply              bool     `json:"apply"`
	All                bool     `json:"all"`
	GroupIDs           []string `json:"group_ids"`
	CanonicalContentID string   `json:"canonical_content_id"`
}

// handleLibraryCurationStatus reports whether the connected daemon can curate.
func (r *Router) handleLibraryCurationStatus(_ context.Context, _ []byte) []byte {
	client := r.curation()
	if client == nil {
		return EncodeOK(map[string]any{
			"supported":              false,
			"message":                curationUnavailable(nil),
			"playlist_export_reused": true,
		})
	}
	supported := client.SupportsLibraryCuration()
	out := map[string]any{
		"supported":              supported,
		"daemon_version":         client.DaemonVersionText(),
		"playlist_export_reused": true,
	}
	if !supported {
		out["message"] = curationUnavailable(client)
	}
	return EncodeOK(out)
}

// handleLibraryCurationItems lists daemon library items for the curation dialog.
func (r *Router) handleLibraryCurationItems(ctx context.Context, reqJSON []byte) []byte {
	client := r.curation()
	if client == nil || !client.SupportsLibraryCuration() {
		return EncodeErrorCode("unsupported", errors.New(curationUnavailable(client)))
	}
	var req struct {
		Query string `json:"query"`
		Limit uint32 `json:"limit"`
	}
	if len(strings.TrimSpace(string(reqJSON))) > 0 {
		if err := json.Unmarshal(reqJSON, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.curation.items request."))
		}
	}
	limit := int(req.Limit)
	if limit <= 0 {
		limit = curationItemsDefaultLimit
	}
	if limit > curationItemsMaxLimit {
		limit = curationItemsMaxLimit
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	items := make([]curationItem, 0, limit)
	scanned := 0
	var offset uint32
	total := uint32(0)
	truncated := false
	for scanned < curationItemsMaxScan {
		page, err := client.ExportLibraryManifest(ctx, &pbv1.ExportLibraryManifestRequest{
			Section: pbv1.ManifestSection_MANIFEST_SECTION_TRACKS,
			Offset:  offset,
			Limit:   curationItemsPageSize,
		})
		if err != nil {
			return EncodeErrorCode("daemon_error", fmt.Errorf("Could not read the library: %v", err))
		}
		total = page.GetTotal()
		for _, tr := range page.GetTracks() {
			scanned++
			if query != "" {
				haystack := strings.ToLower(tr.GetTitle() + "\x00" + tr.GetArtist() + "\x00" + tr.GetAlbumArtist() + "\x00" + tr.GetAlbum())
				if !strings.Contains(haystack, query) {
					continue
				}
			}
			items = append(items, curationItem{
				ContentID:   tr.GetContentId(),
				Title:       tr.GetTitle(),
				Artist:      tr.GetArtist(),
				AlbumArtist: tr.GetAlbumArtist(),
				Album:       tr.GetAlbum(),
				TrackNo:     int(tr.GetTrackNo()),
				DiscNo:      int(tr.GetDiscNo()),
				Year:        int(tr.GetYear()),
				RelPath:     tr.GetRelPath(),
				State:       tr.GetState(),
			})
			if len(items) >= limit {
				truncated = true
				break
			}
		}
		if truncated || page.GetNextOffset() <= offset || page.GetNextOffset() >= page.GetTotal() {
			break
		}
		offset = page.GetNextOffset()
	}
	if scanned >= curationItemsMaxScan {
		truncated = true
	}
	return EncodeOK(map[string]any{
		"items":     items,
		"scanned":   scanned,
		"total":     total,
		"truncated": truncated,
	})
}

// handleLibraryCurationEdit previews or applies a metadata edit.
func (r *Router) handleLibraryCurationEdit(ctx context.Context, reqJSON []byte) []byte {
	client := r.curation()
	if client == nil || !client.SupportsLibraryCuration() {
		return EncodeErrorCode("unsupported", errors.New(curationUnavailable(client)))
	}
	var req curationEditRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.curation.edit request."))
	}
	patch, err := validateCurationEdit(req)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	resp, err := client.EditLibraryMetadata(ctx, &pbv1.EditLibraryMetadataRequest{
		Key:   &pbv1.LibraryKey{ContentId: strings.TrimSpace(req.ContentID)},
		Patch: patch,
		Apply: req.Apply,
	})
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not edit the library item: %v", err))
	}
	changes := make([]map[string]any, 0, len(resp.GetChanges()))
	for _, change := range resp.GetChanges() {
		changes = append(changes, map[string]any{
			"field":     change.GetField(),
			"old_value": change.GetOldValue(),
			"new_value": change.GetNewValue(),
		})
	}
	item := resp.GetItem()
	out := map[string]any{
		"applied":        resp.GetApplied(),
		"changes":        changes,
		"sidecar_status": resp.GetSidecarStatus(),
		"warnings":       resp.GetWarnings(),
		"item":           curationItemFromProto(item),
	}
	if resp.GetApplied() && r.emitter != nil {
		r.emitter("library.updated", "{}")
	}
	return EncodeOK(out)
}

func curationItemFromProto(item *pbv1.LibraryItemInfo) map[string]any {
	if item == nil {
		return nil
	}
	return map[string]any{
		"content_id":   item.GetContentId(),
		"title":        item.GetTitle(),
		"artist":       item.GetArtist(),
		"album_artist": item.GetAlbumArtist(),
		"album":        item.GetAlbum(),
		"track_no":     item.GetTrackNo(),
		"disc_no":      item.GetDiscNo(),
		"year":         item.GetYear(),
		"state":        item.GetState(),
	}
}

// validateCurationEdit enforces the field rules before the daemon is called.
func validateCurationEdit(req curationEditRequest) (*pbv1.LibraryMetadataPatch, error) {
	if err := validateCurationContentID(req.ContentID); err != nil {
		return nil, err
	}
	f := req.Fields
	count := 0
	patch := &pbv1.LibraryMetadataPatch{}
	if f.Artist != nil {
		count++
		v, err := curationText("artist", *f.Artist)
		if err != nil {
			return nil, err
		}
		patch.Artist = &v
	}
	if f.AlbumArtist != nil {
		count++
		v, err := curationText("album_artist", *f.AlbumArtist)
		if err != nil {
			return nil, err
		}
		patch.AlbumArtist = &v
	}
	if f.Album != nil {
		count++
		v, err := curationText("album", *f.Album)
		if err != nil {
			return nil, err
		}
		patch.Album = &v
	}
	if f.Title != nil {
		count++
		v, err := curationText("title", *f.Title)
		if err != nil {
			return nil, err
		}
		if v == "" {
			return nil, errors.New("Title cannot be empty.")
		}
		patch.Title = &v
	}
	if f.TrackNo != nil {
		count++
		if *f.TrackNo > 999 {
			return nil, errors.New("Track number must be between 0 and 999.")
		}
		v := *f.TrackNo
		patch.TrackNo = &v
	}
	if f.DiscNo != nil {
		count++
		if *f.DiscNo > 999 {
			return nil, errors.New("Disc number must be between 0 and 999.")
		}
		v := *f.DiscNo
		patch.DiscNo = &v
	}
	if f.Year != nil {
		count++
		if *f.Year > 9999 {
			return nil, errors.New("Year must be between 0 and 9999.")
		}
		v := *f.Year
		patch.Year = &v
	}
	if count == 0 {
		return nil, errors.New("Change at least one field before previewing or saving.")
	}
	return patch, nil
}

func curationText(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if len(v) > 200 {
		return "", fmt.Errorf("The %s value is too long (200 characters maximum).", field)
	}
	return v, nil
}

func validateCurationContentID(contentID string) error {
	id := strings.TrimSpace(contentID)
	if !strings.HasPrefix(id, "sha256:") || len(id) != len("sha256:")+64 {
		return errors.New("Select a library item first.")
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(id, "sha256:")); err != nil {
		return errors.New("The selected library item has an invalid content id.")
	}
	return nil
}

// handleLibraryCurationArtwork replaces or removes album artwork.
func (r *Router) handleLibraryCurationArtwork(ctx context.Context, reqJSON []byte) []byte {
	client := r.curation()
	if client == nil || !client.SupportsLibraryCuration() {
		return EncodeErrorCode("unsupported", errors.New(curationUnavailable(client)))
	}
	var req curationArtworkRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.curation.artwork request."))
	}
	if err := validateCurationContentID(req.ContentID); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	var image []byte
	if !req.Remove {
		path := strings.TrimSpace(req.LocalPath)
		if path == "" {
			return EncodeErrorCode("invalid_argument", errors.New("Choose an image file first."))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Could not read the selected image."))
		}
		if len(data) > curationArtworkMaxBytes {
			return EncodeErrorCode("invalid_argument", errors.New("Artwork must be 4 MiB or smaller."))
		}
		if _, ok := curationImageMime(data); !ok {
			return EncodeErrorCode("invalid_argument", errors.New("Artwork must be a JPEG, PNG or WebP image."))
		}
		image = data
	}
	resp, err := client.SetLibraryArtwork(ctx, &pbv1.SetLibraryArtworkRequest{
		Key:    &pbv1.LibraryKey{ContentId: strings.TrimSpace(req.ContentID)},
		Remove: req.Remove,
		Image:  image,
		Apply:  req.Apply,
	})
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not update the album artwork: %v", err))
	}
	if resp.GetApplied() && r.emitter != nil {
		r.emitter("library.updated", "{}")
	}
	return EncodeOK(map[string]any{
		"applied":    resp.GetApplied(),
		"changed":    resp.GetChanged(),
		"file_name":  resp.GetFileName(),
		"size_bytes": resp.GetSizeBytes(),
		"mime_type":  resp.GetMimeType(),
		"warnings":   resp.GetWarnings(),
	})
}

// curationImageMime validates artwork by magic bytes (never by extension).
func curationImageMime(data []byte) (string, bool) {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg", true
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", true
	}
	return "", false
}

// handleLibraryCurationDuplicates previews or merges duplicate groups.
func (r *Router) handleLibraryCurationDuplicates(ctx context.Context, reqJSON []byte) []byte {
	client := r.curation()
	if client == nil || !client.SupportsLibraryCuration() {
		return EncodeErrorCode("unsupported", errors.New(curationUnavailable(client)))
	}
	var req curationDuplicatesRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.curation.duplicates request."))
	}
	if req.Apply && !req.All && len(req.GroupIDs) == 0 {
		return EncodeErrorCode("invalid_argument", errors.New("Select at least one duplicate group to merge."))
	}
	if !req.Apply && !req.All && len(req.GroupIDs) == 0 {
		// Detection scans everything: a dry run always asks for the full plan.
		req.All = true
	}
	resp, err := client.MergeLibraryDuplicates(ctx, &pbv1.MergeLibraryDuplicatesRequest{
		Apply:              req.Apply,
		All:                req.All,
		GroupIds:           append([]string(nil), req.GroupIDs...),
		CanonicalContentId: strings.TrimSpace(req.CanonicalContentID),
	})
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not inspect duplicate groups: %v", err))
	}
	groups := make([]map[string]any, 0, len(resp.GetGroups()))
	for _, group := range resp.GetGroups() {
		members := make([]map[string]any, 0, len(group.GetMembers()))
		for _, member := range group.GetMembers() {
			members = append(members, map[string]any{
				"content_id": member.GetContentId(),
				"rel_path":   member.GetRelPath(),
				"indexed":    member.GetIndexed(),
				"canonical":  member.GetCanonical(),
				"deleted":    member.GetDeleted(),
				"pinned":     member.GetPinned(),
				"size_bytes": member.GetSizeBytes(),
				"quality":    member.GetQuality(),
			})
		}
		groups = append(groups, map[string]any{
			"group_id":             group.GetGroupId(),
			"kind":                 group.GetKind(),
			"canonical_content_id": group.GetCanonicalContentId(),
			"deletable":            group.GetDeletable(),
			"reason":               group.GetReason(),
			"reclaimable_bytes":    group.GetReclaimableBytes(),
			"members":              members,
		})
	}
	if resp.GetMerged() > 0 && r.emitter != nil {
		r.emitter("library.updated", "{}")
	}
	return EncodeOK(map[string]any{
		"groups_found":    resp.GetGroupsFound(),
		"groups":          groups,
		"merged":          resp.GetMerged(),
		"bytes_reclaimed": resp.GetBytesReclaimed(),
		"skipped":         resp.GetSkipped(),
		"warnings":        resp.GetWarnings(),
		"truncated":       resp.GetTruncated(),
	})
}
