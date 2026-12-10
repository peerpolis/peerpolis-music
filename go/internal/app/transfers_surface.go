package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 61: Transfers surface.
//
// downloads.list keeps working (aliases and existing tests depend on it).
// transfers.list merges the download projection with upload/seeding rows from
// the daemon diagnostics (active_swarms); transfers.peers is a read-only wrapper
// around Core M32 with a capability gate for older daemons. Nothing here starts,
// stops or limits a transfer.

type transfersListRequest struct {
	Tab   string `json:"tab"`
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

func (r *Router) handleTransfersList(ctx context.Context, reqJSON []byte) []byte {
	var req transfersListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid transfers.list request."))
		}
	}
	proj, err := r.projectDownloads(ctx)
	if err != nil {
		return EncodeErrorCode("store_error", errors.New("Could not load transfers."))
	}
	tab := strings.ToLower(strings.TrimSpace(req.Tab))
	var downloads []map[string]any
	switch tab {
	case "completed":
		downloads = proj.Completed
	case "failed":
		downloads = proj.Failed
	default:
		downloads = proj.Active
	}
	uploads := r.transfersUploads(ctx)
	merged, dropped := mergeTransferRows(downloads, uploads)
	if req.Query != "" {
		merged = filterTransferRows(merged, req.Query)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if len(merged) > limit {
		merged = merged[:limit]
	}
	return EncodeOK(map[string]any{
		"rows":            merged,
		"downloads_count": len(downloads),
		"uploads_count":   len(uploads),
		"deduped_uploads": dropped,
		"counts":          proj.Counts,
		"has_uploads":     len(uploads) > 0,
	})
}

// transfersUploads projects active swarm aggregates into upload rows. A failure is
// non-fatal: the Transfers view still shows downloads.
func (r *Router) transfersUploads(ctx context.Context) []map[string]any {
	if r == nil || r.daemonClient == nil {
		return nil
	}
	resp, err := r.daemonClient.GetDiagnosticsPage(ctx, daemon.DiagnosticsPageRequest{ConnectionsLimit: 1})
	if err != nil || resp == nil {
		return nil
	}
	rows := make([]map[string]any, 0, len(resp.GetActiveSwarms()))
	for _, swarm := range resp.GetActiveSwarms() {
		if swarm.GetInfoHashV2Hex() == "" {
			continue
		}
		state := "idle"
		if swarm.GetUploadRateBps() > 0 || swarm.GetBytesUploaded() > 0 {
			state = "seeding"
		}
		rows = append(rows, map[string]any{
			"direction":        "up",
			"info_hash_v2_hex": swarm.GetInfoHashV2Hex(),
			"group_id":         swarm.GetGroupId(),
			"client_plane":     swarm.GetClientPlane(),
			"title":            shortInfoHash(swarm.GetInfoHashV2Hex()),
			"state":            state,
			"upload_bps":       swarm.GetUploadRateBps(),
			"download_bps":     swarm.GetDownloadRateBps(),
			"peers":            swarm.GetActivePeers(),
			"seeders":          swarm.GetConnectedSeeders(),
			"uploaded_bytes":   swarm.GetBytesUploaded(),
			"downloaded_bytes": swarm.GetBytesDownloaded(),
			"total_bytes":      swarm.GetTotalBytes(),
			"completed_bytes":  swarm.GetCompletedBytes(),
		})
	}
	return rows
}

// transferKey extracts the strongest identity a row carries. Upload rows always
// carry info_hash_v2_hex; download rows may carry it or a transfer/pin key.
func transferKey(row map[string]any) string {
	for _, key := range []string{"info_hash_v2_hex", "info_hash", "transfer_id", "transfer_ids", "pin_id", "id"} {
		if value, ok := row[key].(string); ok && strings.TrimSpace(value) != "" {
			return key + ":" + strings.TrimSpace(value)
		}
	}
	return ""
}

