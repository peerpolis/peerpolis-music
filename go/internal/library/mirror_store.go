package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	MirrorStatePresent = "present"
	MirrorStateMissing = "missing"
	MirrorStateCorrupt = "corrupt"
	MirrorStateEvicted = "evicted"
)

// MirrorItem represents a deduplicated canonical file stored in the local library mirror.
type MirrorItem struct {
	ContentID      string `json:"content_id"`
	RelPath        string `json:"rel_path"`
	MirrorRoot     string `json:"mirror_root"`
	LocalPath      string `json:"local_path"`
	SizeBytes      int64  `json:"size_bytes"`
	PinKind        string `json:"pin_kind"`
	State          string `json:"state"`
	DaemonPinID    string `json:"daemon_pin_id,omitempty"`
	PiecesRoot     string `json:"pieces_root,omitempty"`
	Artist         string `json:"artist,omitempty"`
	Album          string `json:"album,omitempty"`
	Title          string `json:"title,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	LastAccessedAt int64  `json:"last_accessed_at"`
	LastVerifiedAt int64  `json:"last_verified_at"`
	RefCount       int    `json:"ref_count"`
	DeliberateRefs int    `json:"deliberate_refs"`
}

// MirrorRef links an offline pin scope/track to a deduplicated MirrorItem.
type MirrorRef struct {
	ScopeType string `json:"scope_type"`
	ScopeID   string `json:"scope_id"`
	TrackKey  string `json:"track_key"`
	ContentID string `json:"content_id"`
	PinID     string `json:"pin_id,omitempty"`
	PinKind   string `json:"pin_kind"`
	CreatedAt int64  `json:"created_at"`
}

// MirrorStats summarizes mirror disk usage, item health, deduplication, and free space.
type MirrorStats struct {
	MirrorDir       string `json:"mirror_dir"`
	Enabled         bool   `json:"enabled"`
	MaxBytes        uint64 `json:"max_bytes"`
	TotalItems      int    `json:"total_items"`
	PresentItems    int    `json:"present_items"`
	MissingItems    int    `json:"missing_items"`
	CorruptItems    int    `json:"corrupt_items"`
	TotalBytes      int64  `json:"total_bytes"`
	DeliberateItems int    `json:"deliberate_items"`
	DeliberateBytes int64  `json:"deliberate_bytes"`
	EvictableItems  int    `json:"evictable_items"`
	EvictableBytes  int64  `json:"evictable_bytes"`
	RefCount        int    `json:"ref_count"`
	DedupeHits      int    `json:"dedupe_hits"`
	SharedRefs      int    `json:"shared_refs"`
	FreeBytes       uint64 `json:"free_bytes"`
	DiskTotalBytes  uint64 `json:"disk_total_bytes"`
	SpaceSupported  bool   `json:"space_supported"`
}

// MirrorStore manages SQLite persistence for library_mirror_items and library_mirror_refs.
type MirrorStore struct {
	db     *DB
	now    func() time.Time
	lastTS atomic.Int64
}

// NewMirrorStore constructs a MirrorStore backed by db.
func NewMirrorStore(db *DB) *MirrorStore {
	return &MirrorStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock used for timestamps (for deterministic tests).
func (s *MirrorStore) WithClock(fn func() time.Time) *MirrorStore {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

func (s *MirrorStore) nextTimestampMS() int64 {
	ts := s.now().UTC().UnixMilli()
	if ts <= 0 {
		ts = 1
	}
	for {
		prev := s.lastTS.Load()
		next := ts
		if next <= prev {
			next = prev + 1
		}
		if s.lastTS.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func normalizeContentID(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func normalizeMirrorState(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", MirrorStatePresent:
		return MirrorStatePresent, nil
	case MirrorStateMissing:
		return MirrorStateMissing, nil
	case MirrorStateCorrupt:
		return MirrorStateCorrupt, nil
	case MirrorStateEvicted:
		return MirrorStateEvicted, nil
	default:
		return "", fmt.Errorf("unsupported mirror state %q", raw)
	}
}

const mirrorItemSelectColumns = `
	SELECT i.content_id, i.rel_path, i.mirror_root, i.local_path, i.size_bytes,
	       i.pin_kind, i.state, i.daemon_pin_id, i.pieces_root,
	       i.artist, i.album, i.title,
	       i.created_at, i.last_accessed_at, i.last_verified_at,
	       COALESCE((SELECT COUNT(1) FROM library_mirror_refs r WHERE r.content_id = i.content_id), 0) AS ref_count,
	       COALESCE((SELECT COUNT(1) FROM library_mirror_refs r WHERE r.content_id = i.content_id AND r.pin_kind = 'deliberate'), 0) AS deliberate_refs
	FROM library_mirror_items i`

type mirrorScanner interface {
	Scan(dest ...any) error
}

func scanMirrorItem(sc mirrorScanner) (MirrorItem, error) {
	var it MirrorItem
	err := sc.Scan(
		&it.ContentID, &it.RelPath, &it.MirrorRoot, &it.LocalPath, &it.SizeBytes,
		&it.PinKind, &it.State, &it.DaemonPinID, &it.PiecesRoot,
		&it.Artist, &it.Album, &it.Title,
		&it.CreatedAt, &it.LastAccessedAt, &it.LastVerifiedAt,
		&it.RefCount, &it.DeliberateRefs,
	)
	return it, err
}

func getMirrorItemTx(ctx context.Context, tx *sql.Tx, contentID string) (MirrorItem, bool, error) {
	row := tx.QueryRowContext(ctx, mirrorItemSelectColumns+` WHERE i.content_id = ? LIMIT 1`, contentID)
	it, err := scanMirrorItem(row)
	if errors.Is(err, sql.ErrNoRows) {
		return MirrorItem{}, false, nil
	}
	if err != nil {
		return MirrorItem{}, false, err
	}
	return it, true, nil
}

func recomputeItemPinKindTx(ctx context.Context, tx *sql.Tx, contentID, fallbackKind string) (string, error) {
	fallbackKind = NormalizePinKind(fallbackKind)
	var effective string
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(
			(SELECT CASE MIN(CASE pin_kind
				WHEN 'deliberate' THEN 1
				WHEN 'auto_cache' THEN 2
				WHEN 'prefetch'   THEN 3
				ELSE 4 END)
				WHEN 1 THEN 'deliberate'
				WHEN 2 THEN 'auto_cache'
				WHEN 3 THEN 'prefetch'
				ELSE ?
			END
			FROM library_mirror_refs WHERE content_id = ?),
			?
		)`,
		fallbackKind, contentID, fallbackKind,
	).Scan(&effective)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE library_mirror_items SET pin_kind = ? WHERE content_id = ?`,
		effective, contentID,
	); err != nil {
		return "", err
	}
	return effective, nil
}

// GetItem fetches one MirrorItem by content_id, populating RefCount and DeliberateRefs.
func (s *MirrorStore) GetItem(ctx context.Context, contentID string) (*MirrorItem, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil, false, nil
	}
	it, err := scanMirrorItem(s.db.SQL().QueryRowContext(ctx, mirrorItemSelectColumns+` WHERE i.content_id = ? LIMIT 1`, cid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get mirror item: %w", err)
	}
	return &it, true, nil
}

// GetItemByPath fetches one MirrorItem by its local_path.
func (s *MirrorStore) GetItemByPath(ctx context.Context, localPath string) (*MirrorItem, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, errors.New("mirror store is not initialized")
	}
	p := strings.TrimSpace(localPath)
	if p == "" {
		return nil, false, nil
	}
	p = filepath.Clean(p)
	it, err := scanMirrorItem(s.db.SQL().QueryRowContext(ctx, mirrorItemSelectColumns+` WHERE i.local_path = ? LIMIT 1`, p))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get mirror item by path: %w", err)
	}
	return &it, true, nil
}

// GetItemByRelPath fetches one MirrorItem by (mirror_root, rel_path).
func (s *MirrorStore) GetItemByRelPath(ctx context.Context, mirrorRoot, relPath string) (*MirrorItem, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, errors.New("mirror store is not initialized")
	}
	root := strings.TrimSpace(mirrorRoot)
	rel := strings.TrimSpace(relPath)
	if root == "" || rel == "" {
		return nil, false, nil
	}
	root = filepath.Clean(root)
	it, err := scanMirrorItem(s.db.SQL().QueryRowContext(ctx, mirrorItemSelectColumns+` WHERE i.mirror_root = ? AND i.rel_path = ? LIMIT 1`, root, rel))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get mirror item by rel_path: %w", err)
	}
	return &it, true, nil
}

// FindPresentByTrack looks up a present MirrorItem matching a track key, recording MBID, or artist+title.
func (s *MirrorStore) FindPresentByTrack(ctx context.Context, trackKey, recordingMBID, artist, title string) (*MirrorItem, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, nil
	}
	tk := strings.TrimSpace(trackKey)
	mbid := strings.TrimSpace(recordingMBID)
	canon := CanonicalTrackKey(mbid, artist, title)
	if tk == "" {
		tk = canon
	}
	nameKey := CanonicalTrackKey("", artist, title)
	artNorm := strings.ToLower(strings.TrimSpace(artist))
	titleNorm := strings.ToLower(strings.TrimSpace(title))

	query := mirrorItemSelectColumns + `
		WHERE i.state = 'present' AND i.local_path != ''
		  AND (
			EXISTS (
				SELECT 1 FROM library_mirror_refs r
				WHERE r.content_id = i.content_id
				  AND (
					   (? != '' AND r.track_key = ?)
					OR (? != '' AND r.track_key = ?)
					OR (? != 'track:|' AND r.track_key = ?)
				  )
			)
			OR (? != '' AND ? != '' AND LOWER(TRIM(i.artist)) = ? AND LOWER(TRIM(i.title)) = ?)
		  )
		ORDER BY CASE i.pin_kind WHEN 'deliberate' THEN 1 WHEN 'auto_cache' THEN 2 ELSE 3 END ASC,
		         i.last_accessed_at DESC, i.created_at DESC
		LIMIT 1`

	it, err := scanMirrorItem(s.db.SQL().QueryRowContext(ctx, query,
		tk, tk,
		mbid, mbid,
		nameKey, nameKey,
		artNorm, titleNorm, artNorm, titleNorm,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find present mirror item by track: %w", err)
	}
	return &it, true, nil
}

// ListItems lists MirrorItems filtered by optional state and pin_kind.
func (s *MirrorStore) ListItems(ctx context.Context, state, pinKind string) ([]MirrorItem, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("mirror store is not initialized")
	}
	var (
		clauses []string
		args    []any
	)
	if st := strings.ToLower(strings.TrimSpace(state)); st != "" {
		clauses = append(clauses, "i.state = ?")
		args = append(args, st)
	}
	if pk := strings.ToLower(strings.TrimSpace(pinKind)); pk != "" {
		clauses = append(clauses, "i.pin_kind = ?")
		args = append(args, pk)
	}
	query := mirrorItemSelectColumns
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY i.last_accessed_at DESC, i.created_at DESC, i.content_id ASC"

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list mirror items: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorItem, 0)
	for rows.Next() {
		it, err := scanMirrorItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mirror item: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListRefs lists MirrorRefs filtered by optional contentID, scopeType, and scopeID.
func (s *MirrorStore) ListRefs(ctx context.Context, contentID, scopeType, scopeID string) ([]MirrorRef, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("mirror store is not initialized")
	}
	var (
		clauses []string
		args    []any
	)
	if cid := normalizeContentID(contentID); cid != "" {
		clauses = append(clauses, "content_id = ?")
		args = append(args, cid)
	}
	if st := strings.ToLower(strings.TrimSpace(scopeType)); st != "" {
		clauses = append(clauses, "scope_type = ?")
		args = append(args, st)
	}
	if sid := strings.TrimSpace(scopeID); sid != "" {
		clauses = append(clauses, "scope_id = ?")
		args = append(args, sid)
	}
	query := `SELECT scope_type, scope_id, track_key, content_id, pin_id, pin_kind, created_at FROM library_mirror_refs`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at ASC, scope_type ASC, scope_id ASC, track_key ASC"

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list mirror refs: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorRef, 0)
	for rows.Next() {
		var r MirrorRef
		if err := rows.Scan(&r.ScopeType, &r.ScopeID, &r.TrackKey, &r.ContentID, &r.PinID, &r.PinKind, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan mirror ref: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func normalizeMirrorRefInput(ref MirrorRef, fallbackContentID, fallbackKind string) (MirrorRef, bool, error) {
	if strings.TrimSpace(ref.ScopeType) == "" && strings.TrimSpace(ref.TrackKey) == "" && strings.TrimSpace(ref.ScopeID) == "" {
		return MirrorRef{}, false, nil
	}
	st, err := normalizeOfflineScopeType(ref.ScopeType)
	if err != nil {
		return MirrorRef{}, false, err
	}
	ref.ScopeType = st
	ref.ScopeID = strings.TrimSpace(ref.ScopeID)
	ref.TrackKey = strings.TrimSpace(ref.TrackKey)
	if ref.TrackKey == "" {
		return MirrorRef{}, false, errors.New("mirror ref requires track_key")
	}
	if ref.ScopeID == "" {
		if st == OfflineScopeLiked {
			ref.ScopeID = OfflineScopeLiked
		} else if st == OfflineScopeTrack {
			ref.ScopeID = ref.TrackKey
		}
	}
	cid := normalizeContentID(ref.ContentID)
	if cid == "" {
		cid = normalizeContentID(fallbackContentID)
	}
	if cid == "" {
		return MirrorRef{}, false, errors.New("mirror ref requires content_id")
	}
	ref.ContentID = cid
	ref.PinID = strings.TrimSpace(ref.PinID)
	if strings.TrimSpace(ref.PinKind) == "" {
		ref.PinKind = NormalizePinKind(fallbackKind)
	} else {
		ref.PinKind = NormalizePinKind(ref.PinKind)
	}
	return ref, true, nil
}

// UpsertItemAndRef persists a MirrorItem and (when provided) its MirrorRef atomically,
// maintaining the highest-priority effective pin_kind across all active refs.
func (s *MirrorStore) UpsertItemAndRef(ctx context.Context, item MirrorItem, ref MirrorRef) (MirrorItem, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return MirrorItem{}, errors.New("mirror store is not initialized")
	}
	item.ContentID = normalizeContentID(item.ContentID)
	if item.ContentID == "" {
		return MirrorItem{}, errors.New("mirror item requires content_id")
	}
	item.RelPath = strings.TrimSpace(item.RelPath)
	if item.RelPath == "" {
		return MirrorItem{}, errors.New("mirror item requires rel_path")
	}
	item.MirrorRoot = filepath.Clean(strings.TrimSpace(item.MirrorRoot))
	item.LocalPath = filepath.Clean(strings.TrimSpace(item.LocalPath))
	state, err := normalizeMirrorState(item.State)
	if err != nil {
		return MirrorItem{}, err
	}
	item.State = state
	item.PinKind = NormalizePinKind(item.PinKind)
	item.DaemonPinID = strings.TrimSpace(item.DaemonPinID)
	item.PiecesRoot = strings.TrimSpace(item.PiecesRoot)
	item.Artist = strings.TrimSpace(item.Artist)
	item.Album = strings.TrimSpace(item.Album)
	item.Title = strings.TrimSpace(item.Title)

	nowMS := s.nextTimestampMS()
	if item.CreatedAt <= 0 {
		item.CreatedAt = nowMS
	}
	if item.LastAccessedAt <= 0 {
		item.LastAccessedAt = nowMS
	}
	if item.LastVerifiedAt <= 0 && item.State == MirrorStatePresent {
		item.LastVerifiedAt = nowMS
	}

	normRef, hasRef, err := normalizeMirrorRefInput(ref, item.ContentID, item.PinKind)
	if err != nil {
		return MirrorItem{}, err
	}
	if hasRef && normRef.CreatedAt <= 0 {
		normRef.CreatedAt = nowMS
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return MirrorItem{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx,
		`INSERT INTO library_mirror_items (
			content_id, rel_path, mirror_root, local_path, size_bytes,
			pin_kind, state, daemon_pin_id, pieces_root,
			artist, album, title,
			created_at, last_accessed_at, last_verified_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(content_id) DO UPDATE SET
			rel_path         = excluded.rel_path,
			mirror_root      = excluded.mirror_root,
			local_path       = excluded.local_path,
			size_bytes       = CASE WHEN excluded.size_bytes > 0 THEN excluded.size_bytes ELSE library_mirror_items.size_bytes END,
			state            = excluded.state,
			daemon_pin_id    = CASE WHEN excluded.daemon_pin_id != '' THEN excluded.daemon_pin_id ELSE library_mirror_items.daemon_pin_id END,
			pieces_root      = CASE WHEN excluded.pieces_root != '' THEN excluded.pieces_root ELSE library_mirror_items.pieces_root END,
			artist           = CASE WHEN excluded.artist != '' THEN excluded.artist ELSE library_mirror_items.artist END,
			album            = CASE WHEN excluded.album != '' THEN excluded.album ELSE library_mirror_items.album END,
			title            = CASE WHEN excluded.title != '' THEN excluded.title ELSE library_mirror_items.title END,
			last_accessed_at = CASE WHEN excluded.last_accessed_at > library_mirror_items.last_accessed_at THEN excluded.last_accessed_at ELSE library_mirror_items.last_accessed_at END,
			last_verified_at = CASE WHEN excluded.last_verified_at > 0 THEN excluded.last_verified_at ELSE library_mirror_items.last_verified_at END`,
		item.ContentID, item.RelPath, item.MirrorRoot, item.LocalPath, item.SizeBytes,
		item.PinKind, item.State, item.DaemonPinID, item.PiecesRoot,
		item.Artist, item.Album, item.Title,
		item.CreatedAt, item.LastAccessedAt, item.LastVerifiedAt,
	)
	if err != nil {
		return MirrorItem{}, fmt.Errorf("upsert mirror item: %w", err)
	}

	if hasRef {
		if err := upsertMirrorRefTx(ctx, tx, normRef); err != nil {
			return MirrorItem{}, err
		}
	}
	if _, err := recomputeItemPinKindTx(ctx, tx, item.ContentID, item.PinKind); err != nil {
		return MirrorItem{}, fmt.Errorf("recompute mirror pin_kind: %w", err)
	}

	got, ok, err := getMirrorItemTx(ctx, tx, item.ContentID)
	if err != nil {
		return MirrorItem{}, err
	}
	if !ok {
		return MirrorItem{}, errors.New("mirror item missing after upsert")
	}
	if err := tx.Commit(); err != nil {
		return MirrorItem{}, err
	}
	return got, nil
}

func upsertMirrorRefTx(ctx context.Context, tx *sql.Tx, ref MirrorRef) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO library_mirror_refs (
			scope_type, scope_id, track_key, content_id, pin_id, pin_kind, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope_type, scope_id, track_key) DO UPDATE SET
			content_id = excluded.content_id,
			pin_id     = CASE WHEN excluded.pin_id != '' THEN excluded.pin_id ELSE library_mirror_refs.pin_id END,
			pin_kind   = excluded.pin_kind`,
		ref.ScopeType, ref.ScopeID, ref.TrackKey, ref.ContentID, ref.PinID, ref.PinKind, ref.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert mirror ref: %w", err)
	}
	return nil
}

