package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 66: casting and output devices.
//
// This file is the client-local command layer over the pure-Go DLNA control
// point in go/internal/cast. It owns the capability gate, the mapping from the
// current track to a library media object id, the short-lived prepare tokens and
// the persisted last renderer. It never accepts a caller-supplied media URL, so
// the only thing a renderer can ever be asked to fetch is a URL this process
// built from the daemon's own LAN media-server status.

const (
	castGateTTL            = 5 * time.Second
	castPrepareTTL         = 30 * time.Second
	castPrepareMax         = 8
	castDiscoveryWindow    = 5 * time.Second
	castDiscoveryWall      = 8 * time.Second
	castMDNSWindow         = 1500 * time.Millisecond
	castBackgroundMDNSWait = 3 * time.Second
	castDeviceGrace        = 300 * time.Second
	castActiveDeviceGrace  = 600 * time.Second
	castDiscoveryConc      = 8
	castMaxDevices         = 32
	castStatusTimeout      = 2 * time.Second
	castResolveTimeout     = 3 * time.Second
	castPreflightTimeout   = 3 * time.Second
	castStartTimeout       = 8 * time.Second
	// Cold receiver wake-up + launch on Google TV switching away from another app
	// needs up to 30 s; full cold start (dial retry + launch + load + verify) up to 45 s.
	castConnectTimeout             = 30 * time.Second
	castChromecastStartTimeout     = 45 * time.Second
	castChromecastWarmStartTimeout = 25 * time.Second
	castTransportTimeout           = 5 * time.Second
	castStopTimeout                = 6 * time.Second
	castManifestPageSize           = 500
	castManifestMaxScan            = 2000
	castManifestMaxPages           = 4
	castMaxTextBytes               = 512
	castMaxURLLen                  = 512
)

// User-facing copy. Each string is asserted verbatim by the M66 tests.
const (
	castCopyNotConnected = "Connect to PeerPolis Core to cast."
	castCopyOldDaemon    = "Casting requires peerpolisd 0.53.0 or newer (Core M34 media server)."
	castCopyDisabled     = "Casting needs the LAN media server. In peerpolisd's config.toml set [mediaserver] enabled = true, then restart peerpolisd."
	castCopyLoopback     = "Casting needs the media server on your network. Set allow_lan = true (and a non-loopback bind, e.g. 0.0.0.0:17424) in [mediaserver], then restart peerpolisd."
	castCopyDLNA         = "Casting needs the DLNA face. Set [mediaserver] dlna = true with allow_lan = true, then restart peerpolisd."
	castCopyChromecast   = "Chromecast casting is turned off. Enable it in Settings → Casting."
	castCopyCastingOff   = "Casting is turned off. Enable Chromecast in Settings, or turn on the media server's DLNA face in peerpolisd."
	castCopyNoServer     = "Could not reach PeerPolis's media server at %s."
	castCopyNoDevices    = "No cast devices found. Make sure your TV or speaker is on the same network."
	castCopyNotLibrary   = "Couldn't prepare this track for casting. Check your connection or try playing it first."
	castCopyOldManifest  = "Casting this track needs peerpolisd 0.56.0 or newer (library manifest)."
	castCopyNoMedia      = "The media server can't serve this track right now."
	castCopyStreamFailed = "Couldn't prepare this track for casting. Check your connection or try playing it first."
	castCopyOfflineOnly  = "This track isn't available offline. Connect to PeerPolis Core to cast it."
	castCopyNoDiscovery  = "Couldn't search for cast devices."
	castCopyExpired      = "Cast information expired. Try again."
	castCopyDisconnected = "Lost the connection to PeerPolis Core."
)

// castRPCClient is the daemon surface the cast layer needs. It is an interface
// so the command layer is testable without gRPC.
type castRPCClient interface {
	IsConnected() bool
	GetMediaServerInfo(ctx context.Context) (*pbv1.GetMediaServerInfoResponse, error)
	ResolveLibraryPath(ctx context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error)
	RegisterCastStream(ctx context.Context, req *pbv1.RegisterCastStreamRequest) (*pbv1.RegisterCastStreamResponse, error)
	ExportLibraryManifest(ctx context.Context, req *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error)
}

// daemonCastClient adapts *daemon.Client to castRPCClient.
type daemonCastClient struct{ client *daemon.Client }

func (d daemonCastClient) IsConnected() bool {
	return d.client != nil && d.client.IsConnected()
}

func (d daemonCastClient) GetMediaServerInfo(ctx context.Context) (*pbv1.GetMediaServerInfoResponse, error) {
	if d.client == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	return d.client.GetMediaServerInfo(ctx)
}

func (d daemonCastClient) RegisterCastStream(ctx context.Context, req *pbv1.RegisterCastStreamRequest) (*pbv1.RegisterCastStreamResponse, error) {
	if d.client == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	return d.client.RegisterCastStream(ctx, req)
}

func (d daemonCastClient) ResolveLibraryPath(ctx context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	if d.client == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	return d.client.ResolveLibraryPath(ctx, key)
}

func (d daemonCastClient) ExportLibraryManifest(ctx context.Context, req *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error) {
	if d.client == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	return d.client.ExportLibraryManifest(ctx, req)
}

// castBackendGate is one transport's capability decision.
type castBackendGate struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
}

// castGate is the capability decision surfaced to QML. Supported is the OR of
// the backends so the picker is available when either transport works.
type castGate struct {
	Supported bool                       `json:"supported"`
	Reason    string                     `json:"reason,omitempty"`
	Message   string                     `json:"message,omitempty"`
	Backends  map[string]castBackendGate `json:"backends,omitempty"`
}

// castSession is the transport-neutral session contract implemented by the DLNA
// session and the Chromecast session.
type castSession interface {
	Connect(context.Context, cast.Device) error
	Load(context.Context, cast.StartRequest) error
	Connected() bool
	Start(context.Context, cast.StartRequest) error
	Snapshot() cast.Snapshot
	Active() bool
	Pause(context.Context) error
	Resume(context.Context) error
	Seek(context.Context, int64) error
	Stop(context.Context) (int64, error)
	Close()
}

// castLocalFile is a verified client-owned local audio file eligible to be fed
// over cast.LocalMediaServer (/client-cast/<token>).
type castLocalFile struct {
	AbsPath   string
	ContentID string
	Title     string
	Artist    string
	Album     string
	MimeType  string
	SizeBytes int64
	Roots     []string
}

// castLocalLibrary is the narrow testable seam over OfflinePinStore and
// MirrorStore used by Tier 3 universal cast resolution (UI M66.10.1).
type castLocalLibrary interface {
	HasLocalMedia(ctx context.Context) bool
	FindForTrack(ctx context.Context, req castTrackRequest) (*castLocalFile, bool)
}

type storeCastLocalLibrary struct {
	offlineStore *library.OfflinePinStore
	offlineMgr   *library.OfflinePinManager
	mirrorStore  *library.MirrorStore
	mirrorMgr    *library.MirrorManager
}

func newStoreCastLocalLibrary(
	offlineStore *library.OfflinePinStore,
	offlineMgr *library.OfflinePinManager,
	mirrorStore *library.MirrorStore,
	mirrorMgr *library.MirrorManager,
) castLocalLibrary {
	if offlineStore == nil && mirrorStore == nil {
		return nil
	}
	return &storeCastLocalLibrary{
		offlineStore: offlineStore,
		offlineMgr:   offlineMgr,
		mirrorStore:  mirrorStore,
		mirrorMgr:    mirrorMgr,
	}
}

func (l *storeCastLocalLibrary) HasLocalMedia(ctx context.Context) bool {
	if l == nil {
		return false
	}
	if l.offlineStore != nil {
		if stats, err := l.offlineStore.Stats(ctx); err == nil && stats.PinnedCount > 0 {
			return true
		}
	}
	if l.mirrorStore != nil {
		if stats, err := l.mirrorStore.Stats(ctx); err == nil && stats.PresentItems > 0 {
			return true
		}
	}
	return false
}

func (l *storeCastLocalLibrary) allowedRoots(extra ...string) []string {
	seen := make(map[string]struct{}, 4)
	roots := make([]string, 0, 4)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if _, dup := seen[clean]; dup {
			return
		}
		seen[clean] = struct{}{}
		roots = append(roots, clean)
	}
	if l.offlineMgr != nil {
		add(l.offlineMgr.OfflineDir())
	}
	if l.mirrorMgr != nil {
		add(l.mirrorMgr.MirrorDir())
	}
	for _, dir := range extra {
		add(dir)
	}
	return roots
}

func (l *storeCastLocalLibrary) FindForTrack(ctx context.Context, req castTrackRequest) (*castLocalFile, bool) {
	if l == nil {
		return nil, false
	}
	reqStreamPath := castFileURLToPath(req.StreamURL)

	fromPin := func(p library.OfflinePin) (*castLocalFile, bool) {
		if !strings.EqualFold(strings.TrimSpace(p.Status), library.OfflineStatusPinned) {
			return nil, false
		}
		if strings.EqualFold(strings.TrimSpace(p.LibraryState), "missing") {
			return nil, false
		}
		absPath := strings.TrimSpace(p.LocalPath)
		if absPath == "" {
			return nil, false
		}
		info, ok := castExistingRegularFile(absPath)
		if !ok {
			return nil, false
		}
		roots := l.allowedRoots(p.RootPath)
		if len(roots) == 0 {
			return nil, false
		}
		return &castLocalFile{
			AbsPath:   absPath,
			ContentID: strings.TrimSpace(p.ContentID),
			Title:     strings.TrimSpace(p.Title),
			Artist:    strings.TrimSpace(p.Artist),
			Album:     strings.TrimSpace(p.Album),
			SizeBytes: info.Size(),
			Roots:     roots,
		}, true
	}

	fromMirror := func(it *library.MirrorItem) (*castLocalFile, bool) {
		if it == nil || !strings.EqualFold(strings.TrimSpace(it.State), library.MirrorStatePresent) {
			return nil, false
		}
		absPath := strings.TrimSpace(it.LocalPath)
		if absPath == "" {
			return nil, false
		}
		info, ok := castExistingRegularFile(absPath)
		if !ok {
			return nil, false
		}
		roots := l.allowedRoots(it.MirrorRoot)
		if len(roots) == 0 {
			return nil, false
		}
		return &castLocalFile{
			AbsPath:   absPath,
			ContentID: strings.TrimSpace(it.ContentID),
			Title:     strings.TrimSpace(it.Title),
			Artist:    strings.TrimSpace(it.Artist),
			Album:     strings.TrimSpace(it.Album),
			SizeBytes: info.Size(),
			Roots:     roots,
		}, true
	}

	// 1. Exact candidate_id lookup ("offline:<pin_id>").
	if l.offlineStore != nil && strings.HasPrefix(strings.TrimSpace(req.CandidateID), "offline:") {
		pinID := strings.TrimPrefix(strings.TrimSpace(req.CandidateID), "offline:")
		if pin, found, err := l.offlineStore.GetPinByID(ctx, pinID); err == nil && found {
			if f, ok := fromPin(pin); ok {
				return f, true
			}
		}
	}

	// 2. ContentID lookup in MirrorStore and OfflinePinStore.
	if cid := normalizeCastContentID(req.ContentID); cid != "" {
		if l.mirrorStore != nil {
			if it, found, err := l.mirrorStore.GetItem(ctx, cid); err == nil && found {
				if f, ok := fromMirror(it); ok {
					return f, true
				}
			}
		}
		if l.offlineStore != nil {
			if pins, err := l.offlineStore.ListPinsByTrack(ctx, req.TrackKey, req.RecordingMBID, req.ArtistName, req.Title, 16); err == nil {
				for _, pin := range pins {
					if normalizeCastContentID(pin.ContentID) == cid {
						if f, ok := fromPin(pin); ok {
							return f, true
						}
					}
				}
			}
		}
	}

	// 3. Track-key / recording_mbid / artist+title lookup in OfflinePinStore.
	if l.offlineStore != nil {
		if pins, err := l.offlineStore.ListPinsByTrack(ctx, req.TrackKey, req.RecordingMBID, req.ArtistName, req.Title, 16); err == nil && len(pins) > 0 {
			var best *castLocalFile
			bestRank := 99
			for _, pin := range pins {
				f, ok := fromPin(pin)
				if !ok {
					continue
				}
				// Prefer the exact verified file matching the player's file:// stream URL.
				if reqStreamPath != "" && filepath.Clean(f.AbsPath) == reqStreamPath {
					return f, true
				}
				rank := 3
				switch library.NormalizePinKind(pin.PinKind) {
				case library.PinKindDeliberate:
					rank = 1
				case library.PinKindAutoCache:
					rank = 2
				}
				if best == nil || rank < bestRank {
					best = f
					bestRank = rank
				}
			}
			if best != nil {
				return best, true
			}
		}
	}

	// 4. MirrorStore lookup by track identity or verified mirror path.
	if l.mirrorStore != nil {
		if reqStreamPath != "" {
			if it, found, err := l.mirrorStore.GetItemByPath(ctx, reqStreamPath); err == nil && found {
				if f, ok := fromMirror(it); ok {
					return f, true
				}
			}
		}
		if it, found, err := l.mirrorStore.FindPresentByTrack(ctx, req.TrackKey, req.RecordingMBID, req.ArtistName, req.Title); err == nil && found {
			if f, ok := fromMirror(it); ok {
				return f, true
			}
		}
	}

	return nil, false
}

func castFileURLToPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "file") {
		return ""
	}
	if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
		return ""
	}
	p := filepath.FromSlash(parsed.Path)
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func castExistingRegularFile(absPath string) (os.FileInfo, bool) {
	info, err := os.Stat(absPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, false
	}
	return info, true
}

// castManager owns discovery, prepare tokens and the live session.
type castManager struct {
	mu         sync.Mutex
	client     castRPCClient
	settings   *config.SettingsStore
	logger     *slog.Logger
	searcher   cast.Searcher
	mdns       chromecast.Discoverer
	http       *http.Client
	dlna       castSession
	chrome     castSession
	activeKind string
	emit       func(eventType string, payload any)
	localLib   castLocalLibrary
	localSrv   *cast.LocalMediaServer
	artworkDir string

	devices    []cast.Device
	devicesAt  time.Time
	refreshMu  sync.Mutex
	refreshing bool

	liveMu      sync.Mutex
	liveCancel  context.CancelFunc
	liveRunning bool
	lastEmitSig string

	closeCtx    context.Context
	closeCancel context.CancelFunc
	ifaceNetsFn func() []*net.IPNet

	gate     castGate
	gateAt   time.Time
	status   *pbv1.MediaServerStatus
	statusAt time.Time

	prepares map[string]castPrepare
}

type castPrepare struct {
	device     cast.Device
	handoff    castHandoff
	title      string
	durationMS int64
	expires    time.Time
}

type castHandoff struct {
	device     cast.Device
	track      cast.Track
	objectID   string
	mediaURL   string
	metadata   string
	title      string
	durationMS int64
	mimeType   string
	sizeBytes  int64
}

func newCastManager(client castRPCClient, settings *config.SettingsStore, logger *slog.Logger, emit func(string, any)) *castManager {
	if logger == nil {
		logger = slog.Default()
	}
	if emit == nil {
		emit = func(string, any) {}
	}
	closeCtx, closeCancel := context.WithCancel(context.Background())
	m := &castManager{
		client:      client,
		settings:    settings,
		logger:      logger,
		searcher:    &cast.UDPSearcher{},
		mdns:        &chromecast.MDNS{},
		http:        cast.NewHTTPClient(castPreflightTimeout),
		prepares:    make(map[string]castPrepare),
		emit:        emit,
		closeCtx:    closeCtx,
		closeCancel: closeCancel,
		ifaceNetsFn: hostInterfaceNets,
		localSrv:    cast.NewLocalMediaServer(logger),
	}
	m.dlna = cast.NewSession(m.onEvent, time.Now)
	chromeSess := chromecast.NewSession(m.onEvent, time.Now, nil)
	chromeSess.SetLogger(logger)
	m.chrome = chromeSess
	return m
}

func (m *castManager) logInfo(msg string, args ...any) {
	if m == nil || m.logger == nil {
		return
	}
	m.logger.Info(msg, args...)
}

func (m *castManager) logWarn(msg string, args ...any) {
	if m == nil || m.logger == nil {
		return
	}
	m.logger.Warn(msg, args...)
}

// sessionFor returns the session for one transport kind.
func (m *castManager) sessionFor(kind string) castSession {
	if kind == cast.KindChromecast {
		return m.chrome
	}
	return m.dlna
}

// activeSession returns the session that owns the current handoff.
func (m *castManager) activeSession() castSession {
	m.mu.Lock()
	kind := m.activeKind
	m.mu.Unlock()
	if kind == "" {
		if m.chrome != nil && m.chrome.Connected() {
			return m.chrome
		}
		return m.dlna
	}
	return m.sessionFor(kind)
}

// setClient replaces the daemon surface (used when the router reconnects).
func (m *castManager) setClient(client castRPCClient) {
	m.mu.Lock()
	m.client = client
	m.gateAt = time.Time{}
	m.statusAt = time.Time{}
	m.mu.Unlock()
}

// setLocalLibrary attaches the client-owned offline/mirror stores used by Tier 3 casting.
func (m *castManager) setLocalLibrary(lib castLocalLibrary) {
	m.mu.Lock()
	m.localLib = lib
	m.gateAt = time.Time{}
	m.mu.Unlock()
}

// setArtworkDir configures the sole directory from which client-cached cover
// art may be read and served during cast.prepare.
func (m *castManager) setArtworkDir(dir string) {
	m.mu.Lock()
	m.artworkDir = strings.TrimSpace(dir)
	m.mu.Unlock()
}

func (m *castManager) getArtworkDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.artworkDir
}

// readVerifiedCover validates that coverPath resolves (after EvalSymlinks) to a
// regular file strictly contained inside m.artworkDir, within 512 KiB, and
// matching JPEG/PNG/WebP magic bytes. It never logs or echoes coverPath.
func (m *castManager) readVerifiedCover(coverPath string) ([]byte, string, string, bool) {
	raw := strings.TrimSpace(coverPath)
	if raw == "" {
		return nil, "", "", false
	}
	if strings.HasPrefix(strings.ToLower(raw), "file://") {
		raw = castFileURLToPath(raw)
		if raw == "" {
			return nil, "", "", false
		}
	}
	artDir := m.getArtworkDir()
	if artDir == "" {
		return nil, "", "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Clean(artDir))
	if err != nil {
		return nil, "", "", false
	}
	resolvedRoot, err = filepath.Abs(resolvedRoot)
	if err != nil {
		return nil, "", "", false
	}
	resolvedFile, err := filepath.EvalSymlinks(filepath.Clean(raw))
	if err != nil {
		return nil, "", "", false
	}
	resolvedFile, err = filepath.Abs(resolvedFile)
	if err != nil {
		return nil, "", "", false
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedFile)
	if err != nil || rel == "" || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, "", "", false
	}
	info, err := os.Stat(resolvedFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > cast.MaxCastCoverBytes {
		return nil, "", "", false
	}
	data, err := os.ReadFile(resolvedFile)
	if err != nil {
		return nil, "", "", false
	}
	mime, ok := cast.ValidateCoverImageBytes(data)
	if !ok {
		return nil, "", "", false
	}
	return data, mime, resolvedFile, true
}

// Close stops any live renderer session, local media feeder, and continuous discovery (core shutdown).
func (m *castManager) Close() {
	if m == nil {
		return
	}
	if m.closeCancel != nil {
		m.closeCancel()
	}
	m.stopLiveDiscovery()
	if m.localSrv != nil {
		_ = m.localSrv.Close()
	}
	if m.dlna != nil {
		m.dlna.Close()
	}
	if m.chrome != nil {
		m.chrome.Close()
	}
}

// ensureLiveDiscovery starts the continuous Chromecast discoverer if supported
// by the active Discoverer implementation and enabled in settings.
func (m *castManager) ensureLiveDiscovery() {
	if m == nil || m.mdns == nil || !m.chromecastEnabled() {
		return
	}
	live, ok := m.mdns.(chromecast.LiveDiscoverer)
	if !ok {
		return
	}
	m.liveMu.Lock()
	if m.liveRunning || (m.closeCtx != nil && m.closeCtx.Err() != nil) {
		m.liveMu.Unlock()
		return
	}
	parent := m.closeCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	m.liveCancel = cancel
	m.liveRunning = true
	m.liveMu.Unlock()

	live.Start(ctx, m.onLiveChromecastDevices)
}

// stopLiveDiscovery stops the continuous Chromecast discoverer cleanly.
func (m *castManager) stopLiveDiscovery() {
	if m == nil {
		return
	}
	m.liveMu.Lock()
	cancel := m.liveCancel
	wasRunning := m.liveRunning
	m.liveCancel = nil
	m.liveRunning = false
	m.liveMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasRunning {
		if live, ok := m.mdns.(chromecast.LiveDiscoverer); ok {
			live.Close()
		}
	}
}

// onLiveChromecastDevices merges continuous mDNS/Avahi arrivals into the cached
// device list, updates IPs in place, and emits deduped cast.devices updates.
func (m *castManager) onLiveChromecastDevices(list []cast.Device) {
	if m == nil || !m.chromecastEnabled() {
		return
	}
	if m.closeCtx != nil && m.closeCtx.Err() != nil {
		return
	}
	now := m.now()
	activeUDN := ""
	if session := m.activeSession(); session != nil {
		activeUDN = session.Snapshot().DeviceUDN
	}
	retentionFor := func(udn string) time.Duration {
		if activeUDN != "" && udn == activeUDN {
			return castActiveDeviceGrace
		}
		return castDeviceGrace
	}

	m.mu.Lock()
	previous := append([]cast.Device(nil), m.devices...)
	seen := make(map[string]struct{}, len(previous)+len(list))
	merged := make([]cast.Device, 0, len(previous)+len(list))

	// Keep live DLNA devices as-is.
	for _, old := range previous {
		if old.TransportKind() == cast.KindChromecast {
			continue
		}
		if old.LastSeen.Before(now.Add(-retentionFor(old.UDN))) {
			continue
		}
		key := old.TransportKind() + "|" + old.UDN
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, old)
	}
	// Upsert fresh Chromecast devices (updating IP/Addr/Name in place).
	for _, dev := range list {
		if dev.TransportKind() != cast.KindChromecast {
			continue
		}
		key := dev.TransportKind() + "|" + dev.UDN
		if _, dup := seen[key]; dup {
			continue
		}
		if len(merged) >= castMaxDevices {
			break
		}
		seen[key] = struct{}{}
		merged = append(merged, dev)
	}
	// Retain recently-seen Chromecast devices within their retention window.
	for _, old := range previous {
		if old.TransportKind() != cast.KindChromecast {
			continue
		}
		key := old.TransportKind() + "|" + old.UDN
		if _, dup := seen[key]; dup {
			continue
		}
		if old.LastSeen.Before(now.Add(-retentionFor(old.UDN))) {
			continue
		}
		if len(merged) >= castMaxDevices {
			break
		}
		seen[key] = struct{}{}
		merged = append(merged, old)
	}
	m.devices = merged
	m.devicesAt = now
	m.mu.Unlock()

	views := m.deviceViews(merged)
	sig := castDeviceViewsSignature(views)
	m.liveMu.Lock()
	if sig == m.lastEmitSig {
		m.liveMu.Unlock()
		return
	}
	m.lastEmitSig = sig
	m.liveMu.Unlock()

	m.emit("cast.devices", map[string]any{"devices": views})
}

