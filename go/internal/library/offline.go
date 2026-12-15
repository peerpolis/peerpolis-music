package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	OfflineScopeTrack    = "track"
	OfflineScopeAlbum    = "album"
	OfflineScopePlaylist = "playlist"
	OfflineScopeLiked    = "liked"

	OfflineStatusPending     = "pending"
	OfflineStatusDownloading = "downloading"
	OfflineStatusPinned      = "pinned"
	OfflineStatusError       = "error"
)

// OfflinePin represents a track explicitly pinned for offline playback outside stream_cache TTL.
type OfflinePin struct {
	PinID         string `json:"pin_id"`
	ScopeType     string `json:"scope_type"`
	ScopeID       string `json:"scope_id"`
	TrackKey      string `json:"track_key"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	Album         string `json:"album,omitempty"`
	GroupID       string `json:"group_id,omitempty"`
	PiecesRoot    string `json:"pieces_root,omitempty"`
	// LocalPath and RootPath are process-internal: they locate the file on this
	// machine and must never reach QML, logs or diagnostics (UI M75).
	LocalPath string `json:"-"`
	RootPath  string `json:"-"`
	SizeBytes int64  `json:"size_bytes"`
	Status    string `json:"status"`
	LastError string `json:"last_error,omitempty"`
	PinnedAt  int64  `json:"pinned_at"`
	// PinKind is the truthful reason the content is retained: deliberate,
	// auto_cache, or prefetch. Empty is normalized to deliberate.
	PinKind string `json:"pin_kind"`
	// DaemonPinID is the unified-library pin id, when this row references a
	// canonical daemon library file instead of a client-side copy.
	DaemonPinID string `json:"daemon_pin_id,omitempty"`
	// ContentID is the daemon's "sha256:<hex>" identity for that canonical file.
	ContentID string `json:"content_id,omitempty"`
	// RelPath is the canonical path relative to the daemon library root.
	RelPath string `json:"-"`
	// LibraryState is the last observed daemon state: present, missing, or empty
	// for legacy client-side copies.
	LibraryState string `json:"library_state,omitempty"`
	// LibraryVerifiedAt is when LibraryState was last observed (unix seconds).
	LibraryVerifiedAt int64 `json:"library_verified_at,omitempty"`
	// UI Milestone 89: sanitized original download source provenance and probed
	// audio quality. These fields are display-only; OriginInfoHash is never
	// serialized to JSON/QML/analytics/logs.
	OriginProviderKind   string `json:"origin_provider_kind,omitempty"`
	OriginProviderName   string `json:"origin_provider_name,omitempty"`
	OriginDelivery       string `json:"origin_delivery,omitempty"`
	OriginDebridProvider string `json:"origin_debrid_provider,omitempty"`
	OriginSourceLabel    string `json:"origin_source_label,omitempty"`
	OriginReleaseTitle   string `json:"origin_release_title,omitempty"`
	OriginGroupName      string `json:"origin_group_name,omitempty"`
	OriginInfoHash       string `json:"-"`
	Codec                string `json:"codec,omitempty"`
	BitrateKbps          int    `json:"bitrate_kbps,omitempty"`
	SampleRateHz         int    `json:"sample_rate_hz,omitempty"`
	BitDepth             int    `json:"bit_depth,omitempty"`
	Channels             int    `json:"channels,omitempty"`
}

// Pin kinds mirrored from Core M19's library pins.
const (
	PinKindDeliberate = "deliberate"
	PinKindAutoCache  = "auto_cache"
	PinKindPrefetch   = "prefetch"
)

// NormalizePinKind maps raw input to a supported pin kind, defaulting to deliberate.
func NormalizePinKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PinKindAutoCache:
		return PinKindAutoCache
	case PinKindPrefetch:
		return PinKindPrefetch
	default:
		return PinKindDeliberate
	}
}

// OfflineScopeSummary reports aggregate pin counts for a single scope (album/playlist/liked/track).
type OfflineScopeSummary struct {
	ScopeType        string `json:"scope_type"`
	ScopeID          string `json:"scope_id"`
	TotalCount       int    `json:"total_count"`
	PinnedCount      int    `json:"pinned_count"`
	DownloadingCount int    `json:"downloading_count"`
	ErrorCount       int    `json:"error_count"`
	TotalBytes       int64  `json:"total_bytes"`
	IsPinned         bool   `json:"is_pinned"`
}

// OfflineStats summarizes all offline pins and physical disk usage inside OfflineDir.
type OfflineStats struct {
	TotalPins        int   `json:"total_pins"`
	PinnedCount      int   `json:"pinned_count"`
	DownloadingCount int   `json:"downloading_count"`
	PendingCount     int   `json:"pending_count"`
	ErrorCount       int   `json:"error_count"`
	UniqueFiles      int   `json:"unique_files"`
	TotalBytes       int64 `json:"total_bytes"`
}

// OfflineTrackProgress is one track's state inside an OfflineProgressEvent snapshot.
type OfflineTrackProgress struct {
	Index         int    `json:"index"`
	TrackKey      string `json:"track_key"`
	Title         string `json:"title"`
	Phase         string `json:"phase"`
	Status        string `json:"status"`
	Percent       int    `json:"percent"`
	BytesDone     int64  `json:"bytes_done"`
	TotalBytes    int64  `json:"total_bytes"`
	ErrorCode     string `json:"error_code,omitempty"`
	ErrorText     string `json:"error_text,omitempty"`
	TrackProgress string `json:"track_progress_text,omitempty"`
	SourceTier    int    `json:"source_tier,omitempty"`
	SourceLabel   string `json:"source_label,omitempty"`
}

// OfflineProgressEvent is emitted non-blockingly as "offline.progress" during pinning.
// It carries a compact snapshot of the whole scope plus the current track fields.
type OfflineProgressEvent struct {
	ScopeKey          string                 `json:"scope_key"`
	ScopeType         string                 `json:"scope_type"`
	ScopeID           string                 `json:"scope_id"`
	ScopeState        string                 `json:"scope_state"`
	Phase             string                 `json:"phase"`
	PinID             string                 `json:"pin_id"`
	TrackKey          string                 `json:"track_key"`
	Title             string                 `json:"title"`
	Status            string                 `json:"status"`
	Percent           int                    `json:"percent"`
	TrackPercent      int                    `json:"track_percent"`
	ProgressText      string                 `json:"progress_text,omitempty"`
	TrackProgressText string                 `json:"track_progress_text,omitempty"`
	BytesDone         int64                  `json:"bytes_done"`
	TotalBytes        int64                  `json:"total_bytes,omitempty"`
	CompletedTracks   int                    `json:"completed_tracks"`
	FailedTracks      int                    `json:"failed_tracks"`
	CanceledTracks    int                    `json:"canceled_tracks"`
	TotalTracks       int                    `json:"total_tracks"`
	SpeedText         string                 `json:"speed_text,omitempty"`
	Tracks            []OfflineTrackProgress `json:"tracks,omitempty"`
	ErrorCode         string                 `json:"error_code,omitempty"`
	ErrorText         string                 `json:"error_text,omitempty"`
	Error             string                 `json:"error,omitempty"` // legacy; app replaces with ErrorText
	UpdatedAtMS       int64                  `json:"updated_at_ms,omitempty"`
}

// OfflineTrackSpec describes a track to be pinned offline.
type OfflineTrackSpec struct {
	TrackKey      string `json:"track_key,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

// OfflineSourceOpener lazily opens a specific source for one track at download
// time. Album-source pins use it to avoid opening every transfer up front.
type OfflineSourceOpener func(ctx context.Context, spec OfflineTrackSpec) (*OfflineResolvedSource, error)

// OfflinePinItem binds a track spec to an optional pre-resolved source or a lazy opener.
type OfflinePinItem struct {
	Spec     OfflineTrackSpec
	Source   *OfflineResolvedSource
	Opener   OfflineSourceOpener
	SkipCode string
}

// OfflinePinOptions carries album-level progress metadata.
type OfflinePinOptions struct {
	ExpectedTotalTracks int
	CompletedBaseline   int
	UnmatchedTracks     int
	SkipTracks          map[string]string
	// PreservedTracks carries previously recorded per-track states for the same
	// scope when retrying a failed subset (UI M46).
	PreservedTracks []OfflineTrackProgress
	// PinKind is deliberate, auto_cache, or prefetch. Empty means deliberate.
	PinKind string
}

var (
	ErrOfflineAlreadyRunning = errors.New("offline pin already running for scope")
	ErrOfflineBusy           = errors.New("too many offline pin jobs")
	ErrOfflineUnpinBusy      = errors.New("offline scope is downloading")
	ErrOfflineNoSource       = errors.New("offline source unavailable")
	ErrOfflineUnsafeURL      = errors.New("offline source URL is not local")
	ErrOfflineTier4Disabled  = errors.New("external offline source unavailable")
	ErrOfflineDebridFailed   = errors.New("debrid offline source unavailable")
	ErrOfflineCanceled       = errors.New("offline download canceled")
	// UI M88: download integrity gates. A short/truncated transfer is rejected
	// before it can be renamed into place, and a payload that is not a known
	// non-empty audio container is rejected before it becomes a local pin.
	ErrOfflineIncompleteDownload = errors.New("offline download incomplete")
	ErrOfflineCorruptAudio       = errors.New("offline audio file is corrupt")
)

// OfflineResolvedSource is the Tier 1-3 source returned by OfflineSourceResolver.
type OfflineResolvedSource struct {
	Tier          int
	GroupID       string
	InfoHashV2Hex string
	PiecesRoot    string
	StreamURL     string
	FileName      string
	SizeBytes     uint64
	// TransferID is the deterministic daemon transfer opened for this source
	// (external:<hash>:<index> or debrid:<hash>:<index>). Empty for group/file sources.
	TransferID string
	// FileIndex is the torrent file index when the opener knows it; -1 means
	// unknown. It lets a library pin request the daemon download by
	// info_hash+file_index instead of only resolving an existing pieces_root.
	FileIndex int
	// ContentID/MimeType/Codec are optional additive identity/quality metadata
	// carried by the opened source for live active-download telemetry (UI M88).
	ContentID string
	MimeType  string
	Codec     string
	// UI Milestone 89: original download source provenance and probed quality
	// carried from the opened candidate into offline_pins.
	InfoHash           string
	ProviderKind       string
	ProviderName       string
	Delivery           string
	DebridProviderName string
	GroupName          string
	SourceLabel        string
	ReleaseTitle       string
	BitrateKbps        int
	SampleRateHz       int
	BitDepth           int
	Channels           int
	QualityProbed      bool
	// YouTube Music metadata (UI M38): when non-empty, PinOfflineTrack pins via
	// Core M20.3 StartYouTubeDownload rather than BitTorrent pieces_root/info_hash.
	YouTubeVideoID string
	YouTubeAlbumID string
}

// OfflineTrackUpdate is one low-level lifecycle/progress observation emitted by
// OfflinePinManager for a track inside an active offline job (UI M88). The app
// layer's ActiveDownloadRegistry consumes it so playback can attach to the exact
// in-flight source and relative slowness can be measured deterministically.
type OfflineTrackUpdate struct {
	ScopeType     string
	ScopeID       string
	ScopeKey      string
	TrackKey      string
	RecordingMBID string
	Title         string
	ArtistName    string
	AlbumTitle    string
	State         string // pending | opening | downloading | pinned | error | canceled
	Source        *OfflineResolvedSource
	BytesDone     int64
	TotalBytes    int64
	LocalPath     string
	ErrorCode     string
}

// OfflineSourceResolver abstracts Tier 1-3 stream resolution to avoid circular imports with resolvers/.
type OfflineSourceResolver interface {
	ResolveOfflineSource(ctx context.Context, track OfflineTrackSpec) (*OfflineResolvedSource, error)
}

// OfflineDaemonDownloader is the narrow peerpolisd RPC surface used when only group/infohash are available.
type OfflineDaemonDownloader interface {
	IsConnected() bool
	DownloadContent(ctx context.Context, req *pbv1.DownloadContentRequest) (*pbv1.DownloadContentResponse, error)
}

// PinResult summarizes a batch offline pinning request.
type PinResult struct {
	ScopeType      string                 `json:"scope_type"`
	ScopeID        string                 `json:"scope_id"`
	ScopeKey       string                 `json:"scope_key"`
	PinnedCount    int                    `json:"pinned_count"`
	ErrorCount     int                    `json:"error_count"`
	Canceled       bool                   `json:"canceled"`
	Paused         bool                   `json:"paused,omitempty"`
	AlreadyRunning bool                   `json:"already_running"`
	TotalBytes     int64                  `json:"total_bytes"`
	Pins           []OfflinePin           `json:"pins"`
	Tracks         []OfflineTrackProgress `json:"tracks,omitempty"`
	Unmatched      []OfflineTrackSpec     `json:"unmatched,omitempty"`
	UnmatchedCount int                    `json:"unmatched_count,omitempty"`
	Stats          OfflineStats           `json:"stats"`
	Message        string                 `json:"message,omitempty"`
}

// UnpinResult summarizes an offline unpin operation.
type UnpinResult struct {
	RemovedPins    int          `json:"removed_pins"`
	RemovedFiles   int          `json:"removed_files"`
	ReclaimedBytes int64        `json:"reclaimed_bytes"`
	Stats          OfflineStats `json:"stats"`
}

// OfflinePinStore manages pure-Go SQLite persistence for offline_pins.
type OfflinePinStore struct {
	db  *DB
	now func() time.Time
}

// NewOfflinePinStore creates an OfflinePinStore backed by db.
func NewOfflinePinStore(db *DB) *OfflinePinStore {
	return &OfflinePinStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *OfflinePinStore) WithClock(fn func() time.Time) *OfflinePinStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

func normalizeOfflineScopeType(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OfflineScopeTrack:
		return OfflineScopeTrack, nil
	case OfflineScopeAlbum:
		return OfflineScopeAlbum, nil
	case OfflineScopePlaylist:
		return OfflineScopePlaylist, nil
	case OfflineScopeLiked:
		return OfflineScopeLiked, nil
	default:
		return "", fmt.Errorf("unsupported offline scope_type %q", raw)
	}
}

func normalizeOfflineStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OfflineStatusDownloading, OfflineStatusPinned, OfflineStatusError:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return OfflineStatusPending
	}
}

// UpsertPin inserts or updates an offline pin keyed by (scope_type, scope_id, track_key).
func (s *OfflinePinStore) UpsertPin(ctx context.Context, pin OfflinePin) (OfflinePin, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return OfflinePin{}, errors.New("offline pin store is not initialized")
	}

	scopeType, err := normalizeOfflineScopeType(pin.ScopeType)
	if err != nil {
		return OfflinePin{}, err
	}
	pin.ScopeType = scopeType
	pin.ScopeID = strings.TrimSpace(pin.ScopeID)
	pin.RecordingMBID = strings.TrimSpace(pin.RecordingMBID)
	pin.Title = strings.TrimSpace(pin.Title)
	pin.Artist = strings.TrimSpace(pin.Artist)
	pin.Album = strings.TrimSpace(pin.Album)
	pin.GroupID = strings.TrimSpace(pin.GroupID)
	pin.PiecesRoot = strings.TrimSpace(pin.PiecesRoot)
	pin.LocalPath = strings.TrimSpace(pin.LocalPath)
	if root := strings.TrimSpace(pin.RootPath); root != "" {
		pin.RootPath = filepath.Clean(root)
	} else {
		pin.RootPath = ""
	}
	pin.LastError = strings.TrimSpace(pin.LastError)
	pin.Status = normalizeOfflineStatus(pin.Status)
	pin.PinKind = NormalizePinKind(pin.PinKind)
	pin.DaemonPinID = strings.TrimSpace(pin.DaemonPinID)
	pin.ContentID = strings.TrimSpace(pin.ContentID)
	pin.RelPath = strings.TrimSpace(pin.RelPath)
	pin.LibraryState = strings.TrimSpace(pin.LibraryState)
	normalizePinProvenanceFields(&pin)
	pin.TrackKey = strings.TrimSpace(pin.TrackKey)
	if pin.TrackKey == "" {
		pin.TrackKey = CanonicalTrackKey(pin.RecordingMBID, pin.Artist, pin.Title)
	}
	if pin.TrackKey == "track:|" {
		return OfflinePin{}, errors.New("offline pin requires track_key, recording_mbid, or title")
	}
	if pin.ScopeID == "" {
		if scopeType == OfflineScopeLiked {
			pin.ScopeID = OfflineScopeLiked
		} else if scopeType == OfflineScopeTrack {
			pin.ScopeID = pin.TrackKey
		}
	}
	if pin.PinnedAt <= 0 && pin.Status == OfflineStatusPinned {
		pin.PinnedAt = s.now().UTC().Unix()
	}

	var existingID string
	err = s.db.SQL().QueryRowContext(ctx,
		`SELECT pin_id FROM offline_pins WHERE scope_type = ? AND scope_id = ? AND track_key = ? LIMIT 1`,
		pin.ScopeType, pin.ScopeID, pin.TrackKey,
	).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return OfflinePin{}, fmt.Errorf("check existing offline pin: %w", err)
	}
	if existingID != "" {
		pin.PinID = existingID
	} else if strings.TrimSpace(pin.PinID) == "" {
		pin.PinID = newUUID()
	}

	_, err = s.db.SQL().ExecContext(ctx,
		`INSERT INTO offline_pins (
			pin_id, scope_type, scope_id, track_key, recording_mbid,
			title, artist, album, group_id, pieces_root,
			local_path, root_path, size_bytes, status, last_error, pinned_at,
			pin_kind, daemon_pin_id, content_id, rel_path, library_state,
			origin_provider_kind, origin_provider_name, origin_delivery,
			origin_debrid_provider, origin_source_label, origin_release_title,
			origin_group_name, origin_info_hash, codec, bitrate_kbps,
			sample_rate_hz, bit_depth, channels
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope_type, scope_id, track_key) DO UPDATE SET
			recording_mbid = CASE WHEN excluded.recording_mbid != '' THEN excluded.recording_mbid ELSE offline_pins.recording_mbid END,
			title          = CASE WHEN excluded.title != '' THEN excluded.title ELSE offline_pins.title END,
			artist         = CASE WHEN excluded.artist != '' THEN excluded.artist ELSE offline_pins.artist END,
			album          = CASE WHEN excluded.album != '' THEN excluded.album ELSE offline_pins.album END,
			group_id       = CASE WHEN excluded.group_id != '' THEN excluded.group_id ELSE offline_pins.group_id END,
			pieces_root    = CASE WHEN excluded.pieces_root != '' THEN excluded.pieces_root ELSE offline_pins.pieces_root END,
			local_path     = CASE WHEN excluded.local_path != '' THEN excluded.local_path ELSE offline_pins.local_path END,
			root_path      = CASE WHEN excluded.root_path != '' THEN excluded.root_path ELSE offline_pins.root_path END,
			size_bytes     = CASE WHEN excluded.size_bytes > 0 THEN excluded.size_bytes ELSE offline_pins.size_bytes END,
			status         = excluded.status,
			last_error     = excluded.last_error,
			pinned_at      = CASE WHEN excluded.pinned_at > 0 THEN excluded.pinned_at ELSE offline_pins.pinned_at END,
			pin_kind       = excluded.pin_kind,
			daemon_pin_id  = CASE WHEN excluded.daemon_pin_id != '' THEN excluded.daemon_pin_id ELSE offline_pins.daemon_pin_id END,
			content_id     = CASE WHEN excluded.content_id != '' THEN excluded.content_id ELSE offline_pins.content_id END,
			rel_path       = CASE WHEN excluded.rel_path != '' THEN excluded.rel_path ELSE offline_pins.rel_path END,
			library_state  = CASE WHEN excluded.library_state != '' THEN excluded.library_state ELSE offline_pins.library_state END,
			library_verified_at = CASE WHEN excluded.library_state != '' THEN strftime('%s','now') ELSE offline_pins.library_verified_at END,
			origin_provider_kind = CASE
				WHEN excluded.origin_provider_kind != '' AND (offline_pins.origin_provider_kind = '' OR offline_pins.origin_provider_kind IN ('offline_pin','daemon_library'))
				THEN excluded.origin_provider_kind ELSE offline_pins.origin_provider_kind END,
			origin_provider_name = CASE
				WHEN excluded.origin_provider_name != '' AND (offline_pins.origin_provider_name = ''
					OR LOWER(offline_pins.origin_provider_name) IN ('offline pin','offline pinned','offline library','daemon library','local library','local','external','private group','public group'))
				THEN excluded.origin_provider_name ELSE offline_pins.origin_provider_name END,
			origin_delivery = CASE WHEN excluded.origin_delivery != '' AND (offline_pins.origin_delivery = '' OR LOWER(offline_pins.origin_delivery) = 'direct') THEN excluded.origin_delivery ELSE offline_pins.origin_delivery END,
			origin_debrid_provider = CASE WHEN excluded.origin_debrid_provider != '' AND offline_pins.origin_debrid_provider = '' THEN excluded.origin_debrid_provider ELSE offline_pins.origin_debrid_provider END,
			origin_source_label = CASE
				WHEN excluded.origin_source_label != '' AND (offline_pins.origin_source_label = ''
					OR LOWER(offline_pins.origin_source_label) IN ('offline pin','offline pinned','offline library','daemon library','local library','local','external','private group','public group'))
				THEN excluded.origin_source_label ELSE offline_pins.origin_source_label END,
			origin_release_title = CASE WHEN excluded.origin_release_title != '' AND offline_pins.origin_release_title = '' THEN excluded.origin_release_title ELSE offline_pins.origin_release_title END,
			origin_group_name = CASE WHEN excluded.origin_group_name != '' AND offline_pins.origin_group_name = '' THEN excluded.origin_group_name ELSE offline_pins.origin_group_name END,
			origin_info_hash = CASE WHEN excluded.origin_info_hash != '' AND offline_pins.origin_info_hash = '' THEN excluded.origin_info_hash ELSE offline_pins.origin_info_hash END,
			codec = CASE WHEN excluded.codec != '' THEN excluded.codec ELSE offline_pins.codec END,
			bitrate_kbps = CASE WHEN excluded.bitrate_kbps > 0 THEN excluded.bitrate_kbps ELSE offline_pins.bitrate_kbps END,
			sample_rate_hz = CASE WHEN excluded.sample_rate_hz > 0 THEN excluded.sample_rate_hz ELSE offline_pins.sample_rate_hz END,
			bit_depth = CASE WHEN excluded.bit_depth > 0 THEN excluded.bit_depth ELSE offline_pins.bit_depth END,
			channels = CASE WHEN excluded.channels > 0 THEN excluded.channels ELSE offline_pins.channels END`,
		pin.PinID, pin.ScopeType, pin.ScopeID, pin.TrackKey, pin.RecordingMBID,
		pin.Title, pin.Artist, pin.Album, pin.GroupID, pin.PiecesRoot,
		pin.LocalPath, pin.RootPath, pin.SizeBytes, pin.Status, pin.LastError, pin.PinnedAt,
		pin.PinKind, pin.DaemonPinID, pin.ContentID, pin.RelPath, pin.LibraryState,
		pin.OriginProviderKind, pin.OriginProviderName, pin.OriginDelivery,
		pin.OriginDebridProvider, pin.OriginSourceLabel, pin.OriginReleaseTitle,
		pin.OriginGroupName, pin.OriginInfoHash, pin.Codec, pin.BitrateKbps,
		pin.SampleRateHz, pin.BitDepth, pin.Channels,
	)
	if err != nil {
		return OfflinePin{}, fmt.Errorf("upsert offline pin: %w", err)
	}
	return pin, nil
}

