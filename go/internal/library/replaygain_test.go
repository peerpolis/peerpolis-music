package library

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestParseReplayGainTagsAndR128(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		tags          map[string]string
		wantOK        bool
		wantTrackGain *float64
		wantTrackPeak *float64
		wantAlbumGain *float64
		wantAlbumPeak *float64
	}{
		{
			name:   "empty tags",
			tags:   map[string]string{"artist": "Daft Punk"},
			wantOK: false,
		},
		{
			name: "standard replaygain track and album tags with mixed case and units",
			tags: map[string]string{
				"REPLAYGAIN_TRACK_GAIN":      "-6.42 dB",
				"replaygain_track_peak":      "0.988547",
				"TXXX:replaygain_album_gain": "+1.25 DB",
				"replaygain_album_peak":      "1.021000",
			},
			wantOK:        true,
			wantTrackGain: floatPtr(-6.42),
			wantTrackPeak: floatPtr(0.988547),
			wantAlbumGain: floatPtr(1.25),
			wantAlbumPeak: floatPtr(1.021),
		},
		{
			name: "RFC 7845 Opus R128 Q7.8 conversion (+5.0 dB LUFS-to-RG offset)",
			tags: map[string]string{
				"R128_TRACK_GAIN": "-2560", // -10.0 + 5.0 = -5.0 dB
				"r128_album_gain": "-1280", // -5.0 + 5.0 = 0.0 dB
			},
			wantOK:        true,
			wantTrackGain: floatPtr(-5.0),
			wantAlbumGain: floatPtr(0.0),
		},
		{
			name: "explicit replaygain tag takes precedence over R128",
			tags: map[string]string{
				"replaygain_track_gain": "-7.5 dB",
				"r128_track_gain":       "-256",
				"r128_album_gain":       "-512", // -2.0 + 5.0 = +3.0 dB
			},
			wantOK:        true,
			wantTrackGain: floatPtr(-7.5),
			wantAlbumGain: floatPtr(3.0),
		},
		{
			name: "invalid zero/negative peak ignored while valid gain kept",
			tags: map[string]string{
				"replaygain_track_gain": "-3.25",
				"replaygain_track_peak": "0",
				"replaygain_album_peak": "-0.5",
			},
			wantOK:        true,
			wantTrackGain: floatPtr(-3.25),
			wantTrackPeak: nil,
			wantAlbumPeak: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ParseReplayGainTags(tc.tags)
			if ok != tc.wantOK {
				t.Fatalf("ParseReplayGainTags ok=%v, want %v (got=%+v)", ok, tc.wantOK, got)
			}
			if !tc.wantOK {
				return
			}
			assertOptFloat(t, "TrackGainDB", got.TrackGainDB, tc.wantTrackGain)
			assertOptFloat(t, "TrackPeak", got.TrackPeak, tc.wantTrackPeak)
			assertOptFloat(t, "AlbumGainDB", got.AlbumGainDB, tc.wantAlbumGain)
			assertOptFloat(t, "AlbumPeak", got.AlbumPeak, tc.wantAlbumPeak)
		})
	}
}