func castDeviceViewsSignature(views []castDeviceView) string {
	var b strings.Builder
	for _, v := range views {
		b.WriteString(v.Kind)
		b.WriteByte('|')
		b.WriteString(v.UDN)
		b.WriteByte('|')
		b.WriteString(v.Name)
		b.WriteByte('|')
		b.WriteString(v.Model)
		b.WriteByte('|')
		b.WriteString(v.IP)
		b.WriteByte('|')
		b.WriteString(strconv.FormatBool(v.Stale))
		b.WriteByte('|')
		b.WriteString(strconv.FormatBool(v.LastUsed))
		b.WriteByte('\n')
	}
	return b.String()
}

// onEvent forwards session events to the UI as the single cast.state event.
func (m *castManager) onEvent(ev cast.Event) {
	if ev.State == cast.EventLost {
		m.mu.Lock()
		m.activeKind = ""
		m.mu.Unlock()
	}
	connected := false
	deviceUDN := ""
	if ev.State == cast.EventEnded {
		m.mu.Lock()
		kind := m.activeKind
		m.mu.Unlock()
		// A Chromecast session stays connected after end-of-track; only release
		// the active kind when the transport really disconnected.
		if kind != "" {
			sess := m.sessionFor(kind)
			connected = sess.Connected()
			deviceUDN = sess.Snapshot().DeviceUDN
			if !connected {
				m.mu.Lock()
				m.activeKind = ""
				m.mu.Unlock()
			}
		}
	} else if sess := m.activeSession(); sess != nil {
		connected = sess.Connected() || sess.Active()
		deviceUDN = sess.Snapshot().DeviceUDN
	}
	if ev.State == cast.EventLost || ev.State == cast.EventEnded || ev.State == cast.EventIdle {
		m.logInfo("cast.state",
			"state", ev.State,
			"transport", ev.Transport,
			"connected", connected,
			"ended_reason", ev.EndedReason,
			"error_code", ev.ErrorCode,
		)
	}
	m.emit("cast.state", map[string]any{
		"state":                ev.State,
		"device_name":          ev.DeviceName,
		"device_udn":           deviceUDN,
		"connected":            connected,
		"position_ms":          ev.PositionMS,
		"duration_ms":          ev.DurationMS,
		"transport":            ev.Transport,
		"error_code":           ev.ErrorCode,
		"message":              ev.Message,
		"fallback_position_ms": ev.FallbackMS,
		"ended_reason":         ev.EndedReason,
	})
}

// gateFor returns the cached gate, evaluating it at most every 5 s.
func (m *castManager) gateFor(ctx context.Context) castGate {
	m.mu.Lock()
	if !m.gateAt.IsZero() && m.now().Sub(m.gateAt) < castGateTTL {
		gate := m.gate
		m.mu.Unlock()
		return gate
	}
	m.mu.Unlock()

	gate, status := m.evaluateGate(ctx)

	m.mu.Lock()
	m.gate = gate
	m.gateAt = m.now()
	if status != nil {
		m.status = status
		m.statusAt = m.now()
	}
	m.mu.Unlock()
	return gate
}

func (m *castManager) now() time.Time { return time.Now() }

// evaluateGate performs the ordered capability check. The media server is the
// shared dependency; the DLNA face is only required by the DLNA backend, so a
// Chromecast-only setup works with dlna=false. When peerpolisd is disconnected
// or its media server is unavailable, Chromecast remains available if verified
// client-local media exists and the host has a LAN IPv4 for LocalMediaServer.
func (m *castManager) evaluateGate(ctx context.Context) (castGate, *pbv1.MediaServerStatus) {
	chromecastEnabled := m.chromecastEnabled()
	localFallback := func(reason, msg string, status *pbv1.MediaServerStatus) (castGate, *pbv1.MediaServerStatus) {
		m.mu.Lock()
		localLib := m.localLib
		localSrv := m.localSrv
		m.mu.Unlock()
		if chromecastEnabled && localLib != nil && localSrv != nil && localSrv.HasLAN() && localLib.HasLocalMedia(ctx) {
			return castGate{
				Supported: true,
				Backends: map[string]castBackendGate{
					cast.KindDLNA: {
						Supported: false,
						Reason:    reason,
						Message:   msg,
					},
					cast.KindChromecast: {
						Supported: true,
					},
				},
			}, status
		}
		return castGate{Reason: reason, Message: msg}, status
	}

	if m.client == nil || !m.client.IsConnected() {
		return localFallback("not_connected", castCopyNotConnected, nil)
	}
	callCtx, cancel := context.WithTimeout(ctx, castStatusTimeout)
	defer cancel()
	resp, err := m.client.GetMediaServerInfo(callCtx)
	if err != nil {
		if errors.Is(err, daemon.ErrMediaServerUnsupported) {
			return localFallback("unsupported_daemon", castCopyOldDaemon, nil)
		}
		return localFallback("media_server_unreachable", castCopyDisconnected, nil)
	}
	status := resp.GetStatus()
	if status == nil || !status.GetEnabled() {
		return localFallback("media_server_disabled", castCopyDisabled, status)
	}
	candidates := make([]string, 0, len(status.GetLanUrls()))
	for _, raw := range status.GetLanUrls() {
		if trimmed := strings.TrimRight(strings.TrimSpace(raw), "/"); trimmed != "" {
			candidates = append(candidates, trimmed)
		}
	}
	if len(candidates) == 0 {
		return localFallback("media_server_loopback", castCopyLoopback, status)
	}
	base := candidates[0]

	// Reachability is shared: any HTTP answer from any advertised LAN listener
	// proves the device can fetch /media/<id>; fail only if every LAN URL fails.
	reachable := false
	for _, candidate := range candidates {
		if _, err := m.headStatus(ctx, candidate+"/"); err == nil {
			reachable = true
			break
		}
	}
	if !reachable {
		return localFallback("media_server_unreachable", fmt.Sprintf(castCopyNoServer, base), status)
	}
	dlna := castBackendGate{Supported: status.GetDlnaEnabled()}
	if !status.GetDlnaEnabled() {
		dlna.Reason = "dlna_disabled"
		dlna.Message = castCopyDLNA
	}
	chrome := castBackendGate{Supported: chromecastEnabled}
	if !chromecastEnabled {
		chrome.Reason = "chromecast_disabled"
		chrome.Message = castCopyChromecast
	}

	gate := castGate{
		Supported: dlna.Supported || chrome.Supported,
		Backends: map[string]castBackendGate{
			cast.KindDLNA:       dlna,
			cast.KindChromecast: chrome,
		},
	}
	if !gate.Supported {
		switch {
		case !status.GetDlnaEnabled() && !chromecastEnabled:
			gate.Reason = "cast_disabled"
			gate.Message = castCopyCastingOff
		default:
			gate.Reason = "dlna_disabled"
			gate.Message = castCopyDLNA
		}
	}
	return gate, status
}

// headStatus issues one bounded HEAD and returns the status code.
func (m *castManager) headStatus(ctx context.Context, target string) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, castStatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, target, nil)
	if err != nil {
		return 0, err
	}
	res, err := m.http.Do(req)
	if err != nil {
		return 0, err
	}
	_ = res.Body.Close()
	return res.StatusCode, nil
}

// mediaStatus returns the cached media-server status (or the live one).
func (m *castManager) mediaStatus(ctx context.Context) (*pbv1.MediaServerStatus, castGate) {
	gate := m.gateFor(ctx)
	m.mu.Lock()
	status := m.status
	m.mu.Unlock()
	return status, gate
}

// discover runs the enabled sources concurrently and merges the results.
func (m *castManager) discover(ctx context.Context) ([]cast.Device, error) {
	gate := m.gateFor(ctx)
	windowCtx, cancel := context.WithTimeout(ctx, castDiscoveryWall)
	defer cancel()

	var (
		mu      sync.Mutex
		devices []cast.Device
		errs    []error
		wg      sync.WaitGroup
		ran     int
	)
	collect := func(list []cast.Device, err error) {
		mu.Lock()
		defer mu.Unlock()
		if len(list) > 0 {
			devices = append(devices, list...)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if gate.Backends[cast.KindDLNA].Supported {
		ran++
		wg.Add(1)
		go func() {
			defer wg.Done()
			list, err := m.discoverDLNA(windowCtx)
			collect(list, err)
		}()
	}
	if gate.Backends[cast.KindChromecast].Supported {
		m.ensureLiveDiscovery()
		ran++
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.mdns == nil {
				return
			}
			list, err := m.mdns.Browse(windowCtx, castMDNSWindow)
			collect(list, err)
		}()
	}
	wg.Wait()
	if ran == 0 {
		if gate.Supported {
			return nil, nil
		}
		return nil, errors.New(gate.Message)
	}

	seen := make(map[string]struct{}, len(devices))
	chromecastEnabled := m.chromecastEnabled()
	merged := make([]cast.Device, 0, len(devices))
	for _, device := range devices {
		if device.TransportKind() == cast.KindChromecast && !chromecastEnabled {
			continue
		}
		key := device.TransportKind() + "|" + device.UDN
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, device)
		if len(merged) >= castMaxDevices {
			break
		}
	}
	m.mu.Lock()
	previous := append([]cast.Device(nil), m.devices...)
	m.devices = merged
	m.devicesAt = m.now()
	m.mu.Unlock()
	now := m.now()
	for _, old := range previous {
		if old.TransportKind() == cast.KindChromecast && !chromecastEnabled {
			continue
		}
		key := old.TransportKind() + "|" + old.UDN
		if _, dup := seen[key]; dup {
			continue
		}
		if old.LastSeen.Before(now.Add(-m.deviceRetention(old.UDN))) {
			continue
		}
		if len(merged) >= castMaxDevices {
			break
		}
		seen[key] = struct{}{}
		merged = append(merged, old)
	}
	m.mu.Lock()
	m.devices = merged
	m.mu.Unlock()
	if len(merged) == 0 && len(errs) == ran && len(errs) > 0 {
		return nil, errs[0]
	}
	return merged, nil
}

