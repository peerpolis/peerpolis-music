package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// UI Milestone 80: deterministic hashtag navigation over locally available
// catalog metadata.
//
// Hashtags are always derived, never typed by the user. The normalized key is
// stable across case, diacritics and separators ("Jazz Fusion", "jazz-fusion"
// and "#JazzFusion" all map to "jazzfusion"), while the display label keeps the
// nicest variant observed for that key. Nothing here is interpolated into SQL:
// every query is parameterized and every tag is validated before use.

const (
	// HashtagIndexSchemaVersion is bumped when the derivation/index semantics change.
	HashtagIndexSchemaVersion = 1

	HashtagKindArtist = "artist"
	HashtagKindAlbum  = "album"
	HashtagKindTrack  = "track"

	hashtagKeyMinRunes   = 2
	hashtagKeyMaxRunes   = 48
	hashtagLabelMaxRunes = 64
	hashtagRawMaxRunes   = 128
	hashtagMaxPerEntity  = 12

	HashtagDefaultPageLimit     = 50
	HashtagMaxPageLimit         = 100
	HashtagMaxOffset            = 5000
	HashtagDefaultListLimit     = 40
	HashtagMaxListLimit         = 100
	HashtagMaxEntityBatch       = 32
	HashtagDefaultTagsPerEntity = 6
	HashtagMaxTagsPerEntity     = 12

	hashtagRebuildDefaultLimit = 200
	hashtagRebuildMaxLimit     = 1000
	hashtagDrainPerRead        = 50
	hashtagAlbumTrackScanMax   = 200

	hashtagDefaultAccentHex = "#1DB954"

	hashtagSourceCurated          = "curated"
	hashtagSourceLocalMeta        = "local_meta"
	hashtagSourceMusicBrainzGenre = "musicbrainz_genre"
	hashtagSourceMusicBrainzTag   = "musicbrainz_tag"
)

// Hashtag sort modes for ListHashtags.
const (
	HashtagSortCount = "count"
	HashtagSortAlpha = "alpha"
)

// ErrInvalidHashtag reports a tag that is empty, too short, too long or carries
// control/format characters. The command layer maps it to "invalid_tag".
var ErrInvalidHashtag = errors.New("invalid hashtag")

var hashtagSourcePriority = map[string]int{
	hashtagSourceCurated:          100,
	hashtagSourceLocalMeta:        60,
	hashtagSourceMusicBrainzGenre: 40,
	hashtagSourceMusicBrainzTag:   20,
}

// HashtagCounts breaks a tag's reach down by entity kind.
type HashtagCounts struct {
	ArtistCount int `json:"artist_count"`
	AlbumCount  int `json:"album_count"`
	TrackCount  int `json:"track_count"`
	TotalCount  int `json:"total_count"`
}

// HashtagSummary is one row of the tag vocabulary.
type HashtagSummary struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Known bool   `json:"known"`
	HashtagCounts
}

// HashtagRef is the compact chip payload attached to one entity.
type HashtagRef struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	TotalCount int    `json:"total_count"`
}

// HashtagArtist is a tag page artist row.
type HashtagArtist struct {
	MBID            string `json:"mbid"`
	Name            string `json:"name"`
	Disambiguation  string `json:"disambiguation,omitempty"`
	AvatarLocalPath string `json:"avatar_local_path,omitempty"`
	AccentHex       string `json:"accent_hex"`
}

// HashtagAlbum is a tag page album row.
type HashtagAlbum struct {
	ReleaseGroupMBID string `json:"release_group_mbid"`
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	ReleaseType      string `json:"release_type,omitempty"`
	ReleaseDate      string `json:"release_date,omitempty"`
	CoverThumbPath   string `json:"cover_thumb_path,omitempty"`
	AccentHex        string `json:"accent_hex"`
}

// HashtagTrack is a tag page track row. It matches the shape TrackRow already
// consumes so playback and menus work unchanged.
type HashtagTrack struct {
	TrackKey         string `json:"track_key"`
	RecordingMBID    string `json:"recording_mbid,omitempty"`
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	AlbumMBID        string `json:"album_mbid,omitempty"`
	AlbumTitle       string `json:"album_title,omitempty"`
	DurationMS       int64  `json:"duration_ms,omitempty"`
	CoverPath        string `json:"cover_path,omitempty"`
	AvailabilityTier string `json:"availability_tier"`
}

// HashtagTruncated reports which groups were cut by the page limit.
type HashtagTruncated struct {
	Artists bool `json:"artists"`
	Albums  bool `json:"albums"`
	Tracks  bool `json:"tracks"`
}

// HashtagPage is the full tag page payload.
type HashtagPage struct {
	Tag       HashtagSummary   `json:"tag"`
	Artists   []HashtagArtist  `json:"artists"`
	Albums    []HashtagAlbum   `json:"albums"`
	Tracks    []HashtagTrack   `json:"tracks"`
	Truncated HashtagTruncated `json:"truncated"`
	Indexing  bool             `json:"indexing"`
	Limit     int              `json:"limit"`
	Offset    int              `json:"offset"`
}

// HashtagStatus reports index health for the startup driver and the UI empty states.
type HashtagStatus struct {
	SchemaVersion     int    `json:"schema_version"`
	Built             bool   `json:"built"`
	Building          bool   `json:"building"`
	Stale             bool   `json:"stale"`
	Entities          int    `json:"entities"`
	Links             int    `json:"links"`
	Tags              int    `json:"tags"`
	Dirty             int    `json:"dirty"`
	LastFullBuildUnix int64  `json:"last_full_build_unix"`
	LastError         string `json:"last_error"`
}

