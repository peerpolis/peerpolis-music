package daemon

import (
	"context"
	"io"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// PumpYouTubeJobEvents streams live YouTube job updates from peerpolisd until
// ctx is canceled. When the daemon does not support FeatureYouTube or is
// temporarily disconnected, it waits quietly with exponential backoff before
// retrying so older daemons incur zero log noise.
func (c *Client) PumpYouTubeJobEvents(ctx context.Context, minIntervalMS uint32, onEvent func(*pbv1.YouTubeJobEvent)) {
	if c == nil || onEvent == nil {
		return
	}
	if minIntervalMS == 0 {
		minIntervalMS = 250
	}
	backoff := 250 * time.Millisecond
	const maxBackoff = 5 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		if !c.IsConnected() || !c.SupportsYouTube() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < maxBackoff {
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			}
			continue
		}

		stream, err := c.WatchYouTubeJobs(ctx, &pbv1.WatchYouTubeJobsRequest{MinIntervalMs: minIntervalMS})
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < maxBackoff {
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			}
			continue
		}

		backoff = 250 * time.Millisecond
		for {
			ev, recvErr := stream.Recv()
			if recvErr != nil {
				if recvErr == io.EOF || ctx.Err() != nil {
					break
				}
				break
			}
			if ev != nil {
				onEvent(ev)
			}
		}
	}
}
