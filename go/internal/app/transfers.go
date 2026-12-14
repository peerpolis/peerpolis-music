package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 61: Transfers surface.
//
// The former Downloads view is the P2P transfer surface: it lists client downloads,
// daemon archive/YouTube/Debrid jobs and the uploads/seeding swarms the daemon is
// currently serving. `transfers.list` is the only list command; UI M61.2 retired
// the one-release `downloads.list` alias after 0.68.0.
//
// Nothing in this file starts, stops or limits a transfer: rows carry read-only
// projections plus the explicit row actions the existing download commands expose.

type transfersListRequest struct {
	Tab       string `json:"tab,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Query     string `json:"query,omitempty"`
	Sort      string `json:"sort,omitempty"`
	Direction string `json:"direction,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

func (r *Router) handleTransfersList(ctx context.Context, reqJSON []byte) []byte {
	var req transfersListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid transfers.list request."))
		}
	}
	tab := strings.ToLower(strings.TrimSpace(req.Tab))
	if tab == "" {
		tab = "active"
	}
	proj, err := r.projectDownloads(ctx)
	if err != nil {
		return EncodeErrorCode("store_error", errors.New("Could not load transfers."))
	}
	var downloads []map[string]any
	switch tab {
	case "completed":
		downloads = proj.Completed
	case "failed":
		downloads = proj.Failed
	default:
		downloads = proj.Active
	}

	hashes := r.transferV2Hashes(ctx)
	if tab == "active" {
		// Seeding a previously completed album needs the hashes of every tab,
		// not only the rows selected for display.
		for _, tabRows := range [][]map[string]any{proj.Active, proj.Completed, proj.Failed} {
			for _, row := range tabRows {
				attachTransferHash(row, hashes)
			}
		}
	} else {
		for _, row := range downloads {
			attachTransferHash(row, hashes)
		}
	}

	// Uploads only belong to the live Active list: Completed/Failed are history.
	var uploads []map[string]any
	if tab == "active" {
		uploads = r.transfersUploads(ctx)
		if len(uploads) > 0 {
			sessions := uploadIdentityCandidatesFromSessions(proj.Active, proj.Completed, proj.Failed)
			uploads = r.annotateUploadIdentities(ctx, uploads, sessions)
		}
	}
	rows, dropped := mergeTransferRows(downloads, uploads)
	rows = annotateTransferRows(rows)
	rows = filterTransferRows(rows, req.Kind, req.Direction, req.Query)
	sortDownloadRows(rows, req.Sort)
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	rows = paginateMaps(rows, req.Offset, limit)

	stats, _ := r.offlineStore.Stats(ctx)
	dir := r.effectiveOfflineDir()
	free, total, ok := library.DiskSpace(dir)
	storage := map[string]any{
		"offline_dir": dir, "used_bytes": stats.TotalBytes, "free_bytes": free,
		"total_bytes": total, "space_supported": ok, "pins_outside_dir": 0,
		"mirror": r.mirrorStatusPayload(ctx),
	}
	if outside, bytesOut, err := r.offlineStore.StatsForDir(ctx, dir); err == nil {
		storage["pins_outside_dir"] = outside
		storage["pins_outside_bytes"] = bytesOut
	}
	totalDown, totalUp := aggregateTransferRates(downloads, uploads)
	counts := proj.Counts
	if tab == "active" {
		// The Transfers Active tab counts both directions; a deduped upload is
		// already represented by its download row and must not be counted twice.
		counts.ActiveTab += len(uploads) - dropped
		if counts.ActiveTab < 0 {
			counts.ActiveTab = 0
		}
	}
	return EncodeOK(map[string]any{
		"rows": rows, "counts": counts, "storage": storage,
		"bandwidth": map[string]any{
			"download_bps": totalDown, "upload_bps": totalUp, "speed_text": "",
		},
		"downloads_count":         len(downloads),
		"uploads_count":           len(uploads),
		"deduped_uploads":         dropped,
		"has_uploads":             len(uploads) > 0,
		"tab":                     tab,
		"missing_check_truncated": false,
	})
}

// transferV2Hashes maps live transfer ids to the v2 swarm info hash they belong to.
// Daemon download sessions persist transfer ids, not hashes; the telemetry hub is
// the only client-side source that pairs the two. TransferStatus.info_hash may be
// v1 (40 hex) or v2 (64 hex), while active_swarms only exposes v2, so only 64-hex
// values are usable for dedupe and identity (UI M61.1).
func (r *Router) transferV2Hashes(ctx context.Context) map[string]string {
	if r == nil || r.telemetry == nil {
		return nil
	}
	return v2HashesFromTelemetry(r.telemetry.Snapshot(ctx).Rows)
}

func v2HashesFromTelemetry(rows []telemetryRow) map[string]string {
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		hash := normalizeUploadIdentityHash(row.InfoHash)
		if row.TransferID != "" && hash != "" {
			out[row.TransferID] = hash
		}
	}
	return out
}

func attachTransferHash(row map[string]any, hashes map[string]string) {
	if row == nil || len(hashes) == 0 {
		return
	}
	if existing, ok := row["info_hash_v2_hex"].(string); ok && strings.TrimSpace(existing) != "" {
		return
	}
	ids, _ := row["transfer_ids"].([]string)
	for _, id := range ids {
		if hash := hashes[strings.TrimSpace(id)]; hash != "" {
			row["info_hash_v2_hex"] = hash
			return
		}
	}
}

