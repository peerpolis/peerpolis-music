package library

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type m592FakeProbe struct {
	tags            map[string]string
	measurement     LoudnessMeasurement
	tagErr          error
	measureErr      error
	available       bool
	tagCalls        int
	measureCalls    int
	lastTagPath     string
	lastMeasurePath string
}

func (p *m592FakeProbe) Available() bool { return p.available }

func (p *m592FakeProbe) ReadTags(_ context.Context, absPath string) (map[string]string, error) {
	p.tagCalls++
	p.lastTagPath = absPath
	if p.tagErr != nil {
		return nil, p.tagErr
	}
	out := make(map[string]string, len(p.tags))
	for k, v := range p.tags {
		out[k] = v
	}
	return out, nil
}

func (p *m592FakeProbe) MeasureEBUR128(_ context.Context, absPath string) (LoudnessMeasurement, error) {
	p.measureCalls++
	p.lastMeasurePath = absPath
	if p.measureErr != nil {
		return LoudnessMeasurement{}, p.measureErr
	}
	return p.measurement, nil
}

func newM592Indexer(t *testing.T, probe LoudnessProbe) (*ReplayGainIndexer, *AudioPrefsStore, *OfflinePinStore, *MirrorStore) {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "m59-2.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewAudioPrefsStore(db)
	pins := NewOfflinePinStore(db)
	mirror := NewMirrorStore(db)
	return NewReplayGainIndexer(store, pins, mirror, probe), store, pins, mirror
}

func m592AudioFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("fake local audio"), 0o600); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}
	return path
}

func seedM592Pin(t *testing.T, pins *OfflinePinStore, mbid, path string) {
	t.Helper()
	if _, err := pins.UpsertPin(context.Background(), OfflinePin{
		ScopeType:     OfflineScopeTrack,
		ScopeID:       mbid,
		TrackKey:      mbid,
		RecordingMBID: mbid,
		Title:         "Song " + mbid,
		Artist:        "Artist",
		LocalPath:     path,
		SizeBytes:     16,
		Status:        OfflineStatusPinned,
		PinKind:       PinKindDeliberate,
		PinnedAt:      1,
	}); err != nil {
		t.Fatalf("seed pin: %v", err)
	}
}

func TestM59_2ReplayGainTagsAtIndexing(t *testing.T) {
	t.Parallel()
	path := m592AudioFile(t, "tagged.flac")
	probe := &m592FakeProbe{
		available: true,
		tags: map[string]string{
			"REPLAYGAIN_TRACK_GAIN": "-6.20 dB",
			"REPLAYGAIN_TRACK_PEAK": "0.95",
			"REPLAYGAIN_ALBUM_GAIN": "-1.00 dB",
		},
	}
	idx, store, pins, _ := newM592Indexer(t, probe)
	seedM592Pin(t, pins, "rec-tags", path)

	report, err := idx.IndexLocalFiles(context.Background(), 10)
	if err != nil {
		t.Fatalf("IndexLocalFiles: %v", err)
	}
	if report.Scanned != 1 || report.Tagged != 1 || report.Measured != 0 || report.Errors != 0 {
		t.Fatalf("report = %+v", report)
	}
	if probe.tagCalls != 1 || probe.measureCalls != 0 {
		t.Fatalf("probe calls = tag:%d measure:%d", probe.tagCalls, probe.measureCalls)
	}
	if probe.lastTagPath != path {
		t.Fatalf("probe path = %q, want %q", probe.lastTagPath, path)
	}

	rec, found, err := store.GetReplayGain(context.Background(), "rec-tags")
	if err != nil || !found {
		t.Fatalf("GetReplayGain = found:%v err:%v", found, err)
	}
	if rec.Source != ReplayGainSourceTags || rec.TrackGainDB == nil || math.Abs(*rec.TrackGainDB-(-6.2)) > 1e-6 {
		t.Fatalf("tag record = %+v", rec)
	}
	if rec.TrackPeak == nil || math.Abs(*rec.TrackPeak-0.95) > 1e-6 {
		t.Fatalf("tag peak = %+v", rec.TrackPeak)
	}
	if rec.AlbumGainDB == nil || math.Abs(*rec.AlbumGainDB-(-1.0)) > 1e-6 {
		t.Fatalf("album gain = %+v", rec.AlbumGainDB)
	}
}

