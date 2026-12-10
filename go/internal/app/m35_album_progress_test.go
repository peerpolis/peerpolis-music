package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m35AlbumProvider struct {
	infoHash string
}

func (p *m35AlbumProvider) ID() string    { return "m35-album" }
func (p *m35AlbumProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m35AlbumProvider) Name() string  { return "M35 Album Addon" }
func (p *m35AlbumProvider) Priority() int { return 1 }
func (p *m35AlbumProvider) Resolve(_ context.Context, track metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return []resolvers.StreamCandidate{{
		Tier:         resolvers.TierExternal,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     p.infoHash,
		ProviderID:   "m35-album",
		ProviderName: "M35 Album Addon",
		ReleaseTitle: "M35 Album",
		FileName:     track.Title + ".flac",
		Seeders:      12,
		Codec:        "FLAC",
	}}, nil
}

type m35AlbumBridge struct {
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (b *m35AlbumBridge) SupportsExternalStreams() bool { return true }

func (b *m35AlbumBridge) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    req.GetInfoHash(),
		TorrentName: "M35 Album",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "01 M35 Track.flac", SizeBytes: 1000},
			{FileIndex: 1, Path: "02 M35 Track Two.flac", SizeBytes: 1000},
			{FileIndex: 2, Path: "03 M35 Track Three.flac", SizeBytes: 1000},
		},
	}, nil
}

func (b *m35AlbumBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, errors.New("unused")
}

func m35MethodCall(r *Router, method string, payload map[string]any) (bool, map[string]any, string) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, nil, err.Error()
	}
	env := r.Call(context.Background(), method, raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(env, &out); err != nil {
		return false, nil, err.Error()
	}
	return out.OK, out.Data, firstNonEmpty(out.Code, out.Error)
}

