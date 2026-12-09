package resolvers

import (
	"context"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ResolveYouTubeAlbumSources queries Core M20.3's YouTube Music provider for an
// album release (with per-track fallback if album search returns no structured
// album) and maps matched tracks onto requested album tracks.
func ResolveYouTubeAlbumSources(
	ctx context.Context,
	bridge YouTubeBridge,
	artistName string,
	albumTitle string,
	tracks []metadata.TrackMeta,
) ([]AlbumSource, *YouTubeCapabilityError, error) {
	if bridge == nil || !bridge.SupportsYouTube() {
		return nil, nil, nil
	}
	artist := strings.TrimSpace(artistName)
	album := strings.TrimSpace(albumTitle)
	if len(tracks) == 0 {
		return nil, nil, nil
	}
	if artist == "" {
		artist = strings.TrimSpace(tracks[0].ArtistName)
	}
	if album == "" {
		album = strings.TrimSpace(tracks[0].AlbumTitle)
	}
	query := strings.TrimSpace(artist + " " + album)
	if query == "" {
		query = strings.TrimSpace(tracks[0].Title)
	}

	resp, err := bridge.SearchYouTube(ctx, &pbv1.SearchYouTubeRequest{
		Query:  query,
		Artist: artist,
		Album:  album,
		Kind:   pbv1.YouTubeSearchKind_YOUTUBE_SEARCH_KIND_ALBUM,
		Limit:  4,
	})
	if err != nil {
		if status.Code(err) == codes.FailedPrecondition {
			pResp, pErr := bridge.ProbeYouTube(ctx, &pbv1.ProbeYouTubeRequest{})
			if pErr == nil {
				st := YouTubeCapabilityStateString(pResp.GetState())
				if st == "disabled" || !pResp.GetEnabled() {
					return nil, nil, nil
				}
				return nil, &YouTubeCapabilityError{
					State: st,
					Code:  st,
					Msg:   SanitizeYouTubeErrorText(firstNonEmpty(pResp.GetMessage(), err.Error())),
				}, err
			}
		}
		ce := MapYouTubeGRPCError(err)
		return nil, ce, err
	}

	seenAlbums := make(map[string]bool)
	sources := make([]AlbumSource, 0, 2)

	for _, cand := range resp.GetCandidates() {
		if cand == nil || ctx.Err() != nil {
			break
		}
		albumID := strings.TrimSpace(cand.GetAlbumId())
		if albumID == "" || seenAlbums[albumID] {
			continue
		}
		seenAlbums[albumID] = true

		albResp, aerr := bridge.GetYouTubeAlbum(ctx, &pbv1.GetYouTubeAlbumRequest{AlbumId: albumID})
		if aerr != nil || albResp == nil || albResp.GetAlbum() == nil {
			continue
		}
		src := buildYouTubeAlbumSource(albResp.GetAlbum(), artist, album, tracks, cand.GetOfficialAlbum())
		if src.MatchedTracks > 0 {
			sources = append(sources, src)
		}
		if len(sources) >= 2 {
			break
		}
	}

	if len(sources) == 0 {
		// Fallback to bounded per-track YouTube Music search so live albums or
		// singles lacking a structured YouTube album ID still assemble a
		// downloadable source.
		if perTrackSrc, ok := buildYouTubePerTrackAlbumSource(ctx, bridge, artist, album, tracks); ok {
			sources = append(sources, perTrackSrc)
		}
	}
	return sources, nil, nil
}

func buildYouTubeAlbumSource(alb *pbv1.YouTubeAlbum, fallbackArtist, fallbackAlbum string, tracks []metadata.TrackMeta, officialHint bool) AlbumSource {
	trackCands := make(map[string]StreamCandidate, len(tracks))
	unmatched := make([]UnmatchedTrack, 0)
	var firstVideoID string
	usedVideos := make(map[string]bool, len(alb.GetTracks()))
	albumID := strings.TrimSpace(alb.GetAlbumId())
	isOfficialAlbum := officialHint || strings.HasPrefix(albumID, "MPREb_") || strings.HasPrefix(albumID, "OLAK")

	for _, tr := range tracks {
		key := albumTrackKey(tr)
		best := matchYouTubeAlbumTrack(tr, alb.GetTracks(), usedVideos)
		if best == nil || strings.TrimSpace(best.GetVideoId()) == "" {
			unmatched = append(unmatched, UnmatchedTrack{
				TrackKey: key,
				Title:    tr.Title,
				Reason:   "not_in_youtube_album",
			})
			continue
		}
		usedVideos[best.GetVideoId()] = true
		if firstVideoID == "" {
			firstVideoID = strings.TrimSpace(best.GetVideoId())
		}
		sc := MapYouTubeCandidateToStream(tr, best)
		sc.YouTubeAlbumID = albumID
		if isOfficialAlbum {
			sc.YouTubeOfficialAlbum = true
			if sc.YouTubeVideoType == "" {
				sc.YouTubeVideoType = "atv"
			}
		}
		trackCands[key] = sc
	}

	total := len(tracks)
	matched := len(trackCands)
	percent := 0
	if total > 0 {
		percent = matched * 100 / total
	}
	title := firstNonEmpty(strings.TrimSpace(alb.GetTitle()), fallbackAlbum)
	artist := firstNonEmpty(strings.TrimSpace(alb.GetArtist()), fallbackArtist)
	releaseTitle := title
	if artist != "" && title != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(artist)) {
		releaseTitle = artist + " - " + title
	}
	if releaseTitle == "" {
		releaseTitle = "YouTube Music Album"
	}

	albumID = strings.TrimSpace(alb.GetAlbumId())
	ytCodec, ytBitrate, ytSampleRate, ytBitDepth, ytChannels, ytProbed := dominantYouTubeTrackQuality(trackCands)
	return AlbumSource{
		SourceID:          "src_yt_" + albumID,
		SourceKey:         "ext:yt:" + albumID,
		InspectState:      "ready",
		ReleaseTitle:      releaseTitle,
		Tier:              TierExternal,
		AvailabilityTier:  metadata.AvailabilityExternal,
		Visibility:        "PUBLIC_OPEN",
		ProviderID:        "youtube_music",
		ProviderKind:      ProviderKindYouTubeMusic,
		ProviderName:      "YouTube Music",
		YouTubeAlbumID:    albumID,
		YouTubeVideoID:    firstVideoID,
		YouTubeTrackCount: max(int(alb.GetTrackCount()), len(alb.GetTracks())),
		Delivery:          DeliveryYouTubeMusic,
		Codec:             ytCodec,
		BitrateKbps:       ytBitrate,
		SampleRateHz:      ytSampleRate,
		BitDepth:          ytBitDepth,
		Channels:          ytChannels,
		QualityProbed:     ytProbed,
		Quality:           "lossy",
		MatchedTracks:     matched,
		TotalTracks:       total,
		Percent:           percent,
		CoverageComplete:  len(unmatched) == 0 && matched > 0,
		UnmatchedCount:    len(unmatched),
		Unmatched:         truncateUnmatched(unmatched),
		Downloadable:      matched > 0,
		TrackCandidates:   trackCands,
	}
}