// UpdatePinState updates status, local path, size, source metadata, and error for an existing pin_id.
func (s *OfflinePinStore) UpdatePinState(
	ctx context.Context,
	pinID, status, localPath, rootPath string,
	sizeBytes int64,
	groupID, piecesRoot, lastErr string,
) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("offline pin store is not initialized")
	}
	normStatus := normalizeOfflineStatus(status)
	root := strings.TrimSpace(rootPath)
	if root != "" {
		root = filepath.Clean(root)
	}
	var pinnedAt int64
	if normStatus == OfflineStatusPinned {
		pinnedAt = s.now().UTC().Unix()
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE offline_pins
		 SET status = ?,
		     local_path = CASE WHEN ? != '' THEN ? ELSE local_path END,
		     root_path  = CASE WHEN ? != '' THEN ? ELSE root_path END,
		     size_bytes = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
		     group_id = CASE WHEN ? != '' THEN ? ELSE group_id END,
		     pieces_root = CASE WHEN ? != '' THEN ? ELSE pieces_root END,
		     last_error = ?,
		     pinned_at = CASE WHEN ? > 0 THEN ? ELSE pinned_at END
		 WHERE pin_id = ?`,
		normStatus,
		localPath, localPath,
		root, root,
		sizeBytes, sizeBytes,
		groupID, groupID,
		piecesRoot, piecesRoot,
		strings.TrimSpace(lastErr),
		pinnedAt, pinnedAt,
		strings.TrimSpace(pinID),
	)
	if err != nil {
		return fmt.Errorf("update offline pin %q: %w", pinID, err)
	}
	return nil
}

// ListPins returns offline pins filtered by optional scope_type, scope_id, and status.
func (s *OfflinePinStore) ListPins(ctx context.Context, scopeType, scopeID, status string) ([]OfflinePin, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("offline pin store is not initialized")
	}

	var (
		clauses []string
		args    []any
	)
	if st := strings.ToLower(strings.TrimSpace(scopeType)); st != "" {
		clauses = append(clauses, "scope_type = ?")
		args = append(args, st)
	}
	if sid := strings.TrimSpace(scopeID); sid != "" {
		clauses = append(clauses, "scope_id = ?")
		args = append(args, sid)
	}
	if st := strings.ToLower(strings.TrimSpace(status)); st != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, st)
	}

	query := `SELECT pin_id, scope_type, scope_id, track_key, recording_mbid,
	                 title, artist, album, group_id, pieces_root,
	                 local_path, root_path, size_bytes, status, last_error, pinned_at,
	                 pin_kind, daemon_pin_id, content_id, rel_path, library_state,
	                 library_verified_at,
	                 origin_provider_kind, origin_provider_name, origin_delivery,
	                 origin_debrid_provider, origin_source_label, origin_release_title,
	                 origin_group_name, origin_info_hash, codec, bitrate_kbps,
	                 sample_rate_hz, bit_depth, channels
	          FROM offline_pins`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY pinned_at DESC, rowid DESC"

	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list offline pins: %w", err)
	}
	defer rows.Close()

	out := make([]OfflinePin, 0)
	for rows.Next() {
		var p OfflinePin
		if err := rows.Scan(
			&p.PinID, &p.ScopeType, &p.ScopeID, &p.TrackKey, &p.RecordingMBID,
			&p.Title, &p.Artist, &p.Album, &p.GroupID, &p.PiecesRoot,
			&p.LocalPath, &p.RootPath, &p.SizeBytes, &p.Status, &p.LastError, &p.PinnedAt,
			&p.PinKind, &p.DaemonPinID, &p.ContentID, &p.RelPath, &p.LibraryState,
			&p.LibraryVerifiedAt,
			&p.OriginProviderKind, &p.OriginProviderName, &p.OriginDelivery,
			&p.OriginDebridProvider, &p.OriginSourceLabel, &p.OriginReleaseTitle,
			&p.OriginGroupName, &p.OriginInfoHash, &p.Codec, &p.BitrateKbps,
			&p.SampleRateHz, &p.BitDepth, &p.Channels,
		); err != nil {
			return nil, fmt.Errorf("scan offline pin: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// IsScopePinned aggregates pin status for a single scope (album, playlist, liked, or track).
func (s *OfflinePinStore) IsScopePinned(ctx context.Context, scopeType, scopeID string) (OfflineScopeSummary, error) {
	ctx = defaultCtx(ctx)
	st, err := normalizeOfflineScopeType(scopeType)
	if err != nil {
		return OfflineScopeSummary{}, err
	}
	sid := strings.TrimSpace(scopeID)
	if sid == "" && st == OfflineScopeLiked {
		sid = OfflineScopeLiked
	}
	summary := OfflineScopeSummary{
		ScopeType: st,
		ScopeID:   sid,
	}

	err = s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1),
		        COALESCE(SUM(CASE WHEN status = 'pinned' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'downloading' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'error' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'pinned' THEN size_bytes ELSE 0 END), 0)
		 FROM offline_pins
		 WHERE scope_type = ? AND scope_id = ?`,
		st, sid,
	).Scan(&summary.TotalCount, &summary.PinnedCount, &summary.DownloadingCount, &summary.ErrorCount, &summary.TotalBytes)
	if err != nil {
		return summary, fmt.Errorf("aggregate offline scope %s:%s: %w", st, sid, err)
	}
	summary.IsPinned = summary.TotalCount > 0 && summary.PinnedCount == summary.TotalCount
	return summary, nil
}

// PinnedLookupMaps returns all pinned track keys/MBIDs and pinned scope keys ("<scope_type>:<scope_id>").
func (s *OfflinePinStore) PinnedLookupMaps(ctx context.Context) ([]string, []string, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT scope_type, scope_id, track_key, recording_mbid, status, local_path
		 FROM offline_pins`,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("query pinned lookup maps: %w", err)
	}
	defer rows.Close()

	trackSet := make(map[string]struct{})
	type scopeCounts struct{ total, pinned int }
	scopeCountsMap := make(map[string]*scopeCounts)
	for rows.Next() {
		var st, sid, tk, mbid, status, localPath string
		if err := rows.Scan(&st, &sid, &tk, &mbid, &status, &localPath); err != nil {
			return nil, nil, err
		}
		if st != "" && sid != "" {
			key := st + ":" + sid
			cc := scopeCountsMap[key]
			if cc == nil {
				cc = &scopeCounts{}
				scopeCountsMap[key] = cc
			}
			cc.total++
			if status == OfflineStatusPinned && strings.TrimSpace(localPath) != "" {
				cc.pinned++
				if tk != "" {
					trackSet[tk] = struct{}{}
				}
				if mbid != "" {
					trackSet[mbid] = struct{}{}
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	tracks := make([]string, 0, len(trackSet))
	for k := range trackSet {
		tracks = append(tracks, k)
	}
	sort.Strings(tracks)

	scopes := make([]string, 0, len(scopeCountsMap))
	for k, cc := range scopeCountsMap {
		if cc.total > 0 && cc.pinned == cc.total {
			scopes = append(scopes, k)
		}
	}
	sort.Strings(scopes)
	return tracks, scopes, nil
}

// Stats returns aggregate offline pin counts and deduplicated physical bytes.
func (s *OfflinePinStore) Stats(ctx context.Context) (OfflineStats, error) {
	ctx = defaultCtx(ctx)
	var st OfflineStats
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1),
		        COALESCE(SUM(CASE WHEN status = 'pinned' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'downloading' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'error' THEN 1 ELSE 0 END), 0)
		 FROM offline_pins`,
	).Scan(&st.TotalPins, &st.PinnedCount, &st.DownloadingCount, &st.PendingCount, &st.ErrorCount); err != nil {
		return st, fmt.Errorf("query offline stats: %w", err)
	}

	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(max_size), 0)
		 FROM (
		     SELECT local_path, MAX(size_bytes) AS max_size
		     FROM offline_pins
		     WHERE status = 'pinned' AND local_path != ''
		     GROUP BY local_path
		 )`,
	).Scan(&st.UniqueFiles, &st.TotalBytes); err != nil {
		return st, fmt.Errorf("query offline unique bytes: %w", err)
	}
	return st, nil
}

// StatsForDir reports pinned files that live outside dir, i.e. downloads left
// behind after the offline directory changed. Bytes are counted once per path.
func (s *OfflinePinStore) StatsForDir(ctx context.Context, dir string) (outside int, outsideBytes int64, err error) {
	pins, err := s.ListPins(ctx, "", "", OfflineStatusPinned)
	if err != nil {
		return 0, 0, err
	}
	seen := make(map[string]struct{}, len(pins))
	for _, p := range pins {
		path := strings.TrimSpace(p.LocalPath)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		if isPathWithinDir(dir, path) {
			continue
		}
		outside++
		if p.SizeBytes > 0 {
			outsideBytes += p.SizeBytes
		}
	}
	return outside, outsideBytes, nil
}

// FindPinnedTrack looks up a pinned offline track by track_key, recording_mbid, or normalized (artist, title).
func (s *OfflinePinStore) FindPinnedTrack(ctx context.Context, trackKey, recordingMBID, artist, title string) (*OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, nil
	}

	tk := strings.TrimSpace(trackKey)
	mbid := strings.TrimSpace(recordingMBID)
	canon := CanonicalTrackKey(mbid, artist, title)
	if tk == "" {
		tk = canon
	}
	nameKey := CanonicalTrackKey("", artist, title)

	var p OfflinePin
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT pin_id, scope_type, scope_id, track_key, recording_mbid,
		        title, artist, album, group_id, pieces_root,
		        local_path, root_path, size_bytes, status, last_error, pinned_at,
		        pin_kind, daemon_pin_id, content_id, rel_path, library_state,
		        origin_provider_kind, origin_provider_name, origin_delivery,
		        origin_debrid_provider, origin_source_label, origin_release_title,
		        origin_group_name, origin_info_hash, codec, bitrate_kbps,
		        sample_rate_hz, bit_depth, channels
		 FROM offline_pins
		 WHERE status = 'pinned' AND local_path != ''
		   AND (
		        track_key = ?
		     OR (? != '' AND recording_mbid = ?)
		     OR (? != 'track:|' AND track_key = ?)
		     OR (? != 'track:|' AND ('track:' || LOWER(TRIM(artist)) || '|' || LOWER(TRIM(title))) = ?)
		   )
		 ORDER BY pinned_at DESC, rowid DESC
		 LIMIT 1`,
		tk, mbid, mbid, nameKey, nameKey, nameKey, nameKey,
	).Scan(
		&p.PinID, &p.ScopeType, &p.ScopeID, &p.TrackKey, &p.RecordingMBID,
		&p.Title, &p.Artist, &p.Album, &p.GroupID, &p.PiecesRoot,
		&p.LocalPath, &p.RootPath, &p.SizeBytes, &p.Status, &p.LastError, &p.PinnedAt,
		&p.PinKind, &p.DaemonPinID, &p.ContentID, &p.RelPath, &p.LibraryState,
		&p.OriginProviderKind, &p.OriginProviderName, &p.OriginDelivery,
		&p.OriginDebridProvider, &p.OriginSourceLabel, &p.OriginReleaseTitle,
		&p.OriginGroupName, &p.OriginInfoHash, &p.Codec, &p.BitrateKbps,
		&p.SampleRateHz, &p.BitDepth, &p.Channels,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find pinned track: %w", err)
	}
	return &p, true, nil
}

