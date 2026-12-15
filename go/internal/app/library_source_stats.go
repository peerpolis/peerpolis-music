package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 89: redacted Library Sources & Quality analytics.
//
// The response is an explicit allow-list. No filesystem paths, stream URLs,
// magnets, trackers, tokens, signed links or raw info hashes can be emitted.

type LibrarySourceStatsRequest struct {
	Sort string `json:"sort,omitempty"`
}

type LibrarySourceStatRow struct {
	SourceKey         string  `json:"source_key"`
	ProviderKind      string  `json:"provider_kind"`
	ProviderName      string  `json:"provider_name"`
	Delivery          string  `json:"delivery"`
	DisplayLabel      string  `json:"display_label"`
	TracksInLibrary   int     `json:"tracks_in_library"`
	LibrarySharePct   float64 `json:"library_share_pct"`
	TotalBytes        uint64  `json:"total_bytes"`
	DownloadAttempts  int     `json:"download_attempts"`
	DownloadSuccesses int     `json:"download_successes"`
	DownloadFailures  int     `json:"download_failures"`
	SuccessRatePct    float64 `json:"success_rate_pct"`
	LosslessTracks    int     `json:"lossless_tracks"`
	LossyTracks       int     `json:"lossy_tracks"`
	LosslessPct       float64 `json:"lossless_pct"`
	HiResTracks       int     `json:"hi_res_tracks"`
	AvgBitrateKbps    int     `json:"avg_bitrate_kbps"`
	DominantCodec     string  `json:"dominant_codec"`
	SeedingTracks     int     `json:"seeding_tracks"`
	UploadedBytes     uint64  `json:"uploaded_bytes"`
}

type LibrarySourceStatsResponse struct {
	DaemonSeedingSupported  bool                   `json:"daemon_seeding_supported"`
	TotalTracks             int                    `json:"total_tracks"`
	TotalBytes              uint64                 `json:"total_bytes"`
	KnownProvenanceTracks   int                    `json:"known_provenance_tracks"`
	UnknownProvenanceTracks int                    `json:"unknown_provenance_tracks"`
	TotalSeedingTracks      int                    `json:"total_seeding_tracks"`
	TotalUploadedBytes      uint64                 `json:"total_uploaded_bytes"`
	Sources                 []LibrarySourceStatRow `json:"sources"`
}

type librarySourceStatsAcc struct {
	key                string
	providerKind       string
	providerName       string
	delivery           string
	debridProvider     string
	displayLabel       string
	tracks             int
	totalBytes         uint64
	lossless           int
	lossy              int
	hires              int
	bitrateSum         uint64
	bitrateWeight      uint64
	codecCounts        map[string]int
	attempts           int
	successes          int
	failures           int
	seedingTracks      int
	uploadedBytes      uint64
	avgBitrateOverride int
}

type librarySourceStatsTrack struct {
	key           string
	sizeBytes     uint64
	prov          library.OfflinePinProvenance
	quality       library.OfflineAudioQuality
	seedingActive bool
	uploadedBytes uint64
	seedLinks     uint32
}

func round1(v float64) float64 {
	if v <= 0 {
		return 0
	}
	return float64(int(v*10+0.5)) / 10
}

