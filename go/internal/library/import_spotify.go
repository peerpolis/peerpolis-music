package library

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// UI Milestone 69: Spotify GDPR export adapter.
//
// Shapes (verified against a real public export; see the plan §3.2):
//   Playlist*.json -> {"playlists":[{"name":...,"items":[{"track":{...}}]}]}
//   YourLibrary.json -> {"tracks":[{"artist":...,"album":...,"track":...,"uri":...}]}
//
// Only the fields below are read. No metadata is completed from another field,
// no provider id is turned into a match key, and no network call is made.

type spotifyTrack struct {
	TrackName  string `json:"trackName"`
	ArtistName string `json:"artistName"`
	AlbumName  string `json:"albumName"`
	TrackURI   string `json:"trackUri"`
}

type spotifyItem struct {
	Track      *spotifyTrack   `json:"track"`
	Episode    json.RawMessage `json:"episode"`
	Audiobook  json.RawMessage `json:"audiobook"`
	LocalTrack json.RawMessage `json:"localTrack"`
}

type spotifyPlaylist struct {
	Name             string        `json:"name"`
	LastModifiedDate string        `json:"lastModifiedDate"`
	Items            []spotifyItem `json:"items"`
}

type spotifyPlaylistDoc struct {
	Playlists *[]spotifyPlaylist `json:"playlists"`
}

type spotifyLikedTrack struct {
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Track  string `json:"track"`
	URI    string `json:"uri"`
}

type spotifyLibraryDoc struct {
	Tracks *[]spotifyLikedTrack `json:"tracks"`
}

func jsonFieldPresent(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

// parseSpotifyJSON recognizes and parses both Spotify export documents. ok is
// false when the document is not a Spotify shape; err is set when it looks like
// JSON but is malformed or internally inconsistent.
func parseSpotifyJSON(name string, data []byte) (*ParsedImport, bool, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, false, playlistImportJSONError(err)
	}
	_, hasPlaylists := probe["playlists"]
	_, hasTracks := probe["tracks"]
	_, hasVersion := probe["version"]

	if hasPlaylists {
		parsed, err := parseSpotifyPlaylists(name, data)
		return parsed, true, err
	}
	if hasTracks && !hasVersion {
		parsed, err := parseSpotifyLiked(name, data)
		return parsed, true, err
	}
	return nil, false, nil
}

func parseSpotifyPlaylists(name string, data []byte) (*ParsedImport, error) {
	var doc spotifyPlaylistDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, playlistImportJSONError(err)
	}
	if doc.Playlists == nil {
		return nil, importErrorf("unsupported_source", "That JSON file isn't a Spotify playlist export.")
	}
	playlists := *doc.Playlists
	if len(playlists) > ImportMaxPlaylists {
		return nil, importErrorf("too_many_entries", "That export has more than 200 playlists. Export a smaller range and try again.")
	}
	out := &ParsedImport{
		Source:       "spotify",
		Format:       "spotify",
		Files:        []ImportFileInfo{{Name: name, Role: "playlists", Playlists: len(playlists)}},
		LikedSkipped: map[string]int{},
		Warnings:     []string{},
	}
	usedIDs := map[string]struct{}{}
	totalEntries := 0
	for index, raw := range playlists {
		playlistName := SanitizePlaylistImportName(raw.Name)
		if playlistName == "" {
			playlistName = fmt.Sprintf("Spotify playlist %d", index+1)
		}
		externalID := uniqueExternalID(externalIDFor("spotify", playlistName), usedIDs)
		playlist := ImportPlaylist{
			Index:      index,
			ExternalID: externalID,
			Name:       playlistName,
			SourceFile: name,
			Skipped:    map[string]int{},
		}
		missingProviderID := false
		for _, item := range raw.Items {
			if totalEntries >= ImportMaxEntriesPerSource {
				return nil, importErrorf("too_many_entries", "That export has more than 100,000 entries. Split it and try again.")
			}
			totalEntries++
			if jsonFieldPresent(item.Episode) {
				addImportSkip(playlist.Skipped, "podcast_episode")
				continue
			}
			if jsonFieldPresent(item.Audiobook) {
				addImportSkip(playlist.Skipped, "audiobook")
				continue
			}
			if jsonFieldPresent(item.LocalTrack) {
				addImportSkip(playlist.Skipped, "local_file")
				continue
			}
			if item.Track == nil {
				addImportSkip(playlist.Skipped, "unavailable_item")
				continue
			}
			title := strings.TrimSpace(item.Track.TrackName)
			if title == "" {
				addImportSkip(playlist.Skipped, "missing_title")
				continue
			}
			uri := strings.TrimSpace(item.Track.TrackURI)
			if strings.HasPrefix(strings.ToLower(uri), "spotify:local") {
				addImportSkip(playlist.Skipped, "local_file")
				continue
			}
			if uri == "" {
				missingProviderID = true
			}
			entry := newImportEntry(item.Track.ArtistName, title, item.Track.AlbumName, uri, "spotify")
			playlist.Entries = append(playlist.Entries, entry)
			if len(playlist.Entries) > ImportMaxLikedEntries {
				return nil, importErrorf("too_many_entries", "That playlist has too many entries to import (the limit is 50,000).")
			}
		}
		if missingProviderID {
			out.Warnings = append(out.Warnings, "missing_provider_id")
		}
		for entryIndex := range playlist.Entries {
			playlist.Entries[entryIndex].Index = entryIndex
		}
		playlist.Fingerprint = playlistFingerprint(out.Source, playlist)
		out.Playlists = append(out.Playlists, playlist)
	}
	if len(out.Playlists) == 0 {
		return nil, importErrorf("empty_export", "That export has no playlists we can read. Nothing was imported.")
	}
	out.Fingerprint = sourceFingerprint(out.Source, out)
	return out, nil
}

