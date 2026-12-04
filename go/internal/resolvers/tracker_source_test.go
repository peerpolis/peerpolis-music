package resolvers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func publicTrackerURL(i int) string {
	return fmt.Sprintf("http://tracker%d.example.org/announce", i)
}

func makePublicTrackers(n int, offset int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, publicTrackerURL(offset+i))
	}
	return out
}

type recordingTrackerObserver struct {
	mu      sync.Mutex
	batches [][]library.TrackerSighting
	err     error
}

func (o *recordingTrackerObserver) ObserveTrackers(_ context.Context, sightings []library.TrackerSighting) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.batches = append(o.batches, append([]library.TrackerSighting(nil), sightings...))
	return o.err
}

func (o *recordingTrackerObserver) snapshot() [][]library.TrackerSighting {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([][]library.TrackerSighting, len(o.batches))
	for i, b := range o.batches {
		out[i] = append([]library.TrackerSighting(nil), b...)
	}
	return out
}

func (o *recordingTrackerObserver) flatten() []library.TrackerSighting {
	var out []library.TrackerSighting
	for _, b := range o.snapshot() {
		out = append(out, b...)
	}
	return out
}

func TestMergeManagedTrackersStrictCombinedCap(t *testing.T) {
	t.Parallel()

	t.Run("empty managed returns source untouched", func(t *testing.T) {
		source := []string{publicTrackerURL(1), publicTrackerURL(2)}
		merged, added := mergeManagedTrackers(source, nil)
		if len(added) != 0 || strings.Join(merged, ",") != strings.Join(source, ",") {
			t.Fatalf("merged=%v added=%v", merged, added)
		}
	})

	t.Run("source first then managed deduped", func(t *testing.T) {
		source := []string{publicTrackerURL(1), publicTrackerURL(2)}
		managed := []string{publicTrackerURL(3), publicTrackerURL(1), publicTrackerURL(4)}
		merged, added := mergeManagedTrackers(source, managed)
		want := []string{publicTrackerURL(1), publicTrackerURL(2), publicTrackerURL(3), publicTrackerURL(4)}
		if strings.Join(merged, ",") != strings.Join(want, ",") {
			t.Fatalf("merged=%v want=%v", merged, want)
		}
		if len(added) != 2 || added[0] != publicTrackerURL(3) || added[1] != publicTrackerURL(4) {
			t.Fatalf("added=%v", added)
		}
	})

	t.Run("normalized duplicate is not added", func(t *testing.T) {
		source := []string{"http://tracker.example.org/announce"}
		managed := []string{"http://TRACKER.example.org:80/announce/"}
		merged, added := mergeManagedTrackers(source, managed)
		if len(added) != 0 || len(merged) != 1 || merged[0] != source[0] {
			t.Fatalf("merged=%v added=%v", merged, added)
		}
	})

	t.Run("source 2 plus managed 40 truncates combined to 32", func(t *testing.T) {
		source := []string{"http://a.example.org/announce", "http://b.example.org/announce"}
		managed := makePublicTrackers(40, 100)
		merged, added := mergeManagedTrackers(source, managed)
		if len(merged) != trackerMaxRequestTrackers {
			t.Fatalf("merged len=%d want %d", len(merged), trackerMaxRequestTrackers)
		}
		if len(added) != trackerMaxRequestTrackers-len(source) {
			t.Fatalf("added len=%d want %d", len(added), trackerMaxRequestTrackers-len(source))
		}
	})

	t.Run("source 31 plus managed 3 keeps one managed", func(t *testing.T) {
		source := makePublicTrackers(31, 200)
		managed := []string{"http://m1.example.org/announce", "http://m2.example.org/announce", "http://m3.example.org/announce"}
		merged, added := mergeManagedTrackers(source, managed)
		if len(merged) != trackerMaxRequestTrackers || len(added) != 1 || added[0] != "http://m1.example.org/announce" {
			t.Fatalf("merged=%d added=%v", len(merged), added)
		}
	})

	t.Run("source 32 plus managed 1 leaves source untouched", func(t *testing.T) {
		source := makePublicTrackers(32, 300)
		merged, added := mergeManagedTrackers(source, []string{"http://m1.example.org/announce"})
		if len(added) != 0 || len(merged) != 32 || merged[0] != source[0] {
			t.Fatalf("merged=%d added=%v", len(merged), added)
		}
	})

	t.Run("source 40 plus managed 1 leaves 40 source untouched", func(t *testing.T) {
		source := makePublicTrackers(40, 400)
		merged, added := mergeManagedTrackers(source, []string{"http://m1.example.org/announce"})
		if len(added) != 0 || len(merged) != 40 {
			t.Fatalf("merged=%d added=%v", len(merged), added)
		}
	})

	t.Run("source 40 plus empty managed leaves 40 source untouched", func(t *testing.T) {
		source := makePublicTrackers(40, 500)
		merged, added := mergeManagedTrackers(source, nil)
		if len(added) != 0 || len(merged) != 40 {
			t.Fatalf("merged=%d added=%v", len(merged), added)
		}
	})

	t.Run("private and non-public managed URLs are filtered", func(t *testing.T) {
		source := []string{publicTrackerURL(1)}
		managed := []string{
			"http://user:pass@tracker.example.org/announce",   // private (userinfo)
			"http://tracker.example.org/announce?passkey=abc", // private (passkey query)
			"http://127.0.0.1:8080/announce",                  // loopback
			"http://192.168.1.10/announce",                    // private
			"http://169.254.169.254/announce",                 // link-local
			"http://[::1]/announce",                           // IPv6 loopback
			"http://managed.example.org/announce",             // public -> survives
		}
		merged, added := mergeManagedTrackers(source, managed)
		if len(added) != 1 || added[0] != "http://managed.example.org/announce" {
			t.Fatalf("added=%v", added)
		}
		if len(merged) != 2 {
			t.Fatalf("merged=%v", merged)
		}
	})

	t.Run("input slice is not mutated and output is a copy", func(t *testing.T) {
		source := []string{publicTrackerURL(1), publicTrackerURL(2)}
		merged, _ := mergeManagedTrackers(source, []string{publicTrackerURL(3)})
		merged[0] = "http://mutated.example.org/announce"
		if source[0] != publicTrackerURL(1) {
			t.Fatalf("source slice was mutated: %v", source)
		}
	})
}

