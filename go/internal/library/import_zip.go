package library

import (
	"archive/zip"
	"io"
	"os"
	"path"
	"sort"
	"strings"
)

// UI Milestone 69: bounded ZIP intake.
//
// The archive is never extracted: members are read in memory with hard caps and
// entry names are only ever displayed as path.Base. A traversal, absolute,
// symlink or nested-archive member is skipped, so no attacker-controlled path
// can reach the filesystem.

type importArchiveMember struct {
	name string
	data []byte
}

func safeZipMemberName(name string) bool {
	if name == "" || strings.ContainsRune(name, 0) {
		return false
	}
	if strings.Contains(name, "\\") {
		return false
	}
	if strings.HasPrefix(name, "/") {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func parseImportArchive(localPath string) (*ParsedImport, error) {
	reader, err := zip.OpenReader(localPath)
	if err != nil {
		return nil, importErrorf("unsupported_archive", "That archive couldn't be read. Choose the ZIP file that was exported.")
	}
	defer func() { _ = reader.Close() }()
	if len(reader.File) > ImportMaxArchiveMembers {
		return nil, importErrorf("too_many_entries", "That archive has more than 512 files. Export a smaller range and try again.")
	}

	members := make([]importArchiveMember, 0, len(reader.File))
	unsafeMembers := 0
	var totalRead int64
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 || !safeZipMemberName(file.Name) {
			unsafeMembers++
			continue
		}
		ext := strings.ToLower(path.Ext(file.Name))
		if ext == ".zip" {
			// Never recurse into a nested archive.
			unsafeMembers++
			continue
		}
		if ext != ".json" && ext != ".csv" && ext != ".m3u" && ext != ".m3u8" {
			continue
		}
		if file.UncompressedSize64 > ImportMaxMemberBytes {
			return nil, importErrorf("file_too_large", "That archive contains a file larger than 32 MiB. Export a smaller range and try again.")
		}
		rc, openErr := file.Open()
		if openErr != nil {
			return nil, importErrorf("unsupported_archive", "That archive couldn't be read. Choose the ZIP file that was exported.")
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, ImportMaxMemberBytes+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, importErrorf("unsupported_archive", "That archive couldn't be read. Choose the ZIP file that was exported.")
		}
		if int64(len(data)) > ImportMaxMemberBytes {
			return nil, importErrorf("file_too_large", "That archive contains a file larger than 32 MiB. Export a smaller range and try again.")
		}
		totalRead += int64(len(data))
		if totalRead > ImportMaxArchiveReadBytes {
			return nil, importErrorf("file_too_large", "That archive is larger than 64 MiB after decompression. Export a smaller range and try again.")
		}
		members = append(members, importArchiveMember{name: file.Name, data: data})
	}
	if len(members) == 0 {
		return nil, importErrorf("unsupported_archive", "That archive doesn't contain a readable Spotify or YouTube Music library export.")
	}
	sort.Slice(members, func(i, j int) bool { return members[i].name < members[j].name })

	out := &ParsedImport{
		Source:       "",
		Format:       "",
		LikedSkipped: map[string]int{},
		Warnings:     []string{},
	}
	if unsafeMembers > 0 {
		out.Warnings = append(out.Warnings, "unsafe_member")
	}
	sources := map[string]struct{}{}
	var takeoutResults []*takeoutCSVResult
	for _, member := range members {
		ext := strings.ToLower(path.Ext(member.name))
		switch ext {
		case ".json":
			parsed, ok, parseErr := parseSpotifyJSON(member.name, member.data)
			if parseErr != nil {
				return nil, parseErr
			}
			if ok {
				mergeParsedImport(out, parsed)
				sources[parsed.Source] = struct{}{}
				continue
			}
			parsed, parseErr = parsePlaylistThroughM57(member.name, member.data, "json", "peerpolis_json")
			if parseErr != nil {
				out.Warnings = append(out.Warnings, "unsupported_member")
				continue
			}
			mergeParsedImport(out, parsed)
			sources[parsed.Source] = struct{}{}
		case ".csv":
			records, csvErr := importCSVRecords(member.data)
			if csvErr != nil {
				return nil, csvErr
			}
			result, recordErr := parseTakeoutRecords(member.name, records)
			if recordErr != nil {
				out.Warnings = append(out.Warnings, "unsupported_member")
				continue
			}
			takeoutResults = append(takeoutResults, result)
			sources["youtube_music"] = struct{}{}
		case ".m3u", ".m3u8":
			parsed, parseErr := parsePlaylistThroughM57(member.name, member.data, "m3u", "m3u")
			if parseErr != nil {
				out.Warnings = append(out.Warnings, "unsupported_member")
				continue
			}
			mergeParsedImport(out, parsed)
			sources["m3u"] = struct{}{}
		}
	}
	if len(takeoutResults) > 0 {
		youtube, mergeErr := mergeTakeoutResults(localPath, takeoutResults)
		if mergeErr != nil {
			return nil, mergeErr
		}
		mergeParsedImport(out, youtube)
	}
	if len(sources) == 0 {
		return nil, importErrorf("unsupported_archive", "That archive doesn't contain a readable Spotify or YouTube Music library export.")
	}
	out.Source = preferredImportSource(sources)
	out.Format = out.Source
	if len(sources) > 1 {
		out.Format = "mixed"
		out.Warnings = append(out.Warnings, "mixed_sources")
	}
	if countImportEntries(out) == 0 && len(out.Playlists) == 0 {
		return nil, importErrorf("empty_export", "That export has no tracks we can read. Nothing was imported.")
	}
	out.Fingerprint = sourceFingerprint(out.Source, out)
	return out, nil
}

func preferredImportSource(sources map[string]struct{}) string {
	for _, candidate := range []string{"spotify", "youtube_music", "peerpolis_json", "m3u"} {
		if _, ok := sources[candidate]; ok {
			return candidate
		}
	}
	return "m3u"
}
