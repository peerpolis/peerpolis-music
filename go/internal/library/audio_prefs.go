package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	MinEQBandDB       = -12.0
	MaxEQBandDB       = 12.0
	DefaultEQPresetID = "flat"
)

// EQBandFrequencies defines the canonical 10-band ISO octave center frequencies in Hz.
var EQBandFrequencies = [10]int{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

var builtinPresetOrder = map[string]int{
	"flat":       0,
	"rock":       1,
	"jazz":       2,
	"classical":  3,
	"electronic": 4,
	"bass_boost": 5,
	"vocal":      6,
}

// EQPreset represents a built-in or user-saved 10-band ISO graphic equalizer curve.
type EQPreset struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	IsBuiltin bool        `json:"is_builtin"`
	Bands     [10]float64 `json:"bands"`
	PreampDB  float64     `json:"preamp_db"`
	UpdatedAt int64       `json:"updated_at"`
}

// EQDeviceBinding binds an audio output device to a specific EQ preset and optional enabled override.
type EQDeviceBinding struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	PresetID   string `json:"preset_id"`
	Enabled    *bool  `json:"enabled,omitempty"`
	UpdatedAt  int64  `json:"updated_at"`
}

// ResolvedDeviceEQ is the effective EQ configuration resolved for an active output device.
type ResolvedDeviceEQ struct {
	DeviceID         string           `json:"device_id"`
	DeviceName       string           `json:"device_name"`
	Bound            bool             `json:"bound"`
	Binding          *EQDeviceBinding `json:"binding,omitempty"`
	Preset           EQPreset         `json:"preset"`
	EffectiveEnabled bool             `json:"effective_enabled"`
}

// AudioPrefsStore manages SQLite persistence for 10-band EQ presets, per-device EQ bindings,
// and the ReplayGain loudness cache.
type AudioPrefsStore struct {
	db  *DB
	now func() time.Time
}

// NewAudioPrefsStore constructs an AudioPrefsStore backed by db.
func NewAudioPrefsStore(db *DB) *AudioPrefsStore {
	return &AudioPrefsStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic unit tests.
func (s *AudioPrefsStore) WithClock(fn func() time.Time) *AudioPrefsStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// ClampEQBandDB sanitizes and clamps a single EQ band gain in dB to [-12.0, +12.0].
func ClampEQBandDB(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0.0
	}
	if v < MinEQBandDB {
		return MinEQBandDB
	}
	if v > MaxEQBandDB {
		return MaxEQBandDB
	}
	return v
}

