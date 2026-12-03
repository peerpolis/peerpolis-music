package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GlobalShareDTO is the stable JSON projection of a global shared folder.
type GlobalShareDTO struct {
	GlobalShareID        string `json:"global_share_id"`
	LocalPath            string `json:"local_path"`
	Title                string `json:"title"`
	RequestProactiveSeed bool   `json:"request_proactive_seed"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
	LastIndexedAt        int64  `json:"last_indexed_at"`
	ActiveGroupCount     uint32 `json:"active_group_count"`
	PendingGroupCount    uint32 `json:"pending_group_count"`
	ErrorGroupCount      uint32 `json:"error_group_count"`
	ExcludedGroupCount   uint32 `json:"excluded_group_count"`
}

// GlobalShareGroupStateDTO is the stable JSON projection of one per-group state.
type GlobalShareGroupStateDTO struct {
	GlobalShareID       string `json:"global_share_id"`
	GroupID             string `json:"group_id"`
	GroupName           string `json:"group_name"`
	Tier                string `json:"tier"`
	Enabled             bool   `json:"enabled"`
	Overridden          bool   `json:"overridden"`
	ExclusionReason     string `json:"exclusion_reason"`
	State               string `json:"state"`
	EffectiveVisibility string `json:"effective_visibility"`
	ManifestID          string `json:"manifest_id,omitempty"`
	DerivedMountID      string `json:"derived_mount_id,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	MaterializedAt      int64  `json:"materialized_at,omitempty"`
	UpdatedAt           int64  `json:"updated_at,omitempty"`
	Warning             string `json:"warning,omitempty"`
}

type GlobalSharesListRequest struct {
	GroupID       string `json:"group_id,omitempty"`
	GlobalShareID string `json:"global_share_id,omitempty"`
}

type GlobalSharePreviewRequest struct {
	LocalPath            string `json:"local_path"`
	Title                string `json:"title,omitempty"`
	RequestProactiveSeed bool   `json:"request_proactive_seed,omitempty"`
}

type GlobalShareAddRequest struct {
	LocalPath            string `json:"local_path"`
	Title                string `json:"title,omitempty"`
	RequestProactiveSeed bool   `json:"request_proactive_seed,omitempty"`
	SkipMaterialization  *bool  `json:"skip_materialization,omitempty"`
}

type GlobalShareRemoveRequest struct {
	GlobalShareID string `json:"global_share_id"`
	KeepManifests bool   `json:"keep_manifests,omitempty"`
}

type GlobalShareOverrideRequest struct {
	GlobalShareID string `json:"global_share_id"`
	GroupID       string `json:"group_id"`
	Action        string `json:"action"`
}

func toGlobalShareDTO(s *pbv1.GlobalShareMountInfo) GlobalShareDTO {
	if s == nil {
		return GlobalShareDTO{}
	}
	return GlobalShareDTO{
		GlobalShareID: s.GetGlobalShareId(), LocalPath: s.GetLocalPath(), Title: s.GetTitle(),
		RequestProactiveSeed: s.GetRequestProactiveSeed(), CreatedAt: s.GetCreatedAt(),
		UpdatedAt: s.GetUpdatedAt(), LastIndexedAt: s.GetLastIndexedAt(),
		ActiveGroupCount: s.GetActiveGroupCount(), PendingGroupCount: s.GetPendingGroupCount(),
		ErrorGroupCount: s.GetErrorGroupCount(), ExcludedGroupCount: s.GetExcludedGroupCount(),
	}
}

func toGlobalShareGroupDTO(g *pbv1.GlobalShareGroupState) GlobalShareGroupStateDTO {
	if g == nil {
		return GlobalShareGroupStateDTO{}
	}
	return GlobalShareGroupStateDTO{
		GlobalShareID: g.GetGlobalShareId(), GroupID: g.GetGroupId(), GroupName: g.GetGroupName(),
		Tier: daemon.FormatGroupTier(g.GetTier()), Enabled: g.GetEnabled(), Overridden: g.GetOverridden(),
		ExclusionReason:     daemon.FormatGlobalShareExclusionReason(g.GetExclusionReason()),
		State:               daemon.FormatGlobalShareState(g.GetState()),
		EffectiveVisibility: daemon.FormatSwarmVisibility(g.GetEffectiveVisibility()),
		ManifestID:          g.GetManifestId(), DerivedMountID: g.GetDerivedMountId(),
		LastError: g.GetLastError(), MaterializedAt: g.GetMaterializedAt(), UpdatedAt: g.GetUpdatedAt(),
		Warning: g.GetWarning(),
	}
}

