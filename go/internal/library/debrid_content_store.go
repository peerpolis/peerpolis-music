package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Debrid content-mapping states. These are the only values persisted in
// debrid_content_map.state.
const (
	DebridContentMapped    = "mapped"
	DebridContentPending   = "pending"
	DebridContentSubmitted = "submitted"
	DebridContentCached    = "cached"
	DebridContentFailed    = "failed"
	DebridContentStale     = "stale"
	DebridContentCanceled  = "canceled"
)

// Debrid content file states.
const (
	DebridContentFileMapped    = "mapped"
	DebridContentFileMatched   = "matched"
	DebridContentFileUnmatched = "unmatched"
)

// DebridContentCachedTTL bounds how long a cached mapping is offered as a
// playback source without a fresh provider check.
const DebridContentCachedTTL = 6 * time.Hour

// Retention policy for the mapping (see UI M32 plan §5.4).
const (
	debridContentCachedRetentionDays = 180
	debridContentFailedRetentionDays = 30
	debridContentMaxRows             = 5000
)

// DebridContentFile is one track -> torrent file row. FilePath is the
// torrent-relative path (or basename) and never a local filesystem path.
type DebridContentFile struct {
	MapID         string `json:"-"`
	TrackKey      string `json:"track_key"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DiscNumber    int    `json:"disc_number,omitempty"`
	TrackNumber   int    `json:"track_number,omitempty"`
	FileIndex     int32  `json:"file_index"`
	FilePath      string `json:"file_path,omitempty"`
	SizeBytes     uint64 `json:"size_bytes,omitempty"`
	State         string `json:"state"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
}

// DebridContentMap is one album <-> Debrid content mapping.
type DebridContentMap struct {
	MapID            string              `json:"map_id"`
	AlbumKey         string              `json:"album_key"`
	AlbumMBID        string              `json:"album_mbid,omitempty"`
	AlbumTitle       string              `json:"album_title,omitempty"`
	ArtistName       string              `json:"artist_name,omitempty"`
	ReleaseTitle     string              `json:"release_title,omitempty"`
	ProviderID       string              `json:"provider_id"`
	InfoHash         string              `json:"info_hash"`
	InfoHashV2       string              `json:"info_hash_v2,omitempty"`
	RemoteTorrentID  string              `json:"remote_torrent_id,omitempty"`
	JobID            string              `json:"job_id,omitempty"`
	SourceDownloadID string              `json:"source_download_id,omitempty"`
	State            string              `json:"state"`
	ErrorCode        string              `json:"error_code,omitempty"`
	Attempts         int                 `json:"attempts"`
	NextAttemptAt    int64               `json:"next_attempt_at,omitempty"`
	CheckedAt        int64               `json:"checked_at,omitempty"`
	CreatedAt        int64               `json:"created_at"`
	UpdatedAt        int64               `json:"updated_at"`
	Files            []DebridContentFile `json:"files,omitempty"`
}

// DebridContentMappingInput describes one completed local download that should
// be recorded in the mapping. It deliberately contains no URL, token, magnet,
// tracker or local path.
type DebridContentMappingInput struct {
	AlbumKey         string
	AlbumMBID        string
	AlbumTitle       string
	ArtistName       string
	ReleaseTitle     string
	ProviderID       string
	InfoHash         string
	InfoHashV2       string
	SourceDownloadID string
	Files            []DebridContentFile
}

// DebridFileHint backfills one track -> file match learned during playback.
type DebridFileHint struct {
	ProviderID    string
	InfoHash      string
	InfoHashV2    string
	TrackKey      string
	RecordingMBID string
	Title         string
	ArtistName    string
	AlbumTitle    string
	FileIndex     int32
	FilePath      string
	SizeBytes     uint64
}

// DebridContentCounts aggregates mapping states for diagnostics.
type DebridContentCounts struct {
	Rows    int `json:"rows"`
	Cached  int `json:"cached"`
	Pending int `json:"pending"`
	Failed  int `json:"failed"`
	Stale   int `json:"stale"`
	Files   int `json:"files"`
}