// ListEQPresets returns all built-in and custom 10-band EQ presets.
func (s *AudioPrefsStore) ListEQPresets(ctx context.Context) ([]EQPreset, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT id, name, is_builtin,
		       band_31, band_62, band_125, band_250, band_500,
		       band_1000, band_2000, band_4000, band_8000, band_16000,
		       preamp_db, updated_at
		FROM eq_presets
	`)
	if err != nil {
		return nil, fmt.Errorf("list eq_presets: %w", err)
	}
	defer rows.Close()

	out := make([]EQPreset, 0)
	for rows.Next() {
		p, err := scanEQPreset(rows)
		if err != nil {
			return nil, fmt.Errorf("scan eq_preset: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsBuiltin != b.IsBuiltin {
			return a.IsBuiltin
		}
		if a.IsBuiltin && b.IsBuiltin {
			oa, oka := builtinPresetOrder[a.ID]
			ob, okb := builtinPresetOrder[b.ID]
			if oka && okb && oa != ob {
				return oa < ob
			}
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return la < lb
		}
		return a.ID < b.ID
	})

	return out, nil
}

// GetEQPreset fetches a single EQ preset by ID.
func (s *AudioPrefsStore) GetEQPreset(ctx context.Context, id string) (EQPreset, bool, error) {
	ctx = defaultCtx(ctx)
	id = strings.TrimSpace(id)
	if id == "" {
		return EQPreset{}, false, nil
	}
	row := s.db.SQL().QueryRowContext(ctx, `
		SELECT id, name, is_builtin,
		       band_31, band_62, band_125, band_250, band_500,
		       band_1000, band_2000, band_4000, band_8000, band_16000,
		       preamp_db, updated_at
		FROM eq_presets
		WHERE id = ?
	`, id)
	p, err := scanEQPreset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return EQPreset{}, false, nil
	}
	if err != nil {
		return EQPreset{}, false, fmt.Errorf("get eq_preset %q: %w", id, err)
	}
	return p, true, nil
}

// SaveEQPreset creates or updates a custom 10-band EQ preset. Built-in presets cannot be overwritten.
func (s *AudioPrefsStore) SaveEQPreset(ctx context.Context, preset EQPreset) (EQPreset, error) {
	ctx = defaultCtx(ctx)
	preset.ID = strings.TrimSpace(preset.ID)
	preset.Name = strings.TrimSpace(preset.Name)
	if preset.Name == "" {
		return EQPreset{}, errors.New("eq preset name must not be empty")
	}
	if preset.ID == "" {
		preset.ID = newShortID("custom")
	}

	var existingBuiltin int
	err := s.db.SQL().QueryRowContext(ctx, `SELECT is_builtin FROM eq_presets WHERE id = ?`, preset.ID).Scan(&existingBuiltin)
	if err == nil && existingBuiltin != 0 {
		return EQPreset{}, fmt.Errorf("cannot overwrite built-in EQ preset %q", preset.ID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return EQPreset{}, fmt.Errorf("check eq_preset %q: %w", preset.ID, err)
	}

	for i := range preset.Bands {
		preset.Bands[i] = ClampEQBandDB(preset.Bands[i])
	}
	preset.PreampDB = ClampPreampDB(preset.PreampDB)
	preset.IsBuiltin = false
	preset.UpdatedAt = s.now().UTC().Unix()

	_, err = s.db.SQL().ExecContext(ctx, `
		INSERT INTO eq_presets (
			id, name, is_builtin,
			band_31, band_62, band_125, band_250, band_500,
			band_1000, band_2000, band_4000, band_8000, band_16000,
			preamp_db, updated_at
		) VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name       = excluded.name,
			band_31    = excluded.band_31,
			band_62    = excluded.band_62,
			band_125   = excluded.band_125,
			band_250   = excluded.band_250,
			band_500   = excluded.band_500,
			band_1000  = excluded.band_1000,
			band_2000  = excluded.band_2000,
			band_4000  = excluded.band_4000,
			band_8000  = excluded.band_8000,
			band_16000 = excluded.band_16000,
			preamp_db  = excluded.preamp_db,
			updated_at = excluded.updated_at
	`,
		preset.ID, preset.Name,
		preset.Bands[0], preset.Bands[1], preset.Bands[2], preset.Bands[3], preset.Bands[4],
		preset.Bands[5], preset.Bands[6], preset.Bands[7], preset.Bands[8], preset.Bands[9],
		preset.PreampDB, preset.UpdatedAt,
	)
	if err != nil {
		return EQPreset{}, fmt.Errorf("save eq_preset %q: %w", preset.ID, err)
	}
	return preset, nil
}

// DeleteEQPreset deletes a custom EQ preset. Built-in presets are protected and rejected.
func (s *AudioPrefsStore) DeleteEQPreset(ctx context.Context, id string) error {
	ctx = defaultCtx(ctx)
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("eq preset id must not be empty")
	}

	var isBuiltin int
	err := s.db.SQL().QueryRowContext(ctx, `SELECT is_builtin FROM eq_presets WHERE id = ?`, id).Scan(&isBuiltin)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("eq preset %q not found", id)
	}
	if err != nil {
		return fmt.Errorf("check eq_preset %q: %w", id, err)
	}
	if isBuiltin != 0 {
		return fmt.Errorf("cannot delete built-in EQ preset %q", id)
	}

	if _, err := s.db.SQL().ExecContext(ctx, `DELETE FROM eq_presets WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete eq_preset %q: %w", id, err)
	}
	return nil
}

