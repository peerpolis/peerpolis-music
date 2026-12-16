package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// Cloud-torrent capability errors are categories; they never contain URLs, tokens,
// headers, magnets, provider response bodies, or file paths.
var (
	ErrDebridCloudUnsupported  = errors.New("debrid provider does not support server-side caching")
	ErrDebridCloudPending      = errors.New("debrid cloud cache job is still running")
	ErrDebridCloudNotFound     = errors.New("debrid cloud torrent was not found on the provider")
	ErrDebridFileUnavailable   = errors.New("the cached job has no file for this track")
	ErrDebridCloudFileUnmapped = errors.New("provider files cannot be mapped to the torrent")
	ErrDebridCloudSizeUnknown  = errors.New("the provider link has no verifiable size")
	// ErrDebridFileOutsideAlbum (UI M58) reports that the file chosen for a
	// discography candidate is outside the album's selective file set, so opening
	// or caching it would touch a different album.
	ErrDebridFileOutsideAlbum = errors.New("debrid file is outside the album's file selection")
	// ErrCloudNoAudioFiles (UI M92.1) reports that a provider file list holds no
	// supported audio file at all.
	ErrCloudNoAudioFiles = errors.New("torrent contains no supported audio files")
	// ErrCloudNoAlbumInDiscography (UI M92.1) reports that a discography torrent
	// has no file matching the requested album, so caching is refused instead of
	// silently caching the whole discography.
	ErrCloudNoAlbumInDiscography = errors.New("discography does not contain matching album tracks")
)

// DebridRejectedError reports a non-retryable provider rejection. Reason is a fixed
// category string ("cloud_duplicate", "invalid_magnet", "no_slots", ...), never a body.
type DebridRejectedError struct{ Reason string }

func (e *DebridRejectedError) Error() string {
	if e == nil || strings.TrimSpace(e.Reason) == "" {
		return "debrid provider rejected the request"
	}
	return "debrid provider rejected the request: " + e.Reason
}

// DebridRateLimitError carries the provider-requested retry delay.
type DebridRateLimitError struct {
	RetryAfter int64 // seconds; 0 when unknown
	Err        error
}

func (e *DebridRateLimitError) Error() string { return ErrDebridRateLimited.Error() }
func (e *DebridRateLimitError) Unwrap() error {
	if e == nil || e.Err == nil {
		return ErrDebridRateLimited
	}
	return e.Err
}

// DebridCloudPendingError is returned when playback targets a job that is still running.
type DebridCloudPendingError struct {
	JobID           string
	Status          string
	ProgressPercent int
}

func (e *DebridCloudPendingError) Error() string {
	if e == nil {
		return ErrDebridCloudPending.Error()
	}
	return fmt.Sprintf("Debrid cloud cache job %s is %s (%d%%)", e.JobID, e.Status, e.ProgressPercent)
}

func (e *DebridCloudPendingError) Is(target error) bool { return target == ErrDebridCloudPending }

// DebridCloudFileUnavailableError reports a track whose file is not part of the
// ready job's selected file set.
type DebridCloudFileUnavailableError struct {
	JobID string
	Title string
}

func (e *DebridCloudFileUnavailableError) Error() string {
	if e == nil {
		return ErrDebridFileUnavailable.Error()
	}
	return fmt.Sprintf("Debrid cache job %s has no file for %q", e.JobID, e.Title)
}

func (e *DebridCloudFileUnavailableError) Is(target error) bool {
	return target == ErrDebridFileUnavailable
}

// DebridCloudPhase is the neutral provider phase.
type DebridCloudPhase string

const (
	CloudPhaseQueued      DebridCloudPhase = "queued"
	CloudPhaseDownloading DebridCloudPhase = "downloading"
	CloudPhaseReady       DebridCloudPhase = "ready"
	CloudPhaseError       DebridCloudPhase = "error"
)

// CloudTorrentStatus is the neutral provider status. TorrentID is an opaque provider id.
type CloudTorrentStatus struct {
	ProviderID      string
	TorrentID       string
	InfoHash        string
	Name            string
	Phase           DebridCloudPhase
	ProgressPercent int
	Seeders         int
	SpeedBps        uint64
	Files           []DebridFileEntry
	// ProviderFiles is the provider's complete server-side file list, populated
	// even before any file selection has been made (UI M92.1).
	ProviderFiles  []DebridFileEntry
	NeedsSelection bool
	ErrorCode      string
}

// CloudSubmitRequest submits a magnet with a pre-selected audio file list.
type CloudSubmitRequest struct {
	ProviderID  string
	InfoHashV1  string
	InfoHashV2  string
	MagnetURI   string
	AudioFiles  []DebridFileEntry
	SelectAudio bool
}