func buildYouTubePerTrackAlbumSource(ctx context.Context, bridge YouTubeBridge, artist, album string, tracks []metadata.TrackMeta) (AlbumSource, bool) {
	limit := min(len(tracks), 12)
	trackCands := make(map[string]StreamCandidate, limit)
	unmatched := make([]UnmatchedTrack, 0)
	var firstVideoID string
	for i := 0; i < len(tracks); i++ {
		tr := tracks[i]
		key := albumTrackKey(tr)
		if i >= limit || ctx.Err() != nil {
			unmatched = append(unmatched, UnmatchedTrack{TrackKey: key, Title: tr.Title, Reason: "not_in_youtube_album"})
			continue
		}
		trArtist := firstNonEmpty(strings.TrimSpace(tr.ArtistName), artist)
		trTitle := strings.TrimSpace(tr.Title)
		resp, err := bridge.SearchYouTube(ctx, &pbv1.SearchYouTubeRequest{
			Query:      strings.TrimSpace(trArtist + " " + trTitle),
			Artist:     trArtist,
			Album:      firstNonEmpty(strings.TrimSpace(tr.AlbumTitle), album),
			Title:      trTitle,
			DurationMs: uint64(maxInt64(tr.DurationMS, 0)),
			Kind:       pbv1.YouTubeSearchKind_YOUTUBE_SEARCH_KIND_TRACK,
			Limit:      3,
		})
		if err != nil || len(resp.GetCandidates()) == 0 {
			unmatched = append(unmatched, UnmatchedTrack{TrackKey: key, Title: tr.Title, Reason: "not_in_youtube_album"})
			continue
		}
		picked := matchYouTubeAlbumTrack(tr, resp.GetCandidates(), nil)
		if picked == nil {
			picked = resp.GetCandidates()[0]
		}
		if picked == nil || strings.TrimSpace(picked.GetVideoId()) == "" {
			unmatched = append(unmatched, UnmatchedTrack{TrackKey: key, Title: tr.Title, Reason: "not_in_youtube_album"})
			continue
		}
		if firstVideoID == "" {
			firstVideoID = strings.TrimSpace(picked.GetVideoId())
		}
		trackCands[key] = MapYouTubeCandidateToStream(tr, picked)
	}

	if len(trackCands) == 0 {
		return AlbumSource{}, false
	}
	total := len(tracks)
	matched := len(trackCands)
	percent := matched * 100 / max(total, 1)
	releaseTitle := firstNonEmpty(strings.TrimSpace(artist+" - "+album), "YouTube Music Tracks")
	syntheticID := fmt.Sprintf("tracks:%s", normalizeAlbumText(artist+"|"+album))
	ytCodec, ytBitrate, ytSampleRate, ytBitDepth, ytChannels, ytProbed := dominantYouTubeTrackQuality(trackCands)

	return AlbumSource{
		SourceID:          "src_yt_" + firstVideoID,
		SourceKey:         "ext:yt:" + syntheticID,
		InspectState:      "ready",
		ReleaseTitle:      releaseTitle + " (YouTube tracks)",
		Tier:              TierExternal,
		AvailabilityTier:  metadata.AvailabilityExternal,
		Visibility:        "PUBLIC_OPEN",
		ProviderID:        "youtube_music",
		ProviderKind:      ProviderKindYouTubeMusic,
		ProviderName:      "YouTube Music",
		YouTubeVideoID:    firstVideoID,
		YouTubeTrackCount: matched,
		Delivery:          DeliveryYouTubeMusic,
		Codec:             ytCodec,
		BitrateKbps:       ytBitrate,
		SampleRateHz:      ytSampleRate,
		BitDepth:          ytBitDepth,
		Channels:          ytChannels,
		QualityProbed:     ytProbed,
		Quality:           "lossy",
		MatchedTracks:     matched,
		TotalTracks:       total,
		Percent:           percent,
		CoverageComplete:  len(unmatched) == 0,
		UnmatchedCount:    len(unmatched),
		Unmatched:         truncateUnmatched(unmatched),
		Downloadable:      true,
		TrackCandidates:   trackCands,
	}, true
}

