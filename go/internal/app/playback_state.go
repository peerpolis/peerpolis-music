package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 56: playback session commands.
//
// These handlers are deliberately client-local. They receive only the SQLite-backed
// session store (and the JSON settings store for the "remember" flag); they never
// touch the daemon client, the metadata aggregator, a resolver, the network, or the
// event emitter. A restore therefore cannot open a stream, record history, scrobble
// or contact a peer.

type playbackStateGetResponse struct {
	Present       bool                     `json:"present"`
	Enabled       bool                     `json:"enabled"`
	Reason        string                   `json:"reason"`
	SchemaVersion int                      `json:"schema_version"`
	LastError     string                   `json:"last_error,omitempty"`
	State         *library.PlaybackSession `json:"state"`
}

type playbackStateSaveRequest struct {
	State          *library.PlaybackSession `json:"state"`
	TracksIncluded *bool                    `json:"tracks_included"`
}

type playbackStateSaveResponse struct {
	Saved          bool               `json:"saved"`
	Reason         string             `json:"reason,omitempty"`
	SchemaVersion  int                `json:"schema_version"`
	TracksIncluded bool               `json:"tracks_included"`
	ContextCount   int                `json:"context_count"`
	ManualCount    int                `json:"manual_count"`
	Dropped        playbackStateDrops `json:"dropped"`
}

type playbackStateDrops struct {
	Context int `json:"context"`
	Manual  int `json:"manual"`
}

type playbackStateClearResponse struct {
	Cleared int64 `json:"cleared"`
}

func playbackSessionEnabled(settingsStore *config.SettingsStore) bool {
	if settingsStore == nil {
		return true
	}
	return settingsStore.Get().PlaybackSession.RememberSession
}

// encodePlaybackStateError preserves the store's stable validation codes.
func encodePlaybackStateError(err error) []byte {
	if code := library.PlaybackStateErrorCode(err); code != "" {
		return EncodeErrorCode(code, err)
	}
	return EncodeError(err)
}

func (r *Router) handlePlaybackStateGet(ctx context.Context, store *library.PlaybackStateStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "playback.state.get"); err != nil {
		return EncodeError(err)
	}
	response := playbackStateGetResponse{Enabled: playbackSessionEnabled(settingsStore)}
	if store == nil {
		response.Reason = "none"
		return EncodeOK(response)
	}
	session, present, reason, err := store.Get(ctx)
	if err != nil {
		return encodePlaybackStateError(err)
	}
	response.SchemaVersion = library.PlaybackStateSchemaVersion
	response.LastError = store.LastError()
	if !response.Enabled {
		response.Present = false
		response.Reason = "disabled"
		return EncodeOK(response)
	}
	response.Present = present
	response.Reason = reason
	if present {
		copied := session
		response.State = &copied
	}
	return EncodeOK(response)
}

func (r *Router) handlePlaybackStateSave(ctx context.Context, store *library.PlaybackStateStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("playback state store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("playback.state.save requires a JSON body"))
	}
	var req playbackStateSaveRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return EncodeErrorCode(library.PlaybackStateCodeInvalidRequest,
			fmt.Errorf("invalid playback.state.save request: %w", err))
	}
	if req.State == nil {
		return EncodeErrorCode(library.PlaybackStateCodeInvalidRequest,
			errors.New("invalid playback.state.save request: state is required"))
	}
	if req.TracksIncluded == nil {
		return EncodeErrorCode(library.PlaybackStateCodeInvalidRequest,
			errors.New("invalid playback.state.save request: tracks_included is required"))
	}
	if !playbackSessionEnabled(settingsStore) {
		return EncodeOK(playbackStateSaveResponse{
			Saved:         false,
			Reason:        "disabled",
			SchemaVersion: library.PlaybackStateSchemaVersion,
		})
	}
	result, err := store.Save(ctx, *req.State, *req.TracksIncluded)
	if err != nil {
		return encodePlaybackStateError(err)
	}
	return EncodeOK(playbackStateSaveResponse{
		Saved:          result.Saved,
		SchemaVersion:  result.SchemaVersion,
		TracksIncluded: result.TracksIncluded,
		ContextCount:   result.ContextCount,
		ManualCount:    result.ManualCount,
		Dropped: playbackStateDrops{
			Context: result.DroppedContext,
			Manual:  result.DroppedManual,
		},
	})
}

func (r *Router) handlePlaybackStateClear(ctx context.Context, store *library.PlaybackStateStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("playback state store is not initialized"))
	}
	if err := validateOptionalObject(reqJSON, "playback.state.clear"); err != nil {
		return EncodeError(err)
	}
	cleared, err := store.Clear(ctx)
	if err != nil {
		return encodePlaybackStateError(err)
	}
	return EncodeOK(playbackStateClearResponse{Cleared: cleared})
}