func TestM59_2EBUR128OnlyWhenTagsMissing(t *testing.T) {
	t.Parallel()
	path := m592AudioFile(t, "measured.flac")
	probe := &m592FakeProbe{
		available:   true,
		tags:        map[string]string{"artist": "Artist", "title": "Song"},
		measurement: LoudnessMeasurement{IntegratedLUFS: -14.0, TruePeakDBFS: -1.0, HasTruePeak: true},
	}
	idx, store, pins, _ := newM592Indexer(t, probe)
	seedM592Pin(t, pins, "rec-ebur128", path)

	report, err := idx.IndexLocalFiles(context.Background(), 10)
	if err != nil {
		t.Fatalf("IndexLocalFiles: %v", err)
	}
	if report.Tagged != 0 || report.Measured != 1 || report.Errors != 0 {
		t.Fatalf("report = %+v", report)
	}
	if probe.tagCalls != 1 || probe.measureCalls != 1 {
		t.Fatalf("probe calls = tag:%d measure:%d", probe.tagCalls, probe.measureCalls)
	}

	rec, found, err := store.GetReplayGain(context.Background(), "rec-ebur128")
	if err != nil || !found {
		t.Fatalf("GetReplayGain = found:%v err:%v", found, err)
	}
	if rec.Source != ReplayGainSourceEBUR128 || rec.TrackGainDB == nil || math.Abs(*rec.TrackGainDB-(-4.0)) > 1e-6 {
		t.Fatalf("EBU record = %+v", rec)
	}
	wantPeak := math.Pow(10.0, -1.0/20.0)
	if rec.TrackPeak == nil || math.Abs(*rec.TrackPeak-wantPeak) > 1e-6 {
		t.Fatalf("EBU peak = %+v, want %v", rec.TrackPeak, wantPeak)
	}
	if rec.AlbumGainDB != nil {
		t.Fatalf("EBU record invented album gain: %+v", rec.AlbumGainDB)
	}
}

