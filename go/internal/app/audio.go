package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type eqPresetSaveRequest struct {
	ID       string    `json:"id,omitempty"`
	Name     string    `json:"name"`
	Bands    []float64 `json:"bands"`
	PreampDB float64   `json:"preamp_db"`
}

type eqPresetIDRequest struct {
	ID string `json:"id"`
}

type eqDeviceBindingSetRequest struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name,omitempty"`
	PresetID   string `json:"preset_id"`
	Enabled    *bool  `json:"enabled,omitempty"`
}

type eqDeviceIDRequest struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name,omitempty"`
}

type replayGainKeyRequest struct {
	TrackKey      string `json:"track_key,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	PiecesRoot    string `json:"pieces_root,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	Title         string `json:"title,omitempty"`
}

func (r replayGainKeyRequest) resolvedKey() string {
	if k := strings.TrimSpace(r.TrackKey); k != "" {
		return k
	}
	k := library.CanonicalReplayGainKey(r.RecordingMBID, r.PiecesRoot, r.ArtistName, r.Title)
	if k == "track:|" {
		return ""
	}
	return k
}

type replayGainSaveRequest struct {
	TrackKey      string            `json:"track_key,omitempty"`
	RecordingMBID string            `json:"recording_mbid,omitempty"`
	PiecesRoot    string            `json:"pieces_root,omitempty"`
	ArtistName    string            `json:"artist_name,omitempty"`
	Title         string            `json:"title,omitempty"`
	TrackGainDB   *float64          `json:"track_gain_db,omitempty"`
	TrackPeak     *float64          `json:"track_peak,omitempty"`
	AlbumGainDB   *float64          `json:"album_gain_db,omitempty"`
	AlbumPeak     *float64          `json:"album_peak,omitempty"`
	Source        string            `json:"source,omitempty"`
	Tags          map[string]string `json:"tags,omitempty"`
}

type replayGainComputeRequest struct {
	TrackKey        string                    `json:"track_key,omitempty"`
	RecordingMBID   string                    `json:"recording_mbid,omitempty"`
	PiecesRoot      string                    `json:"pieces_root,omitempty"`
	ArtistName      string                    `json:"artist_name,omitempty"`
	Title           string                    `json:"title,omitempty"`
	Tags            map[string]string         `json:"tags,omitempty"`
	ReplayGain      *library.ReplayGainRecord `json:"replaygain,omitempty"`
	Mode            string                    `json:"mode,omitempty"`
	PreampDB        *float64                  `json:"preamp_db,omitempty"`
	PreventClipping *bool                     `json:"prevent_clipping,omitempty"`
}

type replayGainIndexRequest struct {
	Limit int `json:"limit,omitempty"`
}

func (r *Router) handleAudioEQPresetsList(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "audio.eq.presets.list"); err != nil {
		return EncodeError(err)
	}
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	presets, err := audioStore.ListEQPresets(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.presets.list: %w", err))
	}
	return EncodeOK(map[string]any{
		"presets":     presets,
		"frequencies": library.EQBandFrequencies,
	})
}

func (r *Router) handleAudioEQPresetsSave(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req eqPresetSaveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid audio.eq.presets.save request: %w", err))
	}

	var bands [10]float64
	for i := 0; i < len(bands) && i < len(req.Bands); i++ {
		bands[i] = req.Bands[i]
	}

	saved, err := audioStore.SaveEQPreset(ctx, library.EQPreset{
		ID:       req.ID,
		Name:     req.Name,
		Bands:    bands,
		PreampDB: req.PreampDB,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.presets.save: %w", err))
	}

	presets, err := audioStore.ListEQPresets(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.presets.save reload: %w", err))
	}
	_ = r.Emit("audio.eq.updated", map[string]any{"action": "preset_saved", "preset_id": saved.ID})
	return EncodeOK(map[string]any{
		"preset":  saved,
		"presets": presets,
	})
}

