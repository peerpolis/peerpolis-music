package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	Tier0SyncSchemaVersion = 1
	Tier0SyncManifestKind  = "peerpolis-music-tier0-sync"
	DefaultSelfGroupName   = "My Devices (Tier 0)"

	TombstoneLikedSong      = "liked_song"
	TombstonePlaylist       = "playlist"
	TombstonePlaylistTrack  = "playlist_track"
	TombstoneSavedAlbum     = "saved_album"
	TombstoneFollowedArtist = "followed_artist"
)

// TombstoneRecord captures a deletion timestamp for CRDT conflict-free library merging.
type TombstoneRecord struct {
	EntityType    string `json:"entity_type"`
	EntityKey     string `json:"entity_key"`
	DeletedAtUnix int64  `json:"deleted_at_unix"`
	DeviceID      string `json:"device_id,omitempty"`
}

// Tier0SyncIndex is the root manifest written to tier0-sync/index.json.
type Tier0SyncIndex struct {
	SchemaVersion  int      `json:"schema_version"`
	Kind           string   `json:"kind"`
	DeviceID       string   `json:"device_id"`
	UserID         string   `json:"user_id,omitempty"`
	ExportedAtUnix int64    `json:"exported_at_unix"`
	ContentDigest  string   `json:"content_digest"`
	PlaylistFiles  []string `json:"playlist_files"`
}

// Tier0PlaylistFile is the deterministic JSON manifest for one playlist inside tier0-sync/playlists/.
type Tier0PlaylistFile struct {
	SchemaVersion int             `json:"schema_version"`
	Playlist      PlaylistSummary `json:"playlist"`
	Tracks        []PlaylistTrack `json:"tracks"`
}

// Tier0SyncSnapshot represents a complete exported or imported Tier 0 library state.
type Tier0SyncSnapshot struct {
	Index           Tier0SyncIndex      `json:"index"`
	LikedSongs      []LikedSong         `json:"liked_songs"`
	SavedAlbums     []SavedAlbum        `json:"saved_albums"`
	FollowedArtists []FollowedArtist    `json:"followed_artists"`
	Playlists       []Tier0PlaylistFile `json:"playlists"`
	Tombstones      []TombstoneRecord   `json:"tombstones"`
}

// Tier0MergeStats summarizes changes applied while merging remote Tier 0 manifests.
type Tier0MergeStats struct {
	FilesImported       int `json:"files_imported"`
	LikedMerged         int `json:"liked_merged"`
	PlaylistsMerged     int `json:"playlists_merged"`
	SavedAlbumsMerged   int `json:"saved_albums_merged"`
	FollowedMerged      int `json:"followed_merged"`
	TombstonesMerged    int `json:"tombstones_merged"`
	TotalChangesApplied int `json:"total_changes_applied"`
}

// Tier0SyncStatus describes persisted and live Tier 0 sync status for UI display.
type Tier0SyncStatus struct {
	DeviceID            string `json:"device_id"`
	SyncDir             string `json:"sync_dir"`
	SelfGroupID         string `json:"self_group_id,omitempty"`
	SelfGroupName       string `json:"self_group_name,omitempty"`
	MountID             string `json:"mount_id,omitempty"`
	SwarmVisibility     string `json:"swarm_visibility"`
	DaemonConnected     bool   `json:"daemon_connected"`
	LastSyncAtUnix      int64  `json:"last_sync_at_unix"`
	LastExportDigest    string `json:"last_export_digest,omitempty"`
	LastImportedFiles   int    `json:"last_imported_files"`
	LastMergedChanges   int    `json:"last_merged_changes"`
	LastError           string `json:"last_error,omitempty"`
	LikedCount          int    `json:"liked_count"`
	PlaylistCount       int    `json:"playlist_count"`
	SavedAlbumCount     int    `json:"saved_album_count"`
	FollowedArtistCount int    `json:"followed_artist_count"`
	Deferred            bool   `json:"deferred,omitempty"`
	DeferReason         string `json:"defer_reason,omitempty"`
}

// Tier0SyncResult is returned by library.sync.run.
type Tier0SyncResult struct {
	Status       Tier0SyncStatus `json:"status"`
	Exported     bool            `json:"exported"`
	Mounted      bool            `json:"mounted"`
	CreatedGroup bool            `json:"created_group"`
	Merge        Tier0MergeStats `json:"merge"`
	Deferred     bool            `json:"deferred,omitempty"`
	DeferReason  string          `json:"defer_reason,omitempty"`
	Warning      string          `json:"warning,omitempty"`
}

// ShareablePlaylistManifest describes a standalone exported playlist ready to share in a Group or Channel.
type ShareablePlaylistManifest struct {
	Playlist     PlaylistSummary `json:"playlist"`
	Directory    string          `json:"directory"`
	ManifestPath string          `json:"manifest_path"`
	TrackCount   int             `json:"track_count"`
}

// Tier0DaemonClient defines the narrow peerpolisd gRPC surface used by Tier0SyncManager.
type Tier0DaemonClient interface {
	IsConnected() bool
	Status() daemon.DaemonStatus
	ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error)
	CreateGroup(ctx context.Context, req *pbv1.CreateGroupRequest) (*pbv1.CreateGroupResponse, error)
	ListShareMounts(ctx context.Context, groupID string) (*pbv1.ListSharesResponse, error)
	AddShareMount(ctx context.Context, req *pbv1.AddShareRequest) (*pbv1.AddShareResponse, error)
	Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error)
	DownloadContent(ctx context.Context, req *pbv1.DownloadContentRequest) (*pbv1.DownloadContentResponse, error)
}

// Tier0SyncManager coordinates deterministic export, strict GROUP_TIER_SELF mounting,
// and conflict-free cross-device merging of personal library state.
type Tier0SyncManager struct {
	mu            sync.Mutex
	store         *LibraryStore
	daemon        Tier0DaemonClient
	syncDir       string
	remoteWorkDir string
	deviceID      string
	now           func() time.Time
	policyFn      func() config.NetworkPolicyDecision
}

