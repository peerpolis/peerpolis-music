package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// UI Milestone 69: provider export adapters.
//
// This file owns detection, bounded reading and the shared shapes. It never
// contacts the network, the daemon, a resolver or a metadata provider: every
// entry is built only from the bytes the user picked.

const (
	// ImportMaxPlainFileBytes bounds a single non-archive provider file.
	ImportMaxPlainFileBytes = 32 << 20
	// ImportMaxArchiveBytes bounds the archive on disk before it is opened.
	ImportMaxArchiveBytes = 2 << 30
	// ImportMaxArchiveMembers bounds the central-directory entries.
	ImportMaxArchiveMembers = 512
	// ImportMaxArchiveReadBytes bounds the sum of uncompressed member bytes.
	ImportMaxArchiveReadBytes = 64 << 20
	// ImportMaxMemberBytes bounds one uncompressed archive member.
	ImportMaxMemberBytes = 32 << 20
	// ImportMaxPlaylists bounds the playlists in one source.
	ImportMaxPlaylists = 200
	// ImportMaxLikedEntries bounds the liked rows in one source.
	ImportMaxLikedEntries = 50000
	// ImportMaxEntriesPerSource bounds every entry in one source.
	ImportMaxEntriesPerSource = 100000
	// ImportMaxCSVRecords bounds the records read from one CSV file.
	ImportMaxCSVRecords = 100000
	// ImportMaxCSVColumns bounds the columns in one CSV file.
	ImportMaxCSVColumns = 64
	// ImportMaxApplyBatch bounds the playlists applied per command.
	ImportMaxApplyBatch = 25
	// ImportMaxExportBytes bounds a playlist export written to disk.
	ImportMaxExportBytes = 16 << 20
)

// ImportFileInfo describes one picked file (or archive member) in a preview.
type ImportFileInfo struct {
	Name      string `json:"name"`
	Role      string `json:"role"`
	Playlists int    `json:"playlists,omitempty"`
}

// ImportPlaylist is one playlist discovered in a provider export.
type ImportPlaylist struct {
	Index       int
	ExternalID  string
	Name        string
	SourceFile  string
	Entries     []ImportEntry
	Skipped     map[string]int
	Fingerprint string
}

// ParsedImport is the adapter output: liked rows plus ordered playlists.
type ParsedImport struct {
	Source       string
	Format       string
	Files        []ImportFileInfo
	LikedEntries []ImportEntry
	LikedSkipped map[string]int
	Playlists    []ImportPlaylist
	Warnings     []string
	Fingerprint  string
}

// ParseImportSource reads and classifies one local file or archive. It never
// writes anything and never contacts a network service.
func ParseImportSource(localPath string) (*ParsedImport, error) {
	if err := ValidatePlaylistImportPath(localPath); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(localPath)
	info, err := os.Stat(trimmed)
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	if info.IsDir() {
		return nil, importErrorf("is_directory", "That's a folder, not an export file. Choose the file that was exported.")
	}
	if strings.EqualFold(filepath.Ext(trimmed), ".zip") {
		if info.Size() > ImportMaxArchiveBytes {
			return nil, importErrorf("file_too_large", "That archive is larger than 2 GiB. Export a smaller range and try again.")
		}
		return parseImportArchive(trimmed)
	}
	if info.Size() > ImportMaxPlainFileBytes {
		return nil, importErrorf("file_too_large", "That file is larger than 32 MiB. Split it and try again.")
	}
	data, err := readImportFile(trimmed)
	if err != nil {
		return nil, err
	}
	return parseImportBytes(path.Base(trimmed), data)
}

func readImportFile(localPath string) ([]byte, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, ImportMaxPlainFileBytes+1))
	if err != nil {
		return nil, classifyPlaylistImportFileError(err)
	}
	if len(data) > ImportMaxPlainFileBytes {
		return nil, importErrorf("file_too_large", "That file is larger than 32 MiB. Split it and try again.")
	}
	return data, nil
}

func gateImportText(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, importErrorf("empty_file", "That file is empty.")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, importErrorf("binary_file", "That file doesn't look like a text export. Choose the JSON, CSV, M3U or ZIP file that was exported.")
	}
	if !utf8.Valid(data) {
		return nil, importErrorf("invalid_encoding", "That file isn't UTF-8 text. Save it as UTF-8 and try again.")
	}
	return data, nil
}

