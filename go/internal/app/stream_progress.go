package app

import (
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

const (
	// maxPartialCandidatesPerEvent bounds one provider delta; maxPartialCandidatesTotal
	// bounds the provisional list the client may accumulate before the final ranked response.
	maxPartialCandidatesPerEvent = 10
	maxPartialCandidatesTotal    = 40
)

// streamResolveProgressEvent is the additive event payload for UI M35. It mirrors
// the fields documented in the M35 plan; no daemon RPC or proto field is involved.
type streamResolveProgressEvent struct {
	ResolveToken      string                      `json:"resolve_token"`
	Seq               int                         `json:"seq"`
	Phase             string                      `json:"phase"`
	TrackKey          string                      `json:"track_key,omitempty"`
	Provider          *resolvers.ProviderProgress `json:"provider,omitempty"`
	Candidates        []resolvers.StreamCandidate `json:"candidates,omitempty"`
	ExternalPhase     string                      `json:"external_phase,omitempty"`
	ExternalAvailable bool                        `json:"external_available"`
	ExternalQueried   bool                        `json:"external_queried"`
	LocalPlayable     bool                        `json:"local_playable"`
	ProvidersTotal    int                         `json:"providers_total"`
	ProvidersDone     int                         `json:"providers_done"`
	ProvidersFailed   int                         `json:"providers_failed"`
	Partial           bool                        `json:"partial"`
	ElapsedMS         int64                       `json:"elapsed_ms"`
}

// streamResolveProgressEmitter serializes provider-goroutine progress into ordered
// events, deduplicates candidates against the final identity contract, caps payloads
// and seeds the candidate cache so a provisional row can be copied or pinned.
type streamResolveProgressEmitter struct {
	mu       sync.Mutex
	emit     func(string, any) error
	seed     func(resolvers.StreamCandidate)
	token    string
	trackKey string
	started  time.Time
	seq      int
	seen     map[string]struct{}
	emitted  int
	done     int
	failed   int
}

func newStreamResolveProgressEmitter(
	token, trackKey string,
	emit func(string, any) error,
	seed func(resolvers.StreamCandidate),
) *streamResolveProgressEmitter {
	return &streamResolveProgressEmitter{
		emit:     emit,
		seed:     seed,
		token:    token,
		trackKey: trackKey,
		started:  time.Now(),
		seen:     make(map[string]struct{}),
	}
}

func (e *streamResolveProgressEmitter) handle(p resolvers.ResolveProgress) {
	if e == nil || e.emit == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	e.seq++
	ev := streamResolveProgressEvent{
		ResolveToken:      e.token,
		Seq:               e.seq,
		Phase:             string(p.Phase),
		TrackKey:          e.trackKey,
		Provider:          p.Provider,
		ExternalPhase:     p.ExternalPhase,
		ExternalAvailable: p.ExternalAvailable,
		ExternalQueried:   p.ExternalQueried,
		LocalPlayable:     p.LocalPlayable,
		ProvidersTotal:    p.ProvidersTotal,
		ProvidersDone:     p.ProvidersDone,
		ProvidersFailed:   p.ProvidersFailed,
		Partial:           true,
		ElapsedMS:         p.ElapsedMS,
	}
	if ev.ElapsedMS <= 0 {
		ev.ElapsedMS = time.Since(e.started).Milliseconds()
	}

	if p.Phase == resolvers.ResolvePhaseProvider {
		e.done++
		if p.Provider != nil && (p.Provider.State == "error" || p.Provider.State == "timeout") {
			e.failed++
		}
	}
	if p.Phase == resolvers.ResolvePhaseExternalDone {
		if p.ProvidersDone > e.done {
			e.done = p.ProvidersDone
		}
		if p.ProvidersFailed > e.failed {
			e.failed = p.ProvidersFailed
		}
	}
	ev.ProvidersDone = e.done
	ev.ProvidersFailed = e.failed

	for _, candidate := range p.Candidates {
		if e.emitted >= maxPartialCandidatesTotal || len(ev.Candidates) >= maxPartialCandidatesPerEvent {
			break
		}
		key := partialCandidateKey(candidate)
		if key != "" {
			if _, ok := e.seen[key]; ok {
				continue
			}
			e.seen[key] = struct{}{}
		}
		ev.Candidates = append(ev.Candidates, candidate)
		e.emitted++
		if e.seed != nil {
			e.seed(candidate)
		}
	}

	_ = e.emit("stream.resolve.progress", ev)
}

// partialCandidateKey mirrors deduplicateExternalCandidates: Tier 4 dedupes by
// normalized info hash (falling back to candidate id/magnet); Tier 1-3 by candidate id.
func partialCandidateKey(c resolvers.StreamCandidate) string {
	if c.Tier >= resolvers.TierExternal {
		if h := strings.ToLower(strings.TrimSpace(c.InfoHash)); h != "" {
			return "h:" + h
		}
	}
	if id := strings.TrimSpace(c.CandidateID); id != "" {
		return "c:" + id
	}
	if m := strings.TrimSpace(c.MagnetURI); m != "" {
		return "m:" + m
	}
	return ""
}
