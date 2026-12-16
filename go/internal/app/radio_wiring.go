package app

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI M94: adapter from the metadata YouTubeAutomixSource interface to the
// Core M45 GetYouTubeAutomix RPC + local TrackSourceCache/YouTube search seed
// resolution. Older daemons without the RPC are skipped silently.
type radioYouTubeAutomixSource struct {
	client *daemon.Client
	cache  *library.TrackSourceCache
}

var radioYouTubeVideoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func (s *radioYouTubeAutomixSource) ResolveAutomix(ctx context.Context, seed metadata.TrackMeta, limit int) ([]metadata.YouTubeAutomixTrack, error) {
	if s == nil || s.client == nil || !s.client.IsConnected() || !s.client.SupportsYouTube() {
		return nil, metadata.ErrYouTubeAutomixUnsupported
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	vid := strings.TrimSpace(seed.YouTubeVideoID)
	if !radioYouTubeVideoIDRe.MatchString(vid) {
		vid = ""
	}
	if vid == "" && s.cache != nil {
		if entries, err := s.cache.LookupTrack(ctx, seed.RecordingMBID, seed.ArtistName, seed.Title); err == nil {
			for _, e := range entries {
				if candidate := strings.TrimSpace(e.YouTubeVideoID); radioYouTubeVideoIDRe.MatchString(candidate) {
					vid = candidate
					break
				}
			}
		}
	}
	if vid == "" && strings.TrimSpace(seed.Title) != "" {
		resp, err := s.client.SearchYouTube(ctx, &pbv1.SearchYouTubeRequest{
			Query:      strings.TrimSpace(seed.ArtistName + " " + seed.Title),
			Artist:     strings.TrimSpace(seed.ArtistName),
			Album:      strings.TrimSpace(seed.AlbumTitle),
			Title:      strings.TrimSpace(seed.Title),
			DurationMs: uint64(maxInt64(seed.DurationMS, 0)),
			Kind:       pbv1.YouTubeSearchKind_YOUTUBE_SEARCH_KIND_TRACK,
			Limit:      3,
		})
		if err != nil {
			if errors.Is(err, daemon.ErrFeatureUnsupported) || status.Code(err) == codes.Unimplemented ||
				status.Code(err) == codes.FailedPrecondition || status.Code(err) == codes.Unavailable {
				return nil, metadata.ErrYouTubeAutomixUnsupported
			}
			return nil, err
		}
		for _, c := range resp.GetCandidates() {
			if candidate := strings.TrimSpace(c.GetVideoId()); radioYouTubeVideoIDRe.MatchString(candidate) {
				vid = candidate
				break
			}
		}
	}
	if vid == "" {
		return nil, metadata.ErrYouTubeAutomixUnsupported
	}
	resp, err := s.client.GetYouTubeAutomix(ctx, &pbv1.GetYouTubeAutomixRequest{
		VideoId: vid,
		Limit:   uint32(limit),
	})
	if err != nil {
		if errors.Is(err, daemon.ErrFeatureUnsupported) || status.Code(err) == codes.Unimplemented ||
			status.Code(err) == codes.FailedPrecondition || strings.Contains(strings.ToLower(err.Error()), "disabled") {
			return nil, metadata.ErrYouTubeAutomixUnsupported
		}
		return nil, err
	}
	out := make([]metadata.YouTubeAutomixTrack, 0, len(resp.GetTracks()))
	for _, t := range resp.GetTracks() {
		if t == nil {
			continue
		}
		id := strings.TrimSpace(t.GetVideoId())
		if !radioYouTubeVideoIDRe.MatchString(id) {
			continue
		}
		out = append(out, metadata.YouTubeAutomixTrack{
			VideoID:    id,
			Title:      strings.TrimSpace(t.GetTitle()),
			Artist:     strings.TrimSpace(t.GetArtist()),
			Album:      strings.TrimSpace(t.GetAlbum()),
			AlbumID:    strings.TrimSpace(t.GetAlbumId()),
			DurationMS: int64(t.GetDurationMs()),
			VideoType:  strings.TrimSpace(t.GetVideoType()),
			Official:   t.GetIsOfficialMusic(),
		})
	}
	return out, nil
}
