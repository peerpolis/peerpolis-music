package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 65: playlist folders. Filesystem folders are deliberately not
// modelled; the client library is catalog-based and the only path table is the
// daemon-owned mirror. These folders organise playlists only.

const (
	PlaylistFolderMaxDepth = 4
	PlaylistFolderMaxName  = 80
)

// PlaylistFolder is one node of the playlist folder tree.
type PlaylistFolder struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ParentID      string `json:"parent_id,omitempty"`
	Position      int    `json:"position"`
	CreatedAtUnix int64  `json:"created_at_unix"`
	UpdatedAtUnix int64  `json:"updated_at_unix"`
}

func (s *LibraryStore) ListPlaylistFolders(ctx context.Context) ([]PlaylistFolder, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, name, COALESCE(parent_id, ''), position, created_at_unix, updated_at_unix
		   FROM playlist_folders
		  ORDER BY COALESCE(parent_id, ''), position ASC, name COLLATE NOCASE ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list playlist folders: %w", err)
	}
	defer rows.Close()

	out := make([]PlaylistFolder, 0)
	for rows.Next() {
		var f PlaylistFolder
		if err := rows.Scan(&f.ID, &f.Name, &f.ParentID, &f.Position, &f.CreatedAtUnix, &f.UpdatedAtUnix); err != nil {
			return nil, fmt.Errorf("scan playlist folder: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *LibraryStore) CreatePlaylistFolder(ctx context.Context, name, parentID string) (PlaylistFolder, error) {
	ctx = defaultCtx(ctx)
	trimmedName, err := normalizeFolderName(name)
	if err != nil {
		return PlaylistFolder{}, err
	}
	parent, err := s.normalizeFolderID(ctx, parentID)
	if err != nil {
		return PlaylistFolder{}, err
	}
	if parent != "" {
		depth, err := s.folderDepth(ctx, parent)
		if err != nil {
			return PlaylistFolder{}, err
		}
		if depth+1 > PlaylistFolderMaxDepth {
			return PlaylistFolder{}, smartErrorf("folder_depth_exceeded", "Folders can be nested up to %d levels.", PlaylistFolderMaxDepth)
		}
	}
	taken, err := s.folderNameTaken(ctx, parent, trimmedName, "")
	if err != nil {
		return PlaylistFolder{}, err
	}
	if taken {
		return PlaylistFolder{}, smartErrorf("folder_name_taken", "A folder with that name already exists here.")
	}

	var nextPos int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position) + 1, 0) FROM playlist_folders WHERE COALESCE(parent_id, '') = ?`,
		parent,
	).Scan(&nextPos); err != nil {
		return PlaylistFolder{}, fmt.Errorf("next playlist folder position: %w", err)
	}

	nowUnix := s.now().UTC().Unix()
	id := newUUID()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO playlist_folders (id, name, parent_id, position, created_at_unix, updated_at_unix)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id, trimmedName, parentArg, nextPos, nowUnix, nowUnix,
	); err != nil {
		return PlaylistFolder{}, fmt.Errorf("create playlist folder: %w", err)
	}
	return PlaylistFolder{
		ID:            id,
		Name:          trimmedName,
		ParentID:      parent,
		Position:      nextPos,
		CreatedAtUnix: nowUnix,
		UpdatedAtUnix: nowUnix,
	}, nil
}

func (s *LibraryStore) RenamePlaylistFolder(ctx context.Context, folderID, name string) (PlaylistFolder, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(folderID)
	if id == "" {
		return PlaylistFolder{}, errors.New("folder_id must not be empty")
	}
	current, err := s.getPlaylistFolder(ctx, id)
	if err != nil {
		return PlaylistFolder{}, err
	}
	trimmedName, err := normalizeFolderName(name)
	if err != nil {
		return PlaylistFolder{}, err
	}
	taken, err := s.folderNameTaken(ctx, current.ParentID, trimmedName, id)
	if err != nil {
		return PlaylistFolder{}, err
	}
	if taken {
		return PlaylistFolder{}, smartErrorf("folder_name_taken", "A folder with that name already exists here.")
	}
	if _, err := s.db.SQL().ExecContext(ctx,
		`UPDATE playlist_folders SET name = ?, updated_at_unix = ? WHERE id = ?`,
		trimmedName, s.now().UTC().Unix(), id,
	); err != nil {
		return PlaylistFolder{}, fmt.Errorf("rename playlist folder: %w", err)
	}
	current.Name = trimmedName
	current.UpdatedAtUnix = s.now().UTC().Unix()
	return current, nil
}

func (s *LibraryStore) MovePlaylistFolder(ctx context.Context, folderID, parentID string, position int) (PlaylistFolder, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(folderID)
	if id == "" {
		return PlaylistFolder{}, errors.New("folder_id must not be empty")
	}
	current, err := s.getPlaylistFolder(ctx, id)
	if err != nil {
		return PlaylistFolder{}, err
	}
	parent, err := s.normalizeFolderID(ctx, parentID)
	if err != nil {
		return PlaylistFolder{}, err
	}
	if parent != "" {
		cycle, err := s.folderIsDescendant(ctx, id, parent)
		if err != nil {
			return PlaylistFolder{}, err
		}
		if cycle {
			return PlaylistFolder{}, smartErrorf("folder_cycle", "A folder can\u2019t be moved inside itself.")
		}
		depth, err := s.folderDepth(ctx, parent)
		if err != nil {
			return PlaylistFolder{}, err
		}
		height, err := s.folderSubtreeHeight(ctx, id)
		if err != nil {
			return PlaylistFolder{}, err
		}
		if depth+1+height > PlaylistFolderMaxDepth {
			return PlaylistFolder{}, smartErrorf("folder_depth_exceeded", "Folders can be nested up to %d levels.", PlaylistFolderMaxDepth)
		}
	}
	if parent == current.ParentID {
		// No-op move; still persist the requested order below.
	} else {
		taken, err := s.folderNameTaken(ctx, parent, current.Name, id)
		if err != nil {
			return PlaylistFolder{}, err
		}
		if taken {
			return PlaylistFolder{}, smartErrorf("folder_name_taken", "A folder with that name already exists here.")
		}
	}

	if position < 0 {
		position = 0
	}
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	if _, err := s.db.SQL().ExecContext(ctx,
		`UPDATE playlist_folders SET parent_id = ?, position = ?, updated_at_unix = ? WHERE id = ?`,
		parentArg, position, s.now().UTC().Unix(), id,
	); err != nil {
		return PlaylistFolder{}, fmt.Errorf("move playlist folder: %w", err)
	}
	current.ParentID = parent
	current.Position = position
	current.UpdatedAtUnix = s.now().UTC().Unix()
	return current, nil
}

// DeletePlaylistFolder never deletes playlists: the foreign keys re-parent the
// direct child folders and playlists to the root.
func (s *LibraryStore) DeletePlaylistFolder(ctx context.Context, folderID string) error {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(folderID)
	if id == "" {
		return errors.New("folder_id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM playlist_folders WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete playlist folder: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("playlist folder %q not found", id)
	}
	return nil
}

// MovePlaylistToFolder assigns a playlist to a folder ("" means the root).
func (s *LibraryStore) MovePlaylistToFolder(ctx context.Context, playlistID, folderID string) error {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return errors.New("playlist_id must not be empty")
	}
	folder, err := s.normalizeFolderID(ctx, folderID)
	if err != nil {
		return err
	}
	var folderArg any
	if folder != "" {
		folderArg = folder
	}
	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE playlists SET folder_id = ?, updated_at_unix = ? WHERE id = ?`,
		folderArg, s.now().UTC().Unix(), id,
	)
	if err != nil {
		return fmt.Errorf("move playlist: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("playlist %q not found", id)
	}
	return nil
}