func TestTrackerRecorderDedupesPerFlowAndCaps(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	t.Run("one batch and one sighting per identity across origins", func(t *testing.T) {
		observer := &recordingTrackerObserver{}
		ctx, _ := withTrackerRecorder(context.Background(), observer)
		recordTrackers(ctx, trackerOriginMagnet, hash, []string{publicTrackerURL(1), publicTrackerURL(2)})
		recordInspectTrackers(ctx, hash, []string{publicTrackerURL(1), publicTrackerURL(3)})
		recordResolvedDownloadTrackers(ctx, resolvedDownload{
			InfoHash: hash,
			Trackers: []string{publicTrackerURL(4)},
			Method:   "torrent_file",
		})
		flushTrackerRecorder(ctx, nil)

		batches := observer.snapshot()
		if len(batches) != 1 || len(batches[0]) != 4 {
			t.Fatalf("batches=%v", batches)
		}
		origins := map[string]string{}
		for _, sighting := range batches[0] {
			origins[sighting.URL] = sighting.Origin
		}
		if origins[publicTrackerURL(1)] != trackerOriginMagnet {
			t.Fatalf("first origin should win, got %v", origins)
		}
		if origins[publicTrackerURL(3)] != trackerOriginInspect {
			t.Fatalf("inspect origin lost: %v", origins)
		}
		if origins[publicTrackerURL(4)] != trackerOriginMetainfo {
			t.Fatalf("metainfo origin lost: %v", origins)
		}

		// A second flush must not resend the same flow.
		flushTrackerRecorder(ctx, nil)
		if len(observer.snapshot()) != 1 {
			t.Fatal("expected exactly one observation batch per flow")
		}
	})

	t.Run("per-fetch cap bounds one candidate response", func(t *testing.T) {
		observer := &recordingTrackerObserver{}
		ctx, _ := withTrackerRecorder(context.Background(), observer)
		recordTrackers(ctx, trackerOriginMagnet, hash, makePublicTrackers(40, 0))
		flushTrackerRecorder(ctx, nil)
		got := observer.flatten()
		if len(got) != trackerRecorderMaxFetchSightings {
			t.Fatalf("per-fetch cap: got %d want %d", len(got), trackerRecorderMaxFetchSightings)
		}
	})

	t.Run("per-flow cap bounds the whole flow", func(t *testing.T) {
		observer := &recordingTrackerObserver{}
		ctx, _ := withTrackerRecorder(context.Background(), observer)
		for batch := 0; batch < 3; batch++ {
			recordTrackers(ctx, trackerOriginMagnet, hash, makePublicTrackers(30, batch*30))
		}
		flushTrackerRecorder(ctx, nil)
		got := observer.flatten()
		if len(got) != trackerRecorderMaxFlowSightings {
			t.Fatalf("per-flow cap: got %d want %d", len(got), trackerRecorderMaxFlowSightings)
		}
	})

	t.Run("private tracker requires a bound infohash", func(t *testing.T) {
		const privateURL = "http://tracker.example.org/announce?passkey=super-secret"
		observer := &recordingTrackerObserver{}
		ctx, _ := withTrackerRecorder(context.Background(), observer)
		recordTrackers(ctx, trackerOriginMagnet, "", []string{privateURL})
		flushTrackerRecorder(ctx, nil)
		if len(observer.flatten()) != 0 {
			t.Fatal("private tracker without infohash must be dropped")
		}

		ctx2, _ := withTrackerRecorder(context.Background(), observer)
		recordTrackers(ctx2, trackerOriginInspect, hash, []string{privateURL})
		flushTrackerRecorder(ctx2, nil)
		batches := observer.snapshot()
		if len(batches) != 1 || len(batches[0]) != 1 {
			t.Fatalf("batches=%v", batches)
		}
		if batches[0][0].InfoHash != hash {
			t.Fatalf("private sighting must carry the bound infohash: %+v", batches[0][0])
		}
	})
}

