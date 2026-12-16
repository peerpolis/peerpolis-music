package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

type m96Event struct {
	eventType string
	payload   map[string]any
	at        time.Time
}

type m96Capture struct {
	mu     sync.Mutex
	events []m96Event
}

func (c *m96Capture) emit(eventType, payloadJSON string) {
	var payload map[string]any
	_ = json.Unmarshal([]byte(payloadJSON), &payload)
	c.mu.Lock()
	c.events = append(c.events, m96Event{eventType: eventType, payload: payload, at: time.Now()})
	c.mu.Unlock()
}

func (c *m96Capture) snapshot() []m96Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]m96Event, len(c.events))
	copy(out, c.events)
	return out
}

func (c *m96Capture) patches(eventType, mbid string) []m96Event {
	out := make([]m96Event, 0)
	for _, ev := range c.snapshot() {
		if ev.eventType != eventType {
			continue
		}
		if mbid != "" && fmt.Sprint(ev.payload["mbid"]) != mbid {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func (c *m96Capture) waitFor(t *testing.T, timeout time.Duration, desc string, pred func([]m96Event) bool) []m96Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		events := c.snapshot()
		if pred(events) {
			return events
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; events=%d", desc, len(events))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func m96PNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 30, G: 160, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func startM96Router(t *testing.T, endpoints metadata.Endpoints) (*Router, *m96Capture) {
	t.Helper()
	capture := &m96Capture{}
	cfg := isolatedConfig(t, endpoints)
	cfg.LogLevel = "error"
	r := NewRouter(cfg, capture.emit)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	return r, capture
}

func callM96OK(t *testing.T, r *Router, method string, payload any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal %s: %v", method, err)
	}
	resp := r.Call(context.Background(), method, raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal(resp, &env); err != nil || !env.OK {
		t.Fatalf("%s failed: %s (err=%v)", method, string(resp), err)
	}
	return env.Data
}

func m96Section(events []m96Event, section string) (m96Event, bool) {
	for _, ev := range events {
		if fmt.Sprint(ev.payload["section"]) == section {
			return ev, true
		}
	}
	return m96Event{}, false
}

func TestM96ProgressiveArtistReturnsFastBeforeSlowCoversAndStreamsPatches(t *testing.T) {
	t.Parallel()
	pngBytes := m96PNG(t)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mb/artist/art-1":
			time.Sleep(10 * time.Millisecond)
			_, _ = w.Write([]byte(`{
				"id":"art-1","name":"Daft Punk","country":"FR",
				"release-groups":[
					{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12"},
					{"id":"rg-s1","title":"One More Time","primary-type":"Single","first-release-date":"2000-11-13"}
				]
			}`))
		case "/lb/1/popularity/top-recordings-for-artist/art-1":
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-1","recording_name":"One More Time","release_group_mbid":"rg-1","release_name":"Discovery","length":320000}]`))
		case "/lb/similar-artists/json":
			_, _ = w.Write([]byte(`[{"artist_mbid":"sim-1","name":"Similar One","score":0.9}]`))
		case "/deezer/search/artist":
			q := strings.ToLower(r.URL.Query().Get("q"))
			switch q {
			case "daft punk":
				_, _ = fmt.Fprintf(w, `{"data":[{"id":1,"name":"Daft Punk","picture_big":"%s/img/daft.png"}]}`, srvURL)
			case "similar one":
				_, _ = fmt.Fprintf(w, `{"data":[{"id":2,"name":"Similar One","picture_big":"%s/img/sim1.png"}]}`, srvURL)
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case "/img/daft.png", "/img/sim1.png":
			_, _ = w.Write(pngBytes)
		case "/caa/release-group/rg-1/front-250", "/caa/release-group/rg-s1/front-250":
			time.Sleep(600 * time.Millisecond)
			_, _ = w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	router, capture := startM96Router(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		Deezer:          srv.URL + "/deezer",
	})
	defer router.Stop()

	start := time.Now()
	data := callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid":        "art-1",
		"progressive": true,
		"view_token":  "tok-art",
	})
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("progressive catalog.artist blocked for %v; must not wait for CAA", elapsed)
	}
	if data["mbid"] != "art-1" || data["name"] != "Daft Punk" {
		t.Fatalf("unexpected stage1 artist: %+v", data)
	}
	if enriching, _ := data["enriching"].(bool); !enriching {
		t.Fatalf("expected enriching=true: %+v", data)
	}
	if data["view_token"] != "tok-art" {
		t.Fatalf("view_token=%v", data["view_token"])
	}
	albums, _ := data["albums"].([]any)
	singles, _ := data["singles_and_eps"].([]any)
	if len(albums) != 1 || len(singles) != 1 {
		t.Fatalf("discography not returned in stage1: albums=%d singles=%d", len(albums), len(singles))
	}

	events := capture.waitFor(t, 8*time.Second, "artist done", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.artist.patch" &&
				fmt.Sprint(ev.payload["mbid"]) == "art-1" &&
				fmt.Sprint(ev.payload["section"]) == "done" {
				return true
			}
		}
		return false
	})
	for _, section := range []string{"popular_tracks", "popular_availability", "enrichment", "similar_artists", "album_cover", "similar_artist_avatar", "done"} {
		if _, ok := m96Section(events, section); !ok {
			t.Fatalf("missing catalog.artist.patch section %q; events=%+v", section, events)
		}
	}

	// Active albums bucket must be prioritized before the hidden singles bucket.
	firstAlbumCover := ""
	var rg1Cover, rgS1Cover map[string]any
	for _, ev := range events {
		if ev.eventType != "catalog.artist.patch" || fmt.Sprint(ev.payload["section"]) != "album_cover" {
			continue
		}
		if firstAlbumCover == "" {
			firstAlbumCover = fmt.Sprint(ev.payload["bucket"])
		}
		switch fmt.Sprint(ev.payload["release_group_mbid"]) {
		case "rg-1":
			rg1Cover = ev.payload
		case "rg-s1":
			rgS1Cover = ev.payload
		}
	}
	if firstAlbumCover != "albums" {
		t.Fatalf("first album_cover bucket = %q, want albums", firstAlbumCover)
	}
	if rg1Cover == nil || rgS1Cover == nil {
		t.Fatalf("missing album cover patches: rg1=%v rgs1=%v", rg1Cover, rgS1Cover)
	}
	indexOfSection := func(section string, match func(map[string]any) bool) int {
		for i, ev := range events {
			if ev.eventType == "catalog.artist.patch" && fmt.Sprint(ev.payload["section"]) == section && match(ev.payload) {
				return i
			}
		}
		return -1
	}
	idxAlbums := indexOfSection("album_cover", func(p map[string]any) bool { return fmt.Sprint(p["release_group_mbid"]) == "rg-1" })
	idxSingles := indexOfSection("album_cover", func(p map[string]any) bool { return fmt.Sprint(p["release_group_mbid"]) == "rg-s1" })
	if idxAlbums < 0 || idxSingles < 0 || idxAlbums >= idxSingles {
		t.Fatalf("albums cover not emitted before singles: albums=%d singles=%d", idxAlbums, idxSingles)
	}

	simEvent, _ := m96Section(events, "similar_artists")
	simList, _ := simEvent.payload["similar_artists"].([]any)
	if len(simList) != 1 {
		t.Fatalf("similar_artists payload = %+v", simEvent.payload)
	}
	simIDs, _ := simEvent.payload["similar_artist_mbids"].([]any)
	if len(simIDs) != 1 || simIDs[0] != "sim-1" {
		t.Fatalf("similar_artist_mbids = %+v", simEvent.payload["similar_artist_mbids"])
	}
	avatarEvent, _ := m96Section(events, "similar_artist_avatar")
	if fmt.Sprint(avatarEvent.payload["target_mbid"]) != "sim-1" ||
		fmt.Sprint(avatarEvent.payload["avatar_local_path"]) == "" {
		t.Fatalf("similar_artist_avatar payload = %+v", avatarEvent.payload)
	}

	enrichEvent, _ := m96Section(events, "enrichment")
	if fmt.Sprint(enrichEvent.payload["avatar_local_path"]) == "" {
		t.Fatalf("main artist avatar not enriched: %+v", enrichEvent.payload)
	}
	popsEvent, _ := m96Section(events, "popular_tracks")
	popList, _ := popsEvent.payload["popular_tracks"].([]any)
	if len(popList) != 1 {
		t.Fatalf("popular_tracks payload = %+v", popsEvent.payload)
	}
	doneEvent, _ := events[len(events)-1], true
	if fmt.Sprint(doneEvent.payload["section"]) != "done" {
		// done may not be the very last if other event raced; find explicitly.
		doneEvent, _ = m96Section(events, "done")
	}
	if v, ok := doneEvent.payload["enriching"].(bool); !ok || v {
		t.Fatalf("done patch must carry enriching=false: %+v", doneEvent.payload)
	}
}

