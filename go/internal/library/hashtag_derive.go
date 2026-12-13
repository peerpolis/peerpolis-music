package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 80: derivation of hashtags from locally available catalog metadata.
//
// Sources, in priority order:
//   curated (reserved for a future core genre patch), local_meta (genre/genres in
//   the local library rows), musicbrainz_genre and musicbrainz_tag (the cached
//   `mb:artist:<mbid>` payload; tags are used only when genres are absent).
//
// A source is only marked "evaluated" when its data was actually readable. Links
// from an unevaluated source are preserved, so an expired metadata cache can never
// silently erase tags that were indexed from it. A re-derivation with readable
// source data that omits a tag removes that source's link for the entity.

type hashtagDraft struct {
	ref       hashtagEntityRef
	tags      []hashtagInputTag
	sources   []string
	sourceSet map[string]bool
	hashParts []string
	hasSource bool
}

func newHashtagDraft(kind, id string) *hashtagDraft {
	return &hashtagDraft{
		ref:       hashtagEntityRef{Kind: kind, ID: id, AccentHex: hashtagDefaultAccentHex},
		sourceSet: make(map[string]bool, 2),
	}
}

func (d *hashtagDraft) markSource(source string) {
	if source == "" {
		return
	}
	d.hasSource = true
	if d.sourceSet[source] {
		return
	}
	d.sourceSet[source] = true
	d.sources = append(d.sources, source)
	d.hashParts = append(d.hashParts, "source\x00"+source)
}

func (d *hashtagDraft) note(parts ...string) {
	for _, part := range parts {
		d.hashParts = append(d.hashParts, part)
	}
}

func (d *hashtagDraft) finish() (hashtagDerivation, int) {
	merged, invalid := mergeHashtagCandidates(d.tags)
	sum := sha256.New()
	sum.Write([]byte(d.ref.Kind))
	sum.Write([]byte{0})
	sum.Write([]byte(d.ref.ID))
	for _, part := range d.hashParts {
		sum.Write([]byte{0})
		sum.Write([]byte(part))
	}
	sortStrings(d.sources)
	return hashtagDerivation{
		Ref:       d.ref,
		Tags:      merged,
		Sources:   append([]string(nil), d.sources...),
		HasSource: d.hasSource,
		Hash:      hex.EncodeToString(sum.Sum(nil)),
	}, invalid
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

type hashtagDerivation struct {
	Ref       hashtagEntityRef
	Tags      []hashtagCandidate
	Sources   []string
	HasSource bool
	Hash      string
}

func (s *HashtagStore) deriveEntity(ctx context.Context, query HashtagEntityQuery) (hashtagDerivation, int, error) {
	kind := strings.TrimSpace(query.Kind)
	id := strings.TrimSpace(query.ID)
	if !validHashtagKind(kind) || id == "" {
		return hashtagDerivation{}, 0, nil
	}
	query.Kind, query.ID = kind, id
	switch kind {
	case HashtagKindArtist:
		return s.deriveArtist(ctx, query)
	case HashtagKindAlbum:
		return s.deriveAlbum(ctx, query)
	default:
		return s.deriveTrack(ctx, query)
	}
}

// ---------------------------------------------------------------------------
// Artist
// ---------------------------------------------------------------------------

func (s *HashtagStore) deriveArtist(ctx context.Context, query HashtagEntityQuery) (hashtagDerivation, int, error) {
	d := newHashtagDraft(HashtagKindArtist, query.ID)
	d.ref.ArtistMBID = query.ID
	if hintTitle := sanitizeHashtagDisplay(query.Title, 512); hintTitle != "" {
		d.ref.Title = hintTitle
	}
	d.ref.Subtitle = sanitizeHashtagDisplay(query.ArtistName, 256)

	followed, found, err := s.loadFollowedArtist(ctx, query.ID)
	if err != nil {
		return hashtagDerivation{}, 0, err
	}
	if found {
		d.ref.Title = firstNonEmptyHashtag(sanitizeHashtagDisplay(followed.Name, 512), d.ref.Title)
		d.ref.Subtitle = firstNonEmptyHashtag(
			strings.TrimSpace(strings.Join(nonEmptyHashtag(followed.Country, followed.Disambiguation), " • ")),
			d.ref.Subtitle,
		)
		d.ref.CoverPath = firstNonEmptyHashtag(sanitizeHashtagDisplay(followed.AvatarLocalPath, 1024), d.ref.CoverPath)
		d.ref.AccentHex = hashtagAccent(followed.AccentHex)
		d.note("followed", followed.Name, followed.Disambiguation, followed.Country, followed.AvatarLocalPath, followed.AccentHex)
	}
	if d.ref.Title == "" || d.ref.CoverPath == "" {
		name, cover, foundLocal, err := s.loadArtistFromTracks(ctx, query.ID)
		if err != nil {
			return hashtagDerivation{}, 0, err
		}
		if foundLocal {
			d.ref.Title = firstNonEmptyHashtag(d.ref.Title, sanitizeHashtagDisplay(name, 512))
			d.ref.CoverPath = firstNonEmptyHashtag(d.ref.CoverPath, sanitizeHashtagDisplay(cover, 1024))
			d.note("local-artist", name, cover)
		}
	}

	if err := s.addArtistCacheTags(ctx, d, query.ID, nil); err != nil {
		return hashtagDerivation{}, 0, err
	}
	// A name from the artist cache is better than nothing when no local row exists.
	if d.ref.Title == "" {
		if payload, ok, err := s.loadMetadataPayload(ctx, "mb:artist:"+query.ID); err != nil {
			return hashtagDerivation{}, 0, err
		} else if ok {
			var doc struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(payload), &doc) == nil {
				d.ref.Title = sanitizeHashtagDisplay(doc.Name, 512)
			}
		}
	}
	if d.ref.AccentHex == "" {
		d.ref.AccentHex = hashtagDefaultAccentHex
	}
	derivation, invalid := d.finish()
	return derivation, invalid, nil
}