// fetchActiveSwarms reads the daemon's active swarm aggregates. A failure is
// non-fatal: the Transfers view still shows downloads.
func (r *Router) fetchActiveSwarms(ctx context.Context) []*pbv1.SwarmBottleneckSummary {
	if r == nil || r.daemonClient == nil {
		return nil
	}
	resp, err := r.daemonClient.GetDiagnosticsPage(ctx, daemon.DiagnosticsPageRequest{ConnectionsLimit: 1})
	if err != nil || resp == nil {
		return nil
	}
	return resp.GetActiveSwarms()
}

// buildUploadRows projects active swarm aggregates into upload row maps without
// touching any store. UI M61.1 applies catalog identity in a second, pure step.
func buildUploadRows(swarms []*pbv1.SwarmBottleneckSummary) []map[string]any {
	rows := make([]map[string]any, 0, len(swarms))
	for _, swarm := range swarms {
		if swarm == nil {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(swarm.GetInfoHashV2Hex()))
		if hash == "" {
			continue
		}
		plane := strings.ToLower(strings.TrimSpace(swarm.GetClientPlane()))
		peerState := "waiting"
		if swarm.GetActivePeers() > 0 {
			peerState = "active"
		}
		progress := 0.0
		if swarm.GetTotalBytes() > 0 {
			progress = float64(swarm.GetCompletedBytes()) * 100.0 / float64(swarm.GetTotalBytes())
		}
		sourceLabel := "Public swarm"
		if plane == "private" {
			sourceLabel = "Group swarm"
		}
		row := map[string]any{
			"download_id":      "swarm:" + hash,
			"scope_key":        "swarm:" + hash,
			"kind":             "seeding",
			"direction":        "up",
			"info_hash_v2_hex": hash,
			"group_id":         swarm.GetGroupId(),
			"client_plane":     plane,
			"title":            shortInfoHash(hash),
			"subtitle":         sourceLabel,
			"state":            "seeding",
			"peer_state":       peerState,
			"upload_bps":       swarm.GetUploadRateBps(),
			"download_bps":     swarm.GetDownloadRateBps(),
			"peers":            swarm.GetActivePeers(),
			"seeders":          swarm.GetConnectedSeeders(),
			"uploaded_bytes":   swarm.GetBytesUploaded(),
			"downloaded_bytes": swarm.GetBytesDownloaded(),
			"bytes_done":       swarm.GetCompletedBytes(),
			"bytes_total":      swarm.GetTotalBytes(),
			"progress_percent": progress,
			"source_label":     sourceLabel,
			"swarm_visibility": strings.TrimPrefix(strings.ToLower(swarm.GetSwarmVisibility().String()), "swarm_visibility_"),
			"bottleneck":       swarm.GetBottleneck(),
			"actions":          map[string]any{},
			"items":            []map[string]any{},
		}
		// M86: carry Core M40 display metadata to the pure merge step. The local
		// M61.1 identity index still wins; these keys are only a fallback source.
		if title := strings.TrimSpace(swarm.GetDisplayTitle()); title != "" {
			row["core_display_title"] = title
		}
		if artist := strings.TrimSpace(swarm.GetDisplayArtist()); artist != "" {
			row["core_display_artist"] = artist
		}
		if album := strings.TrimSpace(swarm.GetDisplayAlbum()); album != "" {
			row["core_display_album"] = album
		}
		rows = append(rows, row)
	}
	return rows
}

// transfersUploads projects the daemon's active swarm aggregates into upload rows.
func (r *Router) transfersUploads(ctx context.Context) []map[string]any {
	return buildUploadRows(r.fetchActiveSwarms(ctx))
}

// transferKey extracts the strongest identity a row carries. Upload rows always
// carry info_hash_v2_hex; download rows may carry it or a transfer/pin key.
func transferKey(row map[string]any) string {
	for _, key := range []string{"info_hash_v2_hex", "info_hash", "transfer_id", "transfer_ids", "pin_id", "download_id", "id"} {
		if value, ok := row[key].(string); ok && strings.TrimSpace(value) != "" {
			return key + ":" + strings.TrimSpace(value)
		}
	}
	return ""
}

// mergeTransferRows appends upload rows that do not duplicate a download, marks
// every row's direction and never mutates the inputs. The download row wins a
// duplicate because it carries the richer catalog/progress projection; the int is
// the number of uploads dropped as duplicates.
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

// annotateTransferRows adds the read-only presentation facts the view renders:
// direction label, active rate, source labels, availability label and whether the
// daemon can answer the Core M32 peer detail for this row. It returns new maps so
// the caller's projection is never mutated.
func annotateTransferRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		annotated := make(map[string]any, len(row)+6)
		for k, v := range row {
			annotated[k] = v
		}
		direction := stringValue(annotated["direction"])
		if direction == "" {
			direction = "down"
			annotated["direction"] = direction
		}
		if direction == "up" {
			annotated["direction_label"] = "Upload"
			annotated["rate_bps"] = int64Value(annotated["upload_bps"])
		} else {
			annotated["direction_label"] = "Download"
			annotated["rate_bps"] = int64Value(annotated["download_bps"])
		}
		annotated["source_labels"] = transferSourceLabels(annotated)
		annotated["availability_label"] = transferAvailabilityLabel(annotated)
		annotated["has_peer_detail"] = transferHasPeerDetail(annotated)
		annotated["transfer_class"] = transferClassFor(annotated)
		out = append(out, annotated)
	}
	return out
}

