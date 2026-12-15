package daemon

import (
	"context"
	"errors"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Core M19 unified content library transport wrappers. The daemon owns the
// library root, content identity, pins and scanning; this file is a thin typed
// facade over the RPCs and performs no naming or file I/O.
//
// When LocalDaemon() is true, callers use the daemon's canonical abs_path directly
// with zero client copy. When LocalDaemon() is false, callers materialize a local
// mirror using the daemon's rel_path, content_id, and trusted HTTP stream origin.

func unsupportedLibraryError(c *Client) error {
	st := c.Status()
	return &FeatureUnsupportedError{
		Feature:       FeatureLibrary,
		DaemonVersion: st.Version,
		DaemonAddr:    st.GRPCAddr,
	}
}

func (c *Client) libraryError(err error) error {
	if err != nil && status.Code(err) == codes.Unimplemented {
		return unsupportedLibraryError(c)
	}
	return err
}

// SupportsLibrary reports whether the connected daemon exposes the M19 library
// RPCs (probe-cached; no I/O).
func (c *Client) SupportsLibrary() bool {
	return c.SupportsFeature(context.Background(), FeatureLibrary)
}

// GetLibraryConfig reads the configured/active library roots and marker state.
func (c *Client) GetLibraryConfig(ctx context.Context) (*pbv1.GetLibraryConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetLibraryConfig(ctx, &pbv1.GetLibraryConfigRequest{})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// LibraryConfigUpdate updates the daemon library root and/or auto-promotion policy.
type LibraryConfigUpdate struct {
	LibraryDir string
	Policy     *pbv1.LibraryPromotionPolicy
}

// UpdateLibraryConfig persists an updated library root and/or auto-promotion policy.
func (c *Client) UpdateLibraryConfig(ctx context.Context, upd LibraryConfigUpdate) (*pbv1.SetLibraryConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(upd.LibraryDir)
	resp, err := svc.SetLibraryConfig(ctx, &pbv1.SetLibraryConfigRequest{
		LibraryDir:       dir,
		AcceptRelocation: dir != "",
		Policy:           upd.Policy,
	})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// SetLibraryConfig persists a new library root (restart-only, no file moves).
func (c *Client) SetLibraryConfig(ctx context.Context, libraryDir string) (*pbv1.SetLibraryConfigResponse, error) {
	return c.UpdateLibraryConfig(ctx, LibraryConfigUpdate{LibraryDir: libraryDir})
}

// GetLibraryStats reads item/byte/pin/reference counters.
func (c *Client) GetLibraryStats(ctx context.Context) (*pbv1.GetLibraryStatsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetLibraryStats(ctx, &pbv1.GetLibraryStatsRequest{})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// ResolveLibraryPath resolves a content id or pieces_root to a canonical path.
func (c *Client) ResolveLibraryPath(ctx context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	if key == nil {
		return nil, errors.New("library key is required")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ResolveLibraryPath(ctx, &pbv1.ResolveLibraryPathRequest{Key: key})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// RegisterCastStream exposes a loopback stream URL through the media server so a
// cast receiver can fetch a track that is not in the shared library.
func (c *Client) RegisterCastStream(ctx context.Context, req *pbv1.RegisterCastStreamRequest) (*pbv1.RegisterCastStreamResponse, error) {
	if req == nil {
		return nil, errors.New("cast stream request is required")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.RegisterCastStream(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// ScanLibraryRoot re-attaches moved files, marks missing items and reports counts.
func (c *Client) ScanLibraryRoot(ctx context.Context, dryRun bool) (*pbv1.ScanLibraryRootResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ScanLibraryRoot(ctx, &pbv1.ScanLibraryRootRequest{DryRun: dryRun})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// PinLibraryItems pins/downuploads content into the daemon library.
func (c *Client) PinLibraryItems(ctx context.Context, req *pbv1.PinLibraryItemsRequest) (*pbv1.PinLibraryItemsResponse, error) {
	if req == nil {
		return nil, errors.New("pin library items request is required")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.PinLibraryItems(ctx, req)
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// UnpinLibraryItems removes daemon pins by pin id or content id.
func (c *Client) UnpinLibraryItems(ctx context.Context, pinIDs, contentIDs []string) (*pbv1.UnpinLibraryItemsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.UnpinLibraryItems(ctx, &pbv1.UnpinLibraryItemsRequest{
		PinIds:     pinIDs,
		ContentIds: contentIDs,
	})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// ListLibraryPins lists daemon pins, optionally filtered by kind.
func (c *Client) ListLibraryPins(ctx context.Context, kind, cursor string, limit uint32) (*pbv1.ListLibraryPinsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListLibraryPins(ctx, &pbv1.ListLibraryPinsRequest{
		PinKind: kind,
		Cursor:  cursor,
		Limit:   limit,
	})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// GetLibrarySourceStats reads the Core M44 redacted per-source library,
// quality and reciprocal-seeding aggregates. Older daemons (< Core M44) return
// a FeatureUnsupportedError wrapping ErrFeatureUnsupported.
func (c *Client) GetLibrarySourceStats(ctx context.Context) (*pbv1.GetLibrarySourceStatsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetLibrarySourceStats(ctx, &pbv1.GetLibrarySourceStatsRequest{})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}

// SupportsLibrarySourceStats probes the Core M44 source-stats RPC without
// returning an error. It is safe to call on older daemons.
func (c *Client) SupportsLibrarySourceStats(ctx context.Context) bool {
	if c == nil || !c.IsConnected() || !c.SupportsLibrary() {
		return false
	}
	_, err := c.GetLibrarySourceStats(ctx)
	return err == nil
}

// ImportLibraryLegacy imports legacy flat offline files into the daemon library.
func (c *Client) ImportLibraryLegacy(ctx context.Context, entries []*pbv1.ImportLibraryLegacyEntry) (*pbv1.ImportLibraryLegacyResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ImportLibraryLegacy(ctx, &pbv1.ImportLibraryLegacyRequest{Entries: entries})
	if err != nil {
		return nil, c.libraryError(err)
	}
	return resp, nil
}
