package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// StoragePathInfoDTO is the JSON projection of one daemon storage path.
type StoragePathInfoDTO struct {
	Kind             string `json:"kind"`
	Path             string `json:"path"`
	DefaultPath      string `json:"default_path"`
	Exists           bool   `json:"exists"`
	Writable         bool   `json:"writable"`
	FreeBytes        uint64 `json:"free_bytes"`
	TotalBytes       uint64 `json:"total_bytes"`
	UsedBytes        uint64 `json:"used_bytes"`
	TrackedBytes     uint64 `json:"tracked_bytes"`
	Error            string `json:"error,omitempty"`
	Managed          bool   `json:"managed"`
	ForeignStoreUUID string `json:"foreign_store_uuid,omitempty"`
}

// StorageConfigDTO is the JSON projection of GetStorageConfig plus client guards.
type StorageConfigDTO struct {
	Data                  StoragePathInfoDTO `json:"data"`
	Pool                  StoragePathInfoDTO `json:"pool"`
	Cache                 StoragePathInfoDTO `json:"cache"`
	Manifests             StoragePathInfoDTO `json:"manifests"`
	ConfigPath            string             `json:"config_path"`
	ActivePoolDir         string             `json:"active_pool_dir"`
	ActiveCacheDir        string             `json:"active_cache_dir"`
	ConfiguredPoolDir     string             `json:"configured_pool_dir"`
	ConfiguredCacheDir    string             `json:"configured_cache_dir"`
	RestartRequired       bool               `json:"restart_required"`
	DataDirReadOnly       bool               `json:"data_dir_read_only"`
	Warnings              []string           `json:"warnings"`
	DetachedLeaseBytes    uint64             `json:"detached_lease_bytes"`
	StoreUUID             string             `json:"store_uuid"`
	MutationAllowed       bool               `json:"mutation_allowed"`
	MutationBlockedReason string             `json:"mutation_blocked_reason,omitempty"`
	LocalDaemon           bool               `json:"local_daemon"`
}

type StoragePathRequest struct {
	PoolDir         string `json:"pool_dir,omitempty"`
	CacheDir        string `json:"cache_dir,omitempty"`
	ResetPoolDir    bool   `json:"reset_pool_dir,omitempty"`
	ResetCacheDir   bool   `json:"reset_cache_dir,omitempty"`
	CreateIfMissing bool   `json:"create_if_missing,omitempty"`
}

type StorageResetRequest struct {
	Targets []string `json:"targets"`
}

func toStoragePathDTO(p *pbv1.StoragePathInfo) StoragePathInfoDTO {
	if p == nil {
		return StoragePathInfoDTO{}
	}
	return StoragePathInfoDTO{
		Kind: daemon.FormatStoragePathKind(p.GetKind()), Path: p.GetPath(),
		DefaultPath: p.GetDefaultPath(), Exists: p.GetExists(), Writable: p.GetWritable(),
		FreeBytes: p.GetFreeBytes(), TotalBytes: p.GetTotalBytes(), UsedBytes: p.GetUsedBytes(),
		TrackedBytes: p.GetTrackedBytes(), Error: p.GetError(), Managed: p.GetManaged(),
		ForeignStoreUUID: p.GetForeignStoreUuid(),
	}
}

func toStorageConfigDTO(client *daemon.Client, cfg *pbv1.GetStorageConfigResponse) StorageConfigDTO {
	local := client == nil || client.LocalDaemon()
	dto := StorageConfigDTO{
		Data: toStoragePathDTO(cfg.GetData()), Pool: toStoragePathDTO(cfg.GetPool()),
		Cache: toStoragePathDTO(cfg.GetCache()), Manifests: toStoragePathDTO(cfg.GetManifests()),
		ConfigPath: cfg.GetConfigPath(), ActivePoolDir: cfg.GetActivePoolDir(),
		ActiveCacheDir: cfg.GetActiveCacheDir(), ConfiguredPoolDir: cfg.GetConfiguredPoolDir(),
		ConfiguredCacheDir: cfg.GetConfiguredCacheDir(), RestartRequired: cfg.GetRestartRequired(),
		DataDirReadOnly: cfg.GetDataDirReadOnly(), Warnings: cfg.GetWarnings(),
		DetachedLeaseBytes: cfg.GetDetachedLeaseBytes(), StoreUUID: cfg.GetStoreUuid(),
		MutationAllowed: local, LocalDaemon: local,
	}
	if !local {
		dto.MutationBlockedReason = "remote_daemon"
	}
	if dto.Warnings == nil {
		dto.Warnings = []string{}
	}
	return dto
}

func (r *Router) handleStorageGet(ctx context.Context, client *daemon.Client) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	cfg, err := client.GetStorageConfig(ctx)
	if err != nil {
		return EncodeErrorCode(storageErrorCode(err), err)
	}
	return EncodeOK(toStorageConfigDTO(client, cfg))
}