// NewTier0SyncManager constructs a Tier 0 Self-Group library sync manager.
func NewTier0SyncManager(store *LibraryStore, daemonClient Tier0DaemonClient, syncDir, remoteWorkDir string) *Tier0SyncManager {
	return &Tier0SyncManager{
		store:         store,
		daemon:        daemonClient,
		syncDir:       filepath.Clean(strings.TrimSpace(syncDir)),
		remoteWorkDir: filepath.Clean(strings.TrimSpace(remoteWorkDir)),
		now:           func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic testing.
func (m *Tier0SyncManager) WithClock(fn func() time.Time) *Tier0SyncManager {
	if fn != nil {
		m.now = fn
	}
	return m
}

// WithDeviceID pins an explicit device_id (primarily for deterministic multi-device tests).
func (m *Tier0SyncManager) WithDeviceID(deviceID string) *Tier0SyncManager {
	m.deviceID = strings.TrimSpace(deviceID)
	return m
}

// WithNetworkPolicy attaches a runtime network policy evaluator so Tier 0 sync
// can defer cleanly on metered, non-charging, or offline states unless forced.
func (m *Tier0SyncManager) WithNetworkPolicy(fn func() config.NetworkPolicyDecision) *Tier0SyncManager {
	m.mu.Lock()
	m.policyFn = fn
	m.mu.Unlock()
	return m
}

// ValidateTier0Target strictly enforces that Tier 0 personal library sync is ONLY ever mounted
// onto a GROUP_TIER_SELF group with SWARM_VISIBILITY_ISOLATED and zero public bridge.
func ValidateTier0Target(group *pbv1.GroupSummary, vis pbv1.SwarmVisibility) error {
	if group == nil {
		return errors.New("tier 0 sync requires a valid GROUP_TIER_SELF group")
	}
	if strings.TrimSpace(group.GetGroupId()) == "" {
		return errors.New("tier 0 sync target group_id must not be empty")
	}
	if group.GetTier() != pbv1.GroupTier_GROUP_TIER_SELF {
		return fmt.Errorf("tier 0 sync refuses non-self group %q (tier=%s): personal library sync is restricted strictly to GROUP_TIER_SELF",
			group.GetGroupId(), daemon.FormatGroupTier(group.GetTier()))
	}
	if group.GetAllowPublicSwarmBridge() {
		return fmt.Errorf("tier 0 sync refuses group %q with allow_public_swarm_bridge=true", group.GetGroupId())
	}
	if vis != pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED {
		return fmt.Errorf("tier 0 sync refuses visibility %s: must be SWARM_VISIBILITY_ISOLATED", daemon.FormatSwarmVisibility(vis))
	}
	return nil
}

// Status returns the current persisted and live Tier 0 sync status.
func (m *Tier0SyncManager) Status(ctx context.Context) (Tier0SyncStatus, error) {
	ctx = defaultCtx(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadStatusLocked(ctx)
}

// ExportLocalSnapshot writes canonical deterministic JSON files into syncDir and returns the snapshot.
func (m *Tier0SyncManager) ExportLocalSnapshot(ctx context.Context) (*Tier0SyncSnapshot, error) {
	ctx = defaultCtx(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exportLocalSnapshotLocked(ctx)
}

// MergeSnapshotDirectory imports and conflict-free merges a remote Tier 0 snapshot directory into SQLite.
func (m *Tier0SyncManager) MergeSnapshotDirectory(ctx context.Context, remoteDir string) (Tier0MergeStats, error) {
	ctx = defaultCtx(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mergeSnapshotDirectoryLocked(ctx, remoteDir)
}

// MountToSelfGroup validates group + visibility and mounts syncDir strictly as SWARM_VISIBILITY_ISOLATED.
func (m *Tier0SyncManager) MountToSelfGroup(ctx context.Context, group *pbv1.GroupSummary, vis pbv1.SwarmVisibility) (*pbv1.AddShareResponse, error) {
	ctx = defaultCtx(ctx)
	if err := ValidateTier0Target(group, vis); err != nil {
		return nil, err
	}
	if m.daemon == nil || !m.daemon.IsConnected() {
		return nil, daemon.ErrNotConnected
	}
	if m.syncDir == "" || m.syncDir == "." {
		return nil, errors.New("tier 0 sync directory is not configured")
	}
	if err := os.MkdirAll(m.syncDir, 0o755); err != nil {
		return nil, fmt.Errorf("ensure tier0 sync dir: %w", err)
	}
	return m.daemon.AddShareMount(ctx, &pbv1.AddShareRequest{
		GroupId:              group.GetGroupId(),
		LocalPath:            m.syncDir,
		Title:                "PeerPolis Music Tier 0 Library Sync",
		SwarmVisibility:      pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
		PublicTrackers:       nil,
		GenerateHybrid:       false,
		RequestProactiveSeed: false,
	})
}

// RunSync performs a complete Tier 0 bidirectional sync cycle respecting network policy.
func (m *Tier0SyncManager) RunSync(ctx context.Context) (Tier0SyncResult, error) {
	return m.RunSyncWithOptions(ctx, false)
}

// RunSyncWithOptions performs a Tier 0 bidirectional sync cycle. When force is false,
// sync defers cleanly with a descriptive reason if blocked by active NetworkPolicy.
func (m *Tier0SyncManager) RunSyncWithOptions(ctx context.Context, force bool) (Tier0SyncResult, error) {
	ctx = defaultCtx(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.store == nil || m.store.db == nil {
		return Tier0SyncResult{}, errors.New("library store is not initialized")
	}
	if m.syncDir == "" || m.syncDir == "." {
		return Tier0SyncResult{}, errors.New("tier 0 sync directory is not configured")
	}

	state, err := m.loadStatusLocked(ctx)
	if err != nil {
		return Tier0SyncResult{}, err
	}

	if !force && m.policyFn != nil {
		dec := m.policyFn()
		if !dec.Tier0SyncAllowed {
			state.Deferred = true
			state.DeferReason = dec.Tier0SyncDeferReason
			var warning string
			switch dec.Tier0SyncDeferReason {
			case config.DeferReasonMetered:
				warning = "Tier 0 sync deferred: metered network (Wi-Fi-only sync is enabled)."
			case config.DeferReasonNotCharging:
				warning = "Tier 0 sync deferred: device is not charging (charging-only sync is enabled)."
			case config.DeferReasonOffline:
				warning = "Tier 0 sync deferred: offline mode is active."
			default:
				warning = "Tier 0 sync deferred by network policy."
			}
			return Tier0SyncResult{
				Status:      state,
				Deferred:    true,
				DeferReason: dec.Tier0SyncDeferReason,
				Warning:     warning,
			}, nil
		}
	}

	snap, err := m.exportLocalSnapshotLocked(ctx)
	if err != nil {
		state.LastError = err.Error()
		_ = m.saveStateLocked(ctx, state)
		return Tier0SyncResult{Status: state}, fmt.Errorf("export local tier0 snapshot: %w", err)
	}

	result := Tier0SyncResult{
		Exported: true,
	}
	state.LastExportDigest = snap.Index.ContentDigest
	state.SyncDir = m.syncDir
	state.LastError = ""

	if m.daemon == nil || !m.daemon.IsConnected() {
		state.DaemonConnected = false
		state.LastSyncAtUnix = m.now().UTC().Unix()
		_ = m.saveStateLocked(ctx, state)
		refreshed, _ := m.loadStatusLocked(ctx)
		result.Status = refreshed
		result.Warning = "peerpolisd is offline; exported local Tier 0 sync manifests to disk and will mount on next connection."
		return result, nil
	}

	state.DaemonConnected = true
	selfGroup, created, err := m.ensureSelfGroupLocked(ctx)
	if err != nil {
		state.LastError = err.Error()
		_ = m.saveStateLocked(ctx, state)
		return Tier0SyncResult{Status: state, Exported: true}, fmt.Errorf("locate/create GROUP_TIER_SELF: %w", err)
	}
	if err := ValidateTier0Target(selfGroup, pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED); err != nil {
		state.LastError = err.Error()
		_ = m.saveStateLocked(ctx, state)
		return Tier0SyncResult{Status: state, Exported: true}, err
	}
	result.CreatedGroup = created
	state.SelfGroupID = selfGroup.GetGroupId()
	state.SelfGroupName = selfGroup.GetName()

	// Pull and merge remote manifests from other devices in the user's GROUP_TIER_SELF group.
	mergeStats, pullWarn := m.pullAndMergeRemoteManifestsLocked(ctx, selfGroup.GetGroupId())
	result.Merge = mergeStats
	if pullWarn != "" {
		result.Warning = pullWarn
	}

	// Re-export if remote changes were merged so our local mount publishes the converged state.
	if mergeStats.TotalChangesApplied > 0 {
		if updatedSnap, expErr := m.exportLocalSnapshotLocked(ctx); expErr == nil {
			state.LastExportDigest = updatedSnap.Index.ContentDigest
		}
	}

	// Mount syncDir strictly onto GROUP_TIER_SELF with SWARM_VISIBILITY_ISOLATED.
	addResp, err := m.daemon.AddShareMount(ctx, &pbv1.AddShareRequest{
		GroupId:              selfGroup.GetGroupId(),
		LocalPath:            m.syncDir,
		Title:                "PeerPolis Music Tier 0 Library Sync",
		SwarmVisibility:      pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
		PublicTrackers:       nil,
		GenerateHybrid:       false,
		RequestProactiveSeed: false,
	})
	if err != nil {
		state.LastError = err.Error()
		_ = m.saveStateLocked(ctx, state)
		return Tier0SyncResult{Status: state, Exported: true, Merge: mergeStats}, fmt.Errorf("mount tier0 sync directory: %w", err)
	}
	result.Mounted = true
	if addResp != nil && addResp.GetMount() != nil {
		state.MountID = addResp.GetMount().GetMountId()
	}

	state.LastSyncAtUnix = m.now().UTC().Unix()
	state.LastImportedFiles = mergeStats.FilesImported
	state.LastMergedChanges = mergeStats.TotalChangesApplied
	state.LastError = ""
	if err := m.saveStateLocked(ctx, state); err != nil {
		return Tier0SyncResult{Status: state, Exported: true, Mounted: true, Merge: mergeStats}, err
	}

	refreshed, err := m.loadStatusLocked(ctx)
	if err != nil {
		return Tier0SyncResult{Status: state, Exported: true, Mounted: true, Merge: mergeStats}, nil
	}
	result.Status = refreshed
	return result, nil
}

// ExportShareablePlaylistManifest writes a single playlist as a clean, standalone JSON manifest
// inside its own directory under outBaseDir so it can be mounted to a Group or published to a Channel.
func (s *LibraryStore) ExportShareablePlaylistManifest(ctx context.Context, playlistID, outBaseDir string) (ShareablePlaylistManifest, error) {
	ctx = defaultCtx(ctx)
	if strings.TrimSpace(outBaseDir) == "" {
		return ShareablePlaylistManifest{}, errors.New("shared playlists base directory must not be empty")
	}

	playlist, err := s.GetPlaylist(ctx, playlistID)
	if err != nil {
		return ShareablePlaylistManifest{}, err
	}
	tracks, err := s.GetPlaylistTracks(ctx, playlistID)
	if err != nil {
		return ShareablePlaylistManifest{}, err
	}

	shortID := playlist.ID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	dirName := fmt.Sprintf("%s-%s", sanitizeFilename(playlist.Name), sanitizeFilename(shortID))
	targetDir := filepath.Join(filepath.Clean(outBaseDir), dirName)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return ShareablePlaylistManifest{}, fmt.Errorf("create shared playlist dir: %w", err)
	}

	doc := struct {
		SchemaVersion  int             `json:"schema_version"`
		Kind           string          `json:"kind"`
		ExportedAtUnix int64           `json:"exported_at_unix"`
		Playlist       PlaylistSummary `json:"playlist"`
		Tracks         []PlaylistTrack `json:"tracks"`
	}{
		SchemaVersion:  Tier0SyncSchemaVersion,
		Kind:           "peerpolis-music-playlist",
		ExportedAtUnix: s.now().UTC().Unix(),
		Playlist:       playlist,
		Tracks:         tracks,
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return ShareablePlaylistManifest{}, fmt.Errorf("marshal shareable playlist manifest: %w", err)
	}
	encoded = append(encoded, '\n')

	manifestPath := filepath.Join(targetDir, "playlist.json")
	if err := writeFileAtomic(manifestPath, encoded); err != nil {
		return ShareablePlaylistManifest{}, fmt.Errorf("write shareable playlist manifest: %w", err)
	}

	return ShareablePlaylistManifest{
		Playlist:     playlist,
		Directory:    targetDir,
		ManifestPath: manifestPath,
		TrackCount:   len(tracks),
	}, nil
}

func (m *Tier0SyncManager) ensureSelfGroupLocked(ctx context.Context) (*pbv1.GroupSummary, bool, error) {
	groups, err := m.daemon.ListGroups(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, g := range groups {
		if g != nil && g.GetTier() == pbv1.GroupTier_GROUP_TIER_SELF {
			return g, false, nil
		}
	}
	createdResp, err := m.daemon.CreateGroup(ctx, &pbv1.CreateGroupRequest{
		Name:                   DefaultSelfGroupName,
		Tier:                   pbv1.GroupTier_GROUP_TIER_SELF,
		LocalPoolCapBytes:      0,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	})
	if err != nil {
		return nil, false, err
	}
	if createdResp == nil || createdResp.GetGroup() == nil {
		return nil, false, errors.New("peerpolisd returned empty CreateGroup response for Tier 0 Self-Group")
	}
	return createdResp.GetGroup(), true, nil
}

func (m *Tier0SyncManager) pullAndMergeRemoteManifestsLocked(ctx context.Context, selfGroupID string) (Tier0MergeStats, string) {
	var totalStats Tier0MergeStats
	if m.daemon == nil || !m.daemon.IsConnected() {
		return totalStats, ""
	}

	sharesResp, err := m.daemon.ListShareMounts(ctx, selfGroupID)
	if err != nil || sharesResp == nil {
		return totalStats, ""
	}

	localHashes := make(map[string]struct{})
	for _, mt := range sharesResp.GetMounts() {
		if mt == nil {
			continue
		}
		if filepath.Clean(mt.GetLocalPath()) == filepath.Clean(m.syncDir) && mt.GetInfoHashV2Hex() != "" {
			localHashes[strings.ToLower(strings.TrimSpace(mt.GetInfoHashV2Hex()))] = struct{}{}
		}
	}

	candidateHashes := make(map[string]struct{})
	for _, mf := range sharesResp.GetManifests() {
		if mf == nil {
			continue
		}
		ih := strings.ToLower(strings.TrimSpace(mf.GetInfoHashV2Hex()))
		if ih == "" {
			continue
		}
		if _, isLocal := localHashes[ih]; isLocal {
			continue
		}
		candidateHashes[ih] = struct{}{}
	}

	// Also check FTS5 catalog in selfGroupID for index.json hits published by sibling devices.
	if hits, sErr := m.daemon.Search(ctx, &pbv1.SearchRequest{
		Query:    "index.json",
		GroupIds: []string{selfGroupID},
		Limit:    25,
	}); sErr == nil {
		for _, h := range hits {
			if h == nil {
				continue
			}
			ih := strings.ToLower(strings.TrimSpace(h.GetInfoHashV2Hex()))
			if ih == "" {
				continue
			}
			if _, isLocal := localHashes[ih]; isLocal {
				continue
			}
			candidateHashes[ih] = struct{}{}
		}
	}

	if len(candidateHashes) == 0 {
		return totalStats, ""
	}

	workRoot := m.remoteWorkDir
	if workRoot == "" || workRoot == "." {
		workRoot = filepath.Join(os.TempDir(), "peerpolis-music-tier0-remote")
	}

	sortedHashes := make([]string, 0, len(candidateHashes))
	for ih := range candidateHashes {
		sortedHashes = append(sortedHashes, ih)
	}
	sort.Strings(sortedHashes)

	var warnings []string
	for _, ih := range sortedHashes {
		destDir := filepath.Join(workRoot, sanitizeFilename(ih))
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			warnings = append(warnings, fmt.Sprintf("prepare remote staging dir: %v", err))
			continue
		}
		if _, err := m.daemon.DownloadContent(ctx, &pbv1.DownloadContentRequest{
			GroupId:       selfGroupID,
			InfoHashV2Hex: ih,
			DestDir:       destDir,
			Wait:          true,
		}); err != nil {
			warnings = append(warnings, fmt.Sprintf("download remote Tier 0 manifest %s: %v", shortHash(ih), err))
			continue
		}

		snapshotRoots := findTier0SnapshotDirs(destDir)
		for _, root := range snapshotRoots {
			stats, mergeErr := m.mergeSnapshotDirectoryLocked(ctx, root)
			if mergeErr != nil {
				warnings = append(warnings, fmt.Sprintf("merge remote snapshot %s: %v", shortHash(ih), mergeErr))
				continue
			}
			totalStats.FilesImported += stats.FilesImported
			totalStats.LikedMerged += stats.LikedMerged
			totalStats.PlaylistsMerged += stats.PlaylistsMerged
			totalStats.SavedAlbumsMerged += stats.SavedAlbumsMerged
			totalStats.FollowedMerged += stats.FollowedMerged
			totalStats.TombstonesMerged += stats.TombstonesMerged
			totalStats.TotalChangesApplied += stats.TotalChangesApplied
		}
	}

	return totalStats, strings.Join(warnings, "; ")
}

func (m *Tier0SyncManager) resolveDeviceIDLocked(ctx context.Context) (string, string, error) {
	var userID string
	if m.daemon != nil {
		st := m.daemon.Status()
		userID = strings.TrimSpace(st.UserID)
		if m.deviceID == "" && strings.TrimSpace(st.NodePeerID) != "" {
			m.deviceID = strings.TrimSpace(st.NodePeerID)
		}
	}

	if m.deviceID != "" {
		return m.deviceID, userID, nil
	}

	var storedID string
	err := m.store.db.SQL().QueryRowContext(ctx, `SELECT device_id FROM tier0_sync_state WHERE id = 1`).Scan(&storedID)
	if err == nil && strings.TrimSpace(storedID) != "" {
		m.deviceID = strings.TrimSpace(storedID)
		return m.deviceID, userID, nil
	}

	host, _ := os.Hostname()
	host = sanitizeFilename(host)
	if host == "" || host == "playlist" {
		host = "device"
	}
	m.deviceID = fmt.Sprintf("%s-%s", host, newUUID()[:8])
	return m.deviceID, userID, nil
}

func (m *Tier0SyncManager) loadStatusLocked(ctx context.Context) (Tier0SyncStatus, error) {
	deviceID, _, err := m.resolveDeviceIDLocked(ctx)
	if err != nil {
		return Tier0SyncStatus{}, err
	}

	st := Tier0SyncStatus{
		DeviceID:        deviceID,
		SyncDir:         m.syncDir,
		SwarmVisibility: "ISOLATED",
		DaemonConnected: m.daemon != nil && m.daemon.IsConnected(),
	}

	var (
		dbDeviceID string
		dbSyncDir  string
	)
	rowErr := m.store.db.SQL().QueryRowContext(ctx,
		`SELECT device_id, self_group_id, self_group_name, mount_id, sync_dir,
		        last_sync_at_unix, last_export_digest, last_imported_files, last_merged_changes, last_error
		 FROM tier0_sync_state WHERE id = 1`,
	).Scan(
		&dbDeviceID, &st.SelfGroupID, &st.SelfGroupName, &st.MountID, &dbSyncDir,
		&st.LastSyncAtUnix, &st.LastExportDigest, &st.LastImportedFiles, &st.LastMergedChanges, &st.LastError,
	)
	if rowErr != nil && !errors.Is(rowErr, sql.ErrNoRows) {
		return Tier0SyncStatus{}, fmt.Errorf("read tier0 sync state: %w", rowErr)
	}
	if strings.TrimSpace(dbDeviceID) != "" && m.deviceID == "" {
		st.DeviceID = strings.TrimSpace(dbDeviceID)
	}
	if st.SyncDir == "" && strings.TrimSpace(dbSyncDir) != "" {
		st.SyncDir = strings.TrimSpace(dbSyncDir)
	}

	_ = m.store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM liked_songs`).Scan(&st.LikedCount)
	_ = m.store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM playlists`).Scan(&st.PlaylistCount)
	_ = m.store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM saved_albums`).Scan(&st.SavedAlbumCount)
	_ = m.store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM followed_artists`).Scan(&st.FollowedArtistCount)

	if m.policyFn != nil {
		dec := m.policyFn()
		if !dec.Tier0SyncAllowed {
			st.Deferred = true
			st.DeferReason = dec.Tier0SyncDeferReason
		}
	}

	return st, nil
}

func (m *Tier0SyncManager) saveStateLocked(ctx context.Context, st Tier0SyncStatus) error {
	_, err := m.store.db.SQL().ExecContext(ctx,
		`INSERT INTO tier0_sync_state (
			id, device_id, self_group_id, self_group_name, mount_id, sync_dir,
			last_sync_at_unix, last_export_digest, last_imported_files, last_merged_changes, last_error
		) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			device_id = excluded.device_id,
			self_group_id = excluded.self_group_id,
			self_group_name = excluded.self_group_name,
			mount_id = excluded.mount_id,
			sync_dir = excluded.sync_dir,
			last_sync_at_unix = excluded.last_sync_at_unix,
			last_export_digest = excluded.last_export_digest,
			last_imported_files = excluded.last_imported_files,
			last_merged_changes = excluded.last_merged_changes,
			last_error = excluded.last_error`,
		st.DeviceID, st.SelfGroupID, st.SelfGroupName, st.MountID, st.SyncDir,
		st.LastSyncAtUnix, st.LastExportDigest, st.LastImportedFiles, st.LastMergedChanges, st.LastError,
	)
	if err != nil {
		return fmt.Errorf("persist tier0 sync state: %w", err)
	}
	return nil
}

func (m *Tier0SyncManager) exportLocalSnapshotLocked(ctx context.Context) (*Tier0SyncSnapshot, error) {
	if m.syncDir == "" || m.syncDir == "." {
		return nil, errors.New("tier 0 sync directory must not be empty")
	}
	playlistsDir := filepath.Join(m.syncDir, "playlists")
	if err := os.MkdirAll(playlistsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tier0 sync playlists dir: %w", err)
	}

	deviceID, userID, err := m.resolveDeviceIDLocked(ctx)
	if err != nil {
		return nil, err
	}

	liked, err := m.store.listAllLikedSongs(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(liked, func(i, j int) bool { return liked[i].TrackKey < liked[j].TrackKey })

	albums, err := m.store.ListSavedAlbums(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(albums, func(i, j int) bool { return albums[i].AlbumKey < albums[j].AlbumKey })

	artists, err := m.store.ListFollowedArtists(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(artists, func(i, j int) bool { return artists[i].ArtistKey < artists[j].ArtistKey })

	playlists, err := m.store.ListPlaylists(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(playlists, func(i, j int) bool { return playlists[i].ID < playlists[j].ID })

	plFiles := make([]Tier0PlaylistFile, 0, len(playlists))
	plRelPaths := make([]string, 0, len(playlists))
	validPlFileNames := make(map[string]struct{}, len(playlists))

	digestHasher := sha256.New()

	likedBytes, err := marshalCanonicalJSON(liked)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(m.syncDir, "liked_songs.json"), likedBytes); err != nil {
		return nil, err
	}
	digestHasher.Write([]byte("liked_songs.json\n"))
	digestHasher.Write(likedBytes)

	albumsBytes, err := marshalCanonicalJSON(albums)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(m.syncDir, "saved_albums.json"), albumsBytes); err != nil {
		return nil, err
	}
	digestHasher.Write([]byte("saved_albums.json\n"))
	digestHasher.Write(albumsBytes)

	artistsBytes, err := marshalCanonicalJSON(artists)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(m.syncDir, "followed_artists.json"), artistsBytes); err != nil {
		return nil, err
	}
	digestHasher.Write([]byte("followed_artists.json\n"))
	digestHasher.Write(artistsBytes)

	for _, pl := range playlists {
		tracks, err := m.store.GetPlaylistTracks(ctx, pl.ID)
		if err != nil {
			return nil, err
		}
		// Zero local autoincrement entry_id in exported files so exports are deterministic across devices.
		normTracks := make([]PlaylistTrack, len(tracks))
		for i, tr := range tracks {
			tr.EntryID = 0
			tr.Position = i
			normTracks[i] = tr
		}
		plDoc := Tier0PlaylistFile{
			SchemaVersion: Tier0SyncSchemaVersion,
			Playlist:      pl,
			Tracks:        normTracks,
		}
		plBytes, err := marshalCanonicalJSON(plDoc)
		if err != nil {
			return nil, err
		}
		fileName := sanitizeFilename(pl.ID) + ".json"
		relPath := filepath.ToSlash(filepath.Join("playlists", fileName))
		if err := writeFileAtomic(filepath.Join(playlistsDir, fileName), plBytes); err != nil {
			return nil, err
		}
		validPlFileNames[fileName] = struct{}{}
		plRelPaths = append(plRelPaths, relPath)
		plFiles = append(plFiles, plDoc)

		digestHasher.Write([]byte(relPath + "\n"))
		digestHasher.Write(plBytes)
	}

	// Clean up stale playlist JSON files for playlists deleted locally.
	if entries, rdErr := os.ReadDir(playlistsDir); rdErr == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if _, ok := validPlFileNames[entry.Name()]; !ok {
				_ = os.Remove(filepath.Join(playlistsDir, entry.Name()))
			}
		}
	}

	tombstones, err := m.store.listTombstones(ctx)
	if err != nil {
		return nil, err
	}
	for i := range tombstones {
		if strings.TrimSpace(tombstones[i].DeviceID) == "" {
			tombstones[i].DeviceID = deviceID
		}
	}
	sort.Slice(tombstones, func(i, j int) bool {
		if tombstones[i].EntityType != tombstones[j].EntityType {
			return tombstones[i].EntityType < tombstones[j].EntityType
		}
		return tombstones[i].EntityKey < tombstones[j].EntityKey
	})
	tombBytes, err := marshalCanonicalJSON(tombstones)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(m.syncDir, "tombstones.json"), tombBytes); err != nil {
		return nil, err
	}
	digestHasher.Write([]byte("tombstones.json\n"))
	digestHasher.Write(tombBytes)

	contentDigest := hex.EncodeToString(digestHasher.Sum(nil))
	index := Tier0SyncIndex{
		SchemaVersion:  Tier0SyncSchemaVersion,
		Kind:           Tier0SyncManifestKind,
		DeviceID:       deviceID,
		UserID:         userID,
		ExportedAtUnix: m.now().UTC().Unix(),
		ContentDigest:  contentDigest,
		PlaylistFiles:  plRelPaths,
	}
	indexBytes, err := marshalCanonicalJSON(index)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(m.syncDir, "index.json"), indexBytes); err != nil {
		return nil, err
	}

	return &Tier0SyncSnapshot{
		Index:           index,
		LikedSongs:      liked,
		SavedAlbums:     albums,
		FollowedArtists: artists,
		Playlists:       plFiles,
		Tombstones:      tombstones,
	}, nil
}

