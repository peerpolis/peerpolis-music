package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// UI Milestone 57: playlist import.
//
// This file owns parsing only. It never contacts the network, the daemon, a
// resolver or a metadata provider; URLs found inside a playlist file are kept
// as text and reported as "url_not_fetched" instead of being fetched.

const (
	// PlaylistImportMaxFileBytes bounds the playlist document.
	PlaylistImportMaxFileBytes = 8 << 20
	// PlaylistImportMaxEntries bounds the number of non-comment entries.
	PlaylistImportMaxEntries = 5000
	// PlaylistImportMaxLineBytes bounds a single playlist line.
	PlaylistImportMaxLineBytes = 4096
	// PlaylistImportMaxNameRunes bounds a suggested or requested playlist name.
	PlaylistImportMaxNameRunes = 200
	// PlaylistImportMaxFieldRunes bounds one artist/title/album/key field.
	PlaylistImportMaxFieldRunes = 512
	// PlaylistImportMaxIndexTracks bounds the in-memory identity index.
	PlaylistImportMaxIndexTracks = 100000
	// PlaylistImportPreviewEntries bounds the per-entry preview payload.
	PlaylistImportPreviewEntries = 50
	// PlaylistImportPreviewUnmatched bounds the unmatched sample payload.
	PlaylistImportPreviewUnmatched = 200
	// PlaylistImportMaxRequestBytes bounds the command request body.
	PlaylistImportMaxRequestBytes = 16 << 10
)

// ImportError is a user-facing playlist import failure. Code is stable and
// machine-readable; Message is the exact copy shown by the UI and never
// contains a local path, a URL or file content.
type ImportError struct {
	Code    string
	Message string
}

func (e *ImportError) Error() string { return e.Message }

func importErrorf(code, format string, args ...any) *ImportError {
	return &ImportError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// ImportEntry is one parsed playlist entry, before matching.
type ImportEntry struct {
	Index         int
	Display       string
	Artist        string
	Title         string
	ArtistMBID    string
	AlbumMBID     string
	AlbumTitle    string
	RecordingMBID string
	TrackKey      string
	DurationMS    int64
	// ProviderID is the external provider identity (Spotify track URI or
	// YouTube video id). UI M69.1 matches it exactly for YouTube entries; it is
	// otherwise used only for repeated rows and stable playlist identity.
	ProviderID string
	// MetadataMissing marks a YouTube Takeout playlist row whose video id had no
	// library CSV metadata. It can still resolve through the provider-id tier;
	// otherwise the entry is reported as metadata_missing, never guessed.
	MetadataMissing bool
	// SourceKind is "m3u_uri", "m3u_path", "m3u_url", "json" or "youtube".
	SourceKind string
	// Reason is a parser-level reason (missing_location, url_not_fetched,
	// missing_title). Empty means the entry is a matching candidate.
	Reason string
}

// ParsedPlaylist is the parser output.
type ParsedPlaylist struct {
	Format        string // "m3u" or "json"
	SuggestedName string
	Entries       []ImportEntry
	Warnings      []string
}

type warningSet struct {
	seen map[string]struct{}
	out  *[]string
}

func newWarningSet(out *[]string) *warningSet {
	return &warningSet{seen: make(map[string]struct{}), out: out}
}

func (w *warningSet) add(code string) {
	if w == nil || w.out == nil || code == "" {
		return
	}
	if _, ok := w.seen[code]; ok {
		return
	}
	w.seen[code] = struct{}{}
	*w.out = append(*w.out, code)
}

// ValidatePlaylistImportPath rejects relative paths, content URIs and any value
// carrying a URL scheme before the file is touched.
func ValidatePlaylistImportPath(localPath string) error {
	p := strings.TrimSpace(localPath)
	if p == "" {
		return importErrorf("invalid_argument", "The import request is invalid. Choose a playlist file and a destination and try again.")
	}
	if strings.Contains(p, "://") || !filepath.IsAbs(p) {
		return importErrorf("unsupported_path", "This platform didn't give the app a readable file path. Copy the playlist into a folder PeerPolis Music can read, then try again.")
	}
	return nil
}

// ParsePlaylistFile reads and parses a local playlist file. format is
// "auto" (or empty), "m3u", "m3u8" or "json".
func ParsePlaylistFile(localPath, format string) (ParsedPlaylist, error) {
	if err := ValidatePlaylistImportPath(localPath); err != nil {
		return ParsedPlaylist{}, err
	}
	trimmedPath := strings.TrimSpace(localPath)
	data, err := readPlaylistImportFile(trimmedPath)
	if err != nil {
		return ParsedPlaylist{}, err
	}
	fallback := pathStem(trimmedPath)
	return ParsePlaylistBytes(data, format, trimmedPath, fallback)
}

// ParsePlaylistBytes parses already-read bytes. sourceName is used for format
// detection by extension; fallbackName is the suggested playlist name.
func ParsePlaylistBytes(data []byte, format, sourceName, fallbackName string) (ParsedPlaylist, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return ParsedPlaylist{}, importErrorf("empty_file", "That file is empty.")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return ParsedPlaylist{}, importErrorf("binary_file", "That file doesn't look like a text playlist. Choose an .m3u, .m3u8 or .json file.")
	}
	if !utf8.Valid(data) {
		return ParsedPlaylist{}, importErrorf("invalid_encoding", "That file isn't UTF-8 text. Save it as UTF-8 and try again.")
	}

	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	detected, err := detectPlaylistImportFormat(data, format, sourceName)
	if err != nil {
		return ParsedPlaylist{}, err
	}
	switch detected {
	case "json":
		return parsePlaylistJSON(text, fallbackName)
	default:
		return parsePlaylistM3U(text, fallbackName)
	}
}

