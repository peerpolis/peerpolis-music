package app

import (
	"encoding/json"
	"errors"
	"math"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI M84: persist the last-session volume and the pause-when-muted preference.
// The values live in the same settings file the rest of playback uses.

type playbackVolumeRequest struct {
	Volume      *float64 `json:"volume"`
	PauseOnMute *bool    `json:"pause_on_mute"`
}

func (r *Router) handlePlaybackVolumeGet(store *config.SettingsStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "playback.volume.get"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	pb := store.Get().Playback
	return EncodeOK(map[string]any{
		"volume":        clampVolume(pb.Volume),
		"pause_on_mute": pb.PauseOnMute,
	})
}

func (r *Router) handlePlaybackVolumeSet(store *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req playbackVolumeRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	if req.Volume == nil && req.PauseOnMute == nil {
		return EncodeErrorCode("invalid_argument", errors.New("volume or pause_on_mute is required"))
	}
	cur := store.Get()
	if req.Volume != nil {
		cur.Playback.Volume = clampVolume(*req.Volume)
	}
	if req.PauseOnMute != nil {
		cur.Playback.PauseOnMute = *req.PauseOnMute
	}
	updated, err := store.Update(cur)
	if err != nil {
		return EncodeError(err)
	}
	_ = r.Emit("settings.updated", updated)
	return EncodeOK(map[string]any{
		"volume":        clampVolume(updated.Playback.Volume),
		"pause_on_mute": updated.Playback.PauseOnMute,
	})
}

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