func (m *Tier0SyncManager) mergeSnapshotDirectoryLocked(ctx context.Context, remoteDir string) (Tier0MergeStats, error) {
	snap, filesRead, err := ReadTier0SnapshotDirectory(remoteDir)
	if err != nil {
		return Tier0MergeStats{}, err
	}
	localDeviceID, _, err := m.resolveDeviceIDLocked(ctx)
	if err != nil {
		return Tier0MergeStats{}, err
	}
	// Skip self-originated snapshots.
	if snap.Index.DeviceID != "" && snap.Index.DeviceID == localDeviceID {
		return Tier0MergeStats{}, nil
	}

	stats, err := m.mergeSnapshotIntoStoreLocked(ctx, localDeviceID, snap)
	if err != nil {
		return Tier0MergeStats{}, err
	}
	stats.FilesImported = filesRead
	return stats, nil
}

// ReadTier0SnapshotDirectory reads and validates an exported Tier 0 sync directory from disk.
func ReadTier0SnapshotDirectory(dir string) (*Tier0SyncSnapshot, int, error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if cleanDir == "" || cleanDir == "." {
		return nil, 0, errors.New("remote tier0 snapshot directory must not be empty")
	}

	indexRaw, err := os.ReadFile(filepath.Join(cleanDir, "index.json"))
	if err != nil {
		return nil, 0, fmt.Errorf("read tier0 index.json: %w", err)
	}
	var idx Tier0SyncIndex
	if err := json.Unmarshal(indexRaw, &idx); err != nil {
		return nil, 0, fmt.Errorf("parse tier0 index.json: %w", err)
	}
	if idx.Kind != Tier0SyncManifestKind {
		return nil, 0, fmt.Errorf("unexpected tier0 manifest kind %q", idx.Kind)
	}
	filesRead := 1

	snap := &Tier0SyncSnapshot{
		Index:           idx,
		LikedSongs:      make([]LikedSong, 0),
		SavedAlbums:     make([]SavedAlbum, 0),
		FollowedArtists: make([]FollowedArtist, 0),
		Playlists:       make([]Tier0PlaylistFile, 0),
		Tombstones:      make([]TombstoneRecord, 0),
	}

	readOptional := func(name string, dst any) error {
		raw, rErr := os.ReadFile(filepath.Join(cleanDir, name))
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read %s: %w", name, rErr)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		filesRead++
		return nil
	}

	if err := readOptional("liked_songs.json", &snap.LikedSongs); err != nil {
		return nil, 0, err
	}
	if err := readOptional("saved_albums.json", &snap.SavedAlbums); err != nil {
		return nil, 0, err
	}
	if err := readOptional("followed_artists.json", &snap.FollowedArtists); err != nil {
		return nil, 0, err
	}
	if err := readOptional("tombstones.json", &snap.Tombstones); err != nil {
		return nil, 0, err
	}

	plSeen := make(map[string]struct{})
	loadPlaylistFile := func(fullPath string) error {
		raw, rErr := os.ReadFile(fullPath)
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read playlist file %q: %w", fullPath, rErr)
		}
		var plDoc Tier0PlaylistFile
		if err := json.Unmarshal(raw, &plDoc); err != nil {
			return fmt.Errorf("parse playlist file %q: %w", fullPath, err)
		}
		if strings.TrimSpace(plDoc.Playlist.ID) == "" {
			return nil
		}
		if _, dup := plSeen[plDoc.Playlist.ID]; dup {
			return nil
		}
		plSeen[plDoc.Playlist.ID] = struct{}{}
		snap.Playlists = append(snap.Playlists, plDoc)
		filesRead++
		return nil
	}

	for _, rel := range idx.PlaylistFiles {
		cleanedRel := filepath.Clean(filepath.FromSlash(rel))
		if strings.HasPrefix(cleanedRel, "..") || filepath.IsAbs(cleanedRel) {
			continue
		}
		if err := loadPlaylistFile(filepath.Join(cleanDir, cleanedRel)); err != nil {
			return nil, 0, err
		}
	}

	if entries, rdErr := os.ReadDir(filepath.Join(cleanDir, "playlists")); rdErr == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if err := loadPlaylistFile(filepath.Join(cleanDir, "playlists", entry.Name())); err != nil {
				return nil, 0, err
			}
		}
	}

	sort.Slice(snap.Playlists, func(i, j int) bool {
		return snap.Playlists[i].Playlist.ID < snap.Playlists[j].Playlist.ID
	})

	return snap, filesRead, nil
}