func detectPlaylistImportFormat(data []byte, format, sourceName string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(format))
	switch norm {
	case "", "auto":
		// Fall through to extension/content sniffing.
	case "m3u", "m3u8":
		return "m3u", nil
	case "json":
		return "json", nil
	default:
		return "", importErrorf("invalid_argument", "The import request is invalid. Choose a playlist file and a destination and try again.")
	}

	switch strings.ToLower(path.Ext(sourceName)) {
	case ".json":
		return "json", nil
	case ".m3u", ".m3u8":
		return "m3u", nil
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		return "json", nil
	}
	if utf8.Valid(trimmed) && len(trimmed) > 0 && looksLikeM3U(string(trimmed)) {
		return "m3u", nil
	}
	return "", importErrorf("unknown_format", "We couldn't tell this file's format. Use an .m3u, .m3u8 or .json playlist.")
}

// looksLikeM3U keeps auto-detection honest: a .txt file full of prose is not a
// playlist, while a headerless list of paths or "Artist - Title" lines is.
func looksLikeM3U(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(upper, "#EXTM3U"),
			strings.HasPrefix(upper, "#EXTINF"),
			strings.HasPrefix(upper, "#PLAYLIST:"),
			strings.HasPrefix(lower, "peerpolis://track/"),
			isPlaylistURL(lower),
			strings.ContainsAny(line, `/\`),
			strings.Contains(line, " - "):
			return true
		}
		switch strings.ToLower(path.Ext(line)) {
		case ".mp3", ".flac", ".m4a", ".ogg", ".opus", ".wav", ".aiff", ".aif", ".wma", ".aac", ".m4b":
			return true
		}
	}
	return false
}

func readPlaylistImportFile(localPath string) ([]byte, error) {
	info, err := os.Stat(localPath)
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	if info.IsDir() {
		return nil, importErrorf("is_directory", "That's a folder, not a playlist file. Choose an .m3u, .m3u8 or .json file.")
	}
	if info.Size() > PlaylistImportMaxFileBytes {
		return nil, playlistImportTooLargeError()
	}
	f, err := os.Open(localPath)
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, PlaylistImportMaxFileBytes+1))
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	if len(data) > PlaylistImportMaxFileBytes {
		return nil, playlistImportTooLargeError()
	}
	return data, nil
}

func playlistImportTooLargeError() *ImportError {
	return importErrorf("file_too_large", "That playlist is larger than 8 MiB. Split it into smaller files and try again.")
}

func classifyPlaylistImportFileError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return importErrorf("file_not_found", "We couldn't find that file. It may have been moved or deleted.")
	case errors.Is(err, fs.ErrPermission):
		return importErrorf("permission_denied", "PeerPolis Music can't read that file. Check the file permissions and try again.")
	default:
		return importErrorf("file_not_found", "We couldn't find that file. It may have been moved or deleted.")
	}
}

func parsePlaylistM3U(text, fallbackName string) (ParsedPlaylist, error) {
	p := ParsedPlaylist{Format: "m3u", SuggestedName: fallbackName, Entries: make([]ImportEntry, 0, 32)}
	warn := newWarningSet(&p.Warnings)

	var pending *ImportEntry
	for _, raw := range strings.Split(text, "\n") {
		if len(raw) > PlaylistImportMaxLineBytes {
			raw = truncateRunes(raw, PlaylistImportMaxLineBytes)
			warn.add("field_truncated")
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "#EXTM3U"):
				continue
			case strings.HasPrefix(upper, "#PLAYLIST:"):
				name := sanitizeImportName(line[len("#PLAYLIST:"):], warn)
				if name != "" {
					p.SuggestedName = name
				}
			case strings.HasPrefix(upper, "#EXTINF:"):
				if pending != nil {
					entry := finalizePendingEntry(*pending)
					if err := appendImportEntry(&p, entry, warn); err != nil {
						return p, err
					}
				}
				durationMS, display := parseExtinf(line[len("#EXTINF:"):], warn)
				pending = &ImportEntry{DurationMS: durationMS, Display: display, SourceKind: "m3u_path"}
			default:
				// Any other # comment is ignored.
			}
			continue
		}

		entry := ImportEntry{SourceKind: "m3u_path"}
		if pending != nil {
			entry = *pending
			pending = nil
		}
		applyImportLocation(&entry, line)
		deriveImportEntryText(&entry)
		if err := appendImportEntry(&p, entry, warn); err != nil {
			return p, err
		}
	}
	if pending != nil {
		entry := finalizePendingEntry(*pending)
		if err := appendImportEntry(&p, entry, warn); err != nil {
			return p, err
		}
	}
	return p, nil
}

func finalizePendingEntry(entry ImportEntry) ImportEntry {
	entry.Reason = "missing_location"
	deriveImportEntryText(&entry)
	return entry
}

func appendImportEntry(p *ParsedPlaylist, entry ImportEntry, warn *warningSet) error {
	if len(p.Entries) >= PlaylistImportMaxEntries {
		return importErrorf("too_many_entries", "That playlist has more than 5 000 entries. Split it into smaller files and try again.")
	}
	entry.Index = len(p.Entries)
	if isPlaylistURL(strings.ToLower(strings.TrimSpace(entry.Display))) {
		// A URL must never reach SQLite, a log or the result dialog, even when a
		// malformed file puts it in the #EXTINF display instead of the location.
		entry.Display = ""
	}
	entry.Display = truncateImportField(entry.Display, warn)
	entry.Artist = truncateImportField(entry.Artist, warn)
	entry.Title = truncateImportField(entry.Title, warn)
	entry.AlbumTitle = truncateImportField(entry.AlbumTitle, warn)
	entry.TrackKey = truncateImportField(entry.TrackKey, warn)
	entry.RecordingMBID = truncateImportField(entry.RecordingMBID, warn)
	entry.ArtistMBID = truncateImportField(entry.ArtistMBID, warn)
	entry.AlbumMBID = truncateImportField(entry.AlbumMBID, warn)
	p.Entries = append(p.Entries, entry)
	return nil
}

func applyImportLocation(entry *ImportEntry, line string) {
	lower := strings.ToLower(line)
	switch {
	case strings.HasPrefix(lower, "peerpolis://track/"):
		entry.SourceKind = "m3u_uri"
		entry.TrackKey = strings.TrimSpace(line[len("peerpolis://track/"):])
	case isPlaylistURL(lower):
		entry.SourceKind = "m3u_url"
		entry.Reason = "url_not_fetched"
	default:
		entry.SourceKind = "m3u_path"
		if strings.TrimSpace(entry.Display) == "" {
			entry.Display = pathStem(line)
		}
	}
}

func isPlaylistURL(lower string) bool {
	for _, prefix := range []string{"http://", "https://", "magnet:", "ftp://", "file://"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func deriveImportEntryText(entry *ImportEntry) {
	if entry.SourceKind == "m3u_url" {
		return
	}
	if strings.TrimSpace(entry.Display) == "" && strings.HasPrefix(entry.TrackKey, "track:") {
		rest := strings.TrimPrefix(entry.TrackKey, "track:")
		if idx := strings.Index(rest, "|"); idx > 0 {
			entry.Artist = strings.TrimSpace(rest[:idx])
			entry.Title = strings.TrimSpace(rest[idx+1:])
			entry.Display = entry.Artist + " - " + entry.Title
			return
		}
	}
	if strings.TrimSpace(entry.Display) == "" && strings.TrimSpace(entry.Title) == "" {
		return
	}
	if strings.TrimSpace(entry.Artist) == "" && strings.TrimSpace(entry.Title) == "" {
		artist, title := splitImportDisplay(entry.Display)
		entry.Artist, entry.Title = artist, title
	}
	if strings.TrimSpace(entry.Display) == "" {
		if entry.Artist != "" {
			entry.Display = entry.Artist + " - " + entry.Title
		} else {
			entry.Display = entry.Title
		}
	}
}

func parseExtinf(rest string, warn *warningSet) (int64, string) {
	parts := strings.SplitN(rest, ",", 2)
	durationText := strings.TrimSpace(parts[0])
	display := ""
	if len(parts) == 2 {
		display = strings.TrimSpace(parts[1])
	}
	seconds, err := strconv.ParseFloat(durationText, 64)
	if err != nil || seconds < 0 || seconds > 86400 {
		warn.add("invalid_duration")
		return 0, display
	}
	return int64(seconds) * 1000, display
}

func splitImportDisplay(display string) (string, string) {
	d := strings.TrimSpace(display)
	if d == "" {
		return "", ""
	}
	idx := strings.Index(d, " - ")
	if idx <= 0 {
		return "", d
	}
	artist := strings.TrimSpace(d[:idx])
	title := strings.TrimSpace(d[idx+3:])
	if artist == "" || title == "" {
		return "", d
	}
	return artist, title
}

func pathStem(raw string) string {
	p := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	base := path.Base(p)
	if base == "." || base == "/" || base == "" {
		return ""
	}
	ext := path.Ext(base)
	switch strings.ToLower(ext) {
	case ".mp3", ".flac", ".m4a", ".ogg", ".opus", ".wav", ".aiff", ".aif", ".wma", ".aac", ".m4b", ".alac":
		base = strings.TrimSuffix(base, ext)
	}
	return strings.TrimSpace(stripLeadingTrackNumber(base))
}

func stripLeadingTrackNumber(value string) string {
	s := strings.TrimSpace(value)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 3 || i >= len(s) {
		return s
	}
	if !strings.ContainsRune("-._) ]", rune(s[i])) {
		return s
	}
	rest := strings.TrimLeft(s[i:], "-._) ]")
	if strings.TrimSpace(rest) == "" {
		return s
	}
	return strings.TrimSpace(rest)
}

func sanitizeImportName(raw string, warn *warningSet) string {
	name := truncateImportField(raw, warn)
	if isPlaylistURL(strings.ToLower(strings.TrimSpace(name))) {
		return ""
	}
	if utf8.RuneCountInString(name) > PlaylistImportMaxNameRunes {
		name = string([]rune(name)[:PlaylistImportMaxNameRunes])
		warn.add("playlist_name_truncated")
	}
	return strings.TrimSpace(name)
}

// SanitizePlaylistImportName applies the same name rules to a suggested name
// produced by a non-file source (for example a YouTube Music playlist title).
// It returns an empty string when the value cannot safely become a playlist
// name.
func SanitizePlaylistImportName(raw string) string {
	warnings := make([]string, 0, 1)
	return sanitizeImportName(raw, newWarningSet(&warnings))
}

func truncateImportField(raw string, warn *warningSet) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(raw))
	if utf8.RuneCountInString(s) > PlaylistImportMaxFieldRunes {
		s = string([]rune(s)[:PlaylistImportMaxFieldRunes])
		warn.add("field_truncated")
	}
	return strings.TrimSpace(s)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

type jsonPlaylistExport struct {
	Version  *int `json:"version"`
	Playlist *struct {
		Name string `json:"name"`
	} `json:"playlist"`
	Tracks *[]jsonExportTrack `json:"tracks"`
}

type jsonExportTrack struct {
	TrackKey      string `json:"track_key"`
	RecordingMBID string `json:"recording_mbid"`
	Title         string `json:"title"`
	ArtistMBID    string `json:"artist_mbid"`
	ArtistName    string `json:"artist_name"`
	AlbumMBID     string `json:"album_mbid"`
	AlbumTitle    string `json:"album_title"`
	DurationMS    int64  `json:"duration_ms"`
}

type jsonGenericTrack struct {
	Artist        string `json:"artist"`
	ArtistName    string `json:"artist_name"`
	Title         string `json:"title"`
	Name          string `json:"name"`
	AlbumTitle    string `json:"album_title"`
	AlbumMBID     string `json:"album_mbid"`
	ArtistMBID    string `json:"artist_mbid"`
	RecordingMBID string `json:"recording_mbid"`
	TrackKey      string `json:"track_key"`
	DurationMS    int64  `json:"duration_ms"`
}

func parsePlaylistJSON(text, fallbackName string) (ParsedPlaylist, error) {
	trimmed := bytes.TrimSpace([]byte(text))
	p := ParsedPlaylist{Format: "json", SuggestedName: fallbackName, Entries: make([]ImportEntry, 0, 32)}
	warn := newWarningSet(&p.Warnings)

	switch trimmed[0] {
	case '[':
		var tracks []jsonGenericTrack
		if err := json.Unmarshal(trimmed, &tracks); err != nil {
			return p, playlistImportJSONError(err)
		}
		if len(tracks) > PlaylistImportMaxEntries {
			return p, importErrorf("too_many_entries", "That playlist has more than 5 000 entries. Split it into smaller files and try again.")
		}
		for _, t := range tracks {
			entry := ImportEntry{
				Artist:        firstNonEmpty(t.Artist, t.ArtistName),
				Title:         firstNonEmpty(t.Title, t.Name),
				AlbumTitle:    t.AlbumTitle,
				AlbumMBID:     t.AlbumMBID,
				ArtistMBID:    t.ArtistMBID,
				RecordingMBID: t.RecordingMBID,
				TrackKey:      t.TrackKey,
				DurationMS:    maxInt64(t.DurationMS, 0),
				SourceKind:    "json",
			}
			if entry.Title == "" && entry.RecordingMBID == "" && entry.TrackKey == "" {
				entry.Reason = "missing_title"
			}
			entry.Display = formatImportDisplay(entry.Artist, entry.Title)
			if err := appendImportEntry(&p, entry, warn); err != nil {
				return p, err
			}
		}
	case '{':
		var doc jsonPlaylistExport
		if err := json.Unmarshal(trimmed, &doc); err != nil {
			return p, playlistImportJSONError(err)
		}
		if doc.Version == nil || doc.Tracks == nil {
			return p, importErrorf("unrecognized_json_shape", "That JSON file isn't a PeerPolis playlist export or a track list.")
		}
		if *doc.Version != 1 {
			return p, importErrorf("unsupported_version", "That playlist was written by a newer version of PeerPolis Music (version %d). Update the app to import it.", *doc.Version)
		}
		if doc.Playlist != nil && strings.TrimSpace(doc.Playlist.Name) != "" {
			p.SuggestedName = sanitizeImportName(doc.Playlist.Name, warn)
		}
		if len(*doc.Tracks) > PlaylistImportMaxEntries {
			return p, importErrorf("too_many_entries", "That playlist has more than 5 000 entries. Split it into smaller files and try again.")
		}
		for _, t := range *doc.Tracks {
			entry := ImportEntry{
				Artist:        t.ArtistName,
				Title:         t.Title,
				AlbumTitle:    t.AlbumTitle,
				AlbumMBID:     t.AlbumMBID,
				ArtistMBID:    t.ArtistMBID,
				RecordingMBID: t.RecordingMBID,
				TrackKey:      t.TrackKey,
				DurationMS:    maxInt64(t.DurationMS, 0),
				SourceKind:    "json",
			}
			if entry.Title == "" && entry.RecordingMBID == "" && entry.TrackKey == "" {
				entry.Reason = "missing_title"
			}
			entry.Display = formatImportDisplay(entry.Artist, entry.Title)
			if err := appendImportEntry(&p, entry, warn); err != nil {
				return p, err
			}
		}
	default:
		return p, importErrorf("unrecognized_json_shape", "That JSON file isn't a PeerPolis playlist export or a track list.")
	}
	return p, nil
}

func playlistImportJSONError(err error) error {
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return importErrorf("invalid_json", "That JSON playlist is malformed (near byte %d). Fix the file and try again.", syntaxErr.Offset)
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return importErrorf("invalid_json", "That JSON playlist is malformed (near byte %d). Fix the file and try again.", typeErr.Offset)
	}
	return importErrorf("invalid_json", "That JSON playlist is malformed. Fix the file and try again.")
}

func formatImportDisplay(artist, title string) string {
	artist = strings.TrimSpace(artist)
	title = strings.TrimSpace(title)
	if artist == "" {
		return title
	}
	if title == "" {
		return artist
	}
	return artist + " - " + title
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
