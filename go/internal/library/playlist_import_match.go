package library

import (
	"context"
	"errors"
	"strings"
)

// UI Milestone 57: local-only playlist matching.
//
// The matcher reads the client's own identity pools (liked_songs and
// playlist_tracks) once into a bounded index and resolves every entry through
// four tiers. It never touches the daemon, the metadata aggregator, a resolver
// or the network.

const (
	ImportActionAdd               = "add"
	ImportActionDuplicateInFile   = "duplicate_in_file"
	ImportActionDuplicateInTarget = "duplicate_in_playlist"
	ImportActionUnmatched         = "unmatched"

	ImportTierPeerpolisKey = "peerpolis_key"
	ImportTierMBID         = "json_mbid"
	ImportTierProvider     = "provider_id"
	ImportTierMetadata     = "library_metadata"
	ImportTierCache        = "track_source_cache"
)

// PlaylistImportRequest describes one target and one file.
type PlaylistImportRequest struct {
	LocalPath     string
	Format        string
	PlaylistID    string
	Name          string
	AllowNoTarget bool
}

// ImportEntryResult is one preview/result row.
type ImportEntryResult struct {
	Index     int    `json:"index"`
	Display   string `json:"display"`
	Artist    string `json:"artist"`
	Title     string `json:"title"`
	Action    string `json:"action"`
	MatchTier string `json:"match_tier,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ImportUnmatchedEntry is one sanitized unmatched sample.
type ImportUnmatchedEntry struct {
	Index   int    `json:"index"`
	Display string `json:"display"`
	Reason  string `json:"reason"`
}

// ImportPlan is the dry-run/commit plan produced by PlanPlaylistImport.
type ImportPlan struct {
	Format               string
	SuggestedName        string
	TargetName           string
	Detected             int
	DuplicatesInFile     int
	DuplicatesInPlaylist int
	Unmatched            int
	IdentityOnly         int
	MatchingLimited      bool
	Entries              []ImportEntryResult
	EntriesTruncated     bool
	UnmatchedEntries     []ImportUnmatchedEntry
	Warnings             []string
	AddTracks            []LibraryTrack
}

// WouldAdd reports how many unique, non-duplicate entries the plan would insert.
func (p *ImportPlan) WouldAdd() int {
	if p == nil {
		return 0
	}
	return len(p.AddTracks)
}

type importRowRef struct {
	liked bool
	id    int64
	key   string
}

type importIndex struct {
	byCanonical map[string]string
	byMBID      map[string]string
	refs        map[string]importRowRef
	scores      map[string]int
	limited     bool
}

type importMatch struct {
	Key    string
	Tier   string
	Track  *LibraryTrack
	Reason string
}

// PlanPlaylistImport parses the file, validates the target and matches every
// entry against the local identity pools. It performs no writes.
func PlanPlaylistImport(ctx context.Context, store *LibraryStore, cache *TrackSourceCache, req PlaylistImportRequest) (*ImportPlan, error) {
	ctx = defaultCtx(ctx)
	if store == nil {
		return nil, errors.New("library store is not initialized")
	}
	targetName, targetKeys, warnings, err := preparePlaylistImportTarget(ctx, store, req)
	if err != nil {
		return nil, err
	}

	parsed, err := ParsePlaylistFile(req.LocalPath, req.Format)
	if err != nil {
		return nil, err
	}
	warn := newWarningSet(&warnings)
	for _, w := range parsed.Warnings {
		warn.add(w)
	}

	index, err := buildImportIndex(ctx, store, PlaylistImportMaxIndexTracks)
	if err != nil {
		return nil, err
	}
	if index.limited {
		warn.add("matching_limited")
	}
	return planImportFromEntries(ctx, store, cache, index, parsed.Format, parsed.SuggestedName, parsed.Entries, targetName, targetKeys, warnings), nil
}

// PlanPlaylistEntries matches already-resolved entries (for example YouTube
// Music playlist items) through the exact same identity pools and rules as
// PlanPlaylistImport. It performs no writes and sets Format to "youtube".
func PlanPlaylistEntries(ctx context.Context, store *LibraryStore, cache *TrackSourceCache, entries []ImportEntry, req PlaylistImportRequest) (*ImportPlan, error) {
	return PlanExternalPlaylistEntries(ctx, store, cache, "youtube", entries, req)
}

// PlanExternalPlaylistEntries matches already-resolved entries from any import
// source through the exact same identity pools, tiers and caps as
// PlanPlaylistImport. The only difference is the reported Format string; it
// performs no writes.
func PlanExternalPlaylistEntries(ctx context.Context, store *LibraryStore, cache *TrackSourceCache, format string, entries []ImportEntry, req PlaylistImportRequest) (*ImportPlan, error) {
	ctx = defaultCtx(ctx)
	if store == nil {
		return nil, errors.New("library store is not initialized")
	}
	if len(entries) > PlaylistImportMaxEntries {
		return nil, importErrorf("invalid_argument", "That playlist has too many entries to import (the limit is 5,000).")
	}
	targetName, targetKeys, warnings, err := preparePlaylistImportTarget(ctx, store, req)
	if err != nil {
		return nil, err
	}

	index, err := buildImportIndex(ctx, store, PlaylistImportMaxIndexTracks)
	if err != nil {
		return nil, err
	}
	warn := newWarningSet(&warnings)
	if index.limited {
		warn.add("matching_limited")
	}
	if strings.TrimSpace(format) == "" {
		format = "external"
	}
	return planImportFromEntries(ctx, store, cache, index, format, "", entries, targetName, targetKeys, warnings), nil
}

func preparePlaylistImportTarget(ctx context.Context, store *LibraryStore, req PlaylistImportRequest) (string, map[string]struct{}, []string, error) {
	targetID := strings.TrimSpace(req.PlaylistID)
	targetName := strings.TrimSpace(req.Name)
	if targetID != "" && targetName != "" {
		return "", nil, nil, importErrorf("invalid_target", "Choose a playlist to add to, or a name for a new playlist — not both.")
	}
	if targetID == "" && targetName == "" && !req.AllowNoTarget {
		return "", nil, nil, importErrorf("invalid_target", "Choose a playlist to add to, or a name for a new playlist — not both.")
	}

	warnings := make([]string, 0, 4)
	warn := newWarningSet(&warnings)
	if targetName != "" {
		targetName = sanitizeImportName(targetName, warn)
		if targetName == "" {
			return "", nil, nil, importErrorf("invalid_argument", "The import request is invalid. Choose a playlist file and a destination and try again.")
		}
	}

	targetKeys := make(map[string]struct{})
	if targetID != "" {
		if _, err := store.GetPlaylist(ctx, targetID); err != nil {
			return "", nil, nil, importErrorf("playlist_not_found", "That playlist no longer exists. Refresh the library and try again.")
		}
		tracks, err := store.GetPlaylistTracks(ctx, targetID)
		if err != nil {
			return "", nil, nil, err
		}
		for _, t := range tracks {
			if key := strings.TrimSpace(t.TrackKey); key != "" {
				targetKeys[key] = struct{}{}
			}
		}
	}
	return targetName, targetKeys, warnings, nil
}

func planImportFromEntries(
	ctx context.Context,
	store *LibraryStore,
	cache *TrackSourceCache,
	index *importIndex,
	format, suggestedName string,
	entries []ImportEntry,
	targetName string,
	targetKeys map[string]struct{},
	warnings []string,
) *ImportPlan {
	plan := &ImportPlan{
		Format:           format,
		SuggestedName:    suggestedName,
		TargetName:       targetName,
		Detected:         len(entries),
		MatchingLimited:  index.limited,
		Entries:          make([]ImportEntryResult, 0, minInt(PlaylistImportPreviewEntries, len(entries))),
		UnmatchedEntries: make([]ImportUnmatchedEntry, 0, minInt(PlaylistImportPreviewUnmatched, len(entries))),
		Warnings:         warnings,
		AddTracks:        make([]LibraryTrack, 0, len(entries)),
	}

	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		match := matchImportEntry(ctx, store, cache, index, entry)
		result := ImportEntryResult{
			Index:     entry.Index,
			Display:   entry.Display,
			Artist:    entry.Artist,
			Title:     entry.Title,
			MatchTier: match.Tier,
			Reason:    match.Reason,
		}
		if match.Key == "" {
			plan.Unmatched++
			result.Action = ImportActionUnmatched
			if result.Reason == "" {
				result.Reason = "no_local_match"
			}
			if len(plan.UnmatchedEntries) < PlaylistImportPreviewUnmatched {
				plan.UnmatchedEntries = append(plan.UnmatchedEntries, ImportUnmatchedEntry{
					Index:   entry.Index,
					Display: entry.Display,
					Reason:  result.Reason,
				})
			}
			plan.Entries = appendPreviewEntry(plan, result)
			continue
		}
		if _, duplicate := seen[match.Key]; duplicate {
			plan.DuplicatesInFile++
			result.Action = ImportActionDuplicateInFile
			plan.Entries = appendPreviewEntry(plan, result)
			continue
		}
		seen[match.Key] = struct{}{}
		if _, inTarget := targetKeys[match.Key]; inTarget {
			plan.DuplicatesInPlaylist++
			result.Action = ImportActionDuplicateInTarget
			plan.Entries = appendPreviewEntry(plan, result)
			continue
		}
		track := buildImportLibraryTrack(entry, match)
		plan.AddTracks = append(plan.AddTracks, track)
		if match.Track == nil {
			plan.IdentityOnly++
		}
		result.Action = ImportActionAdd
		plan.Entries = appendPreviewEntry(plan, result)
	}
	return plan
}

func appendPreviewEntry(plan *ImportPlan, result ImportEntryResult) []ImportEntryResult {
	if len(plan.Entries) < PlaylistImportPreviewEntries {
		return append(plan.Entries, result)
	}
	plan.EntriesTruncated = true
	return plan.Entries
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func matchImportEntry(ctx context.Context, store *LibraryStore, cache *TrackSourceCache, index *importIndex, entry ImportEntry) importMatch {
	if entry.Reason != "" {
		return importMatch{Reason: entry.Reason}
	}
	if entry.SourceKind == "m3u_url" {
		return importMatch{Reason: "url_not_fetched"}
	}

	// T2 candidate: a recording MBID from the JSON export.
	identityKey := ""
	identityTier := ""
	if mbid := normalizeImportMBID(entry.RecordingMBID); mbid != "" {
		if key, ok := index.byMBID[mbid]; ok {
			return resolveImportKey(ctx, store, index, key, ImportTierMBID)
		}
		identityKey = strings.TrimSpace(entry.RecordingMBID)
		identityTier = ImportTierMBID
	}

	// T2b: an exact provider id from the export. Only the YouTube video id has
	// a cache column; Spotify URIs have no stored identity and never match here.
	// The cached key must exist in the local pools so the row imports with real
	// metadata instead of falling back to the key as a title.
	if entry.SourceKind == "youtube_music" && cache != nil {
		if videoID := strings.TrimSpace(entry.ProviderID); videoID != "" {
			if cached, err := cache.LookupYouTubeVideo(ctx, videoID); err == nil {
				for _, row := range cached {
					key := strings.TrimSpace(row.TrackKey)
					if key == "" {
						continue
					}
					if _, ok := index.refs[key]; ok {
						return resolveImportKey(ctx, store, index, key, ImportTierProvider)
					}
				}
			}
		}
	}

	// T1: an explicit key that exists in the local pools wins.
	if key := strings.TrimSpace(entry.TrackKey); key != "" && validImportTrackKey(key) {
		if _, ok := index.refs[key]; ok {
			return resolveImportKey(ctx, store, index, key, ImportTierPeerpolisKey)
		}
		if identityKey == "" {
			identityKey = key
			identityTier = ImportTierPeerpolisKey
		}
	}

	candidates := importMatchCandidates(entry)

	// T3: exact normalized (artist, title) against the local identity pools.
	for _, pair := range candidates {
		derived := CanonicalTrackKey("", pair[0], pair[1])
		if derived == "track:|" {
			continue
		}
		if key, ok := index.byCanonical[derived]; ok {
			return resolveImportKey(ctx, store, index, key, ImportTierMetadata)
		}
	}

	// T4: TrackSourceCache normalized lookup, then local enrichment by key.
	if cache != nil {
		for _, pair := range candidates {
			if TrackSourceNormalizedKey(pair[0], pair[1]) == "" {
				continue
			}
			entries, err := cache.LookupTrackForMatch(ctx, "", pair[0], pair[1])
			if err != nil {
				continue
			}
			for _, cached := range entries {
				key := strings.TrimSpace(cached.TrackKey)
				if key == "" {
					continue
				}
				if _, ok := index.refs[key]; ok {
					return resolveImportKey(ctx, store, index, key, ImportTierCache)
				}
				return importMatch{Key: key, Tier: ImportTierCache}
			}
		}
	}

	if entry.MetadataMissing {
		return importMatch{Reason: "metadata_missing"}
	}
	if identityKey != "" {
		return importMatch{Key: identityKey, Tier: identityTier}
	}
	return importMatch{Reason: "no_local_match"}
}

func resolveImportKey(ctx context.Context, store *LibraryStore, index *importIndex, key, tier string) importMatch {
	ref, ok := index.refs[key]
	if !ok {
		return importMatch{Key: key, Tier: tier}
	}
	track, found := store.importTrackByRef(ctx, ref)
	if !found {
		return importMatch{Key: key, Tier: tier}
	}
	return importMatch{Key: key, Tier: tier, Track: &track}
}

func buildImportLibraryTrack(entry ImportEntry, match importMatch) LibraryTrack {
	if match.Track != nil {
		return *match.Track
	}
	track := LibraryTrack{
		TrackKey:         match.Key,
		RecordingMBID:    strings.TrimSpace(entry.RecordingMBID),
		Title:            strings.TrimSpace(entry.Title),
		ArtistMBID:       strings.TrimSpace(entry.ArtistMBID),
		ArtistName:       strings.TrimSpace(entry.Artist),
		AlbumMBID:        strings.TrimSpace(entry.AlbumMBID),
		AlbumTitle:       strings.TrimSpace(entry.AlbumTitle),
		DurationMS:       entry.DurationMS,
		AvailabilityTier: "unknown",
	}
	if track.Title == "" {
		if artist, title, ok := splitImportTrackKey(match.Key); ok {
			track.ArtistName = firstNonEmpty(track.ArtistName, artist)
			track.Title = title
		}
	}
	if track.Title == "" {
		track.Title = match.Key
	}
	return track
}

func splitImportTrackKey(key string) (string, string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(key), "track:")
	if !ok {
		return "", "", false
	}
	idx := strings.Index(rest, "|")
	if idx <= 0 {
		return "", "", false
	}
	artist := strings.TrimSpace(rest[:idx])
	title := strings.TrimSpace(rest[idx+1:])
	if title == "" {
		return "", "", false
	}
	return artist, title, true
}

func importMatchCandidates(entry ImportEntry) [][2]string {
	out := make([][2]string, 0, 4)
	add := func(artist, title string) {
		artist = strings.TrimSpace(artist)
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		for _, existing := range out {
			if strings.EqualFold(existing[0], artist) && strings.EqualFold(existing[1], title) {
				return
			}
		}
		out = append(out, [2]string{artist, title})
	}
	if strings.TrimSpace(entry.Artist) != "" || strings.TrimSpace(entry.Title) != "" {
		add(entry.Artist, entry.Title)
	}
	display := strings.TrimSpace(entry.Display)
	if display != "" {
		splits := make([][2]string, 0, 3)
		for i := 0; i+3 <= len(display); i++ {
			if !strings.HasPrefix(display[i:], " - ") {
				continue
			}
			artist := strings.TrimSpace(display[:i])
			title := strings.TrimSpace(display[i+3:])
			if artist != "" && title != "" {
				splits = append(splits, [2]string{artist, title})
			}
		}
		if len(splits) == 0 {
			add("", display)
		} else {
			add(splits[0][0], splits[0][1])
			if len(splits) > 1 {
				add(splits[len(splits)-1][0], splits[len(splits)-1][1])
			}
			if len(splits) > 2 {
				add(splits[len(splits)/2][0], splits[len(splits)/2][1])
			}
		}
	}
	return out
}

func buildImportIndex(ctx context.Context, store *LibraryStore, limit int) (*importIndex, error) {
	if limit <= 0 {
		limit = PlaylistImportMaxIndexTracks
	}
	index := &importIndex{
		byCanonical: make(map[string]string, 1024),
		byMBID:      make(map[string]string, 256),
		refs:        make(map[string]importRowRef, 1024),
		scores:      make(map[string]int, 1024),
	}
	total := 0

	likedRows, err := store.db.SQL().QueryContext(ctx,
		`SELECT track_key, recording_mbid, artist_name, title, album_mbid, album_title,
		        duration_ms, cover_path, availability_tier
		 FROM liked_songs
		 ORDER BY track_key
		 LIMIT ?`, limit+1)
	if err != nil {
		return nil, err
	}
	for likedRows.Next() {
		total++
		if total > limit {
			index.limited = true
			break
		}
		track, err := scanImportIndexTrack(likedRows)
		if err != nil {
			_ = likedRows.Close()
			return nil, err
		}
		index.addTrack(track, importRowRef{liked: true, key: strings.TrimSpace(track.TrackKey)})
	}
	if err := likedRows.Err(); err != nil {
		_ = likedRows.Close()
		return nil, err
	}
	_ = likedRows.Close()

	playlistRows, err := store.db.SQL().QueryContext(ctx,
		`SELECT id, track_key, recording_mbid, artist_name, title, album_mbid, album_title,
		        duration_ms, cover_path, availability_tier
		 FROM playlist_tracks
		 ORDER BY track_key
		 LIMIT ?`, limit+1)
	if err != nil {
		return nil, err
	}
	for playlistRows.Next() {
		total++
		if total > limit {
			index.limited = true
			break
		}
		var (
			id    int64
			track LibraryTrack
		)
		if err := playlistRows.Scan(
			&id, &track.TrackKey, &track.RecordingMBID, &track.ArtistName, &track.Title,
			&track.AlbumMBID, &track.AlbumTitle, &track.DurationMS, &track.CoverPath,
			&track.AvailabilityTier,
		); err != nil {
			_ = playlistRows.Close()
			return nil, err
		}
		index.addTrack(track, importRowRef{liked: false, id: id, key: strings.TrimSpace(track.TrackKey)})
	}
	if err := playlistRows.Err(); err != nil {
		_ = playlistRows.Close()
		return nil, err
	}
	_ = playlistRows.Close()
	return index, nil
}

// scanImportIndexTrack scans a row shaped (track_key, recording_mbid,
// artist_name, title, album_mbid, album_title, duration_ms, cover_path,
// availability_tier).
func scanImportIndexTrack(rows interface {
	Scan(dest ...any) error
}) (LibraryTrack, error) {
	var t LibraryTrack
	err := rows.Scan(
		&t.TrackKey, &t.RecordingMBID, &t.ArtistName, &t.Title, &t.AlbumMBID,
		&t.AlbumTitle, &t.DurationMS, &t.CoverPath, &t.AvailabilityTier,
	)
	return t, err
}

func (index *importIndex) addTrack(track LibraryTrack, ref importRowRef) {
	key := strings.TrimSpace(track.TrackKey)
	if key == "" {
		return
	}
	ref.key = key
	score := importIndexTrackScore(track)
	if _, ok := index.refs[key]; !ok || score > index.scores[key] {
		index.refs[key] = ref
		index.scores[key] = score
	}
	if artist, title, ok := splitImportTrackKey(key); ok {
		if derived := CanonicalTrackKey("", artist, title); derived != "track:|" {
			if _, exists := index.byCanonical[derived]; !exists {
				index.byCanonical[derived] = key
			}
		}
	}
	if artist := strings.TrimSpace(track.ArtistName); artist != "" || strings.TrimSpace(track.Title) != "" {
		if derived := CanonicalTrackKey("", track.ArtistName, track.Title); derived != "track:|" {
			if _, exists := index.byCanonical[derived]; !exists {
				index.byCanonical[derived] = key
			}
		}
	}
	if mbid := normalizeImportMBID(track.RecordingMBID); mbid != "" {
		if _, exists := index.byMBID[mbid]; !exists {
			index.byMBID[mbid] = key
		}
	}
}

func importIndexTrackScore(track LibraryTrack) int {
	score := 0
	for _, v := range []string{
		track.RecordingMBID, track.Title, track.ArtistName, track.AlbumMBID,
		track.AlbumTitle, track.CoverPath,
	} {
		if strings.TrimSpace(v) != "" {
			score++
		}
	}
	if track.DurationMS > 0 {
		score++
	}
	if tier := strings.TrimSpace(track.AvailabilityTier); tier != "" && tier != "unknown" {
		score++
	}
	return score
}

func normalizeImportMBID(raw string) string {
	mbid := strings.ToLower(strings.TrimSpace(raw))
	mbid = strings.ReplaceAll(mbid, "-", "")
	if len(mbid) != 32 {
		return ""
	}
	for _, r := range mbid {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return ""
		}
	}
	return mbid
}

func validImportTrackKey(key string) bool {
	k := strings.TrimSpace(key)
	if k == "" {
		return false
	}
	if normalizeImportMBID(k) != "" {
		return true
	}
	if strings.HasPrefix(k, "track:") {
		_, _, ok := splitImportTrackKey(k)
		return ok
	}
	return false
}

func (s *LibraryStore) importTrackByRef(ctx context.Context, ref importRowRef) (LibraryTrack, bool) {
	if s == nil || s.db == nil {
		return LibraryTrack{}, false
	}
	var track LibraryTrack
	var err error
	if ref.liked {
		err = s.db.SQL().QueryRowContext(ctx,
			`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
			        album_mbid, album_title, duration_ms, cover_path, availability_tier
			 FROM liked_songs WHERE track_key = ? LIMIT 1`, ref.key).Scan(
			&track.TrackKey, &track.RecordingMBID, &track.Title, &track.ArtistMBID,
			&track.ArtistName, &track.AlbumMBID, &track.AlbumTitle, &track.DurationMS,
			&track.CoverPath, &track.AvailabilityTier,
		)
	} else {
		err = s.db.SQL().QueryRowContext(ctx,
			`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
			        album_mbid, album_title, duration_ms, cover_path, availability_tier
			 FROM playlist_tracks WHERE id = ? LIMIT 1`, ref.id).Scan(
			&track.TrackKey, &track.RecordingMBID, &track.Title, &track.ArtistMBID,
			&track.ArtistName, &track.AlbumMBID, &track.AlbumTitle, &track.DurationMS,
			&track.CoverPath, &track.AvailabilityTier,
		)
	}
	if err != nil {
		return LibraryTrack{}, false
	}
	return track, true
}
