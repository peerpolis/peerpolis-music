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

// UI Milestone 30: recent-search commands.
//
// These handlers are deliberately client-local. They receive only the SQLite-backed
// history store (and the JSON settings store for the "remember" flag); they never
// touch the daemon client, the metadata aggregator, a resolver, the network, or the
// event emitter, so a query can never leak out of the device through these commands.

type searchHistoryListRequest struct {
	Limit int `json:"limit,omitempty"`
}

type searchHistoryListResponse struct {
	Entries    []library.SearchHistoryEntry `json:"entries"`
	Count      int                          `json:"count"`
	Cap        int                          `json:"cap"`
	Enabled    bool                         `json:"enabled"`
	Generation uint64                       `json:"generation"`
}

type searchHistoryRecordRequest struct {
	Query      string `json:"query"`
	Generation uint64 `json:"generation,omitempty"`
}

type searchHistoryRecordResponse struct {
	Recorded   bool                        `json:"recorded"`
	Reason     string                      `json:"reason,omitempty"`
	Entry      *library.SearchHistoryEntry `json:"entry,omitempty"`
	Generation uint64                      `json:"generation"`
}

type searchHistoryRemoveRequest struct {
	Query string `json:"query"`
}

type searchHistoryRemoveResponse struct {
	Removed    bool   `json:"removed"`
	Generation uint64 `json:"generation"`
}

type searchHistoryClearResponse struct {
	Cleared    int64  `json:"cleared"`
	Generation uint64 `json:"generation"`
}

type searchHistorySetEnabledRequest struct {
	Enabled *bool `json:"enabled"`
}

type searchHistorySetEnabledResponse struct {
	Enabled    bool   `json:"enabled"`
	Cleared    int64  `json:"cleared"`
	Generation uint64 `json:"generation"`
}

func searchHistoryEnabled(settingsStore *config.SettingsStore) bool {
	if settingsStore == nil {
		return true
	}
	return settingsStore.Get().Search.RememberHistory
}

func (r *Router) handleSearchHistoryList(ctx context.Context, store *library.SearchHistoryStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("search history store is not initialized"))
	}
	var req searchHistoryListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid search.history.list request: %w", err))
		}
	}
	entries, err := store.List(ctx, req.Limit)
	if err != nil {
		return EncodeError(fmt.Errorf("search.history.list: %w", err))
	}
	return EncodeOK(searchHistoryListResponse{
		Entries:    entries,
		Count:      len(entries),
		Cap:        library.SearchHistoryCap,
		Enabled:    searchHistoryEnabled(settingsStore),
		Generation: store.Generation(),
	})
}

func (r *Router) handleSearchHistoryRecord(ctx context.Context, store *library.SearchHistoryStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("search history store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("search.history.record requires a JSON body"))
	}
	var req searchHistoryRecordRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return EncodeError(fmt.Errorf("invalid search.history.record request: %w", err))
	}
	if !searchHistoryEnabled(settingsStore) {
		return EncodeOK(searchHistoryRecordResponse{
			Recorded:   false,
			Reason:     "disabled",
			Generation: store.Generation(),
		})
	}
	result, err := store.Record(ctx, req.Query, req.Generation)
	if err != nil {
		return EncodeError(fmt.Errorf("search.history.record: %w", err))
	}
	resp := searchHistoryRecordResponse{
		Recorded:   result.Recorded,
		Reason:     result.Reason,
		Generation: result.Generation,
	}
	if result.Recorded {
		entry := result.Entry
		resp.Entry = &entry
	}
	return EncodeOK(resp)
}

func (r *Router) handleSearchHistoryRemove(ctx context.Context, store *library.SearchHistoryStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("search history store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("search.history.remove requires a JSON body"))
	}
	var req searchHistoryRemoveRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return EncodeError(fmt.Errorf("invalid search.history.remove request: %w", err))
	}
	removed, err := store.Remove(ctx, req.Query)
	if err != nil {
		return EncodeError(fmt.Errorf("search.history.remove: %w", err))
	}
	return EncodeOK(searchHistoryRemoveResponse{Removed: removed, Generation: store.Generation()})
}

func (r *Router) handleSearchHistoryClear(ctx context.Context, store *library.SearchHistoryStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("search history store is not initialized"))
	}
	if err := validateOptionalObject(reqJSON, "search.history.clear"); err != nil {
		return EncodeError(err)
	}
	cleared, err := store.Clear(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("search.history.clear: %w", err))
	}
	return EncodeOK(searchHistoryClearResponse{Cleared: cleared, Generation: store.Generation()})
}

func (r *Router) handleSearchHistorySetEnabled(ctx context.Context, store *library.SearchHistoryStore, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("search history store is not initialized"))
	}
	if settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("search.history.setEnabled requires a JSON body"))
	}
	var req searchHistorySetEnabledRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return EncodeError(fmt.Errorf("invalid search.history.setEnabled request: %w", err))
	}
	if req.Enabled == nil {
		return EncodeError(errors.New("invalid search.history.setEnabled request: enabled is required"))
	}
	enabled := *req.Enabled
	updated, err := settingsStore.Mutate(func(s *config.Settings) error {
		s.Search.RememberHistory = enabled
		return nil
	})
	if err != nil {
		return EncodeError(fmt.Errorf("search.history.setEnabled: persist setting: %w", err))
	}
	var cleared int64
	if !updated.Search.RememberHistory {
		cleared, err = store.Clear(ctx)
		if err != nil {
			return EncodeError(fmt.Errorf("search.history.setEnabled: %w", err))
		}
	}
	return EncodeOK(searchHistorySetEnabledResponse{
		Enabled:    updated.Search.RememberHistory,
		Cleared:    cleared,
		Generation: store.Generation(),
	})
}