// CloudTorrentRef identifies a provider torrent and the selected audio files.
type CloudTorrentRef struct {
	ProviderID string
	TorrentID  string
	InfoHash   string
	AudioFiles []DebridFileEntry
}

// CloudFileLinkRequest asks for direct links for exact files.
type CloudFileLinkRequest struct {
	Ref   CloudTorrentRef
	Files []DebridFileEntry
}

// CloudFileLink is a secret direct URL plus headers. Memory only.
type CloudFileLink struct {
	FileIndex int32
	Path      string
	SizeBytes uint64
	URL       string
	Headers   map[string]string
	MimeType  string
}

// DebridCloudJobs is the narrow cloud-job lookup used by DebridService.
type DebridCloudJobs interface {
	FindByProviderHash(ctx context.Context, providerID, infoHash string) (library.DebridCloudJob, bool, error)
	FindActiveByHash(ctx context.Context, infoHash string) (library.DebridCloudJob, bool, error)
}

// DebridCloudProvider is the optional capability satisfied by the four adapters.
type DebridCloudProvider interface {
	SupportsCloudCache() bool
	SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error)
	GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error)
	ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error)
	DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error
	ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error)
}

// DebridCloudFileSelector is the optional capability for providers that require an
// explicit file selection after the magnet has been added (UI M92.1). Real-Debrid
// implements it; the manager uses it when resolving a deferred file list.
type DebridCloudFileSelector interface {
	SelectCloudTorrentFiles(ctx context.Context, ref CloudTorrentRef, files []DebridFileEntry) error
}

// DebridCloudProviderFor returns the cloud capability when implemented.
func DebridCloudProviderFor(p DebridProvider) (DebridCloudProvider, bool) {
	if p == nil {
		return nil, false
	}
	cp, ok := p.(DebridCloudProvider)
	if !ok || !cp.SupportsCloudCache() {
		return nil, false
	}
	return cp, true
}

// DebridCloudUnsupportedReason explains why a provider cannot cache. It never
// includes credentials or the base URL path/query.
func DebridCloudUnsupportedReason(p DebridProvider) string {
	if p == nil {
		return "No Debrid provider is configured."
	}
	if cp, ok := p.(DebridCloudProvider); ok && cp.SupportsCloudCache() {
		return ""
	}
	return "Cloud caching is not available for this provider."
}

// DebridAudioExtensions is the single audio-extension source shared with TrackMatcher.
// The map value is the display codec.
var DebridAudioExtensions = map[string]string{
	".flac": "FLAC",
	".opus": "OPUS",
	".ogg":  "OGG",
	".mp3":  "MP3",
	".m4a":  "M4A",
	".aac":  "AAC",
	".alac": "ALAC",
	".wav":  "WAV",
	".aiff": "AIFF",
	".aif":  "AIFF",
}

// IsDebridAudioPath reports whether a torrent path has a supported audio extension.
func IsDebridAudioPath(p string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))))
	_, ok := DebridAudioExtensions[ext]
	return ok
}

// cloudAudioFiles filters a torrent file list down to audio files, capped.
func cloudAudioFiles(files []DebridFileEntry, max int) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for _, f := range files {
		if !IsDebridAudioPath(f.Path) {
			continue
		}
		out = append(out, f)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

// matchProviderFile finds the provider entry for a requested torrent file,
// returning its position in the provider list (UI M92.1 three-tier matching):
//  1. exact normalized relative path + size match,
//  2. exact normalized basename + size match,
//  3. canonical 0-based index fallback with a matching audio extension.
//
// The path tier eliminates multi-disc collisions (CD1/01.flac vs CD2/01.flac) and
// the index tier survives provider-side path sanitization.
func matchProviderFile(requested DebridFileEntry, files []DebridFileEntry) (int, bool) {
	sizeCompatible := func(a, b uint64) bool { return a == 0 || b == 0 || a == b }

	wantRel := normalizedRelPath(requested.Path)
	if wantRel != "" {
		for i, f := range files {
			if normalizedRelPath(f.Path) != wantRel {
				continue
			}
			if !sizeCompatible(requested.SizeBytes, f.SizeBytes) {
				continue
			}
			return i, true
		}
	}
	wantBase := normalizedBasename(requested.Path)
	if wantBase != "" {
		fallback := -1
		for i, f := range files {
			if normalizedBasename(f.Path) != wantBase {
				continue
			}
			if !sizeCompatible(requested.SizeBytes, f.SizeBytes) {
				continue
			}
			if requested.Index >= 0 && f.Index == requested.Index {
				return i, true
			}
			if fallback < 0 {
				fallback = i
			}
		}
		if fallback >= 0 {
			return fallback, true
		}
	}
	if requested.Index >= 0 && int(requested.Index) < len(files) {
		f := files[requested.Index]
		if IsDebridAudioPath(f.Path) && IsDebridAudioPath(requested.Path) && sizeCompatible(requested.SizeBytes, f.SizeBytes) {
			return int(requested.Index), true
		}
	}
	return -1, false
}

func normalizedBasename(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return strings.ToLower(strings.ReplaceAll(p, " ", ""))
}

// normalizedRelPath lowercases a relative path, converts separators to '/',
// strips a leading slash, drops "." segments and collapses spaces inside segments.
func normalizedRelPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		seg = strings.Join(strings.Fields(seg), " ")
		seg = strings.ToLower(strings.TrimSpace(seg))
		if seg == "" || seg == "." {
			continue
		}
		out = append(out, seg)
	}
	return strings.Join(out, "/")
}

