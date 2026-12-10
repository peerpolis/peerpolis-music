package library

import (
	"math"
	"strconv"
	"strings"
)

const (
	ReplayGainSourceTags    = "tags"
	ReplayGainSourceEBUR128 = "ebur128"

	ReplayGainModeOff   = "off"
	ReplayGainModeTrack = "track"
	ReplayGainModeAlbum = "album"

	MinPreampDB = -6.0
	MaxPreampDB = 6.0

	minSanityGainDB = -51.0
	maxSanityGainDB = 51.0
)

// ReplayGainRecord holds cached or tag-parsed ReplayGain / EBU R128 loudness metadata.
// Nullable pointers distinguish an explicit 0.0 dB tag from an absent tag.
type ReplayGainRecord struct {
	TrackKey    string   `json:"track_key"`
	TrackGainDB *float64 `json:"track_gain_db,omitempty"`
	TrackPeak   *float64 `json:"track_peak,omitempty"`
	AlbumGainDB *float64 `json:"album_gain_db,omitempty"`
	AlbumPeak   *float64 `json:"album_peak,omitempty"`
	Source      string   `json:"source"`
	UpdatedAt   int64    `json:"updated_at"`
}

// HasUsableGain reports whether the record carries a gain that playback can
// apply. Peak-only records are not sufficient and may still be measured.
func (r ReplayGainRecord) HasUsableGain() bool {
	return isValidGainPtr(r.TrackGainDB) || isValidGainPtr(r.AlbumGainDB)
}

// EffectiveReplayGain is the computed safe loudness offset to apply during playback.
type EffectiveReplayGain struct {
	TrackKey          string  `json:"track_key,omitempty"`
	Mode              string  `json:"mode"`
	SelectedSource    string  `json:"selected_source"` // "off", "track", "album", or "none"
	SourceGainDB      float64 `json:"source_gain_db"`
	PreampDB          float64 `json:"preamp_db"`
	Peak              float64 `json:"peak"`
	EffectiveGainDB   float64 `json:"effective_gain_db"`
	LinearScale       float64 `json:"linear_scale"`
	Applied           bool    `json:"applied"`
	ClippingPrevented bool    `json:"clipping_prevented"`
}

// CanonicalReplayGainKey builds a stable lookup key for replaygain_cache.
func CanonicalReplayGainKey(recordingMBID, piecesRoot, artistName, title string) string {
	if id := strings.TrimSpace(recordingMBID); id != "" {
		return id
	}
	if pr := strings.ToLower(strings.TrimSpace(piecesRoot)); pr != "" {
		return "pieces:" + pr
	}
	return CanonicalTrackKey("", artistName, title)
}

// NormalizeReplayGainMode normalizes a mode string into "off", "track", or "album".
func NormalizeReplayGainMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ReplayGainModeOff:
		return ReplayGainModeOff
	case ReplayGainModeAlbum:
		return ReplayGainModeAlbum
	default:
		return ReplayGainModeTrack
	}
}

// ClampPreampDB sanitizes and clamps a preamp value in dB to [-6.0, +6.0].
func ClampPreampDB(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0.0
	}
	if v < MinPreampDB {
		return MinPreampDB
	}
	if v > MaxPreampDB {
		return MaxPreampDB
	}
	return v
}

// ParseReplayGainTags parses standard ReplayGain (ID3/Vorbis/FLAC/MP4) and RFC 7845
// Opus R128 Q7.8 loudness tags from peerpolisd FileEntry.tags / SearchHit.tags.
// Explicit replaygain_*_gain tags take precedence over r128_*_gain tags when both exist.
func ParseReplayGainTags(tags map[string]string) (ReplayGainRecord, bool) {
	if len(tags) == 0 {
		return ReplayGainRecord{}, false
	}

	normalized := make(map[string]string, len(tags))
	for k, v := range tags {
		nk := strings.ToLower(strings.TrimSpace(k))
		nk = strings.TrimPrefix(nk, "txxx:")
		nk = strings.TrimSpace(nk)
		if nk == "" {
			continue
		}
		if _, exists := normalized[nk]; !exists || strings.TrimSpace(normalized[nk]) == "" {
			normalized[nk] = strings.TrimSpace(v)
		}
	}

	var rec ReplayGainRecord
	found := false

	if v, ok := parseReplayGainDB(normalized["replaygain_track_gain"]); ok {
		rec.TrackGainDB = floatPtr(v)
		found = true
	} else if v, ok := parseR128Q78GainDB(normalized["r128_track_gain"]); ok {
		rec.TrackGainDB = floatPtr(v)
		found = true
	}

	if v, ok := parseReplayGainDB(normalized["replaygain_album_gain"]); ok {
		rec.AlbumGainDB = floatPtr(v)
		found = true
	} else if v, ok := parseR128Q78GainDB(normalized["r128_album_gain"]); ok {
		rec.AlbumGainDB = floatPtr(v)
		found = true
	}

	if v, ok := parseReplayGainPeak(normalized["replaygain_track_peak"]); ok {
		rec.TrackPeak = floatPtr(v)
		found = true
	}
	if v, ok := parseReplayGainPeak(normalized["replaygain_album_peak"]); ok {
		rec.AlbumPeak = floatPtr(v)
		found = true
	}

	if !found {
		return ReplayGainRecord{}, false
	}
	rec.Source = ReplayGainSourceTags
	return rec, true
}