// discoverDLNA runs one bounded SSDP window and fetches the descriptions.
func (m *castManager) discoverDLNA(ctx context.Context) ([]cast.Device, error) {
	responses, err := m.searcher.Search(ctx, castDiscoveryWindow)
	if err != nil {
		return nil, err
	}
	if len(responses) > castMaxDevices {
		responses = responses[:castMaxDevices]
	}
	type fetched struct {
		device cast.Device
		ok     bool
	}
	results := make([]fetched, len(responses))
	sem := make(chan struct{}, castDiscoveryConc)
	var wg sync.WaitGroup
	for i := range responses {
		resp := responses[i]
		wg.Add(1)
		go func(idx int, resp cast.SSDPResponse) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			desc, derr := cast.FetchDescription(ctx, m.http, resp.Location, resp.SourceIP)
			if derr != nil || desc == nil || desc.ControlURL == "" {
				return
			}
			device := cast.Device{
				Kind:           cast.KindDLNA,
				UDN:            firstNonEmpty(resp.UDN, desc.UDN),
				Name:           firstNonEmpty(desc.FriendlyName, "Cast device"),
				Model:          desc.ModelName,
				IP:             locationHost(resp.Location),
				DescriptionURL: resp.Location,
				ControlURL:     desc.ControlURL,
				ServiceType:    desc.ServiceType,
				LastSeen:       m.now(),
				MaxAge:         resp.MaxAge,
			}
			if device.UDN == "" {
				device.UDN = device.DescriptionURL
			}
			results[idx] = fetched{device: device, ok: true}
		}(i, resp)
	}
	wg.Wait()

	seen := make(map[string]struct{}, len(results))
	devices := make([]cast.Device, 0, len(results))
	for _, res := range results {
		if !res.ok {
			continue
		}
		if _, dup := seen[res.device.UDN]; dup {
			continue
		}
		seen[res.device.UDN] = struct{}{}
		devices = append(devices, res.device)
		if len(devices) >= castMaxDevices {
			break
		}
	}
	return devices, nil
}

// prepare resolves the current track across all three tiers (daemon unified
// library, daemon loopback stream proxy, and verified client-local media
// feeder) and stores a short-lived prepare token.
func (m *castManager) prepare(ctx context.Context, device cast.Device, in castTrackRequest) (string, castPrepare, *cast.Error) {
	status, gate := m.mediaStatus(ctx)
	if !gate.Supported {
		code := gate.Reason
		if code == "" {
			code = "media_server_unreachable"
		}
		return "", castPrepare{}, cast.NewError(code, gate.Message)
	}
	daemonReady := m.client != nil && m.client.IsConnected() &&
		status != nil && status.GetEnabled() && len(status.GetLanUrls()) > 0

	var (
		handoff  *castHandoff
		tier     string
		tier1Err *cast.Error
		tier2Err *cast.Error
	)

	// Tier 1: Daemon Unified Library (/media/tr<hash>).
	if daemonReady {
		handoff, tier1Err = m.resolveHandoff(ctx, status, device, in)
		if handoff != nil {
			tier = "tier1_library"
		}
	}

	// Tier 2: Daemon Loopback Stream Proxy (/cast/<token>) for http(s):// streams only.
	if handoff == nil && daemonReady && isCastHTTPStreamURL(in.StreamURL) {
		if tier1Err == nil || cast.ErrorCode(tier1Err) == "track_not_in_library" {
			handoff, tier2Err = m.registerCastSource(ctx, status, device, in)
			if handoff != nil {
				tier = "tier2_proxy"
			}
		}
	}

	// Tier 3: Client Local Cast Media Feeder (/client-cast/<token>) for verified
	// client-owned OfflinePinStore / MirrorStore files.
	if handoff == nil {
		var tier3Err *cast.Error
		handoff, tier3Err = m.prepareLocalFile(ctx, device, in)
		if handoff != nil {
			tier = "tier3_local"
		}
		if handoff == nil && tier3Err != nil && !daemonReady {
			m.logWarn("cast.prepare.failed", "kind", device.TransportKind(), "code", tier3Err.Code)
			return "", castPrepare{}, tier3Err
		}
	}

	if handoff == nil {
		var failErr *cast.Error
		switch {
		case !daemonReady:
			failErr = cast.NewError("track_not_available_offline", castCopyOfflineOnly)
		case tier2Err != nil:
			failErr = tier2Err
		case tier1Err != nil:
			failErr = tier1Err
		default:
			failErr = cast.NewError("track_not_in_library", castCopyNotLibrary)
		}
		m.logWarn("cast.prepare.failed", "kind", device.TransportKind(), "code", failErr.Code)
		return "", castPrepare{}, failErr
	}
	m.logInfo("cast.prepare.ok",
		"kind", device.TransportKind(),
		"tier", tier,
		"mime", handoff.mimeType,
		"has_art", strings.TrimSpace(handoff.track.ArtURL) != "",
		"duration_ms", handoff.durationMS,
	)
	entry := castPrepare{
		device:     device,
		handoff:    *handoff,
		title:      handoff.title,
		durationMS: handoff.durationMS,
		expires:    m.now().Add(castPrepareTTL),
	}
	token, err := castRandomToken()
	if err != nil {
		return "", castPrepare{}, cast.NewError("internal", "Could not prepare the cast.")
	}
	m.mu.Lock()
	if len(m.prepares) >= castPrepareMax {
		for key, existing := range m.prepares {
			if m.now().After(existing.expires) {
				delete(m.prepares, key)
			}
		}
		if len(m.prepares) >= castPrepareMax {
			for key := range m.prepares {
				delete(m.prepares, key)
				break
			}
		}
	}
	m.prepares[token] = entry
	m.mu.Unlock()
	public := castPrepare{
		device:     entry.device,
		title:      entry.title,
		durationMS: entry.durationMS,
		expires:    entry.expires,
	}
	return token, public, nil
}

// takePrepare consumes one prepare token (single use).
func (m *castManager) takePrepare(token string) (castPrepare, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.prepares[token]
	if !ok {
		return castPrepare{}, false
	}
	delete(m.prepares, token)
	if m.now().After(entry.expires) {
		return castPrepare{}, false
	}
	return entry, true
}

// resolveHandoff maps the current track to a media-server object id and URL.
func (m *castManager) resolveHandoff(ctx context.Context, status *pbv1.MediaServerStatus, device cast.Device, in castTrackRequest) (*castHandoff, *cast.Error) {
	callCtx, cancel := context.WithTimeout(ctx, castResolveTimeout)
	defer cancel()

	var (
		item      *pbv1.LibraryItemInfo
		oldDaemon bool
	)
	if cid := normalizeCastContentID(in.ContentID); cid != "" {
		resp, err := m.client.ResolveLibraryPath(callCtx, &pbv1.LibraryKey{ContentId: cid})
		if err != nil {
			if errors.Is(err, daemon.ErrFeatureUnsupported) {
				return nil, castResolveError(err)
			}
		} else if resp.GetFound() && resp.GetItem() != nil {
			item = resp.GetItem()
		}
	}
	if item == nil {
		if root, ok := parseCastPiecesRoot(in.PiecesRoot); ok {
			resp, err := m.client.ResolveLibraryPath(callCtx, &pbv1.LibraryKey{PiecesRoot: root})
			if err != nil {
				if errors.Is(err, daemon.ErrFeatureUnsupported) {
					return nil, castResolveError(err)
				}
			} else if resp.GetFound() && resp.GetItem() != nil {
				item = resp.GetItem()
			}
		}
	}
	if item == nil {
		var contentID string
		var ok bool
		contentID, ok, oldDaemon = m.matchManifest(callCtx, in)
		if oldDaemon {
			return nil, cast.NewError("track_not_in_library", castCopyOldManifest)
		}
		if !ok {
			return nil, cast.NewError("track_not_in_library", castCopyNotLibrary)
		}
		resp, err := m.client.ResolveLibraryPath(callCtx, &pbv1.LibraryKey{ContentId: contentID})
		if err != nil {
			return nil, castResolveError(err)
		}
		if !resp.GetFound() || resp.GetItem() == nil {
			return nil, cast.NewError("track_not_in_library", castCopyNotLibrary)
		}
		item = resp.GetItem()
	}

	objectID := castObjectIDFromItemID(item.GetItemId())
	if objectID == "" {
		return nil, cast.NewError("track_not_in_library", castCopyNotLibrary)
	}
	lanURLs := status.GetLanUrls()
	ranked := rankCastMediaBasesWithNets(lanURLs, device.IP, m.ifaceNets(), "")
	if len(ranked) == 0 {
		return nil, cast.NewError("media_server_unreachable", fmt.Sprintf(castCopyNoServer, strings.Join(lanURLs, ", ")))
	}
	mediaURL := ""
	selectedBase := ""
	for _, candidate := range ranked {
		probe := candidate + "/media/" + url.PathEscape(objectID)
		if m.preflightMedia(ctx, probe) {
			mediaURL = probe
			selectedBase = candidate
			break
		}
	}
	if mediaURL == "" {
		return nil, cast.NewError("media_not_found", castCopyNoMedia)
	}

	title := firstNonEmpty(item.GetTitle(), in.Title)
	artist := firstNonEmpty(item.GetArtist(), in.ArtistName)
	album := firstNonEmpty(item.GetAlbum(), in.Album)
	albumArtist := firstNonEmpty(item.GetAlbumArtist(), in.AlbumArtist)
	trackNum := int(item.GetTrackNo())
	if trackNum <= 0 && in.TrackNumber > 0 {
		trackNum = in.TrackNumber
	}
	duration := in.DurationMS
	if duration <= 0 {
		duration = 0
	}
	mimeType := cast.InferAudioMIME(
		firstNonEmpty(item.GetMimeType(), in.ContentType),
		firstNonEmpty(item.GetCodec(), in.Codec),
		firstNonEmpty(item.GetRelPath(), mediaURL),
	)

	artURL := ""
	if selectedBase != "" {
		artProbe := selectedBase + "/art/" + url.PathEscape(objectID)
		if m.preflightMedia(ctx, artProbe) {
			artURL = artProbe
		}
	}
	if artURL == "" {
		if _, coverMime, resolvedCover, ok := m.readVerifiedCover(in.CoverPath); ok {
			m.mu.Lock()
			localSrv := m.localSrv
			artDir := m.artworkDir
			m.mu.Unlock()
			if localSrv != nil && localSrv.HasLAN() && artDir != "" {
				if artRel, _, _, _, artErr := localSrv.RegisterArt(resolvedCover, []string{artDir}, coverMime); artErr == nil {
					if localBase := pickCastMediaBaseWithNets(localSrv.LANURLs(), device.IP, m.ifaceNets()); localBase != "" {
						artURL = localBase + artRel
					}
				}
			}
		}
	}

	track := cast.Track{
		ObjectID:    objectID,
		Title:       title,
		Artist:      artist,
		Album:       album,
		AlbumArtist: albumArtist,
		TrackNumber: trackNum,
		ArtURL:      artURL,
		MimeType:    mimeType,
		SizeBytes:   castSizeBytes(item.GetSizeBytes()),
		DurationMS:  duration,
		MediaURL:    mediaURL,
	}
	handoff := &castHandoff{
		device:     device,
		track:      track,
		objectID:   objectID,
		mediaURL:   mediaURL,
		metadata:   cast.DIDL(track),
		title:      title,
		durationMS: duration,
		mimeType:   mimeType,
		sizeBytes:  castSizeBytes(item.GetSizeBytes()),
	}
	return handoff, nil
}