// HashtagRebuildReport is one bounded rebuild batch.
type HashtagRebuildReport struct {
	Processed         int   `json:"processed"`
	Remaining         int   `json:"remaining"`
	Done              bool  `json:"done"`
	Entities          int   `json:"entities"`
	Links             int   `json:"links"`
	Tags              int   `json:"tags"`
	Derived           int   `json:"derived"`
	Unchanged         int   `json:"unchanged"`
	LinksRemoved      int   `json:"links_removed"`
	InvalidTags       int   `json:"invalid_tags"`
	LastFullBuildUnix int64 `json:"last_full_build_unix"`
}

// HashtagEntityQuery is one chip lookup: an entity reference plus optional
// catalog context used only for identity/display (never as a tag source).
type HashtagEntityQuery struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	ArtistMBID string `json:"artist_mbid,omitempty"`
	AlbumMBID  string `json:"album_mbid,omitempty"`
	Title      string `json:"title,omitempty"`
	ArtistName string `json:"artist_name,omitempty"`
	AlbumTitle string `json:"album_title,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	CoverPath  string `json:"cover_path,omitempty"`
}

// HashtagEntityTags is the chip answer for one entity.
type HashtagEntityTags struct {
	Kind      string       `json:"kind"`
	ID        string       `json:"id"`
	Refreshed bool         `json:"refreshed"`
	Hashtags  []HashtagRef `json:"hashtags"`
}

// HashtagStore owns the derived tag index.
type HashtagStore struct {
	db  *DB
	mu  sync.Mutex
	now func() time.Time
}

// NewHashtagStore creates a HashtagStore backed by db.
func NewHashtagStore(db *DB) *HashtagStore {
	return &HashtagStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *HashtagStore) WithClock(fn func() time.Time) *HashtagStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// ---------------------------------------------------------------------------
// Normalization
// ---------------------------------------------------------------------------

func foldHashtagText(value string) string {
	chain := transform.Chain(
		norm.NFKC,
		cases.Fold(),
		norm.NFD,
		runes.Remove(runes.In(unicode.Mn)),
		norm.NFC,
	)
	folded, _, err := transform.String(chain, value)
	if err != nil {
		return strings.ToLower(value)
	}
	return folded
}

func hasUnsafeHashtagRunes(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

// SanitizeHashtagLabel trims a raw tag into its display form. It rejects
// control/format characters (including bidi overrides) and over-long input.
func SanitizeHashtagLabel(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if utf8.RuneCountInString(value) > hashtagRawMaxRunes {
		return "", ErrInvalidHashtag
	}
	for strings.HasPrefix(value, "#") {
		value = strings.TrimSpace(strings.TrimPrefix(value, "#"))
	}
	if value == "" || hasUnsafeHashtagRunes(value) {
		return "", ErrInvalidHashtag
	}
	value = norm.NFKC.String(value)
	if hasUnsafeHashtagRunes(value) {
		return "", ErrInvalidHashtag
	}
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return "", ErrInvalidHashtag
	}
	value = strings.Join(fields, " ")
	if utf8.RuneCountInString(value) > hashtagLabelMaxRunes {
		return "", ErrInvalidHashtag
	}
	return value, nil
}

// HashtagKey computes the deterministic normalized key for a raw tag.
func HashtagKey(raw string) (string, error) {
	label, err := SanitizeHashtagLabel(raw)
	if err != nil {
		return "", err
	}
	folded := foldHashtagText(label)
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	key := b.String()
	n := utf8.RuneCountInString(key)
	if n < hashtagKeyMinRunes || n > hashtagKeyMaxRunes {
		return "", ErrInvalidHashtag
	}
	return key, nil
}

func sanitizeHashtagDisplay(value string, maxRunes int) string {
	value = strings.TrimSpace(norm.NFKC.String(value))
	if value == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			continue
		}
		b.WriteRune(r)
	}
	value = strings.Join(strings.Fields(b.String()), " ")
	if maxRunes > 0 && utf8.RuneCountInString(value) > maxRunes {
		value = string([]rune(value)[:maxRunes])
	}
	return value
}

// ---------------------------------------------------------------------------
// Dirty queue
// ---------------------------------------------------------------------------

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func validHashtagKind(kind string) bool {
	switch kind {
	case HashtagKindArtist, HashtagKindAlbum, HashtagKindTrack:
		return true
	}
	return false
}

func markHashtagDirtyAt(ctx context.Context, ex sqlExecer, kind, id string, nowUnix int64) error {
	kind = strings.TrimSpace(kind)
	id = strings.TrimSpace(id)
	if ex == nil || id == "" || !validHashtagKind(kind) {
		return nil
	}
	_, err := ex.ExecContext(ctx,
		`INSERT INTO hashtag_dirty (entity_kind, entity_id, queued_at_unix)
		 VALUES (?, ?, ?)
		 ON CONFLICT(entity_kind, entity_id) DO UPDATE SET
		     queued_at_unix = excluded.queued_at_unix`,
		kind, id, nowUnix,
	)
	return err
}

// markHashtagDirty is best-effort: a library write must never fail because the
// derived index could not be queued.
func (s *LibraryStore) markHashtagDirty(ctx context.Context, entries ...HashtagEntityQuery) {
	if s == nil || s.db == nil {
		return
	}
	nowUnix := s.now().UTC().Unix()
	for _, entry := range entries {
		if entry.ID == "" {
			continue
		}
		_ = markHashtagDirtyAt(ctx, s.db.SQL(), entry.Kind, entry.ID, nowUnix)
	}
}

func hashtagEntityQueriesForTrack(track LibraryTrack) []HashtagEntityQuery {
	out := make([]HashtagEntityQuery, 0, 3)
	if strings.TrimSpace(track.TrackKey) != "" {
		out = append(out, HashtagEntityQuery{Kind: HashtagKindTrack, ID: strings.TrimSpace(track.TrackKey)})
	}
	if strings.TrimSpace(track.ArtistMBID) != "" {
		out = append(out, HashtagEntityQuery{Kind: HashtagKindArtist, ID: strings.TrimSpace(track.ArtistMBID)})
	}
	if strings.TrimSpace(track.AlbumMBID) != "" {
		out = append(out, HashtagEntityQuery{Kind: HashtagKindAlbum, ID: strings.TrimSpace(track.AlbumMBID)})
	}
	return out
}

// ---------------------------------------------------------------------------
// Reads
// ---------------------------------------------------------------------------

// Status reports index health and staleness.
func (s *HashtagStore) Status(ctx context.Context) (HashtagStatus, error) {
	ctx = defaultCtx(ctx)
	out := HashtagStatus{SchemaVersion: HashtagIndexSchemaVersion}
	if s == nil || s.db == nil {
		return out, errors.New("hashtag store is not initialized")
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_entity_refs`).Scan(&out.Entities); err != nil {
		return out, fmt.Errorf("count hashtag entities: %w", err)
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_links`).Scan(&out.Links); err != nil {
		return out, fmt.Errorf("count hashtag links: %w", err)
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT tag_key) FROM hashtag_links`).Scan(&out.Tags); err != nil {
		return out, fmt.Errorf("count hashtags: %w", err)
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_dirty`).Scan(&out.Dirty); err != nil {
		return out, fmt.Errorf("count dirty hashtag entities: %w", err)
	}
	state, err := s.readState(ctx)
	if err != nil {
		return out, err
	}
	out.LastFullBuildUnix = parseInt64(state["last_full_build_unix"])
	out.LastError = state["last_error"]
	out.Building = state["building"] == "1"
	out.Built = out.LastFullBuildUnix > 0 && !out.Building
	fingerprint, err := s.sourceFingerprint(ctx)
	if err != nil {
		return out, err
	}
	out.Stale = out.Dirty > 0 || out.Building || !out.Built || fingerprint != state["fingerprint"]
	return out, nil
}

// ListHashtags returns the tag vocabulary, optionally filtered by a normalized prefix.
func (s *HashtagStore) ListHashtags(ctx context.Context, query string, limit, offset int, sortBy string) ([]HashtagSummary, int, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = HashtagDefaultListLimit
	}
	if limit > HashtagMaxListLimit {
		limit = HashtagMaxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	if offset > HashtagMaxOffset {
		offset = HashtagMaxOffset
	}
	if sortBy != HashtagSortAlpha {
		sortBy = HashtagSortCount
	}

	lower := ""
	upper := string(rune(0x10FFFF))
	if strings.TrimSpace(query) != "" {
		key, err := HashtagKey(query)
		if err != nil {
			// A partial prefix that is not yet a valid tag matches nothing.
			return []HashtagSummary{}, 0, nil
		}
		lower = key
		upper = key + string(rune(0x10FFFF))
	}

	var total int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT tag_key) FROM hashtag_links
		 WHERE tag_key >= ? AND tag_key < ?`,
		lower, upper,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count hashtags: %w", err)
	}

	order := "total DESC, l.tag_key ASC"
	if sortBy == HashtagSortAlpha {
		order = "l.tag_key ASC"
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT l.tag_key, h.label,
		        SUM(CASE WHEN l.entity_kind = 'artist' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN l.entity_kind = 'album' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN l.entity_kind = 'track' THEN 1 ELSE 0 END),
		        COUNT(*) AS total
		   FROM hashtag_links l
		   JOIN hashtags h ON h.tag_key = l.tag_key
		  WHERE l.tag_key >= ? AND l.tag_key < ?
		  GROUP BY l.tag_key, h.label
		  ORDER BY `+order+`
		  LIMIT ? OFFSET ?`,
		lower, upper, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list hashtags: %w", err)
	}
	defer rows.Close()

	out := make([]HashtagSummary, 0, limit)
	for rows.Next() {
		var item HashtagSummary
		item.Known = true
		if err := rows.Scan(&item.Key, &item.Label, &item.ArtistCount, &item.AlbumCount, &item.TrackCount, &item.TotalCount); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// Page resolves one tag into its artists, albums and tracks.
func (s *HashtagStore) Page(ctx context.Context, rawTag string, kinds []string, limit, offset int) (HashtagPage, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = HashtagDefaultPageLimit
	}
	if limit > HashtagMaxPageLimit {
		limit = HashtagMaxPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	if offset > HashtagMaxOffset {
		offset = HashtagMaxOffset
	}

	label, err := SanitizeHashtagLabel(rawTag)
	if err != nil {
		return HashtagPage{}, err
	}
	key, err := HashtagKey(rawTag)
	if err != nil {
		return HashtagPage{}, err
	}
	wanted := normalizeHashtagKinds(kinds)

	page := HashtagPage{
		Tag:     HashtagSummary{Key: key, Label: label},
		Artists: make([]HashtagArtist, 0),
		Albums:  make([]HashtagAlbum, 0),
		Tracks:  make([]HashtagTrack, 0),
		Limit:   limit,
		Offset:  offset,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Reflect local writes that happened since the last rebuild before reading.
	_, _ = s.drainDirtyLocked(ctx, hashtagDrainPerRead, s.now().UTC().Unix(), nil)

	counts, err := s.tagCountsLocked(ctx, key)
	if err != nil {
		return page, err
	}
	page.Tag.HashtagCounts = counts
	page.Tag.Known = counts.TotalCount > 0
	if stored, ok, err := s.tagLabelLocked(ctx, key); err != nil {
		return page, err
	} else if ok {
		page.Tag.Label = stored
		page.Tag.Known = true
	} else if counts.TotalCount > 0 {
		page.Tag.Known = true
	}
	page.Indexing, err = s.indexingLocked(ctx)
	if err != nil {
		return page, err
	}

	if !page.Tag.Known {
		return page, nil
	}
	if wanted[HashtagKindArtist] {
		rows, truncated, err := s.pageArtistsLocked(ctx, key, limit, offset)
		if err != nil {
			return page, err
		}
		page.Artists, page.Truncated.Artists = rows, truncated
	}
	if wanted[HashtagKindAlbum] {
		rows, truncated, err := s.pageAlbumsLocked(ctx, key, limit, offset)
		if err != nil {
			return page, err
		}
		page.Albums, page.Truncated.Albums = rows, truncated
	}
	if wanted[HashtagKindTrack] {
		rows, truncated, err := s.pageTracksLocked(ctx, key, limit, offset)
		if err != nil {
			return page, err
		}
		page.Tracks, page.Truncated.Tracks = rows, truncated
	}
	return page, nil
}

// HashtagsForEntities returns chips for a bounded batch of entities, indexing
// each one on demand (idempotent) so a freshly opened page never shows stale tags.
func (s *HashtagStore) HashtagsForEntities(ctx context.Context, entities []HashtagEntityQuery, limitTags int) ([]HashtagEntityTags, error) {
	ctx = defaultCtx(ctx)
	if len(entities) > HashtagMaxEntityBatch {
		return nil, fmt.Errorf("at most %d entities are allowed per request", HashtagMaxEntityBatch)
	}
	if limitTags <= 0 {
		limitTags = HashtagDefaultTagsPerEntity
	}
	if limitTags > HashtagMaxTagsPerEntity {
		limitTags = HashtagMaxTagsPerEntity
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nowUnix := s.now().UTC().Unix()
	out := make([]HashtagEntityTags, 0, len(entities))
	seen := make(map[string]struct{}, len(entities))
	for _, entity := range entities {
		kind := strings.TrimSpace(entity.Kind)
		id := strings.TrimSpace(entity.ID)
		if !validHashtagKind(kind) || id == "" {
			out = append(out, HashtagEntityTags{Kind: kind, ID: id, Hashtags: []HashtagRef{}})
			continue
		}
		entity.Kind, entity.ID = kind, id
		dedupe := kind + "\x00" + id
		if _, dup := seen[dedupe]; dup {
			continue
		}
		seen[dedupe] = struct{}{}

		changed, _, _, err := s.ensureEntityLocked(ctx, entity, nowUnix)
		if err != nil {
			return nil, err
		}
		tags, err := s.entityTagsLocked(ctx, kind, id, limitTags)
		if err != nil {
			return nil, err
		}
		out = append(out, HashtagEntityTags{Kind: kind, ID: id, Refreshed: changed, Hashtags: tags})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Rebuild
// ---------------------------------------------------------------------------

// Rebuild advances the derived index by at most limit entities. It drains the
// dirty queue first and then resumes the resumable full pass.
func (s *HashtagStore) Rebuild(ctx context.Context, limit int, reset bool) (HashtagRebuildReport, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return HashtagRebuildReport{}, errors.New("hashtag store is not initialized")
	}
	if limit <= 0 {
		limit = hashtagRebuildDefaultLimit
	}
	if limit > hashtagRebuildMaxLimit {
		limit = hashtagRebuildMaxLimit
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	report := HashtagRebuildReport{}
	nowUnix := s.now().UTC().Unix()
	if reset {
		if err := s.resetLocked(ctx); err != nil {
			return report, err
		}
	}

	if _, err := s.drainDirtyLocked(ctx, limit, nowUnix, &report); err != nil {
		s.setStateLocked(ctx, "last_error", err.Error(), nowUnix)
		return report, err
	}
	budget := limit - report.Processed

	building, err := s.stateValueLocked(ctx, "building")
	if err != nil {
		return report, err
	}
	if budget > 0 {
		if building != "1" {
			fingerprint, err := s.sourceFingerprint(ctx)
			if err != nil {
				return report, err
			}
			stored, err := s.stateValueLocked(ctx, "fingerprint")
			if err != nil {
				return report, err
			}
			if !reset && fingerprint == stored && report.Processed == 0 {
				report.Done = true
			} else {
				total, err := s.countUniverseLocked(ctx)
				if err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "building", "1", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "cursor_kind", "", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "cursor_id", "", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "build_total", fmt.Sprintf("%d", total), nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "build_processed", "0", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "fingerprint", fingerprint, nowUnix); err != nil {
					return report, err
				}
				building = "1"
			}
		}
		if building == "1" {
			done, err := s.buildChunkLocked(ctx, budget, nowUnix, &report)
			if err != nil {
				s.setStateLocked(ctx, "last_error", err.Error(), nowUnix)
				return report, err
			}
			if done {
				if err := s.setStateLocked(ctx, "building", "0", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "last_full_build_unix", fmt.Sprintf("%d", nowUnix), nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "build_total", "0", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "build_processed", "0", nowUnix); err != nil {
					return report, err
				}
				if err := s.setStateLocked(ctx, "last_error", "", nowUnix); err != nil {
					return report, err
				}
				report.Done = true
			}
		}
	}

	if err := s.fillReportLocked(ctx, &report); err != nil {
		return report, err
	}
	if !report.Done {
		buildingState, err := s.stateValueLocked(ctx, "building")
		if err != nil {
			return report, err
		}
		if buildingState != "1" {
			report.Done = true
		}
	}
	return report, nil
}

func (s *HashtagStore) buildChunkLocked(ctx context.Context, budget int, nowUnix int64, report *HashtagRebuildReport) (bool, error) {
	cursorKind, err := s.stateValueLocked(ctx, "cursor_kind")
	if err != nil {
		return false, err
	}
	cursorID, err := s.stateValueLocked(ctx, "cursor_id")
	if err != nil {
		return false, err
	}
	entities, err := s.nextUniverseLocked(ctx, cursorKind, cursorID, budget)
	if err != nil {
		return false, err
	}
	for _, entity := range entities {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		changed, removed, invalid, err := s.ensureEntityLocked(ctx, entity, nowUnix)
		if err != nil {
			return false, err
		}
		report.Processed++
		report.LinksRemoved += removed
		report.InvalidTags += invalid
		if changed {
			report.Derived++
		} else {
			report.Unchanged++
		}
		cursorKind, cursorID = entity.Kind, entity.ID
	}
	if err := s.setStateLocked(ctx, "cursor_kind", cursorKind, nowUnix); err != nil {
		return false, err
	}
	if err := s.setStateLocked(ctx, "cursor_id", cursorID, nowUnix); err != nil {
		return false, err
	}
	processed, err := s.stateValueLocked(ctx, "build_processed")
	if err != nil {
		return false, err
	}
	if err := s.setStateLocked(ctx, "build_processed", fmt.Sprintf("%d", parseInt64(processed)+int64(len(entities))), nowUnix); err != nil {
		return false, err
	}

	more, err := s.nextUniverseLocked(ctx, cursorKind, cursorID, 1)
	if err != nil {
		return false, err
	}
	return len(more) == 0, nil
}

func (s *HashtagStore) fillReportLocked(ctx context.Context, report *HashtagRebuildReport) error {
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM hashtag_entity_refs`).Scan(&report.Entities); err != nil {
		return err
	}
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM hashtag_links`).Scan(&report.Links); err != nil {
		return err
	}
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(DISTINCT tag_key) FROM hashtag_links`).Scan(&report.Tags); err != nil {
		return err
	}
	last, err := s.stateValueLocked(ctx, "last_full_build_unix")
	if err != nil {
		return err
	}
	report.LastFullBuildUnix = parseInt64(last)
	total, err := s.stateValueLocked(ctx, "build_total")
	if err != nil {
		return err
	}
	processed, err := s.stateValueLocked(ctx, "build_processed")
	if err != nil {
		return err
	}
	remaining := parseInt64(total) - parseInt64(processed)
	if remaining < 0 {
		remaining = 0
	}
	report.Remaining = int(remaining)
	return nil
}

