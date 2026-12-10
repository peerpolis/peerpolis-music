package library

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestM59_2ParseFFprobeTags(t *testing.T) {
	t.Parallel()
	tags, err := parseFFprobeTags([]byte(`{
		"streams": [
			{"tags": {"REPLAYGAIN_TRACK_GAIN": "-3.00 dB", "artist": "Stream Artist"}}
		],
		"format": {
			"tags": {
				"REPLAYGAIN_TRACK_GAIN": "-6.20 dB",
				"REPLAYGAIN_ALBUM_GAIN": "-1.00 dB",
				"encoder": "Lavf"
			}
		}
	}`))
	if err != nil {
		t.Fatalf("parseFFprobeTags: %v", err)
	}
	if tags["REPLAYGAIN_TRACK_GAIN"] != "-6.20 dB" {
		t.Fatalf("format tag should win: %#v", tags)
	}
	if tags["REPLAYGAIN_ALBUM_GAIN"] != "-1.00 dB" || tags["artist"] != "Stream Artist" {
		t.Fatalf("merged tags = %#v", tags)
	}
	if _, err := parseFFprobeTags([]byte(`not-json`)); err == nil {
		t.Fatal("invalid ffprobe JSON must fail")
	}
}

func TestM59_2ParseFFmpegEBUR128Summary(t *testing.T) {
	t.Parallel()
	output := `
[Parsed_ebur128_0 @ 0x1] t: 0.999977   TARGET:-23 LUFS    M:-21.8 S:-120.7     I: -21.8 LUFS       LRA:   0.0 LU  FTPK: -18.1 dBFS  TPK: -18.1 dBFS
[Parsed_ebur128_0 @ 0x1] Summary:

  Integrated loudness:
    I:         -14.2 LUFS
    Threshold: -24.2 LUFS

  Loudness range:
    LRA:         5.0 LU
    Threshold:  -34.2 LUFS
    LRA low:    -17.0 LUFS
    LRA high:   -12.0 LUFS

  True peak:
    Peak:       -1.3 dBFS
`
	measurement, err := parseFFmpegEBUR128Output(output)
	if err != nil {
		t.Fatalf("parseFFmpegEBUR128Output: %v", err)
	}
	if math.Abs(measurement.IntegratedLUFS-(-14.2)) > 1e-9 {
		t.Fatalf("integrated = %v", measurement.IntegratedLUFS)
	}
	if !measurement.HasTruePeak || math.Abs(measurement.TruePeakDBFS-(-1.3)) > 1e-9 {
		t.Fatalf("true peak = %+v", measurement)
	}
	rec, ok := ReplayGainFromEBUR128(measurement)
	if !ok || rec.TrackGainDB == nil || math.Abs(*rec.TrackGainDB-(-3.8)) > 1e-9 {
		t.Fatalf("converted record = %+v ok=%v", rec, ok)
	}
}

func TestM59_2ParseFFmpegEBUR128SilenceAndMalformed(t *testing.T) {
	t.Parallel()
	silence := `
Summary:
  Integrated loudness:
    I:         -inf LUFS
    Threshold: -inf LUFS
  True peak:
    Peak:       -inf dBFS
`
	measurement, err := parseFFmpegEBUR128Output(silence)
	if err != nil {
		t.Fatalf("silence parse: %v", err)
	}
	if !math.IsInf(measurement.IntegratedLUFS, -1) || measurement.HasTruePeak {
		t.Fatalf("silence measurement = %+v", measurement)
	}
	if _, ok := ReplayGainFromEBUR128(measurement); ok {
		t.Fatal("silence must not produce a gain")
	}
	if _, err := parseFFmpegEBUR128Output("ffmpeg failed without a summary"); err == nil {
		t.Fatal("missing summary must fail")
	}
}

func TestM59_2ValidateLoudnessPath(t *testing.T) {
	t.Parallel()
	valid := filepath.Join(t.TempDir(), "track.flac")
	if _, err := validateLoudnessPath(valid); err == nil {
		t.Fatal("missing file must be rejected")
	}
	for _, raw := range []string{
		"",
		"relative.flac",
		"https://example.invalid/track.flac",
		"/tmp/track.m3u",
	} {
		if _, err := validateLoudnessPath(raw); err == nil {
			t.Fatalf("path %q must be rejected", raw)
		}
	}
	if !strings.HasSuffix(valid, ".flac") {
		t.Fatalf("fixture path = %q", valid)
	}
}