func matchYouTubeAlbumTrack(target metadata.TrackMeta, pool []*pbv1.YouTubeCandidate, used map[string]bool) *pbv1.YouTubeCandidate {
	targetNorm := normalizeAlbumText(target.Title)
	var (
		best      *pbv1.YouTubeCandidate
		bestScore = -1.0
	)
	for _, cand := range pool {
		if cand == nil || strings.TrimSpace(cand.GetVideoId()) == "" {
			continue
		}
		if used != nil && used[cand.GetVideoId()] {
			continue
		}
		candNorm := normalizeAlbumText(cand.GetTitle())
		score := 0.0
		switch {
		case candNorm != "" && candNorm == targetNorm:
			score += 100
		case candNorm != "" && targetNorm != "" && (strings.Contains(candNorm, targetNorm) || strings.Contains(targetNorm, candNorm)):
			score += 65
		default:
			eval := EvaluateCandidateRelevance(target, strings.TrimSpace(cand.GetArtist()+" - "+cand.GetTitle()))
			if !eval.Accepted {
				continue
			}
			score += float64(eval.Score) * 0.6
		}
		if target.TrackNumber > 0 && int(cand.GetTrackNo()) == target.TrackNumber {
			score += 25
		}
		if target.DurationMS > 0 && cand.GetDurationMs() > 0 {
			diff := target.DurationMS - int64(cand.GetDurationMs())
			if diff < 0 {
				diff = -diff
			}
			switch {
			case diff <= 3000:
				score += 15
			case diff <= 10000:
				score += 5
			case diff > 45000:
				score -= 25
			}
		}
		if cand.GetIsOfficialMusic() {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			best = cand
		}
	}
	if bestScore < 40 {
		return nil
	}
	return best
}

func dominantYouTubeTrackQuality(cands map[string]StreamCandidate) (codec string, bitrateKbps, sampleRateHz, bitDepth, channels int, probed bool) {
	codec = "OPUS"
	for _, c := range cands {
		if strings.TrimSpace(c.Codec) != "" {
			codec = strings.ToUpper(strings.TrimSpace(c.Codec))
		}
		if c.BitrateKbps > 0 && bitrateKbps == 0 {
			bitrateKbps = c.BitrateKbps
		}
		if c.SampleRateHz > 0 && sampleRateHz == 0 {
			sampleRateHz = c.SampleRateHz
		}
		if c.BitDepth > 0 && bitDepth == 0 {
			bitDepth = c.BitDepth
		}
		if c.Channels > 0 && channels == 0 {
			channels = c.Channels
		}
		if c.QualityProbed {
			probed = true
		}
	}
	return codec, bitrateKbps, sampleRateHz, bitDepth, channels, probed
}
