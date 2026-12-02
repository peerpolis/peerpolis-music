package library

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSequentialMigration005OnExistingM4DBAndAudioPrefsCRUD(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "music-m6.db")

	// Simulate an existing M4 database containing migrations 001..004 and existing user rows.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at_unix INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, mig := range []string{
		"001_metadata_cache.sql",
		"002_user_library.sql",
		"003_external_addons.sql",
		"004_tier0_sync.sql",
	} {
		sqlBytes, readErr := migrationsFS.ReadFile("migrations/" + mig)
		if readErr != nil {
			t.Fatalf("read migration %s: %v", mig, readErr)
		}
		if _, execErr := rawDB.ExecContext(ctx, string(sqlBytes)); execErr != nil {
			t.Fatalf("exec migration %s: %v", mig, execErr)
		}
		if _, recErr := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at_unix) VALUES (?, 1700000000);`, mig); recErr != nil {
			t.Fatalf("record migration %s: %v", mig, recErr)
		}
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO playlists (id, name, description, cover_path, created_at_unix, updated_at_unix) VALUES ('pl-1', 'Existing M4 Playlist', '', '', 1700000000, 1700000000);`); err != nil {
		t.Fatalf("seed M4 playlist: %v", err)
	}
	_ = rawDB.Close()

	// Re-open with library.Open -> applies 005_audiophile_playback.sql seamlessly.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	defer db.Close()

	// Verify M4 data was preserved intact.
	libStore := NewLibraryStore(db)
	if pl, err := libStore.GetPlaylist(ctx, "pl-1"); err != nil || pl.Name != "Existing M4 Playlist" {
		t.Fatalf("expected M4 playlist preserved, got %+v err=%v", pl, err)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store := NewAudioPrefsStore(db).WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	// 1. Verify all 7 deterministic built-in EQ presets are seeded in canonical order.
	presets, err := store.ListEQPresets(ctx)
	if err != nil {
		t.Fatalf("ListEQPresets: %v", err)
	}
	wantBuiltins := []string{"flat", "rock", "jazz", "classical", "electronic", "bass_boost", "vocal"}
	if len(presets) != len(wantBuiltins) {
		t.Fatalf("expected %d built-in presets, got %d: %+v", len(wantBuiltins), len(presets), presets)
	}
	for i, wantID := range wantBuiltins {
		if presets[i].ID != wantID || !presets[i].IsBuiltin {
			t.Fatalf("preset[%d] = (%q, builtin=%v), want (%q, builtin=true)", i, presets[i].ID, presets[i].IsBuiltin, wantID)
		}
	}

	// 2. Built-in presets cannot be deleted or overwritten.
	if err := store.DeleteEQPreset(ctx, "rock"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "built-in") {
		t.Fatalf("expected error deleting built-in preset, got %v", err)
	}
	if _, err := store.SaveEQPreset(ctx, EQPreset{ID: "flat", Name: "Hacked Flat"}); err == nil {
		t.Fatal("expected error overwriting built-in preset")
	}

	// 3. Save custom preset with out-of-range bands & preamp -> clamped cleanly.
	custom, err := store.SaveEQPreset(ctx, EQPreset{
		Name:     "Studio Cans",
		Bands:    [10]float64{18.5, 4.0, -15.0, math.NaN(), 1.5, 0.0, -2.5, 3.0, math.Inf(1), -12.0},
		PreampDB: -9.5,
	})
	if err != nil {
		t.Fatalf("SaveEQPreset custom: %v", err)
	}
	if custom.ID == "" || custom.IsBuiltin {
		t.Fatalf("unexpected custom preset metadata: %+v", custom)
	}
	if custom.Bands[0] != 12.0 || custom.Bands[2] != -12.0 || custom.Bands[3] != 0.0 || custom.Bands[8] != 0.0 || custom.PreampDB != -6.0 {
		t.Fatalf("expected clamped bands/preamp, got bands=%v preamp=%v", custom.Bands, custom.PreampDB)
	}

	// 4. Per-device EQ bindings & ResolveEQForDevice.
	forceOn := true
	binding, err := store.SetEQDeviceBinding(ctx, EQDeviceBinding{
		DeviceID:   "dev-hd650",
		DeviceName: "Sennheiser HD 650",
		PresetID:   custom.ID,
		Enabled:    &forceOn,
	})
	if err != nil {
		t.Fatalf("SetEQDeviceBinding: %v", err)
	}
	if binding.PresetID != custom.ID || binding.Enabled == nil || !*binding.Enabled {
		t.Fatalf("unexpected saved binding: %+v", binding)
	}

	// Bound lookup by device_id overrides globalEnabled=false.
	resolved, err := store.ResolveEQForDevice(ctx, "dev-hd650", "Sennheiser HD 650", false, "flat")
	if err != nil {
		t.Fatalf("ResolveEQForDevice bound: %v", err)
	}
	if !resolved.Bound || resolved.Preset.ID != custom.ID || !resolved.EffectiveEnabled {
		t.Fatalf("unexpected bound device resolution: %+v", resolved)
	}

	// Fallback lookup by device_name when OS changes device_id across sessions.
	resolvedByName, err := store.ResolveEQForDevice(ctx, "dev-hd650-new-id", "sennheiser hd 650", false, "flat")
	if err != nil {
		t.Fatalf("ResolveEQForDevice by name: %v", err)
	}
	if !resolvedByName.Bound || resolvedByName.Preset.ID != custom.ID {
		t.Fatalf("expected name fallback match, got %+v", resolvedByName)
	}

	// Unbound device falls back to global preset & enabled flag.
	unbound, err := store.ResolveEQForDevice(ctx, "dev-speakers", "Desktop Speakers", true, "jazz")
	if err != nil {
		t.Fatalf("ResolveEQForDevice unbound: %v", err)
	}
	if unbound.Bound || unbound.Preset.ID != "jazz" || !unbound.EffectiveEnabled {
		t.Fatalf("unexpected unbound device resolution: %+v", unbound)
	}

	// Deleting custom preset cascades device binding removal cleanly.
	if err := store.DeleteEQPreset(ctx, custom.ID); err != nil {
		t.Fatalf("DeleteEQPreset custom: %v", err)
	}
	bindings, err := store.ListEQDeviceBindings(ctx)
	if err != nil {
		t.Fatalf("ListEQDeviceBindings after cascade: %v", err)
	}
	if len(bindings) != 0 {
		t.Fatalf("expected ON DELETE CASCADE to clear device bindings, got %+v", bindings)
	}

	// Re-bind to built-in and explicitly remove.
	if _, err := store.SetEQDeviceBinding(ctx, EQDeviceBinding{DeviceID: "dev-dac", DeviceName: "USB DAC", PresetID: "vocal"}); err != nil {
		t.Fatalf("SetEQDeviceBinding vocal: %v", err)
	}
	if err := store.RemoveEQDeviceBinding(ctx, "dev-dac"); err != nil {
		t.Fatalf("RemoveEQDeviceBinding: %v", err)
	}

	// 5. ReplayGain cache persistence (distinguishing 0.0 dB from absent NULL fields).
	zeroDB := 0.0
	peak := 0.9421
	savedRG, err := store.SaveReplayGain(ctx, ReplayGainRecord{
		TrackKey:    "rec-mbid-001",
		TrackGainDB: &zeroDB,
		TrackPeak:   &peak,
		Source:      ReplayGainSourceEBUR128,
	})
	if err != nil {
		t.Fatalf("SaveReplayGain: %v", err)
	}
	if savedRG.Source != ReplayGainSourceEBUR128 || savedRG.TrackGainDB == nil || *savedRG.TrackGainDB != 0.0 || savedRG.AlbumGainDB != nil {
		t.Fatalf("unexpected saved replaygain: %+v", savedRG)
	}

	gotRG, found, err := store.GetReplayGain(ctx, "rec-mbid-001")
	if err != nil || !found {
		t.Fatalf("GetReplayGain: found=%v err=%v", found, err)
	}
	if gotRG.TrackGainDB == nil || *gotRG.TrackGainDB != 0.0 || gotRG.TrackPeak == nil || math.Abs(*gotRG.TrackPeak-0.9421) > 1e-6 || gotRG.AlbumGainDB != nil {
		t.Fatalf("loaded replaygain mismatch: %+v", gotRG)
	}

	// Invalid replaygain source is rejected.
	if _, err := store.SaveReplayGain(ctx, ReplayGainRecord{TrackKey: "rec-bad", Source: "magic"}); err == nil {
		t.Fatal("expected error for invalid replaygain source")
	}
}
