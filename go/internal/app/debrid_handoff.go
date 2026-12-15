package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// cloudTrackOpener is the narrow resolver seam used by the handoff sink.
type cloudTrackOpener interface {
	OpenCandidate(ctx context.Context, candidate resolvers.StreamCandidate, track metadata.TrackMeta, quality string) (resolvers.OpenCandidateResult, error)
}

// cloudAlbumPinner is the narrow offline-pin seam used by the handoff sink.
type cloudAlbumPinner interface {
	PinItems(ctx context.Context, scopeType, scopeID string, items []library.OfflinePinItem) (library.PinResult, error)
}

// cloudTransferCloser closes a daemon transfer after a failed partial handoff.
type cloudTransferCloser interface {
	CloseTransfer(ctx context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error)
	IsConnected() bool
}

type cloudHandoffSink struct {
	opener         cloudTrackOpener
	pinner         cloudAlbumPinner
	closer         cloudTransferCloser
	trustedOrigins func() []string
}

// newCloudHandoffSink wires the concrete resolver, offline manager and daemon client.
func newCloudHandoffSink(resolver *resolvers.StreamResolver, pinner *library.OfflinePinManager, client *daemon.Client) *cloudHandoffSink {
	sink := &cloudHandoffSink{opener: resolver, pinner: pinner}
	if client != nil {
		sink.closer = client
		sink.trustedOrigins = client.TrustedStreamOrigins
	}
	return sink
}

const (
	cloudScopeAlbum = "album"
	cloudScopeTrack = "track"
)

func cloudScopeKey(job resolvers.DebridCloudJobRef) (scopeType, scopeID string) {
	if strings.TrimSpace(job.AlbumMBID) != "" {
		return cloudScopeAlbum, job.AlbumMBID
	}
	return cloudScopeTrack, job.JobID
}

// cancelCloudHandoffScope cancels the offline scope owned by a job.
func cancelCloudHandoffScope(pinner *library.OfflinePinManager, jobID, scopeKey string) {
	if pinner == nil || strings.TrimSpace(scopeKey) == "" {
		return
	}
	scopeType := cloudScopeAlbum
	scopeID := scopeKey
	if strings.HasPrefix(scopeKey, cloudScopeTrack+":") {
		scopeType = cloudScopeTrack
		scopeID = strings.TrimPrefix(scopeKey, cloudScopeTrack+":")
	} else if strings.HasPrefix(scopeKey, cloudScopeAlbum+":") {
		scopeID = strings.TrimPrefix(scopeKey, cloudScopeAlbum+":")
	}
	_ = jobID
	pinner.Cancel(scopeType, scopeID)
}