// ---------------------------------------------------------------------------
// Track
// ---------------------------------------------------------------------------

func (s *HashtagStore) deriveTrack(ctx context.Context, query HashtagEntityQuery) (hashtagDerivation, int, error) {
	d := newHashtagDraft(HashtagKindTrack, query.ID)
	d.ref.TrackKey = query.ID
	applyTrackHint(d, query)

	row, found, err := s.loadLocalTrackRow(ctx, query.ID)
	if err != nil {
		return hashtagDerivation{}, 0, err
	}
	if found {
		d.ref.TrackKey = firstNonEmptyHashtag(row.TrackKey, d.ref.TrackKey)
		d.ref.RecordingMBID = firstNonEmptyHashtag(row.RecordingMBID, d.ref.RecordingMBID)
		d.ref.Title = firstNonEmptyHashtag(sanitizeHashtagDisplay(row.Title, 512), d.ref.Title)
		d.ref.Subtitle = firstNonEmptyHashtag(sanitizeHashtagDisplay(row.ArtistName, 256), d.ref.Subtitle)
		d.ref.ArtistMBID = firstNonEmptyHashtag(row.ArtistMBID, d.ref.ArtistMBID)
		d.ref.AlbumMBID = firstNonEmptyHashtag(row.AlbumMBID, d.ref.AlbumMBID)
		d.ref.AlbumTitle = firstNonEmptyHashtag(sanitizeHashtagDisplay(row.AlbumTitle, 512), d.ref.AlbumTitle)
		d.ref.CoverPath = firstNonEmptyHashtag(sanitizeHashtagDisplay(row.CoverPath, 1024), d.ref.CoverPath)
		if row.DurationMS > 0 {
			d.ref.DurationMS = row.DurationMS
		}
		// The local row was readable, so its metadata_json is authoritative for
		// the local_meta source even when it carries no genres.
		d.markSource(hashtagSourceLocalMeta)
		d.tags = append(d.tags, parseLocalMetaTags(row.MetadataJSON)...)
		d.note("local-meta", row.MetadataJSON)
	}

	if err := s.addArtistCacheTags(ctx, d, d.ref.ArtistMBID, nil); err != nil {
		return hashtagDerivation{}, 0, err
	}
	derivation, invalid := d.finish()
	return derivation, invalid, nil
}