func (s *HashtagStore) resetLocked(ctx context.Context) error {
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, query := range []string{
		`DELETE FROM hashtag_links`,
		`DELETE FROM hashtag_entity_refs`,
		`DELETE FROM hashtags`,
		`DELETE FROM hashtag_dirty`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	for _, key := range []string{"building", "cursor_kind", "cursor_id", "build_total", "build_processed", "last_full_build_unix", "fingerprint", "last_error"} {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO hashtag_index_state (state_key, value, updated_at_unix)
			 VALUES (?, '', ?)
			 ON CONFLICT(state_key) DO UPDATE SET value = '', updated_at_unix = excluded.updated_at_unix`,
			key, s.now().UTC().Unix(),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *HashtagStore) drainDirtyLocked(ctx context.Context, limit int, nowUnix int64, report *HashtagRebuildReport) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT entity_kind, entity_id FROM hashtag_dirty
		 ORDER BY queued_at_unix ASC, entity_kind ASC, entity_id ASC LIMIT ?`,
		limit,
	)
	if err != nil {
		return 0, fmt.Errorf("list dirty hashtag entities: %w", err)
	}
	type dirtyEntity struct{ kind, id string }
	var pending []dirtyEntity
	for rows.Next() {
		var item dirtyEntity
		if err := rows.Scan(&item.kind, &item.id); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	processed := 0
	for _, item := range pending {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		changed, removed, invalid, err := s.ensureEntityLocked(ctx, HashtagEntityQuery{Kind: item.kind, ID: item.id}, nowUnix)
		if err != nil {
			return processed, err
		}
		if _, err := s.db.SQL().ExecContext(ctx,
			`DELETE FROM hashtag_dirty WHERE entity_kind = ? AND entity_id = ?`,
			item.kind, item.id,
		); err != nil {
			return processed, err
		}
		processed++
		if report != nil {
			report.Processed++
			report.LinksRemoved += removed
			report.InvalidTags += invalid
			if changed {
				report.Derived++
			} else {
				report.Unchanged++
			}
		}
	}
	return processed, nil
}

func (s *HashtagStore) indexingLocked(ctx context.Context) (bool, error) {
	building, err := s.stateValueLocked(ctx, "building")
	if err != nil {
		return false, err
	}
	if building == "1" {
		return true, nil
	}
	var dirty int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM hashtag_dirty`).Scan(&dirty); err != nil {
		return false, err
	}
	return dirty > 0, nil
}

// ---------------------------------------------------------------------------
// Queries
// ---------------------------------------------------------------------------

func normalizeHashtagKinds(kinds []string) map[string]bool {
	if len(kinds) == 0 {
		return map[string]bool{
			HashtagKindArtist: true,
			HashtagKindAlbum:  true,
			HashtagKindTrack:  true,
		}
	}
	out := make(map[string]bool, len(kinds))
	for _, kind := range kinds {
		kind = strings.ToLower(strings.TrimSpace(kind))
		if validHashtagKind(kind) {
			out[kind] = true
		}
	}
	if len(out) == 0 {
		return map[string]bool{
			HashtagKindArtist: true,
			HashtagKindAlbum:  true,
			HashtagKindTrack:  true,
		}
	}
	return out
}

func (s *HashtagStore) tagCountsLocked(ctx context.Context, key string) (HashtagCounts, error) {
	var out HashtagCounts
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT entity_kind, COUNT(*) FROM hashtag_links WHERE tag_key = ? GROUP BY entity_kind`,
		key,
	)
	if err != nil {
		return out, fmt.Errorf("count tag entities: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var count int
		if err := rows.Scan(&kind, &count); err != nil {
			return out, err
		}
		switch kind {
		case HashtagKindArtist:
			out.ArtistCount = count
		case HashtagKindAlbum:
			out.AlbumCount = count
		case HashtagKindTrack:
			out.TrackCount = count
		}
		out.TotalCount += count
	}
	return out, rows.Err()
}

func (s *HashtagStore) tagLabelLocked(ctx context.Context, key string) (string, bool, error) {
	var label string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT label FROM hashtags WHERE tag_key = ?`, key).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return label, true, nil
}

func (s *HashtagStore) pageArtistsLocked(ctx context.Context, key string, limit, offset int) ([]HashtagArtist, bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT e.entity_id, e.title, e.subtitle, e.cover_path, e.accent_hex
		   FROM hashtag_links l
		   JOIN hashtag_entity_refs e
		     ON e.entity_kind = l.entity_kind AND e.entity_id = l.entity_id
		  WHERE l.tag_key = ? AND l.entity_kind = 'artist'
		  ORDER BY e.title COLLATE NOCASE ASC, e.entity_id ASC
		  LIMIT ? OFFSET ?`,
		key, limit+1, offset,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HashtagArtist, 0, limit)
	truncated := false
	for rows.Next() {
		var item HashtagArtist
		var accent string
		if err := rows.Scan(&item.MBID, &item.Name, &item.Disambiguation, &item.AvatarLocalPath, &accent); err != nil {
			return nil, false, err
		}
		item.AccentHex = firstNonEmptyHashtag(accent, hashtagDefaultAccentHex)
		if len(out) == limit {
			truncated = true
			break
		}
		out = append(out, item)
	}
	return out, truncated, rows.Err()
}

func (s *HashtagStore) pageAlbumsLocked(ctx context.Context, key string, limit, offset int) ([]HashtagAlbum, bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT e.entity_id, e.title, e.subtitle, e.artist_mbid, e.cover_path,
		        e.release_type, e.release_date, e.accent_hex
		   FROM hashtag_links l
		   JOIN hashtag_entity_refs e
		     ON e.entity_kind = l.entity_kind AND e.entity_id = l.entity_id
		  WHERE l.tag_key = ? AND l.entity_kind = 'album'
		  ORDER BY e.title COLLATE NOCASE ASC, e.entity_id ASC
		  LIMIT ? OFFSET ?`,
		key, limit+1, offset,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HashtagAlbum, 0, limit)
	truncated := false
	for rows.Next() {
		var item HashtagAlbum
		if err := rows.Scan(&item.ReleaseGroupMBID, &item.Title, &item.ArtistName, &item.ArtistMBID,
			&item.CoverThumbPath, &item.ReleaseType, &item.ReleaseDate, &item.AccentHex); err != nil {
			return nil, false, err
		}
		item.AccentHex = firstNonEmptyHashtag(item.AccentHex, hashtagDefaultAccentHex)
		if len(out) == limit {
			truncated = true
			break
		}
		out = append(out, item)
	}
	return out, truncated, rows.Err()
}

func (s *HashtagStore) pageTracksLocked(ctx context.Context, key string, limit, offset int) ([]HashtagTrack, bool, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT e.track_key, e.recording_mbid, e.title, e.subtitle, e.artist_mbid,
		        e.album_mbid, e.album_title, e.duration_ms, e.cover_path
		   FROM hashtag_links l
		   JOIN hashtag_entity_refs e
		     ON e.entity_kind = l.entity_kind AND e.entity_id = l.entity_id
		  WHERE l.tag_key = ? AND l.entity_kind = 'track'
		  ORDER BY e.title COLLATE NOCASE ASC, e.entity_id ASC
		  LIMIT ? OFFSET ?`,
		key, limit+1, offset,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]HashtagTrack, 0, limit)
	truncated := false
	for rows.Next() {
		var item HashtagTrack
		if err := rows.Scan(&item.TrackKey, &item.RecordingMBID, &item.Title, &item.ArtistName,
			&item.ArtistMBID, &item.AlbumMBID, &item.AlbumTitle, &item.DurationMS, &item.CoverPath); err != nil {
			return nil, false, err
		}
		item.AvailabilityTier = "unknown"
		if item.TrackKey == "" {
			item.TrackKey = item.RecordingMBID
		}
		if len(out) == limit {
			truncated = true
			break
		}
		out = append(out, item)
	}
	return out, truncated, rows.Err()
}