// AddRef attaches a scope/track ref to an existing MirrorItem, upgrading pin_kind and touching LRU.
func (s *MirrorStore) AddRef(ctx context.Context, ref MirrorRef) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	normRef, hasRef, err := normalizeMirrorRefInput(ref, ref.ContentID, ref.PinKind)
	if err != nil {
		return err
	}
	if !hasRef {
		return errors.New("mirror ref requires scope_type and track_key")
	}
	nowMS := s.nextTimestampMS()
	if normRef.CreatedAt <= 0 {
		normRef.CreatedAt = nowMS
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertMirrorRefTx(ctx, tx, normRef); err != nil {
		return err
	}
	if _, err := recomputeItemPinKindTx(ctx, tx, normRef.ContentID, normRef.PinKind); err != nil {
		return fmt.Errorf("recompute mirror pin_kind: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE library_mirror_items
		 SET last_accessed_at = CASE WHEN ? > last_accessed_at THEN ? ELSE last_accessed_at END
		 WHERE content_id = ?`,
		nowMS, nowMS, normRef.ContentID,
	); err != nil {
		return fmt.Errorf("touch mirror item on AddRef: %w", err)
	}
	return tx.Commit()
}

// RemoveRefsByScopeOrPin removes matching mirror refs, recomputes effective pin_kind on
// affected items, and returns the removed ref count plus items whose remaining ref count reached 0.
func (s *MirrorStore) RemoveRefsByScopeOrPin(ctx context.Context, pinID, scopeType, scopeID, trackKey string) (int, []MirrorItem, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, nil, errors.New("mirror store is not initialized")
	}

	var (
		clauses []string
		args    []any
	)
	if id := strings.TrimSpace(pinID); id != "" {
		clauses = append(clauses, "pin_id = ?")
		args = append(args, id)
	} else {
		if st := strings.ToLower(strings.TrimSpace(scopeType)); st != "" {
			normST, err := normalizeOfflineScopeType(st)
			if err != nil {
				return 0, nil, err
			}
			clauses = append(clauses, "scope_type = ?")
			args = append(args, normST)
		}
		if sid := strings.TrimSpace(scopeID); sid != "" {
			clauses = append(clauses, "scope_id = ?")
			args = append(args, sid)
		}
		if tk := strings.TrimSpace(trackKey); tk != "" {
			clauses = append(clauses, "track_key = ?")
			args = append(args, tk)
		}
	}
	if len(clauses) == 0 {
		return 0, nil, errors.New("remove mirror refs requires pin_id, scope_type/scope_id, or track_key")
	}
	where := strings.Join(clauses, " AND ")

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT content_id FROM library_mirror_refs WHERE `+where, args...)
	if err != nil {
		return 0, nil, fmt.Errorf("query affected mirror refs: %w", err)
	}
	var affectedIDs []string
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			_ = rows.Close()
			return 0, nil, err
		}
		affectedIDs = append(affectedIDs, cid)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM library_mirror_refs WHERE `+where, args...)
	if err != nil {
		return 0, nil, fmt.Errorf("delete mirror refs: %w", err)
	}
	removedCount, _ := res.RowsAffected()

	var zeroRefItems []MirrorItem
	for _, cid := range affectedIDs {
		it, ok, err := getMirrorItemTx(ctx, tx, cid)
		if err != nil {
			return 0, nil, err
		}
		if !ok {
			continue
		}
		if _, err := recomputeItemPinKindTx(ctx, tx, cid, it.PinKind); err != nil {
			return 0, nil, fmt.Errorf("recompute pin_kind after ref removal: %w", err)
		}
		updated, ok, err := getMirrorItemTx(ctx, tx, cid)
		if err != nil {
			return 0, nil, err
		}
		if ok && updated.RefCount == 0 {
			zeroRefItems = append(zeroRefItems, updated)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return int(removedCount), zeroRefItems, nil
}

// Touch updates last_accessed_at for one content_id using a monotonic millisecond timestamp.
func (s *MirrorStore) Touch(ctx context.Context, contentID string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil
	}
	ts := s.nextTimestampMS()
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE library_mirror_items SET last_accessed_at = ? WHERE content_id = ?`,
		ts, cid,
	)
	return err
}

