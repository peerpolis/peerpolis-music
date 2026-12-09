package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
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
	NeedsSelection  bool
	ErrorCode       string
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

// matchProviderFile finds the provider entry for a requested torrent index by
// normalized path + exact size, returning its position in the provider list.
func matchProviderFile(requested DebridFileEntry, files []DebridFileEntry) (int, bool) {
	wantBase := normalizedBasename(requested.Path)
	for i, f := range files {
		if normalizedBasename(f.Path) != wantBase {
			continue
		}
		if requested.SizeBytes > 0 && f.SizeBytes > 0 && requested.SizeBytes != f.SizeBytes {
			continue
		}
		return i, true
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