func TestM59_2LoudnessNeverRecomputedWhenValid(t *testing.T) {
	t.Parallel()
	path := m592AudioFile(t, "cached.flac")
	probe := &m592FakeProbe{
		available:   true,
		tags:        map[string]string{"replaygain_track_gain": "-9.00 dB"},
		measurement: LoudnessMeasurement{IntegratedLUFS: -14.0, HasTruePeak: false},
	}
	idx, store, pins, _ := newM592Indexer(t, probe)
	seedM592Pin(t, pins, "rec-cached", path)

	gain := -3.5
	peak := 0.8
	if _, err := store.SaveReplayGain(context.Background(), ReplayGainRecord{
		TrackKey: "rec-cached", TrackGainDB: &gain, TrackPeak: &peak, Source: ReplayGainSourceEBUR128,
	}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	report, err := idx.IndexLocalFiles(context.Background(), 10)
	if err != nil {
		t.Fatalf("IndexLocalFiles: %v", err)
	}
	if report.Scanned != 1 || report.SkippedValid != 1 || report.Tagged != 0 || report.Measured != 0 {
		t.Fatalf("report = %+v", report)
	}
	if probe.tagCalls != 0 || probe.measureCalls != 0 {
		t.Fatalf("valid cache was re-probed: tag:%d measure:%d", probe.tagCalls, probe.measureCalls)
	}
	rec, _, _ := store.GetReplayGain(context.Background(), "rec-cached")
	if rec.TrackGainDB == nil || math.Abs(*rec.TrackGainDB-(-3.5)) > 1e-6 || rec.Source != ReplayGainSourceEBUR128 {
		t.Fatalf("valid cache changed: %+v", rec)
	}
}

func TestM59_2IndexLimitsMissingAndUnavailableProbe(t *testing.T) {
	t.Parallel()

	t.Run("limit and remaining", func(t *testing.T) {
		probe := &m592FakeProbe{available: true, tags: map[string]string{"replaygain_track_gain": "-1.0 dB"}}
		idx, _, pins, _ := newM592Indexer(t, probe)
		seedM592Pin(t, pins, "rec-a", m592AudioFile(t, "a.flac"))
		seedM592Pin(t, pins, "rec-b", m592AudioFile(t, "b.flac"))

		report, err := idx.IndexLocalFiles(context.Background(), 1)
		if err != nil {
			t.Fatalf("IndexLocalFiles: %v", err)
		}
		if report.Scanned != 1 || report.Tagged != 1 || report.Remaining != 1 {
			t.Fatalf("report = %+v", report)
		}
	})

	t.Run("missing local file", func(t *testing.T) {
		probe := &m592FakeProbe{available: true, tags: map[string]string{"replaygain_track_gain": "-1.0 dB"}}
		idx, _, pins, _ := newM592Indexer(t, probe)
		seedM592Pin(t, pins, "rec-missing", filepath.Join(t.TempDir(), "gone.flac"))

		report, err := idx.IndexLocalFiles(context.Background(), 10)
		if err != nil {
			t.Fatalf("IndexLocalFiles: %v", err)
		}
		if report.SkippedMissing != 1 || report.SkippedValid != 0 || probe.tagCalls != 0 {
			t.Fatalf("report = %+v tagCalls=%d", report, probe.tagCalls)
		}
	})

	t.Run("probe unavailable", func(t *testing.T) {
		probe := &m592FakeProbe{
			available:  true,
			measureErr: ErrLoudnessProbeUnavailable,
		}
		idx, store, pins, _ := newM592Indexer(t, probe)
		seedM592Pin(t, pins, "rec-unavailable", m592AudioFile(t, "unavailable.flac"))

		report, err := idx.IndexLocalFiles(context.Background(), 10)
		if err != nil {
			t.Fatalf("IndexLocalFiles: %v", err)
		}
		if report.SkippedUnavailable != 1 || report.ProbeAvailable || report.Measured != 0 {
			t.Fatalf("report = %+v", report)
		}
		if _, found, _ := store.GetReplayGain(context.Background(), "rec-unavailable"); found {
			t.Fatal("unavailable probe wrote a cache row")
		}
	})

	t.Run("unresolved local path", func(t *testing.T) {
		probe := &m592FakeProbe{available: true}
		idx, _, pins, _ := newM592Indexer(t, probe)
		seedM592Pin(t, pins, "rec-relative", "relative/track.flac")

		report, err := idx.IndexLocalFiles(context.Background(), 10)
		if err != nil {
			t.Fatalf("IndexLocalFiles: %v", err)
		}
		if report.SkippedUnresolved != 1 || report.Scanned != 0 || probe.tagCalls != 0 {
			t.Fatalf("report = %+v tagCalls=%d", report, probe.tagCalls)
		}
	})
}

func TestM59_2MirrorItemsUsePiecesRootKey(t *testing.T) {
	t.Parallel()
	path := m592AudioFile(t, "mirrored.flac")
	rootHex := strings.Repeat("ab", 32)
	probe := &m592FakeProbe{available: true, tags: map[string]string{"replaygain_track_gain": "-2.0 dB"}}
	idx, store, _, mirror := newM592Indexer(t, probe)
	if _, err := mirror.UpsertItemAndRef(context.Background(), MirrorItem{
		ContentID:  "sha256:" + strings.Repeat("cd", 32),
		RelPath:    "Artist/Album/01.flac",
		MirrorRoot: filepath.Dir(path),
		LocalPath:  path,
		SizeBytes:  16,
		PinKind:    PinKindDeliberate,
		State:      MirrorStatePresent,
		PiecesRoot: rootHex,
		Artist:     "Artist",
		Album:      "Album",
		Title:      "Song",
	}, MirrorRef{
		ScopeType: OfflineScopeTrack,
		ScopeID:   "mirror-1",
		TrackKey:  "mirror-key",
		ContentID: "sha256:" + strings.Repeat("cd", 32),
		PinKind:   PinKindDeliberate,
	}); err != nil {
		t.Fatalf("seed mirror item: %v", err)
	}

	report, err := idx.IndexLocalFiles(context.Background(), 10)
	if err != nil {
		t.Fatalf("IndexLocalFiles: %v", err)
	}
	if report.Tagged != 1 {
		t.Fatalf("report = %+v", report)
	}
	if _, found, err := store.GetReplayGain(context.Background(), "pieces:"+rootHex); err != nil || !found {
		t.Fatalf("pieces key cache = found:%v err:%v", found, err)
	}
}

func TestM59_2ReplayGainFromEBUR128RejectsSilence(t *testing.T) {
	t.Parallel()
	if _, ok := ReplayGainFromEBUR128(LoudnessMeasurement{IntegratedLUFS: math.Inf(-1)}); ok {
		t.Fatal("silence must not produce a ReplayGain record")
	}
	if _, ok := ReplayGainFromEBUR128(LoudnessMeasurement{IntegratedLUFS: -70.1}); ok {
		t.Fatal("sub-gate loudness must not produce a ReplayGain record")
	}
	if rec, ok := ReplayGainFromEBUR128(LoudnessMeasurement{IntegratedLUFS: -70.0}); !ok || rec.TrackGainDB == nil {
		t.Fatal("the absolute gate boundary should remain measurable")
	}
	if _, ok := ReplayGainFromEBUR128(LoudnessMeasurement{IntegratedLUFS: math.NaN()}); ok {
		t.Fatal("NaN loudness must be rejected")
	}
	if _, ok := ReplayGainFromEBUR128(LoudnessMeasurement{IntegratedLUFS: -14.0, TruePeakDBFS: math.Inf(1), HasTruePeak: true}); !ok {
		t.Fatal("infinite true peak should not discard a valid gain")
	}
}

func TestM59_2IndexerReportsStoreFailure(t *testing.T) {
	t.Parallel()
	path := m592AudioFile(t, "closed.flac")
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "m59-2-broken.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	pins := NewOfflinePinStore(db)
	seedM592Pin(t, pins, "rec-closed", path)
	_ = db.Close()
	idx := NewReplayGainIndexer(NewAudioPrefsStore(db), pins, nil, &m592FakeProbe{available: true})
	if _, err := idx.IndexLocalFiles(context.Background(), 10); err == nil {
		t.Fatal("closed store must return an error")
	}
}

var _ LoudnessProbe = (*m592FakeProbe)(nil)
