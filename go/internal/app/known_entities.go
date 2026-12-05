package app

import (
	"context"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// knownEntitySource implements metadata.KnownEntitySource over the local
// library SQLite database. It is used only for symbol-only queries, which the
// core FTS tokenizer cannot match.
type knownEntitySource struct {
	store *library.LibraryStore
}

func newKnownEntitySource(store *library.LibraryStore) metadata.KnownEntitySource {
	if store == nil {
		return nil
	}
	return &knownEntitySource{store: store}
}

func (k *knownEntitySource) MatchKnownArtists(ctx context.Context, needle string, limit int) ([]metadata.ArtistSummary, error) {
	query := strings.ToLower(strings.TrimSpace(needle))
	if query == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	out := make([]metadata.ArtistSummary, 0, limit)
	seen := make(map[string]struct{}, limit)

	add := func(mbid, name, disambiguation, country, avatar, accent string) {
		if len(out) >= limit {
			return
		}
		mbid = strings.TrimSpace(mbid)
		name = strings.TrimSpace(name)
		// Name-only followed rows have no navigable id; skip them.
		if mbid == "" || name == "" || strings.HasPrefix(mbid, "artist:") {
			return
		}
		if !strings.Contains(strings.ToLower(name), query) {
			return
		}
		key := strings.ToLower(mbid)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		if strings.TrimSpace(accent) == "" {
			accent = metadata.DefaultAccentHex
		}
		out = append(out, metadata.ArtistSummary{
			MBID:            mbid,
			Name:            name,
			Disambiguation:  disambiguation,
			Country:         country,
			AvatarLocalPath: avatar,
			AccentHex:       accent,
		})
	}

	followed, err := k.store.ListFollowedArtists(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range followed {
		add(a.MBID, a.Name, a.Disambiguation, a.Country, a.AvatarLocalPath, a.AccentHex)
	}
	if len(out) >= limit {
		return out, nil
	}

	saved, err := k.store.ListSavedAlbums(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range saved {
		add(a.ArtistMBID, a.ArtistName, "", "", "", a.AccentHex)
	}
	if len(out) >= limit {
		return out, nil
	}

	liked, err := k.store.ListLikedSongs(ctx, "", 200, 0)
	if err != nil {
		return nil, err
	}
	for _, t := range liked {
		add(t.ArtistMBID, t.ArtistName, "", "", "", "")
	}
	if len(out) >= limit {
		return out, nil
	}

	history, err := k.store.ListPlayHistory(ctx, 200, true)
	if err != nil {
		return nil, err
	}
	for _, h := range history {
		add(h.ArtistMBID, h.ArtistName, "", "", "", "")
	}
	return out, nil
}

func (k *knownEntitySource) MatchKnownAlbums(ctx context.Context, needle string, limit int) ([]metadata.AlbumMeta, error) {
	query := strings.ToLower(strings.TrimSpace(needle))
	if query == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	out := make([]metadata.AlbumMeta, 0, limit)
	seen := make(map[string]struct{}, limit)

	add := func(mbid, title, artistMBID, artistName, releaseType, releaseDate, cover, accent string) {
		if len(out) >= limit {
			return
		}
		mbid = strings.TrimSpace(mbid)
		title = strings.TrimSpace(title)
		if mbid == "" || title == "" {
			return
		}
		if !strings.Contains(strings.ToLower(title), query) &&
			!strings.Contains(strings.ToLower(artistName), query) {
			return
		}
		key := strings.ToLower(mbid)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		if strings.TrimSpace(releaseType) == "" {
			releaseType = metadata.ReleaseTypeAlbum
		}
		if strings.TrimSpace(accent) == "" {
			accent = metadata.DefaultAccentHex
		}
		out = append(out, metadata.AlbumMeta{
			ReleaseGroupMBID: mbid,
			Title:            title,
			ArtistMBID:       strings.TrimSpace(artistMBID),
			ArtistName:       strings.TrimSpace(artistName),
			ReleaseType:      releaseType,
			ReleaseDate:      strings.TrimSpace(releaseDate),
			CoverThumbPath:   cover,
			AccentHex:        accent,
		})
	}

	saved, err := k.store.ListSavedAlbums(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range saved {
		add(a.ReleaseGroupMBID, a.Title, a.ArtistMBID, a.ArtistName, a.ReleaseType, a.ReleaseDate, a.CoverThumbPath, a.AccentHex)
	}
	if len(out) >= limit {
		return out, nil
	}

	history, err := k.store.ListPlayHistory(ctx, 200, true)
	if err != nil {
		return nil, err
	}
	for _, h := range history {
		add(h.AlbumMBID, h.AlbumTitle, h.ArtistMBID, h.ArtistName, "", "", h.CoverPath, "")
	}
	return out, nil
}
