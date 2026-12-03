package daemon

import (
	"context"
	"errors"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// OpenDebridPublicStream hands a provider HTTPS link to peerpolisd, which streams it from the
// provider into its public swarm and reciprocally seeds verified pieces.
func (c *Client) OpenDebridPublicStream(ctx context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.OpenDebridPublicStreamRequest{}
	}
	resp, err := svc.OpenDebridPublicStream(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			st := c.Status()
			return nil, &FeatureUnsupportedError{Feature: FeatureDebrid, DaemonVersion: st.Version, DaemonAddr: st.GRPCAddr}
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned empty OpenDebridPublicStream response")
	}
	if strings.TrimSpace(resp.GetStreamUrl()) == "" {
		return nil, errors.New("peerpolisd returned empty Debrid stream_url")
	}
	return resp, nil
}

// GetTransferStatus returns active/recent transfer snapshots, optionally filtered.
func (c *Client) GetTransferStatus(ctx context.Context, req *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.GetTransferStatusRequest{}
	}
	resp, err := svc.GetTransferStatus(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			st := c.Status()
			return nil, &FeatureUnsupportedError{Feature: FeatureTransfers, DaemonVersion: st.Version, DaemonAddr: st.GRPCAddr}
		}
		return nil, err
	}
	return resp, nil
}

// WatchTransfers opens the server-streaming transfer telemetry feed.
func (c *Client) WatchTransfers(ctx context.Context, req *pbv1.WatchTransfersRequest) (grpc.ServerStreamingClient[pbv1.TransferStatusEvent], error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.WatchTransfersRequest{}
	}
	stream, err := svc.WatchTransfers(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			st := c.Status()
			return nil, &FeatureUnsupportedError{Feature: FeatureTransfers, DaemonVersion: st.Version, DaemonAddr: st.GRPCAddr}
		}
		return nil, err
	}
	return stream, nil
}

// FormatTransferState strips the protobuf prefix for stable JSON.
func FormatTransferState(s pbv1.TransferState) string {
	return strings.TrimPrefix(s.String(), "TRANSFER_STATE_")
}

// FormatTransferSourceKind strips the protobuf prefix for stable JSON.
func FormatTransferSourceKind(s pbv1.TransferSourceKind) string {
	return strings.TrimPrefix(s.String(), "TRANSFER_SOURCE_KIND_")
}

// FormatTransferEventKind strips the protobuf prefix for stable JSON.
func FormatTransferEventKind(s pbv1.TransferEventKind) string {
	return strings.TrimPrefix(s.String(), "TRANSFER_EVENT_KIND_")
}
