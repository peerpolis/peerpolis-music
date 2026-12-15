package resolvers

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// ErrTemporaryPreviewUnavailable reports that an ephemeral YouTube preview
// could not be produced (YouTube disabled/unavailable or no match). Callers
// fall back to the active album download candidate instead.
var ErrTemporaryPreviewUnavailable = errors.New("temporary YouTube preview unavailable")

// ResolveTemporaryYouTubePreview searches only YouTube Music and opens its
// loopback stream with TriggerAutoCache=false (UI M88 D6). It never touches
// offline pins, track source affinity, or the track source cache, and never
// cancels or mutates an active album download.
func (r *StreamResolver) ResolveTemporaryYouTubePreview(ctx context.Context, track metadata.TrackMeta) (*StreamCandidate, error) {
	if r == nil {
		return nil, ErrTemporaryPreviewUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.RLock()
	bridge := r.youtubeBridge
	effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
	r.mu.RUnlock()
	if effectiveOffline {
		return nil, ErrTemporaryPreviewUnavailable
	}
	if bridge == nil || !bridge.SupportsYouTube() {
		return nil, ErrTemporaryPreviewUnavailable
	}
	resolver := NewYouTubeResolver(bridge)
	cands, err := resolver.Resolve(ctx, track, ResolveOptions{})
	if err != nil || len(cands) == 0 {
		return nil, ErrTemporaryPreviewUnavailable
	}
	// Prefer the best-scored official/usable match from the YouTube results.
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	var chosen *StreamCandidate
	for i := range cands {
		if strings.TrimSpace(cands[i].YouTubeVideoID) == "" {
			continue
		}
		c := cands[i]
		c.Tier = TierExternal
		c.AvailabilityTier = metadata.AvailabilityExternal
		if strings.TrimSpace(c.Visibility) == "" {
			c.Visibility = "PUBLIC_OPEN"
		}
		if strings.TrimSpace(c.ProviderID) == "" {
			c.ProviderID = "youtube_music"
		}
		if strings.TrimSpace(c.ProviderKind) == "" {
			c.ProviderKind = ProviderKindYouTubeMusic
		}
		if strings.TrimSpace(c.ProviderName) == "" {
			c.ProviderName = "YouTube Music"
		}
		if strings.TrimSpace(c.Delivery) == "" {
			c.Delivery = DeliveryYouTubeMusic
		}
		chosen = &c
		break
	}
	if chosen == nil {
		return nil, ErrTemporaryPreviewUnavailable
	}
	// openSingleCandidate invokes OpenYouTubeStream with TriggerAutoCache=false.
	// Calling it directly avoids OpenBestCandidate's track-source-cache outcome
	// writes and any affinity side effects.
	opened, _, openErr := r.openSingleCandidate(ctx, *chosen, track, "", 1)
	if openErr != nil {
		return nil, ErrTemporaryPreviewUnavailable
	}
	cand := opened.Candidate
	cand.TemporaryPreview = true
	cand.TemporaryPreviewReason = "slow_album_download"
	cand.ActiveAlbumDownload = false
	cand.SameSourceAsDownload = false
	return &cand, nil
}