// TouchByPath updates last_accessed_at for the item at localPath.
func (s *MirrorStore) TouchByPath(ctx context.Context, localPath string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	p := strings.TrimSpace(localPath)
	if p == "" {
		return nil
	}
	p = filepath.Clean(p)
	ts := s.nextTimestampMS()
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE library_mirror_items SET last_accessed_at = ? WHERE local_path = ?`,
		ts, p,
	)
	return err
}

// UpdateItemLocation updates rel_path, mirror_root, local_path, state, size_bytes, and last_verified_at.
func (s *MirrorStore) UpdateItemLocation(ctx context.Context, contentID, relPath, mirrorRoot, localPath, state string, sizeBytes int64) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return errors.New("mirror update requires content_id")
	}
	normState := ""
	if strings.TrimSpace(state) != "" {
		var err error
		normState, err = normalizeMirrorState(state)
		if err != nil {
			return err
		}
	}
	cleanRoot := strings.TrimSpace(mirrorRoot)
	if cleanRoot != "" {
		cleanRoot = filepath.Clean(cleanRoot)
	}
	cleanLocal := strings.TrimSpace(localPath)
	if cleanLocal != "" {
		cleanLocal = filepath.Clean(cleanLocal)
	}
	nowMS := s.nextTimestampMS()
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE library_mirror_items
		 SET rel_path         = CASE WHEN ? != '' THEN ? ELSE rel_path END,
		     mirror_root      = CASE WHEN ? != '' THEN ? ELSE mirror_root END,
		     local_path       = CASE WHEN ? != '' THEN ? ELSE local_path END,
		     state            = CASE WHEN ? != '' THEN ? ELSE state END,
		     size_bytes       = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
		     last_verified_at = ?
		 WHERE content_id = ?`,
		strings.TrimSpace(relPath), strings.TrimSpace(relPath),
		cleanRoot, cleanRoot,
		cleanLocal, cleanLocal,
		normState, normState,
		sizeBytes, sizeBytes,
		nowMS, cid,
	)
	if err != nil {
		return fmt.Errorf("update mirror item location: %w", err)
	}
	return nil
}