func TestRecordResolvedDownloadOriginMapping(t *testing.T) {
	t.Parallel()

	const hash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	observer := &recordingTrackerObserver{}
	ctx, _ := withTrackerRecorder(context.Background(), observer)
	recordResolvedDownloadTrackers(ctx, resolvedDownload{
		InfoHash: hash,
		Trackers: []string{publicTrackerURL(1)},
		Method:   "redirect_magnet",
	})
	recordResolvedDownloadTrackers(ctx, resolvedDownload{
		InfoHash: hash,
		Trackers: []string{publicTrackerURL(2)},
		Method:   "torrent_file",
	})
	flushTrackerRecorder(ctx, nil)

	origins := map[string]string{}
	for _, sighting := range observer.flatten() {
		origins[sighting.URL] = sighting.Origin
	}
	if origins[publicTrackerURL(1)] != trackerOriginMagnet {
		t.Fatalf("redirect magnet origin = %q want %q", origins[publicTrackerURL(1)], trackerOriginMagnet)
	}
	if origins[publicTrackerURL(2)] != trackerOriginMetainfo {
		t.Fatalf("torrent_file origin = %q want %q", origins[publicTrackerURL(2)], trackerOriginMetainfo)
	}
}

func TestTrackerInspectLearningEpochReset(t *testing.T) {
	t.Parallel()

	r := NewStreamResolver(nil, QualityLossless)
	if r.TrackerInspectLearning() != inspectLearningUnknown {
		t.Fatalf("default learning = %q", r.TrackerInspectLearning())
	}

	sent := []string{publicTrackerURL(1)}
	r.noteTrackerInspectResult(sent, []string{publicTrackerURL(1)})
	if r.TrackerInspectLearning() != inspectLearningSupported {
		t.Fatalf("expected supported, got %q", r.TrackerInspectLearning())
	}

	r.SyncTrackerInspectEpoch(1000)
	if r.TrackerInspectLearning() != inspectLearningUnknown {
		t.Fatalf("epoch change must reset learning, got %q", r.TrackerInspectLearning())
	}

	r.noteTrackerInspectResult(sent, []string{publicTrackerURL(1)})
	if r.TrackerInspectLearning() != inspectLearningSupported {
		t.Fatalf("expected supported, got %q", r.TrackerInspectLearning())
	}
	r.SyncTrackerInspectEpoch(1000)
	if r.TrackerInspectLearning() != inspectLearningSupported {
		t.Fatalf("same epoch must preserve learning, got %q", r.TrackerInspectLearning())
	}

	r.noteTrackerInspectResult(sent, nil)
	if r.TrackerInspectLearning() != inspectLearningUnsupported {
		t.Fatalf("expected unsupported, got %q", r.TrackerInspectLearning())
	}
	// A response with no sent trackers must not overwrite a known state.
	r.noteTrackerInspectResult(nil, nil)
	if r.TrackerInspectLearning() != inspectLearningUnsupported {
		t.Fatalf("empty sent list must not change learning, got %q", r.TrackerInspectLearning())
	}

	r.SyncTrackerInspectEpoch(2000)
	if r.TrackerInspectLearning() != inspectLearningUnknown {
		t.Fatalf("restart epoch must reset unsupported state, got %q", r.TrackerInspectLearning())
	}

	r.noteTrackerInspectResult(sent, []string{publicTrackerURL(1)})
	r.ResetTrackerInspectLearning()
	if r.TrackerInspectLearning() != inspectLearningUnknown {
		t.Fatalf("ResetTrackerInspectLearning must clear state, got %q", r.TrackerInspectLearning())
	}
}

func TestManagedTrackersDisabledContextFlag(t *testing.T) {
	t.Parallel()

	if managedTrackersDisabled(context.Background()) {
		t.Fatal("default context must allow managed trackers")
	}
	ctx := WithManagedTrackersDisabled(context.Background())
	if !managedTrackersDisabled(ctx) {
		t.Fatal("background context must disable managed trackers")
	}
	nested := context.WithValue(ctx, traceCollectorKey{}, &resolverTraceCollector{})
	if !managedTrackersDisabled(nested) {
		t.Fatal("flag must survive derived contexts")
	}
}