func parseSpotifyLiked(name string, data []byte) (*ParsedImport, error) {
	var doc spotifyLibraryDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, playlistImportJSONError(err)
	}
	if doc.Tracks == nil {
		return nil, importErrorf("unsupported_source", "That JSON file isn't a Spotify library export.")
	}
	out := &ParsedImport{
		Source:       "spotify",
		Format:       "spotify",
		Files:        []ImportFileInfo{{Name: name, Role: "liked", Playlists: 0}},
		LikedSkipped: map[string]int{},
		Warnings:     []string{},
	}
	for _, row := range *doc.Tracks {
		if len(out.LikedEntries) >= ImportMaxLikedEntries {
			return nil, importErrorf("too_many_entries", "That export has more than 50,000 liked songs. Split it and try again.")
		}
		title := strings.TrimSpace(row.Track)
		if title == "" {
			addImportSkip(out.LikedSkipped, "missing_title")
			continue
		}
		out.LikedEntries = append(out.LikedEntries, newImportEntry(row.Artist, title, row.Album, row.URI, "spotify"))
	}
	if len(out.LikedEntries) == 0 {
		return nil, importErrorf("empty_export", "That export has no liked songs we can read. Nothing was imported.")
	}
	out.Fingerprint = sourceFingerprint(out.Source, out)
	return out, nil
}

// mergeParsedImport folds one parsed document into an accumulator. Playlists
// keep their discovery order; liked rows concatenate.
func mergeParsedImport(into *ParsedImport, from *ParsedImport) {
	if from == nil {
		return
	}
	if into.Source == "" {
		into.Source = from.Source
	}
	if into.Format == "" {
		into.Format = from.Format
	}
	into.Files = append(into.Files, from.Files...)
	into.Warnings = append(into.Warnings, from.Warnings...)
	for reason, count := range from.LikedSkipped {
		into.LikedSkipped[reason] += count
	}
	into.LikedEntries = append(into.LikedEntries, from.LikedEntries...)
	for _, playlist := range from.Playlists {
		playlist.Index = len(into.Playlists)
		into.Playlists = append(into.Playlists, playlist)
	}
}

func countImportEntries(parsed *ParsedImport) int {
	total := len(parsed.LikedEntries)
	for _, playlist := range parsed.Playlists {
		total += len(playlist.Entries)
	}
	return total
}

// bytesHasJSONPrefix reports whether the document starts with a JSON token.
func bytesHasJSONPrefix(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}