func TestM96ProgressiveAlbumStartsCoverInParallelAndStreamsAvailability(t *testing.T) {
	t.Parallel()
	pngBytes := m96PNG(t)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mb/release-group/rg-1":
			time.Sleep(10 * time.Millisecond)
			_, _ = w.Write([]byte(`{
				"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12",
				"artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}],
				"releases":[{"id":"rel-1","status":"Official","date":"2001-03-12"}]
			}`))
		case "/mb/release/rel-1":
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte(`{
				"id":"rel-1","title":"Discovery","date":"2001-03-12",
				"media":[{"position":1,"tracks":[
					{"id":"t-1","position":1,"title":"One More Time","length":320000,"recording":{"id":"rec-1","title":"One More Time","length":320000}},
					{"id":"t-2","position":2,"title":"Aerodynamic","length":212000,"recording":{"id":"rec-2","title":"Aerodynamic","length":212000}}
				]}]
			}`))
		case "/caa/release-group/rg-1/front-500":
			time.Sleep(900 * time.Millisecond)
			_, _ = w.Write(pngBytes)
		default:
			_ = srvURL
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	router, capture := startM96Router(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		Deezer:          srv.URL + "/deezer",
	})
	defer router.Stop()

	type callResult struct {
		data    map[string]any
		elapsed time.Duration
	}
	resultCh := make(chan callResult, 1)
	start := time.Now()
	go func() {
		data := callM96OK(t, router, "catalog.album", map[string]any{
			"mbid":        "rg-1",
			"progressive": true,
			"view_token":  "tok-alb",
		})
		resultCh <- callResult{data: data, elapsed: time.Since(start)}
	}()

	// Early header patch must arrive while the release tracklist is still in flight.
	capture.waitFor(t, 500*time.Millisecond, "early album header patch", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.album.patch" && fmt.Sprint(ev.payload["section"]) == "header" &&
				fmt.Sprint(ev.payload["mbid"]) == "rg-1" && fmt.Sprint(ev.payload["title"]) == "Discovery" {
				return true
			}
		}
		return false
	})
	select {
	case res := <-resultCh:
		t.Fatalf("catalog.album returned too early before header could be observed: %+v", res.data)
	default:
	}

	var res callResult
	select {
	case res = <-resultCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for progressive catalog.album response")
	}
	responseAt := time.Now()
	if res.elapsed > 700*time.Millisecond {
		t.Fatalf("progressive catalog.album blocked on CAA: elapsed=%v", res.elapsed)
	}
	if res.data["title"] != "Discovery" || res.data["release_group_mbid"] != "rg-1" {
		t.Fatalf("unexpected album stage1: %+v", res.data)
	}
	if enriching, _ := res.data["enriching"].(bool); !enriching {
		t.Fatalf("expected enriching=true while CAA prefetch is in flight: %+v", res.data)
	}
	if res.data["view_token"] != "tok-alb" {
		t.Fatalf("view_token=%v", res.data["view_token"])
	}
	tracks, _ := res.data["tracks"].([]any)
	if len(tracks) != 2 {
		t.Fatalf("tracklist not returned in stage1: %+v", res.data["tracks"])
	}

	events := capture.waitFor(t, 5*time.Second, "album done", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.album.patch" && fmt.Sprint(ev.payload["mbid"]) == "rg-1" &&
				fmt.Sprint(ev.payload["section"]) == "done" {
				return true
			}
		}
		return false
	})
	headerEvent, _ := m96Section(events, "header")
	if fmt.Sprint(headerEvent.payload["artist_name"]) != "Daft Punk" ||
		fmt.Sprint(headerEvent.payload["release_type"]) != "Album" ||
		fmt.Sprint(headerEvent.payload["release_date"]) != "2001-03-12" {
		t.Fatalf("header patch = %+v", headerEvent.payload)
	}
	coverEvent, ok := m96Section(events, "cover")
	if !ok {
		t.Fatalf("missing cover patch: %+v", events)
	}
	if fmt.Sprint(coverEvent.payload["cover_full_path"]) == "" || fmt.Sprint(coverEvent.payload["accent_hex"]) == "" {
		t.Fatalf("cover patch = %+v", coverEvent.payload)
	}
	if !coverEvent.at.After(responseAt) {
		t.Fatalf("cover arrived before stage1 response: cover=%v response=%v", coverEvent.at, responseAt)
	}
	availEvent, ok := m96Section(events, "availability")
	if !ok {
		t.Fatalf("missing availability patch: %+v", events)
	}
	availTracks, _ := availEvent.payload["tracks"].([]any)
	if len(availTracks) != 2 {
		t.Fatalf("availability patch tracks = %+v", availEvent.payload)
	}
	doneEvent, _ := m96Section(events, "done")
	if v, ok := doneEvent.payload["enriching"].(bool); !ok || v {
		t.Fatalf("done patch must carry enriching=false: %+v", doneEvent.payload)
	}
	if doneEvent.at.Before(responseAt) {
		t.Fatalf("done emitted before stage1 response")
	}
}