func (s *LibraryStore) getPlaylistFolder(ctx context.Context, folderID string) (PlaylistFolder, error) {
	ctx = defaultCtx(ctx)
	var f PlaylistFolder
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT id, name, COALESCE(parent_id, ''), position, created_at_unix, updated_at_unix
		   FROM playlist_folders WHERE id = ? LIMIT 1`, strings.TrimSpace(folderID),
	).Scan(&f.ID, &f.Name, &f.ParentID, &f.Position, &f.CreatedAtUnix, &f.UpdatedAtUnix)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaylistFolder{}, smartErrorf("folder_not_found", "That folder no longer exists. Refresh and try again.")
	}
	if err != nil {
		return PlaylistFolder{}, fmt.Errorf("get playlist folder: %w", err)
	}
	return f, nil
}

func (s *LibraryStore) normalizeFolderID(ctx context.Context, folderID string) (string, error) {
	id := strings.TrimSpace(folderID)
	if id == "" {
		return "", nil
	}
	if _, err := s.getPlaylistFolder(ctx, id); err != nil {
		return "", err
	}
	return id, nil
}

func (s *LibraryStore) folderNameTaken(ctx context.Context, parentID, name, excludeID string) (bool, error) {
	ctx = defaultCtx(ctx)
	var count int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM playlist_folders
		  WHERE COALESCE(parent_id, '') = COALESCE(?, '')
		    AND lower(name) = lower(?)
		    AND id <> ?`,
		parentID, name, excludeID,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("check playlist folder name: %w", err)
	}
	return count > 0, nil
}

