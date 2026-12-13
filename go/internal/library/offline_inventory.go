package library

import (
	"sort"
	"strings"
	"time"
)

// UI Milestone 75: one truthful vocabulary for offline availability.
//
// The client already stores several independent facts about a track (pin status,
// pin kind, the last daemon library observation, local mirror state). The
// inventory projection must collapse them into a single state without inventing
// evidence. The classifier below is the only place that decides which state
// wins, and it is shared with the existing `library.availability` projection.
const (
	// OfflineStateAvailableHere means a file was verified present on this device.
	OfflineStateAvailableHere = "available_here"
	// OfflineStateAvailableOnDevice means the connected remote daemon verified
	// its own copy present. It is never used for an unverifiable device.
	OfflineStateAvailableOnDevice = "available_on_device"
	// OfflineStatePending means a download is queued or moving.
	OfflineStatePending = "pending"
	// OfflineStatePaused means the download is paused by the user.
	OfflineStatePaused = "paused"
	// OfflineStateMissing means presence was observed and failed.
	OfflineStateMissing = "missing"
	// OfflineStateStale means the last observation is older than OfflineStaleAfter
	// and could not be confirmed by a live source this request.
	OfflineStateStale = "stale"
	// OfflineStateUnknown means no observation exists.
	OfflineStateUnknown = "unknown"
)

// OfflineStaleAfter is how long a verification stays trustworthy without a
// fresh confirmation. It is intentionally generous: a stale badge is better
// than a hidden row.
const OfflineStaleAfter = 7 * 24 * time.Hour

// Reasons are stable machine labels consumed by QML for copy selection.
const (
	OfflineReasonObservedMissing   = "observed_missing"
	OfflineReasonMirrorMissing     = "mirror_missing"
	OfflineReasonMirrorCorrupt     = "mirror_corrupt"
	OfflineReasonMirrorEvicted     = "mirror_evicted"
	OfflineReasonDaemonMissing     = "daemon_missing"
	OfflineReasonDaemonStaging     = "daemon_staging"
	OfflineReasonFileUnreadable    = "file_unreadable"
	OfflineReasonDownloading       = "downloading"
	OfflineReasonQueued            = "queued"
	OfflineReasonPaused            = "paused"
	OfflineReasonDownloadFailed    = "download_failed"
	OfflineReasonDeliberatePin     = "deliberate_pin"
	OfflineReasonAutoCache         = "auto_cache"
	OfflineReasonPrefetch          = "prefetch"
	OfflineReasonDaemonLibrary     = "daemon_library"
	OfflineReasonMirror            = "mirror"
	OfflineReasonRemoteDaemonPin   = "remote_daemon_pin"
	OfflineReasonVerificationOld   = "verification_expired"
	OfflineReasonNeverObserved     = "never_observed"
	OfflineReasonDaemonUnreachable = "daemon_unreachable"
)

// OfflineEvidence is the raw, already-collected evidence for one candidate file.
// It never carries a path: callers must resolve presence themselves and pass
// only booleans/observed states.
type OfflineEvidence struct {
	// PinStatus is pending|downloading|pinned|error ("" when there is no pin).
	PinStatus string
	// PinKind is deliberate|auto_cache|prefetch ("" when there is no pin).
	PinKind string
	// Paused reports a paused download scope/session for this track.
	Paused bool
	// LibraryState is the last daemon observation: present|missing|staging|"".
	LibraryState string
	// MirrorState is the local mirror row state: present|missing|corrupt|evicted|"".
	MirrorState string
	// DaemonState is the state the connected daemon reports this request:
	// present|missing|staging|"". Empty means "not observed this request".
	DaemonState string
	// DaemonRemote reports that the connected daemon runs on another device.
	DaemonRemote bool
	// LocalFileKnown reports that the caller inspected the local file.
	LocalFileKnown bool
	// LocalFilePresent is the result of that inspection (size > 0, not a dir).
	LocalFilePresent bool
	// VerifiedAt is the last time presence was observed (zero = never observed).
	VerifiedAt time.Time
}

