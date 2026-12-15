package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// UI Milestone 75: keyset-paginated reads for the derived offline inventory.
//
// Every query below is strictly ordered by lower(artist), lower(title),
// track_key and filtered with a strict ">" predicate, so pages can be merged
// without OFFSET and without skipping rows. No query returns a path to the
// caller's JSON; paths are used only to verify local presence.

const offlinePinInventoryColumns = `pin_id, scope_type, scope_id, track_key, recording_mbid,
	title, artist, album, group_id, pieces_root,
	local_path, root_path, size_bytes, status, last_error, pinned_at,
	pin_kind, daemon_pin_id, content_id, rel_path, library_state, library_verified_at,
	origin_provider_kind, origin_provider_name, origin_delivery,
	origin_debrid_provider, origin_source_label, origin_release_title,
	origin_group_name, origin_info_hash, codec, bitrate_kbps,
	sample_rate_hz, bit_depth, channels`

type offlinePinScanner interface {
	Scan(dest ...any) error
}

func scanOfflinePinInventoryRow(sc offlinePinScanner) (OfflinePin, error) {
	var p OfflinePin
	err := sc.Scan(
		&p.PinID, &p.ScopeType, &p.ScopeID, &p.TrackKey, &p.RecordingMBID,
		&p.Title, &p.Artist, &p.Album, &p.GroupID, &p.PiecesRoot,
		&p.LocalPath, &p.RootPath, &p.SizeBytes, &p.Status, &p.LastError, &p.PinnedAt,
		&p.PinKind, &p.DaemonPinID, &p.ContentID, &p.RelPath, &p.LibraryState,
		&p.LibraryVerifiedAt,
		&p.OriginProviderKind, &p.OriginProviderName, &p.OriginDelivery,
		&p.OriginDebridProvider, &p.OriginSourceLabel, &p.OriginReleaseTitle,
		&p.OriginGroupName, &p.OriginInfoHash, &p.Codec, &p.BitrateKbps,
		&p.SampleRateHz, &p.BitDepth, &p.Channels,
	)
	return p, err
}