// registerCastSource exposes the track the local player is already streaming
// through the core's loopback stream proxy, so non-library sources can cast.
func (m *castManager) registerCastSource(ctx context.Context, status *pbv1.MediaServerStatus, device cast.Device, in castTrackRequest) (*castHandoff, *cast.Error) {
	if len(status.GetLanUrls()) == 0 {
		return nil, cast.NewError("media_server_loopback", castCopyLoopback)
	}
	callCtx, cancel := context.WithTimeout(ctx, castResolveTimeout)
	defer cancel()
	mimeType := cast.InferAudioMIME(in.ContentType, in.Codec, in.StreamURL)
	artBytes, artMime, _, hasArt := m.readVerifiedCover(in.CoverPath)
	resp, err := m.client.RegisterCastStream(callCtx, &pbv1.RegisterCastStreamRequest{
		StreamUrl:   strings.TrimSpace(in.StreamURL),
		ContentType: mimeType,
		DurationMs:  in.DurationMS,
		ArtBytes:    artBytes,
		ArtMime:     artMime,
	})
	if err != nil && hasArt {
		// Older daemon or strict validation rejected artwork bytes: retry once
		// without artwork so audio playback always succeeds.
		resp, err = m.client.RegisterCastStream(callCtx, &pbv1.RegisterCastStreamRequest{
			StreamUrl:   strings.TrimSpace(in.StreamURL),
			ContentType: mimeType,
			DurationMs:  in.DurationMS,
		})
	}
	if err != nil {
		return nil, cast.NewError("stream_not_castable", castCopyStreamFailed)
	}
	path := strings.TrimSpace(resp.GetPath())
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, cast.NewError("stream_not_castable", castCopyStreamFailed)
	}
	ranked := rankCastMediaBasesWithNets(status.GetLanUrls(), device.IP, m.ifaceNets(), "")
	if len(ranked) == 0 {
		return nil, cast.NewError("media_server_loopback", castCopyLoopback)
	}
	base := ranked[0]
	if len(ranked) > 1 {
		for _, candidate := range ranked {
			if _, herr := m.headStatus(ctx, candidate+"/"); herr == nil {
				base = candidate
				break
			}
		}
	}
	mediaURL := base + path
	artURL := ""
	if artPath := strings.TrimSpace(resp.GetArtPath()); strings.HasPrefix(artPath, "/") {
		artURL = base + artPath
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "Now playing"
	}
	trackNum := in.TrackNumber
	if trackNum < 0 {
		trackNum = 0
	}
	track := cast.Track{
		Title:       title,
		Artist:      in.ArtistName,
		Album:       in.Album,
		AlbumArtist: strings.TrimSpace(in.AlbumArtist),
		TrackNumber: trackNum,
		ArtURL:      artURL,
		MimeType:    mimeType,
		DurationMS:  in.DurationMS,
		MediaURL:    mediaURL,
	}
	return &castHandoff{
		device:     device,
		track:      track,
		mediaURL:   mediaURL,
		metadata:   cast.DIDL(track),
		title:      title,
		durationMS: in.DurationMS,
		mimeType:   mimeType,
	}, nil
}

// prepareLocalFile resolves a verified client-owned file (OfflinePinStore or
// MirrorStore) and registers it on cast.LocalMediaServer (/client-cast/<token>).
// It NEVER trusts an arbitrary file:// path not owned by those stores.
func (m *castManager) prepareLocalFile(ctx context.Context, device cast.Device, in castTrackRequest) (*castHandoff, *cast.Error) {
	m.mu.Lock()
	localLib := m.localLib
	localSrv := m.localSrv
	m.mu.Unlock()
	if localLib == nil || localSrv == nil {
		return nil, nil
	}
	localFile, found := localLib.FindForTrack(ctx, in)
	if !found || localFile == nil {
		return nil, nil
	}
	if !localSrv.HasLAN() {
		return nil, cast.NewError("media_server_loopback", castCopyLoopback)
	}
	mimeHint := cast.InferAudioMIME(firstNonEmpty(in.ContentType, localFile.MimeType), in.Codec, localFile.AbsPath)
	relPath, mimeType, sizeBytes, _, err := localSrv.RegisterFile(
		localFile.AbsPath,
		localFile.Roots,
		mimeHint,
	)
	if err != nil {
		return nil, cast.NewError("stream_not_castable", castCopyStreamFailed)
	}
	lanURLs := localSrv.LANURLs()
	base := pickCastMediaBaseWithNets(lanURLs, device.IP, m.ifaceNets())
	if base == "" {
		return nil, cast.NewError("media_server_loopback", castCopyLoopback)
	}
	mediaURL := base + relPath
	artURL := ""
	if _, coverMime, resolvedCover, ok := m.readVerifiedCover(in.CoverPath); ok {
		if artDir := m.getArtworkDir(); artDir != "" {
			if artRel, _, _, _, artErr := localSrv.RegisterArt(resolvedCover, []string{artDir}, coverMime); artErr == nil {
				artURL = base + artRel
			}
		}
	}
	title := firstNonEmpty(in.Title, localFile.Title, "Now playing")
	artist := firstNonEmpty(in.ArtistName, localFile.Artist)
	album := firstNonEmpty(in.Album, localFile.Album)
	duration := in.DurationMS
	if duration < 0 {
		duration = 0
	}
	trackNum := in.TrackNumber
	if trackNum < 0 {
		trackNum = 0
	}
	track := cast.Track{
		Title:       title,
		Artist:      artist,
		Album:       album,
		AlbumArtist: strings.TrimSpace(in.AlbumArtist),
		TrackNumber: trackNum,
		ArtURL:      artURL,
		MimeType:    mimeType,
		SizeBytes:   sizeBytes,
		DurationMS:  duration,
		MediaURL:    mediaURL,
	}
	return &castHandoff{
		device:     device,
		track:      track,
		mediaURL:   mediaURL,
		metadata:   cast.DIDL(track),
		title:      title,
		durationMS: duration,
		mimeType:   mimeType,
		sizeBytes:  sizeBytes,
	}, nil
}

func isCastHTTPStreamURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	return (scheme == "http" || scheme == "https") && parsed.Host != ""
}

func castResolveError(err error) *cast.Error {
	if errors.Is(err, daemon.ErrFeatureUnsupported) {
		return cast.NewError("track_not_in_library", castCopyOldManifest)
	}
	return cast.NewError("track_not_in_library", castCopyNotLibrary)
}

// matchManifest finds the best present daemon library track matching title and
// artist. Exact (title, artist, album) matches are preferred; if none match,
// (title, artist) matches are used so album edition differences (e.g. Deluxe)
// or missing album tags never block casting. When multiple present versions
// exist (e.g. FLAC + MP3), the best copy is chosen deterministically.
func (m *castManager) matchManifest(ctx context.Context, in castTrackRequest) (contentID string, ok bool, oldDaemon bool) {
	title := normalizeCastText(in.Title)
	artist := normalizeCastText(in.ArtistName)
	if title == "" {
		return "", false, false
	}
	album := normalizeCastText(in.Album)
	var (
		offset       uint32
		scanned      int
		exactMatches []*pbv1.ManifestTrack
		looseMatches []*pbv1.ManifestTrack
	)
	for page := 0; page < castManifestMaxPages && scanned < castManifestMaxScan; page++ {
		resp, err := m.client.ExportLibraryManifest(ctx, &pbv1.ExportLibraryManifestRequest{
			Section: pbv1.ManifestSection_MANIFEST_SECTION_TRACKS,
			Offset:  offset,
			Limit:   castManifestPageSize,
		})
		if err != nil {
			if errors.Is(err, daemon.ErrFeatureUnsupported) {
				return "", false, true
			}
			return "", false, false
		}
		for _, tr := range resp.GetTracks() {
			scanned++
			if !strings.EqualFold(strings.TrimSpace(tr.GetState()), "present") {
				continue
			}
			if normalizeCastText(tr.GetTitle()) != title {
				continue
			}
			if artist != "" {
				trArtist := normalizeCastText(tr.GetArtist())
				trAlbumArtist := normalizeCastText(tr.GetAlbumArtist())
				if trArtist != artist && trAlbumArtist != artist {
					continue
				}
			}
			if normalizeCastContentID(tr.GetContentId()) == "" {
				continue
			}
			if album == "" || normalizeCastText(tr.GetAlbum()) == album {
				exactMatches = append(exactMatches, tr)
			} else {
				looseMatches = append(looseMatches, tr)
			}
		}
		next := resp.GetNextOffset()
		if next <= offset || next >= resp.GetTotal() {
			break
		}
		offset = next
	}
	if best := pickBestManifestMatch(exactMatches); best != "" {
		return best, true, false
	}
	if best := pickBestManifestMatch(looseMatches); best != "" {
		return best, true, false
	}
	return "", false, false
}

func pickBestManifestMatch(candidates []*pbv1.ManifestTrack) string {
	if len(candidates) == 0 {
		return ""
	}
	isLossless := func(tr *pbv1.ManifestTrack) bool {
		codec := strings.ToLower(strings.TrimSpace(tr.GetCodec()))
		mime := strings.ToLower(strings.TrimSpace(tr.GetMimeType()))
		return codec == "flac" || codec == "alac" || codec == "wav" || codec == "aiff" || codec == "wavpack" ||
			strings.Contains(mime, "flac") || strings.Contains(mime, "wav") || strings.Contains(mime, "aiff")
	}
	best := candidates[0]
	for _, cur := range candidates[1:] {
		bestLossless := isLossless(best)
		curLossless := isLossless(cur)
		if curLossless != bestLossless {
			if curLossless {
				best = cur
			}
			continue
		}
		if cur.GetBitrateKbps() != best.GetBitrateKbps() {
			if cur.GetBitrateKbps() > best.GetBitrateKbps() {
				best = cur
			}
			continue
		}
		if cur.GetSizeBytes() != best.GetSizeBytes() {
			if cur.GetSizeBytes() > best.GetSizeBytes() {
				best = cur
			}
			continue
		}
		if normalizeCastContentID(cur.GetContentId()) < normalizeCastContentID(best.GetContentId()) {
			best = cur
		}
	}
	return normalizeCastContentID(best.GetContentId())
}