func parseImportBytes(name string, data []byte) (*ParsedImport, error) {
	data, err := gateImportText(data)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(name))
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		if parsed, ok, err := parseSpotifyJSON(name, trimmed); err != nil || ok {
			return parsed, err
		}
		if isPeerPolisExportJSON(trimmed) {
			return parsePlaylistThroughM57(name, data, "json", "peerpolis_json")
		}
		if trimmed[0] == '[' {
			return parsePlaylistThroughM57(name, data, "json", "peerpolis_json")
		}
		return nil, importErrorf("unsupported_source", "We couldn't find a Spotify or YouTube Music library in that JSON file. Supported: Spotify Playlist*.json/YourLibrary.json, YouTube Music Takeout CSV or ZIP, .m3u, .m3u8, and PeerPolis .json.")
	}
	if ext == ".csv" {
		return parseYouTubeTakeoutCSV(name, data, nil)
	}
	if ext == ".m3u" || ext == ".m3u8" || looksLikeM3U(string(trimmed)) {
		return parsePlaylistThroughM57(name, data, "auto", "m3u")
	}
	return nil, importErrorf("unsupported_source", "We couldn't read that export file. Supported: Spotify Playlist*.json/YourLibrary.json, YouTube Music Takeout CSV or ZIP, .m3u, .m3u8, and PeerPolis .json.")
}