// DebridContentStore persists the album <-> Debrid content mapping. It never
// stores provider secrets.
type DebridContentStore struct {
	db  *DB
	now func() time.Time
}

// NewDebridContentStore creates the mapping store backed by db.
func NewDebridContentStore(db *DB) *DebridContentStore {
	return &DebridContentStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock overrides the clock for deterministic tests.
func (s *DebridContentStore) WithClock(fn func() time.Time) *DebridContentStore {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

func (s *DebridContentStore) ready() error {
	if s == nil || s.db == nil {
		return errors.New("debrid content store is not initialized")
	}
	return nil
}

func newDebridContentMapID() string {
	return "dcm_" + strings.ReplaceAll(newUUID(), "-", "")
}

// ValidDebridContentState reports whether state is a persisted mapping state.
func ValidDebridContentState(state string) bool {
	switch state {
	case DebridContentMapped, DebridContentPending, DebridContentSubmitted,
		DebridContentCached, DebridContentFailed, DebridContentStale, DebridContentCanceled:
		return true
	}
	return false
}

func normalizeContentHash(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// UpsertFromDownload records a completed local download. Repeated downloads of
// the same album refresh metadata/file rows but never demote a live or cached
// mapping. Everything happens in one transaction.
func (s *DebridContentStore) UpsertFromDownload(ctx context.Context, in DebridContentMappingInput) (DebridContentMap, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, err
	}
	ctx = defaultCtx(ctx)
	in.AlbumKey = strings.TrimSpace(in.AlbumKey)
	in.ProviderID = strings.TrimSpace(in.ProviderID)
	in.InfoHash = normalizeContentHash(in.InfoHash)
	if in.AlbumKey == "" || len(in.InfoHash) != 40 {
		return DebridContentMap{}, errors.New("album_key and a 40-char v1 info hash are required")
	}
	files := make([]DebridContentFile, 0, len(in.Files))
	for _, f := range in.Files {
		trackKey := strings.TrimSpace(f.TrackKey)
		if trackKey == "" {
			trackKey = CanonicalTrackKey(f.RecordingMBID, f.ArtistName, f.Title)
		}
		if trackKey == "track:|" || trackKey == "" {
			continue
		}
		f.TrackKey = trackKey
		if f.State == "" {
			f.State = DebridContentFileMapped
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].TrackKey < files[j].TrackKey })

	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return DebridContentMap{}, fmt.Errorf("begin debrid content upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := s.now().UTC().Unix()
	var mapID, existingState string
	err = tx.QueryRowContext(ctx, `
		SELECT map_id, state FROM debrid_content_map
		WHERE provider_id = ? AND info_hash = ? AND album_key = ?`,
		in.ProviderID, in.InfoHash, in.AlbumKey).Scan(&mapID, &existingState)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		mapID = newDebridContentMapID()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO debrid_content_map
				(map_id, album_key, album_mbid, album_title, artist_name, release_title,
				 provider_id, info_hash, info_hash_v2, source_download_id, state,
				 created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mapID, in.AlbumKey, strings.TrimSpace(in.AlbumMBID), strings.TrimSpace(in.AlbumTitle),
			strings.TrimSpace(in.ArtistName), strings.TrimSpace(in.ReleaseTitle),
			in.ProviderID, in.InfoHash, normalizeContentHash(in.InfoHashV2),
			strings.TrimSpace(in.SourceDownloadID), DebridContentMapped, now, now)
		if err != nil {
			return DebridContentMap{}, fmt.Errorf("insert debrid content map: %w", err)
		}
	case err != nil:
		return DebridContentMap{}, fmt.Errorf("lookup debrid content map: %w", err)
	default:
		_, err = tx.ExecContext(ctx, `
			UPDATE debrid_content_map SET
				album_mbid = ?, album_title = ?, artist_name = ?, release_title = ?,
				info_hash_v2 = ?, source_download_id = ?, updated_at = ?
			WHERE map_id = ?`,
			strings.TrimSpace(in.AlbumMBID), strings.TrimSpace(in.AlbumTitle),
			strings.TrimSpace(in.ArtistName), strings.TrimSpace(in.ReleaseTitle),
			normalizeContentHash(in.InfoHashV2), strings.TrimSpace(in.SourceDownloadID),
			now, mapID)
		if err != nil {
			return DebridContentMap{}, fmt.Errorf("update debrid content map: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM debrid_content_files WHERE map_id = ?`, mapID); err != nil {
		return DebridContentMap{}, fmt.Errorf("replace debrid content files: %w", err)
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO debrid_content_files
				(map_id, track_key, recording_mbid, title, artist_name, album_title,
				 disc_number, track_number, file_index, file_path, size_bytes, state, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			mapID, f.TrackKey, strings.TrimSpace(f.RecordingMBID), strings.TrimSpace(f.Title),
			strings.TrimSpace(f.ArtistName), strings.TrimSpace(f.AlbumTitle),
			f.DiscNumber, f.TrackNumber, int64(f.FileIndex), strings.TrimSpace(f.FilePath),
			int64(f.SizeBytes), f.State, now); err != nil {
			return DebridContentMap{}, fmt.Errorf("insert debrid content file: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return DebridContentMap{}, fmt.Errorf("commit debrid content upsert: %w", err)
	}
	out, ok, err := s.Get(ctx, mapID)
	if err != nil {
		return DebridContentMap{}, err
	}
	if !ok {
		return DebridContentMap{}, errors.New("debrid content map disappeared after upsert")
	}
	return out, nil
}

const debridContentMapSelect = `SELECT map_id, album_key, album_mbid, album_title, artist_name,
	release_title, provider_id, info_hash, info_hash_v2, remote_torrent_id, job_id,
	source_download_id, state, error_code, attempts, next_attempt_at, checked_at,
	created_at, updated_at FROM debrid_content_map`

// Get returns one mapping with its file rows.
func (s *DebridContentStore) Get(ctx context.Context, mapID string) (DebridContentMap, bool, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, debridContentMapSelect+` WHERE map_id = ?`, strings.TrimSpace(mapID))
	out, err := scanDebridContentMap(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridContentMap{}, false, nil
		}
		return DebridContentMap{}, false, err
	}
	files, err := s.listFiles(ctx, out.MapID)
	if err != nil {
		return DebridContentMap{}, false, err
	}
	out.Files = files
	return out, true, nil
}

// ListCachedByAlbum returns fresh cached mappings for an album key.
func (s *DebridContentStore) ListCachedByAlbum(ctx context.Context, albumKey string, freshSince int64) ([]DebridContentMap, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, debridContentMapSelect+`
		WHERE album_key = ? AND state = ? AND checked_at >= ?
		ORDER BY checked_at DESC, map_id ASC`,
		strings.TrimSpace(albumKey), DebridContentCached, freshSince)
	if err != nil {
		return nil, fmt.Errorf("list cached debrid content maps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out, err := scanDebridContentMaps(rows)
	if err != nil {
		return nil, err
	}
	for i := range out {
		files, ferr := s.listFiles(ctx, out[i].MapID)
		if ferr != nil {
			return nil, ferr
		}
		out[i].Files = files
	}
	return out, nil
}

// LatestByAlbum returns the most recently updated mapping for an album key,
// regardless of state. Downloads use it to expose the warm action/status.
func (s *DebridContentStore) LatestByAlbum(ctx context.Context, albumKey string) (DebridContentMap, bool, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, debridContentMapSelect+
		` WHERE album_key = ?
		 ORDER BY CASE state WHEN 'cached' THEN 0 WHEN 'submitted' THEN 1 WHEN 'pending' THEN 2 ELSE 3 END,
		          updated_at DESC, map_id ASC LIMIT 1`, strings.TrimSpace(albumKey))
	m, err := scanDebridContentMap(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridContentMap{}, false, nil
		}
		return DebridContentMap{}, false, err
	}
	files, err := s.listFiles(ctx, m.MapID)
	if err != nil {
		return DebridContentMap{}, false, err
	}
	m.Files = files
	return m, true, nil
}

// LatestByProviderHash returns the most relevant mapping for (providerID, infoHash)
// along with its file rows. Used when a cloud job has no explicit mapping_id.
func (s *DebridContentStore) LatestByProviderHash(ctx context.Context, providerID, infoHash string) (DebridContentMap, bool, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, debridContentMapSelect+`
		WHERE provider_id = ? AND info_hash = ?
		ORDER BY CASE state WHEN 'cached' THEN 0 WHEN 'submitted' THEN 1 WHEN 'pending' THEN 2 ELSE 3 END,
		         updated_at DESC, map_id ASC LIMIT 1`,
		strings.TrimSpace(providerID), normalizeContentHash(infoHash))
	m, err := scanDebridContentMap(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridContentMap{}, false, nil
		}
		return DebridContentMap{}, false, err
	}
	files, err := s.listFiles(ctx, m.MapID)
	if err != nil {
		return DebridContentMap{}, false, err
	}
	m.Files = files
	return m, true, nil
}

