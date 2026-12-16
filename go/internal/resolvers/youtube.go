package resolvers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// YouTubeCapabilityError carries sanitized Core M20.3 yt-dlp/ffmpeg capability
// diagnostics when YouTube search/open cannot proceed due to missing, outdated,
// disabled, or blocked state.
type YouTubeCapabilityError struct {
	State string
	Code  string
	Msg   string
}

func (e *YouTubeCapabilityError) Error() string {
	if e == nil {
		return ""
	}
	return e.Msg
}

// YouTubeResolver queries Core M20.3's YouTube Music provider and maps tracks
// to StreamCandidates backed by peerpolisd's loopback HTTP Range proxy.
type YouTubeResolver struct {
	bridge YouTubeBridge
}

func NewYouTubeResolver(bridge YouTubeBridge) *YouTubeResolver {
	return &YouTubeResolver{bridge: bridge}
}

func (y *YouTubeResolver) ID() string    { return "youtube_music" }
func (y *YouTubeResolver) Kind() string  { return ProviderKindYouTubeMusic }
func (y *YouTubeResolver) Name() string  { return "YouTube Music" }
func (y *YouTubeResolver) Priority() int { return 90 }

// ProbeState returns the normalized capability state ("ready", "missing",
// "outdated", "invalid_binary", "disabled", "unavailable") and user-safe hint.
func (y *YouTubeResolver) ProbeState(ctx context.Context) (string, string) {
	if y == nil || y.bridge == nil || !y.bridge.SupportsYouTube() {
		return "unavailable", "YouTube Music requires peerpolisd 0.35.0 or newer."
	}
	resp, err := y.bridge.ProbeYouTube(ctx, &pbv1.ProbeYouTubeRequest{})
	if err != nil {
		if ce := MapYouTubeGRPCError(err); ce != nil {
			return ce.State, ce.Msg
		}
		return "unavailable", "Unable to check YouTube Music capability on peerpolisd."
	}
	state := YouTubeCapabilityStateString(resp.GetState())
	if !resp.GetEnabled() && (state == "" || state == "unknown") {
		state = "disabled"
	}
	return state, strings.TrimSpace(resp.GetMessage())
}

func (y *YouTubeResolver) Resolve(ctx context.Context, track metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	if y == nil || y.bridge == nil || !y.bridge.SupportsYouTube() {
		return nil, nil
	}
	title := strings.TrimSpace(track.Title)
	artist := strings.TrimSpace(track.ArtistName)
	album := strings.TrimSpace(track.AlbumTitle)
	if title == "" {
		return nil, errors.New("youtube: empty track title")
	}
	// UI M94: an explicit YouTube video id from statistical Auto-Radio selects
	// that exact Core M45 automix video without re-searching.
	if explicitVideoID := strings.TrimSpace(track.YouTubeVideoID); explicitVideoID != "" {
		cand := MapYouTubeCandidateToStream(track, &pbv1.YouTubeCandidate{
			VideoId:         explicitVideoID,
			Title:           title,
			Artist:          artist,
			Album:           album,
			DurationMs:      uint64(maxInt64(track.DurationMS, 0)),
			IsOfficialMusic: true,
		})
		return []StreamCandidate{cand}, nil
	}
	query := strings.TrimSpace(artist + " " + title)
	resp, err := y.bridge.SearchYouTube(ctx, &pbv1.SearchYouTubeRequest{
		Query:      query,
		Artist:     artist,
		Album:      album,
		Title:      title,
		DurationMs: uint64(maxInt64(track.DurationMS, 0)),
		Kind:       pbv1.YouTubeSearchKind_YOUTUBE_SEARCH_KIND_TRACK,
		Limit:      6,
	})
	if err != nil {
		// Probe when FailedPrecondition / ResourceExhausted / Unavailable to distinguish
		// disabled (silent skip) from missing/outdated binary or rate-limit/bot-check.
		if stCode := status.Code(err); stCode == codes.FailedPrecondition {
			if state, hint := y.ProbeState(ctx); state == "disabled" {
				return nil, &YouTubeCapabilityError{State: "disabled", Code: "disabled", Msg: SanitizeYouTubeErrorText(firstNonEmpty(hint, "YouTube Music is disabled — enable it in Addons."))}
			} else if state != "ready" && state != "" {
				return nil, &YouTubeCapabilityError{State: state, Code: state, Msg: SanitizeYouTubeErrorText(firstNonEmpty(hint, err.Error()))}
			}
		}
		return nil, MapYouTubeGRPCError(err)
	}

	raw := resp.GetCandidates()
	out := make([]StreamCandidate, 0, len(raw))
	for _, c := range raw {
		if c == nil || strings.TrimSpace(c.GetVideoId()) == "" {
			continue
		}
		cand := MapYouTubeCandidateToStream(track, c)
		out = append(out, cand)
	}
	return out, nil
}