func (s *HashtagStore) entityTagsLocked(ctx context.Context, kind, id string, limit int) ([]HashtagRef, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT l.tag_key, h.label,
		        (SELECT COUNT(*) FROM hashtag_links x WHERE x.tag_key = l.tag_key)
		   FROM hashtag_links l
		   JOIN hashtags h ON h.tag_key = l.tag_key
		  WHERE l.entity_kind = ? AND l.entity_id = ?
		  ORDER BY l.source_rank DESC, l.weight DESC, l.tag_key ASC
		  LIMIT ?`,
		kind, id, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HashtagRef, 0, limit)
	for rows.Next() {
		var item HashtagRef
		if err := rows.Scan(&item.Key, &item.Label, &item.TotalCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// hashtagLabelRank scores a display label deterministically. It prefers a
// mixed-case label that starts uppercase and uses word separators ("Jazz Fusion"),
// then mixed case generally, then an all-caps acronym ("R&B", "AC/DC"), and only
// last an all-lowercase spelling. Ties fall back to the binary-smallest label.
func hashtagLabelRank(label string) int {
	hasUpper, hasLower, firstUpper := false, false, false
	for index, r := range label {
		if unicode.IsUpper(r) {
			hasUpper = true
			if index == 0 {
				firstUpper = true
			}
		}
		if unicode.IsLower(r) {
			hasLower = true
		}
	}
	score := 0
	switch {
	case hasUpper && hasLower && firstUpper:
		score = 3
	case hasUpper && hasLower:
		score = 2
	case hasUpper:
		score = 1
	}
	if strings.Contains(label, " ") {
		score++
	}
	return score
}

func firstNonEmptyHashtag(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func parseInt64(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	var out int64
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0
		}
		out = out*10 + int64(r-'0')
	}
	return out
}

// ---------------------------------------------------------------------------
// State + universe
// ---------------------------------------------------------------------------

func (s *HashtagStore) readState(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT state_key, value FROM hashtag_index_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

func (s *HashtagStore) stateValueLocked(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT value FROM hashtag_index_state WHERE state_key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *HashtagStore) setStateLocked(ctx context.Context, key, value string, nowUnix int64) error {
	_, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO hashtag_index_state (state_key, value, updated_at_unix)
		 VALUES (?, ?, ?)
		 ON CONFLICT(state_key) DO UPDATE SET
		     value = excluded.value,
		     updated_at_unix = excluded.updated_at_unix`,
		key, value, nowUnix,
	)
	return err
}

