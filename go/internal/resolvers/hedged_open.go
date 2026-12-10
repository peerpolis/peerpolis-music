package resolvers

import (
	"context"
	"errors"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// UI Milestone 63 (D3): a hedged, budgeted playback open.
//
// The play path has one silence deadline shared with stream.resolve. When the
// ranked primary needs a BEP 9 inspection (or keeps the user waiting), the app
// may race it against the direct-playback fallback (YouTube Music) and keep the
// first stream URL that becomes ready. This is the only place where two opens
// run for one track; the loser is cancelled as soon as the winner is known.

// OpenBudget bounds one interactive open. A zero Deadline means "no extra
// deadline beyond ctx" (tests and non-interactive callers).
type OpenBudget struct {
	Deadline    time.Time
	MaxAttempts int
	// HedgeCandidate is the direct-playback fallback. nil disables hedging.
	HedgeCandidate *StreamCandidate
	// HedgeAfter delays the hedge for a fast primary. Zero (or a primary that
	// needs an inspection) starts the hedge immediately.
	HedgeAfter time.Duration
}

// candidateNeedsInspection mirrors openSingleCandidate's fast-path rules: only a
// Tier 4 public-swarm candidate without a known file index pays a BEP 9 inspect.
func candidateNeedsInspection(c StreamCandidate) bool {
	if c.Tier != TierExternal || c.FileIndex != nil && *c.FileIndex >= 0 {
		return false
	}
	switch c.Delivery {
	case DeliveryArchive, DeliveryYouTubeMusic, DeliveryDebrid:
		return false
	}
	return true
}

func queueContainsCandidate(queue []StreamCandidate, candidate StreamCandidate) bool {
	key := candidateAttemptKey(candidate)
	if key == "" {
		return false
	}
	for _, c := range queue {
		if candidateAttemptKey(c) == key {
			return true
		}
	}
	return false
}

// OpenBestCandidateBudgeted opens the ranked queue under budget.Deadline and, when
// a hedge candidate is supplied, races it against the primary: a primary that
// needs an inspection starts the hedge immediately, a fast primary starts it
// after budget.HedgeAfter. The first successful open wins, the other is
// cancelled, and the result reports whether the hedge won.
func (r *StreamResolver) OpenBestCandidateBudgeted(
	ctx context.Context,
	candidates []StreamCandidate,
	track metadata.TrackMeta,
	quality string,
	budget OpenBudget,
) (OpenCandidateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !budget.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, budget.Deadline)
		defer cancel()
	}
	if budget.MaxAttempts <= 0 {
		budget.MaxAttempts = defaultOpenFallbackMaxTries
	}
	if budget.MaxAttempts > 5 {
		budget.MaxAttempts = 5
	}

	hedge := budget.HedgeCandidate
	if hedge != nil && (hedge.CandidateID == "" && hedge.YouTubeVideoID == "" || queueContainsCandidate(candidates, *hedge)) {
		hedge = nil
	}

	primaryCtx, primaryCancel := context.WithCancel(ctx)
	defer primaryCancel()
	hedgeCtx, hedgeCancel := context.WithCancel(ctx)
	defer hedgeCancel()

	type openOutcome struct {
		res   OpenCandidateResult
		err   error
		hedge bool
	}
	outcomes := make(chan openOutcome, 2)

	go func() {
		res, err := r.OpenBestCandidate(primaryCtx, candidates, track, quality, budget.MaxAttempts)
		outcomes <- openOutcome{res: res, err: err}
	}()

	hedgeAfter := budget.HedgeAfter
	if hedge != nil && (len(candidates) == 0 || candidateNeedsInspection(candidates[0])) {
		hedgeAfter = 0
	}
	hedgeStarted := false
	startHedge := func() {
		if hedge == nil || hedgeStarted {
			return
		}
		hedgeStarted = true
		go func() {
			res, err := r.OpenCandidate(hedgeCtx, *hedge, track, quality)
			outcomes <- openOutcome{res: res, err: err, hedge: true}
		}()
	}

	var (
		timerC  <-chan time.Time
		timer   *time.Timer
		pending = 1
		lastErr error
	)
	if hedge != nil {
		if hedgeAfter <= 0 {
			startHedge()
			pending = 2
		} else {
			timer = time.NewTimer(hedgeAfter)
			defer timer.Stop()
			timerC = timer.C
		}
	}

	for pending > 0 {
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return OpenCandidateResult{}, lastErr
			}
			return OpenCandidateResult{}, ctx.Err()
		case <-timerC:
			timerC = nil
			startHedge()
			pending = 2
		case out := <-outcomes:
			pending--
			if out.err == nil {
				primaryCancel()
				hedgeCancel()
				if out.hedge {
					out.res.HedgeUsed = true
					out.res.HedgeReason = hedgeReasonFor(candidates, budget)
				}
				return out.res, nil
			}
			lastErr = out.err
			if out.hedge {
				continue
			}
			// A failed primary never leaves the user waiting for the hedge.
			if hedge != nil && !hedgeStarted {
				startHedge()
				pending++
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no stream candidate could be opened")
	}
	return OpenCandidateResult{}, lastErr
}

func hedgeReasonFor(candidates []StreamCandidate, budget OpenBudget) string {
	if len(candidates) == 0 {
		return "primary_failed"
	}
	if candidateNeedsInspection(candidates[0]) {
		return "inspection_required"
	}
	if budget.HedgeAfter > 0 {
		return "primary_slow"
	}
	return "primary_failed"
}
