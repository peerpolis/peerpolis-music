package app

import (
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// albumSourcesProgressEvent is the additive event payload for album.sources.resolve.
// Sources are upserts keyed by source_key; source_id stays empty until the final
// response creates the source session.
type albumSourcesProgressEvent struct {
	ClientToken     string                      `json:"client_token"`
	Seq             int                         `json:"seq"`
	Phase           string                      `json:"phase"`
	Sources         []AlbumSourceDTO            `json:"sources,omitempty"`
	RankedKeys      []string                    `json:"ranked_keys,omitempty"`
	Provider        *resolvers.ProviderProgress `json:"provider,omitempty"`
	ProvidersTotal  int                         `json:"providers_total"`
	ProvidersDone   int                         `json:"providers_done"`
	ProvidersFailed int                         `json:"providers_failed"`
	InspectDone     int                         `json:"inspect_done"`
	InspectTotal    int                         `json:"inspect_total"`
	Partial         bool                        `json:"partial"`
	ElapsedMS       int64                       `json:"elapsed_ms"`
	// UI M33: Debrid phase counters. These are independent of the search provider
	// counters above and must not drive the search progress bar.
	DebridProvidersDone  int  `json:"debrid_providers_done,omitempty"`
	DebridProvidersTotal int  `json:"debrid_providers_total,omitempty"`
	DebridDone           bool `json:"debrid_done,omitempty"`
}

type albumSourcesProgressEmitter struct {
	mu        sync.Mutex
	emit      func(string, any) error
	mapSource func(resolvers.AlbumSource) AlbumSourceDTO
	token     string
	started   time.Time
	seq       int
}

func newAlbumSourcesProgressEmitter(
	token string,
	emit func(string, any) error,
	mapSource func(resolvers.AlbumSource) AlbumSourceDTO,
) *albumSourcesProgressEmitter {
	return &albumSourcesProgressEmitter{
		emit:      emit,
		mapSource: mapSource,
		token:     token,
		started:   time.Now(),
	}
}

func (e *albumSourcesProgressEmitter) handle(p resolvers.AlbumSourcesProgress) {
	if e == nil || e.emit == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq++
	ev := albumSourcesProgressEvent{
		ClientToken:     e.token,
		Seq:             e.seq,
		Phase:           p.Phase,
		Provider:        p.Provider,
		ProvidersTotal:  p.ProvidersTotal,
		ProvidersDone:   p.ProvidersDone,
		ProvidersFailed: p.ProvidersFailed,
		InspectDone:     p.InspectDone,
		InspectTotal:    p.InspectTotal,
		Partial:         true,
		ElapsedMS:       p.ElapsedMS,
	}
	if ev.ElapsedMS <= 0 {
		ev.ElapsedMS = time.Since(e.started).Milliseconds()
	}
	for _, src := range p.Sources {
		if e.mapSource == nil {
			continue
		}
		ev.Sources = append(ev.Sources, e.mapSource(src))
	}
	_ = e.emit("album.sources.progress", ev)
}

// emitDebrid sends a post-final availability update. Rows are full AlbumSourceDTOs keyed by
// source_key, and RankedKeys carries the full Go-ordered SourceKey list after re-ranking.
func (e *albumSourcesProgressEmitter) emitDebrid(rows []AlbumSourceDTO, rankedKeys []string, providersDone, providersTotal int, finished bool) {
	if e == nil || e.emit == nil {
		return
	}
	if len(rows) == 0 && !finished {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq++
	ev := albumSourcesProgressEvent{
		ClientToken:          e.token,
		Seq:                  e.seq,
		Phase:                "debrid",
		Sources:              rows,
		RankedKeys:           rankedKeys,
		Partial:              true,
		ElapsedMS:            time.Since(e.started).Milliseconds(),
		DebridProvidersDone:  providersDone,
		DebridProvidersTotal: providersTotal,
		DebridDone:           finished,
	}
	_ = e.emit("album.sources.progress", ev)
}
