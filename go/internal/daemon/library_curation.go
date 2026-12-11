package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Core M36 curation RPCs (client side). These wrappers never invent fields: the
// mirrored proto is authoritative and an older daemon answers Unimplemented, which is
// translated into a FeatureUnsupportedError for the UI capability gate.

// curationError maps an unimplemented curation RPC onto the feature gate.
func (c *Client) curationError(err error) error {
	if err != nil && status.Code(err) == codes.Unimplemented {
		st := c.Status()
		return &FeatureUnsupportedError{
			Feature:       FeatureLibraryCuration,
			DaemonVersion: st.Version,
			DaemonAddr:    st.GRPCAddr,
		}
	}
	return err
}

// SupportsLibraryCuration reports whether the connected daemon exposes Core M36.
func (c *Client) SupportsLibraryCuration() bool {
	return c.SupportsFeature(context.Background(), FeatureLibraryCuration)
}

// EditLibraryMetadata edits curated tags; apply=false only previews the diff.
func (c *Client) EditLibraryMetadata(ctx context.Context, req *pbv1.EditLibraryMetadataRequest) (*pbv1.EditLibraryMetadataResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.EditLibraryMetadata(ctx, req)
	if err != nil {
		return nil, c.curationError(err)
	}
	return resp, nil
}

// SetLibraryArtwork replaces or removes the album-directory artwork.
func (c *Client) SetLibraryArtwork(ctx context.Context, req *pbv1.SetLibraryArtworkRequest) (*pbv1.SetLibraryArtworkResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SetLibraryArtwork(ctx, req)
	if err != nil {
		return nil, c.curationError(err)
	}
	return resp, nil
}

// MergeLibraryDuplicates detects (apply=false) or merges duplicate groups.
func (c *Client) MergeLibraryDuplicates(ctx context.Context, req *pbv1.MergeLibraryDuplicatesRequest) (*pbv1.MergeLibraryDuplicatesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.MergeLibraryDuplicates(ctx, req)
	if err != nil {
		return nil, c.curationError(err)
	}
	return resp, nil
}

// ExportLibraryManifest reads one bounded page of the daemon library manifest. The UI
// uses it to list curation targets and the capability probe uses it read-only.
func (c *Client) ExportLibraryManifest(ctx context.Context, req *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ExportLibraryManifest(ctx, req)
	if err != nil {
		return nil, c.curationError(err)
	}
	return resp, nil
}

// DaemonVersionText returns the connected daemon version for user-facing messages.
func (c *Client) DaemonVersionText() string {
	return c.Status().Version
}