// FindPresentDeliberatePinByTrack looks up an intact deliberate pinned track
// across any scope (excluding rows marked library_state = 'missing').
func (s *OfflinePinStore) FindPresentDeliberatePinByTrack(ctx context.Context, trackKey, recordingMBID, artist, title string) (*OfflinePin, bool, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, false, nil
	}
	tk := strings.TrimSpace(trackKey)
	mbid := strings.TrimSpace(recordingMBID)
	canon := CanonicalTrackKey(mbid, artist, title)
	if tk == "" {
		tk = canon
	}
	nameKey := CanonicalTrackKey("", artist, title)

	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT pin_id, scope_type, scope_id, track_key, recording_mbid,
		        title, artist, album, group_id, pieces_root,
		        local_path, root_path, size_bytes, status, last_error, pinned_at,
		        pin_kind, daemon_pin_id, content_id, rel_path, library_state,
		        origin_provider_kind, origin_provider_name, origin_delivery,
		        origin_debrid_provider, origin_source_label, origin_release_title,
		        origin_group_name, origin_info_hash, codec, bitrate_kbps,
		        sample_rate_hz, bit_depth, channels
		 FROM offline_pins
		 WHERE status = 'pinned'
		   AND local_path != ''
		   AND COALESCE(library_state, '') != 'missing'
		   AND COALESCE(NULLIF(pin_kind, ''), 'deliberate') = 'deliberate'
		   AND (
		        track_key = ?
		     OR (? != '' AND recording_mbid = ?)
		     OR (? != '' AND track_key = ?)
		     OR (? != 'track:|' AND track_key = ?)
		     OR (? != 'track:|' AND ('track:' || LOWER(TRIM(artist)) || '|' || LOWER(TRIM(title))) = ?)
		   )
		 ORDER BY pinned_at DESC, rowid DESC`,
		tk, mbid, mbid, mbid, mbid, nameKey, nameKey, nameKey, nameKey,
	)
	if err != nil {
		return nil, false, fmt.Errorf("find present deliberate pin: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var p OfflinePin
		if err := rows.Scan(
			&p.PinID, &p.ScopeType, &p.ScopeID, &p.TrackKey, &p.RecordingMBID,
			&p.Title, &p.Artist, &p.Album, &p.GroupID, &p.PiecesRoot,
			&p.LocalPath, &p.RootPath, &p.SizeBytes, &p.Status, &p.LastError, &p.PinnedAt,
			&p.PinKind, &p.DaemonPinID, &p.ContentID, &p.RelPath, &p.LibraryState,
			&p.OriginProviderKind, &p.OriginProviderName, &p.OriginDelivery,
			&p.OriginDebridProvider, &p.OriginSourceLabel, &p.OriginReleaseTitle,
			&p.OriginGroupName, &p.OriginInfoHash, &p.Codec, &p.BitrateKbps,
			&p.SampleRateHz, &p.BitDepth, &p.Channels,
		); err != nil {
			return nil, false, fmt.Errorf("scan present deliberate pin: %w", err)
		}
		if strings.EqualFold(strings.TrimSpace(p.LibraryState), "present") {
			return &p, true, nil
		}
		if info, statErr := os.Stat(strings.TrimSpace(p.LocalPath)); statErr == nil && !info.IsDir() && info.Size() > 0 {
			return &p, true, nil
		}
	}
	return nil, false, rows.Err()
}

// ReconcilePinnedMatchingRows promotes stale pending/downloading/error sibling
// offline_pins rows (e.g. an album error row left behind before an individual
// download or retry succeeded) to pinned and clears last_error.
func (s *OfflinePinStore) ReconcilePinnedMatchingRows(ctx context.Context, src OfflinePin) ([]string, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, nil
	}
	if normalizeOfflineStatus(src.Status) != OfflineStatusPinned || NormalizePinKind(src.PinKind) != PinKindDeliberate {
		return nil, nil
	}
	localPath := strings.TrimSpace(src.LocalPath)
	if localPath == "" || strings.EqualFold(strings.TrimSpace(src.LibraryState), "missing") {
		return nil, nil
	}
	tk := strings.TrimSpace(src.TrackKey)
	mbid := strings.TrimSpace(src.RecordingMBID)
	nameKey := CanonicalTrackKey("", src.Artist, src.Title)
	if tk == "" {
		tk = CanonicalTrackKey(mbid, src.Artist, src.Title)
	}

	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT pin_id, scope_type, scope_id
		 FROM offline_pins
		 WHERE pin_id != ?
		   AND status IN ('pending', 'downloading', 'error')
		   AND (
		        track_key = ?
		     OR (? != '' AND recording_mbid = ?)
		     OR (? != '' AND track_key = ?)
		     OR (? != 'track:|' AND track_key = ?)
		     OR (? != 'track:|' AND ('track:' || LOWER(TRIM(artist)) || '|' || LOWER(TRIM(title))) = ?)
		   )`,
		strings.TrimSpace(src.PinID),
		tk, mbid, mbid, mbid, mbid, nameKey, nameKey, nameKey, nameKey,
	)
	if err != nil {
		return nil, fmt.Errorf("query matching stale pins: %w", err)
	}
	type staleTarget struct {
		pinID     string
		scopeType string
		scopeID   string
	}
	var targets []staleTarget
	for rows.Next() {
		var t staleTarget
		if err := rows.Scan(&t.pinID, &t.scopeType, &t.scopeID); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan matching stale pin: %w", err)
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(targets) == 0 {
		return nil, nil
	}

	pinnedAt := src.PinnedAt
	if pinnedAt <= 0 {
		pinnedAt = s.now().UTC().Unix()
	}
	rootPath := strings.TrimSpace(src.RootPath)
	if rootPath != "" {
		rootPath = filepath.Clean(rootPath)
	}
	scopeSet := make(map[string]struct{}, len(targets))
	scopes := make([]string, 0, len(targets))
	for _, t := range targets {
		if _, uErr := s.db.SQL().ExecContext(ctx,
			`UPDATE offline_pins
			 SET status = 'pinned',
			     local_path = ?,
			     root_path = CASE WHEN ? != '' THEN ? ELSE root_path END,
			     size_bytes = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
			     group_id = CASE WHEN ? != '' THEN ? ELSE group_id END,
			     pieces_root = CASE WHEN ? != '' THEN ? ELSE pieces_root END,
			     daemon_pin_id = CASE WHEN ? != '' THEN ? ELSE daemon_pin_id END,
			     content_id = CASE WHEN ? != '' THEN ? ELSE content_id END,
			     rel_path = CASE WHEN ? != '' THEN ? ELSE rel_path END,
			     library_state = 'present',
			     library_verified_at = strftime('%s','now'),
			     last_error = '',
			     origin_provider_kind = CASE WHEN origin_provider_kind = '' AND ? != '' THEN ? ELSE origin_provider_kind END,
			     origin_provider_name = CASE WHEN origin_provider_name = '' AND ? != '' THEN ? ELSE origin_provider_name END,
			     origin_delivery = CASE WHEN origin_delivery = '' AND ? != '' THEN ? ELSE origin_delivery END,
			     origin_debrid_provider = CASE WHEN origin_debrid_provider = '' AND ? != '' THEN ? ELSE origin_debrid_provider END,
			     origin_source_label = CASE WHEN origin_source_label = '' AND ? != '' THEN ? ELSE origin_source_label END,
			     origin_release_title = CASE WHEN origin_release_title = '' AND ? != '' THEN ? ELSE origin_release_title END,
			     origin_group_name = CASE WHEN origin_group_name = '' AND ? != '' THEN ? ELSE origin_group_name END,
			     origin_info_hash = CASE WHEN origin_info_hash = '' AND ? != '' THEN ? ELSE origin_info_hash END,
			     codec = CASE WHEN codec = '' AND ? != '' THEN ? ELSE codec END,
			     bitrate_kbps = CASE WHEN bitrate_kbps = 0 AND ? > 0 THEN ? ELSE bitrate_kbps END,
			     sample_rate_hz = CASE WHEN sample_rate_hz = 0 AND ? > 0 THEN ? ELSE sample_rate_hz END,
			     bit_depth = CASE WHEN bit_depth = 0 AND ? > 0 THEN ? ELSE bit_depth END,
			     channels = CASE WHEN channels = 0 AND ? > 0 THEN ? ELSE channels END,
			     pinned_at = CASE WHEN ? > 0 THEN ? ELSE pinned_at END
			 WHERE pin_id = ?`,
			localPath,
			rootPath, rootPath,
			src.SizeBytes, src.SizeBytes,
			strings.TrimSpace(src.GroupID), strings.TrimSpace(src.GroupID),
			strings.TrimSpace(src.PiecesRoot), strings.TrimSpace(src.PiecesRoot),
			strings.TrimSpace(src.DaemonPinID), strings.TrimSpace(src.DaemonPinID),
			strings.TrimSpace(src.ContentID), strings.TrimSpace(src.ContentID),
			strings.TrimSpace(src.RelPath), strings.TrimSpace(src.RelPath),
			strings.TrimSpace(src.OriginProviderKind), strings.TrimSpace(src.OriginProviderKind),
			strings.TrimSpace(src.OriginProviderName), strings.TrimSpace(src.OriginProviderName),
			strings.TrimSpace(src.OriginDelivery), strings.TrimSpace(src.OriginDelivery),
			strings.TrimSpace(src.OriginDebridProvider), strings.TrimSpace(src.OriginDebridProvider),
			strings.TrimSpace(src.OriginSourceLabel), strings.TrimSpace(src.OriginSourceLabel),
			strings.TrimSpace(src.OriginReleaseTitle), strings.TrimSpace(src.OriginReleaseTitle),
			strings.TrimSpace(src.OriginGroupName), strings.TrimSpace(src.OriginGroupName),
			strings.TrimSpace(src.OriginInfoHash), strings.TrimSpace(src.OriginInfoHash),
			strings.ToUpper(strings.TrimSpace(src.Codec)), strings.ToUpper(strings.TrimSpace(src.Codec)),
			src.BitrateKbps, src.BitrateKbps,
			src.SampleRateHz, src.SampleRateHz,
			src.BitDepth, src.BitDepth,
			src.Channels, src.Channels,
			pinnedAt, pinnedAt,
			t.pinID,
		); uErr != nil {
			continue
		}
		sk := OfflineScopeKey(t.scopeType, t.scopeID, "")
		if sk != "" {
			if _, ok := scopeSet[sk]; !ok {
				scopeSet[sk] = struct{}{}
				scopes = append(scopes, sk)
			}
		}
	}
	return scopes, nil
}