// transferClassFor is the single row vocabulary the Transfers view uses for
// filters, counts and badges (UI M62). Precedence: seeding -> available offline
// -> failed -> paused -> queued -> completed -> active. Offline-available content
// is never "active", so a fully downloaded album that is playing does not appear
// as a moving transfer.
func transferClassFor(row map[string]any) string {
	if row == nil {
		return "unknown"
	}
	if direction, _ := row["direction"].(string); direction == "up" {
		return "seeding"
	}
	if rowAvailableOffline(row) {
		return "available"
	}
	state := strings.ToLower(strings.TrimSpace(stringValue(row["state"])))
	switch state {
	case "failed", "error", "canceled", "canceled_partial", "interrupted":
		return "failed"
	case "paused":
		return "paused"
	case "queued", "starting", "resolving", "pending":
		return "queued"
	case "completed", "complete", "ready", "imported", "partial":
		return "completed"
	}
	return "active"
}

// withTransferClass returns a copy of row with its transfer_class applied; the
// input map is never mutated.
func withTransferClass(row map[string]any) map[string]any {
	out := make(map[string]any, len(row)+1)
	for k, v := range row {
		out[k] = v
	}
	out["transfer_class"] = transferClassFor(row)
	return out
}

func transferSourceLabels(row map[string]any) []string {
	labels := make([]string, 0, 3)
	add := func(label string) {
		label = strings.TrimSpace(label)
		if label == "" {
			return
		}
		for _, existing := range labels {
			if existing == label {
				return
			}
		}
		labels = append(labels, label)
	}
	if stringValue(row["direction"]) == "up" {
		if plane := stringValue(row["client_plane"]); plane == "private" {
			add("Group swarm")
		} else {
			add("Public swarm")
		}
		add("Seeding")
		return labels
	}
	switch stringValue(row["kind"]) {
	case "archive":
		add("Internet Archive")
	case "cloud_cache":
		add("Debrid")
	case "auto_cache":
		add("Auto-cache")
	}
	switch stringValue(row["source_kind"]) {
	case "external_torrent":
		add("Public swarm")
	case "debrid_hybrid":
		add("Debrid + swarm")
	case "youtube":
		add("YouTube Music")
	}
	if label := stringValue(row["source_label"]); label != "" {
		add(label)
	}
	switch strings.ToLower(stringValue(row["source_visibility"])) {
	case "group", "private":
		add("Group swarm")
	case "public":
		add("Public swarm")
	}
	if provider := stringValue(row["source_provider_name"]); provider != "" {
		add(provider)
	}
	return labels
}

func transferAvailabilityLabel(row map[string]any) string {
	if stringValue(row["direction"]) == "up" {
		return "Seeding"
	}
	if kind := stringValue(row["kind"]); kind == "cloud_cache" {
		if stringValue(row["state"]) == "ready" {
			return "Cached on Debrid"
		}
		return "Debrid cache"
	}
	switch stringValue(row["pin_kind"]) {
	case "deliberate":
		return "Available offline"
	case "auto_cache", "prefetch":
		return "Cached on this device"
	}
	switch strings.ToLower(stringValue(row["state"])) {
	case "completed", "pinned":
		return "Available offline"
	}
	return ""
}