func sourceSlug(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func isUnknownStatsProvenance(prov library.OfflinePinProvenance) bool {
	prov = library.NormalizeOfflineProvenance(prov)
	if prov.ProviderKind == "" || prov.ProviderKind == "local" {
		return true
	}
	if prov.ProviderName == "" {
		return true
	}
	if library.IsGenericProvenanceName(prov.ProviderName) {
		return true
	}
	return false
}

func normalizeStatsProvenance(prov library.OfflinePinProvenance) (library.OfflinePinProvenance, bool) {
	prov = library.NormalizeOfflineProvenance(prov)
	if isUnknownStatsProvenance(prov) {
		return library.OfflinePinProvenance{}, false
	}
	return prov, true
}

func sourceKeyForStats(prov library.OfflinePinProvenance) string {
	prov, known := normalizeStatsProvenance(prov)
	if !known {
		return "unknown"
	}
	slugSource := prov.ProviderName
	if prov.ProviderKind == "debrid" && prov.DebridProvider != "" {
		slugSource = prov.DebridProvider
	}
	slug := sourceSlug(slugSource)
	if slug == "" {
		slug = sourceSlug(prov.ProviderKind)
	}
	if slug == "" {
		return "unknown"
	}
	return prov.ProviderKind + ":" + slug
}

func displayLabelForStats(prov library.OfflinePinProvenance) string {
	prov, known := normalizeStatsProvenance(prov)
	if !known {
		return "Unknown / Legacy Import"
	}
	name := prov.ProviderName
	switch prov.ProviderKind {
	case "torznab":
		if !library.IsGenericProvenanceName(name) {
			return "BitTorrent • " + name
		}
		return "BitTorrent"
	case "debrid":
		if prov.DebridProvider != "" {
			if name != "" && !strings.EqualFold(name, prov.DebridProvider) && !library.IsGenericProvenanceName(name) {
				return name + " • " + prov.DebridProvider
			}
			return prov.DebridProvider
		}
		if !library.IsGenericProvenanceName(name) {
			return name
		}
		return "Debrid"
	case "archive_org":
		return "Internet Archive"
	case "youtube_music":
		return "YouTube Music"
	case "peerpolis":
		if !library.IsGenericProvenanceName(name) {
			return "PeerPolis • " + name
		}
		return "PeerPolis"
	case "http_addon", "subprocess_plugin":
		if !library.IsGenericProvenanceName(name) {
			return name
		}
		return "Addon"
	default:
		if !library.IsGenericProvenanceName(name) {
			return name
		}
		return "Unknown / Legacy Import"
	}
}

// handleLibrarySourceStats implements the library.sources.stats command.
func (r *Router) handleLibrarySourceStats(ctx context.Context, reqJSON []byte) []byte {
	sortBy := ""
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		var req LibrarySourceStatsRequest
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.sources.stats request."))
		}
		sortBy = strings.ToLower(strings.TrimSpace(req.Sort))
		switch sortBy {
		case "", "tracks", "success_rate", "quality", "shared":
		default:
			return EncodeErrorCode("invalid_argument", errors.New("Unsupported sort option."))
		}
	}
	resp, err := r.buildLibrarySourceStatsWithSort(ctx, sortBy)
	if err != nil {
		return EncodeErrorCode("internal", errors.New("Could not compute Library Sources & Quality."))
	}
	return EncodeOK(resp)
}

// buildLibrarySourceStatsWithSort wires the concrete generated protobuf type
// and finalizes/sorts source rows.
func (r *Router) buildLibrarySourceStatsWithSort(ctx context.Context, sortBy string) (LibrarySourceStatsResponse, error) {
	var (
		daemonSupported bool
		coreSnap        *coreSourceStatsSnapshot
	)
	if r != nil && r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary() {
		resp, err := r.daemonClient.GetLibrarySourceStats(ctx)
		if err == nil && resp != nil {
			daemonSupported = true
			coreSnap = &coreSourceStatsSnapshot{
				totalTracks:             resp.GetTotalTracks(),
				totalBytes:              resp.GetTotalBytes(),
				knownProvenanceTracks:   resp.GetKnownProvenanceTracks(),
				unknownProvenanceTracks: resp.GetUnknownProvenanceTracks(),
				totalSeedingTracks:      resp.GetTotalSeedingTracks(),
				totalUploadedBytes:      resp.GetTotalUploadedBytes(),
			}
			for _, src := range resp.GetSources() {
				if src == nil {
					continue
				}
				coreSnap.sources = append(coreSnap.sources, coreSourceStatEntry{
					providerKind: src.GetProviderKind(), providerName: src.GetProviderName(),
					delivery: src.GetDelivery(), debridProvider: src.GetDebridProvider(),
					trackCount: src.GetTrackCount(), totalBytes: src.GetTotalBytes(),
					losslessTracks: src.GetLosslessTracks(), lossyTracks: src.GetLossyTracks(),
					hiResTracks: src.GetHiResTracks(), avgBitrateKbps: src.GetAvgBitrateKbps(),
					dominantCodec: src.GetDominantCodec(), seedingTracks: src.GetSeedingTracks(),
					uploadedBytes: src.GetUploadedBytes(),
				})
			}
		} else if err != nil {
			if _, unsupported := daemon.IsFeatureUnsupported(err); !unsupported {
				r.logDebug("library source stats unavailable", err)
			}
		}
	}
	return r.aggregateLibrarySourceStats(ctx, sortBy, daemonSupported, coreSnap)
}

