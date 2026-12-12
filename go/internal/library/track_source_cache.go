package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

const (
	// TrackSourceMaxRows bounds total cached track-to-source mappings in SQLite.
	TrackSourceMaxRows = 10000

	TrackSourceTTLYouTubeMusic   = 14 * 24 * time.Hour
	TrackSourceTTLArchive        = 14 * 24 * time.Hour
	TrackSourceTTLPublicSwarm    = 7 * 24 * time.Hour
	TrackSourceTTLPeerPolisGroup = 24 * time.Hour
	TrackSourceTTLDebridCached   = 6 * time.Hour
)

// TrackSourceEntry is a durable, secret-free mapping from one track to a
// specific playable container entry (YouTube Art Track, Archive file, Debrid
// cached torrent file, public BitTorrent file, or PeerPolis group content).
type TrackSourceEntry struct {
	TrackKey             string
	NormKey              string
	RecordingMBID        string
	AlbumKey             string
	AlbumMBID            string
	SourceKind           string
	SourceKey            string
	ProviderID           string
	ProviderKind         string
	ProviderName         string
	Delivery             string
	Tier                 int
	Visibility           string
	GroupID              string
	GroupName            string
	YouTubeVideoID       string
	YouTubeAlbumID       string
	YouTubeVideoType     string
	YouTubeOfficialAlbum bool
	ArchiveIdentifier    string
	ArchiveFileName      string
	ArchiveTransport     string
	ArchiveSeedable      bool
	InfoHash             string
	InfoHashV2           string
	PiecesRoot           string
	FileIndex            int32
	FileName             string
	ReleaseTitle         string
	DebridProviderID     string
	DebridProviderName   string
	DebridProviderKind   string
	Codec                string
	MimeType             string
	BitrateKbps          int
	SampleRateHz         int
	BitDepth             int
	Channels             int
	QualityProbed        bool
	SizeBytes            uint64
	Seeders              int
	Score                float64
	CreatedAt            int64
	UpdatedAt            int64
	LastUsedAt           int64
	ExpiresAt            int64
	FailCount            int
}

// TrackSourceCache persists per-track resolved container locators in SQLite.
type TrackSourceCache struct {
	db  *DB
	now func() time.Time
}