// preflightMedia verifies the media server will serve the track to the LAN.
func (m *castManager) preflightMedia(ctx context.Context, mediaURL string) bool {
	reqCtx, cancel := context.WithTimeout(ctx, castPreflightTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, mediaURL, nil)
	if err != nil {
		return false
	}
	res, err := m.http.Do(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent
}

// start performs the handoff through the cast session.
func (m *castManager) start(ctx context.Context, token, deviceUDN string, positionMS int64, localPaused bool) (cast.Snapshot, *cast.Error) {
	if !localPaused {
		return cast.Snapshot{}, cast.NewError("local_playing", "Pause local playback before casting.")
	}
	entry, ok := m.takePrepare(token)
	if !ok {
		return cast.Snapshot{}, cast.NewError("stale_prepare", castCopyExpired)
	}
	if deviceUDN != "" && entry.device.UDN != deviceUDN {
		return cast.Snapshot{}, cast.NewError("renderer_unreachable", "This cast device is no longer available.")
	}
	if entry.device.TransportKind() == cast.KindChromecast && !m.chromecastEnabled() {
		return cast.Snapshot{}, cast.NewError("chromecast_disabled", castCopyChromecast)
	}
	if positionMS < 0 {
		positionMS = 0
	}
	if entry.durationMS > 0 && positionMS > entry.durationMS {
		positionMS = entry.durationMS
	}
	kind := entry.device.TransportKind()
	otherKind := cast.KindChromecast
	if kind == cast.KindChromecast {
		otherKind = cast.KindDLNA
	}
	if other := m.sessionFor(otherKind); other != nil && (other.Active() || other.Connected()) {
		return cast.Snapshot{}, cast.NewError("already_casting", "Already casting to another device.")
	}
	session := m.sessionFor(kind)
	snap := session.Snapshot()
	warm := (session.Connected() || session.Active()) && snap.DeviceUDN == entry.device.UDN
	budget := castStartTimeout
	if kind == cast.KindChromecast {
		if warm {
			budget = castChromecastWarmStartTimeout
		} else {
			budget = castChromecastStartTimeout
		}
	}
	startedAt := m.now()
	m.logInfo("cast.start.begin", "kind", kind, "warm", warm, "budget_ms", budget.Milliseconds())
	startCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	req := cast.StartRequest{
		Device:      entry.device,
		Track:       entry.handoff.track,
		MediaURL:    entry.handoff.mediaURL,
		Metadata:    entry.handoff.metadata,
		PositionMS:  positionMS,
		DurationMS:  entry.durationMS,
		LocalPaused: localPaused,
	}
	var err error
	if warm {
		err = session.Load(startCtx, req)
	} else {
		err = session.Start(startCtx, req)
	}
	elapsedMS := m.now().Sub(startedAt).Milliseconds()
	if err != nil {
		code := cast.ErrorCode(err)
		if code == "" {
			code = "renderer_unreachable"
		}
		m.logWarn("cast.start.failed", "kind", kind, "warm", warm, "code", code, "elapsed_ms", elapsedMS)
		return cast.Snapshot{}, cast.NewError(code, err.Error())
	}
	m.mu.Lock()
	m.activeKind = kind
	m.mu.Unlock()
	m.rememberDevice(entry.device)
	outSnap := session.Snapshot()
	m.logInfo("cast.start.ok",
		"kind", kind,
		"warm", warm,
		"transport", outSnap.Transport,
		"duration_ms", outSnap.DurationMS,
		"elapsed_ms", elapsedMS,
	)
	return outSnap, nil
}

// rememberDevice persists the last renderer (identity + endpoints only).
func (m *castManager) rememberDevice(device cast.Device) {
	if m.settings == nil {
		return
	}
	_, _ = m.settings.Mutate(func(s *config.Settings) error {
		s.Cast.LastDeviceUDN = device.UDN
		s.Cast.LastDeviceName = device.Name
		s.Cast.LastDeviceKind = device.TransportKind()
		s.Cast.LastDeviceAddr = device.Addr
		s.Cast.LastDescriptionURL = device.DescriptionURL
		s.Cast.LastControlURL = device.ControlURL
		return nil
	})
}

// forgetDevice clears the persisted last renderer.
func (m *castManager) forgetDevice() {
	if m.settings == nil {
		return
	}
	_, _ = m.settings.Mutate(func(s *config.Settings) error {
		s.Cast = config.CastSettings{}
		return nil
	})
}

// devicesSnapshot returns the cached device list and its age.
func (m *castManager) devicesSnapshot() ([]cast.Device, time.Time) {
	chromecastEnabled := m.chromecastEnabled()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cast.Device, 0, len(m.devices))
	for _, device := range m.devices {
		if device.TransportKind() == cast.KindChromecast && !chromecastEnabled {
			continue
		}
		out = append(out, device)
	}
	return out, m.devicesAt
}

// deviceRetention returns how long a discovered device stays in the list when a
// refresh misses it. The device that owns the live cast is kept twice as long.
func (m *castManager) deviceRetention(udn string) time.Duration {
	activeUDN := ""
	if session := m.activeSession(); session != nil {
		activeUDN = session.Snapshot().DeviceUDN
	}
	if activeUDN != "" && udn == activeUDN {
		return castActiveDeviceGrace
	}
	return castDeviceGrace
}

// chromecastEnabled reports the user preference (default on).
func (m *castManager) chromecastEnabled() bool {
	if m.settings == nil {
		return true
	}
	return m.settings.Get().Cast.ChromecastCastingEnabled()
}

// invalidateGate forces the next cast.status/discover to re-evaluate after a
// setting change (the gate is otherwise cached for a few seconds).
func (m *castManager) invalidateGate() {
	m.mu.Lock()
	m.gateAt = time.Time{}
	m.mu.Unlock()
	if !m.chromecastEnabled() {
		m.stopLiveDiscovery()
		m.mu.Lock()
		kept := make([]cast.Device, 0, len(m.devices))
		for _, device := range m.devices {
			if device.TransportKind() != cast.KindChromecast {
				kept = append(kept, device)
			}
		}
		m.devices = kept
		m.mu.Unlock()
		m.liveMu.Lock()
		m.lastEmitSig = ""
		m.liveMu.Unlock()
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

type castTrackRequest struct {
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	Album         string `json:"album_title"`
	AlbumArtist   string `json:"album_artist"`
	TrackNumber   int    `json:"track_number"`
	CoverPath     string `json:"cover_path"`
	Codec         string `json:"codec"`
	DurationMS    int64  `json:"duration_ms"`
	TrackKey      string `json:"track_key"`
	RecordingMBID string `json:"recording_mbid"`
	CandidateID   string `json:"candidate_id"`
	ContentID     string `json:"content_id"`
	PiecesRoot    string `json:"pieces_root"`
	// StreamURL lets a non-library track that is already playing locally be
	// proxied by the core's cast stream endpoint (UI M66.5) or matched to a
	// verified client-local file (UI M66.10.1).
	StreamURL   string `json:"stream_url"`
	ContentType string `json:"content_type"`
}

// CastDiscoveryDiagnosticsDTO is the redacted casting discovery projection
// exposed in diagnostics.get and support bundles (zero IPs, URLs, or names).
type CastDiscoveryDiagnosticsDTO struct {
	AvahiActive       bool     `json:"avahi_active"`
	MDNSActive        bool     `json:"mdns_active"`
	ContinuousRunning bool     `json:"continuous_running"`
	Interfaces        []string `json:"interfaces,omitempty"`
	DevicesCount      int      `json:"devices_count"`
	ChromecastCount   int      `json:"chromecast_count"`
	DLNACount         int      `json:"dlna_count"`
	LastErrorCode     string   `json:"last_error_code,omitempty"`
}

// CastMediaServerDiagnosticsDTO exposes port hints only (never hosts, IPs, or URLs).
type CastMediaServerDiagnosticsDTO struct {
	DaemonLANAvailable  bool `json:"daemon_lan_available"`
	DaemonPort          int  `json:"daemon_port,omitempty"`
	ClientFeederRunning bool `json:"client_feeder_running"`
	ClientFeederPort    int  `json:"client_feeder_port,omitempty"`
}

// CastSessionDiagnosticsDTO exposes redacted cast session health.
type CastSessionDiagnosticsDTO struct {
	ActiveKind            string `json:"active_kind,omitempty"`
	State                 string `json:"state"`
	Connected             bool   `json:"connected"`
	Transport             string `json:"transport,omitempty"`
	LastErrorCode         string `json:"last_error_code,omitempty"`
	LastDetailedErrorCode int    `json:"last_detailed_error_code,omitempty"`
}

// CastDiagnosticsDTO is the strictly redacted casting diagnostics summary.
type CastDiagnosticsDTO struct {
	ChromecastEnabled bool                          `json:"chromecast_enabled"`
	Supported         bool                          `json:"supported"`
	GateReason        string                        `json:"gate_reason,omitempty"`
	Discovery         CastDiscoveryDiagnosticsDTO   `json:"discovery"`
	MediaServer       CastMediaServerDiagnosticsDTO `json:"media_server"`
	Session           CastSessionDiagnosticsDTO     `json:"session"`
}

func (m *castManager) diagnosticsSnapshot(ctx context.Context) *CastDiagnosticsDTO {
	if m == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	gate := m.gateFor(ctx)
	devices, _ := m.devicesSnapshot()
	ccCount, dlnaCount := 0, 0
	for _, dev := range devices {
		if dev.TransportKind() == cast.KindChromecast {
			ccCount++
		} else {
			dlnaCount++
		}
	}

	m.mu.Lock()
	status := m.status
	activeKind := m.activeKind
	localSrv := m.localSrv
	mdns := m.mdns
	chrome := m.chrome
	m.mu.Unlock()

	m.liveMu.Lock()
	liveRunning := m.liveRunning
	m.liveMu.Unlock()

	disc := CastDiscoveryDiagnosticsDTO{
		ContinuousRunning: liveRunning,
		DevicesCount:      len(devices),
		ChromecastCount:   ccCount,
		DLNACount:         dlnaCount,
	}
	if diagProvider, ok := mdns.(interface {
		DiagnosticsSnapshot() chromecast.DiscoveryDiagnostics
	}); ok {
		dd := diagProvider.DiagnosticsSnapshot()
		disc.AvahiActive = dd.AvahiActive
		disc.MDNSActive = dd.MDNSActive
		if dd.ContinuousRunning {
			disc.ContinuousRunning = true
		}
		if len(dd.Interfaces) > 0 {
			disc.Interfaces = append([]string(nil), dd.Interfaces...)
		}
		disc.LastErrorCode = sanitizeCastDiagCode(dd.LastErrorCode)
	}

	ms := CastMediaServerDiagnosticsDTO{}
	if status != nil && status.GetEnabled() && len(status.GetLanUrls()) > 0 {
		for _, raw := range status.GetLanUrls() {
			if p := extractURLPort(raw); p > 0 {
				ms.DaemonLANAvailable = true
				ms.DaemonPort = p
				break
			}
		}
	}
	if localSrv != nil {
		if port := localSrv.Port(); port > 0 {
			ms.ClientFeederRunning = true
			ms.ClientFeederPort = port
		}
	}

	sessDiag := CastSessionDiagnosticsDTO{
		ActiveKind: sanitizeCastDiagCode(activeKind),
		State:      cast.StateIdle,
	}
	if chromeDiag, ok := chrome.(interface {
		DiagnosticsSnapshot() chromecast.SessionDiagnostics
	}); ok &&
		(activeKind == cast.KindChromecast || activeKind == "") {
		sd := chromeDiag.DiagnosticsSnapshot()
		sessDiag.State = sanitizeCastDiagCode(sd.State)
		if sessDiag.State == "" {
			sessDiag.State = cast.StateIdle
		}
		sessDiag.Connected = sd.Connected
		sessDiag.Transport = sanitizeCastDiagCode(sd.Transport)
		sessDiag.LastErrorCode = sanitizeCastDiagCode(sd.LastErrorCode)
		sessDiag.LastDetailedErrorCode = sd.LastDetailedErrorCode
		if sd.Connected && sessDiag.ActiveKind == "" {
			sessDiag.ActiveKind = cast.KindChromecast
		}
	} else if active := m.activeSession(); active != nil {
		snap := active.Snapshot()
		sessDiag.State = sanitizeCastDiagCode(snap.State)
		if sessDiag.State == "" {
			sessDiag.State = cast.StateIdle
		}
		sessDiag.Connected = active.Connected() || active.Active()
		sessDiag.Transport = sanitizeCastDiagCode(snap.Transport)
		sessDiag.LastErrorCode = sanitizeCastDiagCode(snap.ErrorCode)
	}

	return &CastDiagnosticsDTO{
		ChromecastEnabled: m.chromecastEnabled(),
		Supported:         gate.Supported,
		GateReason:        sanitizeCastDiagCode(gate.Reason),
		Discovery:         disc,
		MediaServer:       ms,
		Session:           sessDiag,
	}
}

func extractURLPort(raw string) int {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return 0
	}
	portStr := parsed.Port()
	if portStr == "" {
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

// sanitizeCastDiagCode restricts diagnostics enum/error codes to short
// alphanumeric/underscore tokens so raw paths, URLs, or tokens can never slip in.
func sanitizeCastDiagCode(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if len(raw) > 48 {
		raw = raw[:48]
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return ""
		}
	}
	return raw
}

type castPrepareRequest struct {
	DeviceUDN string           `json:"device_udn"`
	Track     castTrackRequest `json:"track"`
}

type castConnectRequest struct {
	DeviceUDN string `json:"device_udn"`
}

type castStartRequest struct {
	PrepareID   string `json:"prepare_id"`
	DeviceUDN   string `json:"device_udn"`
	PositionMS  int64  `json:"position_ms"`
	LocalPaused bool   `json:"local_paused"`
}

type castTransportRequest struct {
	Action     string `json:"action"`
	PositionMS int64  `json:"position_ms"`
}

type castStopRequest struct {
	Reason string `json:"reason"`
}

type castDeviceView struct {
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
	UDN       string `json:"udn"`
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	IP        string `json:"ip,omitempty"`
	LastSeen  int64  `json:"last_seen_ms"`
	Stale     bool   `json:"stale"`
	LastUsed  bool   `json:"last_used"`
}

type castSessionView struct {
	State      string `json:"state"`
	Connected  bool   `json:"connected"`
	DeviceName string `json:"device_name,omitempty"`
	DeviceUDN  string `json:"device_udn,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Transport  string `json:"transport,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Message    string `json:"message,omitempty"`
	FallbackMS int64  `json:"fallback_position_ms,omitempty"`
}

type castStatusResponse struct {
	Capability   castGate        `json:"capability"`
	Session      castSessionView `json:"session"`
	DevicesCount int             `json:"devices_count"`
	DevicesAgeMS int64           `json:"devices_age_ms"`
}

func castSessionSnapshot(snap cast.Snapshot, connected bool) castSessionView {
	return castSessionView{
		State:      snap.State,
		Connected:  connected,
		DeviceName: snap.DeviceName,
		DeviceUDN:  snap.DeviceUDN,
		PositionMS: snap.PositionMS,
		DurationMS: snap.DurationMS,
		Transport:  snap.Transport,
		ErrorCode:  snap.ErrorCode,
		Message:    snap.Message,
		FallbackMS: snap.FallbackMS,
	}
}

func (r *Router) castManagerOrNil() *castManager {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.castMgr
}

func (r *Router) handleCastStatus(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "cast.status"); err != nil {
		return EncodeError(err)
	}
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeOK(castStatusResponse{Capability: castGate{Reason: "not_connected", Message: castCopyNotConnected}})
	}
	gate := m.gateFor(ctx)
	if gate.Backends[cast.KindChromecast].Supported {
		m.ensureLiveDiscovery()
	}
	session := m.activeSession()
	snap := session.Snapshot()
	connected := session.Connected() || session.Active()
	devices, at := m.devicesSnapshot()
	age := int64(0)
	if !at.IsZero() {
		age = m.now().Sub(at).Milliseconds()
	}
	return EncodeOK(castStatusResponse{
		Capability:   gate,
		Session:      castSessionSnapshot(snap, connected),
		DevicesCount: len(devices),
		DevicesAgeMS: age,
	})
}