// ResolveAlbumCloudFiles selects the provider audio files that belong to one
// album within a torrent file list (UI M92.1). It is shared by the local cache
// fast path, local inspection and provider-side file-list resolution.
//
// Single-album releases select every audio file of the release (maximizing
// instant-cache hit rate and tolerating quirky filenames). Multi-album
// discographies only ever select the target album's files; when the album is
// absent ErrCloudNoAlbumInDiscography is returned so the caller never blindly
// caches a whole discography (UI M58 invariant).
func ResolveAlbumCloudFiles(
	files []DebridFileEntry,
	torrentName, releaseTitle, artistName, albumTitle string,
	tracks []library.DebridCloudTrack,
) ([]DebridFileEntry, error) {
	audio := cloudAudioFiles(files, 15000)
	if len(audio) == 0 {
		return nil, ErrCloudNoAudioFiles
	}
	protoFiles := make([]*pbv1.ExternalTorrentFile, 0, len(files))
	for i, f := range files {
		idx := f.Index
		if idx < 0 {
			idx = int32(i)
		}
		protoFiles = append(protoFiles, &pbv1.ExternalTorrentFile{
			FileIndex: idx, Path: f.Path, SizeBytes: f.SizeBytes,
		})
	}
	artist := strings.TrimSpace(artistName)
	album := strings.TrimSpace(albumTitle)
	metaTracks := make([]metadata.TrackMeta, 0, len(tracks))
	for _, t := range tracks {
		if artist == "" {
			artist = strings.TrimSpace(t.ArtistName)
		}
		if album == "" {
			album = strings.TrimSpace(t.AlbumTitle)
		}
		metaTracks = append(metaTracks, metadata.TrackMeta{
			RecordingMBID: t.RecordingMBID, Title: t.Title, ArtistName: t.ArtistName,
			AlbumTitle: t.AlbumTitle, TrackNumber: t.TrackNumber, DiscNumber: t.DiscNumber,
			DurationMS: t.DurationMS,
		})
	}
	var outcome AlbumMatchOutcome
	if len(metaTracks) > 0 {
		outcome = MatchAlbumTracksWithTorrentName(protoFiles, artist, album, releaseTitle, torrentName, metaTracks, "")
	}
	singleCap := len(tracks) + 5
	if singleCap < 30 {
		singleCap = 30
	}
	if !outcome.IsDiscography && len(audio) <= singleCap {
		return audio, nil
	}
	if len(outcome.Matches) > 0 {
		allowed := make(map[int32]bool, len(outcome.AllowedFileIndices))
		if len(outcome.AllowedFileIndices) > 0 {
			for _, idx := range outcome.AllowedFileIndices {
				allowed[idx] = true
			}
		} else {
			for _, m := range outcome.Matches {
				allowed[m.FileIndex] = true
			}
		}
		filtered := make([]DebridFileEntry, 0, len(allowed))
		for _, f := range audio {
			if allowed[f.Index] {
				filtered = append(filtered, f)
			}
		}
		if len(filtered) > 0 {
			return filtered, nil
		}
	}
	return nil, ErrCloudNoAlbumInDiscography
}

// validateCloudLinkURL enforces the same https policy as the resolver handoff.
func validateCloudLinkURL(raw string) error {
	return validateDebridLinkURL(raw)
}

// cloudStatusPhase maps common provider status strings to the neutral phase.
func cloudStatusPhase(raw string) DebridCloudPhase {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ready", "downloaded", "cached", "completed", "finished", "uploading":
		return CloudPhaseReady
	case "downloading", "processing", "meta_dl", "metadl", "checking", "verifying", "compressing":
		return CloudPhaseDownloading
	case "error", "dead", "virus", "failed":
		return CloudPhaseError
	default:
		return CloudPhaseQueued
	}
}

func clampCloudPercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// escapePathSegment escapes an opaque provider id for a URL path.
func escapePathSegment(raw string) string { return url.PathEscape(strings.TrimSpace(raw)) }