// ResolveTrack finds a fresh cached file row for an album track.
func (s *DebridContentStore) ResolveTrack(ctx context.Context, albumKey, trackKey string) (DebridContentMap, DebridContentFile, bool, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, DebridContentFile{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT m.map_id, f.track_key, f.recording_mbid, f.title, f.artist_name, f.album_title,
		       f.disc_number, f.track_number, f.file_index, f.file_path, f.size_bytes, f.state, f.updated_at
		FROM debrid_content_map m
		JOIN debrid_content_files f ON f.map_id = m.map_id
		WHERE m.album_key = ? AND f.track_key = ? AND m.state = ?
		  AND f.file_index >= 0
		ORDER BY m.checked_at DESC, m.map_id ASC LIMIT 1`,
		strings.TrimSpace(albumKey), strings.TrimSpace(trackKey), DebridContentCached)
	var file DebridContentFile
	err := row.Scan(&file.MapID, &file.TrackKey, &file.RecordingMBID, &file.Title, &file.ArtistName,
		&file.AlbumTitle, &file.DiscNumber, &file.TrackNumber, &file.FileIndex, &file.FilePath,
		&file.SizeBytes, &file.State, &file.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridContentMap{}, DebridContentFile{}, false, nil
		}
		return DebridContentMap{}, DebridContentFile{}, false, err
	}
	m, ok, err := s.Get(ctx, file.MapID)
	if err != nil || !ok {
		return DebridContentMap{}, DebridContentFile{}, false, err
	}
	return m, file, true, nil
}

// EnsureProvider clones a content-only mapping (or a mapping owned by another
// provider) into a row for providerID, preserving album identity and file rows.
func (s *DebridContentStore) EnsureProvider(ctx context.Context, mapID, providerID string) (DebridContentMap, error) {
	if err := s.ready(); err != nil {
		return DebridContentMap{}, err
	}
	ctx = defaultCtx(ctx)
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return DebridContentMap{}, errors.New("provider_id is required")
	}
	src, ok, err := s.Get(ctx, mapID)
	if err != nil {
		return DebridContentMap{}, err
	}
	if !ok {
		return DebridContentMap{}, errors.New("debrid content map not found")
	}
	if src.ProviderID == providerID {
		return src, nil
	}
	existing, ok, err := s.findByKey(ctx, providerID, src.InfoHash, src.AlbumKey)
	if err != nil {
		return DebridContentMap{}, err
	}
	if ok {
		return existing, nil
	}
	now := s.now().UTC().Unix()
	newID := newDebridContentMapID()
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return DebridContentMap{}, fmt.Errorf("begin debrid content provider clone: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO debrid_content_map
			(map_id, album_key, album_mbid, album_title, artist_name, release_title,
			 provider_id, info_hash, info_hash_v2, source_download_id, state, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID, src.AlbumKey, src.AlbumMBID, src.AlbumTitle, src.ArtistName, src.ReleaseTitle,
		providerID, src.InfoHash, src.InfoHashV2, src.SourceDownloadID, DebridContentMapped, now, now); err != nil {
		return DebridContentMap{}, fmt.Errorf("insert provider mapping clone: %w", err)
	}
	for _, f := range src.Files {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO debrid_content_files
				(map_id, track_key, recording_mbid, title, artist_name, album_title,
				 disc_number, track_number, file_index, file_path, size_bytes, state, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, f.TrackKey, f.RecordingMBID, f.Title, f.ArtistName, f.AlbumTitle,
			f.DiscNumber, f.TrackNumber, int64(f.FileIndex), f.FilePath, int64(f.SizeBytes),
			f.State, now); err != nil {
			return DebridContentMap{}, fmt.Errorf("insert provider file clone: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return DebridContentMap{}, fmt.Errorf("commit provider mapping clone: %w", err)
	}
	out, ok, err := s.Get(ctx, newID)
	if err != nil || !ok {
		return DebridContentMap{}, errors.New("provider mapping clone disappeared")
	}
	return out, nil
}

func (s *DebridContentStore) findByKey(ctx context.Context, providerID, infoHash, albumKey string) (DebridContentMap, bool, error) {
	row := s.db.sqlDB.QueryRowContext(ctx, debridContentMapSelect+
		` WHERE provider_id = ? AND info_hash = ? AND album_key = ?`,
		providerID, normalizeContentHash(infoHash), albumKey)
	m, err := scanDebridContentMap(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridContentMap{}, false, nil
		}
		return DebridContentMap{}, false, err
	}
	return m, true, nil
}

// MarkHashUnavailable demotes every cached mapping for one provider/content pair.
func (s *DebridContentStore) MarkHashUnavailable(ctx context.Context, providerID, infoHash, code string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_content_map SET state = ?, error_code = ?, checked_at = ?, updated_at = ?
		WHERE provider_id = ? AND info_hash = ? AND state = ?`,
		DebridContentStale, strings.TrimSpace(code), s.now().UTC().Unix(), s.now().UTC().Unix(),
		strings.TrimSpace(providerID), normalizeContentHash(infoHash), DebridContentCached)
	if err != nil {
		return fmt.Errorf("mark debrid content unavailable: %w", err)
	}
	return nil
}

