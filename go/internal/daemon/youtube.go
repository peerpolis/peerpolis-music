package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Core M20.3 YouTube Music provider wrappers. The daemon owns go-ytdlp
// discovery, stream extraction, loopback proxy streaming, library ingestion,
// and durable download jobs; the client only forwards typed RPCs.

func (c *Client) youtubeError(err error) error {
	if err != nil && status.Code(err) == codes.Unimplemented {
		st := c.Status()
		return &FeatureUnsupportedError{
			Feature:       FeatureYouTube,
			DaemonVersion: st.Version,
			DaemonAddr:    st.GRPCAddr,
		}
	}
	return err
}

// SupportsYouTube reports whether the connected daemon exposes the Core M20.3 YouTube Music RPCs.
func (c *Client) SupportsYouTube() bool {
	if c == nil {
		return false
	}
	return c.SupportsFeature(context.Background(), FeatureYouTube)
}

func (c *Client) ProbeYouTube(ctx context.Context, req *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ProbeYouTubeRequest{}
	}
	resp, err := svc.ProbeYouTube(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

// GetYouTubeSession reads Core M29 session/credential diagnostics. The
// response never carries cookie contents or paths; callers must still treat it
// as user-private state and never log it.
func (c *Client) GetYouTubeSession(ctx context.Context, req *pbv1.GetYouTubeSessionRequest) (*pbv1.GetYouTubeSessionResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.GetYouTubeSessionRequest{}
	}
	resp, err := svc.GetYouTubeSession(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) InstallYouTubeBinary(ctx context.Context, req *pbv1.InstallYouTubeBinaryRequest) (*pbv1.InstallYouTubeBinaryResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.InstallYouTubeBinaryRequest{}
	}
	resp, err := svc.InstallYouTubeBinary(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) SearchYouTube(ctx context.Context, req *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.SearchYouTubeRequest{}
	}
	resp, err := svc.SearchYouTube(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

// ResolveYouTubePlaylist resolves one public YouTube Music playlist page via
// Core M29. It never starts a download, opens a stream, or pins anything.
func (c *Client) ResolveYouTubePlaylist(ctx context.Context, req *pbv1.ResolveYouTubePlaylistRequest) (*pbv1.ResolveYouTubePlaylistResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ResolveYouTubePlaylistRequest{}
	}
	resp, err := svc.ResolveYouTubePlaylist(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

// GetYouTubeAutomix resolves the Core M45 YouTube Music RDAMVM automix queue
// for a seed video. Read-only: never starts a download or opens a stream.
func (c *Client) GetYouTubeAutomix(ctx context.Context, req *pbv1.GetYouTubeAutomixRequest) (*pbv1.GetYouTubeAutomixResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.GetYouTubeAutomixRequest{}
	}
	resp, err := svc.GetYouTubeAutomix(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) GetYouTubeAlbum(ctx context.Context, req *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.GetYouTubeAlbumRequest{}
	}
	resp, err := svc.GetYouTubeAlbum(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) OpenYouTubeStream(ctx context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.OpenYouTubeStreamRequest{}
	}
	resp, err := svc.OpenYouTubeStream(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) StartYouTubeDownload(ctx context.Context, req *pbv1.StartYouTubeDownloadRequest) (*pbv1.StartYouTubeDownloadResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.StartYouTubeDownloadRequest{}
	}
	resp, err := svc.StartYouTubeDownload(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) GetYouTubeJob(ctx context.Context, jobID string) (*pbv1.GetYouTubeJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetYouTubeJob(ctx, &pbv1.GetYouTubeJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) ListYouTubeJobs(ctx context.Context, req *pbv1.ListYouTubeJobsRequest) (*pbv1.ListYouTubeJobsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ListYouTubeJobsRequest{}
	}
	resp, err := svc.ListYouTubeJobs(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) CancelYouTubeJob(ctx context.Context, jobID string) (*pbv1.CancelYouTubeJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.CancelYouTubeJob(ctx, &pbv1.CancelYouTubeJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) RetryYouTubeJob(ctx context.Context, jobID string) (*pbv1.RetryYouTubeJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.RetryYouTubeJob(ctx, &pbv1.RetryYouTubeJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) RemoveYouTubeDownload(ctx context.Context, req *pbv1.RemoveYouTubeDownloadRequest) (*pbv1.RemoveYouTubeDownloadResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.RemoveYouTubeDownloadRequest{}
	}
	resp, err := svc.RemoveYouTubeDownload(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) WatchYouTubeJobs(ctx context.Context, req *pbv1.WatchYouTubeJobsRequest) (pbv1.DaemonService_WatchYouTubeJobsClient, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.WatchYouTubeJobsRequest{MinIntervalMs: 250}
	}
	stream, err := svc.WatchYouTubeJobs(ctx, req)
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return stream, nil
}

func (c *Client) GetYouTubeConfig(ctx context.Context) (*pbv1.GetYouTubeConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetYouTubeConfig(ctx, &pbv1.GetYouTubeConfigRequest{})
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}

func (c *Client) SetYouTubeConfig(ctx context.Context, cfg *pbv1.YouTubeConfig) (*pbv1.SetYouTubeConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SetYouTubeConfig(ctx, &pbv1.SetYouTubeConfigRequest{Config: cfg})
	if err != nil {
		return nil, c.youtubeError(err)
	}
	return resp, nil
}
