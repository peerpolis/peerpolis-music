package resolvers

import (
	"context"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 89: resolver-side provenance helpers shared by external open,
// offline pin and daemon library candidates.

func provenanceFromStreamCandidate(c StreamCandidate) library.OfflinePinProvenance {
	kind := strings.TrimSpace(c.ProviderKind)
	name := strings.TrimSpace(c.ProviderName)
	delivery := strings.TrimSpace(c.Delivery)
	debrid := strings.TrimSpace(c.DebridProviderName)
	switch {
	case strings.EqualFold(kind, ProviderKindYouTubeMusic) || strings.EqualFold(delivery, DeliveryYouTubeMusic) ||
		strings.TrimSpace(c.YouTubeVideoID) != "":
		kind, delivery = ProviderKindYouTubeMusic, DeliveryYouTubeMusic
		if library.IsGenericProvenanceName(name) {
			name = "YouTube Music"
		}
	case strings.EqualFold(kind, ProviderKindArchive) || strings.EqualFold(delivery, DeliveryArchive) ||
		strings.TrimSpace(c.ArchiveIdentifier) != "":
		kind, delivery = ProviderKindArchive, DeliveryArchive
		if library.IsGenericProvenanceName(name) {
			name = "Internet Archive"
		}
	case strings.EqualFold(delivery, DeliveryDebrid) || debrid != "" || strings.EqualFold(kind, "debrid"):
		kind, delivery = "debrid", DeliveryDebrid
		if library.IsGenericProvenanceName(name) && debrid != "" {
			name = debrid
		}
	case strings.EqualFold(kind, "peerpolis") || strings.EqualFold(delivery, "peerpolis"):
		if kind == "" {
			kind = "peerpolis"
		}
		if library.IsGenericProvenanceName(name) && strings.TrimSpace(c.GroupName) != "" {
			name = c.GroupName
		}
	case strings.TrimSpace(c.InfoHash) != "" || strings.TrimSpace(c.InfoHashV2Hex) != "" ||
		strings.EqualFold(delivery, DeliverySwarm):
		if kind == "" {
			kind = ProviderKindTorznab
		}
		if delivery == "" {
			delivery = DeliverySwarm
		}
		if library.IsGenericProvenanceName(name) && !library.IsGenericProvenanceName(c.SourceLabel) {
			name = c.SourceLabel
		}
	}
	label := strings.TrimSpace(c.SourceLabel)
	if library.IsGenericProvenanceName(label) {
		label = ""
	}
	return library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		SourceLabel:    label,
		ReleaseTitle:   c.ReleaseTitle,
		GroupName:      c.GroupName,
		InfoHash:       firstNonEmpty(c.InfoHash, c.InfoHashV2Hex),
	})
}

func provenanceHintForCandidate(c StreamCandidate) *pbv1.LibraryProvenanceHint {
	prov := provenanceFromStreamCandidate(c)
	if prov.ProviderKind == "" && prov.ProviderName == "" && prov.DebridProvider == "" && prov.ReleaseTitle == "" {
		return nil
	}
	return &pbv1.LibraryProvenanceHint{
		ProviderKind:   prov.ProviderKind,
		ProviderName:   prov.ProviderName,
		Delivery:       prov.Delivery,
		DebridProvider: prov.DebridProvider,
		ReleaseTitle:   prov.ReleaseTitle,
	}
}

func provenanceFromAffinity(aff *SourceAffinity) (library.OfflinePinProvenance, bool) {
	if aff == nil {
		return library.OfflinePinProvenance{}, false
	}
	kind := strings.TrimSpace(aff.ProviderKind)
	name := strings.TrimSpace(aff.ProviderName)
	delivery := ""
	debrid := strings.TrimSpace(aff.DebridProvider)
	switch strings.ToLower(strings.TrimSpace(aff.Kind)) {
	case "youtube_music":
		kind, delivery = ProviderKindYouTubeMusic, DeliveryYouTubeMusic
		if name == "" {
			name = "YouTube Music"
		}
	case "archive":
		kind, delivery = ProviderKindArchive, DeliveryArchive
		if name == "" {
			name = "Internet Archive"
		}
	case "debrid", "debrid_cached":
		kind, delivery = "debrid", DeliveryDebrid
		if name == "" {
			name = debrid
		}
		if name == "" {
			name = "Debrid"
		}
		if debrid == "" {
			debrid = name
		}
	case "public_swarm", "torrent":
		if kind == "" {
			kind = ProviderKindTorznab
		}
		delivery = DeliverySwarm
		if name == "" {
			name = "BitTorrent"
		}
	case "peerpolis_group":
		kind, delivery = "peerpolis", "peerpolis"
		if name == "" {
			name = "PeerPolis Group"
		}
	}
	groupName := ""
	if strings.EqualFold(aff.Kind, "peerpolis_group") {
		groupName = name
	}
	prov := library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
		ProviderKind:   kind,
		ProviderName:   name,
		Delivery:       delivery,
		DebridProvider: debrid,
		ReleaseTitle:   aff.ReleaseTitle,
		GroupName:      groupName,
		InfoHash:       aff.InfoHash,
	})
	if prov.ProviderKind == "" && prov.ProviderName == "" {
		return library.OfflinePinProvenance{}, false
	}
	return prov, true
}