// NewTrackSourceCache creates a TrackSourceCache backed by db.
func NewTrackSourceCache(db *DB) *TrackSourceCache {
	return &TrackSourceCache{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic testing.
func (c *TrackSourceCache) WithClock(fn func() time.Time) *TrackSourceCache {
	if c != nil && fn != nil {
		c.now = fn
	}
	return c
}

func (c *TrackSourceCache) ready() error {
	if c == nil || c.db == nil {
		return errors.New("track source cache is not initialized")
	}
	return nil
}

// TTLForSourceKind returns the freshness window for a canonical source kind.
func TTLForSourceKind(kind string) time.Duration {
	switch strings.TrimSpace(kind) {
	case "youtube_music":
		return TrackSourceTTLYouTubeMusic
	case "archive":
		return TrackSourceTTLArchive
	case "debrid_cached":
		return TrackSourceTTLDebridCached
	case "peerpolis_groups":
		return TrackSourceTTLPeerPolisGroup
	default:
		return TrackSourceTTLPublicSwarm
	}
}

// TrackSourceCanonicalKey returns the primary lookup key for a track.
// Prefers MusicBrainz recording ID when known; falls back to normalized artist|title.
func TrackSourceCanonicalKey(recordingMBID, artist, title string) string {
	mbid := strings.ToLower(strings.TrimSpace(recordingMBID))
	if mbid != "" {
		return "mbid:" + mbid
	}
	return TrackSourceNormalizedKey(artist, title)
}

// TrackSourceNormalizedKey builds a deterministic normalized fallback key from artist + title.
func TrackSourceNormalizedKey(artist, title string) string {
	na := normalizeCacheToken(artist)
	nt := normalizeCacheToken(title)
	if nt == "" {
		return ""
	}
	return "norm:" + na + "|" + nt
}

func normalizeCacheToken(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// sanitizeCacheField rejects URLs, magnets, or tokens so secret/ephemeral links
// never reach persistent storage.
func sanitizeCacheField(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "http://") ||
		strings.Contains(lower, "https://") ||
		strings.HasPrefix(lower, "magnet:") ||
		strings.Contains(lower, "apikey=") ||
		strings.Contains(lower, "token=") {
		return ""
	}
	return s
}

func sanitizeTrackSourceEntry(e TrackSourceEntry, now time.Time) (TrackSourceEntry, bool) {
	e.RecordingMBID = strings.ToLower(strings.TrimSpace(e.RecordingMBID))
	e.TrackKey = strings.TrimSpace(e.TrackKey)
	e.NormKey = strings.TrimSpace(e.NormKey)
	if e.TrackKey == "" {
		return TrackSourceEntry{}, false
	}
	e.SourceKind = strings.TrimSpace(e.SourceKind)
	e.SourceKey = sanitizeCacheField(e.SourceKey)
	if e.SourceKind == "" || e.SourceKey == "" {
		return TrackSourceEntry{}, false
	}
	e.AlbumKey = sanitizeCacheField(e.AlbumKey)
	e.AlbumMBID = strings.ToLower(strings.TrimSpace(e.AlbumMBID))
	e.ProviderID = sanitizeCacheField(e.ProviderID)
	e.ProviderKind = sanitizeCacheField(e.ProviderKind)
	e.ProviderName = sanitizeCacheField(e.ProviderName)
	e.Delivery = sanitizeCacheField(e.Delivery)
	e.Visibility = sanitizeCacheField(e.Visibility)
	e.GroupID = sanitizeCacheField(e.GroupID)
	e.GroupName = sanitizeCacheField(e.GroupName)
	e.YouTubeVideoID = sanitizeCacheField(e.YouTubeVideoID)
	e.YouTubeAlbumID = sanitizeCacheField(e.YouTubeAlbumID)
	e.YouTubeVideoType = sanitizeCacheField(e.YouTubeVideoType)
	e.ArchiveIdentifier = sanitizeCacheField(e.ArchiveIdentifier)
	e.ArchiveFileName = sanitizeCacheField(e.ArchiveFileName)
	e.ArchiveTransport = sanitizeCacheField(e.ArchiveTransport)
	e.InfoHash = strings.ToLower(sanitizeCacheField(e.InfoHash))
	e.InfoHashV2 = strings.ToLower(sanitizeCacheField(e.InfoHashV2))
	e.PiecesRoot = strings.ToLower(sanitizeCacheField(e.PiecesRoot))
	e.FileName = sanitizeCacheField(e.FileName)
	e.ReleaseTitle = sanitizeCacheField(e.ReleaseTitle)
	e.DebridProviderID = sanitizeCacheField(e.DebridProviderID)
	e.DebridProviderName = sanitizeCacheField(e.DebridProviderName)
	e.DebridProviderKind = sanitizeCacheField(e.DebridProviderKind)
	e.Codec = sanitizeCacheField(e.Codec)
	e.MimeType = sanitizeCacheField(e.MimeType)

	nowUnix := now.Unix()
	if e.CreatedAt == 0 {
		e.CreatedAt = nowUnix
	}
	e.UpdatedAt = nowUnix
	if e.LastUsedAt == 0 {
		e.LastUsedAt = nowUnix
	}
	if e.ExpiresAt == 0 {
		e.ExpiresAt = now.Add(TTLForSourceKind(e.SourceKind)).Unix()
	}
	return e, true
}

// UpsertBatch persists one or more sanitized TrackSourceEntries inside a single
// SQLite transaction and enforces the TrackSourceMaxRows LRU bound.
func (c *TrackSourceCache) UpsertBatch(ctx context.Context, entries []TrackSourceEntry) error {
	if err := c.ready(); err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	now := c.now()
	clean := make([]TrackSourceEntry, 0, len(entries))
	for _, e := range entries {
		if sc, ok := sanitizeTrackSourceEntry(e, now); ok {
			clean = append(clean, sc)
		}
	}
	if len(clean) == 0 {
		return nil
	}

	tx, err := c.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO track_source_cache (
    track_key, norm_key, recording_mbid, album_key, album_mbid,
    source_kind, source_key, provider_id, provider_kind, provider_name,
    delivery, tier, visibility, group_id, group_name,
    youtube_video_id, youtube_album_id, youtube_video_type, youtube_official_album,
    archive_identifier, archive_file_name, archive_transport, archive_seedable,
    info_hash, info_hash_v2, pieces_root, file_index, file_name, release_title,
    debrid_provider_id, debrid_provider_name, debrid_provider_kind,
    codec, mime_type, bitrate_kbps, sample_rate_hz, bit_depth, channels,
    quality_probed, size_bytes, seeders, score,
    created_at, updated_at, last_used_at, expires_at, fail_count
) VALUES (
    ?, ?, ?, ?, ?,
    ?, ?, ?, ?, ?,
    ?, ?, ?, ?, ?,
    ?, ?, ?, ?,
    ?, ?, ?, ?,
    ?, ?, ?, ?, ?, ?,
    ?, ?, ?,
    ?, ?, ?, ?, ?, ?,
    ?, ?, ?, ?,
    ?, ?, ?, ?, 0
)
ON CONFLICT(track_key, source_key) DO UPDATE SET
    norm_key = CASE WHEN excluded.norm_key != '' THEN excluded.norm_key ELSE track_source_cache.norm_key END,
    recording_mbid = CASE WHEN excluded.recording_mbid != '' THEN excluded.recording_mbid ELSE track_source_cache.recording_mbid END,
    album_key = CASE WHEN excluded.album_key != '' THEN excluded.album_key ELSE track_source_cache.album_key END,
    album_mbid = CASE WHEN excluded.album_mbid != '' THEN excluded.album_mbid ELSE track_source_cache.album_mbid END,
    source_kind = excluded.source_kind,
    provider_id = excluded.provider_id,
    provider_kind = excluded.provider_kind,
    provider_name = excluded.provider_name,
    delivery = excluded.delivery,
    tier = excluded.tier,
    visibility = excluded.visibility,
    group_id = excluded.group_id,
    group_name = excluded.group_name,
    youtube_video_id = excluded.youtube_video_id,
    youtube_album_id = excluded.youtube_album_id,
    youtube_video_type = excluded.youtube_video_type,
    youtube_official_album = excluded.youtube_official_album,
    archive_identifier = excluded.archive_identifier,
    archive_file_name = excluded.archive_file_name,
    archive_transport = excluded.archive_transport,
    archive_seedable = excluded.archive_seedable,
    info_hash = excluded.info_hash,
    info_hash_v2 = excluded.info_hash_v2,
    pieces_root = excluded.pieces_root,
    file_index = excluded.file_index,
    file_name = excluded.file_name,
    release_title = excluded.release_title,
    debrid_provider_id = excluded.debrid_provider_id,
    debrid_provider_name = excluded.debrid_provider_name,
    debrid_provider_kind = excluded.debrid_provider_kind,
    codec = excluded.codec,
    mime_type = excluded.mime_type,
    bitrate_kbps = excluded.bitrate_kbps,
    sample_rate_hz = excluded.sample_rate_hz,
    bit_depth = excluded.bit_depth,
    channels = excluded.channels,
    quality_probed = excluded.quality_probed,
    size_bytes = excluded.size_bytes,
    seeders = excluded.seeders,
    score = excluded.score,
    updated_at = excluded.updated_at,
    last_used_at = excluded.last_used_at,
    expires_at = excluded.expires_at,
    fail_count = 0`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, e := range clean {
		if _, err := stmt.ExecContext(ctx,
			e.TrackKey, e.NormKey, e.RecordingMBID, e.AlbumKey, e.AlbumMBID,
			e.SourceKind, e.SourceKey, e.ProviderID, e.ProviderKind, e.ProviderName,
			e.Delivery, e.Tier, e.Visibility, e.GroupID, e.GroupName,
			e.YouTubeVideoID, e.YouTubeAlbumID, e.YouTubeVideoType, boolToInt(e.YouTubeOfficialAlbum),
			e.ArchiveIdentifier, e.ArchiveFileName, e.ArchiveTransport, boolToInt(e.ArchiveSeedable),
			e.InfoHash, e.InfoHashV2, e.PiecesRoot, e.FileIndex, e.FileName, e.ReleaseTitle,
			e.DebridProviderID, e.DebridProviderName, e.DebridProviderKind,
			e.Codec, e.MimeType, e.BitrateKbps, e.SampleRateHz, e.BitDepth, e.Channels,
			boolToInt(e.QualityProbed), int64(e.SizeBytes), e.Seeders, e.Score,
			e.CreatedAt, e.UpdatedAt, e.LastUsedAt, e.ExpiresAt,
		); err != nil {
			return err
		}
	}

	if err := pruneTrackSourceCacheTx(ctx, tx, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneTrackSourceCacheTx(ctx context.Context, tx *sql.Tx, nowUnix int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM track_source_cache WHERE expires_at <= ? OR fail_count >= 2`, nowUnix); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM track_source_cache`).Scan(&count); err != nil {
		return err
	}
	if count <= TrackSourceMaxRows {
		return nil
	}
	excess := count - TrackSourceMaxRows
	_, err := tx.ExecContext(ctx, `
DELETE FROM track_source_cache
WHERE rowid IN (
    SELECT rowid FROM track_source_cache
    ORDER BY last_used_at ASC, updated_at ASC
    LIMIT ?
)`, excess)
	return err
}

// LookupTrack returns unexpired, healthy cached entries matching recordingMBID or
// normalized artist+title, and touches their last_used_at timestamp.
func (c *TrackSourceCache) LookupTrack(ctx context.Context, recordingMBID, artist, title string) ([]TrackSourceEntry, error) {
	return c.lookupTrack(ctx, recordingMBID, artist, title, true)
}

// LookupTrackForMatch performs the same lookup without refreshing last_used_at.
// Matching is not a use of a source, so playlist import (including dry runs)
// must not mutate cache LRU state.
func (c *TrackSourceCache) LookupTrackForMatch(ctx context.Context, recordingMBID, artist, title string) ([]TrackSourceEntry, error) {
	return c.lookupTrack(ctx, recordingMBID, artist, title, false)
}

// trackSourceCacheSelectColumns is the canonical row shape shared by every
// cache lookup. Keep it in sync with scanTrackSourceEntry.
const trackSourceCacheSelectColumns = `
    track_key, norm_key, recording_mbid, album_key, album_mbid,
    source_kind, source_key, provider_id, provider_kind, provider_name,
    delivery, tier, visibility, group_id, group_name,
    youtube_video_id, youtube_album_id, youtube_video_type, youtube_official_album,
    archive_identifier, archive_file_name, archive_transport, archive_seedable,
    info_hash, info_hash_v2, pieces_root, file_index, file_name, release_title,
    debrid_provider_id, debrid_provider_name, debrid_provider_kind,
    codec, mime_type, bitrate_kbps, sample_rate_hz, bit_depth, channels,
    quality_probed, size_bytes, seeders, score,
    created_at, updated_at, last_used_at, expires_at, fail_count`

func scanTrackSourceEntry(rows *sql.Rows) (TrackSourceEntry, error) {
	var e TrackSourceEntry
	var officialInt, seedableInt, probedInt int
	var fileIdx int64
	var sizeBytes int64
	if err := rows.Scan(
		&e.TrackKey, &e.NormKey, &e.RecordingMBID, &e.AlbumKey, &e.AlbumMBID,
		&e.SourceKind, &e.SourceKey, &e.ProviderID, &e.ProviderKind, &e.ProviderName,
		&e.Delivery, &e.Tier, &e.Visibility, &e.GroupID, &e.GroupName,
		&e.YouTubeVideoID, &e.YouTubeAlbumID, &e.YouTubeVideoType, &officialInt,
		&e.ArchiveIdentifier, &e.ArchiveFileName, &e.ArchiveTransport, &seedableInt,
		&e.InfoHash, &e.InfoHashV2, &e.PiecesRoot, &fileIdx, &e.FileName, &e.ReleaseTitle,
		&e.DebridProviderID, &e.DebridProviderName, &e.DebridProviderKind,
		&e.Codec, &e.MimeType, &e.BitrateKbps, &e.SampleRateHz, &e.BitDepth, &e.Channels,
		&probedInt, &sizeBytes, &e.Seeders, &e.Score,
		&e.CreatedAt, &e.UpdatedAt, &e.LastUsedAt, &e.ExpiresAt, &e.FailCount,
	); err != nil {
		return TrackSourceEntry{}, err
	}
	e.YouTubeOfficialAlbum = officialInt != 0
	e.ArchiveSeedable = seedableInt != 0
	e.QualityProbed = probedInt != 0
	e.FileIndex = int32(fileIdx)
	if sizeBytes > 0 {
		e.SizeBytes = uint64(sizeBytes)
	}
	return e, nil
}

func (c *TrackSourceCache) lookupTrack(ctx context.Context, recordingMBID, artist, title string, touch bool) ([]TrackSourceEntry, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	mbid := strings.ToLower(strings.TrimSpace(recordingMBID))
	primaryKey := TrackSourceCanonicalKey(mbid, artist, title)
	normKey := TrackSourceNormalizedKey(artist, title)
	if primaryKey == "" && normKey == "" {
		return nil, nil
	}
	nowUnix := c.now().Unix()

	rows, err := c.db.SQL().QueryContext(ctx, `
SELECT `+trackSourceCacheSelectColumns+`
FROM track_source_cache
WHERE expires_at > ?
  AND fail_count < 2
  AND (
      track_key = ?
      OR (? != '' AND recording_mbid = ?)
      OR (? != '' AND (track_key = ? OR norm_key = ?))
  )
ORDER BY fail_count ASC, score DESC, updated_at DESC`,
		nowUnix, primaryKey, mbid, mbid, normKey, normKey, normKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TrackSourceEntry, 0, 4)
	seenSource := make(map[string]struct{}, 4)
	for rows.Next() {
		e, err := scanTrackSourceEntry(rows)
		if err != nil {
			return nil, err
		}
		if _, dup := seenSource[e.SourceKey]; dup {
			continue
		}
		seenSource[e.SourceKey] = struct{}{}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if touch && len(out) > 0 {
		_, _ = c.db.SQL().ExecContext(ctx, `
UPDATE track_source_cache
SET last_used_at = ?
WHERE expires_at > ?
  AND (track_key = ? OR (? != '' AND recording_mbid = ?) OR (? != '' AND (track_key = ? OR norm_key = ?)))`,
			nowUnix, nowUnix, primaryKey, mbid, mbid, normKey, normKey, normKey)
	}
	return out, nil
}

// LookupYouTubeVideo returns live cache rows for one exact YouTube video id.
// It is the only provider identity the client stores, and it is matched only
// when the caller opts in (UI M69.1). The lookup never touches last_used_at and
// never contacts the network.
func (c *TrackSourceCache) LookupYouTubeVideo(ctx context.Context, videoID string) ([]TrackSourceEntry, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return nil, nil
	}
	if err := c.ready(); err != nil {
		return nil, err
	}
	nowUnix := c.now().Unix()
	rows, err := c.db.SQL().QueryContext(ctx, `
SELECT `+trackSourceCacheSelectColumns+`
FROM track_source_cache
WHERE youtube_video_id = ?
  AND expires_at > ?
  AND fail_count < 2
ORDER BY score DESC, updated_at DESC
LIMIT 8`, videoID, nowUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TrackSourceEntry, 0, 2)
	seenSource := make(map[string]struct{}, 2)
	for rows.Next() {
		e, scanErr := scanTrackSourceEntry(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if _, dup := seenSource[e.SourceKey]; dup {
			continue
		}
		seenSource[e.SourceKey] = struct{}{}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// RecentTorrentIdentities returns recent, unexpired torrent source rows that carry
// a v2 info hash. UI M61.1 uses it to build a bounded hash -> album identity index;
// the query uses idx_track_source_cache_lru and is LIMITed. No last_used_at touch.
func (c *TrackSourceCache) RecentTorrentIdentities(ctx context.Context, limit int) ([]TrackSourceEntry, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 2000
	}
	if limit > 5000 {
		limit = 5000
	}
	ctx = defaultCtx(ctx)
	nowUnix := c.now().Unix()
	rows, err := c.db.SQL().QueryContext(ctx, `
SELECT
    track_key, norm_key, recording_mbid, album_key, album_mbid,
    source_kind, source_key, provider_id, provider_kind, provider_name,
    delivery, tier, visibility, group_id, group_name,
    youtube_video_id, youtube_album_id, youtube_video_type, youtube_official_album,
    archive_identifier, archive_file_name, archive_transport, archive_seedable,
    info_hash, info_hash_v2, pieces_root, file_index, file_name, release_title,
    debrid_provider_id, debrid_provider_name, debrid_provider_kind,
    codec, mime_type, bitrate_kbps, sample_rate_hz, bit_depth, channels,
    quality_probed, size_bytes, seeders, score,
    created_at, updated_at, last_used_at, expires_at, fail_count
FROM track_source_cache
WHERE info_hash_v2 != ''
  AND (expires_at = 0 OR expires_at > ?)
ORDER BY last_used_at DESC, track_key ASC, source_key ASC
LIMIT ?`,
		nowUnix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrackSourceEntry, 0, limit)
	for rows.Next() {
		var e TrackSourceEntry
		var officialInt, seedableInt, probedInt int
		var fileIdx int64
		var sizeBytes int64
		if err := rows.Scan(
			&e.TrackKey, &e.NormKey, &e.RecordingMBID, &e.AlbumKey, &e.AlbumMBID,
			&e.SourceKind, &e.SourceKey, &e.ProviderID, &e.ProviderKind, &e.ProviderName,
			&e.Delivery, &e.Tier, &e.Visibility, &e.GroupID, &e.GroupName,
			&e.YouTubeVideoID, &e.YouTubeAlbumID, &e.YouTubeVideoType, &officialInt,
			&e.ArchiveIdentifier, &e.ArchiveFileName, &e.ArchiveTransport, &seedableInt,
			&e.InfoHash, &e.InfoHashV2, &e.PiecesRoot, &fileIdx, &e.FileName, &e.ReleaseTitle,
			&e.DebridProviderID, &e.DebridProviderName, &e.DebridProviderKind,
			&e.Codec, &e.MimeType, &e.BitrateKbps, &e.SampleRateHz, &e.BitDepth, &e.Channels,
			&probedInt, &sizeBytes, &e.Seeders, &e.Score,
			&e.CreatedAt, &e.UpdatedAt, &e.LastUsedAt, &e.ExpiresAt, &e.FailCount,
		); err != nil {
			return nil, err
		}
		e.YouTubeOfficialAlbum = officialInt != 0
		e.ArchiveSeedable = seedableInt != 0
		e.QualityProbed = probedInt != 0
		e.FileIndex = int32(fileIdx)
		if sizeBytes > 0 {
			e.SizeBytes = uint64(sizeBytes)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// MarkSucceeded resets failure count and refreshes last_used_at for a source key.
func (c *TrackSourceCache) MarkSucceeded(ctx context.Context, trackKey, sourceKey string) error {
	if err := c.ready(); err != nil {
		return err
	}
	nowUnix := c.now().Unix()
	_, err := c.db.SQL().ExecContext(ctx, `
UPDATE track_source_cache
SET fail_count = 0, last_used_at = ?
WHERE source_key = ? AND (? = '' OR track_key = ?)`,
		nowUnix, strings.TrimSpace(sourceKey), strings.TrimSpace(trackKey), strings.TrimSpace(trackKey))
	return err
}

// MarkFailed increments fail_count for a source entry and immediately evicts entries
// that hit two failures (or whenever immediate is true).
func (c *TrackSourceCache) MarkFailed(ctx context.Context, trackKey, sourceKey string, immediate bool) error {
	if err := c.ready(); err != nil {
		return err
	}
	sk := strings.TrimSpace(sourceKey)
	tk := strings.TrimSpace(trackKey)
	if sk == "" {
		return nil
	}
	if immediate {
		_, err := c.db.SQL().ExecContext(ctx, `
DELETE FROM track_source_cache
WHERE source_key = ? AND (? = '' OR track_key = ?)`, sk, tk, tk)
		return err
	}
	if _, err := c.db.SQL().ExecContext(ctx, `
UPDATE track_source_cache
SET fail_count = fail_count + 1
WHERE source_key = ? AND (? = '' OR track_key = ?)`, sk, tk, tk); err != nil {
		return err
	}
	_, err := c.db.SQL().ExecContext(ctx, `DELETE FROM track_source_cache WHERE fail_count >= 2`)
	return err
}

// InvalidateAll clears all cached track-source entries.
func (c *TrackSourceCache) InvalidateAll(ctx context.Context) error {
	if err := c.ready(); err != nil {
		return err
	}
	_, err := c.db.SQL().ExecContext(ctx, `DELETE FROM track_source_cache`)
	return err
}

// Count returns total active (unexpired) rows in track_source_cache.
func (c *TrackSourceCache) Count(ctx context.Context) (int, error) {
	if err := c.ready(); err != nil {
		return 0, err
	}
	var n int
	err := c.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM track_source_cache WHERE expires_at > ? AND fail_count < 2`, c.now().Unix()).Scan(&n)
	return n, err
}

