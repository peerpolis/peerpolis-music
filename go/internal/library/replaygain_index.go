package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// UI Milestone 59.2: bounded local loudness indexing.
//
// The client owns only the loudness probe. It reads existing ReplayGain tags
// from files it already has on disk (offline pins and the local mirror),
// measures EBU R128 only when no usable gain tag exists, and persists the
// result in replaygain_cache. It never imports metadata, copies media bytes,
// contacts the network, or changes ComputeEffectiveReplayGain.

var ErrLoudnessProbeUnavailable = errors.New("local loudness probe is unavailable")

// LoudnessMeasurement is the result of an EBU R128 measurement.
type LoudnessMeasurement struct {
	IntegratedLUFS float64
	TruePeakDBFS   float64
	HasTruePeak    bool
}

// LoudnessProbe reads loudness tags and measures EBU R128 for one local file.
// Implementations must reject non-local paths and must never return a path in
// an error, because the indexer surfaces only counts to callers.
type LoudnessProbe interface {
	ReadTags(ctx context.Context, absPath string) (map[string]string, error)
	MeasureEBUR128(ctx context.Context, absPath string) (LoudnessMeasurement, error)
}

// LoudnessProbeAvailability is implemented by probes that can report whether
// EBU R128 measurement is possible (for example when ffmpeg is installed).
type LoudnessProbeAvailability interface {
	Available() bool
}

// ReplayGainIndexReport summarizes one bounded indexing pass. It deliberately
// contains no paths or titles.
type ReplayGainIndexReport struct {
	Scanned             int   `json:"scanned"`
	Tagged              int   `json:"tagged"`
	Measured            int   `json:"measured"`
	SkippedValid        int   `json:"skipped_valid"`
	SkippedUnresolved   int   `json:"skipped_unresolved"`
	SkippedMissing      int   `json:"skipped_missing"`
	SkippedUnavailable  int   `json:"skipped_unavailable"`
	SkippedUnmeasurable int   `json:"skipped_unmeasurable"`
	Errors              int   `json:"errors"`
	Remaining           int   `json:"remaining"`
	ProbeAvailable      bool  `json:"probe_available"`
	DurationMS          int64 `json:"duration_ms"`
}

// ReplayGainIndexer reconciles loudness metadata for local files.
type ReplayGainIndexer struct {
	store        *AudioPrefsStore
	pins         *OfflinePinStore
	mirror       *MirrorStore
	probe        LoudnessProbe
	probeTimeout time.Duration
	now          func() time.Time
	mu           sync.Mutex
}

// NewReplayGainIndexer constructs an indexer. Any store may be nil; the pass
// then simply has fewer candidates.
func NewReplayGainIndexer(store *AudioPrefsStore, pins *OfflinePinStore, mirror *MirrorStore, probe LoudnessProbe) *ReplayGainIndexer {
	return &ReplayGainIndexer{
		store:        store,
		pins:         pins,
		mirror:       mirror,
		probe:        probe,
		probeTimeout: 45 * time.Second,
		now:          func() time.Time { return time.Now().UTC() },
	}
}

// WithProbeTimeout bounds each tag read / measurement.
func (idx *ReplayGainIndexer) WithProbeTimeout(timeout time.Duration) *ReplayGainIndexer {
	if idx != nil && timeout > 0 {
		idx.probeTimeout = timeout
	}
	return idx
}

type replayGainCandidate struct {
	path string
	keys []string
}

