package app

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type m592AppProbe struct {
	tags         map[string]string
	tagCalls     int
	measureCalls int
}

func (p *m592AppProbe) Available() bool { return true }

func (p *m592AppProbe) ReadTags(context.Context, string) (map[string]string, error) {
	p.tagCalls++
	out := make(map[string]string, len(p.tags))
	for k, v := range p.tags {
		out[k] = v
	}
	return out, nil
}

func (p *m592AppProbe) MeasureEBUR128(context.Context, string) (library.LoudnessMeasurement, error) {
	p.measureCalls++
	return library.LoudnessMeasurement{IntegratedLUFS: -20.0}, nil
}

func TestM59_2ReplayGainIndexCommand(t *testing.T) {
	t.Parallel()
	router, events := startM57Router(t, Config{OfflineMode: true})
	path := filepath.Join(t.TempDir(), "local.flac")
	if err := os.WriteFile(path, []byte("fake audio"), 0o600); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	if _, err := router.offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType:     library.OfflineScopeTrack,
		ScopeID:       "cmd-track",
		TrackKey:      "rec-command",
		RecordingMBID: "rec-command",
		Title:         "Song",
		Artist:        "Artist",
		LocalPath:     path,
		SizeBytes:     10,
		Status:        library.OfflineStatusPinned,
		PinKind:       library.PinKindDeliberate,
		PinnedAt:      1,
	}); err != nil {
		t.Fatalf("seed pin: %v", err)
	}

	probe := &m592AppProbe{tags: map[string]string{"replaygain_track_gain": "-6.00 dB"}}
	router.replayGainIndexer = library.NewReplayGainIndexer(router.audioPrefsStore, router.offlineStore, router.mirrorStore, probe)
	beforeEvents := atomic.LoadInt32(events)

	env := callM57(t, router, "audio.replaygain.index", map[string]any{"limit": 10})
	report := decodeM57[library.ReplayGainIndexReport](t, "audio.replaygain.index", env)
	if report.Scanned != 1 || report.Tagged != 1 || report.Measured != 0 || !report.ProbeAvailable {
		t.Fatalf("report = %+v", report)
	}
	if probe.tagCalls != 1 || probe.measureCalls != 0 {
		t.Fatalf("probe calls = tag:%d measure:%d", probe.tagCalls, probe.measureCalls)
	}
	if strings.Contains(string(env.Data), path) || strings.Contains(string(env.Data), "local.flac") {
		t.Fatalf("command response leaked a local path: %s", string(env.Data))
	}
	if atomic.LoadInt32(events) != beforeEvents+1 {
		t.Fatalf("expected one audio.replaygain.updated event, got %d", atomic.LoadInt32(events)-beforeEvents)
	}

	rec, found, err := router.audioPrefsStore.GetReplayGain(context.Background(), "rec-command")
	if err != nil || !found || rec.Source != library.ReplayGainSourceTags {
		t.Fatalf("cached record = %+v found=%v err=%v", rec, found, err)
	}
	if rec.TrackGainDB == nil || math.Abs(*rec.TrackGainDB-(-6.0)) > 1e-6 {
		t.Fatalf("cached gain = %+v", rec.TrackGainDB)
	}

	afterFirst := atomic.LoadInt32(events)
	second := decodeM57[library.ReplayGainIndexReport](t, "audio.replaygain.index", callM57(t, router, "audio.replaygain.index", map[string]any{}))
	if second.Scanned != 1 || second.SkippedValid != 1 || second.Tagged != 0 {
		t.Fatalf("second pass = %+v", second)
	}
	if probe.tagCalls != 1 || probe.measureCalls != 0 {
		t.Fatalf("valid value re-probed: tag:%d measure:%d", probe.tagCalls, probe.measureCalls)
	}
	if atomic.LoadInt32(events) != afterFirst {
		t.Fatalf("empty pass emitted an event: %d -> %d", afterFirst, atomic.LoadInt32(events))
	}
}

func TestM59_2ReplayGainIndexCommandRejectsInvalidPayload(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	router.replayGainIndexer = library.NewReplayGainIndexer(router.audioPrefsStore, router.offlineStore, router.mirrorStore, &m592AppProbe{})
	env := callM57(t, router, "audio.replaygain.index", map[string]any{"limit": "not-a-number"})
	if env.OK || !strings.Contains(env.Error, "invalid audio.replaygain.index request") {
		t.Fatalf("invalid payload = %#v", env)
	}
}