func (m *Tier0SyncManager) mergeSnapshotIntoStoreLocked(ctx context.Context, localDeviceID string, remote *Tier0SyncSnapshot) (Tier0MergeStats, error) {
	var stats Tier0MergeStats
	if remote == nil {
		return stats, nil
	}
	remoteDeviceID := strings.TrimSpace(remote.Index.DeviceID)

	// Load current local state before opening transaction.
	localLikedList, err := m.store.listAllLikedSongs(ctx)
	if err != nil {
		return stats, err
	}
	localAlbumsList, err := m.store.ListSavedAlbums(ctx)
	if err != nil {
		return stats, err
	}
	localArtistsList, err := m.store.ListFollowedArtists(ctx)
	if err != nil {
		return stats, err
	}
	localPlaylistsList, err := m.store.ListPlaylists(ctx)
	if err != nil {
		return stats, err
	}
	localPlaylistTracks := make(map[string][]PlaylistTrack, len(localPlaylistsList))
	for _, pl := range localPlaylistsList {
		trks, err := m.store.GetPlaylistTracks(ctx, pl.ID)
		if err != nil {
			return stats, err
		}
		localPlaylistTracks[pl.ID] = trks
	}
	localTombstonesList, err := m.store.listTombstones(ctx)
	if err != nil {
		return stats, err
	}

	// 1. Merge tombstones (max deleted_at_unix per entity_type|entity_key).
	tombMap := make(map[string]TombstoneRecord, len(localTombstonesList)+len(remote.Tombstones))
	for _, tb := range localTombstonesList {
		k := tombstoneMapKey(tb.EntityType, tb.EntityKey)
		tombMap[k] = tb
	}
	for _, tb := range remote.Tombstones {
		if strings.TrimSpace(tb.EntityType) == "" || strings.TrimSpace(tb.EntityKey) == "" || tb.DeletedAtUnix <= 0 {
			continue
		}
		if tb.DeviceID == "" {
			tb.DeviceID = remoteDeviceID
		}
		k := tombstoneMapKey(tb.EntityType, tb.EntityKey)
		existing, ok := tombMap[k]
		if !ok || tb.DeletedAtUnix > existing.DeletedAtUnix || (tb.DeletedAtUnix == existing.DeletedAtUnix && tb.DeviceID > existing.DeviceID) {
			tombMap[k] = tb
			stats.TombstonesMerged++
		}
	}

	tx, err := m.store.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return stats, fmt.Errorf("begin tier0 merge tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Persist merged tombstones.
	for _, tb := range tombMap {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO library_tombstones (entity_type, entity_key, deleted_at_unix, device_id)
			 VALUES (?, ?, ?, ?)
			 ON CONFLICT(entity_type, entity_key) DO UPDATE SET
			   deleted_at_unix = MAX(deleted_at_unix, excluded.deleted_at_unix),
			   device_id = CASE WHEN excluded.deleted_at_unix >= deleted_at_unix THEN excluded.device_id ELSE device_id END`,
			tb.EntityType, tb.EntityKey, tb.DeletedAtUnix, tb.DeviceID,
		); err != nil {
			return stats, fmt.Errorf("upsert tombstone: %w", err)
		}
	}

	// 2. Merge Liked Songs (LWW-Element-Set).
	localLiked := make(map[string]LikedSong, len(localLikedList))
	for _, item := range localLikedList {
		localLiked[item.TrackKey] = item
	}
	remoteLiked := make(map[string]LikedSong, len(remote.LikedSongs))
	for _, item := range remote.LikedSongs {
		norm, nErr := normalizeLibraryTrack(item.LibraryTrack)
		if nErr != nil {
			continue
		}
		item.LibraryTrack = norm
		if prev, ok := remoteLiked[item.TrackKey]; !ok || item.LikedAtUnix > prev.LikedAtUnix {
			remoteLiked[item.TrackKey] = item
		}
	}
	likedKeys := unionKeys(localLiked, remoteLiked, tombMap, TombstoneLikedSong)
	for _, key := range likedKeys {
		loc, hasLoc := localLiked[key]
		rem, hasRem := remoteLiked[key]
		delTs := tombMap[tombstoneMapKey(TombstoneLikedSong, key)].DeletedAtUnix

		var (
			winner LikedSong
			hasWin bool
		)
		switch {
		case hasLoc && hasRem:
			if chooseRemote(loc.LikedAtUnix, localDeviceID, rem.LikedAtUnix, remoteDeviceID) {
				winner = rem
			} else {
				winner = loc
			}
			hasWin = true
		case hasRem:
			winner = rem
			hasWin = true
		case hasLoc:
			winner = loc
			hasWin = true
		}

		if hasWin && winner.LikedAtUnix >= delTs {
			if !hasLoc || winner != loc {
				metaBytes, _ := json.Marshal(winner.LibraryTrack)
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO liked_songs (
						track_key, recording_mbid, title, artist_mbid, artist_name,
						album_mbid, album_title, duration_ms, cover_path, availability_tier,
						metadata_json, liked_at_unix
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(track_key) DO UPDATE SET
						recording_mbid = excluded.recording_mbid,
						title = excluded.title,
						artist_mbid = excluded.artist_mbid,
						artist_name = excluded.artist_name,
						album_mbid = excluded.album_mbid,
						album_title = excluded.album_title,
						duration_ms = excluded.duration_ms,
						cover_path = excluded.cover_path,
						availability_tier = excluded.availability_tier,
						metadata_json = excluded.metadata_json,
						liked_at_unix = excluded.liked_at_unix`,
					winner.TrackKey, winner.RecordingMBID, winner.Title, winner.ArtistMBID, winner.ArtistName,
					winner.AlbumMBID, winner.AlbumTitle, winner.DurationMS, winner.CoverPath, winner.AvailabilityTier,
					string(metaBytes), winner.LikedAtUnix,
				); err != nil {
					return stats, fmt.Errorf("upsert merged liked song %q: %w", key, err)
				}
				stats.LikedMerged++
				stats.TotalChangesApplied++
			}
		} else if hasLoc {
			if _, err := tx.ExecContext(ctx, `DELETE FROM liked_songs WHERE track_key = ?`, key); err != nil {
				return stats, fmt.Errorf("delete tombstoned liked song %q: %w", key, err)
			}
			stats.LikedMerged++
			stats.TotalChangesApplied++
		}
	}

	// 3. Merge Saved Albums (LWW-Element-Set).
	localAlbums := make(map[string]SavedAlbum, len(localAlbumsList))
	for _, a := range localAlbumsList {
		localAlbums[a.AlbumKey] = a
	}
	remoteAlbums := make(map[string]SavedAlbum, len(remote.SavedAlbums))
	for _, a := range remote.SavedAlbums {
		if strings.TrimSpace(a.AlbumKey) == "" {
			continue
		}
		if prev, ok := remoteAlbums[a.AlbumKey]; !ok || a.SavedAtUnix > prev.SavedAtUnix {
			remoteAlbums[a.AlbumKey] = a
		}
	}
	for _, key := range unionKeys(localAlbums, remoteAlbums, tombMap, TombstoneSavedAlbum) {
		loc, hasLoc := localAlbums[key]
		rem, hasRem := remoteAlbums[key]
		delTs := tombMap[tombstoneMapKey(TombstoneSavedAlbum, key)].DeletedAtUnix

		var (
			winner SavedAlbum
			hasWin bool
		)
		switch {
		case hasLoc && hasRem:
			if chooseRemote(loc.SavedAtUnix, localDeviceID, rem.SavedAtUnix, remoteDeviceID) {
				winner = rem
			} else {
				winner = loc
			}
			hasWin = true
		case hasRem:
			winner = rem
			hasWin = true
		case hasLoc:
			winner = loc
			hasWin = true
		}

		if hasWin && winner.SavedAtUnix >= delTs {
			if !hasLoc || winner != loc {
				if winner.ReleaseType == "" {
					winner.ReleaseType = "Album"
				}
				if winner.AccentHex == "" {
					winner.AccentHex = "#1DB954"
				}
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO saved_albums (
						album_key, release_group_mbid, title, artist_mbid, artist_name,
						release_type, release_date, cover_thumb_path, accent_hex, saved_at_unix
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(album_key) DO UPDATE SET
						release_group_mbid = excluded.release_group_mbid,
						title = excluded.title,
						artist_mbid = excluded.artist_mbid,
						artist_name = excluded.artist_name,
						release_type = excluded.release_type,
						release_date = excluded.release_date,
						cover_thumb_path = excluded.cover_thumb_path,
						accent_hex = excluded.accent_hex,
						saved_at_unix = excluded.saved_at_unix`,
					winner.AlbumKey, winner.ReleaseGroupMBID, winner.Title, winner.ArtistMBID, winner.ArtistName,
					winner.ReleaseType, winner.ReleaseDate, winner.CoverThumbPath, winner.AccentHex, winner.SavedAtUnix,
				); err != nil {
					return stats, fmt.Errorf("upsert merged saved album %q: %w", key, err)
				}
				stats.SavedAlbumsMerged++
				stats.TotalChangesApplied++
			}
		} else if hasLoc {
			if _, err := tx.ExecContext(ctx, `DELETE FROM saved_albums WHERE album_key = ?`, key); err != nil {
				return stats, fmt.Errorf("delete tombstoned saved album %q: %w", key, err)
			}
			stats.SavedAlbumsMerged++
			stats.TotalChangesApplied++
		}
	}

	// 4. Merge Followed Artists (LWW-Element-Set).
	localArtists := make(map[string]FollowedArtist, len(localArtistsList))
	for _, a := range localArtistsList {
		localArtists[a.ArtistKey] = a
	}
	remoteArtists := make(map[string]FollowedArtist, len(remote.FollowedArtists))
	for _, a := range remote.FollowedArtists {
		if strings.TrimSpace(a.ArtistKey) == "" {
			continue
		}
		if prev, ok := remoteArtists[a.ArtistKey]; !ok || a.FollowedAtUnix > prev.FollowedAtUnix {
			remoteArtists[a.ArtistKey] = a
		}
	}
	for _, key := range unionKeys(localArtists, remoteArtists, tombMap, TombstoneFollowedArtist) {
		loc, hasLoc := localArtists[key]
		rem, hasRem := remoteArtists[key]
		delTs := tombMap[tombstoneMapKey(TombstoneFollowedArtist, key)].DeletedAtUnix

		var (
			winner FollowedArtist
			hasWin bool
		)
		switch {
		case hasLoc && hasRem:
			if chooseRemote(loc.FollowedAtUnix, localDeviceID, rem.FollowedAtUnix, remoteDeviceID) {
				winner = rem
			} else {
				winner = loc
			}
			hasWin = true
		case hasRem:
			winner = rem
			hasWin = true
		case hasLoc:
			winner = loc
			hasWin = true
		}

		if hasWin && winner.FollowedAtUnix >= delTs {
			if !hasLoc || winner != loc {
				if winner.AccentHex == "" {
					winner.AccentHex = "#1DB954"
				}
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO followed_artists (
						artist_key, mbid, name, disambiguation, country, avatar_local_path, accent_hex, followed_at_unix
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(artist_key) DO UPDATE SET
						mbid = excluded.mbid,
						name = excluded.name,
						disambiguation = excluded.disambiguation,
						country = excluded.country,
						avatar_local_path = excluded.avatar_local_path,
						accent_hex = excluded.accent_hex,
						followed_at_unix = excluded.followed_at_unix`,
					winner.ArtistKey, winner.MBID, winner.Name, winner.Disambiguation, winner.Country,
					winner.AvatarLocalPath, winner.AccentHex, winner.FollowedAtUnix,
				); err != nil {
					return stats, fmt.Errorf("upsert merged followed artist %q: %w", key, err)
				}
				stats.FollowedMerged++
				stats.TotalChangesApplied++
			}
		} else if hasLoc {
			if _, err := tx.ExecContext(ctx, `DELETE FROM followed_artists WHERE artist_key = ?`, key); err != nil {
				return stats, fmt.Errorf("delete tombstoned followed artist %q: %w", key, err)
			}
			stats.FollowedMerged++
			stats.TotalChangesApplied++
		}
	}

	// 5. Merge Playlists (LWW metadata + union/tombstone track merge).
	localPlMap := make(map[string]PlaylistSummary, len(localPlaylistsList))
	for _, pl := range localPlaylistsList {
		localPlMap[pl.ID] = pl
	}
	remotePlMap := make(map[string]Tier0PlaylistFile, len(remote.Playlists))
	for _, doc := range remote.Playlists {
		if strings.TrimSpace(doc.Playlist.ID) == "" {
			continue
		}
		remotePlMap[doc.Playlist.ID] = doc
	}
	for _, plID := range unionKeys(localPlMap, remotePlMap, tombMap, TombstonePlaylist) {
		locPl, hasLoc := localPlMap[plID]
		remDoc, hasRem := remotePlMap[plID]
		delTs := tombMap[tombstoneMapKey(TombstonePlaylist, plID)].DeletedAtUnix

		maxUpdated := int64(0)
		if hasLoc && locPl.UpdatedAtUnix > maxUpdated {
			maxUpdated = locPl.UpdatedAtUnix
		}
		if hasRem && remDoc.Playlist.UpdatedAtUnix > maxUpdated {
			maxUpdated = remDoc.Playlist.UpdatedAtUnix
		}

		// Playlist deletion tombstone wins when strictly newer than any update.
		if (!hasLoc && !hasRem) || delTs > maxUpdated {
			if hasLoc {
				if _, err := tx.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, plID); err != nil {
					return stats, fmt.Errorf("delete tombstoned playlist %q: %w", plID, err)
				}
				stats.PlaylistsMerged++
				stats.TotalChangesApplied++
			}
			continue
		}

		winnerIsRemote := false
		if !hasLoc {
			winnerIsRemote = true
		} else if hasRem {
			winnerIsRemote = chooseRemote(locPl.UpdatedAtUnix, localDeviceID, remDoc.Playlist.UpdatedAtUnix, remoteDeviceID)
		}

		var mergedMeta PlaylistSummary
		if winnerIsRemote {
			mergedMeta = remDoc.Playlist
		} else {
			mergedMeta = locPl
		}
		mergedMeta.ID = plID
		mergedMeta.UpdatedAtUnix = maxUpdated
		mergedMeta.CreatedAtUnix = minPositiveInt64(locPl.CreatedAtUnix, remDoc.Playlist.CreatedAtUnix)
		if mergedMeta.CreatedAtUnix == 0 {
			mergedMeta.CreatedAtUnix = maxUpdated
		}
		if mergedMeta.CoverPath == "" {
			if hasLoc && locPl.CoverPath != "" {
				mergedMeta.CoverPath = locPl.CoverPath
			} else if hasRem && remDoc.Playlist.CoverPath != "" {
				mergedMeta.CoverPath = remDoc.Playlist.CoverPath
			}
		}

		locTracks := localPlaylistTracks[plID]
		remTracks := remDoc.Tracks
		mergedTracks := mergePlaylistTracks(plID, locTracks, remTracks, winnerIsRemote, localDeviceID, remoteDeviceID, tombMap)

		if !hasLoc || !playlistEqual(locPl, mergedMeta) || !playlistTracksEqual(locTracks, mergedTracks) {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO playlists (id, name, description, cover_path, created_at_unix, updated_at_unix)
				 VALUES (?, ?, ?, ?, ?, ?)
				 ON CONFLICT(id) DO UPDATE SET
				   name = excluded.name,
				   description = excluded.description,
				   cover_path = excluded.cover_path,
				   created_at_unix = excluded.created_at_unix,
				   updated_at_unix = excluded.updated_at_unix`,
				mergedMeta.ID, mergedMeta.Name, mergedMeta.Description, mergedMeta.CoverPath,
				mergedMeta.CreatedAtUnix, mergedMeta.UpdatedAtUnix,
			); err != nil {
				return stats, fmt.Errorf("upsert merged playlist %q: %w", plID, err)
			}

			if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ?`, plID); err != nil {
				return stats, fmt.Errorf("replace merged playlist tracks %q: %w", plID, err)
			}

			for pos, tr := range mergedTracks {
				metaBytes, _ := json.Marshal(tr.LibraryTrack)
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO playlist_tracks (
						playlist_id, position, track_key, recording_mbid, title,
						artist_mbid, artist_name, album_mbid, album_title, duration_ms,
						cover_path, availability_tier, metadata_json, added_at_unix
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					plID, pos, tr.TrackKey, tr.RecordingMBID, tr.Title,
					tr.ArtistMBID, tr.ArtistName, tr.AlbumMBID, tr.AlbumTitle, tr.DurationMS,
					tr.CoverPath, tr.AvailabilityTier, string(metaBytes), tr.AddedAtUnix,
				); err != nil {
					return stats, fmt.Errorf("insert merged playlist track %q/%q: %w", plID, tr.TrackKey, err)
				}
			}
			stats.PlaylistsMerged++
			stats.TotalChangesApplied++
		}
	}

	if err := tx.Commit(); err != nil {
		return stats, fmt.Errorf("commit tier0 merge tx: %w", err)
	}
	return stats, nil
}