func isPeerPolisExportJSON(data []byte) bool {
	var doc struct {
		Version *int             `json:"version"`
		Tracks  *json.RawMessage `json:"tracks"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return false
	}
	return doc.Version != nil && doc.Tracks != nil
}

func parsePlaylistThroughM57(name string, data []byte, format, source string) (*ParsedImport, error) {
	parsed, err := ParsePlaylistBytes(data, format, name, pathStem(name))
	if err != nil {
		return nil, err
	}
	entries := parsed.Entries
	if len(entries) > ImportMaxLikedEntries {
		return nil, importErrorf("too_many_entries", "That playlist has too many entries to import (the limit is 50,000).")
	}
	playlist := ImportPlaylist{
		Index:      0,
		ExternalID: externalIDFor(source, parsed.SuggestedName),
		Name:       parsed.SuggestedName,
		SourceFile: name,
		Entries:    entries,
		Skipped:    map[string]int{},
	}
	playlist.Fingerprint = playlistFingerprint(source, playlist)
	out := &ParsedImport{
		Source:       source,
		Format:       parsed.Format,
		Files:        []ImportFileInfo{{Name: name, Role: "playlist", Playlists: 1}},
		LikedSkipped: map[string]int{},
		Playlists:    []ImportPlaylist{playlist},
		Warnings:     parsed.Warnings,
	}
	out.Fingerprint = sourceFingerprint(source, out)
	return out, nil
}

// importCSVRecords reads a bounded CSV document. The header is included.
func importCSVRecords(data []byte) ([][]string, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.ReuseRecord = false
	reader.LazyQuotes = false
	records := make([][]string, 0, 64)
	total := 0
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			if parseErr, ok := err.(*csv.ParseError); ok {
				return nil, importErrorf("invalid_csv", "That CSV is malformed near line %d. Re-export it and try again.", parseErr.Line)
			}
			return nil, importErrorf("invalid_csv", "That CSV is malformed. Re-export it and try again.")
		}
		if len(record) > ImportMaxCSVColumns {
			return nil, importErrorf("unsupported_source", "That CSV has too many columns to be a YouTube Music export.")
		}
		for _, field := range record {
			total += len(field) + 1
		}
		if total > ImportMaxPlainFileBytes {
			return nil, importErrorf("file_too_large", "That CSV is larger than 32 MiB. Export a smaller range and try again.")
		}
		records = append(records, record)
		if len(records) > ImportMaxCSVRecords {
			return nil, importErrorf("too_many_entries", "That CSV has too many rows to import (the limit is 100,000).")
		}
	}
	if len(records) == 0 {
		return nil, importErrorf("empty_file", "That file is empty.")
	}
	return records, nil
}

func normalizeImportHeader(raw string) string {
	value := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	folded, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), value)
	if err == nil {
		value = folded
	}
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func headerIndex(header []string) (map[string]int, string) {
	index := make(map[string]int, len(header))
	keys := make([]string, 0, len(header))
	for i, raw := range header {
		key := normalizeImportHeader(raw)
		if key == "" {
			continue
		}
		if _, exists := index[key]; exists {
			continue
		}
		index[key] = i
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return index, strings.Join(keys, ",")
}

type importCSVKind int

const (
	importCSVUnknown importCSVKind = iota
	importCSVLibrary
	importCSVUploads
	importCSVPlaylist
)

var importLibraryHeaderSets = map[string]struct{}{
	"albumtitle,artistname1,songtitle,videoid": {},
	"albumtitle,artistname,songtitle,videoid":  {},
	"artistname1,songtitle,videoid":            {},
	"artistname,songtitle,videoid":             {},
}

var importUploadsHeaderSets = map[string]struct{}{
	"albumtitle,artistname1,songtitle": {},
	"albumtitle,artistname,songtitle":  {},
	"artistname1,songtitle":            {},
	"artistname,songtitle":             {},
}

func classifyImportCSV(header []string) (importCSVKind, map[string]int) {
	index, signature := headerIndex(header)
	if signature == "" {
		return importCSVUnknown, index
	}
	if _, ok := importLibraryHeaderSets[signature]; ok {
		return importCSVLibrary, index
	}
	if _, ok := importUploadsHeaderSets[signature]; ok {
		return importCSVUploads, index
	}
	if signature == "playlistvideocreationtimestamp,videoid" {
		return importCSVPlaylist, index
	}
	return importCSVUnknown, index
}

func csvColumn(index map[string]int, names ...string) int {
	for _, name := range names {
		if column, ok := index[name]; ok {
			return column
		}
	}
	return -1
}

func csvField(record []string, column int) string {
	if column < 0 || column >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[column])
}

func addImportSkip(counts map[string]int, reason string) {
	if counts == nil {
		return
	}
	counts[reason]++
}

func newImportEntry(artist, title, album, providerID, sourceKind string) ImportEntry {
	entry := ImportEntry{
		Artist:     truncateImportField(artist, newWarningSet(nil)),
		Title:      truncateImportField(title, newWarningSet(nil)),
		AlbumTitle: truncateImportField(album, newWarningSet(nil)),
		ProviderID: truncateImportField(providerID, newWarningSet(nil)),
		SourceKind: sourceKind,
	}
	entry.Display = formatImportDisplay(entry.Artist, entry.Title)
	return entry
}

func externalIDFor(source, name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
	return source + ":name:" + hex.EncodeToString(sum[:8])
}

func uniqueExternalID(base string, used map[string]struct{}) string {
	if _, exists := used[base]; !exists {
		used[base] = struct{}{}
		return base
	}
	for i := 2; ; i++ {
		candidate := base + "-" + strconv.Itoa(i)
		if _, exists := used[candidate]; !exists {
			used[candidate] = struct{}{}
			return candidate
		}
	}
}

func playlistFingerprint(source string, playlist ImportPlaylist) string {
	h := sha256.New()
	_, _ = io.WriteString(h, source)
	_, _ = io.WriteString(h, "\x00")
	_, _ = io.WriteString(h, playlist.ExternalID)
	_, _ = io.WriteString(h, "\x00")
	_, _ = io.WriteString(h, playlist.Name)
	for _, entry := range playlist.Entries {
		_, _ = io.WriteString(h, "\x00")
		_, _ = io.WriteString(h, entry.Artist)
		_, _ = io.WriteString(h, "\x1f")
		_, _ = io.WriteString(h, entry.Title)
		_, _ = io.WriteString(h, "\x1f")
		_, _ = io.WriteString(h, entry.AlbumTitle)
		_, _ = io.WriteString(h, "\x1f")
		_, _ = io.WriteString(h, entry.ProviderID)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func sourceFingerprint(source string, parsed *ParsedImport) string {
	h := sha256.New()
	_, _ = io.WriteString(h, source)
	for _, file := range parsed.Files {
		_, _ = io.WriteString(h, "\x00file:")
		_, _ = io.WriteString(h, file.Name)
	}
	for _, entry := range parsed.LikedEntries {
		_, _ = io.WriteString(h, "\x00liked:")
		_, _ = io.WriteString(h, entry.Artist)
		_, _ = io.WriteString(h, "\x1f")
		_, _ = io.WriteString(h, entry.Title)
		_, _ = io.WriteString(h, "\x1f")
		_, _ = io.WriteString(h, entry.ProviderID)
	}
	for _, playlist := range parsed.Playlists {
		_, _ = io.WriteString(h, "\x00playlist:")
		_, _ = io.WriteString(h, playlist.Fingerprint)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func importSkipList(counts map[string]int) []importSkipCount {
	if len(counts) == 0 {
		return []importSkipCount{}
	}
	keys := make([]string, 0, len(counts))
	for reason := range counts {
		keys = append(keys, reason)
	}
	sort.Strings(keys)
	out := make([]importSkipCount, 0, len(keys))
	for _, reason := range keys {
		out = append(out, importSkipCount{Reason: reason, Count: counts[reason]})
	}
	return out
}

// importSkipCount is the stable preview shape for skipped rows.
type importSkipCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}