func (r *Router) handleCastDevices(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "cast.devices"); err != nil {
		return EncodeError(err)
	}
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeOK(map[string]any{"devices": []castDeviceView{}, "age_ms": 0})
	}
	devices, at := m.devicesSnapshot()
	views := m.deviceViews(devices)
	age := int64(0)
	if !at.IsZero() {
		age = m.now().Sub(at).Milliseconds()
	}
	return EncodeOK(map[string]any{"devices": views, "age_ms": age})
}

func (r *Router) handleCastDiscover(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "cast.discover"); err != nil {
		return EncodeError(err)
	}
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeOK(map[string]any{
			"devices":       []castDeviceView{},
			"capability":    castGate{Reason: "not_connected", Message: castCopyNotConnected},
			"scanned_at_ms": 0,
			"truncated":     false,
		})
	}
	gate := m.gateFor(ctx)
	if !gate.Supported {
		return EncodeOK(map[string]any{
			"devices":       []castDeviceView{},
			"capability":    gate,
			"scanned_at_ms": 0,
			"truncated":     false,
		})
	}
	devices, err := m.discover(ctx)
	if err != nil {
		return EncodeOK(map[string]any{
			"devices":       []castDeviceView{},
			"capability":    castGate{Supported: true},
			"error_code":    "discovery_failed",
			"message":       castCopyNoDiscovery,
			"scanned_at_ms": m.now().UnixMilli(),
			"truncated":     false,
		})
	}
	m.startBackgroundDiscovery()
	return EncodeOK(map[string]any{
		"devices":       m.deviceViews(devices),
		"capability":    gate,
		"scanned_at_ms": m.now().UnixMilli(),
		"truncated":     len(devices) >= castMaxDevices,
	})
}

// startBackgroundDiscovery keeps browsing in the background after the quick
// first pass and pushes late responders to the picker.
func (m *castManager) startBackgroundDiscovery() {
	if !m.chromecastEnabled() || m.mdns == nil {
		return
	}
	if m.closeCtx != nil && m.closeCtx.Err() != nil {
		return
	}
	// If the discoverer runs continuously, it already pushes live arrivals via
	// onLiveChromecastDevices; just nudge a fresh probe burst if supported.
	if _, isLive := m.mdns.(chromecast.LiveDiscoverer); isLive {
		m.ensureLiveDiscovery()
		if prober, ok := m.mdns.(interface{ TriggerProbe() }); ok {
			prober.TriggerProbe()
		}
		return
	}
	m.refreshMu.Lock()
	if m.refreshing {
		m.refreshMu.Unlock()
		return
	}
	m.refreshing = true
	m.refreshMu.Unlock()
	go func() {
		defer func() {
			m.refreshMu.Lock()
			m.refreshing = false
			m.refreshMu.Unlock()
		}()
		parent := m.closeCtx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, castBackgroundMDNSWait+2*time.Second)
		defer cancel()
		list, err := m.mdns.Browse(ctx, castBackgroundMDNSWait)
		if err != nil || len(list) == 0 || parent.Err() != nil {
			return
		}
		enabled := m.chromecastEnabled()
		m.mu.Lock()
		merged := append([]cast.Device(nil), m.devices...)
		indexByKey := make(map[string]int, len(merged)+len(list))
		for i, device := range merged {
			indexByKey[device.TransportKind()+"|"+device.UDN] = i
		}
		for _, device := range list {
			if device.TransportKind() == cast.KindChromecast && !enabled {
				continue
			}
			key := device.TransportKind() + "|" + device.UDN
			if idx, dup := indexByKey[key]; dup {
				// Update existing device in place (e.g. IP change).
				merged[idx] = device
				continue
			}
			if len(merged) >= castMaxDevices {
				break
			}
			indexByKey[key] = len(merged)
			merged = append(merged, device)
		}
		m.devices = merged
		m.devicesAt = m.now()
		m.mu.Unlock()
		m.emit("cast.devices", map[string]any{"devices": m.deviceViews(merged)})
	}()
}

// deviceViews projects devices for QML, marking the persisted last renderer.
func (m *castManager) deviceViews(devices []cast.Device) []castDeviceView {
	lastUDN := ""
	if m.settings != nil {
		lastUDN = m.settings.Get().Cast.LastDeviceUDN
	}
	now := m.now()
	views := make([]castDeviceView, 0, len(devices))
	for _, device := range devices {
		stale := device.MaxAge > 0 && now.Sub(device.LastSeen) > device.MaxAge
		if device.MaxAge == 0 && now.Sub(device.LastSeen) > 5*time.Minute {
			stale = true
		}
		kind := device.TransportKind()
		label := "DLNA"
		if kind == cast.KindChromecast {
			label = "Chromecast"
		}
		views = append(views, castDeviceView{
			Kind:      kind,
			KindLabel: label,
			UDN:       device.UDN,
			Name:      device.Name,
			Model:     device.Model,
			IP:        device.IP,
			LastSeen:  device.LastSeen.UnixMilli(),
			Stale:     stale,
			LastUsed:  lastUDN != "" && device.UDN == lastUDN,
		})
	}
	return views
}

func (r *Router) handleCastPrepare(ctx context.Context, reqJSON []byte) []byte {
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeErrorCode("not_connected", errors.New(castCopyNotConnected))
	}
	var req castPrepareRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid cast.prepare request."))
	}
	track := req.Track
	if len(track.Title) > castMaxTextBytes || len(track.ArtistName) > castMaxTextBytes ||
		len(track.Album) > castMaxTextBytes || len(track.AlbumArtist) > castMaxTextBytes {
		return EncodeErrorCode("invalid_argument", errors.New("Track metadata is too long to cast."))
	}
	if len(track.Codec) > 64 {
		track.Codec = track.Codec[:64]
	}
	if len(track.CoverPath) > 4096 {
		track.CoverPath = ""
	}
	devices, _ := m.devicesSnapshot()
	device, ok := m.pickDevice(devices, req.DeviceUDN)
	if !ok {
		return EncodeOK(map[string]any{
			"castable": false,
			"reason":   "no_devices",
			"message":  castCopyNoDevices,
		})
	}
	token, entry, cerr := m.prepare(ctx, device, track)
	if cerr != nil {
		return EncodeOK(map[string]any{
			"castable":      false,
			"reason":        cerr.Code,
			"message":       cerr.Message,
			"expires_at_ms": 0,
		})
	}
	return EncodeOK(map[string]any{
		"castable":      true,
		"prepare_id":    token,
		"title":         entry.title,
		"duration_ms":   entry.durationMS,
		"expires_at_ms": entry.expires.UnixMilli(),
	})
}

// handleCastConnect selects a device and launches the receiver without media,
// so the TV is ready before the user plays anything.
func (r *Router) handleCastConnect(ctx context.Context, reqJSON []byte) []byte {
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeErrorCode("not_connected", errors.New(castCopyNotConnected))
	}
	var req castConnectRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid cast.connect request."))
	}
	devices, _ := m.devicesSnapshot()
	device, ok := m.pickDevice(devices, strings.TrimSpace(req.DeviceUDN))
	if !ok {
		return EncodeOK(map[string]any{"connected": false, "code": "renderer_unreachable", "message": "This cast device is no longer available."})
	}
	gate := m.gateFor(ctx)
	if !gate.Supported {
		code := gate.Reason
		if code == "" {
			code = "media_server_unreachable"
		}
		return EncodeOK(map[string]any{"connected": false, "code": code, "message": gate.Message})
	}
	session := m.sessionFor(device.TransportKind())
	startedAt := m.now()
	m.logInfo("cast.connect.begin", "kind", device.TransportKind(), "budget_ms", castConnectTimeout.Milliseconds())
	callCtx, cancel := context.WithTimeout(ctx, castConnectTimeout)
	defer cancel()
	if err := session.Connect(callCtx, device); err != nil {
		code := cast.ErrorCode(err)
		if code == "" {
			code = "renderer_unreachable"
		}
		m.logWarn("cast.connect.failed", "kind", device.TransportKind(), "code", code, "elapsed_ms", m.now().Sub(startedAt).Milliseconds())
		return EncodeOK(map[string]any{"connected": false, "code": code, "message": err.Error()})
	}
	m.mu.Lock()
	m.activeKind = device.TransportKind()
	m.mu.Unlock()
	m.logInfo("cast.connect.ok", "kind", device.TransportKind(), "elapsed_ms", m.now().Sub(startedAt).Milliseconds())
	return EncodeOK(map[string]any{
		"connected":   true,
		"device_name": device.Name,
		"device_udn":  device.UDN,
	})
}

