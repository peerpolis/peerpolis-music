package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Core M20/M20.1 archive.org transport wrappers. The daemon owns the archive
// provider, HTTP/ZIP transport, library ingestion, archive swarm seeding and
// durable jobs; this facade only forwards typed RPCs.

func (c *Client) archiveError(err error) error {
	if err != nil && status.Code(err) == codes.Unimplemented {
		st := c.Status()
		return &FeatureUnsupportedError{
			Feature:       FeatureArchive,
			DaemonVersion: st.Version,
			DaemonAddr:    st.GRPCAddr,
		}
	}
	return err
}

// SupportsArchive reports whether the connected daemon exposes the M20 archive RPCs.
func (c *Client) SupportsArchive() bool {
	return c.SupportsFeature(context.Background(), FeatureArchive)
}

func (c *Client) SearchArchive(ctx context.Context, req *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SearchArchive(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) GetArchiveItem(ctx context.Context, identifier string) (*pbv1.GetArchiveItemResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetArchiveItem(ctx, &pbv1.GetArchiveItemRequest{Identifier: identifier})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) PlanArchiveItem(ctx context.Context, req *pbv1.PlanArchiveItemRequest) (*pbv1.PlanArchiveItemResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.PlanArchiveItem(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) OpenArchiveStream(ctx context.Context, req *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.OpenArchiveStream(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) StartArchiveDownload(ctx context.Context, req *pbv1.StartArchiveDownloadRequest) (*pbv1.StartArchiveDownloadResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.StartArchiveDownload(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) GetArchiveJob(ctx context.Context, jobID string) (*pbv1.GetArchiveJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetArchiveJob(ctx, &pbv1.GetArchiveJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) ListArchiveJobs(ctx context.Context, req *pbv1.ListArchiveJobsRequest) (*pbv1.ListArchiveJobsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListArchiveJobs(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) CancelArchiveJob(ctx context.Context, jobID string) (*pbv1.CancelArchiveJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.CancelArchiveJob(ctx, &pbv1.CancelArchiveJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) RetryArchiveJob(ctx context.Context, jobID string) (*pbv1.RetryArchiveJobResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.RetryArchiveJob(ctx, &pbv1.RetryArchiveJobRequest{JobId: jobID})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) RemoveArchiveDownload(ctx context.Context, req *pbv1.RemoveArchiveDownloadRequest) (*pbv1.RemoveArchiveDownloadResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.RemoveArchiveDownload(ctx, req)
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) GetArchiveConfig(ctx context.Context) (*pbv1.GetArchiveConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetArchiveConfig(ctx, &pbv1.GetArchiveConfigRequest{})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}

func (c *Client) SetArchiveConfig(ctx context.Context, config *pbv1.ArchiveConfig) (*pbv1.SetArchiveConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SetArchiveConfig(ctx, &pbv1.SetArchiveConfigRequest{Config: config})
	if err != nil {
		return nil, c.archiveError(err)
	}
	return resp, nil
}