func mergePlaylistTracks(
	playlistID string,
	localTracks, remoteTracks []PlaylistTrack,
	winnerIsRemote bool,
	localDeviceID, remoteDeviceID string,
	tombMap map[string]TombstoneRecord,
) []PlaylistTrack {
	locByKey := make(map[string]PlaylistTrack, len(localTracks))
	for _, tr := range localTracks {
		if prev, ok := locByKey[tr.TrackKey]; !ok || tr.AddedAtUnix > prev.AddedAtUnix {
			locByKey[tr.TrackKey] = tr
		}
	}
	remByKey := make(map[string]PlaylistTrack, len(remoteTracks))
	for _, tr := range remoteTracks {
		norm, err := normalizeLibraryTrack(tr.LibraryTrack)
		if err != nil {
			continue
		}
		tr.LibraryTrack = norm
		tr.PlaylistID = playlistID
		if prev, ok := remByKey[tr.TrackKey]; !ok || tr.AddedAtUnix > prev.AddedAtUnix {
			remByKey[tr.TrackKey] = tr
		}
	}

	allKeys := make(map[string]struct{}, len(locByKey)+len(remByKey))
	for k := range locByKey {
		allKeys[k] = struct{}{}
	}
	for k := range remByKey {
		allKeys[k] = struct{}{}
	}

	survivors := make(map[string]PlaylistTrack, len(allKeys))
	for tk := range allKeys {
		loc, hasLoc := locByKey[tk]
		rem, hasRem := remByKey[tk]
		delTs := tombMap[tombstoneMapKey(TombstonePlaylistTrack, playlistTrackTombstoneKey(playlistID, tk))].DeletedAtUnix

		var best PlaylistTrack
		switch {
		case hasLoc && hasRem:
			if chooseRemote(loc.AddedAtUnix, localDeviceID, rem.AddedAtUnix, remoteDeviceID) {
				best = rem
			} else {
				best = loc
			}
		case hasRem:
			best = rem
		default:
			best = loc
		}

		// Track survives iff its add timestamp is >= any deletion tombstone.
		if best.AddedAtUnix >= delTs {
			best.EntryID = 0
			best.PlaylistID = playlistID
			survivors[tk] = best
		}
	}

	// Deterministic ordering: keep explicit order from the winning metadata side first,
	// then append tracks added solely on the other device sorted by (added_at_unix, track_key).
	primaryList := localTracks
	if winnerIsRemote {
		primaryList = remoteTracks
	}

	ordered := make([]PlaylistTrack, 0, len(survivors))
	placed := make(map[string]struct{}, len(survivors))
	for _, tr := range primaryList {
		tk := tr.TrackKey
		if tk == "" {
			if norm, err := normalizeLibraryTrack(tr.LibraryTrack); err == nil {
				tk = norm.TrackKey
			}
		}
		if _, already := placed[tk]; already {
			continue
		}
		if surv, ok := survivors[tk]; ok {
			placed[tk] = struct{}{}
			ordered = append(ordered, surv)
		}
	}

	extras := make([]PlaylistTrack, 0, len(survivors)-len(placed))
	for tk, surv := range survivors {
		if _, already := placed[tk]; !already {
			extras = append(extras, surv)
		}
	}
	sort.Slice(extras, func(i, j int) bool {
		if extras[i].AddedAtUnix != extras[j].AddedAtUnix {
			return extras[i].AddedAtUnix < extras[j].AddedAtUnix
		}
		return extras[i].TrackKey < extras[j].TrackKey
	})
	ordered = append(ordered, extras...)

	for i := range ordered {
		ordered[i].Position = i
	}
	return ordered
}