func (r *Router) handleAudioEQPresetsDelete(ctx context.Context, audioStore *library.AudioPrefsStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req eqPresetIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid audio.eq.presets.delete request: %w", err))
	}
	id := strings.TrimSpace(req.ID)
	if err := audioStore.DeleteEQPreset(ctx, id); err != nil {
		return EncodeError(fmt.Errorf("audio.eq.presets.delete: %w", err))
	}

	// If the deleted preset was globally active, fall back cleanly to "flat".
	if settingsStore != nil {
		cur := settingsStore.Get()
		if cur.Playback.EQActivePresetID == id {
			cur.Playback.EQActivePresetID = library.DefaultEQPresetID
			if updated, uErr := settingsStore.Update(cur); uErr == nil {
				_ = r.Emit("settings.updated", updated)
			}
		}
	}

	presets, err := audioStore.ListEQPresets(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.presets.delete reload: %w", err))
	}
	_ = r.Emit("audio.eq.updated", map[string]any{"action": "preset_deleted", "preset_id": id})
	return EncodeOK(map[string]any{
		"deleted": true,
		"id":      id,
		"presets": presets,
	})
}

func (r *Router) handleAudioEQDeviceBindingsList(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "audio.eq.deviceBindings.list"); err != nil {
		return EncodeError(err)
	}
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	bindings, err := audioStore.ListEQDeviceBindings(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.deviceBindings.list: %w", err))
	}
	return EncodeOK(map[string]any{
		"bindings": bindings,
	})
}

func (r *Router) handleAudioEQDeviceBindingsSet(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req eqDeviceBindingSetRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid audio.eq.deviceBindings.set request: %w", err))
	}
	saved, err := audioStore.SetEQDeviceBinding(ctx, library.EQDeviceBinding{
		DeviceID:   req.DeviceID,
		DeviceName: req.DeviceName,
		PresetID:   req.PresetID,
		Enabled:    req.Enabled,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.deviceBindings.set: %w", err))
	}
	bindings, err := audioStore.ListEQDeviceBindings(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.deviceBindings.set reload: %w", err))
	}
	_ = r.Emit("audio.eq.updated", map[string]any{"action": "binding_set", "device_id": saved.DeviceID, "preset_id": saved.PresetID})
	return EncodeOK(map[string]any{
		"binding":  saved,
		"bindings": bindings,
	})
}

func (r *Router) handleAudioEQDeviceBindingsRemove(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req eqDeviceIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid audio.eq.deviceBindings.remove request: %w", err))
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if err := audioStore.RemoveEQDeviceBinding(ctx, deviceID); err != nil {
		return EncodeError(fmt.Errorf("audio.eq.deviceBindings.remove: %w", err))
	}
	bindings, err := audioStore.ListEQDeviceBindings(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.deviceBindings.remove reload: %w", err))
	}
	_ = r.Emit("audio.eq.updated", map[string]any{"action": "binding_removed", "device_id": deviceID})
	return EncodeOK(map[string]any{
		"removed":   true,
		"device_id": deviceID,
		"bindings":  bindings,
	})
}

func (r *Router) handleAudioEQResolveForDevice(ctx context.Context, audioStore *library.AudioPrefsStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req eqDeviceIDRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid audio.eq.resolveForDevice request: %w", err))
		}
	}

	globalEnabled := false
	globalPresetID := library.DefaultEQPresetID
	if settingsStore != nil {
		cur := settingsStore.Get()
		globalEnabled = cur.Playback.EQEnabled
		globalPresetID = cur.Playback.EQActivePresetID
	}

	resolved, err := audioStore.ResolveEQForDevice(ctx, req.DeviceID, req.DeviceName, globalEnabled, globalPresetID)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.eq.resolveForDevice: %w", err))
	}
	return EncodeOK(resolved)
}

func (r *Router) handleAudioReplayGainGet(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req replayGainKeyRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid audio.replaygain.get request: %w", err))
		}
	}
	key := req.resolvedKey()
	if key == "" {
		return EncodeError(errors.New("audio.replaygain.get requires track_key, recording_mbid, pieces_root, or artist/title"))
	}

	rec, found, err := audioStore.GetReplayGain(ctx, key)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.replaygain.get: %w", err))
	}
	resp := map[string]any{
		"found":     found,
		"track_key": key,
	}
	if found {
		resp["replaygain"] = rec
	}
	return EncodeOK(resp)
}

