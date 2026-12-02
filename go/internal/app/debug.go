package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
)

type DebugSetEnabledRequest struct {
	Enabled bool  `json:"enabled"`
	Persist *bool `json:"persist,omitempty"`
}

type DebugLogsRequest struct {
	Level     string `json:"level,omitempty"`
	Component string `json:"component,omitempty"`
	Search    string `json:"search,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

type DebugLimitRequest struct {
	Limit int `json:"limit,omitempty"`
}

type DebugAppendClientLogRequest struct {
	Level     string `json:"level,omitempty"`
	Source    string `json:"source,omitempty"`
	Component string `json:"component,omitempty"`
	Message   string `json:"message"`
}

type DebugExportRequest struct {
	WriteFile bool `json:"write_file,omitempty"`
}

func envDebugEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("PEERPOLIS_DEBUG")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func (r *Router) handleDebugStatus(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "debug.status"); err != nil {
		return EncodeError(err)
	}
	if debugMgr == nil {
		return EncodeOK(debuglog.Status{})
	}
	return EncodeOK(debugMgr.Status())
}

func (r *Router) handleDebugSetEnabled(debugMgr *debuglog.Manager, store *config.SettingsStore, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeError(errors.New("debug manager is not initialized"))
	}
	var req DebugSetEnabledRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid debug.setEnabled request: %w", err))
	}
	if err := debugMgr.SetEnabled(req.Enabled); err != nil {
		return EncodeError(fmt.Errorf("debug.setEnabled: %w", err))
	}

	shouldPersist := true
	if req.Persist != nil {
		shouldPersist = *req.Persist
	}
	if shouldPersist && store != nil {
		cur := store.Get()
		if cur.Debug.Enabled != req.Enabled {
			cur.Debug.Enabled = req.Enabled
			if updated, err := store.Update(cur); err == nil {
				_ = r.Emit("settings.updated", updated)
			}
		}
	}

	r.logger.Info("debug mode toggled", "enabled", req.Enabled, "log_file", debugMgr.Status().LogFilePath)
	return EncodeOK(debugMgr.Status())
}

func (r *Router) handleDebugLogs(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeOK(map[string]any{"entries": []debuglog.LogEntry{}, "status": debuglog.Status{}})
	}
	var req DebugLogsRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid debug.logs request: %w", err))
		}
	}
	entries := debugMgr.Logs(debuglog.LogFilter{
		Level:     req.Level,
		Component: req.Component,
		Search:    req.Search,
		Limit:     req.Limit,
	})
	return EncodeOK(map[string]any{
		"entries": entries,
		"status":  debugMgr.Status(),
	})
}

func (r *Router) handleDebugTraces(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeOK(map[string]any{"traces": []debuglog.ResolverTrace{}, "status": debuglog.Status{}})
	}
	var req DebugLimitRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid debug.traces request: %w", err))
		}
	}
	return EncodeOK(map[string]any{
		"traces": debugMgr.Traces(req.Limit),
		"status": debugMgr.Status(),
	})
}

func (r *Router) handleDebugCommands(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeOK(map[string]any{"commands": []debuglog.CommandTrace{}, "status": debuglog.Status{}})
	}
	var req DebugLimitRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid debug.commands request: %w", err))
		}
	}
	return EncodeOK(map[string]any{
		"commands": debugMgr.Commands(req.Limit),
		"status":   debugMgr.Status(),
	})
}

func (r *Router) handleDebugClear(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "debug.clear"); err != nil {
		return EncodeError(err)
	}
	if debugMgr == nil {
		return EncodeOK(debuglog.Status{})
	}
	debugMgr.Clear()
	return EncodeOK(debugMgr.Status())
}

func (r *Router) handleDebugAppendClientLog(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeOK(map[string]any{"accepted": false})
	}
	var req DebugAppendClientLogRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid debug.appendClientLog request: %w", err))
	}
	entry := debugMgr.AppendClientLog(req.Level, req.Source, req.Component, req.Message)
	return EncodeOK(map[string]any{
		"accepted": entry.Seq > 0,
		"seq":      entry.Seq,
	})
}

func (r *Router) handleDebugExport(debugMgr *debuglog.Manager, reqJSON []byte) []byte {
	if debugMgr == nil {
		return EncodeError(errors.New("debug manager is not initialized"))
	}
	var req DebugExportRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid debug.export request: %w", err))
		}
	}
	res, err := debugMgr.Export(req.WriteFile)
	if err != nil {
		return EncodeError(fmt.Errorf("debug.export: %w", err))
	}
	return EncodeOK(res)
}