// transferHasPeerDetail reports whether Core M32 can answer for this row: it needs
// both a group id and a 64-character SHA-256 info hash.
func transferHasPeerDetail(row map[string]any) bool {
	if strings.TrimSpace(stringValue(row["group_id"])) == "" {
		return false
	}
	hash := strings.TrimSpace(stringValue(row["info_hash_v2_hex"]))
	if len(hash) != 64 {
		return false
	}
	for _, r := range hash {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func filterTransferRows(rows []map[string]any, kind, direction, query string) []map[string]any {
	out := filterDownloadRows(rows, kind, query)
	want := strings.ToLower(strings.TrimSpace(direction))
	if want == "" || want == "all" {
		return out
	}
	filtered := make([]map[string]any, 0, len(out))
	for _, row := range out {
		if stringValue(row["direction"]) == want {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

// aggregateTransferRates sums the live download and upload rates the list already
// carries, so the header never needs an extra daemon round-trip.
func aggregateTransferRates(downloads, uploads []map[string]any) (int64, int64) {
	var down, up int64
	for _, row := range downloads {
		down += int64Value(row["download_bps"])
		up += int64Value(row["upload_bps"])
	}
	for _, row := range uploads {
		up += int64Value(row["upload_bps"])
		down += int64Value(row["download_bps"])
	}
	return down, up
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

// maxSwarmPeerDetail is the Core M32 hard cap; a larger limit is clamped, never
// rejected, so a stale UI can never make the daemon do unbounded work.
const maxSwarmPeerDetail = 200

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
	limit := normalizeSwarmPeerLimit(req.Limit)
	resp, err := r.daemonClient.ListSwarmPeers(ctx, &pbv1.ListSwarmPeersRequest{
		GroupId:       strings.TrimSpace(req.GroupID),
		InfoHashV2Hex: strings.TrimSpace(req.InfoHashV2Hex),
		Limit:         limit,
	})
	if err != nil {
		return encodeTransfersPeersError(err)
	}
	rows, pageTotal := swarmPeerRows(resp.GetPeers(), limit)
	// Core reports the connected count before its own cap, so prefer it when the
	// daemon already truncated the page. Either way the view can say it truncated.
	total := int(resp.GetConnectedPeers())
	if total < pageTotal {
		total = pageTotal
	}
	return EncodeOK(map[string]any{
		"group_id":         resp.GetGroupId(),
		"info_hash_v2_hex": resp.GetInfoHashV2Hex(),
		"client_plane":     resp.GetClientPlane(),
		"connected_peers":  resp.GetConnectedPeers(),
		"peers":            rows,
		"peers_total":      total,
		"peers_shown":      len(rows),
		"truncated":        total > len(rows),
		"limit":            limit,
	})
}

func normalizeSwarmPeerLimit(limit uint32) uint32 {
	if limit == 0 {
		return 100
	}
	if limit > maxSwarmPeerDetail {
		return maxSwarmPeerDetail
	}
	return limit
}

// swarmPeerRows sorts deterministically (seeder first, then the most complete peer,
// then the short id and sanitized address as stable tie-breakers) and caps the page.
// The total is the pre-cap row count so the view can say it truncated honestly.
func swarmPeerRows(peers []*pbv1.SwarmPeerDetail, limit uint32) ([]map[string]any, int) {
	sorted := make([]*pbv1.SwarmPeerDetail, 0, len(peers))
	for _, peer := range peers {
		if peer != nil {
			sorted = append(sorted, peer)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.GetSeeder() != b.GetSeeder() {
			return a.GetSeeder()
		}
		if a.GetProgressPermille() != b.GetProgressPermille() {
			return a.GetProgressPermille() > b.GetProgressPermille()
		}
		if a.GetDownloadRateBps() != b.GetDownloadRateBps() {
			return a.GetDownloadRateBps() > b.GetDownloadRateBps()
		}
		if a.GetPeerIdShort() != b.GetPeerIdShort() {
			return a.GetPeerIdShort() < b.GetPeerIdShort()
		}
		return a.GetAddr() < b.GetAddr()
	})
	total := len(sorted)
	if limit > 0 && uint32(len(sorted)) > limit {
		sorted = sorted[:limit]
	}
	rows := make([]map[string]any, 0, len(sorted))
	for _, peer := range sorted {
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
			"connected_at":      peer.GetConnectedAt(),
		})
	}
	return rows, total
}

// encodeTransfersPeersError maps the Core M32 capability gate: an older daemon
// returns Unimplemented and the UI hides the peer table without failing. It also
// validates the info hash shape locally so a bad row produces an honest message.
func encodeTransfersPeersError(err error) []byte {
	if status.Code(err) == codes.Unimplemented {
		return EncodeErrorCode("unsupported", errors.New("Update PeerPolis Core to see connected peers."))
	}
	if status.Code(err) == codes.InvalidArgument {
		return EncodeErrorCode("invalid_argument", errors.New("This transfer's swarm address is not available."))
	}
	return EncodeErrorCode("daemon_error", fmt.Errorf("could not load transfer peers: %w", err))
}

func (r *Router) handleTransfersSummary(ctx context.Context, hub *transferTelemetryHub) []byte {
	inspectStats := func() *resolvers.InspectCacheStats {
		r.mu.RLock()
		albumSources := r.albumSources
		r.mu.RUnlock()
		if albumSources == nil {
			return nil
		}
		stats := albumSources.InspectCacheStats()
		return &stats
	}
	if hub == nil {
		snap := telemetrySnapshot{Rows: []telemetryRow{}, ActiveDownloads: 0}
		if r.albumWarmup != nil {
			snap.Warmup = r.albumWarmup.Counters()
		}
		snap.InspectCache = inspectStats()
		return EncodeOK(snap)
	}
	snap := hub.Snapshot(ctx)
	if r.albumWarmup != nil {
		snap.Warmup = r.albumWarmup.Counters()
	}
	snap.InspectCache = inspectStats()
	return EncodeOK(snap)
}

// handleTransfersClose closes one daemon transfer (drop_cache=false).
func (r *Router) handleTransfersClose(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req struct {
		TransferID string `json:"transfer_id,omitempty"`
		DropCache  bool   `json:"drop_cache,omitempty"`
	}
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid transfers.close request."))
	}
	if strings.TrimSpace(req.TransferID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("transfer_id is required."))
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := client.CloseTransfer(callCtx, &pbv1.CloseTransferRequest{
		TransferId: strings.TrimSpace(req.TransferID), DropCache: req.DropCache,
	})
	if err != nil {
		switch {
		case errors.Is(err, daemon.ErrCloseTransferUnsupported):
			return EncodeErrorCode("unsupported_daemon", errors.New("This peerpolisd build does not support closing transfers."))
		case status.Code(err) == codes.NotFound:
			return EncodeErrorCode("not_found", errors.New("Transfer not found."))
		default:
			return EncodeErrorCode("internal", errors.New("Could not close the transfer."))
		}
	}
	warnings := make([]string, 0, len(resp.GetWarnings()))
	for _, w := range resp.GetWarnings() {
		warnings = append(warnings, debuglog.SanitizeText(w))
	}
	return EncodeOK(map[string]any{
		"closed_transfer_ids": append([]string{}, resp.GetClosedTransferIds()...),
		"closed_count":        resp.GetClosedCount(),
		"reclaimed_bytes":     resp.GetReclaimedBytes(),
		"already_closed":      resp.GetAlreadyClosed(),
		"warnings":            warnings,
	})
}

// UI Milestone 61.1: upload row catalog identity.
//
// Upload rows come from the daemon's active_swarms aggregate, which carries only
// the group and the v2 info hash. This block maps that hash to album/artist
// identity using client-local data only — no new RPC and no per-row query:
//
//	session      live download sessions joined through telemetry transfer ids
//	cloud_job    Debrid cloud-cache jobs (persisted hash + album identity)
//	album_cache  album auto-cache jobs (persisted source hash + album identity)
//	track_cache  recently used track source cache rows (album key/MBID)
//	discography  discography batches (release title + artist, no album MBID)
//
// Unresolved rows show "Unknown album" plus the short hash. The index is
// memory-only, bounded, and rebuilt at most once per uploadIdentityIndexTTL;
// nothing is written to the daemon, SQLite, logs or debug traces.

const (
	uploadIdentityIndexTTL       = 30 * time.Second
	maxUploadIdentityEntries     = 2048
	maxUploadIdentityCandidates  = 4096
	maxUploadIdentitySessionRows = 1500
	maxUploadIdentityTitleRunes  = 200
	maxUploadIdentityArtistRunes = 120

	maxUploadIdentityCloudJobs  = 200
	maxUploadIdentityAlbumCache = 200
	maxUploadIdentityTrackCache = 2000
	maxUploadIdentityDiscog     = 50

	uploadIdentitySourceSession      = "session"
	uploadIdentitySourceCloudJob     = "cloud_job"
	uploadIdentitySourceAlbumCache   = "album_cache"
	uploadIdentitySourceTrackCache   = "track_cache"
	uploadIdentitySourceDiscog       = "discography"
	uploadIdentitySourceNone         = "none"
	uploadIdentitySourceCoreManifest = "core_manifest"
	uploadIdentityConfidenceHigh     = "high"
	uploadIdentityConfidenceMedium   = "medium"
	uploadIdentityConfidenceLow      = "low"
	uploadIdentityConfidenceNone     = "none"
	uploadIdentityUnknownTitle       = "Unknown album"
	uploadIdentityUnknownLabel       = "Not identified"
	uploadIdentitySessionLabel       = "From your download history"
	uploadIdentityCloudJobLabel      = "From a Debrid cache job"
	uploadIdentityAlbumCacheLabel    = "From the album cache"
	uploadIdentityTrackCacheLabel    = "From the track source cache"
	uploadIdentityDiscographyLabel   = "From a discography mapping"
	uploadIdentityCoreManifestLabel  = "From the daemon manifest"
)

// uploadIdentity is one resolved catalog identity for a v2 info hash.
type uploadIdentity struct {
	Title      string
	Artist     string
	AlbumTitle string
	AlbumMBID  string
	Source     string
	Confidence string
	Label      string
	UpdatedAt  int64
}

// uploadIdentityCandidate is one source row before precedence/caps are applied.
type uploadIdentityCandidate struct {
	Hash       string
	Title      string
	Artist     string
	AlbumTitle string
	AlbumMBID  string
	Source     string
	UpdatedAt  int64
	ExpiresAt  int64
	OrderKey   string
}

type uploadIdentityIndex struct {
	byHash  map[string]uploadIdentity
	builtAt time.Time
}

// uploadIdentityCache holds the last built index. It is intentionally separate
// from Router.mu so a rebuild never blocks unrelated command handling.
type uploadIdentityCache struct {
	mu  sync.Mutex
	idx *uploadIdentityIndex
	ttl time.Duration
}

func (c *uploadIdentityCache) get(now time.Time, load func() *uploadIdentityIndex) *uploadIdentityIndex {
	if c == nil {
		return load()
	}
	ttl := c.ttl
	if ttl <= 0 {
		ttl = uploadIdentityIndexTTL
	}
	c.mu.Lock()
	cached := c.idx
	c.mu.Unlock()
	if cached != nil && now.Sub(cached.builtAt) < ttl {
		return cached
	}
	built := load()
	c.mu.Lock()
	if c.idx == nil || built.builtAt.After(c.idx.builtAt) {
		c.idx = built
	}
	out := c.idx
	c.mu.Unlock()
	return out
}

// uploadIdentitySource is one bounded store read used to build the index. The
// fetch limit is enforced twice (by the query and by the loader) so a faulty
// store cannot inflate the index.
type uploadIdentitySource struct {
	Name  string
	Limit int
	Fetch func(ctx context.Context, limit int) ([]uploadIdentityCandidate, error)
}

func uploadIdentityRank(source string) int {
	switch source {
	case uploadIdentitySourceSession:
		return 0
	case uploadIdentitySourceCloudJob:
		return 1
	case uploadIdentitySourceAlbumCache:
		return 2
	case uploadIdentitySourceTrackCache:
		return 3
	case uploadIdentitySourceDiscog:
		return 4
	case uploadIdentitySourceCoreManifest:
		return 5
	default:
		return 99
	}
}

func uploadIdentityConfidenceFor(source string) string {
	switch source {
	case uploadIdentitySourceSession, uploadIdentitySourceCloudJob, uploadIdentitySourceAlbumCache:
		return uploadIdentityConfidenceHigh
	case uploadIdentitySourceTrackCache, uploadIdentitySourceDiscog:
		return uploadIdentityConfidenceMedium
	case uploadIdentitySourceCoreManifest:
		return uploadIdentityConfidenceLow
	default:
		return uploadIdentityConfidenceNone
	}
}

func uploadIdentityLabel(source string) string {
	switch source {
	case uploadIdentitySourceSession:
		return uploadIdentitySessionLabel
	case uploadIdentitySourceCloudJob:
		return uploadIdentityCloudJobLabel
	case uploadIdentitySourceAlbumCache:
		return uploadIdentityAlbumCacheLabel
	case uploadIdentitySourceTrackCache:
		return uploadIdentityTrackCacheLabel
	case uploadIdentitySourceDiscog:
		return uploadIdentityDiscographyLabel
	case uploadIdentitySourceCoreManifest:
		return uploadIdentityCoreManifestLabel
	default:
		return uploadIdentityUnknownLabel
	}
}

// normalizeUploadIdentityHash accepts only a lower-case 64-character SHA-256
// info hash; the swarm aggregate exposes nothing else.
func normalizeUploadIdentityHash(raw string) string {
	hash := strings.ToLower(strings.TrimSpace(raw))
	if len(hash) != 64 {
		return ""
	}
	for _, r := range hash {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return ""
		}
	}
	return hash
}

func capUploadIdentityText(raw string, maxRunes int) string {
	s := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, raw)
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
	}
	return strings.TrimSpace(string(runes))
}