func TestM35AlbumSourcesEmitsProvisionalSourceBeforeInspectCompletes(t *testing.T) {
	r, capture := startM35Router(t)
	infoHash := strings.Repeat("d", 40)
	r.resolver.RegisterExternalResolver(&m35AlbumProvider{infoHash: infoHash})
	bridge := &m35AlbumBridge{release: make(chan struct{}), started: make(chan struct{})}
	r.resolver.SetExternalBridge(bridge)

	tracks := []map[string]any{
		{"recording_mbid": "rec-alb-1", "title": "M35 Track", "artist_name": "Artist", "album_title": "M35 Album", "track_number": 1},
		{"recording_mbid": "rec-alb-2", "title": "M35 Track Two", "artist_name": "Artist", "album_title": "M35 Album", "track_number": 2},
		{"recording_mbid": "rec-alb-3", "title": "M35 Track Three", "artist_name": "Artist", "album_title": "M35 Album", "track_number": 3},
	}
	type result struct {
		ok   bool
		data map[string]any
		msg  string
	}
	done := make(chan result, 1)
	go func() {
		ok, data, msg := m35MethodCall(r, "album.sources.resolve", map[string]any{
			"album_mbid":       "alb-m35",
			"album_title":      "M35 Album",
			"artist_name":      "Artist",
			"client_token":     "alb:t1",
			"tracks":           tracks,
			"include_external": true,
		})
		done <- result{ok: ok, data: data, msg: msg}
	}()

	var pending map[string]any
	deadline := time.After(3 * time.Second)
	for pending == nil {
		select {
		case ev := <-capture.ch:
			if ev.eventType != "album.sources.progress" {
				continue
			}
			var payload map[string]any
			_ = json.Unmarshal([]byte(ev.payload), &payload)
			if payload["phase"] != "provider" {
				continue
			}
			if sources, ok := payload["sources"].([]any); ok && len(sources) > 0 {
				source, _ := sources[0].(map[string]any)
				if source["inspect_state"] == "pending" && source["source_key"] != "" {
					pending = source
				}
			}
		case <-deadline:
			t.Fatal("no provisional album source before the inspect completed")
		}
	}
	if pending["downloadable"] == true {
		t.Fatalf("provisional source must not be downloadable: %+v", pending)
	}
	select {
	case <-done:
		t.Fatal("album.sources.resolve returned before the inspect was released")
	default:
	}

	close(bridge.release)
	select {
	case res := <-done:
		if !res.ok {
			t.Fatalf("album.sources.resolve failed: %s", res.msg)
		}
		session, _ := res.data["session_id"].(string)
		if session == "" {
			t.Fatalf("final response has no session_id: %+v", res.data)
		}
		sources, _ := res.data["sources"].([]any)
		if len(sources) == 0 {
			t.Fatalf("final response has no sources: %+v", res.data)
		}
		source, _ := sources[0].(map[string]any)
		if source["source_key"] == "" || source["source_id"] == "" {
			t.Fatalf("final source identity missing: %+v", source)
		}
		if source["inspect_state"] != "inspected" {
			t.Fatalf("final inspect_state = %v, want inspected", source["inspect_state"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("album.sources.resolve did not return after inspect release")
	}

	foundInspect := false
	for _, ev := range capture.all() {
		if ev.eventType != "album.sources.progress" {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal([]byte(ev.payload), &payload)
		if payload["phase"] == "inspect" {
			foundInspect = true
		}
	}
	if !foundInspect {
		t.Fatal("no album.sources.progress inspect update")
	}
}

func TestM35AlbumSourcesCancelUsesResolveKey(t *testing.T) {
	r, _ := startM35Router(t)
	infoHash := strings.Repeat("e", 40)
	r.resolver.RegisterExternalResolver(&m35AlbumProvider{infoHash: infoHash})
	bridge := &m35AlbumBridge{release: make(chan struct{}), started: make(chan struct{})}
	r.resolver.SetExternalBridge(bridge)
	tracks := []map[string]any{
		{"recording_mbid": "rec-alb-c1", "title": "M35 Track", "artist_name": "Artist", "album_title": "M35 Album"},
	}
	done := make(chan struct{}, 1)
	go func() {
		_, _, _ = m35MethodCall(r, "album.sources.resolve", map[string]any{
			"album_title":      "M35 Album",
			"artist_name":      "Artist",
			"client_token":     "alb:cancel",
			"tracks":           tracks,
			"include_external": true,
		})
		done <- struct{}{}
	}()
	select {
	case <-bridge.started:
	case <-time.After(3 * time.Second):
		t.Fatal("inspect did not start")
	}
	ok, data, msg := m35MethodCall(r, "album.sources.cancel", map[string]any{
		"album_title":  "M35 Album",
		"artist_name":  "Artist",
		"client_token": "alb:cancel",
	})
	if !ok || data["canceled"] != true {
		t.Fatalf("cancel response = ok:%v data:%+v msg:%s", ok, data, msg)
	}
	close(bridge.release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("resolve did not return after cancel")
	}
}

// UI Milestone 60 extension: a budget timeout keeps the rows that already
// streamed instead of collapsing them into an empty list.
func TestM35AlbumSourcesTimeoutKeepsProvisionalRows(t *testing.T) {
	r, _ := startM35Router(t)
	plan := m60TestPlan()
	plan.AlbumTotal = 250 * time.Millisecond
	plan.AlbumProviderPhase = 100 * time.Millisecond
	plan.AlbumInspectCall = 80 * time.Millisecond
	plan.AlbumGrace = 0
	r.budgetOverride = &plan

	gate := make(chan struct{})
	r.resolver.RegisterExternalResolver(&m60Provider{
		id: "m35-to-fast", kind: resolvers.ProviderKindTorznab, name: "M35 Fast",
		cands: []resolvers.StreamCandidate{m60FastCandidate(strings.Repeat("f", 40))},
	})
	r.resolver.RegisterExternalResolver(&m60Provider{
		id: "m35-to-slow", kind: resolvers.ProviderKindTorznab, name: "M35 Slow", gate: gate,
	})
	r.resolver.SetExternalBridge(&m60Bridge{})

	tracks := []map[string]any{
		{"recording_mbid": "rec-m35-to-1", "title": "M60 Track", "artist_name": "M60 Artist", "album_title": "M60 Album"},
		{"recording_mbid": "rec-m35-to-2", "title": "M60 Track Two", "artist_name": "M60 Artist", "album_title": "M60 Album"},
	}
	ok, data, msg := m35MethodCall(r, "album.sources.resolve", map[string]any{
		"album_mbid": "alb-m35-timeout", "album_title": "M60 Album", "artist_name": "M60 Artist",
		"client_token": "alb:m35-timeout", "tracks": tracks, "include_external": true,
	})
	if !ok {
		t.Fatalf("album.sources.resolve: %s", msg)
	}
	if data["complete"] == true || data["partial"] != true {
		t.Fatalf("timeout contract = complete:%v partial:%v", data["complete"], data["partial"])
	}
	sources, _ := data["sources"].([]any)
	if len(sources) == 0 {
		t.Fatalf("timed-out pass discarded its provisional rows: %+v", data)
	}
	close(gate)
}
