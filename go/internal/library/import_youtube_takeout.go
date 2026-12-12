package library

import (
	"path/filepath"
	"strings"
)

// UI Milestone 69: YouTube Music Takeout adapter.
//
// Real Takeout layouts observed in public exports (see the plan §3.3):
//   "music library songs.csv"  -> Video ID, Song Title, Album Title, Artist Name 1
//   "music uploads metadata.csv" -> Song Title, Album Title, Artist Name 1
//   "playlists/<name>.csv" -> Video ID, Playlist Video Creation Timestamp
//
// Per-playlist rows carry only video ids, so their metadata is joined against
// the library CSV in the same file/archive. Rows that cannot be joined are
// skipped as metadata_missing; nothing is ever fetched from the network.

type takeoutLibraryEntry struct {
	VideoID string
	Artist  string
	Title   string
	Album   string
}

type takeoutCSVResult struct {
	Kind         importCSVKind
	Name         string
	LikedEntries []ImportEntry
	Library      map[string]takeoutLibraryEntry
	VideoOrder   []string
	Skipped      map[string]int
	Warnings     []string
}

func parseTakeoutRecords(name string, records [][]string) (*takeoutCSVResult, error) {
	if len(records) == 0 {
		return nil, importErrorf("empty_file", "That file is empty.")
	}
	kind, index := classifyImportCSV(records[0])
	if kind == importCSVUnknown {
		return nil, importErrorf("unsupported_source", "That CSV isn't a YouTube Music library export. Export YouTube Music with English as your Google account language, or use the YouTube Music link import.")
	}
	result := &takeoutCSVResult{
		Kind:    kind,
		Name:    name,
		Library: map[string]takeoutLibraryEntry{},
		Skipped: map[string]int{},
	}
	videoCol := csvColumn(index, "videoid")
	titleCol := csvColumn(index, "songtitle")
	albumCol := csvColumn(index, "albumtitle")
	artistCol := csvColumn(index, "artistname1", "artistname")
	rows := records[1:]
	for _, row := range rows {
		if kind == importCSVPlaylist {
			video := csvField(row, videoCol)
			if video == "" {
				addImportSkip(result.Skipped, "missing_provider_id")
				continue
			}
			result.VideoOrder = append(result.VideoOrder, video)
			if len(result.VideoOrder) > ImportMaxLikedEntries {
				return nil, importErrorf("too_many_entries", "That playlist has too many entries to import (the limit is 50,000).")
			}
			continue
		}
		title := csvField(row, titleCol)
		if title == "" {
			addImportSkip(result.Skipped, "missing_title")
			continue
		}
		entry := newImportEntry(csvField(row, artistCol), title, csvField(row, albumCol), csvField(row, videoCol), "youtube_music")
		if len(result.LikedEntries) >= ImportMaxLikedEntries {
			return nil, importErrorf("too_many_entries", "That export has more than 50,000 library songs. Split it and try again.")
		}
		result.LikedEntries = append(result.LikedEntries, entry)
		if video := strings.TrimSpace(entry.ProviderID); video != "" {
			result.Library[video] = takeoutLibraryEntry{
				VideoID: video,
				Artist:  entry.Artist,
				Title:   entry.Title,
				Album:   entry.AlbumTitle,
			}
		} else {
			result.Warnings = append(result.Warnings, "missing_provider_id")
		}
	}
	return result, nil
}

func takeoutPlaylistTitle(fileName string) string {
	base := filepath.Base(fileName)
	for _, extension := range []string{".csv", ".m3u8", ".m3u", ".json"} {
		if strings.HasSuffix(strings.ToLower(base), extension) {
			base = base[:len(base)-len(extension)]
			break
		}
	}
	title := SanitizePlaylistImportName(base)
	if title == "" {
		title = "YouTube Music playlist"
	}
	return title
}

func buildTakeoutPlaylist(fileName string, videoOrder []string, library map[string]takeoutLibraryEntry) (ImportPlaylist, int) {
	title := takeoutPlaylistTitle(fileName)
	playlist := ImportPlaylist{
		ExternalID: externalIDFor("youtube_music", title),
		Name:       title,
		SourceFile: fileName,
		Skipped:    map[string]int{},
	}
	total := 0
	seen := map[string]struct{}{}
	for _, video := range videoOrder {
		video = strings.TrimSpace(video)
		if video == "" {
			addImportSkip(playlist.Skipped, "missing_provider_id")
			continue
		}
		if _, repeated := seen[video]; repeated {
			// Let the M57 plan classify it as duplicate_in_file through the
			// canonical key; keep the row so the count is honest.
			addImportSkip(playlist.Skipped, "repeated_provider_id")
		}
		seen[video] = struct{}{}
		row, ok := library[video]
		if !ok {
			// UI M69.1: keep the row as a provider-id candidate instead of
			// hiding it. The matcher resolves it through the YouTube cache or
			// reports metadata_missing; nothing is guessed here.
			playlist.Entries = append(playlist.Entries, ImportEntry{
				ProviderID:      video,
				SourceKind:      "youtube_music",
				MetadataMissing: true,
				Display:         "(no title)",
			})
			total++
			continue
		}
		if len(playlist.Entries) >= ImportMaxLikedEntries {
			addImportSkip(playlist.Skipped, "too_many_entries")
			break
		}
		playlist.Entries = append(playlist.Entries, newImportEntry(row.Artist, row.Title, row.Album, video, "youtube_music"))
		total++
	}
	for i := range playlist.Entries {
		playlist.Entries[i].Index = i
	}
	playlist.Fingerprint = playlistFingerprint("youtube_music", playlist)
	return playlist, total
}