// SetItemState sets the health/eviction state and last_verified_at for one content_id.
func (s *MirrorStore) SetItemState(ctx context.Context, contentID, state string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return errors.New("mirror state update requires content_id")
	}
	normState, err := normalizeMirrorState(state)
	if err != nil {
		return err
	}
	nowMS := s.nextTimestampMS()
	_, err = s.db.SQL().ExecContext(ctx,
		`UPDATE library_mirror_items SET state = ?, last_verified_at = ? WHERE content_id = ?`,
		normState, nowMS, cid,
	)
	if err != nil {
		return fmt.Errorf("set mirror item state: %w", err)
	}
	return nil
}

// DeleteRefsForContent deletes all library_mirror_refs pointing at contentID.
func (s *MirrorStore) DeleteRefsForContent(ctx context.Context, contentID string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM library_mirror_refs WHERE content_id = ?`, cid)
	return err
}

// DeleteItem deletes a MirrorItem row (cascading to library_mirror_refs).
func (s *MirrorStore) DeleteItem(ctx context.Context, contentID string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("mirror store is not initialized")
	}
	cid := normalizeContentID(contentID)
	if cid == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM library_mirror_items WHERE content_id = ?`, cid)
	return err
}

// ListEvictableLRU returns present non-deliberate items ordered from oldest to newest access.
func (s *MirrorStore) ListEvictableLRU(ctx context.Context) ([]MirrorItem, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("mirror store is not initialized")
	}
	query := mirrorItemSelectColumns + `
		WHERE i.state = 'present'
		  AND i.pin_kind != 'deliberate'
		  AND NOT EXISTS (
			SELECT 1 FROM library_mirror_refs r
			WHERE r.content_id = i.content_id AND r.pin_kind = 'deliberate'
		  )
		ORDER BY i.last_accessed_at ASC, i.created_at ASC, i.content_id ASC`
	rows, err := s.db.SQL().QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list evictable mirror items: %w", err)
	}
	defer rows.Close()

	out := make([]MirrorItem, 0)
	for rows.Next() {
		it, err := scanMirrorItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan evictable mirror item: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Stats aggregates item counts, disk bytes, pin-kind breakdown, and ref/dedupe counts.
func (s *MirrorStore) Stats(ctx context.Context) (MirrorStats, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return MirrorStats{}, errors.New("mirror store is not initialized")
	}
	var st MirrorStats
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT
			COUNT(1),
			COALESCE(SUM(CASE WHEN state = 'present' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'missing' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'corrupt' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'present' THEN size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'present' AND pin_kind = 'deliberate' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'present' AND pin_kind = 'deliberate' THEN size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'present' AND pin_kind != 'deliberate' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'present' AND pin_kind != 'deliberate' THEN size_bytes ELSE 0 END), 0)
		 FROM library_mirror_items`,
	).Scan(
		&st.TotalItems,
		&st.PresentItems,
		&st.MissingItems,
		&st.CorruptItems,
		&st.TotalBytes,
		&st.DeliberateItems,
		&st.DeliberateBytes,
		&st.EvictableItems,
		&st.EvictableBytes,
	)
	if err != nil {
		return st, fmt.Errorf("query mirror item stats: %w", err)
	}

	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT
			COALESCE((SELECT COUNT(1) FROM library_mirror_refs), 0),
			COALESCE((SELECT SUM(cnt - 1) FROM (SELECT COUNT(1) AS cnt FROM library_mirror_refs GROUP BY content_id HAVING COUNT(1) > 1)), 0)`,
	).Scan(&st.RefCount, &st.SharedRefs); err != nil {
		return st, fmt.Errorf("query mirror ref stats: %w", err)
	}
	st.DedupeHits = st.SharedRefs
	return st, nil
}