type coreSourceStatEntry struct {
	providerKind, providerName, delivery, debridProvider             string
	trackCount, totalBytes, losslessTracks, lossyTracks, hiResTracks uint64
	avgBitrateKbps                                                   uint32
	dominantCodec                                                    string
	seedingTracks, uploadedBytes                                     uint64
}

type coreSourceStatsSnapshot struct {
	totalTracks, totalBytes, knownProvenanceTracks, unknownProvenanceTracks uint64
	totalSeedingTracks, totalUploadedBytes                                  uint64
	sources                                                                 []coreSourceStatEntry
}

func (r *Router) logDebug(msg string, err error) {
	if r != nil && r.logger != nil {
		r.logger.Debug(msg, "error", err)
	}
}

func (r *Router) aggregateLibrarySourceStats(ctx context.Context, sortBy string, daemonSupported bool, coreSnap *coreSourceStatsSnapshot) (LibrarySourceStatsResponse, error) {
	resp := LibrarySourceStatsResponse{DaemonSeedingSupported: daemonSupported, Sources: []LibrarySourceStatRow{}}
	accs := make(map[string]*librarySourceStatsAcc)
	getAcc := func(prov library.OfflinePinProvenance) (*librarySourceStatsAcc, bool) {
		norm, known := normalizeStatsProvenance(prov)
		key := "unknown"
		if known {
			key = sourceKeyForStats(norm)
		}
		acc := accs[key]
		if acc == nil {
			acc = &librarySourceStatsAcc{key: key, codecCounts: map[string]int{}}
			if known {
				acc.providerKind = norm.ProviderKind
				acc.providerName = norm.ProviderName
				acc.delivery = norm.Delivery
				acc.debridProvider = norm.DebridProvider
				acc.displayLabel = displayLabelForStats(norm)
			} else {
				acc.displayLabel = "Unknown / Legacy Import"
			}
			accs[key] = acc
		} else if known && acc.providerName == "" {
			acc.providerKind = norm.ProviderKind
			acc.providerName = norm.ProviderName
			acc.delivery = norm.Delivery
			acc.debridProvider = norm.DebridProvider
			acc.displayLabel = displayLabelForStats(norm)
		}
		return acc, known
	}
	addTrack := func(t librarySourceStatsTrack) bool {
		acc, known := getAcc(t.prov)
		acc.tracks++
		acc.totalBytes += t.sizeBytes
		q := library.NormalizeOfflineAudioQuality(t.quality)
		codec := strings.ToUpper(strings.TrimSpace(q.Codec))
		if codec != "" {
			acc.codecCounts[codec]++
		}
		if library.IsLosslessCodec(codec) {
			acc.lossless++
			if q.SampleRateHz > 48000 || q.BitDepth > 16 {
				acc.hires++
			}
		} else {
			acc.lossy++
		}
		if q.BitrateKbps > 0 {
			acc.bitrateSum += uint64(q.BitrateKbps)
			acc.bitrateWeight++
		}
		if t.seedingActive {
			acc.seedingTracks++
		}
		acc.uploadedBytes += t.uploadedBytes
		return known
	}

	var totalTracks, knownTracks, unknownTracks, totalSeeding int
	var totalBytes, totalUploaded uint64
	daemonConnected := r != nil && r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary()

	if daemonSupported && coreSnap != nil {
		totalTracks = int(coreSnap.totalTracks)
		totalBytes = coreSnap.totalBytes
		knownTracks = int(coreSnap.knownProvenanceTracks)
		unknownTracks = int(coreSnap.unknownProvenanceTracks)
		totalSeeding = int(coreSnap.totalSeedingTracks)
		totalUploaded = coreSnap.totalUploadedBytes
		for _, entry := range coreSnap.sources {
			prov := library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
				ProviderKind: entry.providerKind, ProviderName: entry.providerName,
				Delivery: entry.delivery, DebridProvider: entry.debridProvider,
			})
			norm, known := normalizeStatsProvenance(prov)
			key := "unknown"
			if known {
				key = sourceKeyForStats(norm)
			}
			acc := accs[key]
			if acc == nil {
				acc = &librarySourceStatsAcc{key: key, codecCounts: map[string]int{}}
				if known {
					acc.providerKind = norm.ProviderKind
					acc.providerName = norm.ProviderName
					acc.delivery = norm.Delivery
					acc.debridProvider = norm.DebridProvider
					acc.displayLabel = displayLabelForStats(norm)
				} else {
					acc.displayLabel = "Unknown / Legacy Import"
				}
				accs[key] = acc
			}
			count := int(entry.trackCount)
			acc.tracks += count
			acc.totalBytes += entry.totalBytes
			acc.lossless += int(entry.losslessTracks)
			acc.lossy += int(entry.lossyTracks)
			acc.hires += int(entry.hiResTracks)
			if br := int(entry.avgBitrateKbps); br > 0 && count > 0 {
				acc.bitrateSum += uint64(br) * uint64(count)
				acc.bitrateWeight += uint64(count)
				acc.avgBitrateOverride = br
			}
			if codec := strings.ToUpper(strings.TrimSpace(entry.dominantCodec)); codec != "" && count > 0 {
				acc.codecCounts[codec] += count
			}
			acc.seedingTracks += int(entry.seedingTracks)
			acc.uploadedBytes += entry.uploadedBytes
		}
		// Client-only local pins without a canonical content id are not part
		// of Core GetLibrarySourceStats; add them once.
		if r != nil && r.offlineStore != nil {
			pins, err := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
			if err != nil {
				return resp, err
			}
			seenLocal := map[string]bool{}
			for _, pin := range pins {
				if strings.TrimSpace(pin.ContentID) != "" {
					continue
				}
				tk := strings.ToLower(strings.TrimSpace(pin.TrackKey))
				if tk == "" {
					tk = strings.TrimSpace(pin.PinID)
				}
				key := "localpin:" + tk
				if seenLocal[key] {
					continue
				}
				seenLocal[key] = true
				t := pinToStatsTrack(pin)
				if addTrack(t) {
					knownTracks++
				} else {
					unknownTracks++
				}
				totalTracks++
				totalBytes += t.sizeBytes
			}
		}
	} else if daemonConnected {
		seen := map[string]librarySourceStatsTrack{}
		if pinsResp, err := r.daemonClient.ListLibraryPins(ctx, "", "", 500); err == nil && pinsResp != nil {
			for _, pin := range pinsResp.GetPins() {
				if pin == nil || pin.GetItem() == nil {
					continue
				}
				it := pin.GetItem()
				if !strings.EqualFold(strings.TrimSpace(it.GetState()), "present") && strings.TrimSpace(it.GetState()) != "" {
					continue
				}
				info := library.ProvenanceFromDaemonItem(it)
				key := strings.ToLower(strings.TrimSpace(it.GetContentId()))
				if key == "" {
					key = "daemonlib:" + strings.TrimSpace(pin.GetPinId())
				}
				seen[key] = librarySourceStatsTrack{
					key: key, sizeBytes: it.GetSizeBytes(), prov: info.Provenance,
					quality: info.Quality, seedingActive: it.GetSeedingActive(),
					uploadedBytes: it.GetUploadedBytes(), seedLinks: it.GetSeedLinksCount(),
				}
			}
		}
		if r.offlineStore != nil {
			pins, err := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
			if err != nil {
				return resp, err
			}
			for _, pin := range pins {
				key := strings.ToLower(strings.TrimSpace(pin.ContentID))
				if key == "" {
					tk := strings.ToLower(strings.TrimSpace(pin.TrackKey))
					if tk == "" {
						tk = strings.TrimSpace(pin.PinID)
					}
					key = "track:" + tk
				}
				prov := pinProvenance(pin)
				q := pinQuality(pin)
				if prev, ok := seen[key]; ok {
					if _, known := normalizeStatsProvenance(prov); known {
						prev.prov = prov
					}
					if q.Codec != "" || q.BitrateKbps > 0 || q.SampleRateHz > 0 || q.BitDepth > 0 || q.Channels > 0 {
						prev.quality = library.MergeOfflineAudioQuality(prev.quality, q)
					}
					if prev.sizeBytes == 0 && pin.SizeBytes > 0 {
						prev.sizeBytes = uint64(pin.SizeBytes)
					}
					seen[key] = prev
				} else {
					seen[key] = librarySourceStatsTrack{
						key: key, sizeBytes: uint64(maxInt64Value(pin.SizeBytes, 0)),
						prov: prov, quality: q,
					}
				}
			}
		}
		for _, t := range seen {
			if addTrack(t) {
				knownTracks++
			} else {
				unknownTracks++
			}
			totalTracks++
			totalBytes += t.sizeBytes
			if t.seedingActive {
				totalSeeding++
			}
			totalUploaded += t.uploadedBytes
		}
	} else if r != nil && r.offlineStore != nil {
		pins, err := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
		if err != nil {
			return resp, err
		}
		seen := map[string]librarySourceStatsTrack{}
		for _, pin := range pins {
			key := strings.ToLower(strings.TrimSpace(pin.ContentID))
			if key == "" {
				tk := strings.ToLower(strings.TrimSpace(pin.TrackKey))
				if tk == "" {
					tk = strings.TrimSpace(pin.PinID)
				}
				key = "track:" + tk
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = pinToStatsTrack(pin)
		}
		for _, t := range seen {
			if addTrack(t) {
				knownTracks++
			} else {
				unknownTracks++
			}
			totalTracks++
			totalBytes += t.sizeBytes
		}
	}

	if r != nil && r.downloadsStore != nil {
		if rows, err := r.downloadsStore.SourceAttemptRows(ctx); err == nil {
			for _, row := range rows {
				prov, _ := library.ProvenanceFromDownloadSessionMetadata(
					row.ProviderName, row.ReleaseTitle, row.SourceCodec, row.SourceQuality,
					row.SourceTier, row.Visibility, row.TransferIDs, row.TrackLabel)
				norm, known := normalizeStatsProvenance(prov)
				if !known {
					continue
				}
				acc, _ := getAcc(norm)
				acc.successes += row.Successes
				acc.failures += row.Failures
				acc.attempts += row.Successes + row.Failures
			}
		}
	}

	rows := make([]LibrarySourceStatRow, 0, len(accs))
	for _, acc := range accs {
		row := LibrarySourceStatRow{
			SourceKey:         acc.key,
			ProviderKind:      acc.providerKind,
			ProviderName:      acc.providerName,
			Delivery:          acc.delivery,
			DisplayLabel:      acc.displayLabel,
			TracksInLibrary:   acc.tracks,
			TotalBytes:        acc.totalBytes,
			DownloadAttempts:  acc.attempts,
			DownloadSuccesses: acc.successes,
			DownloadFailures:  acc.failures,
			LosslessTracks:    acc.lossless,
			LossyTracks:       acc.lossy,
			HiResTracks:       acc.hires,
			SeedingTracks:     acc.seedingTracks,
			UploadedBytes:     acc.uploadedBytes,
		}
		if totalTracks > 0 {
			row.LibrarySharePct = round1(float64(acc.tracks) / float64(totalTracks) * 100)
		}
		if acc.attempts > 0 {
			row.SuccessRatePct = round1(float64(acc.successes) / float64(acc.attempts) * 100)
		}
		classified := acc.lossless + acc.lossy
		if classified > 0 {
			row.LosslessPct = round1(float64(acc.lossless) / float64(classified) * 100)
		}
		if acc.bitrateWeight > 0 {
			row.AvgBitrateKbps = int((acc.bitrateSum + acc.bitrateWeight/2) / acc.bitrateWeight)
		} else if acc.avgBitrateOverride > 0 {
			row.AvgBitrateKbps = acc.avgBitrateOverride
		}
		if codec := dominantCodecForStats(acc.codecCounts); codec != "" {
			row.DominantCodec = codec
		}
		// Ensure output strings are sanitized one final time.
		cleanProv := library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
			ProviderKind: acc.providerKind, ProviderName: acc.providerName,
			Delivery: acc.delivery, DebridProvider: acc.debridProvider,
		})
		if acc.key != "unknown" {
			row.ProviderKind = cleanProv.ProviderKind
			row.ProviderName = cleanProv.ProviderName
			row.Delivery = cleanProv.Delivery
		}
		rows = append(rows, row)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch sortBy {
		case "success_rate":
			if a.SuccessRatePct != b.SuccessRatePct {
				return a.SuccessRatePct > b.SuccessRatePct
			}
			if a.DownloadAttempts != b.DownloadAttempts {
				return a.DownloadAttempts > b.DownloadAttempts
			}
		case "quality":
			if a.LosslessPct != b.LosslessPct {
				return a.LosslessPct > b.LosslessPct
			}
			if a.AvgBitrateKbps != b.AvgBitrateKbps {
				return a.AvgBitrateKbps > b.AvgBitrateKbps
			}
		case "shared":
			if a.UploadedBytes != b.UploadedBytes {
				return a.UploadedBytes > b.UploadedBytes
			}
			if a.SeedingTracks != b.SeedingTracks {
				return a.SeedingTracks > b.SeedingTracks
			}
		default:
			if a.TracksInLibrary != b.TracksInLibrary {
				return a.TracksInLibrary > b.TracksInLibrary
			}
		}
		return a.SourceKey < b.SourceKey
	})

	resp.TotalTracks = totalTracks
	resp.TotalBytes = totalBytes
	resp.KnownProvenanceTracks = knownTracks
	resp.UnknownProvenanceTracks = unknownTracks
	resp.TotalSeedingTracks = totalSeeding
	resp.TotalUploadedBytes = totalUploaded
	resp.Sources = rows
	return resp, nil
}