// ClassifyOfflineState returns the winning availability state and a stable
// reason. Precedence: missing evidence > active work > available > stale >
// unknown. "Available" always requires positive evidence; absence of evidence
// is never treated as availability.
func ClassifyOfflineState(ev OfflineEvidence, now time.Time) (string, string) {
	libState := strings.ToLower(strings.TrimSpace(ev.LibraryState))
	mirrorState := strings.ToLower(strings.TrimSpace(ev.MirrorState))
	daemonState := strings.ToLower(strings.TrimSpace(ev.DaemonState))
	pinKind := NormalizePinKind(ev.PinKind)

	// 1. Observed absence wins: it is the only hard evidence about a file.
	switch libState {
	case "missing":
		return OfflineStateMissing, OfflineReasonObservedMissing
	case "staging":
		return OfflineStateMissing, OfflineReasonDaemonStaging
	}
	switch mirrorState {
	case "missing":
		return OfflineStateMissing, OfflineReasonMirrorMissing
	case "corrupt":
		return OfflineStateMissing, OfflineReasonMirrorCorrupt
	case "evicted":
		return OfflineStateMissing, OfflineReasonMirrorEvicted
	}
	switch daemonState {
	case "missing":
		return OfflineStateMissing, OfflineReasonDaemonMissing
	case "staging":
		return OfflineStateMissing, OfflineReasonDaemonStaging
	}
	if ev.LocalFileKnown && !ev.LocalFilePresent {
		return OfflineStateMissing, OfflineReasonFileUnreadable
	}

	// 2. Active work. A paused job is not moving, even if its row is still
	// "pending", so the explicit pause wins over the raw status.
	if ev.Paused {
		return OfflineStatePaused, OfflineReasonPaused
	}
	switch strings.ToLower(strings.TrimSpace(ev.PinStatus)) {
	case OfflineStatusPending:
		return OfflineStatePending, OfflineReasonQueued
	case OfflineStatusDownloading:
		return OfflineStatePending, OfflineReasonDownloading
	case OfflineStatusError:
		return OfflineStateMissing, OfflineReasonDownloadFailed
	}

	// 3. Positive presence on this device.
	if libState == "present" || mirrorState == "present" ||
		(ev.LocalFileKnown && ev.LocalFilePresent) ||
		(daemonState == "present" && !ev.DaemonRemote) {
		switch {
		case pinKind == PinKindAutoCache:
			return OfflineStateAvailableHere, OfflineReasonAutoCache
		case pinKind == PinKindPrefetch:
			return OfflineStateAvailableHere, OfflineReasonPrefetch
		case libState == "present" || ev.LocalFileKnown:
			return OfflineStateAvailableHere, OfflineReasonDeliberatePin
		case mirrorState == "present":
			return OfflineStateAvailableHere, OfflineReasonMirror
		default:
			return OfflineStateAvailableHere, OfflineReasonDaemonLibrary
		}
	}

	// 4. Positive presence on the connected remote daemon only.
	if daemonState == "present" && ev.DaemonRemote {
		return OfflineStateAvailableOnDevice, OfflineReasonRemoteDaemonPin
	}

	// 5. Evidence exists but is too old to trust.
	if !ev.VerifiedAt.IsZero() && now.Sub(ev.VerifiedAt) > OfflineStaleAfter {
		return OfflineStateStale, OfflineReasonVerificationOld
	}

	return OfflineStateUnknown, OfflineReasonNeverObserved
}

// OfflineStateRank orders states for "best file wins" aggregation. Higher is
// better for the user; missing/unknown are the only states that never win.
func OfflineStateRank(state string) int {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case OfflineStateAvailableHere:
		return 6
	case OfflineStateAvailableOnDevice:
		return 5
	case OfflineStatePending:
		return 4
	case OfflineStatePaused:
		return 3
	case OfflineStateStale:
		return 2
	case OfflineStateMissing:
		return 1
	default:
		return 0
	}
}

// OfflineSortKey is the keyset cursor of the inventory projection. It mirrors
// the ORDER BY lower(artist), lower(title), track_key used by the store queries.
type OfflineSortKey struct {
	Artist   string
	Title    string
	TrackKey string
}

// IsZero reports whether the key is the beginning of the ordering.
func (k OfflineSortKey) IsZero() bool {
	return k.Artist == "" && k.Title == "" && k.TrackKey == ""
}

// OfflineSortKeyFor derives the cursor of one inventory group.
func OfflineSortKeyFor(artist, title, trackKey string) OfflineSortKey {
	return OfflineSortKey{
		Artist:   strings.ToLower(strings.TrimSpace(artist)),
		Title:    strings.ToLower(strings.TrimSpace(title)),
		TrackKey: strings.TrimSpace(trackKey),
	}
}

// Compare compares two cursors in the store ordering.
func (k OfflineSortKey) Compare(other OfflineSortKey) int {
	if c := strings.Compare(k.Artist, other.Artist); c != 0 {
		return c
	}
	if c := strings.Compare(k.Title, other.Title); c != 0 {
		return c
	}
	return strings.Compare(k.TrackKey, other.TrackKey)
}

// SortOfflineEntriesStable sorts entries by the projection ordering. It is used
// only by tests and by the merge helper, never on a user-facing hot path.
func SortOfflineEntriesStable(entries []OfflineSortKey) {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Compare(entries[j]) < 0 })
}
