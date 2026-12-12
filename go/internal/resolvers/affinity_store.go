package resolvers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// SourceAffinityStore persists the original provider of a track across cache
// and offline transitions.
type SourceAffinityStore interface {
	SetTrackSourceAffinity(ctx context.Context, trackKey, affinityJSON string) error
	TrackSourceAffinity(ctx context.Context, trackKey string) (string, bool, error)
}

// SetSourceAffinityStore attaches the durable per-track affinity store.
func (r *StreamResolver) SetSourceAffinityStore(store SourceAffinityStore) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.affinityStore = store
	r.mu.Unlock()
}

// TrackAffinityKey is the stable identity used by the affinity store.
func TrackAffinityKey(track metadata.TrackMeta) string {
	return prefetchTrackKey(track)
}

// AffinityFromCandidate projects a playable candidate into a stored affinity.
// Local/library candidates return nil so they cannot overwrite an original
// YouTube/torrent/archive provider.
func AffinityFromCandidate(c StreamCandidate) *SourceAffinity {
	kind := ""
	switch {
	case c.ProviderKind == ProviderKindYouTubeMusic || c.Delivery == DeliveryYouTubeMusic:
		kind = "youtube_music"
	case c.Delivery == DeliveryArchive:
		kind = "archive"
	case c.DebridProviderName != "":
		kind = "debrid_cached"
	case c.InfoHash != "":
		kind = "public_swarm"
	default:
		return nil
	}
	aff := &SourceAffinity{
		Kind:             kind,
		ProviderID:       c.ProviderID,
		ProviderKind:     c.ProviderKind,
		ProviderName:     c.ProviderName,
		InfoHash:         c.InfoHash,
		MagnetURI:        c.MagnetURI,
		ReleaseTitle:     c.ReleaseTitle,
		ArchiveID:        c.ArchiveIdentifier,
		ArchiveFile:      c.ArchiveFileName,
		YouTubeAlbumID:   c.YouTubeAlbumID,
		DebridProviderID: c.DebridProviderID,
		DebridProvider:   c.DebridProviderName,
	}
	if c.FileIndex != nil {
		aff.FileIndex = int(*c.FileIndex)
	}
	return aff
}

// StoreTrackAffinity persists a candidate's original source for a track.
func (r *StreamResolver) StoreTrackAffinity(ctx context.Context, track metadata.TrackMeta, candidate StreamCandidate) {
	if r == nil || ctx == nil {
		return
	}
	aff := AffinityFromCandidate(candidate)
	if aff == nil {
		return
	}
	r.mu.RLock()
	store := r.affinityStore
	r.mu.RUnlock()
	if store == nil {
		return
	}
	raw, err := json.Marshal(aff)
	if err != nil {
		return
	}
	_ = store.SetTrackSourceAffinity(ctx, TrackAffinityKey(track), string(raw))
}

// StoredTrackAffinity returns the persisted affinity for a track, if any.
func (r *StreamResolver) StoredTrackAffinity(ctx context.Context, track metadata.TrackMeta) *SourceAffinity {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	store := r.affinityStore
	r.mu.RUnlock()
	if store == nil {
		return nil
	}
	raw, ok, err := store.TrackSourceAffinity(ctx, TrackAffinityKey(track))
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var aff SourceAffinity
	if json.Unmarshal([]byte(raw), &aff) != nil || strings.TrimSpace(aff.Kind) == "" {
		return nil
	}
	return &aff
}