func pinProvenance(pin library.OfflinePin) library.OfflinePinProvenance {
	return library.OfflinePinProvenance{
		ProviderKind: pin.OriginProviderKind, ProviderName: pin.OriginProviderName,
		Delivery: pin.OriginDelivery, DebridProvider: pin.OriginDebridProvider,
		SourceLabel: pin.OriginSourceLabel, ReleaseTitle: pin.OriginReleaseTitle,
		GroupName: pin.OriginGroupName,
	}
}

func pinQuality(pin library.OfflinePin) library.OfflineAudioQuality {
	return library.OfflineAudioQuality{
		Codec: pin.Codec, BitrateKbps: pin.BitrateKbps, SampleRateHz: pin.SampleRateHz,
		BitDepth: pin.BitDepth, Channels: pin.Channels,
	}
}

func pinToStatsTrack(pin library.OfflinePin) librarySourceStatsTrack {
	return librarySourceStatsTrack{
		key: strings.ToLower(strings.TrimSpace(pin.ContentID)), sizeBytes: uint64(maxInt64Value(pin.SizeBytes, 0)),
		prov: pinProvenance(pin), quality: pinQuality(pin),
	}
}

func dominantCodecForStats(counts map[string]int) string {
	best := ""
	bestN := 0
	for codec, n := range counts {
		if n > bestN || (n == bestN && (best == "" || codec < best)) {
			best, bestN = codec, n
		}
	}
	return best
}