func TestComputeEffectiveReplayGain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		rec             ReplayGainRecord
		mode            string
		preampDB        float64
		preventClipping bool
		wantApplied     bool
		wantSource      string
		wantGainDB      float64
		wantClipped     bool
	}{
		{
			name: "mode off returns unity gain",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(-8.0),
				TrackPeak:   floatPtr(0.95),
			},
			mode:            ReplayGainModeOff,
			preampDB:        3.0,
			preventClipping: true,
			wantApplied:     false,
			wantSource:      "off",
			wantGainDB:      0.0,
			wantClipped:     false,
		},
		{
			name: "track mode negative gain with preamp no clipping",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(-6.0),
				TrackPeak:   floatPtr(0.95),
				AlbumGainDB: floatPtr(-4.0),
				AlbumPeak:   floatPtr(0.99),
			},
			mode:            ReplayGainModeTrack,
			preampDB:        2.0,
			preventClipping: true,
			wantApplied:     true,
			wantSource:      "track",
			wantGainDB:      -4.0,
			wantClipped:     false,
		},
		{
			name: "album mode selects album gain when present",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(-7.0),
				TrackPeak:   floatPtr(0.9),
				AlbumGainDB: floatPtr(-3.5),
				AlbumPeak:   floatPtr(0.98),
			},
			mode:            ReplayGainModeAlbum,
			preampDB:        0.0,
			preventClipping: true,
			wantApplied:     true,
			wantSource:      "album",
			wantGainDB:      -3.5,
			wantClipped:     false,
		},
		{
			name: "album mode falls back to track gain when album gain absent",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(-5.5),
				TrackPeak:   floatPtr(0.85),
			},
			mode:            ReplayGainModeAlbum,
			preampDB:        0.0,
			preventClipping: true,
			wantApplied:     true,
			wantSource:      "track",
			wantGainDB:      -5.5,
			wantClipped:     false,
		},
		{
			name: "anti-clipping clamps positive boost against peak",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(4.0),
				TrackPeak:   floatPtr(0.8), // max safe linear = 1/0.8 = 1.25 -> ~+1.9382 dB
			},
			mode:            ReplayGainModeTrack,
			preampDB:        3.0, // raw = +7.0 dB -> linear ~2.2387 * 0.8 = 1.79 > 1.0
			preventClipping: true,
			wantApplied:     true,
			wantSource:      "track",
			wantGainDB:      20.0 * math.Log10(1.0/0.8),
			wantClipped:     true,
		},
		{
			name: "anti-clipping disabled permits full boost",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(4.0),
				TrackPeak:   floatPtr(0.8),
			},
			mode:            ReplayGainModeTrack,
			preampDB:        9.0, // clamped preamp = +6.0 -> raw = +10.0 dB
			preventClipping: false,
			wantApplied:     true,
			wantSource:      "track",
			wantGainDB:      10.0,
			wantClipped:     false,
		},
		{
			name: "missing peak defaults conservatively to 1.0 when prevent_clipping is true",
			rec: ReplayGainRecord{
				TrackGainDB: floatPtr(3.0),
			},
			mode:            ReplayGainModeTrack,
			preampDB:        0.0,
			preventClipping: true,
			wantApplied:     true,
			wantSource:      "track",
			wantGainDB:      0.0,
			wantClipped:     true,
		},
		{
			name:            "untagged track does not apply gain",
			rec:             ReplayGainRecord{},
			mode:            ReplayGainModeTrack,
			preampDB:        4.0,
			preventClipping: true,
			wantApplied:     false,
			wantSource:      "none",
			wantGainDB:      0.0,
			wantClipped:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeEffectiveReplayGain(tc.rec, tc.mode, tc.preampDB, tc.preventClipping)
			if got.Applied != tc.wantApplied || got.SelectedSource != tc.wantSource || got.ClippingPrevented != tc.wantClipped {
				t.Fatalf("ComputeEffectiveReplayGain = %+v, want applied=%v source=%q clipped=%v",
					got, tc.wantApplied, tc.wantSource, tc.wantClipped)
			}
			if !almostEqual(got.EffectiveGainDB, tc.wantGainDB, 1e-4) {
				t.Fatalf("EffectiveGainDB = %.6f, want %.6f", got.EffectiveGainDB, tc.wantGainDB)
			}
			wantLinear := math.Pow(10.0, tc.wantGainDB/20.0)
			if !almostEqual(got.LinearScale, wantLinear, 1e-4) {
				t.Fatalf("LinearScale = %.6f, want %.6f", got.LinearScale, wantLinear)
			}
			if tc.preventClipping && got.Applied && got.LinearScale*got.Peak > 1.0+1e-6 {
				t.Fatalf("clipping guard violated: linear=%.6f * peak=%.6f > 1.0", got.LinearScale, got.Peak)
			}
		})
	}
}

func assertOptFloat(t *testing.T, label string, got, want *float64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s = %v, want nil", label, *got)
		}
		return
	}
	if got == nil {
		t.Fatalf("%s = nil, want %v", label, *want)
	}
	if !almostEqual(*got, *want, 1e-4) {
		t.Fatalf("%s = %.6f, want %.6f", label, *got, *want)
	}
}
