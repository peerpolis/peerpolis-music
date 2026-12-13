package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 80: hashtag navigation commands.
//
// Every command is client-local: the tag index is derived from metadata already
// stored on this device (the MusicBrainz artist cache and local library rows).
// No gRPC, proto or core change is involved. Tag strings are validated and
// normalized in Go before any query runs; SQL never sees a raw tag.

const hashtagInvalidMessage = "That tag is not valid. Use 2 to 48 letters or digits after #."

type hashtagListRequest struct {
	Query  string `json:"q,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Sort   string `json:"sort,omitempty"`
}

type hashtagPageRequest struct {
	Tag    string   `json:"tag"`
	Limit  int      `json:"limit,omitempty"`
	Offset int      `json:"offset,omitempty"`
	Kinds  []string `json:"kinds,omitempty"`
}

type hashtagEntitiesRequest struct {
	Entities []library.HashtagEntityQuery `json:"entities"`
	Limit    int                          `json:"limit,omitempty"`
}

type hashtagRebuildRequest struct {
	Limit int  `json:"limit,omitempty"`
	Reset bool `json:"reset,omitempty"`
}

func clampHashtagPageLimit(limit int) int {
	if limit <= 0 {
		return library.HashtagDefaultPageLimit
	}
	if limit > library.HashtagMaxPageLimit {
		return library.HashtagMaxPageLimit
	}
	return limit
}

func clampHashtagListLimit(limit int) int {
	if limit <= 0 {
		return library.HashtagDefaultListLimit
	}
	if limit > library.HashtagMaxListLimit {
		return library.HashtagMaxListLimit
	}
	return limit
}

func clampHashtagOffset(offset int) int {
	if offset < 0 {
		return 0
	}
	if offset > library.HashtagMaxOffset {
		return library.HashtagMaxOffset
	}
	return offset
}

func decodeOptionalHashtagRequest(reqJSON []byte, method string, out any) error {
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return nil
	}
	if err := json.Unmarshal(trimmed, out); err != nil {
		return fmt.Errorf("invalid %s request: %w", method, err)
	}
	return nil
}

func hashtagError(err error) []byte {
	if errors.Is(err, library.ErrInvalidHashtag) {
		return EncodeErrorCode("invalid_tag", errors.New(hashtagInvalidMessage))
	}
	return EncodeError(err)
}

// handleLibraryHashtagsStatus reports index health for the startup driver.
func (r *Router) handleLibraryHashtagsStatus(ctx context.Context, store *library.HashtagStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.hashtags.status"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("hashtag store is not initialized"))
	}
	status, err := store.Status(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.hashtags.status: %w", err))
	}
	return EncodeOK(status)
}

// handleLibraryHashtagsList lists the tag vocabulary.
func (r *Router) handleLibraryHashtagsList(ctx context.Context, store *library.HashtagStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("hashtag store is not initialized"))
	}
	var req hashtagListRequest
	if err := decodeOptionalHashtagRequest(reqJSON, "library.hashtags.list", &req); err != nil {
		return EncodeError(err)
	}
	if len([]rune(strings.TrimSpace(req.Query))) > 64 {
		return EncodeErrorCode("invalid_argument", errors.New("The tag filter is too long."))
	}
	tags, total, err := store.ListHashtags(ctx, req.Query, req.Limit, clampHashtagOffset(req.Offset), req.Sort)
	if err != nil {
		return hashtagError(fmt.Errorf("library.hashtags.list: %w", err))
	}
	if tags == nil {
		tags = []library.HashtagSummary{}
	}
	sortBy := strings.ToLower(strings.TrimSpace(req.Sort))
	if sortBy != library.HashtagSortAlpha {
		sortBy = library.HashtagSortCount
	}
	return EncodeOK(map[string]any{
		"tags":   tags,
		"total":  total,
		"limit":  clampHashtagListLimit(req.Limit),
		"offset": clampHashtagOffset(req.Offset),
		"sort":   sortBy,
	})
}

// handleLibraryHashtagsPage resolves one tag into artists, albums and tracks.
func (r *Router) handleLibraryHashtagsPage(ctx context.Context, store *library.HashtagStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("hashtag store is not initialized"))
	}
	var req hashtagPageRequest
	if err := decodeOptionalHashtagRequest(reqJSON, "library.hashtags.page", &req); err != nil {
		return EncodeError(err)
	}
	if strings.TrimSpace(req.Tag) == "" {
		return EncodeErrorCode("invalid_tag", errors.New(hashtagInvalidMessage))
	}
	if len([]rune(strings.TrimSpace(req.Tag))) > 128 {
		return EncodeErrorCode("invalid_tag", errors.New(hashtagInvalidMessage))
	}
	for _, kind := range req.Kinds {
		normalized := strings.ToLower(strings.TrimSpace(kind))
		if normalized != library.HashtagKindArtist &&
			normalized != library.HashtagKindAlbum &&
			normalized != library.HashtagKindTrack {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("unknown entity kind %q.", kind))
		}
	}
	page, err := store.Page(ctx, req.Tag, req.Kinds, clampHashtagPageLimit(req.Limit), clampHashtagOffset(req.Offset))
	if err != nil {
		return hashtagError(fmt.Errorf("library.hashtags.page: %w", err))
	}
	return EncodeOK(page)
}

// handleLibraryHashtagsForEntities returns chips for the entities on screen,
// indexing missing/stale ones on demand (bounded and idempotent).
func (r *Router) handleLibraryHashtagsForEntities(ctx context.Context, store *library.HashtagStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("hashtag store is not initialized"))
	}
	var req hashtagEntitiesRequest
	if err := decodeOptionalHashtagRequest(reqJSON, "library.hashtags.forEntities", &req); err != nil {
		return EncodeError(err)
	}
	if len(req.Entities) > library.HashtagMaxEntityBatch {
		return EncodeErrorCode("invalid_argument",
			fmt.Errorf("At most %d entities are allowed per request.", library.HashtagMaxEntityBatch))
	}
	for i := range req.Entities {
		if len([]rune(req.Entities[i].ID)) > 128 ||
			len([]rune(req.Entities[i].Title)) > 512 ||
			len([]rune(req.Entities[i].ArtistName)) > 256 ||
			len([]rune(req.Entities[i].AlbumTitle)) > 512 ||
			len([]rune(req.Entities[i].CoverPath)) > 1024 {
			return EncodeErrorCode("invalid_argument", errors.New("An entity field is too long."))
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = library.HashtagDefaultTagsPerEntity
	}
	if limit > library.HashtagMaxTagsPerEntity {
		limit = library.HashtagMaxTagsPerEntity
	}
	entities, err := store.HashtagsForEntities(ctx, req.Entities, limit)
	if err != nil {
		return EncodeError(fmt.Errorf("library.hashtags.forEntities: %w", err))
	}
	if entities == nil {
		entities = []library.HashtagEntityTags{}
	}
	return EncodeOK(map[string]any{"entities": entities})
}

// handleLibraryHashtagsRebuild advances the derived index by one bounded batch.
func (r *Router) handleLibraryHashtagsRebuild(ctx context.Context, store *library.HashtagStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("hashtag store is not initialized"))
	}
	var req hashtagRebuildRequest
	if err := decodeOptionalHashtagRequest(reqJSON, "library.hashtags.rebuild", &req); err != nil {
		return EncodeError(err)
	}
	report, err := store.Rebuild(ctx, req.Limit, req.Reset)
	if err != nil {
		return EncodeError(fmt.Errorf("library.hashtags.rebuild: %w", err))
	}
	if report.Processed > 0 && r.emitter != nil {
		r.Emit("hashtags.indexed", report)
	}
	return EncodeOK(report)
}
