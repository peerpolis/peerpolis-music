package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 69: save a playlist export to a user-chosen path.
//
// The export content comes from library.ExportPlaylist (the same single source
// of truth used by library.playlists.export), so an M3U8/JSON file saved here is
// byte-identical to the previewed content. The target path is validated, never
// overwritten, written atomically and never echoed back.

const playlistExportSaveMaxRequestBytes = 16 << 10

var (
	errExportFileExists = errors.New("export target exists")
	errExportUnsafePath = errors.New("unsafe export path")
)

type playlistExportSaveRequest struct {
	PlaylistID string `json:"playlist_id"`
	Format     string `json:"format"`
	Path       string `json:"path"`
}

func (r *Router) handleLibraryPlaylistsExportSave(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	if len(reqJSON) > playlistExportSaveMaxRequestBytes {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.playlists.exportSave request."))
	}
	var req playlistExportSaveRequest
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(reqJSON))), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.playlists.exportSave request."))
	}
	req.PlaylistID = strings.TrimSpace(req.PlaylistID)
	req.Format = strings.TrimSpace(req.Format)
	if req.PlaylistID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Choose a playlist to export."))
	}
	if _, err := libStore.GetPlaylist(ctx, req.PlaylistID); err != nil {
		return EncodeErrorCode("playlist_not_found", errors.New("That playlist no longer exists. Refresh the library and try again."))
	}
	export, err := libStore.ExportPlaylist(ctx, req.PlaylistID, req.Format)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.exportSave: %w", err))
	}
	if len(export.Content) > library.ImportMaxExportBytes {
		return EncodeErrorCode("file_too_large", errors.New("That playlist export is larger than 16 MiB. Export a smaller playlist."))
	}
	cleanPath, pathErr := validateExportSavePath(req.Path)
	if pathErr != nil {
		if errors.Is(pathErr, errExportFileExists) {
			return EncodeErrorCode("file_exists", errors.New("A file with that name already exists. Choose another name."))
		}
		return EncodeErrorCode("unsafe_path", errors.New("That location can't be used. Choose a normal folder."))
	}
	if err := writeExportFile(cleanPath, []byte(export.Content)); err != nil {
		if errors.Is(err, errExportFileExists) {
			return EncodeErrorCode("file_exists", errors.New("A file with that name already exists. Choose another name."))
		}
		if errors.Is(err, errExportUnsafePath) {
			return EncodeErrorCode("unsafe_path", errors.New("That location can't be used. Choose a normal folder."))
		}
		return EncodeErrorCode("save_failed", errors.New("We couldn't save the export. Check free space and try again."))
	}
	return EncodeOK(map[string]any{
		"playlist_id": export.PlaylistID,
		"format":      export.Format,
		"filename":    filepath.Base(cleanPath),
		"bytes":       len(export.Content),
	})
}

func validateExportSavePath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !filepath.IsAbs(raw) {
		return "", fmt.Errorf("%w: path must be absolute", errExportUnsafePath)
	}
	clean := filepath.Clean(raw)
	if clean == string(filepath.Separator) || clean == "." {
		return "", fmt.Errorf("%w: invalid target", errExportUnsafePath)
	}
	if info, err := os.Lstat(clean); err == nil {
		if info.IsDir() {
			return "", fmt.Errorf("%w: target is a directory", errExportUnsafePath)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: target is a symlink", errExportUnsafePath)
		}
		return "", errExportFileExists
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("%w: target cannot be inspected", errExportUnsafePath)
	}
	dir := filepath.Dir(clean)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: parent directory does not exist", errExportUnsafePath)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("%w: cannot resolve parent directory", errExportUnsafePath)
	}
	if resolved != dir {
		return "", fmt.Errorf("%w: parent directory is a symlink", errExportUnsafePath)
	}
	return clean, nil
}

func writeExportFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".peerpolis-export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Re-check right before the rename: never overwrite an existing file.
	if _, err := os.Lstat(path); err == nil {
		return errExportFileExists
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpPath, path)
}