func globalShareGroupDTOs(groups []*pbv1.GlobalShareGroupState) []GlobalShareGroupStateDTO {
	out := make([]GlobalShareGroupStateDTO, 0, len(groups))
	for _, g := range groups {
		out = append(out, toGlobalShareGroupDTO(g))
	}
	return out
}

func globalShareDTOs(shares []*pbv1.GlobalShareMountInfo) []GlobalShareDTO {
	out := make([]GlobalShareDTO, 0, len(shares))
	for _, s := range shares {
		out = append(out, toGlobalShareDTO(s))
	}
	return out
}

func (r *Router) handleGlobalSharesList(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req GlobalSharesListRequest
	if len(bytesTrim(reqJSON)) > 0 {
		if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
	}
	resp, err := client.ListGlobalShareMounts(ctx, &pbv1.ListGlobalShareMountsRequest{
		GlobalShareId: req.GlobalShareID, GroupId: req.GroupID,
	})
	if err != nil {
		return EncodeErrorCode(globalShareErrorCode(err), err)
	}
	return EncodeOK(map[string]any{
		"shares":             globalShareDTOs(resp.GetShares()),
		"groups":             globalShareGroupDTOs(resp.GetGroups()),
		"fetched_at_unix_ms": time.Now().UTC().UnixMilli(),
		"supported":          true,
		"message":            "",
	})
}

func (r *Router) handleGlobalSharesPreview(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req GlobalSharePreviewRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.LocalPath) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("local_path is required"))
	}
	resp, err := client.AddGlobalShareMount(ctx, &pbv1.AddGlobalShareMountRequest{
		LocalPath: strings.TrimSpace(req.LocalPath), Title: strings.TrimSpace(req.Title),
		RequestProactiveSeed: req.RequestProactiveSeed, PreviewOnly: true,
	})
	if err != nil {
		return EncodeErrorCode(globalShareErrorCode(err), err)
	}
	return EncodeOK(map[string]any{
		"preview":   true,
		"persisted": resp.GetPersisted(),
		"share":     toGlobalShareDTO(resp.GetShare()),
		"groups":    globalShareGroupDTOs(resp.GetGroups()),
		"warnings":  resp.GetWarnings(),
	})
}

func (r *Router) handleGlobalSharesAdd(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	if !client.LocalDaemon() {
		return EncodeErrorCode("storage_remote_daemon", errors.New("shared folders are paths on the daemon host; add them from a client running on that host"))
	}
	var req GlobalShareAddRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.LocalPath) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("local_path is required"))
	}
	skip := false
	if req.SkipMaterialization != nil {
		skip = *req.SkipMaterialization
	}
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	resp, err := client.AddGlobalShareMount(callCtx, &pbv1.AddGlobalShareMountRequest{
		LocalPath: strings.TrimSpace(req.LocalPath), Title: strings.TrimSpace(req.Title),
		RequestProactiveSeed: req.RequestProactiveSeed, SkipMaterialization: skip,
	})
	cancel()
	timedOut := false
	if err != nil {
		if status.Code(err) != codes.DeadlineExceeded {
			return EncodeErrorCode(globalShareErrorCode(err), err)
		}
		// The daemon persists before reconciling; recover real states with a fresh context.
		timedOut = true
		recoverCtx, recoverCancel := context.WithTimeout(context.Background(), 5*time.Second)
		listed, lerr := client.ListGlobalShareMounts(recoverCtx, &pbv1.ListGlobalShareMountsRequest{})
		recoverCancel()
		resp = &pbv1.AddGlobalShareMountResponse{Persisted: true}
		if lerr == nil {
			if share := findGlobalShareByPath(listed.GetShares(), req.LocalPath); share != nil {
				resp.Share = share
				for _, g := range listed.GetGroups() {
					if g.GetGlobalShareId() == share.GetGlobalShareId() {
						resp.Groups = append(resp.Groups, g)
					}
				}
			}
		}
	}
	_ = r.Emit("globalShares.updated", map[string]any{
		"action": "add", "global_share_id": resp.GetShare().GetGlobalShareId(),
	})
	return EncodeOK(map[string]any{
		"persisted": resp.GetPersisted(),
		"timed_out": timedOut,
		"share":     toGlobalShareDTO(resp.GetShare()),
		"groups":    globalShareGroupDTOs(resp.GetGroups()),
		"warnings":  resp.GetWarnings(),
	})
}