func TestM96ProgressiveCancellationPreventsStalePatches(t *testing.T) {
	t.Parallel()
	pngBytes := m96PNG(t)
	var srvURL string
	slow := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/mb/artist/"):
			id := strings.TrimPrefix(r.URL.Path, "/mb/artist/")
			time.Sleep(5 * time.Millisecond)
			_, _ = fmt.Fprintf(w, `{"id":%q,"name":"Artist %s","release-groups":[]}`, id, id)
		case r.URL.Path == "/lb/1/popularity/top-recordings-for-artist/art-a":
			time.Sleep(400 * time.Millisecond)
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-a","recording_name":"Slow A","length":1000}]`))
		case strings.HasPrefix(r.URL.Path, "/lb/1/popularity/top-recordings-for-artist/art-b"):
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-b","recording_name":"Fast B","length":1000}]`))
		case r.URL.Path == "/lb/similar-artists/json":
			q := r.URL.Query().Get("artist_mbids")
			if q == "art-a" {
				time.Sleep(400 * time.Millisecond)
			}
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/deezer/search/artist":
			q := r.URL.Query().Get("q")
			if strings.Contains(q, "art-a") || strings.Contains(q, "art-b") {
				time.Sleep(400 * time.Millisecond)
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			_ = srvURL
			_ = pngBytes
			w.WriteHeader(http.StatusNotFound)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(slow))
	defer srv.Close()
	srvURL = srv.URL

	router, capture := startM96Router(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		Deezer:          srv.URL + "/deezer",
	})
	defer router.Stop()

	data := callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-a", "progressive": true, "view_token": "tok-a",
	})
	if enriching, _ := data["enriching"].(bool); !enriching {
		t.Fatalf("expected enriching true: %+v", data)
	}
	cancelResp := callM96OK(t, router, "catalog.cancel", map[string]any{
		"kind": "artist", "view_token": "tok-a",
	})
	if canceled, _ := cancelResp["canceled"].(bool); !canceled {
		t.Fatalf("catalog.cancel first = %+v", cancelResp)
	}
	again := callM96OK(t, router, "catalog.cancel", map[string]any{
		"kind": "artist", "view_token": "tok-a",
	})
	if canceled, _ := again["canceled"].(bool); canceled {
		t.Fatalf("catalog.cancel second should be false: %+v", again)
	}
	time.Sleep(600 * time.Millisecond)
	if events := capture.patches("catalog.artist.patch", "art-a"); len(events) != 0 {
		t.Fatalf("canceled artist job emitted stale patches: %+v", events)
	}

	// Superseding a slow artist A with a fast artist B also cancels A's patches.
	callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-a", "progressive": true, "view_token": "tok-a2",
	})
	// Make B cheap: cancel immediately after B response; use server fast for art-b was slow too
	// in LB/deezer, so just cancel with B token.
	callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-b", "progressive": true, "view_token": "tok-b",
	})
	callM96OK(t, router, "catalog.cancel", map[string]any{
		"kind": "artist", "view_token": "tok-b",
	})
	time.Sleep(600 * time.Millisecond)
	if events := capture.patches("catalog.artist.patch", "art-a"); len(events) != 0 {
		t.Fatalf("superseded artist A emitted stale patches: %+v", events)
	}
}