// HandoffReady opens every matched track and starts an album offline download.
func (s *cloudHandoffSink) HandoffReady(ctx context.Context, req resolvers.CloudHandoffRequest) (resolvers.CloudHandoffResult, error) {
	result := resolvers.CloudHandoffResult{}
	if s.closer == nil || !s.closer.IsConnected() {
		return result, &resolvers.CloudHandoffError{Code: "unsupported_daemon", Err: errors.New("peerpolisd cannot hand off Debrid streams")}
	}
	if s.opener == nil || s.pinner == nil {
		return result, &resolvers.CloudHandoffError{Code: "handoff_open_failed", Err: errors.New("handoff is not configured")}
	}
	if len(req.Matched) == 0 {
		return result, &resolvers.CloudHandoffError{Code: "no_matched_tracks"}
	}
	opened := make([]string, 0, len(req.Matched))
	items := make([]library.OfflinePinItem, 0, len(req.Matched))
	closeOpened := func() {
		if s.closer == nil || !s.closer.IsConnected() {
			return
		}
		for _, id := range opened {
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = s.closer.CloseTransfer(closeCtx, &pbv1.CloseTransferRequest{TransferId: id, DropCache: false})
			cancel()
		}
	}
	for _, match := range req.Matched {
		candidate := resolvers.CloudCandidateForJobTrack(req.Job, match, req.Trackers)
		openCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		res, err := s.opener.OpenCandidate(openCtx, candidate, metadata.TrackMeta{
			RecordingMBID: match.Track.RecordingMBID, Title: match.Track.Title,
			ArtistName: match.Track.ArtistName, AlbumTitle: match.Track.AlbumTitle,
			TrackNumber: match.Track.TrackNumber, DiscNumber: match.Track.DiscNumber,
			DurationMS: match.Track.DurationMS,
		}, "")
		cancel()
		if err != nil {
			closeOpened()
			return resolvers.CloudHandoffResult{TransferIDs: opened}, &resolvers.CloudHandoffError{Code: "handoff_open_failed", Err: err}
		}
		var origins []string
		if s.trustedOrigins != nil {
			origins = s.trustedOrigins()
		}
		if !library.IsTrustedStreamURL(res.Candidate.StreamURL, origins) {
			closeOpened()
			return resolvers.CloudHandoffResult{TransferIDs: opened}, &resolvers.CloudHandoffError{Code: "handoff_unsafe_url"}
		}
		if id := transferIDFor(res); id != "" {
			opened = append(opened, id)
		}
		items = append(items, library.OfflinePinItem{
			Spec: library.OfflineTrackSpec{
				RecordingMBID: match.Track.RecordingMBID, Title: match.Track.Title,
				ArtistName: match.Track.ArtistName, AlbumTitle: match.Track.AlbumTitle,
				DurationMS: match.Track.DurationMS,
			},
			Source: &library.OfflineResolvedSource{
				Tier: res.Candidate.Tier, StreamURL: res.Candidate.StreamURL,
				FileName: res.Candidate.FileName, SizeBytes: res.Candidate.SizeBytes,
				FileIndex: -1,
				ContentID: res.Candidate.ContentID, MimeType: res.Candidate.MimeType,
				Codec: res.Candidate.Codec, InfoHash: res.Candidate.InfoHash,
				InfoHashV2Hex: res.Candidate.InfoHashV2Hex, PiecesRoot: res.Candidate.PiecesRoot,
				GroupID: res.Candidate.GroupID, GroupName: res.Candidate.GroupName,
				ProviderKind: res.Candidate.ProviderKind, ProviderName: res.Candidate.ProviderName,
				Delivery: res.Candidate.Delivery, DebridProviderName: res.Candidate.DebridProviderName,
				SourceLabel: res.Candidate.SourceLabel, ReleaseTitle: res.Candidate.ReleaseTitle,
				BitrateKbps: res.Candidate.BitrateKbps, SampleRateHz: res.Candidate.SampleRateHz,
				BitDepth: res.Candidate.BitDepth, Channels: res.Candidate.Channels,
				QualityProbed: res.Candidate.QualityProbed,
			},
		})
	}
	scopeType, scopeID := cloudScopeKey(req.Job)
	pinned, err := s.pinner.PinItems(ctx, scopeType, scopeID, items)
	if err != nil {
		closeOpened()
		if errors.Is(err, library.ErrOfflineBusy) || errors.Is(err, library.ErrOfflineAlreadyRunning) {
			return resolvers.CloudHandoffResult{TransferIDs: opened}, resolvers.ErrCloudHandoffBusy
		}
		return resolvers.CloudHandoffResult{TransferIDs: opened}, &resolvers.CloudHandoffError{Code: "handoff_pin_failed"}
	}
	result.TransferIDs = opened
	result.PinnedTracks = pinned.PinnedCount
	result.AlbumScopeID = scopeType + ":" + scopeID
	return result, nil
}

// transferIDFor reconstructs the deterministic core transfer id for a Debrid file.
func transferIDFor(res resolvers.OpenCandidateResult) string {
	if res.Candidate.FileIndex == nil {
		return ""
	}
	hash := strings.ToLower(strings.TrimSpace(res.Candidate.InfoHash))
	if len(hash) != 40 {
		return ""
	}
	return fmt.Sprintf("debrid:%s:%d", hash, *res.Candidate.FileIndex)
}