// parseYouTubeTakeoutCSV parses one loose CSV file. A playlist CSV picked
// without its library CSV has no metadata to join and yields an empty playlist
// with a metadata_missing count, never guessed rows.
func parseYouTubeTakeoutCSV(name string, data []byte, library map[string]takeoutLibraryEntry) (*ParsedImport, error) {
	records, err := importCSVRecords(data)
	if err != nil {
		return nil, err
	}
	parsed, err := parseTakeoutRecords(name, records)
	if err != nil {
		return nil, err
	}
	out := &ParsedImport{
		Source:       "youtube_music",
		Format:       "youtube_music",
		LikedSkipped: map[string]int{},
		Warnings:     parsed.Warnings,
	}
	switch parsed.Kind {
	case importCSVLibrary, importCSVUploads:
		out.LikedEntries = parsed.LikedEntries
		out.LikedSkipped = parsed.Skipped
		out.Files = []ImportFileInfo{{Name: name, Role: "liked"}}
	case importCSVPlaylist:
		merged := library
		if merged == nil {
			merged = map[string]takeoutLibraryEntry{}
		}
		playlist, _ := buildTakeoutPlaylist(name, parsed.VideoOrder, merged)
		playlist.Index = 0
		out.Playlists = []ImportPlaylist{playlist}
		out.Files = []ImportFileInfo{{Name: name, Role: "playlist", Playlists: 1}}
	}
	if countImportEntries(out) == 0 && len(out.LikedSkipped) == 0 && len(out.Playlists) == 0 {
		return nil, importErrorf("empty_export", "That export has no tracks we can read. Nothing was imported.")
	}
	out.Fingerprint = sourceFingerprint(out.Source, out)
	return out, nil
}

// mergeTakeoutResults folds archive members into one parsed import, joining
// playlist rows against every library CSV found in the same archive.
func mergeTakeoutResults(fileName string, results []*takeoutCSVResult) (*ParsedImport, error) {
	out := &ParsedImport{
		Source:       "youtube_music",
		Format:       "youtube_music",
		LikedSkipped: map[string]int{},
		Warnings:     []string{},
	}
	library := map[string]takeoutLibraryEntry{}
	var playlistFiles []*takeoutCSVResult
	for _, result := range results {
		switch result.Kind {
		case importCSVLibrary, importCSVUploads:
			out.LikedEntries = append(out.LikedEntries, result.LikedEntries...)
			for reason, count := range result.Skipped {
				out.LikedSkipped[reason] += count
			}
			for video, row := range result.Library {
				library[video] = row
			}
			out.Files = append(out.Files, ImportFileInfo{Name: result.Name, Role: "liked"})
		case importCSVPlaylist:
			playlistFiles = append(playlistFiles, result)
		}
		out.Warnings = append(out.Warnings, result.Warnings...)
	}
	if len(out.LikedEntries) > ImportMaxLikedEntries {
		return nil, importErrorf("too_many_entries", "That export has more than 50,000 library songs. Split it and try again.")
	}
	if len(playlistFiles) > ImportMaxPlaylists {
		return nil, importErrorf("too_many_entries", "That export has more than 200 playlists. Export a smaller range and try again.")
	}
	for _, result := range playlistFiles {
		playlist, _ := buildTakeoutPlaylist(result.Name, result.VideoOrder, library)
		playlist.Index = len(out.Playlists)
		out.Playlists = append(out.Playlists, playlist)
		out.Files = append(out.Files, ImportFileInfo{Name: filepath.Base(result.Name), Role: "playlist", Playlists: 1})
	}
	if countImportEntries(out) == 0 && len(out.Playlists) == 0 {
		return nil, importErrorf("empty_export", "That export has no tracks we can read. Nothing was imported.")
	}
	out.Fingerprint = sourceFingerprint(out.Source, out)
	return out, nil
}
