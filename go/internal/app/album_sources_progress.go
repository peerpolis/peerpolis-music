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
	Provider        *resolvers.ProviderProgress `json:"provider,omitempty"`
	ProvidersTotal  int                         `json:"providers_total"`
	ProvidersDone   int                         `json:"providers_done"`
	ProvidersFailed int                         `json:"providers_failed"`
	InspectDone     int                         `json:"inspect_done"`
	InspectTotal    int                         `json:"inspect_total"`
	Partial         bool                        `json:"partial"`
	ElapsedMS       int64                       `json:"elapsed_ms"`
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