// IndexLocalFiles runs one bounded pass. It serializes concurrent callers so a
// burst of library events cannot launch overlapping probes.
func (idx *ReplayGainIndexer) IndexLocalFiles(ctx context.Context, limit int) (ReplayGainIndexReport, error) {
	ctx = defaultCtx(ctx)
	if idx == nil || idx.store == nil {
		return ReplayGainIndexReport{}, errors.New("replaygain indexer is not initialized")
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	started := idx.now()
	report := ReplayGainIndexReport{ProbeAvailable: probeAvailable(idx.probe)}
	candidates, unresolved, err := idx.candidates(ctx)
	if err != nil {
		return report, err
	}
	report.SkippedUnresolved = unresolved
	report.Remaining = len(candidates)

	processed := 0
	for _, candidate := range candidates {
		if processed >= limit {
			break
		}
		if ctx.Err() != nil {
			break
		}
		processed++
		report.Scanned++
		report.Remaining = len(candidates) - processed

		if ctx.Err() != nil {
			break
		}
		keys, cacheErr := idx.keysNeedingLoudness(ctx, candidate.keys)
		if cacheErr != nil {
			report.Errors++
			continue
		}
		if len(keys) == 0 {
			report.SkippedValid++
			continue
		}
		if idx.probe == nil {
			report.SkippedUnavailable++
			report.ProbeAvailable = false
			break
		}
		if !isReadableLocalAudio(candidate.path) {
			report.SkippedMissing++
			continue
		}

		tags, tagErr := idx.readTags(ctx, candidate.path)
		if tagErr != nil {
			if errors.Is(tagErr, ErrLoudnessProbeUnavailable) {
				report.SkippedUnavailable++
				report.ProbeAvailable = false
				break
			}
			report.Errors++
			continue
		}
		if rec, ok := ParseReplayGainTags(tags); ok && rec.HasUsableGain() {
			if idx.saveForKeys(ctx, keys, rec) {
				report.Tagged++
			} else {
				report.Errors++
			}
			continue
		}

		measurement, measureErr := idx.measure(ctx, candidate.path)
		if measureErr != nil {
			if errors.Is(measureErr, ErrLoudnessProbeUnavailable) {
				report.SkippedUnavailable++
				report.ProbeAvailable = false
				break
			}
			report.Errors++
			continue
		}
		rec, ok := ReplayGainFromEBUR128(measurement)
		if !ok {
			report.SkippedUnmeasurable++
			continue
		}
		if idx.saveForKeys(ctx, keys, rec) {
			report.Measured++
		} else {
			report.Errors++
		}
	}
	report.DurationMS = idx.now().Sub(started).Milliseconds()
	return report, nil
}

func (idx *ReplayGainIndexer) candidates(ctx context.Context) ([]replayGainCandidate, int, error) {
	byPath := make(map[string]*replayGainCandidate, 64)
	unresolved := 0
	add := func(rawPath, key string) {
		rawPath = strings.TrimSpace(rawPath)
		key = strings.TrimSpace(key)
		if rawPath == "" || key == "" || key == "track:|" {
			if rawPath != "" || key != "" {
				unresolved++
			}
			return
		}
		if !filepath.IsAbs(rawPath) || !isSupportedLoudnessPath(rawPath) {
			unresolved++
			return
		}
		clean := filepath.Clean(rawPath)
		entry := byPath[clean]
		if entry == nil {
			entry = &replayGainCandidate{path: clean}
			byPath[clean] = entry
		}
		for _, existing := range entry.keys {
			if existing == key {
				return
			}
		}
		entry.keys = append(entry.keys, key)
	}

	if idx.pins != nil {
		pins, err := idx.pins.ListPins(ctx, "", "", OfflineStatusPinned)
		if err != nil {
			return nil, 0, fmt.Errorf("list local replaygain pins: %w", err)
		}
		for _, pin := range pins {
			if pin.Status != OfflineStatusPinned || strings.TrimSpace(pin.LocalPath) == "" {
				continue
			}
			key := CanonicalReplayGainKey(pin.RecordingMBID, pin.PiecesRoot, pin.Artist, pin.Title)
			if key == "track:|" {
				key = strings.TrimSpace(pin.TrackKey)
			}
			add(pin.LocalPath, key)
		}
	}

	if idx.mirror != nil {
		items, err := idx.mirror.ListItems(ctx, MirrorStatePresent, "")
		if err != nil {
			return nil, 0, fmt.Errorf("list local replaygain mirror items: %w", err)
		}
		for _, item := range items {
			if item.State != MirrorStatePresent || strings.TrimSpace(item.LocalPath) == "" {
				continue
			}
			key := CanonicalReplayGainKey("", item.PiecesRoot, item.Artist, item.Title)
			if key == "track:|" {
				key = strings.TrimSpace(item.ContentID)
			}
			add(item.LocalPath, key)
		}
	}

	out := make([]replayGainCandidate, 0, len(byPath))
	for _, entry := range byPath {
		if len(entry.keys) > 0 {
			sort.Strings(entry.keys)
			out = append(out, *entry)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, unresolved, nil
}

func (idx *ReplayGainIndexer) keysNeedingLoudness(ctx context.Context, keys []string) ([]string, error) {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		cached, found, err := idx.store.GetReplayGain(ctx, key)
		if err != nil {
			return nil, err
		}
		if found && cached.HasUsableGain() {
			continue
		}
		out = append(out, key)
	}
	return out, nil
}

func (idx *ReplayGainIndexer) saveForKeys(ctx context.Context, keys []string, rec ReplayGainRecord) bool {
	savedAny := false
	for _, key := range keys {
		candidate := rec
		candidate.TrackKey = key
		if _, err := idx.store.SaveReplayGain(ctx, candidate); err == nil {
			savedAny = true
		}
	}
	return savedAny
}

func (idx *ReplayGainIndexer) readTags(ctx context.Context, path string) (map[string]string, error) {
	probeCtx, cancel := idx.probeContext(ctx)
	defer cancel()
	return idx.probe.ReadTags(probeCtx, path)
}

func (idx *ReplayGainIndexer) measure(ctx context.Context, path string) (LoudnessMeasurement, error) {
	probeCtx, cancel := idx.probeContext(ctx)
	defer cancel()
	return idx.probe.MeasureEBUR128(probeCtx, path)
}

func (idx *ReplayGainIndexer) probeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := idx.probeTimeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	return context.WithTimeout(ctx, timeout)
}

func probeAvailable(probe LoudnessProbe) bool {
	if probe == nil {
		return false
	}
	if availability, ok := probe.(LoudnessProbeAvailability); ok {
		return availability.Available()
	}
	return true
}

func isReadableLocalAudio(path string) bool {
	if !filepath.IsAbs(path) || !isSupportedLoudnessPath(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isSupportedLoudnessPath(path string) bool {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(path)), ".")) {
	case "flac", "mp3", "m4a", "mp4", "aac", "ogg", "oga", "opus", "wav", "aiff", "aif", "wv", "wma", "mka", "webm":
		return true
	default:
		return false
	}
}