// ComputeEffectiveReplayGain computes the effective dB gain and linear multiplier
// given mode ("off" | "track" | "album"), preamp_db ([-6, +6]), and peak anti-clipping.
func ComputeEffectiveReplayGain(rec ReplayGainRecord, mode string, preampDB float64, preventClipping bool) EffectiveReplayGain {
	normMode := NormalizeReplayGainMode(mode)
	clampedPreamp := ClampPreampDB(preampDB)

	res := EffectiveReplayGain{
		TrackKey:        rec.TrackKey,
		Mode:            normMode,
		SelectedSource:  ReplayGainModeOff,
		PreampDB:        clampedPreamp,
		Peak:            1.0,
		EffectiveGainDB: 0.0,
		LinearScale:     1.0,
		Applied:         false,
	}
	if normMode == ReplayGainModeOff {
		return res
	}

	var (
		selectedGain *float64
		selectedPeak *float64
		selectedSrc  string
	)
	switch normMode {
	case ReplayGainModeAlbum:
		if isValidGainPtr(rec.AlbumGainDB) {
			selectedGain = rec.AlbumGainDB
			selectedPeak = rec.AlbumPeak
			if !isValidPeakPtr(selectedPeak) && isValidPeakPtr(rec.TrackPeak) {
				selectedPeak = rec.TrackPeak
			}
			selectedSrc = ReplayGainModeAlbum
		} else if isValidGainPtr(rec.TrackGainDB) {
			selectedGain = rec.TrackGainDB
			selectedPeak = rec.TrackPeak
			selectedSrc = ReplayGainModeTrack
		}
	default: // ReplayGainModeTrack
		if isValidGainPtr(rec.TrackGainDB) {
			selectedGain = rec.TrackGainDB
			selectedPeak = rec.TrackPeak
			selectedSrc = ReplayGainModeTrack
		} else if isValidGainPtr(rec.AlbumGainDB) {
			selectedGain = rec.AlbumGainDB
			selectedPeak = rec.AlbumPeak
			selectedSrc = ReplayGainModeAlbum
		}
	}

	if selectedGain == nil {
		res.SelectedSource = "none"
		return res
	}

	peak := 1.0
	if isValidPeakPtr(selectedPeak) {
		peak = *selectedPeak
	}

	rawGainDB := *selectedGain + clampedPreamp
	rawLinear := math.Pow(10.0, rawGainDB/20.0)
	effLinear := rawLinear
	effGainDB := rawGainDB
	clipped := false

	if preventClipping && peak > 0.0 && rawLinear*peak > 1.0 {
		effLinear = 1.0 / peak
		effGainDB = 20.0 * math.Log10(effLinear)
		clipped = true
	}

	res.SelectedSource = selectedSrc
	res.SourceGainDB = *selectedGain
	res.Peak = peak
	res.EffectiveGainDB = effGainDB
	res.LinearScale = effLinear
	res.Applied = true
	res.ClippingPrevented = clipped
	return res
}

func parseReplayGainDB(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, "db") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	s = strings.ReplaceAll(s, ",", ".")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if v < minSanityGainDB {
		v = minSanityGainDB
	} else if v > maxSanityGainDB {
		v = maxSanityGainDB
	}
	return v, true
}

func parseReplayGainPeak(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	s = strings.ReplaceAll(s, ",", ".")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0.0 {
		return 0, false
	}
	return v, true
}

// parseR128Q78GainDB converts RFC 7845 signed 16-bit Q7.8 integer gain relative to -23 LUFS
// into ReplayGain 2.0 (-18 LUFS) dB via: val / 256.0 + 5.0.
func parseR128Q78GainDB(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 16)
	if err != nil {
		return 0, false
	}
	return float64(v)/256.0 + 5.0, true
}

// ReplayGainFromEBUR128 converts an EBU R128 integrated loudness measurement
// to ReplayGain 2.0 metadata (reference -18 LUFS). A true peak is included
// only when the probe provided a finite dBFS value.
func ReplayGainFromEBUR128(m LoudnessMeasurement) (ReplayGainRecord, bool) {
	if math.IsNaN(m.IntegratedLUFS) || math.IsInf(m.IntegratedLUFS, 0) || m.IntegratedLUFS < -70.0 {
		return ReplayGainRecord{}, false
	}
	gain := -18.0 - m.IntegratedLUFS
	if math.IsNaN(gain) || math.IsInf(gain, 0) {
		return ReplayGainRecord{}, false
	}
	if gain < minSanityGainDB {
		gain = minSanityGainDB
	} else if gain > maxSanityGainDB {
		gain = maxSanityGainDB
	}
	rec := ReplayGainRecord{
		TrackGainDB: floatPtr(gain),
		Source:      ReplayGainSourceEBUR128,
	}
	if m.HasTruePeak && !math.IsNaN(m.TruePeakDBFS) && !math.IsInf(m.TruePeakDBFS, 0) && m.TruePeakDBFS > -120.0 {
		peak := math.Pow(10.0, m.TruePeakDBFS/20.0)
		if peak > 0.0 && !math.IsInf(peak, 0) && !math.IsNaN(peak) {
			rec.TrackPeak = floatPtr(peak)
		}
	}
	return rec, true
}

func isValidGainPtr(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0)
}

func isValidPeakPtr(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p > 0.0
}

func floatPtr(v float64) *float64 {
	return &v
}