// mergeTransferRows appends upload rows that do not duplicate a download, marks
// every row's direction and never mutates the inputs. The int is the number of
// uploads dropped as duplicates.
func mergeTransferRows(downloads, uploads []map[string]any) ([]map[string]any, int) {
	dropped := 0
	seen := make(map[string]struct{}, len(downloads))
	for _, row := range downloads {
		if key := transferKey(row); key != "" {
			seen[key] = struct{}{}
		}
	}
	out := make([]map[string]any, 0, len(downloads)+len(uploads))
	for _, row := range downloads {
		out = append(out, withDirection(row, "down"))
	}
	for _, row := range uploads {
		key := transferKey(row)
		if key != "" {
			if _, exists := seen[key]; exists {
				dropped++
				continue
			}
			seen[key] = struct{}{}
		}
		out = append(out, withDirection(row, "up"))
	}
	return out, dropped
}

func withDirection(row map[string]any, direction string) map[string]any {
	out := make(map[string]any, len(row)+1)
	for k, v := range row {
		out[k] = v
	}
	if existing, ok := out["direction"].(string); !ok || existing == "" {
		out["direction"] = direction
	}
	return out
}

func filterTransferRows(rows []map[string]any, query string) []map[string]any {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return rows
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		title, _ := row["title"].(string)
		artist, _ := row["artist"].(string)
		if strings.Contains(strings.ToLower(title), needle) || strings.Contains(strings.ToLower(artist), needle) {
			out = append(out, row)
		}
	}
	return out
}

func shortInfoHash(hash string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

type transfersPeersRequest struct {
	GroupID       string `json:"group_id"`
	InfoHashV2Hex string `json:"info_hash_v2_hex"`
	Limit         uint32 `json:"limit"`
}

func (r *Router) handleTransfersPeers(ctx context.Context, reqJSON []byte) []byte {
	var req transfersPeersRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid transfers.peers request."))
		}
	}
	if strings.TrimSpace(req.GroupID) == "" || strings.TrimSpace(req.InfoHashV2Hex) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Choose a transfer with a group and info hash."))
	}
	if r.daemonClient == nil {
		return EncodeErrorCode("daemon_unavailable", errors.New("The daemon is not connected."))
	}
	resp, err := r.daemonClient.ListSwarmPeers(ctx, &pbv1.ListSwarmPeersRequest{
		GroupId:       req.GroupID,
		InfoHashV2Hex: req.InfoHashV2Hex,
		Limit:         req.Limit,
	})
	if err != nil {
		return encodeTransfersPeersError(err)
	}
	rows := make([]map[string]any, 0, len(resp.GetPeers()))
	for _, peer := range resp.GetPeers() {
		rows = append(rows, map[string]any{
			"peer_id_short":     peer.GetPeerIdShort(),
			"addr":              peer.GetAddr(),
			"client":            peer.GetClient(),
			"progress_permille": peer.GetProgressPermille(),
			"download_bps":      peer.GetDownloadRateBps(),
			"upload_bps":        peer.GetUploadRateBps(),
			"downloaded_bytes":  peer.GetDownloadedBytes(),
			"uploaded_bytes":    peer.GetUploadedBytes(),
			"seeder":            peer.GetSeeder(),
			"relayed":           peer.GetRelayed(),
			"encrypted":         peer.GetEncrypted(),
		})
	}
	return EncodeOK(map[string]any{
		"group_id":         resp.GetGroupId(),
		"info_hash_v2_hex": resp.GetInfoHashV2Hex(),
		"client_plane":     resp.GetClientPlane(),
		"connected_peers":  resp.GetConnectedPeers(),
		"peers":            rows,
	})
}

// encodeTransfersPeersError maps the Core M32 capability gate: an older daemon
// returns Unimplemented and the UI hides the peer table without failing.
func encodeTransfersPeersError(err error) []byte {
	if status.Code(err) == codes.Unimplemented {
		return EncodeErrorCode("unsupported", errors.New("Update PeerPolis Core to see connected peers."))
	}
	return EncodeErrorCode("daemon_error", fmt.Errorf("could not load transfer peers: %w", err))
}