// CountReferencesToLocalPath returns how many offline_pins rows still reference localPath.
func (s *OfflinePinStore) CountReferencesToLocalPath(ctx context.Context, localPath string) (int, error) {
	ctx = defaultCtx(ctx)
	var count int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM offline_pins WHERE local_path = ?`,
		strings.TrimSpace(localPath),
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count local_path refs: %w", err)
	}
	return count, nil
}

// OfflinePinRef identifies a deleted pin row precisely enough to decide whether
// its file may be removed: the recorded root and the track key that produced
// the deterministic file name are both required.
type OfflinePinRef struct {
	Path     string
	TrackKey string
	RootPath string
}

// DeletePins deletes rows matching pinID (if set) or (scopeType, scopeID, optional trackKey)
// and returns the removed row count plus the distinct local paths that were referenced.
func (s *OfflinePinStore) DeletePins(ctx context.Context, pinID, scopeType, scopeID, trackKey string) (int, []OfflinePinRef, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, nil, errors.New("offline pin store is not initialized")
	}

	var (
		clauses []string
		args    []any
	)
	if id := strings.TrimSpace(pinID); id != "" {
		clauses = append(clauses, "pin_id = ?")
		args = append(args, id)
	} else {
		if st := strings.ToLower(strings.TrimSpace(scopeType)); st != "" {
			normST, err := normalizeOfflineScopeType(st)
			if err != nil {
				return 0, nil, err
			}
			clauses = append(clauses, "scope_type = ?")
			args = append(args, normST)
		}
		if sid := strings.TrimSpace(scopeID); sid != "" {
			clauses = append(clauses, "scope_id = ?")
			args = append(args, sid)
		}
		if tk := strings.TrimSpace(trackKey); tk != "" {
			clauses = append(clauses, "(track_key = ? OR recording_mbid = ?)")
			args = append(args, tk, tk)
		}
	}
	if len(clauses) == 0 {
		return 0, nil, errors.New("offline unpin requires pin_id, scope_type/scope_id, or track_key")
	}
	where := strings.Join(clauses, " AND ")

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT local_path, track_key, root_path FROM offline_pins WHERE local_path != '' AND `+where,
		args...)
	if err != nil {
		return 0, nil, fmt.Errorf("query paths for unpin: %w", err)
	}
	seen := make(map[string]struct{})
	var refs []OfflinePinRef
	for rows.Next() {
		var path, trackKey, rootPath string
		if err := rows.Scan(&path, &trackKey, &rootPath); err != nil {
			_ = rows.Close()
			return 0, nil, err
		}
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		refs = append(refs, OfflinePinRef{
			Path:     path,
			TrackKey: strings.TrimSpace(trackKey),
			RootPath: strings.TrimSpace(rootPath),
		})
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM offline_pins WHERE `+where, args...)
	if err != nil {
		return 0, nil, fmt.Errorf("delete offline pins: %w", err)
	}
	affected, _ := res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return int(affected), refs, nil
}

// OfflinePinManager coordinates pinning complete audio files into OfflineDir outside stream_cache TTL
// and safely unpinning without ever touching user ShareMount source files.
type trackLockEntry struct {
	mu   sync.Mutex
	refs int
}

type OfflinePinManager struct {
	mu             sync.Mutex
	jobMu          sync.Mutex
	dirMu          sync.RWMutex
	trackMu        sync.Mutex
	trackLocks     map[string]*trackLockEntry
	activeJobs     map[string]*offlinePinJob
	busy           atomic.Bool // legacy path only; new PinItems uses activeJobs
	store          *OfflinePinStore
	offlineDir     string
	legacyDir      string // default root captured at construction, used for pre-M13 pins
	resolver       OfflineSourceResolver
	library        OfflineLibraryPinner
	mirror         *MirrorManager
	trustedOrigins func() []string
	daemon         OfflineDaemonDownloader
	httpClient     *http.Client
	readStall      time.Duration
	trackObserver  func(OfflineTrackUpdate)
	transferCloser func(ctx context.Context, transferID string) error
	emit           func(eventType string, payload any)
	now            func() time.Time
	pendingCancels map[string]string
}

// NewOfflinePinManager constructs an OfflinePinManager targeting offlineDir.
const defaultOfflineReadStall = 90 * time.Second

// newOfflineHTTPClient builds the download client used for offline materialization:
// a bounded response-header wait (dead servers fail promptly) and no total-body
// timeout so large lossless albums are never cut off mid-file while a per-read
// stall watchdog catches genuinely dead streams (UI M88).
func newOfflineHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

func NewOfflinePinManager(
	store *OfflinePinStore,
	offlineDir string,
	resolver OfflineSourceResolver,
	daemon OfflineDaemonDownloader,
	emit func(eventType string, payload any),
) *OfflinePinManager {
	return &OfflinePinManager{
		activeJobs:     make(map[string]*offlinePinJob),
		trackLocks:     make(map[string]*trackLockEntry),
		store:          store,
		offlineDir:     filepath.Clean(strings.TrimSpace(offlineDir)),
		legacyDir:      filepath.Clean(strings.TrimSpace(offlineDir)),
		resolver:       resolver,
		daemon:         daemon,
		httpClient:     newOfflineHTTPClient(),
		readStall:      defaultOfflineReadStall,
		emit:           emit,
		now:            func() time.Time { return time.Now().UTC() },
		pendingCancels: make(map[string]string),
	}
}

// WithEmitter replaces the progress emitter (used by the app telemetry hub).
func (m *OfflinePinManager) WithEmitter(fn func(eventType string, payload any)) *OfflinePinManager {
	if m != nil {
		m.emit = fn
	}
	return m
}

// WithHTTPClient overrides the HTTP client (useful for tests).
func (m *OfflinePinManager) WithHTTPClient(c *http.Client) *OfflinePinManager {
	if c != nil {
		m.httpClient = c
	}
	return m
}

// WithReadStallTimeout overrides the per-read no-progress watchdog used by the
// offline HTTP downloader (UI M88). Zero or negative restores the 90 s default.
func (m *OfflinePinManager) WithReadStallTimeout(d time.Duration) *OfflinePinManager {
	if m != nil {
		if d > 0 {
			m.readStall = d
		} else {
			m.readStall = defaultOfflineReadStall
		}
	}
	return m
}

// WithTrackObserver installs the live track-state callback consumed by the app
// ActiveDownloadRegistry (UI M88).
func (m *OfflinePinManager) WithTrackObserver(fn func(OfflineTrackUpdate)) *OfflinePinManager {
	if m != nil {
		m.trackObserver = fn
	}
	return m
}

func (m *OfflinePinManager) lockTrack(trackKey string) func() {
	key := strings.TrimSpace(trackKey)
	if m == nil || key == "" {
		return func() {}
	}
	m.trackMu.Lock()
	if m.trackLocks == nil {
		m.trackLocks = make(map[string]*trackLockEntry)
	}
	entry := m.trackLocks[key]
	if entry == nil {
		entry = &trackLockEntry{}
		m.trackLocks[key] = entry
	}
	entry.refs++
	m.trackMu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.trackMu.Lock()
		entry.refs--
		if entry.refs <= 0 {
			delete(m.trackLocks, key)
		}
		m.trackMu.Unlock()
	}
}

func (m *OfflinePinManager) notifyTrack(update OfflineTrackUpdate) {
	if m == nil || m.trackObserver == nil {
		return
	}
	if update.Source != nil {
		cp := *update.Source
		update.Source = &cp
	}
	m.trackObserver(update)
}

// OfflineDir returns the managed offline storage directory path.
func (m *OfflinePinManager) OfflineDir() string {
	if m == nil {
		return ""
	}
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()
	return m.offlineDir
}

// rootDir is the locked read used internally while pinning.
func (m *OfflinePinManager) rootDir() string {
	if m == nil {
		return ""
	}
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()
	return m.offlineDir
}

func (m *OfflinePinManager) isRemoteMirrorMode() bool {
	return m != nil && m.mirror != nil && m.mirror.IsRemoteMode()
}

func (m *OfflinePinManager) effectiveTrustedOrigins() []string {
	if m == nil {
		return nil
	}
	if m.trustedOrigins != nil {
		return m.trustedOrigins()
	}
	if m.mirror != nil && m.mirror.trustedOrigins != nil {
		return m.mirror.trustedOrigins()
	}
	return nil
}

// SetOfflineDir hot-swaps the root used by pinning jobs started from now on.
// In-flight jobs keep the root they snapshotted at start; no file is moved,
// rewritten or deleted. Existing pins keep their recorded absolute paths.
func (m *OfflinePinManager) SetOfflineDir(dir string) error {
	if m == nil {
		return errors.New("offline pin manager is not initialized")
	}
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return errors.New("offline directory is not configured")
	}
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return fmt.Errorf("create offline dir: %w", err)
	}
	m.dirMu.Lock()
	m.offlineDir = clean
	m.dirMu.Unlock()
	return nil
}

// ActiveJobs reports how many pin jobs are currently running.
func (m *OfflinePinManager) ActiveJobs() int {
	if m == nil {
		return 0
	}
	m.jobMu.Lock()
	defer m.jobMu.Unlock()
	return len(m.activeJobs)
}

// Store returns the underlying OfflinePinStore.
func (m *OfflinePinManager) Store() *OfflinePinStore {
	return m.store
}

// Busy reports whether a user-initiated pin/unpin is currently running.
// Album auto-cache yields to user pinning between tracks.
func (m *OfflinePinManager) Busy() bool {
	if m == nil {
		return false
	}
	m.jobMu.Lock()
	defer m.jobMu.Unlock()
	return len(m.activeJobs) > 0
}

// PinTracks pins one or more tracks for a scope into OfflineDir, emitting non-blocking offline.progress events.
func (m *OfflinePinManager) pinTracksLegacy(ctx context.Context, scopeType, scopeID string, tracks []OfflineTrackSpec) (PinResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return PinResult{}, errors.New("offline pin manager is not initialized")
	}
	m.busy.Store(true)
	defer m.busy.Store(false)
	root := m.rootDir()
	if root == "" || root == "." {
		return PinResult{}, errors.New("offline directory is not configured")
	}
	normScope, err := normalizeOfflineScopeType(scopeType)
	if err != nil {
		return PinResult{}, err
	}
	if len(tracks) == 0 {
		return PinResult{}, errors.New("offline.pin requires at least one track")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return PinResult{}, fmt.Errorf("create offline dir: %w", err)
	}

	sid := strings.TrimSpace(scopeID)
	if sid == "" && normScope == OfflineScopeLiked {
		sid = OfflineScopeLiked
	}

	result := PinResult{
		ScopeType: normScope,
		ScopeID:   sid,
		Pins:      make([]OfflinePin, 0, len(tracks)),
	}

	totalTracks := len(tracks)
	completedTracks := 0

	for _, tr := range tracks {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}

		tk := strings.TrimSpace(tr.TrackKey)
		if tk == "" {
			tk = CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
		}
		itemScopeID := sid
		if itemScopeID == "" && normScope == OfflineScopeTrack {
			itemScopeID = tk
		}

		pin, err := m.store.UpsertPin(ctx, OfflinePin{
			ScopeType:     normScope,
			ScopeID:       itemScopeID,
			TrackKey:      tk,
			RecordingMBID: tr.RecordingMBID,
			Title:         tr.Title,
			Artist:        tr.ArtistName,
			Album:         tr.AlbumTitle,
			Status:        OfflineStatusPending,
		})
		if err != nil {
			result.ErrorCount++
			continue
		}

		m.emitProgress(OfflineProgressEvent{
			ScopeType:       normScope,
			ScopeID:         itemScopeID,
			PinID:           pin.PinID,
			TrackKey:        pin.TrackKey,
			Title:           pin.Title,
			Status:          OfflineStatusPending,
			CompletedTracks: completedTracks,
			TotalTracks:     totalTracks,
		})

		// Fast path: reuse an already-pinned physical copy inside OfflineDir if valid.
		if existing, found, fErr := m.store.FindPinnedTrack(ctx, pin.TrackKey, pin.RecordingMBID, pin.Artist, pin.Title); fErr == nil && found && existing != nil {
			if info, statErr := os.Stat(existing.LocalPath); statErr == nil && !info.IsDir() && info.Size() > 0 && isPathWithinDir(root, existing.LocalPath) {
				_ = m.store.UpdatePinState(ctx, pin.PinID, OfflineStatusPinned, existing.LocalPath, root, info.Size(), existing.GroupID, existing.PiecesRoot, "")
				pin.Status = OfflineStatusPinned
				pin.LocalPath = existing.LocalPath
				pin.SizeBytes = info.Size()
				pin.GroupID = existing.GroupID
				pin.PiecesRoot = existing.PiecesRoot
				pin.PinnedAt = m.now().UTC().Unix()
				completedTracks++
				result.PinnedCount++
				result.TotalBytes += info.Size()
				result.Pins = append(result.Pins, pin)
				m.emitProgress(OfflineProgressEvent{
					ScopeType:       normScope,
					ScopeID:         itemScopeID,
					PinID:           pin.PinID,
					TrackKey:        pin.TrackKey,
					Title:           pin.Title,
					Status:          OfflineStatusPinned,
					BytesDone:       info.Size(),
					TotalBytes:      info.Size(),
					CompletedTracks: completedTracks,
					TotalTracks:     totalTracks,
				})
				continue
			}
		}

		_ = m.store.UpdatePinState(ctx, pin.PinID, OfflineStatusDownloading, "", "", 0, "", "", "")
		m.emitProgress(OfflineProgressEvent{
			ScopeType:       normScope,
			ScopeID:         itemScopeID,
			PinID:           pin.PinID,
			TrackKey:        pin.TrackKey,
			Title:           pin.Title,
			Status:          OfflineStatusDownloading,
			CompletedTracks: completedTracks,
			TotalTracks:     totalTracks,
		})

		localPath, sizeBytes, groupID, piecesRoot, matErr := m.materializeTrack(ctx, pin, tr, root, completedTracks, totalTracks)
		if matErr != nil {
			_ = m.store.UpdatePinState(ctx, pin.PinID, OfflineStatusError, "", "", 0, groupID, piecesRoot, matErr.Error())
			pin.Status = OfflineStatusError
			pin.LastError = matErr.Error()
			result.ErrorCount++
			result.Pins = append(result.Pins, pin)
			m.emitProgress(OfflineProgressEvent{
				ScopeType:       normScope,
				ScopeID:         itemScopeID,
				PinID:           pin.PinID,
				TrackKey:        pin.TrackKey,
				Title:           pin.Title,
				Status:          OfflineStatusError,
				CompletedTracks: completedTracks,
				TotalTracks:     totalTracks,
				Error:           matErr.Error(),
			})
			continue
		}

		_ = m.store.UpdatePinState(ctx, pin.PinID, OfflineStatusPinned, localPath, root, sizeBytes, groupID, piecesRoot, "")
		pin.Status = OfflineStatusPinned
		pin.LocalPath = localPath
		pin.SizeBytes = sizeBytes
		pin.GroupID = groupID
		pin.PiecesRoot = piecesRoot
		pin.LastError = ""
		pin.PinnedAt = m.now().UTC().Unix()
		completedTracks++
		result.PinnedCount++
		result.TotalBytes += sizeBytes
		result.Pins = append(result.Pins, pin)
		m.emitProgress(OfflineProgressEvent{
			ScopeType:       normScope,
			ScopeID:         itemScopeID,
			PinID:           pin.PinID,
			TrackKey:        pin.TrackKey,
			Title:           pin.Title,
			Status:          OfflineStatusPinned,
			BytesDone:       sizeBytes,
			TotalBytes:      sizeBytes,
			CompletedTracks: completedTracks,
			TotalTracks:     totalTracks,
		})
	}

	if stats, sErr := m.store.Stats(ctx); sErr == nil {
		result.Stats = stats
	}
	return result, nil
}

// Unpin removes matching offline pin records and safely removes unreferenced managed files
// strictly inside OfflineDir, never touching external user ShareMount files.
func (m *OfflinePinManager) Unpin(ctx context.Context, pinID, scopeType, scopeID, trackKey string) (UnpinResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return UnpinResult{}, errors.New("offline pin manager is not initialized")
	}
	if strings.TrimSpace(scopeType) != "" && m.ScopeActive(scopeType, scopeID) {
		return UnpinResult{}, ErrOfflineUnpinBusy
	}
	if strings.TrimSpace(trackKey) != "" && m.TrackActive(strings.TrimSpace(trackKey)) {
		return UnpinResult{}, ErrOfflineUnpinBusy
	}
	m.busy.Store(true)
	defer m.busy.Store(false)

	m.mu.Lock()
	defer m.mu.Unlock()

	// Remove daemon pins first, while the rows still identify them. A daemon
	// failure must not block the client-side bookkeeping; the daemon GC is the
	// authority for canonical files and never depends on this client.
	var matchedPins []OfflinePin
	if m.library != nil || m.mirror != nil {
		var (
			daemonPinIDs  []string
			daemonContent []string
			listed        []OfflinePin
			listErr       error
		)
		if strings.TrimSpace(pinID) != "" {
			listed, listErr = m.store.ListPins(ctx, "", "", "")
		} else {
			listed, listErr = m.store.ListPins(ctx, scopeType, scopeID, "")
		}
		if listErr == nil {
			wantPin := strings.TrimSpace(pinID)
			wantTrack := strings.TrimSpace(trackKey)
			for _, p := range listed {
				if wantPin != "" && p.PinID != wantPin {
					continue
				}
				if wantPin == "" && wantTrack != "" && p.TrackKey != wantTrack &&
					p.RecordingMBID != wantTrack {
					continue
				}
				matchedPins = append(matchedPins, p)
				if p.DaemonPinID != "" {
					daemonPinIDs = append(daemonPinIDs, p.DaemonPinID)
				} else if p.ContentID != "" {
					daemonContent = append(daemonContent, p.ContentID)
				}
			}
		}
		if m.library != nil && (len(daemonPinIDs) > 0 || len(daemonContent) > 0) {
			_ = m.library.UnpinOfflineTracks(ctx, daemonPinIDs, daemonContent)
		}
	}

	removedPins, pinRefs, err := m.store.DeletePins(ctx, pinID, scopeType, scopeID, trackKey)
	if err != nil {
		return UnpinResult{}, err
	}

	removedFiles := 0
	var reclaimed int64
	if m.mirror != nil {
		if len(matchedPins) > 0 {
			for _, p := range matchedPins {
				if mf, mb, mErr := m.mirror.UnpinMirrorRefs(ctx, "", p.ScopeType, p.ScopeID, p.TrackKey); mErr == nil {
					removedFiles += mf
					reclaimed += mb
				}
			}
		} else {
			if mf, mb, mErr := m.mirror.UnpinMirrorRefs(ctx, pinID, scopeType, scopeID, trackKey); mErr == nil {
				removedFiles += mf
				reclaimed += mb
			}
		}
	}
	for _, ref := range pinRefs {
		if strings.TrimSpace(ref.Path) == "" {
			continue
		}
		refs, refErr := m.store.CountReferencesToLocalPath(ctx, ref.Path)
		if refErr != nil || refs > 0 {
			continue
		}
		if !m.canDeletePinFile(ref) {
			// Safety invariant: NEVER delete files outside the root recorded on
			// the pin, nor files whose name the pin manager did not produce.
			continue
		}
		if info, statErr := os.Lstat(ref.Path); statErr == nil && info.Mode().IsRegular() {
			if rmErr := os.Remove(ref.Path); rmErr == nil {
				removedFiles++
				reclaimed += info.Size()
			}
		}
	}

	stats, _ := m.store.Stats(ctx)
	return UnpinResult{
		RemovedPins:    removedPins,
		RemovedFiles:   removedFiles,
		ReclaimedBytes: reclaimed,
		Stats:          stats,
	}, nil
}

// canDeletePinFile is the gate in front of every destructive unpin. A file is
// removed only when it lives directly in the root recorded on its own pin row
// (falling back to the default root for pre-M13 rows), carries the deterministic
// name derived from that row's track key, and is a regular file.
func (m *OfflinePinManager) canDeletePinFile(ref OfflinePinRef) bool {
	path := strings.TrimSpace(ref.Path)
	if path == "" {
		return false
	}
	root := strings.TrimSpace(ref.RootPath)
	if root == "" {
		root = strings.TrimSpace(m.legacyDir)
	}
	if root == "" || !isPathWithinDir(root, path) {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if filepath.Clean(filepath.Dir(absPath)) != filepath.Clean(absRoot) {
		return false
	}
	if !IsManagedPinFileName(filepath.Base(absPath), ref.TrackKey) {
		return false
	}
	info, err := os.Lstat(absPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return true
}

func (m *OfflinePinManager) materializeTrack(
	ctx context.Context,
	pin OfflinePin,
	spec OfflineTrackSpec,
	root string,
	completedTracks, totalTracks int,
) (localPath string, sizeBytes int64, groupID string, piecesRoot string, err error) {
	return m.materializeTrackWithSource(ctx, pin, spec, nil, root, nil, completedTracks, totalTracks)
}

func (m *OfflinePinManager) materializeTrackWithSource(
	ctx context.Context,
	pin OfflinePin,
	spec OfflineTrackSpec,
	override *OfflineResolvedSource,
	root string,
	onProgress func(done, total int64),
	completedTracks, totalTracks int,
) (localPath string, sizeBytes int64, groupID string, piecesRoot string, err error) {
	return m.materializeTrackWithSourceJob(ctx, pin, spec, override, root, nil, onProgress)
}

func (m *OfflinePinManager) materializeTrackWithSourceJob(
	ctx context.Context,
	pin OfflinePin,
	spec OfflineTrackSpec,
	override *OfflineResolvedSource,
	root string,
	job *offlinePinJob,
	onProgress func(done, total int64),
) (localPath string, sizeBytes int64, groupID string, piecesRoot string, err error) {
	src := override
	if src == nil {
		if m.resolver == nil {
			return "", 0, "", "", ErrOfflineNoSource
		}
		var resolveErr error
		src, resolveErr = m.resolver.ResolveOfflineSource(ctx, spec)
		if resolveErr != nil {
			return "", 0, "", "", fmt.Errorf("resolve source: %w", resolveErr)
		}
	}
	if src == nil {
		return "", 0, "", "", ErrOfflineNoSource
	}
	lockKey := strings.TrimSpace(pin.TrackKey)
	if lockKey == "" {
		lockKey = canonicalSpecKey(spec)
	}
	unlockTrack := m.lockTrack(lockKey)
	defer unlockTrack()

	groupID = src.GroupID
	piecesRoot = src.PiecesRoot

	// UI Milestone 27.2: Remote-Daemon Library Mirror. When connected to a remote
	// peerpolisd, pin on the remote daemon if supported, then materialize into the
	// local Artist/Album/Track mirror using StreamURL + daemon metadata. Never fall
	// back to the legacy flat offline/<track_key> folder.
	if m.isRemoteMirrorMode() {
		var (
			daemonPinID string
			contentID   string
			relPath     string
			expectedSz  int64  = int64(src.SizeBytes)
			artist      string = spec.ArtistName
			album       string = spec.AlbumTitle
			title       string = spec.Title
			trackNo     int
			itemProv    OfflinePinProvenance
			itemQuality OfflineAudioQuality
		)
		if m.library != nil {
			item, pinErr := m.library.PinOfflineTrack(ctx, spec, *src, NormalizePinKind(pin.PinKind), pin.ScopeType, pin.ScopeID)
			if pinErr == nil && item != nil {
				daemonPinID = item.PinID
				contentID = item.ContentID
				relPath = item.RelPath
				itemProv = OfflinePinProvenance{
					ProviderKind: item.ProviderKind, ProviderName: item.ProviderName,
					Delivery: item.Delivery, DebridProvider: item.DebridProviderName,
					ReleaseTitle: item.ReleaseTitle, GroupName: item.GroupName,
				}
				itemQuality = OfflineAudioQuality{
					Codec: item.Codec, BitrateKbps: item.BitrateKbps, SampleRateHz: item.SampleRateHz,
					BitDepth: item.BitDepth, Channels: item.Channels,
				}
				if item.SizeBytes > 0 {
					expectedSz = item.SizeBytes
				}
				if strings.TrimSpace(item.Artist) != "" {
					artist = item.Artist
				}
				if strings.TrimSpace(item.Album) != "" {
					album = item.Album
				}
				if strings.TrimSpace(item.Title) != "" {
					title = item.Title
				}
				if item.TrackNo > 0 {
					trackNo = item.TrackNo
				}
			} else if pinErr != nil && !errors.Is(pinErr, ErrOfflineLibraryUnavailable) {
				return "", 0, groupID, piecesRoot, fmt.Errorf("library pin: %w", pinErr)
			}
		}

		ext := inferAudioExt(src.FileName, src.StreamURL)
		matItem, _, matErr := m.mirror.Materialize(ctx, MirrorMaterializeRequest{
			ContentID:     contentID,
			RelPath:       relPath,
			StreamURL:     src.StreamURL,
			ExpectedBytes: expectedSz,
			PinKind:       NormalizePinKind(pin.PinKind),
			ScopeType:     pin.ScopeType,
			ScopeID:       pin.ScopeID,
			TrackKey:      pin.TrackKey,
			PinID:         pin.PinID,
			DaemonPinID:   daemonPinID,
			PiecesRoot:    src.PiecesRoot,
			Artist:        artist,
			Album:         album,
			Title:         title,
			TrackNo:       trackNo,
			Ext:           ext,
			OnProgress:    onProgress,
		})
		if matErr != nil {
			return "", 0, groupID, piecesRoot, matErr
		}
		_ = m.store.SetPinLibrary(ctx, pin.PinID, daemonPinID, matItem.ContentID, matItem.RelPath, matItem.LocalPath, matItem.SizeBytes)
		if pinItemProv := NormalizeOfflineProvenance(itemProv); pinItemProv != (OfflinePinProvenance{}) {
			_ = m.store.UpdatePinProvenanceAndQuality(ctx, pin.PinID, pinItemProv, itemQuality)
		} else if itemQuality.Codec != "" || itemQuality.BitrateKbps > 0 || itemQuality.SampleRateHz > 0 || itemQuality.BitDepth > 0 {
			_ = m.store.UpdatePinQuality(ctx, pin.PinID, itemQuality)
		}
		if job != nil {
			if src.TransferID != "" {
				job.addTransfer(src.TransferID)
			}
			job.addDestKey(matItem.LocalPath, pin.TrackKey)
		}
		return matItem.LocalPath, matItem.SizeBytes, groupID, piecesRoot, nil
	}

	// Milestone 27: pin through the daemon's unified library first. A successful
	// pin returns the canonical daemon path and writes no client-side copy. Only
	// an unavailable daemon/key falls back to the legacy local-copy path.
	if m.library != nil {
		item, pinErr := m.library.PinOfflineTrack(ctx, spec, *src, NormalizePinKind(pin.PinKind), pin.ScopeType, pin.ScopeID)
		if pinErr == nil && item != nil && !item.RemoteDaemon && strings.TrimSpace(item.AbsPath) != "" && item.State != "missing" {
			size := item.SizeBytes
			if size <= 0 {
				size = int64(src.SizeBytes)
			}
			_ = m.store.SetPinLibrary(ctx, pin.PinID, item.PinID, item.ContentID, item.RelPath, item.AbsPath, size)
			itemProv := OfflinePinProvenance{
				ProviderKind: item.ProviderKind, ProviderName: item.ProviderName,
				Delivery: item.Delivery, DebridProvider: item.DebridProviderName,
				ReleaseTitle: item.ReleaseTitle, GroupName: item.GroupName,
			}
			itemQuality := OfflineAudioQuality{
				Codec: item.Codec, BitrateKbps: item.BitrateKbps, SampleRateHz: item.SampleRateHz,
				BitDepth: item.BitDepth, Channels: item.Channels,
			}
			if itemProv != (OfflinePinProvenance{}) {
				_ = m.store.UpdatePinProvenanceAndQuality(ctx, pin.PinID, itemProv, itemQuality)
			} else if itemQuality.Codec != "" || itemQuality.BitrateKbps > 0 || itemQuality.SampleRateHz > 0 || itemQuality.BitDepth > 0 {
				_ = m.store.UpdatePinQuality(ctx, pin.PinID, itemQuality)
			}
			if job != nil {
				if src.TransferID != "" {
					job.addTransfer(src.TransferID)
				}
			}
			return item.AbsPath, size, groupID, piecesRoot, nil
		}
		if pinErr != nil && !errors.Is(pinErr, ErrOfflineLibraryUnavailable) {
			return "", 0, groupID, piecesRoot, fmt.Errorf("library pin: %w", pinErr)
		}
	}

	if strings.TrimSpace(root) == "" {
		return "", 0, groupID, piecesRoot, errors.New("offline directory is not configured")
	}
	ext := inferAudioExt(src.FileName, src.StreamURL)
	destPath := filepath.Join(root, offlineSafeFilename(pin.TrackKey)+ext)

	if existingSize, ok := reuseExistingOfflineAudio(destPath, int64(src.SizeBytes)); ok {
		if job != nil {
			job.addDestKey(destPath, pin.TrackKey)
		}
		return destPath, existingSize, groupID, piecesRoot, nil
	}

	streamURL := strings.TrimSpace(src.StreamURL)
	if (strings.HasPrefix(strings.ToLower(streamURL), "http://") || strings.HasPrefix(strings.ToLower(streamURL), "https://")) && !IsTrustedStreamURL(streamURL, m.effectiveTrustedOrigins()) {
		return "", 0, groupID, piecesRoot, ErrOfflineUnsafeURL
	}
	if strings.HasPrefix(strings.ToLower(streamURL), "file://") {
		parsed, pErr := url.Parse(streamURL)
		if pErr != nil {
			return "", 0, groupID, piecesRoot, fmt.Errorf("parse file url: %w", pErr)
		}
		srcPath := parsed.Path
		written, copyErr := copyFileAtomic(srcPath, destPath)
		if copyErr != nil {
			return "", 0, groupID, piecesRoot, copyErr
		}
		return destPath, written, groupID, piecesRoot, nil
	}

	if strings.HasPrefix(strings.ToLower(streamURL), "http://") || strings.HasPrefix(strings.ToLower(streamURL), "https://") {
		written, dlErr := m.downloadHTTPToFile(ctx, streamURL, destPath, pin, int64(src.SizeBytes), onProgress, job)
		if dlErr != nil {
			return "", 0, groupID, piecesRoot, dlErr
		}
		return destPath, written, groupID, piecesRoot, nil
	}

	if streamURL != "" {
		// Treat bare existing filesystem path as a local copy source (never move user file).
		if info, stErr := os.Stat(streamURL); stErr == nil && !info.IsDir() {
			written, copyErr := copyFileAtomic(streamURL, destPath)
			if copyErr != nil {
				return "", 0, groupID, piecesRoot, copyErr
			}
			return destPath, written, groupID, piecesRoot, nil
		}
	}

	// Fallback: invoke peerpolisd's existing DownloadContent RPC if group_id & info_hash_v2_hex are known.
	if src.GroupID != "" && src.InfoHashV2Hex != "" && m.daemon != nil && m.daemon.IsConnected() {
		stagingDir := filepath.Join(root, ".staging", sanitizeFilename(pin.PinID))
		if mkErr := os.MkdirAll(stagingDir, 0o755); mkErr != nil {
			return "", 0, groupID, piecesRoot, fmt.Errorf("create staging dir: %w", mkErr)
		}
		defer func() { _ = os.RemoveAll(stagingDir) }()

		if _, dlErr := m.daemon.DownloadContent(ctx, &pbv1.DownloadContentRequest{
			GroupId:       src.GroupID,
			InfoHashV2Hex: src.InfoHashV2Hex,
			DestDir:       stagingDir,
			Wait:          true,
		}); dlErr != nil {
			return "", 0, groupID, piecesRoot, fmt.Errorf("daemon DownloadContent: %w", dlErr)
		}

		matchedFile := findBestStagedAudioFile(stagingDir, src.FileName, spec.Title)
		if matchedFile == "" {
			return "", 0, groupID, piecesRoot, errors.New("downloaded content contained no matching audio file")
		}
		finalExt := inferAudioExt(matchedFile, "")
		destPath = filepath.Join(root, offlineSafeFilename(pin.TrackKey)+finalExt)
		written, copyErr := copyFileAtomic(matchedFile, destPath)
		if copyErr != nil {
			return "", 0, groupID, piecesRoot, copyErr
		}
		if job != nil {
			job.addDestKey(destPath, pin.TrackKey)
		}
		return destPath, written, groupID, piecesRoot, nil
	}

	return "", 0, groupID, piecesRoot, ErrOfflineNoSource
}

func (m *OfflinePinManager) downloadHTTPToFile(
	ctx context.Context,
	rawURL, destPath string,
	pin OfflinePin,
	expectedBytes int64,
	onProgress func(done, total int64),
	job *offlinePinJob,
) (int64, error) {
	downloadCtx, cancelDownload := context.WithCancel(ctx)
	defer cancelDownload()
	req, err := http.NewRequestWithContext(downloadCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, fmt.Errorf("create download request: %w", err)
	}
	client := m.httpClient
	if client == nil {
		client = newOfflineHTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("download offline stream: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("download offline stream returned HTTP %d", resp.StatusCode)
	}

	totalBytes := expectedBytes
	if resp.ContentLength > 0 {
		totalBytes = resp.ContentLength
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(destPath), "offline-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create temp offline file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if job != nil {
		job.addTemp(tmpPath)
	}
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		if job != nil {
			job.removeTemp(tmpPath)
		}
	}

	// Per-read stall watchdog: the total transfer has no fixed timeout, but a
	// stream that stops delivering bytes for readStall is aborted cleanly.
	stallTimeout := m.readStall
	if stallTimeout <= 0 {
		stallTimeout = defaultOfflineReadStall
	}
	var stalled atomic.Bool
	stallTimer := time.AfterFunc(stallTimeout, func() {
		stalled.Store(true)
		cancelDownload()
	})
	defer stallTimer.Stop()

	buf := make([]byte, 64*1024)
	var written int64
	lastEmit := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if !stallTimer.Stop() {
				// The timer may have fired concurrently with this read; cancel
				// remains set and the integrity gates below still reject the file.
			}
			if !stalled.Load() {
				stallTimer.Reset(stallTimeout)
			}
			wn, writeErr := tmpFile.Write(buf[:n])
			written += int64(wn)
			if writeErr != nil {
				cleanup()
				return 0, fmt.Errorf("write offline file: %w", writeErr)
			}
			if time.Since(lastEmit) >= 250*time.Millisecond {
				lastEmit = time.Now()
				if onProgress != nil {
					onProgress(written, totalBytes)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			if stalled.Load() {
				return 0, fmt.Errorf("read offline stream: stalled for %s: %w", stallTimeout, readErr)
			}
			if totalBytes > 0 && written != totalBytes &&
				(errors.Is(readErr, io.ErrUnexpectedEOF) || errors.Is(readErr, io.EOF)) {
				return 0, fmt.Errorf("%w: got %d of %d bytes", ErrOfflineIncompleteDownload, written, totalBytes)
			}
			return 0, fmt.Errorf("read offline stream: %w", readErr)
		}
	}
	if totalBytes > 0 && written != totalBytes {
		cleanup()
		return 0, fmt.Errorf("%w: got %d of %d bytes", ErrOfflineIncompleteDownload, written, totalBytes)
	}
	if written == 0 {
		cleanup()
		return 0, fmt.Errorf("%w: downloaded offline audio file was empty", ErrOfflineCorruptAudio)
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return 0, fmt.Errorf("close temp offline file: %w", err)
	}
	if err := validateOfflineAudioFile(tmpPath, strings.ToLower(filepath.Ext(destPath)), resp.Header.Get("Content-Type")); err != nil {
		cleanup()
		return 0, err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		cleanup()
		return 0, fmt.Errorf("finalize offline file: %w", err)
	}
	if job != nil {
		job.removeTemp(tmpPath)
		job.addDestKey(destPath, pin.TrackKey)
	}
	return written, nil
}

// validateOfflineAudioFile enforces the UI M88 audio-container gate before a
// temp download is promoted into offline/<track_key><ext>.
func validateOfflineAudioFile(path, ext, contentType string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: open downloaded audio: %v", ErrOfflineCorruptAudio, err)
	}
	defer f.Close()
	header := make([]byte, 4096)
	n, readErr := io.ReadFull(f, header)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: read downloaded audio: %v", ErrOfflineCorruptAudio, readErr)
	}
	header = header[:n]
	if len(header) == 0 {
		return fmt.Errorf("%w: downloaded audio is empty", ErrOfflineCorruptAudio)
	}
	return validateOfflineAudioHeader(header, ext, contentType)
}

func validateOfflineAudioHeader(header []byte, ext, contentType string) error {
	if len(header) == 0 {
		return fmt.Errorf("%w: downloaded audio is empty", ErrOfflineCorruptAudio)
	}
	allZero := true
	for _, b := range header {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return fmt.Errorf("%w: downloaded audio is all zero bytes", ErrOfflineCorruptAudio)
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(header, []byte{0xEF, 0xBB, 0xBF}))
	lowerTrimmed := strings.ToLower(string(trimmed))
	if strings.HasPrefix(lowerTrimmed, "<") ||
		strings.HasPrefix(lowerTrimmed, "{") || strings.HasPrefix(lowerTrimmed, "[") ||
		strings.HasPrefix(lowerTrimmed, "html") || strings.HasPrefix(lowerTrimmed, "<?xml") {
		return fmt.Errorf("%w: downloaded payload is not audio (text/markup error page)", ErrOfflineCorruptAudio)
	}

	hasFLAC := len(header) >= 4 && string(header[:4]) == "fLaC"
	hasOgg := len(header) >= 4 && string(header[:4]) == "OggS"
	hasMP4 := len(header) >= 8 && string(header[4:8]) == "ftyp"
	hasEBML := len(header) >= 4 && header[0] == 0x1A && header[1] == 0x45 && header[2] == 0xDF && header[3] == 0xA3
	hasWAV := len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WAVE"
	hasAIFF := len(header) >= 12 && string(header[:4]) == "FORM" &&
		(string(header[8:12]) == "AIFF" || string(header[8:12]) == "AIFC")
	hasID3 := len(header) >= 3 && string(header[:3]) == "ID3"
	hasMPEG := hasMPEGFrameSync(header)
	hasADTS := hasADTSFrameSync(header)
	hasWavPack := len(header) >= 4 && string(header[:4]) == "wvpk"
	hasMonkey := len(header) >= 4 && string(header[:4]) == "MAC "
	hasAnyKnown := hasFLAC || hasOgg || hasMP4 || hasEBML || hasWAV || hasAIFF ||
		hasID3 || hasMPEG || hasADTS || hasWavPack || hasMonkey

	ext = strings.ToLower(strings.TrimSpace(ext))
	mime := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.Index(mime, ";"); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	switch ext {
	case ".flac":
		if !hasFLAC {
			return fmt.Errorf("%w: expected FLAC header", ErrOfflineCorruptAudio)
		}
	case ".ogg", ".opus":
		if !hasOgg {
			return fmt.Errorf("%w: expected Ogg/Opus header", ErrOfflineCorruptAudio)
		}
	case ".m4a":
		if !hasMP4 {
			return fmt.Errorf("%w: expected MP4/M4A ftyp header", ErrOfflineCorruptAudio)
		}
	case ".aac":
		if !hasMP4 && !hasADTS && !hasMPEG {
			return fmt.Errorf("%w: expected AAC/MP4 header", ErrOfflineCorruptAudio)
		}
	case ".mp3":
		if !hasID3 && !hasMPEG {
			return fmt.Errorf("%w: expected MP3 header", ErrOfflineCorruptAudio)
		}
	case ".wav":
		if !hasWAV {
			return fmt.Errorf("%w: expected WAV header", ErrOfflineCorruptAudio)
		}
	case ".aif", ".aiff":
		if !hasAIFF {
			return fmt.Errorf("%w: expected AIFF header", ErrOfflineCorruptAudio)
		}
	case ".webm":
		if !hasEBML {
			return fmt.Errorf("%w: expected WebM/EBML header", ErrOfflineCorruptAudio)
		}
	case ".audio", "":
		switch {
		case strings.Contains(mime, "flac"):
			if !hasFLAC {
				return fmt.Errorf("%w: expected FLAC header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "ogg"), strings.Contains(mime, "opus"):
			if !hasOgg {
				return fmt.Errorf("%w: expected Ogg/Opus header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "mp4"), strings.Contains(mime, "m4a"):
			if !hasMP4 {
				return fmt.Errorf("%w: expected MP4/M4A header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "webm"):
			if !hasEBML {
				return fmt.Errorf("%w: expected WebM/EBML header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "wav"):
			if !hasWAV {
				return fmt.Errorf("%w: expected WAV header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "aiff"):
			if !hasAIFF {
				return fmt.Errorf("%w: expected AIFF header", ErrOfflineCorruptAudio)
			}
		case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
			if !hasID3 && !hasMPEG {
				return fmt.Errorf("%w: expected MP3 header", ErrOfflineCorruptAudio)
			}
		default:
			if !hasAnyKnown {
				return fmt.Errorf("%w: unrecognized audio container header", ErrOfflineCorruptAudio)
			}
		}
	default:
		if !hasAnyKnown {
			return fmt.Errorf("%w: unrecognized audio container header", ErrOfflineCorruptAudio)
		}
	}
	return nil
}

func hasMPEGFrameSync(header []byte) bool {
	for i := 0; i+3 < len(header); i++ {
		if header[i] != 0xFF {
			continue
		}
		b1, b2 := header[i+1], header[i+2]
		if b1&0xE0 != 0xE0 {
			continue
		}
		// version bits 01 are reserved; layer bits 00 are reserved.
		if b1&0x18 == 0x08 || b1&0x06 == 0x00 {
			continue
		}
		bitrate := (b2 >> 4) & 0x0F
		sampleRate := (b2 >> 2) & 0x03
		if bitrate == 0 || bitrate == 0x0F || sampleRate == 0x03 {
			continue
		}
		return true
	}
	return false
}

func hasADTSFrameSync(header []byte) bool {
	for i := 0; i+6 < len(header); i++ {
		if header[i] != 0xFF {
			continue
		}
		if header[i+1]&0xF6 != 0xF0 {
			continue
		}
		// ADTS frame length (13 bits across bytes 3..5) must be plausible.
		frameLen := (int(header[i+3]&0x03) << 11) | (int(header[i+4]) << 3) | int(header[i+5]>>5)
		if frameLen >= 7 {
			return true
		}
	}
	return false
}

func reuseExistingOfflineAudio(destPath string, incomingExpected int64) (int64, bool) {
	if incomingExpected <= 0 {
		return 0, false
	}
	info, err := os.Stat(destPath)
	if err != nil || info.IsDir() || info.Size() <= incomingExpected {
		return 0, false
	}
	if err := validateOfflineAudioFile(destPath, strings.ToLower(filepath.Ext(destPath)), ""); err != nil {
		return 0, false
	}
	return info.Size(), true
}
func (m *OfflinePinManager) emitProgress(ev OfflineProgressEvent) {
	if m.emit == nil {
		return
	}
	// Non-blocking best-effort delivery.
	m.emit("offline.progress", ev)
}

func copyFileAtomic(srcPath, destPath string) (int64, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return 0, fmt.Errorf("open source file: %w", err)
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, fmt.Errorf("create destination dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(destPath), "offline-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create temp copy file: %w", err)
	}
	tmpPath := tmpFile.Name()

	written, err := io.Copy(tmpFile, in)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("copy offline audio: %w", err)
	}
	if written == 0 {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return 0, errors.New("source audio file was empty")
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("close copied offline audio: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("rename copied offline audio: %w", err)
	}
	return written, nil
}

func offlineSafeFilename(trackKey string) string {
	sum := sha256.Sum256([]byte(trackKey))
	prefix := sanitizeFilename(trackKey)
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(sum[:8]))
}

func inferAudioExt(fileName, streamURL string) string {
	for _, candidate := range []string{fileName, streamURL} {
		ext := strings.ToLower(filepath.Ext(strings.TrimSpace(candidate)))
		switch ext {
		case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".aac", ".wav":
			return ext
		}
	}
	return ".audio"
}

func findBestStagedAudioFile(dir, wantFileName, wantTitle string) string {
	var best string
	wantBase := strings.ToLower(strings.TrimSpace(filepath.Base(wantFileName)))
	wantTitleLow := strings.ToLower(strings.TrimSpace(wantTitle))
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		switch ext {
		case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".aac", ".wav":
		default:
			return nil
		}
		if best == "" {
			best = path
		}
		lowName := strings.ToLower(d.Name())
		if wantBase != "" && lowName == wantBase {
			best = path
			return filepath.SkipAll
		}
		if wantTitleLow != "" && strings.Contains(lowName, wantTitleLow) {
			best = path
		}
		return nil
	})
	return best
}

// isPathWithinDir verifies targetPath strictly resides inside baseDir (after resolving symlinks on existing paths).
func isPathWithinDir(baseDir, targetPath string) bool {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(targetPath) == "" {
		return false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return false
	}
	if realBase, err := filepath.EvalSymlinks(absBase); err == nil {
		absBase = realBase
	}
	if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = realTarget
	} else if realParent, pErr := filepath.EvalSymlinks(filepath.Dir(absTarget)); pErr == nil {
		absTarget = filepath.Join(realParent, filepath.Base(absTarget))
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