// parseUploadIdentityAlbumKey decodes the client's canonical album key when no
// MBID is present: "album:<lower(artist)>|<lower(album)>".
func parseUploadIdentityAlbumKey(key string) (artist, title string) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "album:") {
		return "", ""
	}
	rest := strings.TrimPrefix(key, "album:")
	if i := strings.Index(rest, "|"); i > 0 {
		return strings.TrimSpace(rest[:i]), strings.TrimSpace(rest[i+1:])
	}
	return "", ""
}

// uploadIdentityCandidatesFromSessions projects already-computed download rows
// (all tabs) into session candidates. No store query is performed here.
func uploadIdentityCandidatesFromSessions(tabs ...[]map[string]any) []uploadIdentityCandidate {
	out := make([]uploadIdentityCandidate, 0, 64)
	for _, rows := range tabs {
		for _, row := range rows {
			hash := normalizeUploadIdentityHash(stringValue(row["info_hash_v2_hex"]))
			if hash == "" {
				continue
			}
			albumTitle := ""
			if stringValue(row["scope_type"]) != library.OfflineScopeTrack {
				albumTitle = stringValue(row["title"])
			}
			out = append(out, uploadIdentityCandidate{
				Hash:       hash,
				Title:      stringValue(row["title"]),
				Artist:     stringValue(row["artist_name"]),
				AlbumTitle: albumTitle,
				AlbumMBID:  stringValue(row["album_mbid"]),
				Source:     uploadIdentitySourceSession,
				UpdatedAt:  int64Value(row["updated_at"]),
				OrderKey:   stringValue(row["download_id"]),
			})
			if len(out) >= maxUploadIdentitySessionRows {
				return out
			}
		}
	}
	return out
}

