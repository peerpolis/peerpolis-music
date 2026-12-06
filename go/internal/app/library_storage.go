package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M27 daemon-library settings, stats, scanning, pins and the one-time legacy
// offline import. Canonical paths come from the daemon; this layer never writes
// audio bytes and never deletes a canonical library file.

type librarySetConfigRequest struct {
	LibraryDir string `json:"library_dir"`
}

type libraryScanRequest struct {
	DryRun bool `json:"dry_run"`
}

type libraryPinsRequest struct {
	PinKind string `json:"pin_kind,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type libraryResolveRequest struct {
	ContentID  string `json:"content_id,omitempty"`
	PiecesRoot string `json:"pieces_root,omitempty"`
}

type libraryImportRequest struct {
	BatchSize int `json:"batch_size,omitempty"`
}

type libraryCleanupRequest struct {
	Confirm bool `json:"confirm"`
}

// daemonLegacyImporter adapts ImportLibraryLegacy/ResolveLibraryPath to the
// library package's migration interfaces.
type daemonLegacyImporter struct {
	client *daemon.Client
}

func (d *daemonLegacyImporter) ImportLegacyFiles(ctx context.Context, entries []library.LegacyImportEntry) ([]library.LegacyImportResult, error) {
	if d == nil || d.client == nil {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	if !d.client.IsConnected() || !d.client.LocalDaemon() || !d.client.SupportsLibrary() {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	req := make([]*pbv1.ImportLibraryLegacyEntry, 0, len(entries))
	for _, e := range entries {
		req = append(req, &pbv1.ImportLibraryLegacyEntry{
			Path: e.Path, Artist: e.Artist, AlbumArtist: e.AlbumArtist, Album: e.Album,
			Title: e.Title, TrackNo: uint32(e.TrackNo), DiscNo: uint32(e.DiscNo),
			Year: uint32(e.Year), RecordingMbid: e.RecordingMBID,
			ScopeType: e.ScopeType, ScopeId: e.ScopeID, PinId: e.PinID,
		})
	}
	resp, err := d.client.ImportLibraryLegacy(ctx, req)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return nil, library.ErrOfflineLibraryUnavailable
		}
		return nil, err
	}
	out := make([]library.LegacyImportResult, 0, len(resp.GetResults()))
	for _, r := range resp.GetResults() {
		item := r.GetItem()
		res := library.LegacyImportResult{
			PinID: r.GetPinId(), Status: r.GetStatus(), AbsPath: r.GetAbsPath(), Error: r.GetError(),
		}
		if item != nil {
			res.ContentID = item.GetContentId()
			res.RelPath = item.GetRelPath()
			res.SizeBytes = int64(item.GetSizeBytes())
		}
		out = append(out, res)
	}
	return out, nil
}

func (d *daemonLegacyImporter) ResolveLibraryItem(ctx context.Context, contentID string) (*library.OfflineLibraryItem, error) {
	return newDaemonLibraryPinner(d.client).ResolveOfflineLibraryItem(ctx, contentID)
}

// libraryMigrationStats returns the local journal summary (works offline).
func (r *Router) libraryMigrationStats(ctx context.Context) library.MigrationStats {
	if r.libraryMigration == nil {
		return library.MigrationStats{}
	}
	stats, err := r.libraryMigration.Stats(ctx)
	if err != nil {
		return library.MigrationStats{}
	}
	return stats
}

// legacyMigrator builds a migrator for the current legacy offline directory.
func (r *Router) legacyMigrator() *library.LegacyMigrator {
	if r.libraryMigration == nil || r.offlineStore == nil {
		return nil
	}
	return library.NewLegacyMigrator(r.libraryMigration, r.offlineStore, r.effectiveOfflineDir(), &daemonLegacyImporter{client: r.daemonClient})
}

func (r *Router) libraryUnsupportedMessage() string {
	if r.daemonClient == nil {
		return daemon.FeatureDisabledMessage(daemon.FeatureLibrary)
	}
	st := r.daemonClient.Status()
	if !st.Connected {
		return "Connect to peerpolisd to use the unified content library."
	}
	return daemon.FeatureMessageForVersion(daemon.FeatureLibrary, st.Version)
}

// handleLibraryConfig returns daemon library config/stats plus local migration counts.
func (r *Router) handleLibraryConfig(ctx context.Context) []byte {
	migration := r.libraryMigrationStats(ctx)
	connected := r.daemonClient != nil && r.daemonClient.IsConnected()
	supported := connected && r.daemonClient.SupportsLibrary()
	out := map[string]any{
		"connected": connected, "supported": supported,
		"library_dir": "", "active_library_dir": "", "free_bytes": 0,
		"restart_required": false, "marker_state": "",
		"stats":       emptyLibraryStats(),
		"migration":   migrationPayload(migration),
		"legacy_root": legacyRootStatusPayload(r.legacyRootStatus()),
	}
	if !supported {
		out["message"] = r.libraryUnsupportedMessage()
		return EncodeOK(out)
	}
	cfg, err := r.daemonClient.GetLibraryConfig(ctx)
	if err != nil {
		out["supported"] = false
		out["message"] = r.libraryUnsupportedMessage()
		return EncodeOK(out)
	}
	stats, statsErr := r.daemonClient.GetLibraryStats(ctx)
	if statsErr != nil {
		out["stats"] = emptyLibraryStats()
	} else {
		out["stats"] = libraryStatsPayload(stats)
	}
	out["library_dir"] = cfg.GetLibraryDir()
	out["active_library_dir"] = cfg.GetActiveLibraryDir()
	out["free_bytes"] = cfg.GetFreeBytes()
	out["restart_required"] = cfg.GetRestartRequired()
	out["marker_state"] = cfg.GetMarkerState()
	return EncodeOK(out)
}

func emptyLibraryStats() map[string]any {
	return map[string]any{
		"items": 0, "bytes": 0, "dedupe_hits": 0, "duplicates_prevented_bytes": 0,
		"missing": 0, "pins_deliberate": 0, "pins_auto_cache": 0, "pins_prefetch": 0,
		"reference_leases": 0,
	}
}

func libraryStatsPayload(s *pbv1.GetLibraryStatsResponse) map[string]any {
	return map[string]any{
		"library_dir": s.GetLibraryDir(), "items": s.GetItems(), "bytes": s.GetBytes(),
		"dedupe_hits": s.GetDedupeHits(), "duplicates_prevented_bytes": s.GetDuplicatesPreventedBytes(),
		"missing": s.GetMissing(), "pins_deliberate": s.GetPinsDeliberate(),
		"pins_auto_cache": s.GetPinsAutoCache(), "pins_prefetch": s.GetPinsPrefetch(),
		"reference_leases": s.GetReferenceLeases(),
	}
}

func migrationPayload(st library.MigrationStats) map[string]any {
	return map[string]any{
		"total": st.Total, "pending": st.Pending, "imported": st.Imported,
		"duplicate": st.Duplicate, "verified": st.Verified, "deleted": st.Deleted,
		"failed": st.Failed, "complete": st.Complete,
	}
}

// handleLibrarySetConfig persists a new daemon library root (restart-only).
func (r *Router) handleLibrarySetConfig(ctx context.Context, reqJSON []byte) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
	}
	var req librarySetConfigRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.setConfig request."))
	}
	dir := strings.TrimSpace(req.LibraryDir)
	if dir == "" || !filepath.IsAbs(dir) {
		return EncodeErrorCode("invalid_argument", errors.New("library_dir must be an absolute path."))
	}
	resp, err := r.daemonClient.SetLibraryConfig(ctx, dir)
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not change the library folder: %v", err))
	}
	cfg := resp.GetConfig()
	return EncodeOK(map[string]any{
		"persisted": resp.GetPersisted(), "restart_required": cfg.GetRestartRequired(),
		"library_dir": cfg.GetLibraryDir(), "active_library_dir": cfg.GetActiveLibraryDir(),
		"warnings": resp.GetWarnings(),
	})
}

// handleLibraryScan re-attaches moved files and reports daemon scan counts.
func (r *Router) handleLibraryScan(ctx context.Context, reqJSON []byte) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
	}
	var req libraryScanRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.scan request."))
		}
	}
	resp, err := r.daemonClient.ScanLibraryRoot(ctx, req.DryRun)
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not scan the library: %v", err))
	}
	// UI M27.1: a scan can reattach moved files. Re-observe the daemon state of
	// canonical pins before emitting the refresh event so the missing banner
	// clears as soon as the shell refetches offline.list.
	healthChecked, healthMissing := 0, 0
	if !req.DryRun {
		healthChecked, healthMissing = r.refreshOfflinePinLibraryHealth(ctx)
	}
	_ = r.Emit("library.updated", map[string]any{"action": "scan", "missing": resp.GetMissing()})
	return EncodeOK(map[string]any{
		"scanned": resp.GetScanned(), "reattached": resp.GetReattached(),
		"missing": resp.GetMissing(), "orphans": resp.GetOrphans(),
		"warnings": resp.GetWarnings(), "dry_run": req.DryRun,
		"pin_health_checked": healthChecked, "pin_health_missing": healthMissing,
	})
}

// handleLibraryPins lists daemon pins with their canonical paths.
func (r *Router) handleLibraryPins(ctx context.Context, reqJSON []byte) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
	}
	var req libraryPinsRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.pins request."))
		}
	}
	limit := uint32(req.Limit)
	if limit == 0 || limit > 500 {
		limit = 200
	}
	resp, err := r.daemonClient.ListLibraryPins(ctx, strings.TrimSpace(req.PinKind), "", limit)
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not list library pins: %v", err))
	}
	pins := make([]map[string]any, 0, len(resp.GetPins()))
	for _, p := range resp.GetPins() {
		row := map[string]any{
			"pin_id": p.GetPinId(), "content_id": p.GetContentId(), "pin_kind": p.GetPinKind(),
			"scope_type": p.GetScopeType(), "scope_id": p.GetScopeId(),
			"expires_at": p.GetExpiresAt(), "created_at": p.GetCreatedAt(),
			"state": "", "rel_path": "", "abs_path": "", "size_bytes": 0,
			"title": "", "artist": "", "album": "", "track_no": 0,
		}
		if item := p.GetItem(); item != nil {
			row["state"] = item.GetState()
			row["rel_path"] = item.GetRelPath()
			row["size_bytes"] = item.GetSizeBytes()
			row["title"] = item.GetTitle()
			row["artist"] = item.GetArtist()
			row["album"] = item.GetAlbum()
			row["track_no"] = item.GetTrackNo()
			row["disc_no"] = item.GetDiscNo()
			row["year"] = item.GetYear()
			row["shared"] = item.GetShared()
			if item.GetRelPath() != "" {
				row["library_rel_path"] = item.GetRelPath()
			}
		}
		pins = append(pins, row)
	}
	return EncodeOK(map[string]any{"pins": pins, "next_cursor": resp.GetNextCursor()})
}

// handleLibraryResolve resolves a content id or pieces_root to a canonical path.
func (r *Router) handleLibraryResolve(ctx context.Context, reqJSON []byte) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
	}
	var req libraryResolveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.resolve request."))
	}
	key := &pbv1.LibraryKey{ContentId: strings.TrimSpace(req.ContentID)}
	if raw := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.PiecesRoot)), "sha256:"); raw != "" {
		decoded, derr := hex.DecodeString(raw)
		if derr != nil {
			return EncodeErrorCode("invalid_argument", errors.New("pieces_root must be 64 hex characters."))
		}
		key.PiecesRoot = decoded
	}
	if key.GetContentId() == "" && len(key.GetPiecesRoot()) == 0 {
		return EncodeErrorCode("invalid_argument", errors.New("content_id or pieces_root is required."))
	}
	resp, err := r.daemonClient.ResolveLibraryPath(ctx, key)
	if err != nil {
		return EncodeErrorCode("daemon_error", fmt.Errorf("Could not resolve the library path: %v", err))
	}
	out := map[string]any{"found": resp.GetFound(), "abs_path": resp.GetAbsPath(), "state": ""}
	if item := resp.GetItem(); item != nil {
		out["state"] = item.GetState()
		out["item"] = map[string]any{
			"item_id": item.GetItemId(), "content_id": item.GetContentId(),
			"rel_path": item.GetRelPath(), "size_bytes": item.GetSizeBytes(),
			"mime_type": item.GetMimeType(), "artist": item.GetArtist(),
			"album_artist": item.GetAlbumArtist(), "album": item.GetAlbum(),
			"title": item.GetTitle(), "track_no": item.GetTrackNo(),
			"disc_no": item.GetDiscNo(), "year": item.GetYear(),
			"origin": item.GetOrigin(), "state": item.GetState(), "shared": item.GetShared(),
		}
	}
	return EncodeOK(out)
}

// handleLibraryImportLegacy imports one batch of legacy offline files.
func (r *Router) handleLibraryImportLegacy(ctx context.Context, reqJSON []byte) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
	}
	var req libraryImportRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.importLegacy request."))
		}
	}
	migrator := r.legacyMigrator()
	if migrator == nil {
		return EncodeErrorCode("internal", errors.New("Legacy migration is not initialized."))
	}
	if _, err := migrator.Scan(ctx); err != nil {
		return EncodeErrorCode("store_error", fmt.Errorf("Could not scan legacy files: %v", err))
	}
	res, err := migrator.ImportBatch(ctx, req.BatchSize)
	if err != nil {
		if errors.Is(err, library.ErrOfflineLibraryUnavailable) {
			return EncodeErrorCode("unsupported", errors.New(r.libraryUnsupportedMessage()))
		}
		return EncodeErrorCode("daemon_error", fmt.Errorf("Legacy import failed: %v", err))
	}
	stats := r.libraryMigrationStats(ctx)
	_ = r.Emit("library.migration", migrationPayload(stats))
	return EncodeOK(map[string]any{
		"processed": res.Processed, "imported": res.Imported, "duplicate": res.Duplicate,
		"rejected": res.Rejected, "failed": res.Failed, "remaining": res.Remaining,
		"migration": migrationPayload(stats),
	})
}

// handleLibraryCleanupLegacy deletes local duplicates only after verification.
func (r *Router) handleLibraryCleanupLegacy(_ context.Context, reqJSON []byte) []byte {
	var req libraryCleanupRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.cleanupLegacy request."))
	}
	if !req.Confirm {
		return EncodeErrorCode("confirm_required", errors.New("Confirm deleting verified local duplicates."))
	}
	migrator := r.legacyMigrator()
	if migrator == nil {
		return EncodeErrorCode("internal", errors.New("Legacy migration is not initialized."))
	}
	res, err := migrator.Cleanup(r.ctxOrBackground(), true)
	if err != nil {
		return EncodeErrorCode("store_error", fmt.Errorf("Legacy cleanup failed: %v", err))
	}
	stats := r.libraryMigrationStats(r.ctxOrBackground())
	_ = r.Emit("library.migration", migrationPayload(stats))
	return EncodeOK(map[string]any{
		"deleted": res.Deleted, "skipped": res.Skipped, "failed": res.Failed,
		"remaining": res.Remaining, "migration": migrationPayload(stats),
	})
}

// handleLibraryMigrationStatus reports the local legacy-import journal.
func (r *Router) handleLibraryMigrationStatus(ctx context.Context) []byte {
	return EncodeOK(map[string]any{"migration": migrationPayload(r.libraryMigrationStats(ctx))})
}

// ctxOrBackground returns the router lifetime context or a background context
// (handlers that do not receive one).
func (r *Router) ctxOrBackground() context.Context {
	if r != nil && r.ctx != nil {
		return r.ctx
	}
	return context.Background()
}