// ListEQDeviceBindings returns all persisted audio-device-to-EQ-preset bindings.
func (s *AudioPrefsStore) ListEQDeviceBindings(ctx context.Context) ([]EQDeviceBinding, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT device_id, device_name, preset_id, enabled, updated_at
		FROM eq_device_bindings
		ORDER BY LOWER(device_name) ASC, device_id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list eq_device_bindings: %w", err)
	}
	defer rows.Close()

	out := make([]EQDeviceBinding, 0)
	for rows.Next() {
		b, err := scanEQDeviceBinding(rows)
		if err != nil {
			return nil, fmt.Errorf("scan eq_device_binding: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SetEQDeviceBinding binds an audio output device to an existing EQ preset.
func (s *AudioPrefsStore) SetEQDeviceBinding(ctx context.Context, binding EQDeviceBinding) (EQDeviceBinding, error) {
	ctx = defaultCtx(ctx)
	binding.DeviceID = strings.TrimSpace(binding.DeviceID)
	binding.DeviceName = strings.TrimSpace(binding.DeviceName)
	binding.PresetID = strings.TrimSpace(binding.PresetID)
	if binding.DeviceID == "" {
		return EQDeviceBinding{}, errors.New("device_id must not be empty")
	}
	if binding.PresetID == "" {
		return EQDeviceBinding{}, errors.New("preset_id must not be empty")
	}

	if _, found, err := s.GetEQPreset(ctx, binding.PresetID); err != nil {
		return EQDeviceBinding{}, err
	} else if !found {
		return EQDeviceBinding{}, fmt.Errorf("eq preset %q not found", binding.PresetID)
	}

	var enabledSQL sql.NullInt64
	if binding.Enabled != nil {
		enabledSQL = sql.NullInt64{Int64: int64(boolToInt(*binding.Enabled)), Valid: true}
	}
	binding.UpdatedAt = s.now().UTC().Unix()

	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO eq_device_bindings (device_id, device_name, preset_id, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			device_name = excluded.device_name,
			preset_id   = excluded.preset_id,
			enabled     = excluded.enabled,
			updated_at  = excluded.updated_at
	`, binding.DeviceID, binding.DeviceName, binding.PresetID, enabledSQL, binding.UpdatedAt); err != nil {
		return EQDeviceBinding{}, fmt.Errorf("set eq_device_binding %q: %w", binding.DeviceID, err)
	}
	return binding, nil
}

// RemoveEQDeviceBinding removes a device's EQ preset binding.
func (s *AudioPrefsStore) RemoveEQDeviceBinding(ctx context.Context, deviceID string) error {
	ctx = defaultCtx(ctx)
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errors.New("device_id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM eq_device_bindings WHERE device_id = ?`, deviceID)
	if err != nil {
		return fmt.Errorf("delete eq_device_binding %q: %w", deviceID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("eq device binding %q not found", deviceID)
	}
	return nil
}

// ResolveEQForDevice resolves the effective EQ preset and enabled state for an output device.
// It looks up exact device_id first, then case-insensitive device_name, and falls back to the
// global preset/enabled preferences when unbound.
func (s *AudioPrefsStore) ResolveEQForDevice(
	ctx context.Context,
	deviceID string,
	deviceName string,
	globalEnabled bool,
	globalPresetID string,
) (ResolvedDeviceEQ, error) {
	ctx = defaultCtx(ctx)
	deviceID = strings.TrimSpace(deviceID)
	deviceName = strings.TrimSpace(deviceName)
	globalPresetID = strings.TrimSpace(globalPresetID)
	if globalPresetID == "" {
		globalPresetID = DefaultEQPresetID
	}

	var (
		binding *EQDeviceBinding
		err     error
	)
	if deviceID != "" {
		row := s.db.SQL().QueryRowContext(ctx, `
			SELECT device_id, device_name, preset_id, enabled, updated_at
			FROM eq_device_bindings
			WHERE device_id = ?
		`, deviceID)
		b, scanErr := scanEQDeviceBinding(row)
		if scanErr == nil {
			binding = &b
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return ResolvedDeviceEQ{}, fmt.Errorf("lookup eq_device_binding by id %q: %w", deviceID, scanErr)
		}
	}
	if binding == nil && deviceName != "" {
		row := s.db.SQL().QueryRowContext(ctx, `
			SELECT device_id, device_name, preset_id, enabled, updated_at
			FROM eq_device_bindings
			WHERE LOWER(device_name) = LOWER(?)
			ORDER BY updated_at DESC
			LIMIT 1
		`, deviceName)
		b, scanErr := scanEQDeviceBinding(row)
		if scanErr == nil {
			binding = &b
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return ResolvedDeviceEQ{}, fmt.Errorf("lookup eq_device_binding by name %q: %w", deviceName, scanErr)
		}
	}

	if binding != nil {
		preset, found, pErr := s.GetEQPreset(ctx, binding.PresetID)
		if pErr != nil {
			return ResolvedDeviceEQ{}, pErr
		}
		if found {
			effEnabled := globalEnabled
			if binding.Enabled != nil {
				effEnabled = *binding.Enabled
			}
			return ResolvedDeviceEQ{
				DeviceID:         deviceID,
				DeviceName:       deviceName,
				Bound:            true,
				Binding:          binding,
				Preset:           preset,
				EffectiveEnabled: effEnabled,
			}, nil
		}
	}

	preset, found, err := s.GetEQPreset(ctx, globalPresetID)
	if err != nil {
		return ResolvedDeviceEQ{}, err
	}
	if !found {
		preset, found, err = s.GetEQPreset(ctx, DefaultEQPresetID)
		if err != nil {
			return ResolvedDeviceEQ{}, err
		}
		if !found {
			preset = EQPreset{ID: DefaultEQPresetID, Name: "Flat", IsBuiltin: true}
		}
	}

	return ResolvedDeviceEQ{
		DeviceID:         deviceID,
		DeviceName:       deviceName,
		Bound:            false,
		Preset:           preset,
		EffectiveEnabled: globalEnabled,
	}, nil
}

// GetReplayGain returns cached loudness metadata for trackKey, if present.
func (s *AudioPrefsStore) GetReplayGain(ctx context.Context, trackKey string) (ReplayGainRecord, bool, error) {
	ctx = defaultCtx(ctx)
	trackKey = strings.TrimSpace(trackKey)
	if trackKey == "" {
		return ReplayGainRecord{}, false, nil
	}

	var (
		rec       ReplayGainRecord
		trackGain sql.NullFloat64
		trackPeak sql.NullFloat64
		albumGain sql.NullFloat64
		albumPeak sql.NullFloat64
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT track_key, track_gain_db, track_peak, album_gain_db, album_peak, source, updated_at
		FROM replaygain_cache
		WHERE track_key = ?
	`, trackKey).Scan(
		&rec.TrackKey, &trackGain, &trackPeak, &albumGain, &albumPeak, &rec.Source, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ReplayGainRecord{}, false, nil
	}
	if err != nil {
		return ReplayGainRecord{}, false, fmt.Errorf("get replaygain %q: %w", trackKey, err)
	}
	if trackGain.Valid {
		rec.TrackGainDB = floatPtr(trackGain.Float64)
	}
	if trackPeak.Valid {
		rec.TrackPeak = floatPtr(trackPeak.Float64)
	}
	if albumGain.Valid {
		rec.AlbumGainDB = floatPtr(albumGain.Float64)
	}
	if albumPeak.Valid {
		rec.AlbumPeak = floatPtr(albumPeak.Float64)
	}
	return rec, true, nil
}

// SaveReplayGain persists track/album loudness metadata in replaygain_cache.
func (s *AudioPrefsStore) SaveReplayGain(ctx context.Context, rec ReplayGainRecord) (ReplayGainRecord, error) {
	ctx = defaultCtx(ctx)
	rec.TrackKey = strings.TrimSpace(rec.TrackKey)
	if rec.TrackKey == "" {
		return ReplayGainRecord{}, errors.New("track_key must not be empty")
	}

	src := strings.ToLower(strings.TrimSpace(rec.Source))
	if src == "" {
		src = ReplayGainSourceTags
	}
	if src != ReplayGainSourceTags && src != ReplayGainSourceEBUR128 {
		return ReplayGainRecord{}, fmt.Errorf("invalid replaygain source %q (expected %q or %q)", rec.Source, ReplayGainSourceTags, ReplayGainSourceEBUR128)
	}
	rec.Source = src

	if err := validateOptionalGain("track_gain_db", rec.TrackGainDB); err != nil {
		return ReplayGainRecord{}, err
	}
	if err := validateOptionalGain("album_gain_db", rec.AlbumGainDB); err != nil {
		return ReplayGainRecord{}, err
	}
	if err := validateOptionalPeak("track_peak", rec.TrackPeak); err != nil {
		return ReplayGainRecord{}, err
	}
	if err := validateOptionalPeak("album_peak", rec.AlbumPeak); err != nil {
		return ReplayGainRecord{}, err
	}

	rec.UpdatedAt = s.now().UTC().Unix()
	if _, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO replaygain_cache (
			track_key, track_gain_db, track_peak, album_gain_db, album_peak, source, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_key) DO UPDATE SET
			track_gain_db = excluded.track_gain_db,
			track_peak    = excluded.track_peak,
			album_gain_db = excluded.album_gain_db,
			album_peak    = excluded.album_peak,
			source        = excluded.source,
			updated_at    = excluded.updated_at
	`,
		rec.TrackKey,
		nullFloat(rec.TrackGainDB),
		nullFloat(rec.TrackPeak),
		nullFloat(rec.AlbumGainDB),
		nullFloat(rec.AlbumPeak),
		rec.Source,
		rec.UpdatedAt,
	); err != nil {
		return ReplayGainRecord{}, fmt.Errorf("save replaygain %q: %w", rec.TrackKey, err)
	}
	return rec, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEQPreset(sc rowScanner) (EQPreset, error) {
	var (
		p         EQPreset
		isBuiltin int
	)
	if err := sc.Scan(
		&p.ID, &p.Name, &isBuiltin,
		&p.Bands[0], &p.Bands[1], &p.Bands[2], &p.Bands[3], &p.Bands[4],
		&p.Bands[5], &p.Bands[6], &p.Bands[7], &p.Bands[8], &p.Bands[9],
		&p.PreampDB, &p.UpdatedAt,
	); err != nil {
		return EQPreset{}, err
	}
	p.IsBuiltin = isBuiltin != 0
	return p, nil
}

func scanEQDeviceBinding(sc rowScanner) (EQDeviceBinding, error) {
	var (
		b          EQDeviceBinding
		enabledSQL sql.NullInt64
	)
	if err := sc.Scan(&b.DeviceID, &b.DeviceName, &b.PresetID, &enabledSQL, &b.UpdatedAt); err != nil {
		return EQDeviceBinding{}, err
	}
	if enabledSQL.Valid {
		v := enabledSQL.Int64 != 0
		b.Enabled = &v
	}
	return b, nil
}

func nullFloat(p *float64) sql.NullFloat64 {
	if p == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *p, Valid: true}
}

func validateOptionalGain(name string, p *float64) error {
	if p == nil {
		return nil
	}
	if math.IsNaN(*p) || math.IsInf(*p, 0) {
		return fmt.Errorf("%s must be a finite number", name)
	}
	return nil
}

func validateOptionalPeak(name string, p *float64) error {
	if p == nil {
		return nil
	}
	if math.IsNaN(*p) || math.IsInf(*p, 0) || *p <= 0.0 {
		return fmt.Errorf("%s must be a finite positive number", name)
	}
	return nil
}
