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

// UI Milestone 65 command handlers. Smart playlists, folders and ratings are
// client-local: they never touch the daemon, the metadata aggregator or the
// network. The handlers only validate the envelope, map typed errors to stable
// codes and emit one library.updated event when something changed.

const saveQueueMaxTracks = 5000

type smartPlaylistCreateRequest struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	FolderID    string             `json:"folder_id"`
	Rules       library.SmartRules `json:"rules"`
}

type smartPlaylistUpdateRequest struct {
	PlaylistID  string             `json:"playlist_id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	FolderID    *string            `json:"folder_id"`
	Rules       library.SmartRules `json:"rules"`
}

type smartPlaylistMaterializeRequest struct {
	PlaylistID string `json:"playlist_id"`
	Name       string `json:"name"`
}

type smartPlaylistRulesResponse struct {
	Playlist library.PlaylistSummary `json:"playlist"`
	Rules    library.SmartRules      `json:"rules"`
}

type smartPlaylistInfo struct {
	Rules   library.SmartRules   `json:"rules"`
	Preview library.SmartPreview `json:"preview"`
}

type playlistFoldersResponse struct {
	Folders []library.PlaylistFolder `json:"folders"`
}

type playlistFolderCreateRequest struct {
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
}

type playlistFolderRenameRequest struct {
	FolderID string `json:"folder_id"`
	Name     string `json:"name"`
}

type playlistFolderMoveRequest struct {
	FolderID string `json:"folder_id"`
	ParentID string `json:"parent_id"`
	Position int    `json:"position"`
}

type playlistFolderDeleteRequest struct {
	FolderID string `json:"folder_id"`
}

type playlistMoveRequest struct {
	PlaylistID string `json:"playlist_id"`
	FolderID   string `json:"folder_id"`
}

type trackRatingRequest struct {
	TrackKey string `json:"track_key"`
	Rating   *int   `json:"rating,omitempty"`
}

type trackRatingResponse struct {
	TrackKey string `json:"track_key"`
	Rating   int    `json:"rating"`
}

type saveQueueRequest struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	FolderID    string                 `json:"folder_id"`
	Tracks      []library.LibraryTrack `json:"tracks"`
}

type saveQueueResponse struct {
	PlaylistID      string `json:"playlist_id"`
	PlaylistCreated bool   `json:"playlist_created"`
	Added           int    `json:"added"`
	Duplicates      int    `json:"duplicates"`
}

func encodeSmartCommandError(prefix string, err error) []byte {
	if code := library.SmartErrorCode(err); code != "" {
		return EncodeErrorCode(code, err)
	}
	var importErr *library.ImportError
	if errors.As(err, &importErr) {
		return EncodeErrorCode(importErr.Code, importErr)
	}
	return EncodeError(fmt.Errorf("%s: %w", prefix, err))
}

func decodeSmartRules(body []byte) (library.SmartRules, error) {
	trimmed := bytes.TrimSpace(body)
	var wrapper struct {
		Rules *library.SmartRules `json:"rules"`
	}
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return library.SmartRules{}, err
		}
	}
	if wrapper.Rules != nil {
		return *wrapper.Rules, nil
	}
	var direct library.SmartRules
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &direct); err != nil {
			return library.SmartRules{}, err
		}
	}
	return direct, nil
}

func (r *Router) handleLibraryPlaylistsSmartPreview(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	rules, err := decodeSmartRules(reqJSON)
	if err != nil {
		return EncodeErrorCode("invalid_rule", errors.New("The smart playlist rules are invalid."))
	}
	preview, err := libStore.PreviewSmartRules(ctx, rules)
	if err != nil {
		return encodeSmartCommandError("library.playlists.smart.preview", err)
	}
	return EncodeOK(preview)
}

func (r *Router) handleLibraryPlaylistsSmartCreate(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req smartPlaylistCreateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_rule", errors.New("The smart playlist request is invalid."))
	}
	playlist, err := libStore.CreateSmartPlaylist(ctx, req.Name, req.Description, req.FolderID, req.Rules)
	if err != nil {
		return encodeSmartCommandError("library.playlists.smart.create", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": playlist.ID})
	return EncodeOK(playlist)
}

func (r *Router) handleLibraryPlaylistsSmartUpdate(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req smartPlaylistUpdateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_rule", errors.New("The smart playlist request is invalid."))
	}
	if strings.TrimSpace(req.PlaylistID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("playlist_id is required."))
	}
	playlist, err := libStore.UpdateSmartPlaylist(ctx, req.PlaylistID, req.Name, req.Description, req.FolderID, req.Rules)
	if err != nil {
		return encodeSmartCommandError("library.playlists.smart.update", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": playlist.ID})
	return EncodeOK(playlist)
}

func (r *Router) handleLibraryPlaylistsSmartGet(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.smart.get request: %w", err))
	}
	rules, playlist, err := libStore.GetSmartPlaylistRules(ctx, req.resolvedID())
	if err != nil {
		return encodeSmartCommandError("library.playlists.smart.get", err)
	}
	return EncodeOK(smartPlaylistRulesResponse{Playlist: playlist, Rules: rules})
}

func (r *Router) handleLibraryPlaylistsSmartMaterialize(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req smartPlaylistMaterializeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The copy request is invalid."))
	}
	result, err := libStore.MaterializeSmartPlaylist(ctx, req.PlaylistID, req.Name)
	if err != nil {
		return encodeSmartCommandError("library.playlists.smart.materialize", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": result.PlaylistID})
	return EncodeOK(result)
}

func (r *Router) handleLibraryPlaylistsFoldersList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.folders.list"); err != nil {
		return EncodeError(err)
	}
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	folders, err := libStore.ListPlaylistFolders(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.folders.list: %w", err))
	}
	if folders == nil {
		folders = []library.PlaylistFolder{}
	}
	return EncodeOK(playlistFoldersResponse{Folders: folders})
}

func (r *Router) handleLibraryPlaylistsFoldersCreate(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req playlistFolderCreateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The folder request is invalid."))
	}
	folder, err := libStore.CreatePlaylistFolder(ctx, req.Name, req.ParentID)
	if err != nil {
		return encodeSmartCommandError("library.folders.create", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "folder_id": folder.ID})
	return EncodeOK(folder)
}

func (r *Router) handleLibraryPlaylistsFoldersRename(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req playlistFolderRenameRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The folder request is invalid."))
	}
	folder, err := libStore.RenamePlaylistFolder(ctx, req.FolderID, req.Name)
	if err != nil {
		return encodeSmartCommandError("library.folders.rename", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "folder_id": folder.ID})
	return EncodeOK(folder)
}

func (r *Router) handleLibraryPlaylistsFoldersMove(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req playlistFolderMoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The folder request is invalid."))
	}
	folder, err := libStore.MovePlaylistFolder(ctx, req.FolderID, req.ParentID, req.Position)
	if err != nil {
		return encodeSmartCommandError("library.folders.move", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "folder_id": folder.ID})
	return EncodeOK(folder)
}

func (r *Router) handleLibraryPlaylistsFoldersDelete(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req playlistFolderDeleteRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The folder request is invalid."))
	}
	if err := libStore.DeletePlaylistFolder(ctx, req.FolderID); err != nil {
		return encodeSmartCommandError("library.folders.delete", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "folder_id": strings.TrimSpace(req.FolderID)})
	return EncodeOK(map[string]any{"deleted": true})
}

func (r *Router) handleLibraryPlaylistsMove(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req playlistMoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The playlist move request is invalid."))
	}
	if strings.TrimSpace(req.PlaylistID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("playlist_id is required."))
	}
	if err := libStore.MovePlaylistToFolder(ctx, req.PlaylistID, req.FolderID); err != nil {
		return encodeSmartCommandError("library.playlists.move", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": strings.TrimSpace(req.PlaylistID)})
	return EncodeOK(map[string]any{"playlist_id": strings.TrimSpace(req.PlaylistID), "folder_id": strings.TrimSpace(req.FolderID)})
}

func (r *Router) handleLibraryRatingsGet(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req trackRatingRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The rating request is invalid."))
	}
	key := strings.TrimSpace(req.TrackKey)
	if key == "" {
		return EncodeErrorCode("invalid_argument", errors.New("track_key is required."))
	}
	rating, err := libStore.GetTrackRating(ctx, key)
	if err != nil {
		return EncodeError(fmt.Errorf("library.ratings.get: %w", err))
	}
	return EncodeOK(trackRatingResponse{TrackKey: key, Rating: rating})
}

func (r *Router) handleLibraryRatingsSet(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req trackRatingRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The rating request is invalid."))
	}
	key := strings.TrimSpace(req.TrackKey)
	if key == "" {
		return EncodeErrorCode("invalid_argument", errors.New("track_key is required."))
	}
	if req.Rating == nil {
		return EncodeErrorCode("invalid_argument", errors.New("rating is required."))
	}
	rating, err := libStore.SetTrackRating(ctx, key, *req.Rating)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Choose a rating from 0 to 5 stars."))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "ratings", "track_key": key})
	return EncodeOK(trackRatingResponse{TrackKey: key, Rating: rating})
}

func (r *Router) handlePlaybackQueueSaveAsPlaylist(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req saveQueueRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The queue snapshot is invalid."))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Give the playlist a name."))
	}
	if len(req.Tracks) == 0 {
		return EncodeErrorCode("queue_empty", errors.New("Your queue is empty. Queue something first."))
	}
	if len(req.Tracks) > saveQueueMaxTracks {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("Only the first %d tracks are saved.", saveQueueMaxTracks))
	}
	result, err := libStore.ImportPlaylistTracks(ctx, library.PlaylistImportTarget{
		NewName:  name,
		FolderID: req.FolderID,
	}, req.Tracks)
	if err != nil {
		return encodeSmartCommandError("playback.queue.saveAsPlaylist", err)
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": result.PlaylistID})
	return EncodeOK(saveQueueResponse{
		PlaylistID:      result.PlaylistID,
		PlaylistCreated: result.PlaylistCreated,
		Added:           result.Added,
		Duplicates:      result.DuplicatesInPlaylist,
	})
}