// loadUploadIdentityCandidates reads every source once, bounded by the source
// limit and a hard total cap. A failing source is skipped: identity is optional.
func loadUploadIdentityCandidates(ctx context.Context, sources []uploadIdentitySource, sessions []uploadIdentityCandidate) []uploadIdentityCandidate {
	out := make([]uploadIdentityCandidate, 0, 256)
	appendCapped := func(candidates []uploadIdentityCandidate, limit int) {
		if limit <= 0 {
			limit = len(candidates)
		}
		for i, candidate := range candidates {
			if i >= limit || len(out) >= maxUploadIdentityCandidates {
				return
			}
			out = append(out, candidate)
		}
	}
	appendCapped(sessions, maxUploadIdentitySessionRows)
	for _, source := range sources {
		if source.Fetch == nil {
			continue
		}
		candidates, err := source.Fetch(ctx, source.Limit)
		if err != nil {
			continue
		}
		appendCapped(candidates, source.Limit)
		if len(out) >= maxUploadIdentityCandidates {
			break
		}
	}
	return out
}

// buildUploadIdentityIndex applies precedence, expiry and caps deterministically
// and returns an immutable-by-convention index.
func buildUploadIdentityIndex(candidates []uploadIdentityCandidate, now time.Time) *uploadIdentityIndex {
	index := &uploadIdentityIndex{byHash: make(map[string]uploadIdentity, 256), builtAt: now}
	valid := make([]uploadIdentityCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		hash := normalizeUploadIdentityHash(candidate.Hash)
		if hash == "" {
			continue
		}
		if candidate.ExpiresAt > 0 && candidate.ExpiresAt <= now.Unix() {
			continue
		}
		candidate.Hash = hash
		candidate.Title = capUploadIdentityText(candidate.Title, maxUploadIdentityTitleRunes)
		candidate.Artist = capUploadIdentityText(candidate.Artist, maxUploadIdentityArtistRunes)
		candidate.AlbumTitle = capUploadIdentityText(candidate.AlbumTitle, maxUploadIdentityTitleRunes)
		candidate.AlbumMBID = strings.TrimSpace(candidate.AlbumMBID)
		if candidate.Source == "" || uploadIdentityRank(candidate.Source) == 99 {
			continue
		}
		if candidate.Title == "" && candidate.AlbumMBID == "" {
			continue
		}
		valid = append(valid, candidate)
	}
	sort.SliceStable(valid, func(i, j int) bool {
		a, b := valid[i], valid[j]
		if ra, rb := uploadIdentityRank(a.Source), uploadIdentityRank(b.Source); ra != rb {
			return ra < rb
		}
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		if a.Hash != b.Hash {
			return a.Hash < b.Hash
		}
		if a.AlbumMBID != b.AlbumMBID {
			return a.AlbumMBID < b.AlbumMBID
		}
		return a.OrderKey < b.OrderKey
	})
	for _, candidate := range valid {
		if len(index.byHash) >= maxUploadIdentityEntries {
			break
		}
		if _, exists := index.byHash[candidate.Hash]; exists {
			continue
		}
		albumTitle := candidate.AlbumTitle
		if albumTitle == "" && candidate.AlbumMBID != "" {
			albumTitle = candidate.Title
		}
		index.byHash[candidate.Hash] = uploadIdentity{
			Title:      candidate.Title,
			Artist:     candidate.Artist,
			AlbumTitle: albumTitle,
			AlbumMBID:  candidate.AlbumMBID,
			Source:     candidate.Source,
			Confidence: uploadIdentityConfidenceFor(candidate.Source),
			Label:      uploadIdentityLabel(candidate.Source),
			UpdatedAt:  candidate.UpdatedAt,
		}
	}
	return index
}