func (r *Router) handleStorageValidate(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	req, code, err := storageRequestFromJSON(reqJSON, true)
	if err != nil {
		return EncodeErrorCode(code, err)
	}
	resp, serr := client.SetStorageConfig(ctx, req)
	if serr != nil {
		return EncodeErrorCode(storageErrorCode(serr), serr)
	}
	return EncodeOK(map[string]any{
		"config":                  toStorageConfigDTO(client, resp.GetConfig()),
		"persisted":               false,
		"warnings":                resp.GetWarnings(),
		"mutation_allowed":        client.LocalDaemon(),
		"mutation_blocked_reason": remoteReason(client),
	})
}

func (r *Router) handleStorageSet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	if !client.LocalDaemon() {
		return EncodeErrorCode("storage_remote_daemon", errors.New("storage paths belong to the connected daemon"))
	}
	req, code, err := storageRequestFromJSON(reqJSON, false)
	if err != nil {
		return EncodeErrorCode(code, err)
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	resp, serr := client.SetStorageConfig(callCtx, req)
	cancel()
	if serr != nil {
		return EncodeErrorCode(storageErrorCode(serr), serr)
	}
	_ = r.Emit("storage.updated", map[string]any{
		"persisted": resp.GetPersisted(), "restart_required": resp.GetConfig().GetRestartRequired(),
	})
	return EncodeOK(map[string]any{
		"config":    toStorageConfigDTO(client, resp.GetConfig()),
		"persisted": resp.GetPersisted(),
		"warnings":  resp.GetWarnings(),
	})
}

func (r *Router) handleStorageReset(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	if !client.LocalDaemon() {
		return EncodeErrorCode("storage_remote_daemon", errors.New("storage paths belong to the connected daemon"))
	}
	var req StorageResetRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || len(req.Targets) == 0 {
		return EncodeErrorCode("invalid_argument", errors.New("targets must contain pool and/or cache"))
	}
	out := &pbv1.SetStorageConfigRequest{}
	for _, target := range req.Targets {
		switch strings.ToLower(strings.TrimSpace(target)) {
		case "pool":
			out.ResetPoolDir = true
		case "cache":
			out.ResetCacheDir = true
		default:
			return EncodeErrorCode("invalid_argument", errors.New("unknown storage target"))
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	resp, serr := client.SetStorageConfig(callCtx, out)
	cancel()
	if serr != nil {
		return EncodeErrorCode(storageErrorCode(serr), serr)
	}
	_ = r.Emit("storage.updated", map[string]any{
		"persisted": resp.GetPersisted(), "restart_required": resp.GetConfig().GetRestartRequired(),
	})
	return EncodeOK(map[string]any{
		"config":    toStorageConfigDTO(client, resp.GetConfig()),
		"persisted": resp.GetPersisted(),
		"warnings":  resp.GetWarnings(),
	})
}

func storageRequestFromJSON(reqJSON []byte, validateOnly bool) (*pbv1.SetStorageConfigRequest, string, error) {
	var req StoragePathRequest
	if len(bytesTrim(reqJSON)) > 0 {
		if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
			return nil, "invalid_argument", err
		}
	}
	if req.ResetPoolDir && strings.TrimSpace(req.PoolDir) != "" {
		return nil, "invalid_argument", errors.New("pool_dir and reset_pool_dir are mutually exclusive")
	}
	if req.ResetCacheDir && strings.TrimSpace(req.CacheDir) != "" {
		return nil, "invalid_argument", errors.New("cache_dir and reset_cache_dir are mutually exclusive")
	}
	return &pbv1.SetStorageConfigRequest{
		PoolDir: strings.TrimSpace(req.PoolDir), CacheDir: strings.TrimSpace(req.CacheDir),
		ResetPoolDir: req.ResetPoolDir, ResetCacheDir: req.ResetCacheDir,
		CreateIfMissing: req.CreateIfMissing, ValidateOnly: validateOnly,
	}, "", nil
}

func remoteReason(client *daemon.Client) string {
	if client != nil && !client.LocalDaemon() {
		return "remote_daemon"
	}
	return ""
}

func storageErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if _, ok := daemon.IsFeatureUnsupported(err); ok {
		return "unsupported_daemon"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "different peerpolis store"), strings.Contains(msg, "foreign"):
		return "storage_foreign_root"
	case strings.Contains(msg, "is not empty"):
		return "storage_path_not_empty"
	case strings.Contains(msg, "overlaps"):
		return "storage_path_overlap"
	case strings.Contains(msg, "does not exist"):
		return "storage_path_missing"
	case status.Code(err) == codes.InvalidArgument:
		return "invalid_argument"
	case status.Code(err) == codes.NotFound:
		return "not_found"
	case status.Code(err) == codes.Unimplemented:
		return "unsupported_daemon"
	default:
		return "internal"
	}
}