func (r *Router) handleCastStart(ctx context.Context, reqJSON []byte) []byte {
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeErrorCode("not_connected", errors.New(castCopyNotConnected))
	}
	var req castStartRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid cast.start request."))
	}
	if strings.TrimSpace(req.PrepareID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Cast information expired. Try again."))
	}
	snap, cerr := m.start(ctx, strings.TrimSpace(req.PrepareID), strings.TrimSpace(req.DeviceUDN), req.PositionMS, req.LocalPaused)
	if cerr != nil {
		return EncodeOK(map[string]any{
			"started":              false,
			"code":                 cerr.Code,
			"message":              cerr.Message,
			"fallback_position_ms": maxInt64(req.PositionMS, 0),
		})
	}
	return EncodeOK(map[string]any{
		"started":     true,
		"device_name": snap.DeviceName,
		"position_ms": snap.PositionMS,
		"duration_ms": snap.DurationMS,
		"transport":   snap.Transport,
	})
}

func (r *Router) handleCastTransport(ctx context.Context, reqJSON []byte) []byte {
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeErrorCode("not_connected", errors.New(castCopyNotConnected))
	}
	var req castTransportRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid cast.transport request."))
	}
	transportCtx, cancel := context.WithTimeout(ctx, castTransportTimeout)
	defer cancel()
	session := m.activeSession()
	action := strings.ToLower(strings.TrimSpace(req.Action))
	var err error
	switch action {
	case "play", "resume":
		err = session.Resume(transportCtx)
	case "pause":
		err = session.Pause(transportCtx)
	case "seek":
		err = session.Seek(transportCtx, req.PositionMS)
	default:
		return EncodeErrorCode("invalid_argument", errors.New("Unknown cast transport action."))
	}
	if err != nil {
		code := cast.ErrorCode(err)
		if code == "" {
			code = "renderer_unreachable"
		}
		m.logWarn("cast.transport.failed", "action", action, "code", code)
		return EncodeOK(map[string]any{"ok": false, "code": code, "message": err.Error()})
	}
	snap := m.activeSession().Snapshot()
	m.logInfo("cast.transport.ok", "action", action, "transport", snap.Transport, "position_ms", snap.PositionMS)
	return EncodeOK(map[string]any{
		"ok":          true,
		"transport":   snap.Transport,
		"position_ms": snap.PositionMS,
	})
}

func (r *Router) handleCastStop(ctx context.Context, reqJSON []byte) []byte {
	m := r.castManagerOrNil()
	if m == nil {
		return EncodeErrorCode("not_connected", errors.New(castCopyNotConnected))
	}
	if err := validateOptionalObject(reqJSON, "cast.stop"); err != nil {
		return EncodeError(err)
	}
	var req castStopRequest
	if len(strings.TrimSpace(string(reqJSON))) > 0 {
		_ = json.Unmarshal(reqJSON, &req)
	}
	reason := strings.TrimSpace(req.Reason)
	session := m.activeSession()
	// UI M66.11: a queue transition on Chromecast keeps the CASTV2 connection
	// alive so the next track can LOAD in-session without tearing down CC1AD845.
	if strings.EqualFold(reason, "queue") && session == m.chrome && session.Connected() {
		snap := session.Snapshot()
		m.logInfo("cast.stop.kept_alive", "reason", reason, "last_position_ms", snap.PositionMS)
		return EncodeOK(map[string]any{"stopped": true, "last_position_ms": snap.PositionMS})
	}
	stopCtx, cancel := context.WithTimeout(ctx, castStopTimeout)
	defer cancel()
	last, err := session.Stop(stopCtx)
	m.mu.Lock()
	m.activeKind = ""
	m.mu.Unlock()
	m.logInfo("cast.stop.ok", "reason", reason, "last_position_ms", last, "had_err", err != nil)
	if err != nil {
		return EncodeOK(map[string]any{"stopped": true, "last_position_ms": last})
	}
	return EncodeOK(map[string]any{"stopped": true, "last_position_ms": last})
}

func (r *Router) handleCastForget(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "cast.forget"); err != nil {
		return EncodeError(err)
	}
	if m := r.castManagerOrNil(); m != nil {
		m.forgetDevice()
	}
	return EncodeOK(map[string]any{"ok": true})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (m *castManager) pickDevice(devices []cast.Device, udn string) (cast.Device, bool) {
	if strings.TrimSpace(udn) != "" {
		for _, device := range devices {
			if device.UDN == udn {
				return device, true
			}
		}
		return cast.Device{}, false
	}
	if len(devices) == 0 {
		return cast.Device{}, false
	}
	lastUDN := ""
	if m.settings != nil {
		lastUDN = m.settings.Get().Cast.LastDeviceUDN
	}
	for _, device := range devices {
		if lastUDN != "" && device.UDN == lastUDN {
			return device, true
		}
	}
	return devices[0], true
}

func castRandomToken() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// castObjectIDFromItemID converts "itm_<hash>" to the media-server "tr<hash>"
// object id and validates the shape.
func castObjectIDFromItemID(itemID string) string {
	itemID = strings.TrimSpace(itemID)
	if !strings.HasPrefix(itemID, "itm_") {
		return ""
	}
	hash := strings.TrimPrefix(itemID, "itm_")
	if len(hash) != 24 || !isLowerHexString(hash) {
		return ""
	}
	return "tr" + hash
}

func isLowerHexString(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// normalizeCastContentID accepts only the canonical "sha256:<64 lowercase hex>".
func normalizeCastContentID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if len(raw) != len("sha256:")+64 || !strings.HasPrefix(raw, "sha256:") {
		return ""
	}
	if !isLowerHexString(raw[len("sha256:"):]) {
		return ""
	}
	return raw
}

// parseCastPiecesRoot decodes a 64-hex-character BEP 52 file root.
func parseCastPiecesRoot(raw string) ([]byte, bool) {
	raw = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "0x")))
	if len(raw) != 64 || !isLowerHexString(raw) {
		return nil, false
	}
	out := make([]byte, 32)
	if _, err := hex.Decode(out, []byte(raw)); err != nil {
		return nil, false
	}
	return out, true
}

func (m *castManager) ifaceNets() []*net.IPNet {
	if m != nil && m.ifaceNetsFn != nil {
		return m.ifaceNetsFn()
	}
	return hostInterfaceNets()
}

func hostInterfaceNets() []*net.IPNet {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]*net.IPNet, 0, len(addrs))
	for _, raw := range addrs {
		ipNet, ok := raw.(*net.IPNet)
		if !ok || ipNet == nil || ipNet.IP == nil {
			continue
		}
		out = append(out, ipNet)
	}
	return out
}

// pickCastMediaBase prefers the LAN URL matching the renderer's real host
// interface subnet mask, then falls back to /24, then the first valid LAN URL.
func pickCastMediaBase(lanURLs []string, deviceIP string) string {
	return pickCastMediaBaseWithNets(lanURLs, deviceIP, hostInterfaceNets())
}

func pickCastMediaBaseWithNets(lanURLs []string, deviceIP string, ifaceNets []*net.IPNet) string {
	ranked := rankCastMediaBasesWithNets(lanURLs, deviceIP, ifaceNets, "")
	if len(ranked) == 0 {
		return ""
	}
	return ranked[0]
}

func pickCastMediaBaseExcept(lanURLs []string, deviceIP, exclude string) string {
	ranked := rankCastMediaBasesWithNets(lanURLs, deviceIP, hostInterfaceNets(), exclude)
	if len(ranked) == 0 {
		return ""
	}
	return ranked[0]
}

func rankCastMediaBasesWithNets(lanURLs []string, deviceIP string, ifaceNets []*net.IPNet, exclude string) []string {
	type scoredBase struct {
		base      string
		tier      int
		prefixLen int
		order     int
	}
	exclude = strings.TrimRight(strings.TrimSpace(exclude), "/")
	device := parseCastIP(deviceIP)
	var deviceSlice net.IP
	if device.IsValid() {
		deviceSlice = net.IP(device.AsSlice())
	}

	seen := make(map[string]struct{}, len(lanURLs))
	scored := make([]scoredBase, 0, len(lanURLs))
	for i, raw := range lanURLs {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
			continue
		}
		base := strings.TrimRight(parsed.String(), "/")
		if base == "" || base == exclude {
			continue
		}
		if _, dup := seen[base]; dup {
			continue
		}
		host := parseCastIP(parsed.Hostname())
		if !host.IsValid() {
			continue
		}
		seen[base] = struct{}{}

		tier := 0
		prefixLen := 0
		if device.IsValid() {
			if bestOnes, ok := matchHostInterfaceSubnet(host, deviceSlice, ifaceNets); ok {
				tier = 3
				prefixLen = bestOnes
			} else if castSameSubnet24(host, device) {
				tier = 2
				prefixLen = 24
			} else if host.Is4() == device.Is4() {
				tier = 1
			}
		}
		scored = append(scored, scoredBase{
			base:      base,
			tier:      tier,
			prefixLen: prefixLen,
			order:     i,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].tier != scored[j].tier {
			return scored[i].tier > scored[j].tier
		}
		if scored[i].prefixLen != scored[j].prefixLen {
			return scored[i].prefixLen > scored[j].prefixLen
		}
		return scored[i].order < scored[j].order
	})

	out := make([]string, len(scored))
	for i, item := range scored {
		out[i] = item.base
	}
	return out
}

func matchHostInterfaceSubnet(host netip.Addr, deviceSlice net.IP, ifaceNets []*net.IPNet) (int, bool) {
	if !host.IsValid() || len(deviceSlice) == 0 {
		return 0, false
	}
	bestOnes := -1
	matched := false
	for _, ipNet := range ifaceNets {
		if ipNet == nil || ipNet.IP == nil {
			continue
		}
		ifaceAddr, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		ifaceAddr = ifaceAddr.Unmap()
		if ifaceAddr != host {
			continue
		}
		if !ipNet.Contains(deviceSlice) {
			continue
		}
		ones, _ := ipNet.Mask.Size()
		if !matched || ones > bestOnes {
			bestOnes = ones
			matched = true
		}
	}
	return bestOnes, matched
}

func normalizeCastText(raw string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(raw))), " ")
}

// castSizeBytes bounds an unsigned wire size into the int64 DIDL attribute.
func castSizeBytes(size uint64) int64 {
	const maxInt64Value = int64(^uint64(0) >> 1)
	if size > uint64(maxInt64Value) {
		return maxInt64Value
	}
	return int64(size)
}

func parseCastIP(raw string) netip.Addr {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func castSameSubnet24(a, b netip.Addr) bool {
	a, b = a.Unmap(), b.Unmap()
	if !a.Is4() || !b.Is4() {
		return false
	}
	ab, bb := a.As4(), b.As4()
	return ab[0] == bb[0] && ab[1] == bb[1] && ab[2] == bb[2]
}

func locationHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}