// SetState transitions one mapping state.
func (s *DebridContentStore) SetState(ctx context.Context, mapID, state, code string, checkedAt int64) error {
	if err := s.ready(); err != nil {
		return err
	}
	if !ValidDebridContentState(state) {
		return fmt.Errorf("invalid debrid content state %q", state)
	}
	ctx = defaultCtx(ctx)
	now := s.now().UTC().Unix()
	if checkedAt <= 0 {
		checkedAt = 0
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_content_map SET state = ?, error_code = ?, checked_at = ?, updated_at = ?
		WHERE map_id = ?`,
		state, strings.TrimSpace(code), checkedAt, now, strings.TrimSpace(mapID))
	if err != nil {
		return fmt.Errorf("set debrid content state: %w", err)
	}
	return nil
}

// SetRetry schedules the next automatic attempt.
func (s *DebridContentStore) SetRetry(ctx context.Context, mapID string, attempts int, nextAttemptAt int64, code string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if attempts < 0 {
		attempts = 0
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_content_map SET state = ?, attempts = ?, next_attempt_at = ?,
		       error_code = ?, updated_at = ?
		WHERE map_id = ?`,
		DebridContentPending, attempts, nextAttemptAt, strings.TrimSpace(code),
		s.now().UTC().Unix(), strings.TrimSpace(mapID))
	if err != nil {
		return fmt.Errorf("retry debrid content map: %w", err)
	}
	return nil
}