func TestM96ProgressiveStopCancelsActiveJobs(t *testing.T) {
	t.Parallel()
	pngBytes := m96PNG(t)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/mb/artist/"):
			_, _ = w.Write([]byte(`{"id":"art-stop","name":"Stop Artist","release-groups":[]}`))
		case strings.HasPrefix(r.URL.Path, "/lb/"):
			time.Sleep(2 * time.Second)
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/deezer/search/artist":
			time.Sleep(2 * time.Second)
			_, _ = w.Write([]byte(`{"data":[]}`))
		case strings.HasPrefix(r.URL.Path, "/caa/"):
			time.Sleep(2 * time.Second)
			_, _ = w.Write(pngBytes)
		default:
			_ = srvURL
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	router, capture := startM96Router(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		Deezer:          srv.URL + "/deezer",
	})
	_ = callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-stop", "progressive": true, "view_token": "tok-stop",
	})
	_ = capture
	stopped := make(chan struct{})
	go func() {
		router.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Router.Stop did not cancel/wait for progressive jobs")
	}
}

func TestM96SimilarArtistsPopulatePortraitsRespectingDeezerToggle(t *testing.T) {
	t.Parallel()
	pngBytes := m96PNG(t)
	var (
		rightHits  atomic.Int32
		wrongHits  atomic.Int32
		deezerHits atomic.Int32
		simOneHits atomic.Int32
	)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/mb/artist/"):
			id := strings.TrimPrefix(r.URL.Path, "/mb/artist/")
			_, _ = fmt.Fprintf(w, `{"id":%q,"name":"Main %s","release-groups":[]}`, id, id)
		case strings.HasPrefix(r.URL.Path, "/lb/1/popularity/"):
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/lb/similar-artists/json":
			ref := r.URL.Query().Get("artist_mbids")
			if ref == "art-1" {
				_, _ = w.Write([]byte(`[{"artist_mbid":"sim-1","name":"Sim One","score":0.9}]`))
			} else {
				_, _ = w.Write([]byte(`[{"artist_mbid":"sim-2","name":"Sim Two","score":0.9}]`))
			}
		case r.URL.Path == "/deezer/search/artist":
			deezerHits.Add(1)
			q := strings.ToLower(r.URL.Query().Get("q"))
			switch q {
			case "sim one":
				simOneHits.Add(1)
				_, _ = fmt.Fprintf(w, `{"data":[
					{"id":1,"name":"Sim One Tribute","picture_big":"%s/img/wrong.png"},
					{"id":2,"name":"Sim One","picture_big":"%s/img/right.png"}
				]}`, srvURL, srvURL)
			case "sim two":
				_, _ = fmt.Fprintf(w, `{"data":[
					{"id":3,"name":"Sim Two Tribute","picture_big":"%s/img/wrong.png"},
					{"id":4,"name":"Sim Two","picture_big":"%s/img/right2.png"}
				]}`, srvURL, srvURL)
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case r.URL.Path == "/img/right.png", r.URL.Path == "/img/right2.png":
			rightHits.Add(1)
			_, _ = w.Write(pngBytes)
		case r.URL.Path == "/img/wrong.png":
			wrongHits.Add(1)
			_, _ = w.Write(pngBytes)
		default:
			_ = srvURL
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	router, capture := startM96Router(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		Deezer:          srv.URL + "/deezer",
	})
	defer router.Stop()

	callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-1", "progressive": true, "view_token": "tok-1",
	})
	capture.waitFor(t, 5*time.Second, "art-1 done", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.artist.patch" && fmt.Sprint(ev.payload["view_token"]) == "tok-1" &&
				fmt.Sprint(ev.payload["section"]) == "done" {
				return true
			}
		}
		return false
	})
	avatarEvent, ok := m96Section(capture.patches("catalog.artist.patch", "art-1"), "similar_artist_avatar")
	if !ok || fmt.Sprint(avatarEvent.payload["target_mbid"]) != "sim-1" ||
		fmt.Sprint(avatarEvent.payload["avatar_local_path"]) == "" {
		t.Fatalf("expected sim-1 portrait patch, got %+v", avatarEvent.payload)
	}
	if rightHits.Load() < 1 {
		t.Fatalf("matched portrait was not downloaded: rightHits=%d", rightHits.Load())
	}
	if wrongHits.Load() != 0 {
		t.Fatalf("homonym portrait was downloaded: wrongHits=%d", wrongHits.Load())
	}

	// Warm revisit reuses cached portrait URL/disk without new HTTP calls.
	beforeSimOne := simOneHits.Load()
	callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-1", "progressive": true, "view_token": "tok-1b",
	})
	capture.waitFor(t, 5*time.Second, "art-1 warm done", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.artist.patch" && fmt.Sprint(ev.payload["view_token"]) == "tok-1b" &&
				fmt.Sprint(ev.payload["section"]) == "done" {
				return true
			}
		}
		return false
	})
	if simOneHits.Load() != beforeSimOne {
		t.Fatalf("warm revisit re-queried Deezer for cached portrait: %d -> %d", beforeSimOne, simOneHits.Load())
	}
	warmSimilar, _ := m96Section(capture.patches("catalog.artist.patch", "art-1"), "similar_artists")
	// locate specifically tok-1b similar_artists
	for _, ev := range capture.patches("catalog.artist.patch", "art-1") {
		if fmt.Sprint(ev.payload["view_token"]) == "tok-1b" && fmt.Sprint(ev.payload["section"]) == "similar_artists" {
			warmSimilar = ev
			break
		}
	}
	warmList, _ := warmSimilar.payload["similar_artists"].([]any)
	if len(warmList) != 1 {
		t.Fatalf("warm similar_artists = %+v", warmSimilar.payload)
	}
	warmSim, _ := warmList[0].(map[string]any)
	if fmt.Sprint(warmSim["avatar_local_path"]) == "" {
		t.Fatalf("warm similar_artists did not include cached portrait: %+v", warmSim)
	}

	// Disabling Deezer must produce zero HTTP calls to api.deezer.com.
	callM96OK(t, router, "settings.update", map[string]any{
		"metadata": map[string]any{"deezer_enabled": false},
	})
	deezerHits.Store(0)
	callM96OK(t, router, "catalog.artist", map[string]any{
		"mbid": "art-2", "progressive": true, "view_token": "tok-2",
	})
	capture.waitFor(t, 5*time.Second, "art-2 done", func(events []m96Event) bool {
		for _, ev := range events {
			if ev.eventType == "catalog.artist.patch" && fmt.Sprint(ev.payload["view_token"]) == "tok-2" &&
				fmt.Sprint(ev.payload["section"]) == "done" {
				return true
			}
		}
		return false
	})
	if deezerHits.Load() != 0 {
		t.Fatalf("DeezerEnabled=false still called Deezer %d times", deezerHits.Load())
	}
	art2Patches := capture.patches("catalog.artist.patch", "art-2")
	for _, ev := range art2Patches {
		if fmt.Sprint(ev.payload["section"]) == "similar_artist_avatar" {
			t.Fatalf("unexpected portrait patch with Deezer disabled: %+v", ev.payload)
		}
	}
	simEvent, ok := m96Section(art2Patches, "similar_artists")
	if !ok {
		t.Fatalf("art-2 missing similar_artists")
	}
	simList, _ := simEvent.payload["similar_artists"].([]any)
	if len(simList) != 1 {
		t.Fatalf("art-2 similar_artists = %+v", simEvent.payload)
	}
	simMap, _ := simList[0].(map[string]any)
	if avatar, _ := simMap["avatar_local_path"].(string); avatar != "" {
		t.Fatalf("disabled Deezer should not populate uncached sim-2 avatar: %+v", simMap)
	}
}