func (r *Router) handleGlobalSharesRemove(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req GlobalShareRemoveRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.GlobalShareID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("global_share_id is required"))
	}
	resp, err := client.RemoveGlobalShareMount(ctx, &pbv1.RemoveGlobalShareMountRequest{
		GlobalShareId: req.GlobalShareID, KeepManifests: req.KeepManifests,
	})
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "revoke") || strings.Contains(msg, "manifest") {
			return EncodeErrorCode("remove_aborted", err)
		}
		return EncodeErrorCode(globalShareErrorCode(err), err)
	}
	_ = r.Emit("globalShares.updated", map[string]any{
		"action": "remove", "global_share_id": req.GlobalShareID,
	})
	return EncodeOK(map[string]any{
		"removed_share":       toGlobalShareDTO(resp.GetRemovedShare()),
		"groups":              globalShareGroupDTOs(resp.GetGroups()),
		"revoked_group_count": resp.GetRevokedGroupCount(),
	})
}

func (r *Router) handleGlobalSharesSetOverride(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req GlobalShareOverrideRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	req.GlobalShareID = strings.TrimSpace(req.GlobalShareID)
	req.GroupID = strings.TrimSpace(req.GroupID)
	if req.GlobalShareID == "" || req.GroupID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("global_share_id and group_id are required"))
	}
	var action pbv1.GroupShareOverrideAction
	switch strings.ToUpper(strings.TrimSpace(req.Action)) {
	case "ENABLE":
		action = pbv1.GroupShareOverrideAction_GROUP_SHARE_OVERRIDE_ACTION_ENABLE
	case "DISABLE":
		action = pbv1.GroupShareOverrideAction_GROUP_SHARE_OVERRIDE_ACTION_DISABLE
	case "CLEAR":
		action = pbv1.GroupShareOverrideAction_GROUP_SHARE_OVERRIDE_ACTION_CLEAR
	default:
		return EncodeErrorCode("invalid_argument", errors.New("action must be ENABLE, DISABLE or CLEAR"))
	}
	if action != pbv1.GroupShareOverrideAction_GROUP_SHARE_OVERRIDE_ACTION_CLEAR {
		groupResp, gerr := client.GetGroup(ctx, req.GroupID)
		if gerr != nil {
			return EncodeErrorCode("not_found", gerr)
		}
		if groupResp.GetGroup().GetTier() == pbv1.GroupTier_GROUP_TIER_SELF {
			return EncodeErrorCode("tier_self_override_forbidden", errors.New("personal (Tier 0) groups never receive global folders"))
		}
	}
	resp, err := client.SetGroupShareOverride(ctx, &pbv1.SetGroupShareOverrideRequest{
		GlobalShareId: req.GlobalShareID, GroupId: req.GroupID, Action: action,
	})
	if err != nil {
		if status.Code(err) == codes.InvalidArgument && strings.Contains(strings.ToLower(err.Error()), "tier_self") {
			return EncodeErrorCode("tier_self_override_forbidden", err)
		}
		return EncodeErrorCode(globalShareErrorCode(err), err)
	}
	_ = r.Emit("globalShares.updated", map[string]any{
		"action": "override", "global_share_id": req.GlobalShareID, "group_id": req.GroupID,
	})
	return EncodeOK(map[string]any{
		"group":              toGlobalShareGroupDTO(resp.GetGroup()),
		"manifest_revoked":   resp.GetManifestRevoked(),
		"manifest_published": resp.GetManifestPublished(),
	})
}

func globalShareErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if _, ok := daemon.IsFeatureUnsupported(err); ok {
		return "unsupported_daemon"
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return "invalid_argument"
	case codes.NotFound:
		return "not_found"
	case codes.FailedPrecondition:
		return "policy_violation"
	case codes.Unimplemented:
		return "unsupported_daemon"
	default:
		return "internal"
	}
}

func findGlobalShareByPath(shares []*pbv1.GlobalShareMountInfo, localPath string) *pbv1.GlobalShareMountInfo {
	want := filepath.Clean(strings.TrimSpace(localPath))
	for _, s := range shares {
		if filepath.Clean(strings.TrimSpace(s.GetLocalPath())) == want {
			return s
		}
	}
	return nil
}