func (idx *uploadIdentityIndex) lookup(hash string) (uploadIdentity, bool) {
	if idx == nil || len(idx.byHash) == 0 {
		return uploadIdentity{}, false
	}
	identity, ok := idx.byHash[normalizeUploadIdentityHash(hash)]
	return identity, ok
}

// applyUploadIdentities annotates upload rows with the resolved identity and the
// honest fallback. It never mutates its input; download rows are copied through.
func applyUploadIdentities(rows []map[string]any, index *uploadIdentityIndex, catalogAvailable bool) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		annotated := make(map[string]any, len(row)+9)
		for key, value := range row {
			annotated[key] = value
		}
		if stringValue(annotated["direction"]) == "up" {
			hash := normalizeUploadIdentityHash(stringValue(annotated["info_hash_v2_hex"]))
			if identity, ok := index.lookup(hash); ok {
				title := identity.Title
				if title == "" {
					title = uploadIdentityUnknownTitle
				}
				subtitle := identity.Artist
				if subtitle == "" {
					subtitle = shortInfoHash(hash)
				}
				albumTitle := identity.AlbumTitle
				if albumTitle == "" {
					albumTitle = title
				}
				annotated["title"] = title
				annotated["subtitle"] = subtitle
				annotated["album_title"] = albumTitle
				annotated["album_mbid"] = identity.AlbumMBID
				annotated["artist_name"] = identity.Artist
				annotated["identity_source"] = identity.Source
				annotated["identity_confidence"] = identity.Confidence
				annotated["identity_label"] = identity.Label
				annotated["can_open_album"] = identity.AlbumMBID != "" && catalogAvailable
			} else {
				annotated["title"] = uploadIdentityUnknownTitle
				annotated["subtitle"] = shortInfoHash(hash)
				annotated["album_title"] = ""
				annotated["album_mbid"] = ""
				annotated["artist_name"] = ""
				annotated["identity_source"] = uploadIdentitySourceNone
				annotated["identity_confidence"] = uploadIdentityConfidenceNone
				annotated["identity_label"] = uploadIdentityUnknownLabel
				annotated["can_open_album"] = false
			}
		}
		out = append(out, annotated)
	}
	return out
}

// applyCoreSwarmDisplay fills upload rows from Core M40's display metadata when
// the local identity index did not resolve them. The local index always wins:
// only rows still marked "none" are filled. Input rows are never mutated.
func applyCoreSwarmDisplay(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if row == nil {
			out = append(out, row)
			continue
		}
		annotated := make(map[string]any, len(row)+6)
		for key, value := range row {
			annotated[key] = value
		}
		title := strings.TrimSpace(stringValue(annotated["core_display_title"]))
		artist := strings.TrimSpace(stringValue(annotated["core_display_artist"]))
		album := strings.TrimSpace(stringValue(annotated["core_display_album"]))
		delete(annotated, "core_display_title")
		delete(annotated, "core_display_artist")
		delete(annotated, "core_display_album")

		if stringValue(annotated["direction"]) != "up" || stringValue(annotated["identity_source"]) != uploadIdentitySourceNone {
			out = append(out, annotated)
			continue
		}
		if title == "" && artist == "" && album == "" {
			out = append(out, annotated)
			continue
		}

		resolvedTitle := firstNonEmpty(title, album)
		if resolvedTitle == "" {
			resolvedTitle = uploadIdentityUnknownTitle
		}
		annotated["title"] = resolvedTitle
		annotated["subtitle"] = firstNonEmpty(artist, shortInfoHash(stringValue(annotated["info_hash_v2_hex"])))
		annotated["album_title"] = firstNonEmpty(album, title)
		annotated["artist_name"] = artist
		annotated["album_mbid"] = ""
		annotated["identity_source"] = uploadIdentitySourceCoreManifest
		annotated["identity_confidence"] = uploadIdentityConfidenceLow
		annotated["identity_label"] = uploadIdentityCoreManifestLabel
		annotated["can_open_album"] = false
		out = append(out, annotated)
	}
	return out
}