// MapYouTubeCandidateToStream translates Core M20.3's YouTubeCandidate into a
// StreamCandidate with clean provenance and zero raw upstream URLs.
func MapYouTubeCandidateToStream(track metadata.TrackMeta, c *pbv1.YouTubeCandidate) StreamCandidate {
	artist := firstNonEmpty(c.GetArtist(), track.ArtistName)
	title := firstNonEmpty(c.GetTitle(), track.Title)
	codec := firstNonEmpty(c.GetCodec(), bestYouTubeCodec(c.GetAvailableFormats()))
	mime := mimeForYouTubeCodec(codec)
	bitrateKbps := int(c.GetBitrateKbps())
	sampleRateHz := int(c.GetSampleRateHz())
	bitDepth := int(c.GetBitDepth())
	channels := int(c.GetChannels())
	probed := bitrateKbps > 0 || sampleRateHz > 0 || bitDepth > 0 || strings.TrimSpace(c.GetCodec()) != ""
	releaseTitle := strings.TrimSpace(title)
	if artist != "" && title != "" {
		releaseTitle = artist + " - " + title
	}
	if album := strings.TrimSpace(firstNonEmpty(c.GetAlbum(), track.AlbumTitle)); album != "" && !strings.Contains(strings.ToLower(releaseTitle), strings.ToLower(album)) {
		releaseTitle = fmt.Sprintf("%s (%s)", releaseTitle, album)
	}
	score := c.GetMatchScore() * 100
	if score <= 0 {
		score = 72
	}
	if c.GetIsOfficialMusic() {
		score += 6
	}
	videoType := strings.ToLower(strings.TrimSpace(c.GetVideoType()))
	switch videoType {
	case "atv":
		score += 12
	case "omv":
		score += 4
	case "ugc":
		score -= 6
	}
	if c.GetOfficialAlbum() {
		score += 6
	}
	if score > 100 {
		score = 100
	}
	ext := strings.ToLower(codec)
	if ext == "" {
		ext = "opus"
	}
	fileName := fmt.Sprintf("%s.%s", sanitizeYouTubeFilename(firstNonEmpty(title, c.GetVideoId())), ext)
	sourceLabel := "YouTube Music"
	if c.GetInLibrary() {
		sourceLabel = "YouTube Music (Library)"
	}

	return StreamCandidate{
		CandidateID:          "yt:" + strings.TrimSpace(c.GetVideoId()),
		Tier:                 TierExternal,
		AvailabilityTier:     metadata.AvailabilityExternal,
		SourceLabel:          sourceLabel,
		ProviderID:           "youtube_music",
		ProviderKind:         ProviderKindYouTubeMusic,
		ProviderName:         "YouTube Music",
		ProviderPriority:     90,
		Visibility:           "PUBLIC_OPEN",
		Delivery:             DeliveryYouTubeMusic,
		ReleaseTitle:         releaseTitle,
		FileName:             fileName,
		Codec:                strings.ToUpper(codec),
		BitrateKbps:          bitrateKbps,
		SampleRateHz:         sampleRateHz,
		BitDepth:             bitDepth,
		Channels:             channels,
		QualityProbed:        probed,
		MimeType:             mime,
		Complete:             c.GetInLibrary(),
		Score:                score,
		YouTubeVideoID:       strings.TrimSpace(c.GetVideoId()),
		YouTubeAlbumID:       strings.TrimSpace(c.GetAlbumId()),
		YouTubeTitle:         strings.TrimSpace(title),
		YouTubeDurationMS:    int64(c.GetDurationMs()),
		YouTubeVideoType:     videoType,
		YouTubeOfficialAlbum: c.GetOfficialAlbum(),
	}
}

func YouTubeCapabilityStateString(s pbv1.YouTubeCapabilityState) string {
	switch s {
	case pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY:
		return "ready"
	case pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_MISSING:
		return "missing"
	case pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_OUTDATED:
		return "outdated"
	case pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_INVALID_BINARY:
		return "invalid_binary"
	case pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_DISABLED:
		return "disabled"
	default:
		return "unknown"
	}
}