func (r *Router) handleAudioReplayGainSave(ctx context.Context, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if audioStore == nil {
		return EncodeError(errors.New("audio prefs store is not initialized"))
	}
	var req replayGainSaveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid audio.replaygain.save request: %w", err))
	}

	key := replayGainKeyRequest{
		TrackKey:      req.TrackKey,
		RecordingMBID: req.RecordingMBID,
		PiecesRoot:    req.PiecesRoot,
		ArtistName:    req.ArtistName,
		Title:         req.Title,
	}.resolvedKey()
	if key == "" {
		return EncodeError(errors.New("audio.replaygain.save requires track_key, recording_mbid, pieces_root, or artist/title"))
	}

	rec := library.ReplayGainRecord{
		TrackKey:    key,
		TrackGainDB: req.TrackGainDB,
		TrackPeak:   req.TrackPeak,
		AlbumGainDB: req.AlbumGainDB,
		AlbumPeak:   req.AlbumPeak,
		Source:      req.Source,
	}
	if len(req.Tags) > 0 {
		if parsed, ok := library.ParseReplayGainTags(req.Tags); ok {
			if rec.TrackGainDB == nil {
				rec.TrackGainDB = parsed.TrackGainDB
			}
			if rec.TrackPeak == nil {
				rec.TrackPeak = parsed.TrackPeak
			}
			if rec.AlbumGainDB == nil {
				rec.AlbumGainDB = parsed.AlbumGainDB
			}
			if rec.AlbumPeak == nil {
				rec.AlbumPeak = parsed.AlbumPeak
			}
			if strings.TrimSpace(rec.Source) == "" {
				rec.Source = parsed.Source
			}
		}
	}

	saved, err := audioStore.SaveReplayGain(ctx, rec)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.replaygain.save: %w", err))
	}
	return EncodeOK(map[string]any{
		"replaygain": saved,
	})
}

func (r *Router) handleAudioReplayGainComputeEffective(ctx context.Context, audioStore *library.AudioPrefsStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	var req replayGainComputeRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid audio.replaygain.computeEffective request: %w", err))
		}
	}

	mode := library.ReplayGainModeTrack
	preampDB := 0.0
	preventClipping := true
	if settingsStore != nil {
		pb := settingsStore.Get().Playback
		mode = pb.ReplayGainMode
		preampDB = pb.ReplayGainPreampDB
		preventClipping = pb.ReplayGainPreventClipping
	}
	if strings.TrimSpace(req.Mode) != "" {
		mode = req.Mode
	}
	if req.PreampDB != nil {
		preampDB = *req.PreampDB
	}
	if req.PreventClipping != nil {
		preventClipping = *req.PreventClipping
	}

	key := replayGainKeyRequest{
		TrackKey:      req.TrackKey,
		RecordingMBID: req.RecordingMBID,
		PiecesRoot:    req.PiecesRoot,
		ArtistName:    req.ArtistName,
		Title:         req.Title,
	}.resolvedKey()

	var rec library.ReplayGainRecord
	rec.TrackKey = key

	if req.ReplayGain != nil {
		rec = *req.ReplayGain
		if strings.TrimSpace(rec.TrackKey) == "" {
			rec.TrackKey = key
		}
	} else if len(req.Tags) > 0 {
		if parsed, ok := library.ParseReplayGainTags(req.Tags); ok {
			parsed.TrackKey = key
			rec = parsed
			if audioStore != nil && key != "" {
				_, _ = audioStore.SaveReplayGain(ctx, parsed)
			}
		}
	} else if audioStore != nil && key != "" {
		if cached, found, err := audioStore.GetReplayGain(ctx, key); err == nil && found {
			rec = cached
		}
	}

	eff := library.ComputeEffectiveReplayGain(rec, mode, preampDB, preventClipping)
	return EncodeOK(eff)
}

func (r *Router) handleAudioReplayGainIndex(ctx context.Context, indexer *library.ReplayGainIndexer, reqJSON []byte) []byte {
	if indexer == nil {
		return EncodeError(errors.New("replaygain indexer is not initialized"))
	}
	var req replayGainIndexRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid audio.replaygain.index request: %w", err))
		}
	}
	report, err := indexer.IndexLocalFiles(ctx, req.Limit)
	if err != nil {
		return EncodeError(fmt.Errorf("audio.replaygain.index: %w", err))
	}
	if report.Tagged > 0 || report.Measured > 0 {
		_ = r.Emit("audio.replaygain.updated", report)
	}
	return EncodeOK(report)
}
