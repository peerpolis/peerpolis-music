package library

import (
	"context"
	"errors"
	"strings"
)

// ErrAlbumWarmNoSource is returned by an album warm planner when the album resolution
// succeeded but produced no downloadable logical source. The manager maps it to the
// stable job failure reason "no_source" instead of the generic "source_resolve_failed".
var ErrAlbumWarmNoSource = errors.New("album warm: no downloadable source")

// AlbumSourceHint is the playback source identity captured from the UI and persisted on
// the durable album-cache job. It never contains URLs, magnets, trackers, tokens, signed
// links, or filesystem paths; only content identity plus human-readable projection fields.
type AlbumSourceHint struct {
	InfoHash     string
	InfoHashV2   string
	PiecesRoot   string
	GroupID      string
	Visibility   string
	Tier         int
	ReleaseTitle string
	ProviderKind string
	ExternalID   string
}

// NormalizeAlbumSourceHint trims the hint, lowercases/validates hex identities, clamps the
// tier to 0..4 and strips control characters from the display fields. Malformed identity
// fields are dropped instead of failing the caller.
func NormalizeAlbumSourceHint(hint AlbumSourceHint) AlbumSourceHint {
	out := AlbumSourceHint{
		InfoHash:     normalizeAlbumHintHex(hint.InfoHash, 40, 64),
		InfoHashV2:   normalizeAlbumHintHex(hint.InfoHashV2, 64),
		PiecesRoot:   normalizeAlbumHintHex(hint.PiecesRoot, 64),
		GroupID:      sanitizeAlbumHintText(hint.GroupID, 256),
		Visibility:   strings.ToUpper(sanitizeAlbumHintText(hint.Visibility, 64)),
		ReleaseTitle: sanitizeAlbumHintText(hint.ReleaseTitle, 512),
		ProviderKind: sanitizeAlbumHintText(hint.ProviderKind, 64),
		ExternalID:   sanitizeAlbumHintText(hint.ExternalID, 128),
	}
	if hint.Tier > 0 {
		out.Tier = hint.Tier
	}
	if out.Tier > 4 {
		out.Tier = 4
	}
	if !out.HasIdentity() {
		// Release/visibility/tier alone are not an identity: treat the hint as absent.
		return AlbumSourceHint{}
	}
	return out
}

// HasIdentity reports whether the hint carries at least one content identity field.
func (h AlbumSourceHint) HasIdentity() bool {
	return strings.TrimSpace(h.InfoHash) != "" ||
		strings.TrimSpace(h.InfoHashV2) != "" ||
		strings.TrimSpace(h.PiecesRoot) != "" ||
		strings.TrimSpace(h.GroupID) != "" ||
		(strings.TrimSpace(h.ProviderKind) != "" && strings.TrimSpace(h.ExternalID) != "")
}

// IsEmpty reports whether no identity field is present.
func (h AlbumSourceHint) IsEmpty() bool {
	return !h.HasIdentity()
}

func (h AlbumSourceHint) hashes() []string {
	out := make([]string, 0, 2)
	if v := strings.ToLower(strings.TrimSpace(h.InfoHash)); v != "" {
		out = append(out, v)
	}
	if v := strings.ToLower(strings.TrimSpace(h.InfoHashV2)); v != "" {
		out = append(out, v)
	}
	return out
}

// AlbumWarmPlanRequest is the immutable input of one album warm plan. The library package
// cannot import metadata (import cycle), so the request carries OfflineTrackSpec values and
// the app-side planner converts them to metadata.TrackMeta.
type AlbumWarmPlanRequest struct {
	AlbumKey   string
	AlbumMBID  string
	ArtistName string
	AlbumTitle string
	Tracks     []OfflineTrackSpec
	Hint       AlbumSourceHint
}

// AlbumWarmPinFunc pins one planned track in the daemon library. It returns
// ErrOfflineLibraryUnavailable when the daemon cannot serve the pin.
type AlbumWarmPinFunc func(ctx context.Context, spec OfflineTrackSpec, scopeType, scopeID string) (*OfflineLibraryItem, error)

// AlbumWarmTarget binds one canonical album track to the logical source snapshot that warmed it.
type AlbumWarmTarget struct {
	TrackKey  string
	SourceKey string
	InfoHash  string
	Open      OfflineSourceOpener
	// Pin, when set, pins the track in the daemon unified library (auto_cache)
	// instead of warming the daemon stream cache over HTTP.
	Pin AlbumWarmPinFunc
}

// AlbumWarmPlan is the immutable per-job warm snapshot. It carries no session token and no
// candidate-cache dependency, so session/TTL expiry cannot break a running job.
type AlbumWarmPlan struct {
	SourceKey        string
	SourceRelease    string
	SourceTier       int
	SourceVisibility string
	InfoHash         string
	Mixed            bool
	Targets          map[string]AlbumWarmTarget
	Unmatched        []string
}

// AlbumWarmPlanner plans one coherent album warm pass (implemented by the app package).
type AlbumWarmPlanner interface {
	PlanAlbumWarm(ctx context.Context, req AlbumWarmPlanRequest) (AlbumWarmPlan, error)
}

func normalizeAlbumHintHex(raw string, lengths ...int) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	for _, length := range lengths {
		if len(value) == length && isHexString(value) {
			return value
		}
	}
	return ""
}

func sanitizeAlbumHintText(raw string, max int) string {
	value := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	value = strings.TrimSpace(value)
	if max > 0 && len(value) > max {
		value = value[:max]
	}
	return value
}