// TrackSourceProviderStat reports active entry counts for one cached provider.
type TrackSourceProviderStat struct {
	SourceKind   string `json:"source_kind"`
	ProviderID   string `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	Count        int    `json:"count"`
}

// TrackSourceStats summarizes active TrackSourceCache rows by kind and provider.
type TrackSourceStats struct {
	TotalEntries int                       `json:"total_entries"`
	BySourceKind map[string]int            `json:"by_source_kind"`
	ByProvider   []TrackSourceProviderStat `json:"by_provider"`
}

// Stats returns active counts grouped by source_kind and provider.
func (c *TrackSourceCache) Stats(ctx context.Context) (TrackSourceStats, error) {
	out := TrackSourceStats{
		BySourceKind: map[string]int{},
	}
	if err := c.ready(); err != nil {
		return out, err
	}
	nowUnix := c.now().Unix()
	rows, err := c.db.SQL().QueryContext(ctx, `
		SELECT source_kind, provider_id, COALESCE(MAX(NULLIF(provider_name, '')), provider_id, source_kind), COUNT(*)
		FROM track_source_cache
		WHERE expires_at > ? AND fail_count < 2
		GROUP BY source_kind, provider_id
		ORDER BY COUNT(*) DESC, source_kind ASC, provider_id ASC
	`, nowUnix)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var st TrackSourceProviderStat
		if err := rows.Scan(&st.SourceKind, &st.ProviderID, &st.ProviderName, &st.Count); err != nil {
			return out, err
		}
		out.TotalEntries += st.Count
		out.BySourceKind[st.SourceKind] += st.Count
		out.ByProvider = append(out.ByProvider, st)
	}
	return out, rows.Err()
}

// InvalidateByFilter clears cached track-source entries filtered by optional source_kind
// and/or provider_id, or clears all entries when both filters are empty.
func (c *TrackSourceCache) InvalidateByFilter(ctx context.Context, sourceKind, providerID string) (int64, error) {
	if err := c.ready(); err != nil {
		return 0, err
	}
	sk := strings.ToLower(strings.TrimSpace(sourceKind))
	pid := strings.TrimSpace(providerID)
	res, err := c.db.SQL().ExecContext(ctx, `
		DELETE FROM track_source_cache
		WHERE (? = '' OR source_kind = ?)
		  AND (? = '' OR provider_id = ?)
	`, sk, sk, pid, pid)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