func applyProvenanceToCandidate(c *StreamCandidate, prov library.OfflinePinProvenance) {
	if c == nil {
		return
	}
	prov = library.NormalizeOfflineProvenance(prov)
	if prov.ProviderKind != "" {
		c.ProviderKind = prov.ProviderKind
	}
	if prov.ProviderName != "" {
		c.ProviderName = prov.ProviderName
	}
	if prov.Delivery != "" {
		c.Delivery = prov.Delivery
	}
	if prov.DebridProvider != "" {
		c.DebridProviderName = prov.DebridProvider
	}
	if prov.GroupName != "" {
		c.GroupName = prov.GroupName
	}
	if prov.ReleaseTitle != "" {
		c.ReleaseTitle = prov.ReleaseTitle
	}
	if prov.SourceLabel != "" {
		c.SourceLabel = prov.SourceLabel
	} else if c.SourceLabel == "" && prov.ProviderName != "" {
		c.SourceLabel = prov.ProviderName
	}
}

func provenanceFromPin(pin *library.OfflinePin) library.OfflinePinProvenance {
	if pin == nil {
		return library.OfflinePinProvenance{}
	}
	prov := library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
		ProviderKind:   pin.OriginProviderKind,
		ProviderName:   pin.OriginProviderName,
		Delivery:       pin.OriginDelivery,
		DebridProvider: pin.OriginDebridProvider,
		SourceLabel:    pin.OriginSourceLabel,
		ReleaseTitle:   pin.OriginReleaseTitle,
		GroupName:      pin.OriginGroupName,
		InfoHash:       pin.OriginInfoHash,
	})
	if prov.ProviderKind == "" && prov.ProviderName == "" {
		return library.OfflinePinProvenance{}
	}
	return prov
}

func applyUnknownPinProvenance(c *StreamCandidate, kind string) {
	if c == nil {
		return
	}
	if kind == "" {
		kind = "offline_pin"
	}
	c.ProviderKind = kind
	c.ProviderName = "Local Library (origin unknown)"
	c.SourceLabel = "Local Library (origin unknown)"
}

func (r *StreamResolver) offlineCandidateForPin(ctx context.Context, pin *library.OfflinePin, track metadata.TrackMeta) (StreamCandidate, bool) {
	cand, ok := offlineCandidateFromPin(pin)
	if !ok {
		return StreamCandidate{}, false
	}
	prov := provenanceFromPin(pin)
	if prov.ProviderKind == "" && prov.ProviderName == "" {
		if aff := r.StoredTrackAffinity(ctx, track); aff != nil {
			if affProv, found := provenanceFromAffinity(aff); found {
				prov = affProv
				applyProvenanceToCandidate(&cand, prov)
			}
		}
	}
	if prov.ProviderKind == "" && prov.ProviderName == "" {
		applyUnknownPinProvenance(&cand, "offline_pin")
	}
	r.attachPinSeedingStats(ctx, &cand, pin)
	return cand, true
}

func (r *StreamResolver) attachPinSeedingStats(ctx context.Context, cand *StreamCandidate, pin *library.OfflinePin) {
	if r == nil || cand == nil || pin == nil || strings.TrimSpace(pin.ContentID) == "" {
		return
	}
	if r.daemon == nil || !r.daemon.IsConnected() {
		return
	}
	libLookup, ok := r.daemon.(DaemonLibraryLookup)
	if !ok || !libLookup.SupportsLibrary() {
		return
	}
	resp, err := libLookup.ListLibraryPins(ctx, "", "", 500)
	if err != nil || resp == nil {
		return
	}
	want := strings.ToLower(strings.TrimSpace(pin.ContentID))
	for _, p := range resp.GetPins() {
		if p == nil || p.GetItem() == nil {
			continue
		}
		it := p.GetItem()
		if strings.ToLower(strings.TrimSpace(it.GetContentId())) != want {
			continue
		}
		cand.SeedingActive = it.GetSeedingActive()
		cand.UploadedBytes = it.GetUploadedBytes()
		cand.SeedLinksCount = it.GetSeedLinksCount()
		return
	}
}

func (r *StreamResolver) resolveOfflinePinnedCandidateForTrack(ctx context.Context, lookup OfflinePinLookup, track metadata.TrackMeta) (StreamCandidate, bool) {
	if lookup == nil {
		return StreamCandidate{}, false
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	pin, found, err := lookup.FindPinnedTrack(ctx, trackKey, track.RecordingMBID, track.ArtistName, track.Title)
	if err != nil || !found || pin == nil {
		return StreamCandidate{}, false
	}
	return r.offlineCandidateForPin(ctx, pin, track)
}

func (r *StreamResolver) resolvePreferredOfflineCandidateForTrack(ctx context.Context, lookup OfflinePinLookup, opts ResolveOptions, track metadata.TrackMeta) (StreamCandidate, bool) {
	preferred, ok := lookup.(PreferredOfflinePinLookup)
	if !ok {
		return StreamCandidate{}, false
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	if id := strings.TrimSpace(opts.PreferredPinID); id != "" {
		pin, found, err := preferred.FindPinnedTrackByID(ctx, id)
		if err == nil && found && pin != nil {
			if cand, built := r.offlineCandidateForPin(ctx, pin, track); built {
				return cand, true
			}
		}
	}
	if cid := strings.TrimSpace(opts.PreferredContentID); cid != "" {
		pin, found, err := preferred.FindPinnedTrackByContentID(ctx, cid, trackKey, track.RecordingMBID, track.ArtistName, track.Title)
		if err == nil && found && pin != nil {
			if cand, built := r.offlineCandidateForPin(ctx, pin, track); built {
				return cand, true
			}
		}
	}
	return StreamCandidate{}, false
}

func sanitizedResolverProviderName(raw string) string {
	return library.NormalizeOfflineProvenance(library.OfflinePinProvenance{ProviderName: raw}).ProviderName
}
