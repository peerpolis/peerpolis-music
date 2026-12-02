package app

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func decodeEnvelope[T any](t *testing.T, raw []byte) (bool, T, string) {
	t.Helper()
	var env struct {
		OK    bool   `json:"ok"`
		Data  T      `json:"data"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v (raw=%s)", err, string(raw))
	}
	return env.OK, env.Data, env.Error
}

func TestRouterAudioEQAndReplayGainCommands(t *testing.T) {
	t.Parallel()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	ctx := context.Background()

	// 1. settings.get returns M6 audiophile defaults; settings.update clamps values.
	ok, st, errMsg := decodeEnvelope[config.Settings](t, router.Call(ctx, "settings.get", nil))
	if !ok {
		t.Fatalf("settings.get failed: %s", errMsg)
	}
	if st.Playback.AudioBackend != "auto" || !st.Playback.GaplessEnabled || st.Playback.CrossfadeSec != 0 ||
		st.Playback.ReplayGainMode != "track" || !st.Playback.ReplayGainPreventClipping || st.Playback.EQActivePresetID != "flat" {
		t.Fatalf("unexpected default playback settings: %+v", st.Playback)
	}

	ok, updatedSt, errMsg := decodeEnvelope[config.Settings](t, router.Call(ctx, "settings.update", []byte(`{
		"playback": {
			"audio_backend": "mpv",
			"gapless_enabled": true,
			"crossfade_sec": 25,
			"replaygain_mode": "album",
			"replaygain_preamp_db": 9.5,
			"replaygain_prevent_clipping": true,
			"eq_enabled": true,
			"eq_active_preset_id": "rock"
		}
	}`)))
	if !ok {
		t.Fatalf("settings.update failed: %s", errMsg)
	}
	if updatedSt.Playback.CrossfadeSec != 12.0 || updatedSt.Playback.ReplayGainPreampDB != 6.0 ||
		updatedSt.Playback.ReplayGainMode != "album" || updatedSt.Playback.AudioBackend != "mpv" ||
		!updatedSt.Playback.EQEnabled || updatedSt.Playback.EQActivePresetID != "rock" {
		t.Fatalf("expected clamped settings.update result, got %+v", updatedSt.Playback)
	}

	// 2. audio.eq.presets.list returns all 7 built-ins.
	ok, listRes, errMsg := decodeEnvelope[struct {
		Presets     []library.EQPreset `json:"presets"`
		Frequencies [10]int            `json:"frequencies"`
	}](t, router.Call(ctx, "audio.eq.presets.list", nil))
	if !ok {
		t.Fatalf("audio.eq.presets.list failed: %s", errMsg)
	}
	if len(listRes.Presets) != 7 || listRes.Frequencies[0] != 31 || listRes.Frequencies[9] != 16000 {
		t.Fatalf("unexpected initial EQ presets: len=%d freqs=%v", len(listRes.Presets), listRes.Frequencies)
	}

	// 3. audio.eq.presets.delete rejects built-in presets.
	ok, _, errMsg = decodeEnvelope[map[string]any](t, router.Call(ctx, "audio.eq.presets.delete", []byte(`{"id":"rock"}`)))
	if ok || !strings.Contains(strings.ToLower(errMsg), "built-in") {
		t.Fatalf("expected built-in delete rejection, got ok=%v err=%q", ok, errMsg)
	}

	// 4. audio.eq.presets.save creates a clamped custom preset.
	ok, saveRes, errMsg := decodeEnvelope[struct {
		Preset  library.EQPreset   `json:"preset"`
		Presets []library.EQPreset `json:"presets"`
	}](t, router.Call(ctx, "audio.eq.presets.save", []byte(`{
		"name": "Late Night Headphones",
		"bands": [15, 6, 2, 0, -1, 1, 2, 3, -18, 4],
		"preamp_db": -10
	}`)))
	if !ok {
		t.Fatalf("audio.eq.presets.save failed: %s", errMsg)
	}
	customID := saveRes.Preset.ID
	if customID == "" || saveRes.Preset.IsBuiltin || saveRes.Preset.Bands[0] != 12.0 || saveRes.Preset.Bands[8] != -12.0 || saveRes.Preset.PreampDB != -6.0 {
		t.Fatalf("unexpected saved custom preset: %+v", saveRes.Preset)
	}

	// 5. Device bindings set / list / resolveForDevice / remove.
	ok, bindRes, errMsg := decodeEnvelope[struct {
		Binding  library.EQDeviceBinding   `json:"binding"`
		Bindings []library.EQDeviceBinding `json:"bindings"`
	}](t, router.Call(ctx, "audio.eq.deviceBindings.set", []byte(`{
		"device_id": "b64-usb-headphones",
		"device_name": "USB Headphones",
		"preset_id": "`+customID+`",
		"enabled": true
	}`)))
	if !ok || len(bindRes.Bindings) != 1 || bindRes.Binding.PresetID != customID {
		t.Fatalf("audio.eq.deviceBindings.set unexpected: ok=%v res=%+v err=%s", ok, bindRes, errMsg)
	}

	ok, resolved, errMsg := decodeEnvelope[library.ResolvedDeviceEQ](t, router.Call(ctx, "audio.eq.resolveForDevice", []byte(`{
		"device_id": "b64-usb-headphones",
		"device_name": "USB Headphones"
	}`)))
	if !ok || !resolved.Bound || resolved.Preset.ID != customID || !resolved.EffectiveEnabled {
		t.Fatalf("audio.eq.resolveForDevice bound unexpected: ok=%v res=%+v err=%s", ok, resolved, errMsg)
	}

	ok, listBind, errMsg := decodeEnvelope[struct {
		Bindings []library.EQDeviceBinding `json:"bindings"`
	}](t, router.Call(ctx, "audio.eq.deviceBindings.list", nil))
	if !ok || len(listBind.Bindings) != 1 {
		t.Fatalf("audio.eq.deviceBindings.list failed: ok=%v len=%d err=%s", ok, len(listBind.Bindings), errMsg)
	}

	// Set custom preset as active global preset, then delete it -> must reset active preset to "flat".
	ok, _, errMsg = decodeEnvelope[config.Settings](t, router.Call(ctx, "settings.update", []byte(`{"playback":{"eq_active_preset_id":"`+customID+`"}}`)))
	if !ok {
		t.Fatalf("settings.update active preset failed: %s", errMsg)
	}
	ok, delRes, errMsg := decodeEnvelope[struct {
		Deleted bool               `json:"deleted"`
		Presets []library.EQPreset `json:"presets"`
	}](t, router.Call(ctx, "audio.eq.presets.delete", []byte(`{"id":"`+customID+`"}`)))
	if !ok || !delRes.Deleted || len(delRes.Presets) != 7 {
		t.Fatalf("audio.eq.presets.delete custom failed: ok=%v res=%+v err=%s", ok, delRes, errMsg)
	}
	ok, afterDelSt, _ := decodeEnvelope[config.Settings](t, router.Call(ctx, "settings.get", nil))
	if !ok || afterDelSt.Playback.EQActivePresetID != "flat" {
		t.Fatalf("expected eq_active_preset_id reset to flat after deleting active custom preset, got %+v", afterDelSt.Playback)
	}

	// Bind & explicitly remove device binding.
	ok, _, errMsg = decodeEnvelope[map[string]any](t, router.Call(ctx, "audio.eq.deviceBindings.set", []byte(`{"device_id":"dev-1","device_name":"DAC","preset_id":"jazz"}`)))
	if !ok {
		t.Fatalf("bind dev-1 failed: %s", errMsg)
	}
	ok, remRes, errMsg := decodeEnvelope[struct {
		Removed  bool                      `json:"removed"`
		Bindings []library.EQDeviceBinding `json:"bindings"`
	}](t, router.Call(ctx, "audio.eq.deviceBindings.remove", []byte(`{"device_id":"dev-1"}`)))
	if !ok || !remRes.Removed || len(remRes.Bindings) != 0 {
		t.Fatalf("audio.eq.deviceBindings.remove failed: ok=%v res=%+v err=%s", ok, remRes, errMsg)
	}

	// 6. ReplayGain save / get / computeEffective (tags + cached lookup + anti-clipping).
	ok, rgSave, errMsg := decodeEnvelope[struct {
		ReplayGain library.ReplayGainRecord `json:"replaygain"`
	}](t, router.Call(ctx, "audio.replaygain.save", []byte(`{
		"recording_mbid": "rec-rg-1",
		"tags": {
			"replaygain_track_gain": "-6.20 dB",
			"replaygain_track_peak": "0.95",
			"r128_album_gain": "-1536"
		}
	}`)))
	if !ok || rgSave.ReplayGain.TrackGainDB == nil || math.Abs(*rgSave.ReplayGain.TrackGainDB-(-6.20)) > 1e-4 {
		t.Fatalf("audio.replaygain.save failed: ok=%v res=%+v err=%s", ok, rgSave, errMsg)
	}
	// r128_album_gain = -1536 / 256.0 + 5.0 = -6.0 + 5.0 = -1.0 dB
	if rgSave.ReplayGain.AlbumGainDB == nil || math.Abs(*rgSave.ReplayGain.AlbumGainDB-(-1.0)) > 1e-4 {
		t.Fatalf("expected converted R128 album gain -1.0 dB, got %+v", rgSave.ReplayGain.AlbumGainDB)
	}

	ok, rgGet, errMsg := decodeEnvelope[struct {
		Found      bool                     `json:"found"`
		ReplayGain library.ReplayGainRecord `json:"replaygain"`
	}](t, router.Call(ctx, "audio.replaygain.get", []byte(`{"recording_mbid":"rec-rg-1"}`)))
	if !ok || !rgGet.Found || rgGet.ReplayGain.TrackKey != "rec-rg-1" {
		t.Fatalf("audio.replaygain.get failed: ok=%v res=%+v err=%s", ok, rgGet, errMsg)
	}

	// Settings currently have mode="album", preamp=+6.0, prevent_clipping=true.
	// Album gain (-1.0) + preamp (+6.0) = +5.0 dB, peak falls back to track_peak 0.95 -> clamped to -20*log10(0.95) ~= +0.4455 dB.
	ok, eff, errMsg := decodeEnvelope[library.EffectiveReplayGain](t, router.Call(ctx, "audio.replaygain.computeEffective", []byte(`{
		"recording_mbid": "rec-rg-1"
	}`)))
	if !ok || !eff.Applied || !eff.ClippingPrevented || eff.SelectedSource != "album" {
		t.Fatalf("audio.replaygain.computeEffective unexpected: ok=%v eff=%+v err=%s", ok, eff, errMsg)
	}
	wantMaxDb := 20.0 * math.Log10(1.0/0.95)
	if math.Abs(eff.EffectiveGainDB-wantMaxDb) > 1e-3 {
		t.Fatalf("expected clipped effective_gain_db ~= %.4f, got %.4f", wantMaxDb, eff.EffectiveGainDB)
	}
}