func applyTrackHint(d *hashtagDraft, query HashtagEntityQuery) {
	d.ref.RecordingMBID = sanitizeHashtagDisplay(query.ID, 128)
	d.ref.Title = sanitizeHashtagDisplay(query.Title, 512)
	d.ref.Subtitle = sanitizeHashtagDisplay(query.ArtistName, 256)
	d.ref.ArtistMBID = sanitizeHashtagDisplay(query.ArtistMBID, 128)
	d.ref.AlbumMBID = sanitizeHashtagDisplay(query.AlbumMBID, 128)
	d.ref.AlbumTitle = sanitizeHashtagDisplay(query.AlbumTitle, 512)
	d.ref.CoverPath = sanitizeHashtagDisplay(query.CoverPath, 1024)
	if query.DurationMS > 0 {
		d.ref.DurationMS = query.DurationMS
	}
}

// ---------------------------------------------------------------------------
// Album
// ---------------------------------------------------------------------------

func (s *HashtagStore) deriveAlbum(ctx context.Context, query HashtagEntityQuery) (hashtagDerivation, int, error) {
	d := newHashtagDraft(HashtagKindAlbum, query.ID)
	d.ref.AlbumMBID = query.ID
	if title := sanitizeHashtagDisplay(query.Title, 512); title != "" {
		d.ref.Title = title
	}
	d.ref.Subtitle = sanitizeHashtagDisplay(query.ArtistName, 256)
	d.ref.ArtistMBID = sanitizeHashtagDisplay(query.ArtistMBID, 128)
	d.ref.CoverPath = sanitizeHashtagDisplay(query.CoverPath, 1024)

	saved, found, err := s.loadSavedAlbum(ctx, query.ID)
	if err != nil {
		return hashtagDerivation{}, 0, err
	}
	if found {
		d.ref.Title = firstNonEmptyHashtag(sanitizeHashtagDisplay(saved.Title, 512), d.ref.Title)
		d.ref.Subtitle = firstNonEmptyHashtag(sanitizeHashtagDisplay(saved.ArtistName, 256), d.ref.Subtitle)
		d.ref.ArtistMBID = firstNonEmptyHashtag(saved.ArtistMBID, d.ref.ArtistMBID)
		d.ref.CoverPath = firstNonEmptyHashtag(sanitizeHashtagDisplay(saved.CoverThumbPath, 1024), d.ref.CoverPath)
		d.ref.ReleaseType = sanitizeHashtagDisplay(saved.ReleaseType, 64)
		d.ref.ReleaseDate = sanitizeHashtagDisplay(saved.ReleaseDate, 64)
		d.ref.AccentHex = hashtagAccent(saved.AccentHex)
		d.note("saved", saved.Title, saved.ArtistName, saved.ArtistMBID, saved.CoverThumbPath, saved.ReleaseType, saved.ReleaseDate)
	}

	tracks, err := s.loadAlbumTracks(ctx, query.ID)
	if err != nil {
		return hashtagDerivation{}, 0, err
	}
	if len(tracks) > 0 {
		d.markSource(hashtagSourceLocalMeta)
		d.note("album-tracks")
	}
	artistSeen := make(map[string]bool, 2)
	for _, track := range tracks {
		d.ref.AlbumTitle = firstNonEmptyHashtag(d.ref.AlbumTitle, sanitizeHashtagDisplay(track.AlbumTitle, 512))
		d.ref.Title = firstNonEmptyHashtag(d.ref.Title, sanitizeHashtagDisplay(track.AlbumTitle, 512))
		d.ref.Subtitle = firstNonEmptyHashtag(d.ref.Subtitle, sanitizeHashtagDisplay(track.ArtistName, 256))
		d.ref.ArtistMBID = firstNonEmptyHashtag(d.ref.ArtistMBID, track.ArtistMBID)
		d.ref.CoverPath = firstNonEmptyHashtag(d.ref.CoverPath, sanitizeHashtagDisplay(track.CoverPath, 1024))
		d.tags = append(d.tags, parseLocalMetaTags(track.MetadataJSON)...)
		d.note("album-track", track.TrackKey, track.MetadataJSON)
		if err := s.addArtistCacheTags(ctx, d, track.ArtistMBID, artistSeen); err != nil {
			return hashtagDerivation{}, 0, err
		}
	}

	if err := s.addArtistCacheTags(ctx, d, d.ref.ArtistMBID, artistSeen); err != nil {
		return hashtagDerivation{}, 0, err
	}

	if payload, keyKind, ok, err := s.loadAlbumMetadataPayload(ctx, query.ID); err != nil {
		return hashtagDerivation{}, 0, err
	} else if ok {
		var doc struct {
			Title            string `json:"title"`
			Date             string `json:"date"`
			FirstReleaseDate string `json:"first-release-date"`
			PrimaryType      string `json:"primary-type"`
			ArtistCredit     []struct {
				Name   string `json:"name"`
				Artist *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"artist"`
			} `json:"artist-credit"`
			Genres []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"genres"`
			Tags []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"tags"`
		}
		if json.Unmarshal([]byte(payload), &doc) == nil {
			d.ref.Title = firstNonEmptyHashtag(d.ref.Title, sanitizeHashtagDisplay(doc.Title, 512))
			d.ref.ReleaseType = firstNonEmptyHashtag(d.ref.ReleaseType, sanitizeHashtagDisplay(doc.PrimaryType, 64))
			d.ref.ReleaseDate = firstNonEmptyHashtag(
				d.ref.ReleaseDate,
				sanitizeHashtagDisplay(firstNonEmptyHashtag(doc.FirstReleaseDate, doc.Date), 64),
			)
			artistMBID, artistName := parseCachedArtistCredit(doc.ArtistCredit)
			d.ref.ArtistMBID = firstNonEmptyHashtag(d.ref.ArtistMBID, artistMBID)
			d.ref.Subtitle = firstNonEmptyHashtag(d.ref.Subtitle, sanitizeHashtagDisplay(artistName, 256))
			for _, genre := range doc.Genres {
				d.tags = append(d.tags, hashtagInputTag{Label: genre.Name, Source: hashtagSourceMusicBrainzGenre, Weight: genre.Count})
			}
			for _, tag := range doc.Tags {
				d.tags = append(d.tags, hashtagInputTag{Label: tag.Name, Source: hashtagSourceMusicBrainzTag, Weight: tag.Count})
			}
			if len(doc.Genres) > 0 {
				d.markSource(hashtagSourceMusicBrainzGenre)
			} else if len(doc.Tags) > 0 {
				d.markSource(hashtagSourceMusicBrainzTag)
			}
			d.note("album-meta", keyKind, payload)
			if err := s.addArtistCacheTags(ctx, d, artistMBID, artistSeen); err != nil {
				return hashtagDerivation{}, 0, err
			}
		}
	}
	if d.ref.AccentHex == "" {
		d.ref.AccentHex = hashtagDefaultAccentHex
	}
	derivation, invalid := d.finish()
	return derivation, invalid, nil
}

func parseCachedArtistCredit(credits []struct {
	Name   string `json:"name"`
	Artist *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}) (string, string) {
	var mbid string
	var builder strings.Builder
	for _, credit := range credits {
		label := strings.TrimSpace(credit.Name)
		if label == "" && credit.Artist != nil {
			label = strings.TrimSpace(credit.Artist.Name)
		}
		if credit.Artist != nil && mbid == "" {
			mbid = strings.TrimSpace(credit.Artist.ID)
		}
		if label != "" {
			builder.WriteString(label)
		}
	}
	return mbid, strings.TrimSpace(builder.String())
}

// ---------------------------------------------------------------------------
// Source loading
// ---------------------------------------------------------------------------

type hashtagLocalTrack struct {
	TrackKey      string
	RecordingMBID string
	Title         string
	ArtistMBID    string
	ArtistName    string
	AlbumMBID     string
	AlbumTitle    string
	CoverPath     string
	MetadataJSON  string
	DurationMS    int64
}

type hashtagFollowedArtist struct {
	Name            string
	Disambiguation  string
	Country         string
	AvatarLocalPath string
	AccentHex       string
}

type hashtagSavedAlbum struct {
	Title          string
	ArtistMBID     string
	ArtistName     string
	ReleaseType    string
	ReleaseDate    string
	CoverThumbPath string
	AccentHex      string
}

func (s *HashtagStore) loadMetadataPayload(ctx context.Context, key string) (string, bool, error) {
	var payload string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT payload_json FROM metadata_cache WHERE cache_key = ? LIMIT 1`, key).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return payload, strings.TrimSpace(payload) != "", nil
}

func (s *HashtagStore) loadArtistCache(ctx context.Context, artistMBID string) (string, bool, error) {
	artistMBID = strings.TrimSpace(artistMBID)
	if artistMBID == "" {
		return "", false, nil
	}
	return s.loadMetadataPayload(ctx, "mb:artist:"+artistMBID)
}

func (s *HashtagStore) loadAlbumMetadataPayload(ctx context.Context, albumMBID string) (string, string, bool, error) {
	albumMBID = strings.TrimSpace(albumMBID)
	if albumMBID == "" {
		return "", "", false, nil
	}
	if payload, ok, err := s.loadMetadataPayload(ctx, "mb:release-group:"+albumMBID); err != nil {
		return "", "", false, err
	} else if ok {
		return payload, "release-group", true, nil
	}
	if payload, ok, err := s.loadMetadataPayload(ctx, "mb:release:"+albumMBID); err != nil {
		return "", "", false, err
	} else if ok {
		return payload, "release", true, nil
	}
	return "", "", false, nil
}

func (s *HashtagStore) loadFollowedArtist(ctx context.Context, artistMBID string) (hashtagFollowedArtist, bool, error) {
	var out hashtagFollowedArtist
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT name, disambiguation, country, avatar_local_path, accent_hex
		   FROM followed_artists
		  WHERE mbid = ? OR artist_key = ?
		  LIMIT 1`,
		artistMBID, artistMBID,
	).Scan(&out.Name, &out.Disambiguation, &out.Country, &out.AvatarLocalPath, &out.AccentHex)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	return out, true, nil
}

func (s *HashtagStore) loadArtistFromTracks(ctx context.Context, artistMBID string) (string, string, bool, error) {
	var name, cover string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT artist_name, cover_path FROM (
		   SELECT artist_name, cover_path FROM liked_songs WHERE artist_mbid = ?
		   UNION ALL SELECT artist_name, cover_path FROM playlist_tracks WHERE artist_mbid = ?
		   UNION ALL SELECT artist_name, cover_path FROM play_history WHERE artist_mbid = ?
		 ) WHERE artist_name <> ''
		 ORDER BY (CASE WHEN cover_path <> '' THEN 0 ELSE 1 END)
		 LIMIT 1`,
		artistMBID, artistMBID, artistMBID,
	).Scan(&name, &cover)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return name, cover, true, nil
}

func (s *HashtagStore) loadLocalTrackRow(ctx context.Context, trackKey string) (hashtagLocalTrack, bool, error) {
	var out hashtagLocalTrack
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		        album_mbid, album_title, duration_ms, cover_path, metadata_json
		   FROM (
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json, 0 AS prio
		       FROM liked_songs WHERE track_key = ?
		     UNION ALL
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json, 1 AS prio
		       FROM playlist_tracks WHERE track_key = ?
		     UNION ALL
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json, 2 AS prio
		       FROM play_history WHERE track_key = ?
		   )
		  ORDER BY (CASE WHEN artist_mbid <> '' THEN 0 ELSE 1 END), prio
		  LIMIT 1`,
		trackKey, trackKey, trackKey,
	).Scan(&out.TrackKey, &out.RecordingMBID, &out.Title, &out.ArtistMBID, &out.ArtistName,
		&out.AlbumMBID, &out.AlbumTitle, &out.DurationMS, &out.CoverPath, &out.MetadataJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	return out, true, nil
}

func (s *HashtagStore) loadSavedAlbum(ctx context.Context, albumMBID string) (hashtagSavedAlbum, bool, error) {
	var out hashtagSavedAlbum
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT title, artist_mbid, artist_name, release_type, release_date, cover_thumb_path, accent_hex
		   FROM saved_albums
		  WHERE album_key = ? OR release_group_mbid = ?
		  LIMIT 1`,
		albumMBID, albumMBID,
	).Scan(&out.Title, &out.ArtistMBID, &out.ArtistName, &out.ReleaseType, &out.ReleaseDate,
		&out.CoverThumbPath, &out.AccentHex)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	return out, true, nil
}