// LibraryStore internal helpers for tombstones and full exports.

func (s *LibraryStore) listAllLikedSongs(ctx context.Context) ([]LikedSong, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
		        album_mbid, album_title, duration_ms, cover_path, availability_tier, liked_at_unix
		 FROM liked_songs
		 ORDER BY track_key ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list all liked songs: %w", err)
	}
	defer rows.Close()

	out := make([]LikedSong, 0)
	for rows.Next() {
		var item LikedSong
		if err := rows.Scan(
			&item.TrackKey, &item.RecordingMBID, &item.Title, &item.ArtistMBID, &item.ArtistName,
			&item.AlbumMBID, &item.AlbumTitle, &item.DurationMS, &item.CoverPath, &item.AvailabilityTier,
			&item.LikedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan liked song: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *LibraryStore) listTombstones(ctx context.Context) ([]TombstoneRecord, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT entity_type, entity_key, deleted_at_unix, device_id
		 FROM library_tombstones
		 ORDER BY entity_type ASC, entity_key ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list tombstones: %w", err)
	}
	defer rows.Close()

	out := make([]TombstoneRecord, 0)
	for rows.Next() {
		var rec TombstoneRecord
		if err := rows.Scan(&rec.EntityType, &rec.EntityKey, &rec.DeletedAtUnix, &rec.DeviceID); err != nil {
			return nil, fmt.Errorf("scan tombstone: %w", err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *LibraryStore) recordTombstone(ctx context.Context, tx *sql.Tx, entityType, entityKey string, deletedAtUnix int64) error {
	if s == nil || s.db == nil || strings.TrimSpace(entityType) == "" || strings.TrimSpace(entityKey) == "" {
		return nil
	}
	query := `INSERT INTO library_tombstones (entity_type, entity_key, deleted_at_unix, device_id)
	          VALUES (?, ?, ?, '')
	          ON CONFLICT(entity_type, entity_key) DO UPDATE SET
	            deleted_at_unix = MAX(deleted_at_unix, excluded.deleted_at_unix)`
	var err error
	if tx != nil {
		_, err = tx.ExecContext(ctx, query, entityType, entityKey, deletedAtUnix)
	} else {
		_, err = s.db.SQL().ExecContext(ctx, query, entityType, entityKey, deletedAtUnix)
	}
	return err
}

func (s *LibraryStore) clearOlderTombstone(ctx context.Context, tx *sql.Tx, entityType, entityKey string, addedAtUnix int64) error {
	if s == nil || s.db == nil || strings.TrimSpace(entityType) == "" || strings.TrimSpace(entityKey) == "" {
		return nil
	}
	query := `DELETE FROM library_tombstones WHERE entity_type = ? AND entity_key = ? AND deleted_at_unix <= ?`
	var err error
	if tx != nil {
		_, err = tx.ExecContext(ctx, query, entityType, entityKey, addedAtUnix)
	} else {
		_, err = s.db.SQL().ExecContext(ctx, query, entityType, entityKey, addedAtUnix)
	}
	return err
}

func playlistTrackTombstoneKey(playlistID, trackKey string) string {
	return strings.TrimSpace(playlistID) + "|" + strings.TrimSpace(trackKey)
}

func tombstoneMapKey(entityType, entityKey string) string {
	return strings.TrimSpace(entityType) + "\x00" + strings.TrimSpace(entityKey)
}

func chooseRemote(localTS int64, localDev string, remoteTS int64, remoteDev string) bool {
	if remoteTS != localTS {
		return remoteTS > localTS
	}
	return remoteDev > localDev
}

func minPositiveInt64(a, b int64) int64 {
	switch {
	case a > 0 && b > 0:
		if a < b {
			return a
		}
		return b
	case a > 0:
		return a
	case b > 0:
		return b
	default:
		return 0
	}
}

func unionKeys[A any, B any](m1 map[string]A, m2 map[string]B, tombMap map[string]TombstoneRecord, tombType string) []string {
	set := make(map[string]struct{}, len(m1)+len(m2))
	for k := range m1 {
		set[k] = struct{}{}
	}
	for k := range m2 {
		set[k] = struct{}{}
	}
	for _, tb := range tombMap {
		if tb.EntityType == tombType && tb.EntityKey != "" {
			set[tb.EntityKey] = struct{}{}
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func playlistEqual(a, b PlaylistSummary) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		a.CoverPath == b.CoverPath &&
		a.CreatedAtUnix == b.CreatedAtUnix &&
		a.UpdatedAtUnix == b.UpdatedAtUnix
}

func playlistTracksEqual(a, b []PlaylistTrack) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Position != b[i].Position ||
			a[i].TrackKey != b[i].TrackKey ||
			a[i].Title != b[i].Title ||
			a[i].ArtistName != b[i].ArtistName ||
			a[i].AddedAtUnix != b[i].AddedAtUnix {
			return false
		}
	}
	return true
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tier0-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func findTier0SnapshotDirs(root string) []string {
	var found []string
	seen := make(map[string]struct{})
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == "index.json" {
			dir := filepath.Dir(path)
			if _, dup := seen[dir]; !dup {
				seen[dir] = struct{}{}
				found = append(found, dir)
			}
		}
		return nil
	})
	sort.Strings(found)
	return found
}

func shortHash(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12]
}
