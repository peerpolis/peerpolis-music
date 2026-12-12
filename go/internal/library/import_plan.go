package library

import (
	"context"
	"errors"
	"strings"
)

// UI Milestone 69: liked-song planning.
//
// Liked songs are the only entity that may be written without a local match:
// they are the user's own wishlist pool, so an empty library can still receive
// them. When a row matches a local track it is upgraded to that track (and is
// not duplicated); otherwise the row is written exactly as the export carries
// it, with no invented MBID and availability "unknown".

// LikedImportPlan is the dry-run plan for one liked-songs source.
type LikedImportPlan struct {
	Format          string
	Detected        int
	Matched         int
	Duplicates      int
	IdentityOnly    int
	Skipped         map[string]int
	AddTracks       []LibraryTrack
	Warnings        []string
	MatchingLimited bool
}

// PlanLikedImport resolves liked rows through the same tiers as every other
// import. It performs no writes.
func PlanLikedImport(ctx context.Context, store *LibraryStore, cache *TrackSourceCache, format string, entries []ImportEntry) (*LikedImportPlan, error) {
	ctx = defaultCtx(ctx)
	if store == nil {
		return nil, errors.New("library store is not initialized")
	}
	if len(entries) > ImportMaxLikedEntries {
		return nil, importErrorf("invalid_argument", "That export has too many liked songs to import (the limit is 50,000).")
	}
	if strings.TrimSpace(format) == "" {
		format = "external"
	}
	plan := &LikedImportPlan{
		Format:   format,
		Detected: len(entries),
		Skipped:  map[string]int{},
		Warnings: []string{},
	}
	index, err := buildImportIndex(ctx, store, PlaylistImportMaxIndexTracks)
	if err != nil {
		return nil, err
	}
	if index.limited {
		plan.MatchingLimited = true
		plan.Warnings = append(plan.Warnings, "matching_limited")
	}

	likedKeys := make(map[string]struct{}, 1024)
	likedMBIDs := make(map[string]struct{}, 256)
	rows, err := store.db.SQL().QueryContext(ctx,
		`SELECT track_key, recording_mbid FROM liked_songs ORDER BY track_key LIMIT ?`,
		PlaylistImportMaxIndexTracks)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key, mbid string
		if err := rows.Scan(&key, &mbid); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if key = strings.TrimSpace(key); key != "" {
			likedKeys[key] = struct{}{}
		}
		if mbid = normalizeImportMBID(mbid); mbid != "" {
			likedMBIDs[mbid] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.Reason != "" {
			plan.Skipped[entry.Reason]++
			continue
		}
		match := matchImportEntry(ctx, store, cache, index, entry)
		local := match.Track != nil
		var track LibraryTrack
		if match.Key != "" {
			track = buildImportLibraryTrack(entry, match)
			if local {
				plan.Matched++
			}
		} else {
			title := strings.TrimSpace(entry.Title)
			if title == "" {
				plan.Skipped["missing_title"]++
				continue
			}
			key := CanonicalTrackKey("", entry.Artist, title)
			if key == "track:|" {
				plan.Skipped["missing_title"]++
				continue
			}
			track = LibraryTrack{
				TrackKey:         key,
				Title:            title,
				ArtistName:       strings.TrimSpace(entry.Artist),
				AlbumTitle:       strings.TrimSpace(entry.AlbumTitle),
				DurationMS:       entry.DurationMS,
				AvailabilityTier: "unknown",
			}
		}
		if strings.TrimSpace(track.Title) == "" {
			plan.Skipped["missing_title"]++
			continue
		}
		key := strings.TrimSpace(track.TrackKey)
		if _, exists := seen[key]; exists {
			plan.Duplicates++
			continue
		}
		if _, exists := likedKeys[key]; exists {
			plan.Duplicates++
			continue
		}
		if mbid := normalizeImportMBID(track.RecordingMBID); mbid != "" {
			if _, exists := likedMBIDs[mbid]; exists {
				plan.Duplicates++
				continue
			}
		}
		seen[key] = struct{}{}
		if !local {
			plan.IdentityOnly++
		}
		plan.AddTracks = append(plan.AddTracks, track)
	}
	if plan.Skipped == nil {
		plan.Skipped = map[string]int{}
	}
	return plan, nil
}

// WouldAdd reports how many liked rows the plan would insert.
func (p *LikedImportPlan) WouldAdd() int {
	if p == nil {
		return 0
	}
	return len(p.AddTracks)
}