func (s *HashtagStore) sourceFingerprint(ctx context.Context) (string, error) {
	var liked, playlists, saved, followed, artistCache int64
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT
		   (SELECT COUNT(*) FROM liked_songs),
		   (SELECT COUNT(*) FROM playlist_tracks),
		   (SELECT COUNT(*) FROM saved_albums),
		   (SELECT COUNT(*) FROM followed_artists),
		   (SELECT COUNT(*) FROM metadata_cache WHERE provider = 'musicbrainz' AND entity_type = 'artist')`,
	).Scan(&liked, &playlists, &saved, &followed, &artistCache)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", liked, playlists, saved, followed, artistCache), nil
}

const hashtagUniverseSelect = `
	SELECT kind, id FROM (
	  SELECT 'artist' AS kind, mbid AS id FROM followed_artists
	    WHERE mbid <> '' AND substr(mbid, 1, 7) <> 'artist:'
	  UNION SELECT 'artist', artist_mbid FROM liked_songs WHERE artist_mbid <> ''
	  UNION SELECT 'artist', artist_mbid FROM playlist_tracks WHERE artist_mbid <> ''
	  UNION SELECT 'artist', artist_mbid FROM play_history WHERE artist_mbid <> ''
	  UNION SELECT 'album', release_group_mbid FROM saved_albums WHERE release_group_mbid <> ''
	  UNION SELECT 'album', album_mbid FROM liked_songs WHERE album_mbid <> ''
	  UNION SELECT 'album', album_mbid FROM playlist_tracks WHERE album_mbid <> ''
	  UNION SELECT 'album', album_mbid FROM play_history WHERE album_mbid <> ''
	  UNION SELECT 'track', track_key FROM liked_songs WHERE track_key <> ''
	  UNION SELECT 'track', track_key FROM playlist_tracks WHERE track_key <> ''
	  UNION SELECT 'track', track_key FROM play_history WHERE track_key <> ''
	  UNION SELECT entity_kind, entity_id FROM hashtag_entity_refs
	)`

func (s *HashtagStore) countUniverseLocked(ctx context.Context) (int, error) {
	var total int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+hashtagUniverseSelect+`)`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count hashtag universe: %w", err)
	}
	return total, nil
}

func (s *HashtagStore) nextUniverseLocked(ctx context.Context, cursorKind, cursorID string, limit int) ([]HashtagEntityQuery, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		hashtagUniverseSelect+`
		 WHERE kind > ? OR (kind = ? AND id > ?)
		 ORDER BY kind ASC, id ASC
		 LIMIT ?`,
		cursorKind, cursorKind, cursorID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("next hashtag entities: %w", err)
	}
	defer rows.Close()
	out := make([]HashtagEntityQuery, 0, limit)
	for rows.Next() {
		var item HashtagEntityQuery
		if err := rows.Scan(&item.Kind, &item.ID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Writes
// ---------------------------------------------------------------------------

type hashtagEntityRef struct {
	Kind          string
	ID            string
	Title         string
	Subtitle      string
	CoverPath     string
	AccentHex     string
	ArtistMBID    string
	AlbumMBID     string
	AlbumTitle    string
	RecordingMBID string
	TrackKey      string
	ReleaseType   string
	ReleaseDate   string
	DurationMS    int64
	SourceHash    string
	RefreshedAt   int64
}

type hashtagInputTag struct {
	Label  string
	Source string
	Weight int
}

type hashtagCandidate struct {
	Key       string
	Label     string
	LabelRank int
	Source    string
	Weight    int
}

func mergeHashtagCandidates(tags []hashtagInputTag) ([]hashtagCandidate, int) {
	candidates := make([]hashtagCandidate, 0, len(tags))
	invalid := 0
	for _, tag := range tags {
		label, err := SanitizeHashtagLabel(tag.Label)
		if err != nil {
			invalid++
			continue
		}
		key, err := HashtagKey(label)
		if err != nil {
			invalid++
			continue
		}
		source := strings.TrimSpace(tag.Source)
		if _, ok := hashtagSourcePriority[source]; !ok {
			source = hashtagSourceLocalMeta
		}
		candidates = append(candidates, hashtagCandidate{
			Key: key, Label: label, LabelRank: hashtagLabelRank(label),
			Source: source, Weight: tag.Weight,
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		pi, pj := hashtagSourcePriority[candidates[i].Source], hashtagSourcePriority[candidates[j].Source]
		if pi != pj {
			return pi > pj
		}
		if candidates[i].Weight != candidates[j].Weight {
			return candidates[i].Weight > candidates[j].Weight
		}
		if candidates[i].Label != candidates[j].Label {
			return candidates[i].Label < candidates[j].Label
		}
		return candidates[i].Key < candidates[j].Key
	})
	seen := make(map[string]struct{}, len(candidates))
	out := make([]hashtagCandidate, 0, min(len(candidates), hashtagMaxPerEntity))
	for _, candidate := range candidates {
		if _, dup := seen[candidate.Key]; dup {
			continue
		}
		seen[candidate.Key] = struct{}{}
		out = append(out, candidate)
		if len(out) >= hashtagMaxPerEntity {
			break
		}
	}
	return out, invalid
}

func (s *HashtagStore) ensureEntityLocked(ctx context.Context, query HashtagEntityQuery, nowUnix int64) (bool, int, int, error) {
	derivation, invalid, err := s.deriveEntity(ctx, query)
	if err != nil {
		return false, 0, 0, err
	}
	if !derivation.HasSource {
		return false, 0, invalid, nil
	}
	// A derivation without a displayable title cannot be rendered on a tag page.
	if strings.TrimSpace(derivation.Ref.Title) == "" {
		return false, 0, invalid, nil
	}

	existingHash := ""
	err = s.db.SQL().QueryRowContext(ctx,
		`SELECT source_hash FROM hashtag_entity_refs WHERE entity_kind = ? AND entity_id = ?`,
		derivation.Ref.Kind, derivation.Ref.ID,
	).Scan(&existingHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, 0, 0, err
	}
	if err == nil && existingHash == derivation.Hash {
		// Nothing changed; still keep the display metadata current.
		if _, err := s.db.SQL().ExecContext(ctx,
			`UPDATE hashtag_entity_refs SET
			   title = ?, subtitle = ?, cover_path = ?, accent_hex = ?,
			   artist_mbid = ?, album_mbid = ?, album_title = ?,
			   recording_mbid = ?, track_key = ?, release_type = ?,
			   release_date = ?, duration_ms = ?, refreshed_at_unix = ?
			 WHERE entity_kind = ? AND entity_id = ?`,
			derivation.Ref.Title, derivation.Ref.Subtitle, derivation.Ref.CoverPath, derivation.Ref.AccentHex,
			derivation.Ref.ArtistMBID, derivation.Ref.AlbumMBID, derivation.Ref.AlbumTitle,
			derivation.Ref.RecordingMBID, derivation.Ref.TrackKey, derivation.Ref.ReleaseType,
			derivation.Ref.ReleaseDate, derivation.Ref.DurationMS, nowUnix,
			derivation.Ref.Kind, derivation.Ref.ID,
		); err != nil {
			return false, 0, 0, err
		}
		return false, 0, invalid, nil
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return false, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO hashtag_entity_refs (
		   entity_kind, entity_id, title, subtitle, cover_path, accent_hex,
		   artist_mbid, album_mbid, album_title, recording_mbid, track_key,
		   release_type, release_date, duration_ms, source_hash, refreshed_at_unix
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(entity_kind, entity_id) DO UPDATE SET
		   title = excluded.title,
		   subtitle = excluded.subtitle,
		   cover_path = excluded.cover_path,
		   accent_hex = excluded.accent_hex,
		   artist_mbid = excluded.artist_mbid,
		   album_mbid = excluded.album_mbid,
		   album_title = excluded.album_title,
		   recording_mbid = excluded.recording_mbid,
		   track_key = excluded.track_key,
		   release_type = excluded.release_type,
		   release_date = excluded.release_date,
		   duration_ms = excluded.duration_ms,
		   source_hash = excluded.source_hash,
		   refreshed_at_unix = excluded.refreshed_at_unix`,
		derivation.Ref.Kind, derivation.Ref.ID, derivation.Ref.Title, derivation.Ref.Subtitle,
		derivation.Ref.CoverPath, derivation.Ref.AccentHex, derivation.Ref.ArtistMBID,
		derivation.Ref.AlbumMBID, derivation.Ref.AlbumTitle, derivation.Ref.RecordingMBID,
		derivation.Ref.TrackKey, derivation.Ref.ReleaseType, derivation.Ref.ReleaseDate,
		derivation.Ref.DurationMS, derivation.Hash, nowUnix,
	); err != nil {
		return false, 0, 0, err
	}

	removed := 0
	if len(derivation.Sources) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(derivation.Sources)), ",")
		args := make([]any, 0, len(derivation.Sources)+2)
		args = append(args, derivation.Ref.Kind, derivation.Ref.ID)
		for _, source := range derivation.Sources {
			args = append(args, source)
		}
		res, err := tx.ExecContext(ctx,
			`DELETE FROM hashtag_links WHERE entity_kind = ? AND entity_id = ? AND source IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			return false, 0, 0, err
		}
		if affected, err := res.RowsAffected(); err == nil {
			removed = int(affected)
		}
	}

	for _, tag := range derivation.Tags {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO hashtags (tag_key, label, label_rank, updated_at_unix)
			 VALUES (?, ?, ?, ?)
			 ON CONFLICT(tag_key) DO UPDATE SET
			   label = CASE
			             WHEN excluded.label_rank > hashtags.label_rank
			               OR (excluded.label_rank = hashtags.label_rank AND excluded.label < hashtags.label)
			             THEN excluded.label ELSE hashtags.label END,
			   label_rank = MAX(hashtags.label_rank, excluded.label_rank),
			   updated_at_unix = excluded.updated_at_unix`,
			tag.Key, tag.Label, tag.LabelRank, nowUnix,
		); err != nil {
			return false, 0, 0, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO hashtag_links (tag_key, entity_kind, entity_id, source, source_rank, weight, updated_at_unix)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(tag_key, entity_kind, entity_id) DO UPDATE SET
			   source = excluded.source,
			   source_rank = excluded.source_rank,
			   weight = excluded.weight,
			   updated_at_unix = excluded.updated_at_unix`,
			tag.Key, derivation.Ref.Kind, derivation.Ref.ID, tag.Source,
			hashtagSourcePriority[tag.Source], tag.Weight, nowUnix,
		); err != nil {
			return false, 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, removed, invalid, err
	}
	return true, removed, invalid, nil
}

// HashtagEntitiesFromTracks builds dirty-queue entries for a local track write.
func HashtagEntitiesFromTracks(track LibraryTrack) []HashtagEntityQuery {
	return hashtagEntityQueriesForTrack(track)
}
