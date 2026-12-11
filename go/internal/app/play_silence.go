package app

import (
	"context"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 63 (D2/D5): playback silence accounting and the per-track search
// single-flight. Everything here is pure decision code: no I/O, no provider
// calls, no settings writes.

const (
	// searchPassDedupeWindow is how long an identical resolve token is treated as
	// the same in-flight pass. The client never re-sends a pass, so this only
	// protects older callers that retry.
	searchPassDedupeWindow = 5 * time.Second
)

type searchPass struct {
	token   string
	started time.Time
	cancel  context.CancelFunc
}

// beginSearchPass registers an interactive search for a canonical track key.
// A repeated token inside the dedupe window returns deduped=true and does no
// work; a different token supersedes and cancels the previous pass so two
// searches for the same track never run side by side.
func (r *Router) beginSearchPass(trackKey, token string, cancel context.CancelFunc) bool {
	if r == nil || trackKey == "" {
		return false
	}
	if r.searchPasses == nil {
		r.searchPasses = make(map[string]*searchPass)
	}
	r.searchPassMu.Lock()
	defer r.searchPassMu.Unlock()
	if existing := r.searchPasses[trackKey]; existing != nil {
		if token != "" && existing.token == token && time.Since(existing.started) < searchPassDedupeWindow {
			return true
		}
		if existing.cancel != nil {
			existing.cancel()
		}
	}
	r.searchPasses[trackKey] = &searchPass{token: token, started: time.Now(), cancel: cancel}
	return false
}

// endSearchPass removes the entry only when it still belongs to this token, so a
// superseding pass is never deleted by the pass it replaced.
func (r *Router) endSearchPass(trackKey, token string) {
	if r == nil || trackKey == "" {
		return
	}
	r.searchPassMu.Lock()
	defer r.searchPassMu.Unlock()
	if existing := r.searchPasses[trackKey]; existing != nil && existing.token == token {
		delete(r.searchPasses, trackKey)
	}
}

// playSilenceNotice is the user-visible state when the direct-playback fallback
// won the hedge race. Copy lives here so QML never composes playback policy.
func playSilenceNotice(res resolvers.OpenCandidateResult) string {
	if !res.HedgeUsed {
		return ""
	}
	return "Playing from YouTube Music — still searching other sources."
}

// noAudioCopy explains an open that ended without audio inside the silence
// budget. It names the actual capability state instead of a generic failure.
func noAudioCopy(ytState string, hedgeAvailable bool) string {
	if hedgeAvailable && strings.EqualFold(ytState, "disabled") {
		return "No source could start in time. YouTube Music is disabled in Settings → Addons."
	}
	if hedgeAvailable {
		return "YouTube Music could not start this track (restricted or unavailable)."
	}
	return "No source could start within the playback deadline. Check your addons in Settings."
}

// silenceBudget is the effective maximum silence for one play: the configured
// track budget plus the YouTube extraction reserve, floored and capped so a
// short budget cannot make YouTube Music unplayable and a long one cannot hide
// an unbounded wait.
func silenceBudget(plan sourceBudgetPlan) time.Duration {
	if plan.MaxSilence > 0 {
		return plan.MaxSilence
	}
	total := plan.TrackTotal
	if total <= 0 {
		total = time.Duration(config.DefaultTrackSourceBudgetSec) * time.Second
	}
	reserve := total / 2
	if reserve < 3*time.Second {
		reserve = 3 * time.Second
	}
	if reserve > 8*time.Second {
		reserve = 8 * time.Second
	}
	silence := total + reserve
	if silence < 12*time.Second {
		silence = 12 * time.Second
	}
	if silence > 40*time.Second {
		silence = 40 * time.Second
	}
	return silence
}

// hedgeAfter is the delay before racing the fallback against a fast primary.
// A primary that needs a BEP 9 inspection is hedged immediately by the resolver.
func hedgeAfter(plan sourceBudgetPlan, deadline time.Time) time.Duration {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0
	}
	reserve := plan.YouTubeReserve
	if reserve <= 0 {
		reserve = 5 * time.Second
	}
	delay := remaining - reserve
	if delay < time.Second {
		return 0
	}
	return delay
}

// silenceDeadline computes the absolute deadline for an open request. A client
// deadline (remaining silence) can only shorten it, never extend it.
func silenceDeadline(plan sourceBudgetPlan, clientDeadlineMS int64) time.Time {
	deadline := time.Now().Add(silenceBudget(plan))
	// UI M63 fix: a stale client deadline (an old play attempt) used to be sent as
	// 1 s, guaranteeing a context-deadline failure for slow providers such as
	// YouTube Music. Anything below the floor is treated as "no client deadline"
	// so the server derives the full silence budget instead.
	if clientDeadlineMS >= minClientDeadlineMS {
		candidate := time.Now().Add(time.Duration(clientDeadlineMS) * time.Millisecond)
		if candidate.Before(deadline) {
			deadline = candidate
		}
	}
	return deadline
}

// minClientDeadlineMS is the smallest client-supplied open deadline the server
// honors; smaller values come from a stale play attempt and cannot succeed.
const minClientDeadlineMS int64 = 2000