// MapYouTubeGRPCError maps raw gRPC/core errors to sanitized, user-actionable copy.
func MapYouTubeGRPCError(err error) *YouTubeCapabilityError {
	if err == nil {
		return nil
	}
	var ce *YouTubeCapabilityError
	if errors.As(err, &ce) && ce != nil {
		return ce
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "missing") && strings.Contains(lower, "yt-dlp"):
		return &YouTubeCapabilityError{State: "missing", Code: "missing_binary", Msg: "yt-dlp is not installed on peerpolisd. Install it in Addons to enable YouTube Music."}
	case strings.Contains(lower, "outdated"):
		return &YouTubeCapabilityError{State: "outdated", Code: "outdated_binary", Msg: "yt-dlp on peerpolisd is outdated. Upgrade it in Addons to restore YouTube Music extraction."}
	case strings.Contains(lower, "invalid_binary") || strings.Contains(lower, "invalid binary"):
		return &YouTubeCapabilityError{State: "invalid_binary", Code: "invalid_binary", Msg: "Configured yt-dlp binary failed validation on peerpolisd. Check Settings or Addons."}
	case strings.Contains(lower, "disabled"):
		return &YouTubeCapabilityError{State: "disabled", Code: "disabled", Msg: "YouTube Music source is disabled in peerpolisd."}
	case strings.Contains(lower, "bot_check") || strings.Contains(lower, "confirm you") || strings.Contains(lower, "sign in"):
		return &YouTubeCapabilityError{State: "ready", Code: "bot_check", Msg: "YouTube temporarily rejected anonymous extraction (bot verification required). Try another source."}
	case strings.Contains(lower, "geo_blocked") || strings.Contains(lower, "region") || strings.Contains(lower, "not available in your country"):
		return &YouTubeCapabilityError{State: "ready", Code: "geo_blocked", Msg: "This track is unavailable in your region on YouTube Music."}
	case strings.Contains(lower, "rate_limit") || status.Code(err) == codes.ResourceExhausted:
		return &YouTubeCapabilityError{State: "ready", Code: "rate_limited", Msg: "YouTube Music rate limit reached; wait a moment and try again."}
	case strings.Contains(lower, "expired"):
		return &YouTubeCapabilityError{State: "ready", Code: "stream_expired", Msg: "YouTube Music stream URL expired; retrying refresh."}
	case status.Code(err) == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(lower, "deadline exceeded"):
		return &YouTubeCapabilityError{State: "ready", Code: "timeout", Msg: "YouTube Music took too long to answer. Check your connection or try another source."}
	case status.Code(err) == codes.Unimplemented:
		return &YouTubeCapabilityError{State: "unavailable", Code: "unimplemented", Msg: "YouTube Music requires peerpolisd 0.35.0 or newer."}
	default:
		raw := err.Error()
		if st, ok := status.FromError(err); ok && strings.TrimSpace(st.Message()) != "" {
			raw = st.Message()
		}
		code := "failed"
		if status.Code(err) == codes.InvalidArgument {
			code = "invalid_argument"
		}
		return &YouTubeCapabilityError{State: "ready", Code: code, Msg: SanitizeYouTubeErrorText(raw)}
	}
}

// SanitizeYouTubeErrorText strips http/https upstream CDN URLs or query tokens
// from user-facing YouTube error text.
func SanitizeYouTubeErrorText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "YouTube Music request failed."
	}
	words := strings.Fields(s)
	out := make([]string, 0, len(words))
	for _, w := range words {
		lower := strings.ToLower(w)
		if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") ||
			strings.Contains(lower, "googlevideo.com") || strings.Contains(lower, "youtube.com/watch") ||
			strings.Contains(lower, "music.youtube.com/") {
			out = append(out, "[redacted-url]")
			continue
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func bestYouTubeCodec(formats []string) string {
	// The preferred format must win regardless of the order YouTube lists the
	// available formats: ["m4a", "webm"] used to report M4A even when an OPUS
	// stream existed, contradicting the configured OPUS preference.
	has := func(want ...string) bool {
		for _, f := range formats {
			for _, w := range want {
				if strings.EqualFold(strings.TrimSpace(f), w) {
					return true
				}
			}
		}
		return false
	}
	if has("opus", "webm") {
		return "OPUS"
	}
	if has("m4a", "aac") {
		return "M4A"
	}
	if has("mp3") {
		return "MP3"
	}
	return "OPUS"
}

func mimeForYouTubeCodec(codec string) string {
	switch strings.ToUpper(strings.TrimSpace(codec)) {
	case "M4A", "AAC":
		return "audio/mp4"
	case "MP3":
		return "audio/mpeg"
	default:
		return "audio/webm"
	}
}

func sanitizeYouTubeFilename(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "track"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "", "?", "", "\"", "", "<", "", ">", "", "|", "")
	out := strings.TrimSpace(replacer.Replace(raw))
	if out == "" {
		return "track"
	}
	return out
}

func maxInt64(v, fallback int64) int64 {
	if v > fallback {
		return v
	}
	return fallback
}