// folderDepth returns 1 for a root folder, 2 for its child, and so on.
func (s *LibraryStore) folderDepth(ctx context.Context, folderID string) (int, error) {
	ctx = defaultCtx(ctx)
	var depth int
	err := s.db.SQL().QueryRowContext(ctx, `
		WITH RECURSIVE chain(id, parent_id, depth) AS (
		    SELECT id, parent_id, 1 FROM playlist_folders WHERE id = ?
		    UNION ALL
		    SELECT f.id, f.parent_id, chain.depth + 1
		      FROM playlist_folders f JOIN chain ON f.id = chain.parent_id
		     WHERE chain.depth < 64
		)
		SELECT COALESCE(MAX(depth), 0) FROM chain`, strings.TrimSpace(folderID),
	).Scan(&depth)
	if err != nil {
		return 0, fmt.Errorf("measure playlist folder depth: %w", err)
	}
	return depth, nil
}

// folderSubtreeHeight returns 0 for a leaf folder and the number of levels
// below it otherwise.
func (s *LibraryStore) folderSubtreeHeight(ctx context.Context, folderID string) (int, error) {
	ctx = defaultCtx(ctx)
	var height int
	err := s.db.SQL().QueryRowContext(ctx, `
		WITH RECURSIVE tree(id, depth) AS (
		    SELECT id, 0 FROM playlist_folders WHERE id = ?
		    UNION ALL
		    SELECT f.id, tree.depth + 1
		      FROM playlist_folders f JOIN tree ON f.parent_id = tree.id
		     WHERE tree.depth < 64
		)
		SELECT COALESCE(MAX(depth), 0) FROM tree`, strings.TrimSpace(folderID),
	).Scan(&height)
	if err != nil {
		return 0, fmt.Errorf("measure playlist folder subtree: %w", err)
	}
	return height, nil
}

// folderIsDescendant reports whether candidate is ancestor itself or below it.
func (s *LibraryStore) folderIsDescendant(ctx context.Context, ancestorID, candidateID string) (bool, error) {
	ctx = defaultCtx(ctx)
	var count int
	err := s.db.SQL().QueryRowContext(ctx, `
		WITH RECURSIVE chain(id, parent_id, depth) AS (
		    SELECT id, parent_id, 1 FROM playlist_folders WHERE id = ?
		    UNION ALL
		    SELECT f.id, f.parent_id, chain.depth + 1
		      FROM playlist_folders f JOIN chain ON f.id = chain.parent_id
		     WHERE chain.depth < 64
		)
		SELECT COUNT(1) FROM chain WHERE id = ?`, strings.TrimSpace(candidateID), strings.TrimSpace(ancestorID),
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check playlist folder cycle: %w", err)
	}
	return count > 0, nil
}

func normalizeFolderName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("folder name must not be empty")
	}
	if len([]rune(trimmed)) > PlaylistFolderMaxName {
		return "", fmt.Errorf("folder name must be at most %d characters", PlaylistFolderMaxName)
	}
	return trimmed, nil
}