// ListPinsAfter returns up to limit pins strictly after cursor in the inventory
// ordering. It is the page primitive for the "this device" projection.
func (s *OfflinePinStore) ListPinsAfter(ctx context.Context, cursor OfflineSortKey, limit int) ([]OfflinePin, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("offline pin store is not initialized")
	}
	if limit <= 0 {
		return nil, errors.New("offline pin page limit must be positive")
	}

	// No status predicate: the table only contains inventory candidates, and
	// omitting it lets SQLite walk idx_offline_pins_sort in order (no sort pass).
	query := `SELECT ` + offlinePinInventoryColumns + ` FROM offline_pins WHERE 1 = 1`
	args := make([]any, 0, 7)
	if !cursor.IsZero() {
		query += ` AND (lower(artist), lower(title), track_key) > (?, ?, ?)`
		args = append(args, cursor.Artist, cursor.Title, cursor.TrackKey)
	}
	query += ` ORDER BY lower(artist), lower(title), track_key LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list offline pins page: %w", err)
	}
	defer rows.Close()

	out := make([]OfflinePin, 0, limit)
	for rows.Next() {
		p, err := scanOfflinePinInventoryRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan offline pin page: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListPinsByTrack returns every pin row that identifies the same track. It is
// the inspector primitive and deliberately not LIMIT 1: several sources may have
// produced a local file for one recording.
func (s *OfflinePinStore) ListPinsByTrack(ctx context.Context, trackKey, recordingMBID, artist, title string, limit int) ([]OfflinePin, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("offline pin store is not initialized")
	}
	if limit <= 0 {
		return nil, errors.New("offline pin limit must be positive")
	}
	trackKey = strings.TrimSpace(trackKey)
	recordingMBID = strings.TrimSpace(recordingMBID)
	nameKey := CanonicalTrackKey("", artist, title)

	query := `SELECT ` + offlinePinInventoryColumns + ` FROM offline_pins
	          WHERE track_key = ?
	             OR (? != '' AND recording_mbid = ?)
	             OR (track_key = ? AND ? != 'track:|')`
	rows, err := s.db.SQL().QueryContext(ctx, query,
		trackKey, recordingMBID, recordingMBID, nameKey, nameKey)
	if err != nil {
		return nil, fmt.Errorf("list pins by track: %w", err)
	}
	defer rows.Close()

	out := make([]OfflinePin, 0, 8)
	for rows.Next() {
		if len(out) >= limit {
			break
		}
		p, err := scanOfflinePinInventoryRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan pin by track: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPinByID looks a single pin up by pin id. It is used only to attribute an
// active playback candidate ("offline:<pin_id>") to a local file.
func (s *OfflinePinStore) GetPinByID(ctx context.Context, pinID string) (OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return OfflinePin{}, false, errors.New("offline pin store is not initialized")
	}
	pinID = strings.TrimSpace(pinID)
	if pinID == "" {
		return OfflinePin{}, false, nil
	}
	row := s.db.SQL().QueryRowContext(ctx,
		`SELECT `+offlinePinInventoryColumns+` FROM offline_pins WHERE pin_id = ? LIMIT 1`, pinID)
	p, err := scanOfflinePinInventoryRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return OfflinePin{}, false, nil
	}
	if err != nil {
		return OfflinePin{}, false, fmt.Errorf("get pin by id: %w", err)
	}
	return p, true, nil
}

// MirrorInventoryRow is one (track, mirrored file) pair of the local mirror.
type MirrorInventoryRow struct {
	TrackKey       string
	ContentID      string
	SizeBytes      int64
	PinKind        string
	State          string
	Artist         string
	Album          string
	Title          string
	DaemonPinID    string
	LastVerifiedAt int64
	LocalPath      string
}

const mirrorInventorySelect = `SELECT r.track_key, i.content_id, i.size_bytes,
	i.pin_kind, i.state, i.artist, i.album, i.title, i.daemon_pin_id,
	i.last_verified_at, i.local_path
	FROM library_mirror_refs r
	JOIN library_mirror_items i ON i.content_id = r.content_id`

type mirrorInventoryScanner interface {
	Scan(dest ...any) error
}

func scanMirrorInventoryRow(sc mirrorInventoryScanner) (MirrorInventoryRow, error) {
	var row MirrorInventoryRow
	err := sc.Scan(
		&row.TrackKey, &row.ContentID, &row.SizeBytes, &row.PinKind, &row.State,
		&row.Artist, &row.Album, &row.Title, &row.DaemonPinID, &row.LastVerifiedAt,
		&row.LocalPath,
	)
	return row, err
}

// ListMirrorRefsAfter returns up to limit mirrored files strictly after cursor.
func (s *MirrorStore) ListMirrorRefsAfter(ctx context.Context, cursor OfflineSortKey, limit int) ([]MirrorInventoryRow, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("mirror store is not initialized")
	}
	if limit <= 0 {
		return nil, errors.New("mirror page limit must be positive")
	}
	query := mirrorInventorySelect + ` WHERE 1 = 1`
	args := make([]any, 0, 7)
	if !cursor.IsZero() {
		query += ` AND (lower(i.artist), lower(i.title), r.track_key) > (?, ?, ?)`
		args = append(args, cursor.Artist, cursor.Title, cursor.TrackKey)
	}
	query += ` ORDER BY lower(i.artist), lower(i.title), r.track_key LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list mirror refs page: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorInventoryRow, 0, limit)
	for rows.Next() {
		row, err := scanMirrorInventoryRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mirror ref page: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListMirrorRefsByTrackKeys returns mirrored files for a bounded set of tracks.
func (s *MirrorStore) ListMirrorRefsByTrackKeys(ctx context.Context, trackKeys []string, limit int) ([]MirrorInventoryRow, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("mirror store is not initialized")
	}
	if limit <= 0 {
		return nil, errors.New("mirror limit must be positive")
	}
	keys := make([]string, 0, len(trackKeys))
	seen := make(map[string]bool, len(trackKeys))
	for _, key := range trackKeys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	query := mirrorInventorySelect + ` WHERE r.track_key IN (` + placeholders + `)
		ORDER BY i.last_verified_at DESC, i.content_id ASC LIMIT ?`
	args := make([]any, 0, len(keys)+1)
	for _, key := range keys {
		args = append(args, key)
	}
	args = append(args, limit)

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list mirror refs by track: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorInventoryRow, 0, len(keys))
	for rows.Next() {
		row, err := scanMirrorInventoryRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mirror ref: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// CountInventoryRows returns the number of rows the projection would visit when
// no page limit is requested. It backs the "scan is bounded" guard.
func (s *OfflinePinStore) CountInventoryRows(ctx context.Context) (int, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("offline pin store is not initialized")
	}
	var n int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM offline_pins`,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("count offline inventory rows: %w", err)
	}
	return n, nil
}

// CountPinnedTracks returns the number of distinct tracks with at least one
// pinned row. It backs the "This device" counter without loading rows.
func (s *OfflinePinStore) CountPinnedTracks(ctx context.Context) (int, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("offline pin store is not initialized")
	}
	var n int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT track_key) FROM offline_pins WHERE status = 'pinned'`,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("count pinned tracks: %w", err)
	}
	return n, nil
}

// FindPinnedTrackByID returns one present, dimension-aware pin by its pin id.
// It backs "play this version": the opaque file reference is resolved to a pin
// server-side, never from a client-supplied path.
func (s *OfflinePinStore) FindPinnedTrackByID(ctx context.Context, pinID string) (*OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	pinID = strings.TrimSpace(pinID)
	if pinID == "" {
		return nil, false, nil
	}
	pin, found, err := s.GetPinByID(ctx, pinID)
	if err != nil || !found {
		return nil, false, err
	}
	if pin.Status != OfflineStatusPinned || strings.TrimSpace(pin.LocalPath) == "" {
		return nil, false, nil
	}
	if info, statErr := os.Stat(pin.LocalPath); statErr != nil || info.IsDir() || info.Size() <= 0 {
		return nil, false, nil
	}
	return &pin, true, nil
}

// FindPinnedTrackByContentID returns the present pin for one track that points
// at a specific canonical content id. Used to honor a user's explicit version
// choice without exposing paths to QML.
func (s *OfflinePinStore) FindPinnedTrackByContentID(ctx context.Context, contentID, trackKey, recordingMBID, artist, title string) (*OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	contentID = strings.TrimSpace(contentID)
	if contentID == "" {
		return nil, false, nil
	}
	rows, err := s.ListPinsByTrack(ctx, trackKey, recordingMBID, artist, title, 40)
	if err != nil {
		return nil, false, err
	}
	for i := range rows {
		pin := rows[i]
		if !strings.EqualFold(strings.TrimSpace(pin.ContentID), contentID) {
			continue
		}
		if pin.Status != OfflineStatusPinned || strings.TrimSpace(pin.LocalPath) == "" {
			continue
		}
		if info, statErr := os.Stat(pin.LocalPath); statErr != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		return &pin, true, nil
	}
	return nil, false, nil
}