// LinkJob binds a mapping to a cloud job and its provider-side torrent id.
func (s *DebridContentStore) LinkJob(ctx context.Context, mapID, jobID, remoteTorrentID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_content_map SET job_id = ?,
		       remote_torrent_id = CASE WHEN ? != '' THEN ? ELSE remote_torrent_id END,
		       state = CASE WHEN state IN ('mapped','failed','stale') THEN 'submitted' ELSE state END,
		       next_attempt_at = 0, updated_at = ?
		WHERE map_id = ?`,
		strings.TrimSpace(jobID), strings.TrimSpace(remoteTorrentID), strings.TrimSpace(remoteTorrentID),
		s.now().UTC().Unix(), strings.TrimSpace(mapID))
	if err != nil {
		return fmt.Errorf("link debrid content job: %w", err)
	}
	return nil
}

// RecordFileHint fills track -> file information learned from the provider or
// playback. It only updates existing mappings for the provider/hash and creates
// missing file rows for them; it never creates a map row.
func (s *DebridContentStore) RecordFileHint(ctx context.Context, hint DebridFileHint) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	providerID := strings.TrimSpace(hint.ProviderID)
	infoHash := normalizeContentHash(hint.InfoHash)
	trackKey := strings.TrimSpace(hint.TrackKey)
	if providerID == "" || len(infoHash) != 40 || trackKey == "" {
		return 0, nil
	}
	mapIDs, err := s.mapIDsByHash(ctx, providerID, infoHash)
	if err != nil {
		return 0, err
	}
	if len(mapIDs) == 0 {
		return 0, nil
	}
	now := s.now().UTC().Unix()
	updated := 0
	for _, mapID := range mapIDs {
		_, err := s.db.sqlDB.ExecContext(ctx, `
			INSERT INTO debrid_content_files
				(map_id, track_key, recording_mbid, title, artist_name, album_title,
				 file_index, file_path, size_bytes, state, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(map_id, track_key) DO UPDATE SET
				recording_mbid = CASE WHEN excluded.recording_mbid != '' THEN excluded.recording_mbid ELSE recording_mbid END,
				file_index = excluded.file_index,
				file_path = CASE WHEN excluded.file_path != '' THEN excluded.file_path ELSE file_path END,
				size_bytes = CASE WHEN excluded.size_bytes > 0 THEN excluded.size_bytes ELSE size_bytes END,
				state = ?, updated_at = ?`,
			mapID, trackKey, strings.TrimSpace(hint.RecordingMBID), strings.TrimSpace(hint.Title),
			strings.TrimSpace(hint.ArtistName), strings.TrimSpace(hint.AlbumTitle),
			int64(hint.FileIndex), strings.TrimSpace(hint.FilePath), int64(hint.SizeBytes),
			DebridContentFileMatched, now, DebridContentFileMatched, now)
		if err != nil {
			return updated, fmt.Errorf("record debrid content file hint: %w", err)
		}
		updated++
	}
	return updated, nil
}

func (s *DebridContentStore) mapIDsByHash(ctx context.Context, providerID, infoHash string) ([]string, error) {
	rows, err := s.db.sqlDB.QueryContext(ctx,
		`SELECT map_id FROM debrid_content_map WHERE provider_id = ? AND info_hash = ?`,
		providerID, infoHash)
	if err != nil {
		return nil, fmt.Errorf("list debrid content maps by hash: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DueForRetry returns pending mappings whose backoff elapsed.
func (s *DebridContentStore) DueForRetry(ctx context.Context, now int64, limit int) ([]DebridContentMap, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, debridContentMapSelect+`
		WHERE state = ? AND next_attempt_at > 0 AND next_attempt_at <= ?
		ORDER BY next_attempt_at ASC, map_id ASC LIMIT ?`,
		DebridContentPending, now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due debrid content maps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out, err := scanDebridContentMaps(rows)
	if err != nil {
		return nil, err
	}
	for i := range out {
		files, ferr := s.listFiles(ctx, out[i].MapID)
		if ferr != nil {
			return nil, ferr
		}
		out[i].Files = files
	}
	return out, nil
}

// Counts aggregates mapping state counters for diagnostics.
func (s *DebridContentStore) Counts(ctx context.Context) (DebridContentCounts, error) {
	if err := s.ready(); err != nil {
		return DebridContentCounts{}, err
	}
	ctx = defaultCtx(ctx)
	var out DebridContentCounts
	err := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT COUNT(1),
		       COALESCE(SUM(CASE WHEN state = 'cached' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN state = 'pending' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN state = 'stale' THEN 1 ELSE 0 END), 0)
		FROM debrid_content_map`).Scan(&out.Rows, &out.Cached, &out.Pending, &out.Failed, &out.Stale)
	if err != nil {
		return DebridContentCounts{}, fmt.Errorf("count debrid content maps: %w", err)
	}
	if err := s.db.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM debrid_content_files`).Scan(&out.Files); err != nil {
		return DebridContentCounts{}, fmt.Errorf("count debrid content files: %w", err)
	}
	return out, nil
}

// Sweep applies the retention policy and the hard row cap.
func (s *DebridContentStore) Sweep(ctx context.Context, now int64) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	if now <= 0 {
		now = s.now().UTC().Unix()
	}
	failedBefore := now - int64(debridContentFailedRetentionDays)*86400
	cachedBefore := now - int64(debridContentCachedRetentionDays)*86400
	res, err := s.db.sqlDB.ExecContext(ctx, `
		DELETE FROM debrid_content_map
		WHERE (state IN ('failed','canceled') AND updated_at < ?)
		   OR (state IN ('cached','stale') AND checked_at < ?)`,
		failedBefore, cachedBefore)
	if err != nil {
		return 0, fmt.Errorf("sweep debrid content maps: %w", err)
	}
	deleted, _ := res.RowsAffected()
	var rows int
	if err := s.db.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM debrid_content_map`).Scan(&rows); err != nil {
		return int(deleted), err
	}
	if excess := rows - debridContentMaxRows; excess > 0 {
		res, err := s.db.sqlDB.ExecContext(ctx, `
			DELETE FROM debrid_content_map WHERE map_id IN (
				SELECT map_id FROM debrid_content_map
				ORDER BY CASE state WHEN 'cached' THEN 1 ELSE 0 END ASC, updated_at ASC
				LIMIT ?)`, excess)
		if err != nil {
			return int(deleted), fmt.Errorf("prune debrid content maps: %w", err)
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return int(deleted), nil
}

func (s *DebridContentStore) listFiles(ctx context.Context, mapID string) ([]DebridContentFile, error) {
	rows, err := s.db.sqlDB.QueryContext(ctx, `
		SELECT map_id, track_key, recording_mbid, title, artist_name, album_title,
		       disc_number, track_number, file_index, file_path, size_bytes, state, updated_at
		FROM debrid_content_files WHERE map_id = ?
		ORDER BY disc_number, track_number, track_key`, mapID)
	if err != nil {
		return nil, fmt.Errorf("list debrid content files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]DebridContentFile, 0, 8)
	for rows.Next() {
		f, err := scanDebridContentFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanDebridContentMap(row rowScanner) (DebridContentMap, error) {
	var m DebridContentMap
	err := row.Scan(&m.MapID, &m.AlbumKey, &m.AlbumMBID, &m.AlbumTitle, &m.ArtistName,
		&m.ReleaseTitle, &m.ProviderID, &m.InfoHash, &m.InfoHashV2, &m.RemoteTorrentID,
		&m.JobID, &m.SourceDownloadID, &m.State, &m.ErrorCode, &m.Attempts,
		&m.NextAttemptAt, &m.CheckedAt, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return DebridContentMap{}, err
	}
	return m, nil
}

func scanDebridContentMaps(rows *sql.Rows) ([]DebridContentMap, error) {
	out := make([]DebridContentMap, 0, 4)
	for rows.Next() {
		m, err := scanDebridContentMap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanDebridContentFile(row rowScanner) (DebridContentFile, error) {
	var f DebridContentFile
	var fileIndex, sizeBytes int64
	err := row.Scan(&f.MapID, &f.TrackKey, &f.RecordingMBID, &f.Title, &f.ArtistName,
		&f.AlbumTitle, &f.DiscNumber, &f.TrackNumber, &fileIndex, &f.FilePath,
		&sizeBytes, &f.State, &f.UpdatedAt)
	if err != nil {
		return DebridContentFile{}, err
	}
	f.FileIndex = int32(fileIndex)
	if sizeBytes > 0 {
		f.SizeBytes = uint64(sizeBytes)
	}
	return f, nil
}