// uploadIdentitySources returns the bounded local reads in precedence order.
// archive/YouTube jobs carry no info hash and are deliberately absent.
func (r *Router) uploadIdentitySources() []uploadIdentitySource {
	if r == nil {
		return nil
	}
	return []uploadIdentitySource{
		{
			Name:  uploadIdentitySourceCloudJob,
			Limit: maxUploadIdentityCloudJobs,
			Fetch: func(ctx context.Context, limit int) ([]uploadIdentityCandidate, error) {
				if r.debridCloud == nil {
					return nil, nil
				}
				jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: limit})
				if err != nil {
					return nil, err
				}
				out := make([]uploadIdentityCandidate, 0, len(jobs))
				for _, job := range jobs {
					hash := normalizeUploadIdentityHash(job.InfoHashV2)
					if hash == "" {
						continue
					}
					out = append(out, uploadIdentityCandidate{
						Hash: hash, Title: job.AlbumTitle, Artist: job.ArtistName,
						AlbumTitle: job.AlbumTitle, AlbumMBID: job.AlbumMBID,
						Source: uploadIdentitySourceCloudJob, UpdatedAt: job.UpdatedAt,
						OrderKey: job.JobID,
					})
				}
				return out, nil
			},
		},
		{
			Name:  uploadIdentitySourceAlbumCache,
			Limit: maxUploadIdentityAlbumCache,
			Fetch: func(ctx context.Context, limit int) ([]uploadIdentityCandidate, error) {
				if r.albumCache == nil {
					return nil, nil
				}
				jobs, err := r.albumCache.RecentSourceJobs(ctx, limit)
				if err != nil {
					return nil, err
				}
				out := make([]uploadIdentityCandidate, 0, len(jobs))
				for _, job := range jobs {
					hash := normalizeUploadIdentityHash(job.SourceInfoHashV2)
					if hash == "" {
						continue
					}
					keyArtist, keyTitle := parseUploadIdentityAlbumKey(job.AlbumKey)
					out = append(out, uploadIdentityCandidate{
						Hash: hash, Title: firstNonEmpty(job.AlbumTitle, keyTitle),
						Artist:     firstNonEmpty(job.ArtistName, keyArtist),
						AlbumTitle: firstNonEmpty(job.AlbumTitle, keyTitle),
						AlbumMBID:  job.AlbumMBID, Source: uploadIdentitySourceAlbumCache,
						UpdatedAt: job.UpdatedAt, ExpiresAt: job.ExpiresAt, OrderKey: job.AlbumKey,
					})
				}
				return out, nil
			},
		},
		{
			Name:  uploadIdentitySourceTrackCache,
			Limit: maxUploadIdentityTrackCache,
			Fetch: func(ctx context.Context, limit int) ([]uploadIdentityCandidate, error) {
				if r.trackSourceCache == nil {
					return nil, nil
				}
				entries, err := r.trackSourceCache.RecentTorrentIdentities(ctx, limit)
				if err != nil {
					return nil, err
				}
				out := make([]uploadIdentityCandidate, 0, len(entries))
				for _, entry := range entries {
					hash := normalizeUploadIdentityHash(entry.InfoHashV2)
					if hash == "" {
						continue
					}
					keyArtist, keyTitle := parseUploadIdentityAlbumKey(entry.AlbumKey)
					// ReleaseTitle keeps the source's original casing; the album
					// key is lower-case and is only a fallback.
					title := firstNonEmpty(entry.ReleaseTitle, keyTitle)
					out = append(out, uploadIdentityCandidate{
						Hash: hash, Title: title, Artist: keyArtist,
						AlbumTitle: title, AlbumMBID: entry.AlbumMBID,
						Source: uploadIdentitySourceTrackCache, UpdatedAt: entry.UpdatedAt,
						ExpiresAt: entry.ExpiresAt,
						OrderKey:  entry.TrackKey + "|" + entry.SourceKey,
					})
				}
				return out, nil
			},
		},
		{
			Name:  uploadIdentitySourceDiscog,
			Limit: maxUploadIdentityDiscog,
			Fetch: func(ctx context.Context, limit int) ([]uploadIdentityCandidate, error) {
				if r.discographyStore == nil {
					return nil, nil
				}
				batches, err := r.discographyStore.ListBatches(ctx, "", limit)
				if err != nil {
					return nil, err
				}
				out := make([]uploadIdentityCandidate, 0, len(batches))
				for _, batch := range batches {
					hash := normalizeUploadIdentityHash(batch.InfoHashV2)
					if hash == "" {
						continue
					}
					out = append(out, uploadIdentityCandidate{
						Hash: hash, Title: batch.ReleaseTitle, Artist: batch.ArtistName,
						AlbumTitle: batch.ReleaseTitle, Source: uploadIdentitySourceDiscog,
						UpdatedAt: batch.UpdatedAtUnix, OrderKey: batch.BatchID,
					})
				}
				return out, nil
			},
		},
	}
}

// annotateUploadIdentities resolves and applies identity for the current upload
// rows. The index is rebuilt at most once per TTL; a failing source is skipped.
func (r *Router) annotateUploadIdentities(ctx context.Context, rows []map[string]any, sessions []uploadIdentityCandidate) []map[string]any {
	now := time.Now()
	if r.uploadIdentityNow != nil {
		now = r.uploadIdentityNow()
	}
	index := r.uploadIdentity.get(now, func() *uploadIdentityIndex {
		candidates := loadUploadIdentityCandidates(ctx, r.uploadIdentitySources(), sessions)
		return buildUploadIdentityIndex(candidates, now)
	})
	return applyCoreSwarmDisplay(applyUploadIdentities(rows, index, r.aggregator != nil))
}