func (s *HashtagStore) loadAlbumTracks(ctx context.Context, albumMBID string) ([]hashtagLocalTrack, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT track_key, MAX(recording_mbid), MAX(title), MAX(artist_mbid), MAX(artist_name),
		        MAX(album_mbid), MAX(album_title), MAX(duration_ms), MAX(cover_path), MAX(metadata_json)
		   FROM (
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json
		       FROM liked_songs WHERE album_mbid = ?
		     UNION ALL
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json
		       FROM playlist_tracks WHERE album_mbid = ?
		     UNION ALL
		     SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		            album_mbid, album_title, duration_ms, cover_path, metadata_json
		       FROM play_history WHERE album_mbid = ?
		   )
		  WHERE track_key <> ''
		  GROUP BY track_key
		  ORDER BY track_key ASC
		  LIMIT ?`,
		albumMBID, albumMBID, albumMBID, hashtagAlbumTrackScanMax,
	)
	if err != nil {
		return nil, fmt.Errorf("load album tracks: %w", err)
	}
	defer rows.Close()
	out := make([]hashtagLocalTrack, 0, 16)
	for rows.Next() {
		var item hashtagLocalTrack
		if err := rows.Scan(&item.TrackKey, &item.RecordingMBID, &item.Title, &item.ArtistMBID,
			&item.ArtistName, &item.AlbumMBID, &item.AlbumTitle, &item.DurationMS,
			&item.CoverPath, &item.MetadataJSON); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Payload parsing
// ---------------------------------------------------------------------------

func parseLocalMetaTags(metadataJSON string) []hashtagInputTag {
	trimmed := strings.TrimSpace(metadataJSON)
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	var doc struct {
		Genre  string   `json:"genre"`
		Genres []string `json:"genres"`
	}
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil
	}
	out := make([]hashtagInputTag, 0, 4)
	if genre := strings.TrimSpace(doc.Genre); genre != "" {
		out = append(out, hashtagInputTag{Label: genre, Source: hashtagSourceLocalMeta})
	}
	for _, genre := range doc.Genres {
		if genre = strings.TrimSpace(genre); genre != "" {
			out = append(out, hashtagInputTag{Label: genre, Source: hashtagSourceLocalMeta})
		}
	}
	return out
}

func parseMusicBrainzArtistTags(payload string) ([]hashtagInputTag, []string) {
	var doc struct {
		Genres []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"genres"`
		Tags []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"tags"`
	}
	if err := json.Unmarshal([]byte(payload), &doc); err != nil {
		// An unreadable payload must not erase links derived from it earlier.
		return nil, nil
	}
	if len(doc.Genres) > 0 {
		out := make([]hashtagInputTag, 0, len(doc.Genres))
		for _, genre := range doc.Genres {
			out = append(out, hashtagInputTag{
				Label: genre.Name, Source: hashtagSourceMusicBrainzGenre, Weight: genre.Count,
			})
		}
		return out, []string{hashtagSourceMusicBrainzGenre}
	}
	if len(doc.Tags) > 0 {
		out := make([]hashtagInputTag, 0, len(doc.Tags))
		for _, tag := range doc.Tags {
			out = append(out, hashtagInputTag{
				Label: tag.Name, Source: hashtagSourceMusicBrainzTag, Weight: tag.Count,
			})
		}
		return out, []string{hashtagSourceMusicBrainzTag}
	}
	// The payload is readable but carries no tags: both MusicBrainz sources are
	// positively empty for this artist.
	return nil, []string{hashtagSourceMusicBrainzGenre, hashtagSourceMusicBrainzTag}
}

func (s *HashtagStore) addArtistCacheTags(ctx context.Context, d *hashtagDraft, artistMBID string, seen map[string]bool) error {
	artistMBID = strings.TrimSpace(artistMBID)
	if artistMBID == "" {
		return nil
	}
	if seen != nil {
		if seen[artistMBID] {
			return nil
		}
		seen[artistMBID] = true
	}
	payload, ok, err := s.loadArtistCache(ctx, artistMBID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	tags, sources := parseMusicBrainzArtistTags(payload)
	for _, source := range sources {
		d.markSource(source)
	}
	d.tags = append(d.tags, tags...)
	d.note("mb-artist", artistMBID, payload)
	return nil
}

func hashtagAccent(value string) string {
	value = strings.TrimSpace(value)
	if len(value) == 7 && value[0] == '#' {
		for _, r := range value[1:] {
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return hashtagDefaultAccentHex
			}
		}
		return value
	}
	return hashtagDefaultAccentHex
}

func nonEmptyHashtag(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, strings.TrimSpace(value))
		}
	}
	return out
}
