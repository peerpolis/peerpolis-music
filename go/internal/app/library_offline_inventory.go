package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 75: Offline Inventory & Local File Inspector.
//
// The inventory is a projection over offline_pins plus the local library mirror,
// enriched by the connected daemon's pin list. Every response is an allow-list:
// no local path, stream URL, token, magnet, content hash or device id ever leaves
// these handlers. Files and devices are addressed by opaque tokens derived with a
// per-process key, so a token cannot be turned back into storage identity.

const (
	offlineInventoryDefaultLimit = 50
	offlineInventoryMaxLimit     = 100
	offlineInventoryWindowFactor = 3
	offlineInventoryMaxWindow    = 300
	offlineInventoryMaxScanRows  = 5000
	offlineInventoryTrackFiles   = 20
	offlineInventoryQueryMax     = 200
	offlineInventoryCandidateMax = 160

	offlineDeviceSelf       = "d_self"
	offlineDeviceRemote     = "d_remote"
	offlineOriginThisDevice = "this_device"
	offlineOriginDaemonLib  = "daemon_library"
	offlineOriginMirror     = "mirror"
	offlineOriginDaemonDev  = "daemon_device"

	offlineStoragePin      = "pin"
	offlineStorageMirror   = "mirror"
	offlineStorageDaemon   = "daemon_library"
	offlineVerificationOK  = "verified"
	offlineVerificationAs  = "assumed"
	offlineVerificationOld = "stale"
	offlineVerificationNo  = "missing"
)

// offlineFileKey is the per-process HMAC key for opaque file ids. It is never
// persisted: a token is only valid for the process that issued it.
var offlineFileKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		seed := sha256.Sum256([]byte(fmt.Sprintf("offline-inventory-%d", time.Now().UnixNano())))
		return seed[:]
	}
	return key
}()

func offlineFileID(parts ...string) string {
	mac := hmac.New(sha256.New, offlineFileKey)
	mac.Write([]byte(strings.Join(parts, "\x1f")))
	return "f_" + hex.EncodeToString(mac.Sum(nil))[:12]
}

func sanitizeOfflineDeviceLabel(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	label := strings.Join(strings.Fields(b.String()), " ")
	if strings.ContainsAny(label, `/\`) || strings.Contains(label, "://") {
		return ""
	}
	if runes := []rune(label); len(runes) > 48 {
		label = string(runes[:48])
	}
	return label
}

type offlineInventoryFilter struct {
	State   string `json:"state,omitempty"`
	PinKind string `json:"pin_kind,omitempty"`
	Origin  string `json:"origin,omitempty"`
}

type offlineInventoryRequest struct {
	Device string                 `json:"device,omitempty"`
	Scope  string                 `json:"scope,omitempty"`
	Query  string                 `json:"query,omitempty"`
	Filter offlineInventoryFilter `json:"filter,omitempty"`
	Limit  int                    `json:"limit,omitempty"`
	Cursor string                 `json:"cursor,omitempty"`
}

type offlineInventoryItem struct {
	TrackKey               string `json:"track_key"`
	RecordingMBID          string `json:"recording_mbid,omitempty"`
	Title                  string `json:"title,omitempty"`
	Artist                 string `json:"artist,omitempty"`
	Album                  string `json:"album,omitempty"`
	State                  string `json:"state"`
	StateReason            string `json:"state_reason,omitempty"`
	PinKind                string `json:"pin_kind,omitempty"`
	Origin                 string `json:"origin"`
	OriginLabel            string `json:"origin_label"`
	SizeBytes              int64  `json:"size_bytes"`
	FileCount              int    `json:"file_count"`
	Versions               int    `json:"versions"`
	QualityHint            string `json:"quality_hint,omitempty"`
	VerifiedAtUnix         int64  `json:"verified_at_unix,omitempty"`
	OriginalProviderKind   string `json:"original_provider_kind,omitempty"`
	OriginalProviderName   string `json:"original_provider_name,omitempty"`
	OriginalDelivery       string `json:"original_delivery,omitempty"`
	OriginalDebridProvider string `json:"original_debrid_provider,omitempty"`
	OriginalReleaseTitle   string `json:"original_release_title,omitempty"`
	OriginalSourceLabel    string `json:"original_source_label"`
	SeedingActive          bool   `json:"seeding_active"`
	UploadedBytes          uint64 `json:"uploaded_bytes"`
	SeedLinksCount         uint32 `json:"seed_links_count"`
	IsTorrentSource        bool   `json:"is_torrent_source"`
}

type offlineDeviceView struct {
	DeviceRef      string `json:"device_ref"`
	Label          string `json:"label"`
	Kind           string `json:"kind"`
	State          string `json:"state"`
	AvailableCount int    `json:"available_count"`
	Bytes          int64  `json:"bytes"`
	Truncated      bool   `json:"truncated,omitempty"`
}

type offlineTier0Freshness struct {
	State          string `json:"state"`
	LastSyncAtUnix int64  `json:"last_sync_at_unix,omitempty"`
	Deferred       bool   `json:"deferred,omitempty"`
	DeferReason    string `json:"defer_reason,omitempty"`
}

type offlineInventoryFreshness struct {
	DaemonConnected        bool                  `json:"daemon_connected"`
	DaemonLocal            bool                  `json:"daemon_local"`
	MirrorActive           bool                  `json:"mirror_active"`
	DaemonSeedingSupported bool                  `json:"daemon_seeding_supported"`
	Tier0                  offlineTier0Freshness `json:"tier0"`
}

type offlineInventoryPage struct {
	NextCursor string `json:"next_cursor"`
	HasMore    bool   `json:"has_more"`
	Limit      int    `json:"limit"`
}

type offlineInventorySummary struct {
	Tracks            int   `json:"tracks"`
	AvailableHere     int   `json:"available_here"`
	AvailableOnDevice int   `json:"available_on_device"`
	Pending           int   `json:"pending"`
	Paused            int   `json:"paused"`
	Missing           int   `json:"missing"`
	Stale             int   `json:"stale"`
	Unknown           int   `json:"unknown"`
	Bytes             int64 `json:"bytes"`
}

// offlineInventoryGroup accumulates every row that belongs to one track.
type offlineInventoryGroup struct {
	sortKey  library.OfflineSortKey
	trackKey string
	mbid     string
	title    string
	artist   string
	album    string
	pins     []library.OfflinePin
	mirrors  []library.MirrorInventoryRow
}

func (g *offlineInventoryGroup) addPin(p library.OfflinePin) {
	if g.trackKey == "" {
		g.trackKey = strings.TrimSpace(p.TrackKey)
		g.sortKey = library.OfflineSortKeyFor(p.Artist, p.Title, p.TrackKey)
	}
	if g.mbid == "" {
		g.mbid = strings.TrimSpace(p.RecordingMBID)
	}
	if g.title == "" {
		g.title = strings.TrimSpace(p.Title)
	}
	if g.artist == "" {
		g.artist = strings.TrimSpace(p.Artist)
	}
	if g.album == "" {
		g.album = strings.TrimSpace(p.Album)
	}
	g.pins = append(g.pins, p)
}

func (g *offlineInventoryGroup) addMirror(row library.MirrorInventoryRow) {
	if g.trackKey == "" {
		g.trackKey = strings.TrimSpace(row.TrackKey)
		g.sortKey = library.OfflineSortKeyFor(row.Artist, row.Title, row.TrackKey)
	}
	if g.title == "" {
		g.title = strings.TrimSpace(row.Title)
	}
	if g.artist == "" {
		g.artist = strings.TrimSpace(row.Artist)
	}
	if g.album == "" {
		g.album = strings.TrimSpace(row.Album)
	}
	g.mirrors = append(g.mirrors, row)
}

// offlineDaemonIndex is one pinned daemon request's view, reused for the whole
// page so no per-row RPC happens.
type offlineDaemonIndex struct {
	connected        bool
	local            bool
	deviceLabel      string
	seedingSupported bool
	pins             []*pbv1.LibraryPinInfo
	byContent        map[string]*pbv1.LibraryItemInfo
	byPinID          map[string]*pbv1.LibraryItemInfo
	byName           map[string]*pbv1.LibraryItemInfo
	totalBytes       int64
	pinned           int
	missing          int
}

func (r *Router) offlineDaemonIndex(ctx context.Context) *offlineDaemonIndex {
	idx := &offlineDaemonIndex{
		connected: r != nil && r.daemonClient != nil && r.daemonClient.IsConnected(),
		local:     r == nil || r.isLocalDaemon(),
		byContent: make(map[string]*pbv1.LibraryItemInfo),
		byPinID:   make(map[string]*pbv1.LibraryItemInfo),
		byName:    make(map[string]*pbv1.LibraryItemInfo),
	}
	if r == nil || r.daemonClient == nil || !idx.connected {
		return idx
	}
	if status := r.daemonClient.Status(); status.DeviceName != "" {
		idx.deviceLabel = sanitizeOfflineDeviceLabel(status.DeviceName)
	}
	if !r.daemonClient.SupportsLibrary() {
		return idx
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 2*time.Second)
	idx.seedingSupported = r.daemonClient.SupportsLibrarySourceStats(probeCtx)
	cancelProbe()
	resp, err := r.daemonClient.ListLibraryPins(ctx, "", "", availabilityDaemonPinLimit)
	if err != nil || resp == nil {
		return idx
	}
	idx.pins = resp.GetPins()
	for _, pin := range idx.pins {
		if pin == nil || pin.GetItem() == nil {
			continue
		}
		item := pin.GetItem()
		cid := strings.ToLower(strings.TrimSpace(item.GetContentId()))
		if cid != "" {
			idx.byContent[cid] = item
		}
		if id := strings.TrimSpace(pin.GetPinId()); id != "" {
			idx.byPinID[id] = item
		}
		if key := library.CanonicalTrackKey("", item.GetArtist(), item.GetTitle()); key != "" {
			idx.byName[key] = item
		}
		if strings.EqualFold(strings.TrimSpace(item.GetState()), "present") || item.GetState() == "" {
			idx.pinned++
			idx.totalBytes += int64(item.GetSizeBytes())
		} else {
			idx.missing++
		}
	}
	if stats, err := r.daemonClient.GetLibraryStats(ctx); err == nil && stats != nil {
		// GetLibraryStatsResponse carries library_dir; only counters are read.
		idx.pinned = int(stats.GetPinsDeliberate() + stats.GetPinsAutoCache() + stats.GetPinsPrefetch())
		idx.totalBytes = int64(stats.GetBytes())
	}
	return idx
}

func (idx *offlineDaemonIndex) itemFor(p library.OfflinePin, groupNameKey string) *pbv1.LibraryItemInfo {
	if idx == nil {
		return nil
	}
	if cid := strings.ToLower(strings.TrimSpace(p.ContentID)); cid != "" {
		if item := idx.byContent[cid]; item != nil {
			return item
		}
	}
	if id := strings.TrimSpace(p.DaemonPinID); id != "" {
		if item := idx.byPinID[id]; item != nil {
			return item
		}
	}
	if groupNameKey != "" {
		return idx.byName[groupNameKey]
	}
	return nil
}

func (r *Router) offlineDeviceViews(ctx context.Context, idx *offlineDaemonIndex) ([]offlineDeviceView, offlineDeviceView) {
	self := offlineDeviceView{
		DeviceRef: offlineDeviceSelf,
		Label:     "This device",
		Kind:      "self",
		State:     "online",
	}
	if r != nil && r.offlineStore != nil {
		if n, err := r.offlineStore.CountPinnedTracks(ctx); err == nil {
			self.AvailableCount = n
		}
		if stats, err := r.offlineStore.Stats(ctx); err == nil {
			self.Bytes = stats.TotalBytes
		}
	}
	if r != nil && r.mirrorStore != nil {
		if stats, err := r.mirrorStore.Stats(ctx); err == nil {
			self.AvailableCount += stats.PresentItems
			self.Bytes += stats.TotalBytes
		}
	}
	devices := []offlineDeviceView{self}
	if idx == nil || !idx.connected || idx.local {
		return devices, self
	}
	remote := offlineDeviceView{
		DeviceRef:      offlineDeviceRemote,
		Label:          idx.deviceLabel,
		Kind:           "daemon_device",
		State:          "online",
		AvailableCount: idx.pinned,
		Bytes:          idx.totalBytes,
	}
	if remote.Label == "" {
		remote.Label = "Connected device"
	}
	devices = append(devices, remote)
	return devices, self
}

func (r *Router) offlineFreshness(ctx context.Context, idx *offlineDaemonIndex) offlineInventoryFreshness {
	f := offlineInventoryFreshness{
		DaemonConnected:        idx != nil && idx.connected,
		DaemonLocal:            idx == nil || idx.local,
		MirrorActive:           r != nil && !r.isLocalDaemon(),
		DaemonSeedingSupported: idx != nil && idx.seedingSupported,
		Tier0:                  offlineTier0Freshness{State: "unavailable"},
	}
	if r == nil || r.tier0Sync == nil {
		return f
	}
	status, err := r.tier0Sync.Status(ctx)
	if err != nil {
		return f
	}
	// Projection only: device id, sync dir and digests must never reach QML.
	f.Tier0.LastSyncAtUnix = status.LastSyncAtUnix
	f.Tier0.Deferred = status.Deferred
	f.Tier0.DeferReason = status.DeferReason
	switch {
	case status.LastSyncAtUnix <= 0:
		f.Tier0.State = "never"
	case time.Since(time.Unix(status.LastSyncAtUnix, 0)) > library.OfflineStaleAfter:
		f.Tier0.State = "stale"
	default:
		f.Tier0.State = "fresh"
	}
	return f
}

func (r *Router) offlineDaemonCanResolve() bool {
	return r != nil && r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary()
}

func clampOfflineLimit(raw, def, max int) int {
	if raw <= 0 {
		return def
	}
	if raw > max {
		return max
	}
	return raw
}

func encodeOfflineCursor(key library.OfflineSortKey) string {
	if key.IsZero() {
		return ""
	}
	raw := key.Artist + "\x1f" + key.Title + "\x1f" + key.TrackKey
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeOfflineCursor(raw string) (library.OfflineSortKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return library.OfflineSortKey{}, nil
	}
	if len(raw) > 512 {
		return library.OfflineSortKey{}, errors.New("cursor is too long")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return library.OfflineSortKey{}, errors.New("cursor is not valid")
	}
	parts := strings.Split(string(decoded), "\x1f")
	if len(parts) != 3 {
		return library.OfflineSortKey{}, errors.New("cursor is not valid")
	}
	return library.OfflineSortKey{Artist: parts[0], Title: parts[1], TrackKey: parts[2]}, nil
}

func offlineGroupKey(trackKey, artist, title string) string {
	if key := strings.TrimSpace(trackKey); key != "" {
		return key
	}
	return library.CanonicalTrackKey("", artist, title)
}

func offlinePinLevelState(p library.OfflinePin, item *pbv1.LibraryItemInfo, daemonRemote, daemonFresh bool, now time.Time) (string, string) {
	ev := library.OfflineEvidence{
		PinStatus: p.Status,
		PinKind:   p.PinKind,
	}
	// A local file is the strongest evidence and is cheap to check per page row.
	if strings.TrimSpace(p.LocalPath) != "" {
		info, err := os.Stat(p.LocalPath)
		ev.LocalFileKnown = true
		ev.LocalFilePresent = err == nil && !info.IsDir() && info.Size() > 0
	}
	if p.LibraryVerifiedAt > 0 {
		ev.VerifiedAt = time.Unix(p.LibraryVerifiedAt, 0)
	}
	if item != nil && daemonFresh {
		ev.DaemonState = item.GetState()
		ev.DaemonRemote = daemonRemote
	}
	switch strings.ToLower(strings.TrimSpace(p.LibraryState)) {
	case "missing", "staging":
		ev.LibraryState = p.LibraryState
	case "present":
		// A positive observation only counts while it is fresh, the daemon
		// confirms it this request, or the file itself is present right now.
		recent := !ev.VerifiedAt.IsZero() && now.Sub(ev.VerifiedAt) <= library.OfflineStaleAfter
		if daemonFresh || recent || ev.LocalFilePresent {
			ev.LibraryState = "present"
		}
	}
	return library.ClassifyOfflineState(ev, now)
}

func offlineMirrorLevelState(row library.MirrorInventoryRow, now time.Time) (string, string) {
	ev := library.OfflineEvidence{
		PinKind:     row.PinKind,
		MirrorState: row.State,
	}
	if strings.TrimSpace(row.LocalPath) != "" {
		info, err := os.Stat(row.LocalPath)
		ev.LocalFileKnown = true
		ev.LocalFilePresent = err == nil && !info.IsDir() && info.Size() > 0
	}
	if row.LastVerifiedAt > 0 {
		ev.VerifiedAt = time.Unix(row.LastVerifiedAt, 0)
	}
	return library.ClassifyOfflineState(ev, now)
}

func offlineOriginFor(pins []library.OfflinePin, mirrors []library.MirrorInventoryRow) (string, string) {
	hasMirror := false
	hasDaemon := false
	hasLocal := false
	for _, row := range mirrors {
		if strings.EqualFold(strings.TrimSpace(row.State), "present") || strings.TrimSpace(row.State) == "" {
			hasMirror = true
		}
	}
	for _, p := range pins {
		if strings.TrimSpace(p.ContentID) != "" || strings.TrimSpace(p.DaemonPinID) != "" {
			hasDaemon = true
		}
		if strings.TrimSpace(p.LocalPath) != "" || strings.TrimSpace(p.RootPath) != "" {
			hasLocal = true
		}
	}
	switch {
	case hasMirror:
		return offlineOriginMirror, "Mirrored locally"
	case hasDaemon:
		return offlineOriginDaemonLib, "PeerPolis library"
	case hasLocal:
		return offlineOriginThisDevice, "This device"
	default:
		return offlineOriginThisDevice, "This device"
	}
}

func offlinePinKindFor(pins []library.OfflinePin, mirrors []library.MirrorInventoryRow) string {
	best := ""
	rank := map[string]int{library.PinKindDeliberate: 3, library.PinKindAutoCache: 2, library.PinKindPrefetch: 1}
	for _, p := range pins {
		kind := library.NormalizePinKind(p.PinKind)
		if rank[kind] > rank[best] {
			best = kind
		}
	}
	for _, row := range mirrors {
		kind := library.NormalizePinKind(row.PinKind)
		if rank[kind] > rank[best] {
			best = kind
		}
	}
	if best == "" && len(pins) > 0 {
		best = library.PinKindDeliberate
	}
	return best
}

func offlineQualityHint(item *pbv1.LibraryItemInfo) string {
	if item == nil {
		return ""
	}
	return formatOfflineQualityHint(item.GetCodec(), int(item.GetBitrateKbps()), int(item.GetSampleRateHz()), int(item.GetBitDepth()))
}

func offlinePinQualityHint(pin library.OfflinePin) string {
	return formatOfflineQualityHint(pin.Codec, pin.BitrateKbps, pin.SampleRateHz, pin.BitDepth)
}

func formatOfflineQualityHint(codecRaw string, bitrateKbps, sampleRateHz, bitDepth int) string {
	codec := strings.ToUpper(strings.TrimSpace(codecRaw))
	if codec == "" {
		return ""
	}
	if bitDepth > 0 && sampleRateHz > 0 {
		return fmt.Sprintf("%s %d-bit/%d kHz", codec, bitDepth, sampleRateHz/1000)
	}
	if bitrateKbps > 0 {
		return fmt.Sprintf("%s %d kbps", codec, bitrateKbps)
	}
	return codec
}

func offlineOriginalSourceLabel(prov library.OfflinePinProvenance) (string, library.OfflinePinProvenance) {
	prov = library.NormalizeOfflineProvenance(prov)
	if prov.ProviderKind == "" || prov.ProviderName == "" {
		if prov.ProviderKind == "local" {
			return "Local Import", prov
		}
		return "Local Library (origin unknown)", library.OfflinePinProvenance{}
	}
	if prov.ProviderKind == "local" {
		return "Local Import", prov
	}
	return displayLabelForStats(prov), prov
}

// originalProvenanceForGroup picks the most specific persisted pin
// provenance, falling back to connected daemon item provenance.
func offlineOriginalProvenanceForGroup(group *offlineInventoryGroup, idx *offlineDaemonIndex, nameKey string) library.OfflinePinProvenance {
	var fallback library.OfflinePinProvenance
	for _, pin := range group.pins {
		prov := library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
			ProviderKind: pin.OriginProviderKind, ProviderName: pin.OriginProviderName,
			Delivery: pin.OriginDelivery, DebridProvider: pin.OriginDebridProvider,
			SourceLabel: pin.OriginSourceLabel, ReleaseTitle: pin.OriginReleaseTitle,
			GroupName: pin.OriginGroupName,
		})
		if prov.ProviderKind != "" && prov.ProviderName != "" && prov.ProviderKind != "local" {
			return prov
		}
		if fallback == (library.OfflinePinProvenance{}) && (prov.ProviderKind != "" || prov.ProviderName != "") {
			fallback = prov
		}
		if item := idx.itemFor(pin, nameKey); item != nil {
			info := library.ProvenanceFromDaemonItem(item)
			if info.Provenance.ProviderKind != "" && info.Provenance.ProviderName != "" && info.Provenance.ProviderKind != "local" {
				return info.Provenance
			}
			if fallback == (library.OfflinePinProvenance{}) && (info.Provenance.ProviderKind != "" || info.Provenance.ProviderName != "") {
				fallback = info.Provenance
			}
		}
	}
	return fallback
}

// offlineGroupState aggregates per-file states. The best file wins, so a track
// with one available version and one missing version is available.
func offlineGroupState(states []string, reasons []string) (string, string) {
	best := library.OfflineStateUnknown
	bestReason := ""
	for i, state := range states {
		if library.OfflineStateRank(state) > library.OfflineStateRank(best) {
			best = state
			if i < len(reasons) {
				bestReason = reasons[i]
			}
		}
	}
	return best, bestReason
}

func offlineGroupSize(pins []library.OfflinePin, mirrors []library.MirrorInventoryRow) (int64, int) {
	seen := make(map[string]bool)
	var bytes int64
	for _, p := range pins {
		key := strings.ToLower(strings.TrimSpace(p.ContentID))
		if key == "" {
			key = "pin:" + p.PinID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if p.SizeBytes > 0 {
			bytes += p.SizeBytes
		}
	}
	for _, row := range mirrors {
		key := strings.ToLower(strings.TrimSpace(row.ContentID))
		if key == "" {
			key = "mirror:" + row.TrackKey
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if row.SizeBytes > 0 {
			bytes += row.SizeBytes
		}
	}
	return bytes, len(seen)
}

func (r *Router) offlineInventoryItem(group *offlineInventoryGroup, idx *offlineDaemonIndex, now time.Time) offlineInventoryItem {
	daemonRemote := idx != nil && idx.connected && !idx.local
	daemonFresh := idx != nil && idx.connected
	nameKey := library.CanonicalTrackKey("", group.artist, group.title)
	states := make([]string, 0, len(group.pins)+len(group.mirrors))
	reasons := make([]string, 0, len(group.pins)+len(group.mirrors))
	var verifiedAt int64
	for _, p := range group.pins {
		item := idx.itemFor(p, nameKey)
		state, reason := offlinePinLevelState(p, item, daemonRemote, daemonFresh, now)
		states = append(states, state)
		reasons = append(reasons, reason)
		if p.LibraryVerifiedAt > verifiedAt {
			verifiedAt = p.LibraryVerifiedAt
		}
		if item != nil && daemonFresh && verifiedAt < now.Unix() {
			verifiedAt = now.Unix()
		}
	}
	for _, row := range group.mirrors {
		state, reason := offlineMirrorLevelState(row, now)
		states = append(states, state)
		reasons = append(reasons, reason)
		if row.LastVerifiedAt > verifiedAt {
			verifiedAt = row.LastVerifiedAt
		}
	}
	state, reason := offlineGroupState(states, reasons)
	size, versions := offlineGroupSize(group.pins, group.mirrors)
	origin, originLabel := offlineOriginFor(group.pins, group.mirrors)
	item := offlineInventoryItem{
		TrackKey:       group.trackKey,
		RecordingMBID:  group.mbid,
		Title:          group.title,
		Artist:         group.artist,
		Album:          group.album,
		State:          state,
		StateReason:    reason,
		PinKind:        offlinePinKindFor(group.pins, group.mirrors),
		Origin:         origin,
		OriginLabel:    originLabel,
		SizeBytes:      size,
		FileCount:      versions,
		Versions:       versions,
		VerifiedAtUnix: verifiedAt,
	}
	for _, p := range group.pins {
		if hint := offlineQualityHint(idx.itemFor(p, nameKey)); hint != "" {
			item.QualityHint = hint
			break
		}
		if hint := offlinePinQualityHint(p); hint != "" {
			item.QualityHint = hint
			break
		}
	}
	prov := offlineOriginalProvenanceForGroup(group, idx, nameKey)
	label, normalized := offlineOriginalSourceLabel(prov)
	item.OriginalSourceLabel = label
	item.OriginalProviderKind = normalized.ProviderKind
	item.OriginalProviderName = normalized.ProviderName
	item.OriginalDelivery = normalized.Delivery
	item.OriginalDebridProvider = normalized.DebridProvider
	item.OriginalReleaseTitle = normalized.ReleaseTitle
	item.IsTorrentSource = normalized.ProviderKind == "torznab" || normalized.ProviderKind == "debrid" || normalized.ProviderKind == "peerpolis"
	for _, p := range group.pins {
		if daemonItem := idx.itemFor(p, nameKey); daemonItem != nil {
			item.SeedingActive = daemonItem.GetSeedingActive()
			item.UploadedBytes = daemonItem.GetUploadedBytes()
			item.SeedLinksCount = daemonItem.GetSeedLinksCount()
			if item.SeedingActive || item.UploadedBytes > 0 || item.SeedLinksCount > 0 {
				break
			}
		}
	}
	if item.Title == "" {
		item.Title = item.TrackKey
	}
	return item
}

// buildSelfInventory returns the "this device" projection. limit <= 0 means
// "count everything" (bounded by offlineInventoryMaxScanRows).
func (r *Router) buildSelfInventory(ctx context.Context, cursor library.OfflineSortKey, limit int) ([]offlineInventoryItem, library.OfflineSortKey, bool, error) {
	if r == nil || r.offlineStore == nil {
		return nil, cursor, false, nil
	}
	collectAll := limit <= 0
	window := limit * offlineInventoryWindowFactor
	if collectAll {
		window = 200
	}
	if window > offlineInventoryMaxWindow {
		window = offlineInventoryMaxWindow
	}
	if window <= 0 {
		window = 1
	}

	idx := r.offlineDaemonIndex(ctx)
	now := time.Now().UTC()
	groups := make(map[string]*offlineInventoryGroup)
	order := make([]string, 0)
	visited := 0

	addGroup := func(key string) *offlineInventoryGroup {
		if g, ok := groups[key]; ok {
			return g
		}
		g := &offlineInventoryGroup{trackKey: key}
		groups[key] = g
		order = append(order, key)
		return g
	}

	pageCursor := cursor
	for {
		pins, err := r.offlineStore.ListPinsAfter(ctx, pageCursor, window)
		if err != nil {
			return nil, cursor, false, err
		}
		var mirrors []library.MirrorInventoryRow
		if r.mirrorStore != nil {
			mirrors, err = r.mirrorStore.ListMirrorRefsAfter(ctx, pageCursor, window)
			if err != nil {
				return nil, cursor, false, err
			}
		}
		if len(pins) == 0 && len(mirrors) == 0 {
			break
		}
		lastKey := pageCursor
		for _, p := range pins {
			key := offlineGroupKey(p.TrackKey, p.Artist, p.Title)
			addGroup(key).addPin(p)
			lastKey = library.OfflineSortKeyFor(p.Artist, p.Title, p.TrackKey)
		}
		for _, row := range mirrors {
			key := offlineGroupKey(row.TrackKey, row.Artist, row.Title)
			addGroup(key).addMirror(row)
			rowKey := library.OfflineSortKeyFor(row.Artist, row.Title, row.TrackKey)
			if rowKey.Compare(lastKey) > 0 {
				lastKey = rowKey
			}
		}
		visited += len(pins) + len(mirrors)
		if !collectAll || (len(pins) < window && len(mirrors) < window) || visited >= offlineInventoryMaxScanRows {
			break
		}
		// Both sources returned a full window: continue from the last observed key.
		if lastKey.Compare(pageCursor) <= 0 {
			break
		}
		pageCursor = lastKey
	}

	entries := make([]offlineInventoryItem, 0, len(order))
	keys := make([]library.OfflineSortKey, 0, len(order))
	index := make(map[string]library.OfflineSortKey, len(order))
	for _, key := range order {
		g := groups[key]
		if g == nil {
			continue
		}
		entries = append(entries, r.offlineInventoryItem(g, idx, now))
		if !g.sortKey.IsZero() {
			keys = append(keys, g.sortKey)
			index[key] = g.sortKey
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, aok := index[entries[i].TrackKey]
		b, bok := index[entries[j].TrackKey]
		if !aok || !bok {
			return entries[i].Title < entries[j].Title
		}
		return a.Compare(b) < 0
	})
	if collectAll {
		return entries, library.OfflineSortKey{}, false, nil
	}
	hasMore := len(entries) > limit
	if hasMore {
		entries = entries[:limit]
	}
	next := cursor
	if len(entries) > 0 {
		next = index[entries[len(entries)-1].TrackKey]
		if next.IsZero() {
			next = library.OfflineSortKeyFor(entries[len(entries)-1].Artist, entries[len(entries)-1].Title, entries[len(entries)-1].TrackKey)
		}
	}
	return entries, next, hasMore, nil
}

// buildRemoteInventory lists the connected daemon's pinned library items when it
// runs on another device. It is the only device whose files can be verified.
func (r *Router) buildRemoteInventory(ctx context.Context, cursor, query string, limit int) ([]offlineInventoryItem, string, bool, error) {
	if r == nil || r.daemonClient == nil || !r.daemonClient.IsConnected() ||
		r.isLocalDaemon() || !r.daemonClient.SupportsLibrary() {
		return nil, "", false, nil
	}
	pageLimit := uint32(limit)
	if limit <= 0 {
		pageLimit = offlineInventoryMaxLimit
	}
	resp, err := r.daemonClient.ListLibraryPins(ctx, "", cursor, pageLimit)
	if err != nil || resp == nil {
		return nil, "", false, err
	}
	now := time.Now().UTC()
	items := make([]offlineInventoryItem, 0, len(resp.GetPins()))
	for _, pin := range resp.GetPins() {
		item := pin.GetItem()
		if item == nil {
			continue
		}
		title := strings.TrimSpace(item.GetTitle())
		artist := strings.TrimSpace(item.GetArtist())
		if title == "" {
			continue
		}
		state, reason := library.ClassifyOfflineState(library.OfflineEvidence{
			PinKind:      pin.GetPinKind(),
			DaemonState:  item.GetState(),
			DaemonRemote: true,
			VerifiedAt:   now,
		}, now)
		trackKey := library.CanonicalTrackKey("", artist, title)
		itemInfo := library.ProvenanceFromDaemonItem(item)
		label, normalized := offlineOriginalSourceLabel(itemInfo.Provenance)
		items = append(items, offlineInventoryItem{
			TrackKey:               trackKey,
			Title:                  title,
			Artist:                 artist,
			Album:                  strings.TrimSpace(item.GetAlbum()),
			State:                  state,
			StateReason:            reason,
			PinKind:                library.NormalizePinKind(pin.GetPinKind()),
			Origin:                 offlineOriginDaemonDev,
			OriginLabel:            "Connected device",
			SizeBytes:              int64(item.GetSizeBytes()),
			FileCount:              1,
			Versions:               1,
			QualityHint:            offlineQualityHint(item),
			VerifiedAtUnix:         now.Unix(),
			OriginalProviderKind:   normalized.ProviderKind,
			OriginalProviderName:   normalized.ProviderName,
			OriginalDelivery:       normalized.Delivery,
			OriginalDebridProvider: normalized.DebridProvider,
			OriginalReleaseTitle:   normalized.ReleaseTitle,
			OriginalSourceLabel:    label,
			SeedingActive:          item.GetSeedingActive(),
			UploadedBytes:          item.GetUploadedBytes(),
			SeedLinksCount:         item.GetSeedLinksCount(),
			IsTorrentSource:        normalized.ProviderKind == "torznab" || normalized.ProviderKind == "debrid" || normalized.ProviderKind == "peerpolis",
		})
	}
	return items, resp.GetNextCursor(), resp.GetNextCursor() != "", nil
}

func offlineInventoryFilterMatch(item offlineInventoryItem, filter offlineInventoryFilter, query string) bool {
	if state := strings.ToLower(strings.TrimSpace(filter.State)); state != "" && state != "any" && state != item.State {
		return false
	}
	if kind := strings.ToLower(strings.TrimSpace(filter.PinKind)); kind != "" && kind != "any" && kind != item.PinKind {
		return false
	}
	if origin := strings.ToLower(strings.TrimSpace(filter.Origin)); origin != "" && origin != "any" && origin != item.Origin {
		return false
	}
	if query != "" {
		haystack := strings.ToLower(item.Title + "\x1f" + item.Artist + "\x1f" + item.Album)
		if !strings.Contains(haystack, query) {
			return false
		}
	}
	return true
}

func offlineInventorySummaryOf(items []offlineInventoryItem) offlineInventorySummary {
	var summary offlineInventorySummary
	for _, item := range items {
		summary.Tracks++
		summary.Bytes += item.SizeBytes
		switch item.State {
		case library.OfflineStateAvailableHere:
			summary.AvailableHere++
		case library.OfflineStateAvailableOnDevice:
			summary.AvailableOnDevice++
		case library.OfflineStatePending:
			summary.Pending++
		case library.OfflineStatePaused:
			summary.Paused++
		case library.OfflineStateMissing:
			summary.Missing++
		case library.OfflineStateStale:
			summary.Stale++
		default:
			summary.Unknown++
		}
	}
	return summary
}

func (r *Router) handleLibraryOfflineInventory(ctx context.Context, reqJSON []byte) []byte {
	var req offlineInventoryRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.offline.inventory request."))
		}
	}
	device := strings.ToLower(strings.TrimSpace(req.Device))
	if device == "" {
		device = "self"
	}
	if len(device) > 64 {
		return EncodeErrorCode("invalid_argument", errors.New("device is too long."))
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope != "" && scope != "tracks" {
		return EncodeErrorCode("invalid_argument", errors.New("unsupported inventory scope."))
	}
	limit := clampOfflineLimit(req.Limit, offlineInventoryDefaultLimit, offlineInventoryMaxLimit)
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if len([]rune(query)) > offlineInventoryQueryMax {
		return EncodeErrorCode("invalid_argument", errors.New("query is too long."))
	}
	cursorKey, err := decodeOfflineCursor(req.Cursor)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}

	idx := r.offlineDaemonIndex(ctx)
	now := time.Now().UTC()
	devices, selfDevice := r.offlineDeviceViews(ctx, idx)
	peers, peersSupported := r.offlinePeerDevices(ctx)
	devices = append(devices, offlinePeerViews(peers)...)
	freshness := r.offlineFreshness(ctx, idx)

	var peerDevice offlinePeerDevice
	isPeer := false
	if device != "self" && device != "remote" {
		peerDevice, isPeer = offlinePeerByRef(peers, device)
		if !isPeer {
			if !peersSupported {
				return EncodeErrorCode("unsupported", errors.New("The connected core does not support cross-device offline inventory."))
			}
			return EncodeErrorCode("not_found", errors.New("That device is not currently sharing an offline inventory."))
		}
	}

	var items []offlineInventoryItem
	var next string
	var hasMore bool
	switch {
	case isPeer:
		items = offlinePeerInventoryItems(peerDevice, now)
		next = ""
		hasMore = false
	case device == "remote":
		items, next, hasMore, err = r.buildRemoteInventory(ctx, req.Cursor, query, limit)
		if err != nil {
			return EncodeErrorCode("daemon_error", fmt.Errorf("Could not read the connected device's library: %v", err))
		}
		if !idx.connected || idx.local {
			items = nil
		}
		if !idx.connected || idx.local {
			// Never guess another device's inventory: report it as unavailable and
			// let the UI explain that availability cannot be verified right now.
			deviceView := offlineDeviceView{
				DeviceRef: offlineDeviceRemote,
				Label:     "Other devices",
				Kind:      "daemon_device",
				State:     "unavailable",
			}
			return EncodeOK(map[string]any{
				"device":          deviceView,
				"devices":         devices,
				"items":           []offlineInventoryItem{},
				"summary":         offlineInventorySummary{},
				"page":            offlineInventoryPage{NextCursor: "", HasMore: false, Limit: limit},
				"freshness":       freshness,
				"revision":        r.availability.Revision(),
				"generated_at_ms": now.UnixMilli(),
			})
		}
	default:
		items, cursorKey, hasMore, err = r.buildSelfInventory(ctx, cursorKey, limit)
		if err != nil {
			return EncodeErrorCode("internal", fmt.Errorf("Could not read the offline inventory: %v", err))
		}
		next = encodeOfflineCursor(cursorKey)
	}

	filtered := make([]offlineInventoryItem, 0, len(items))
	for _, item := range items {
		if offlineInventoryFilterMatch(item, req.Filter, query) {
			filtered = append(filtered, item)
		}
	}
	if filtered == nil {
		filtered = []offlineInventoryItem{}
	}
	// The summary is global, not page-scoped. The first page pays for one
	// bounded full scan (capped by offlineInventoryMaxScanRows); cursor pages
	// reuse their own rows because the shell only requests the first page.
	summaryItems := items
	if device == "self" && strings.TrimSpace(req.Cursor) == "" {
		if all, _, _, allErr := r.buildSelfInventory(ctx, library.OfflineSortKey{}, 0); allErr == nil {
			summaryItems = all
		}
	}
	deviceView := selfDevice
	if isPeer {
		for _, d := range devices {
			if d.DeviceRef == peerDevice.ref {
				deviceView = d
				break
			}
		}
	} else {
		for _, d := range devices {
			if (device == "remote" && d.DeviceRef == offlineDeviceRemote) ||
				(device == "self" && d.DeviceRef == offlineDeviceSelf) {
				deviceView = d
			}
		}
	}
	return EncodeOK(map[string]any{
		"device":          deviceView,
		"devices":         devices,
		"items":           filtered,
		"summary":         offlineInventorySummaryOf(summaryItems),
		"page":            offlineInventoryPage{NextCursor: next, HasMore: hasMore, Limit: limit},
		"freshness":       freshness,
		"revision":        r.availability.Revision(),
		"generated_at_ms": now.UnixMilli(),
	})
}

func (r *Router) handleLibraryOfflineSummary(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.offline.summary"); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	idx := r.offlineDaemonIndex(ctx)
	items, _, _, err := r.buildSelfInventory(ctx, library.OfflineSortKey{}, 0)
	if err != nil {
		return EncodeErrorCode("internal", fmt.Errorf("Could not read the offline inventory: %v", err))
	}
	summary := offlineInventorySummaryOf(items)
	devices, _ := r.offlineDeviceViews(ctx, idx)
	if peers, _ := r.offlinePeerDevices(ctx); len(peers) > 0 {
		devices = append(devices, offlinePeerViews(peers)...)
	}
	freshness := r.offlineFreshness(ctx, idx)
	suggestions := make([]string, 0, 2)
	empty := summary.Tracks == 0 && idx.pinned == 0
	if empty {
		suggestions = append(suggestions, "download_album", "enable_auto_cache")
	}
	if suggestions == nil {
		suggestions = []string{}
	}
	return EncodeOK(map[string]any{
		"summary":         summary,
		"devices":         devices,
		"freshness":       freshness,
		"empty":           empty,
		"suggestions":     suggestions,
		"revision":        r.availability.Revision(),
		"generated_at_ms": time.Now().UTC().UnixMilli(),
	})
}

// ---- Local file inspector ----

type offlineFilesTrackRequest struct {
	TrackKey          string `json:"track_key,omitempty"`
	RecordingMBID     string `json:"recording_mbid,omitempty"`
	Title             string `json:"title,omitempty"`
	Artist            string `json:"artist,omitempty"`
	Album             string `json:"album,omitempty"`
	ActiveCandidateID string `json:"active_candidate_id,omitempty"`
	Limit             int    `json:"limit,omitempty"`
}

type offlineFileQuality struct {
	Codec        string `json:"codec,omitempty"`
	BitrateKbps  int    `json:"bitrate_kbps,omitempty"`
	SampleRateHz int    `json:"sample_rate_hz,omitempty"`
	BitDepth     int    `json:"bit_depth,omitempty"`
	Channels     int    `json:"channels,omitempty"`
	Probed       bool   `json:"quality_probed"`
}

type offlineLocalFile struct {
	FileID         string             `json:"file_id"`
	Origin         string             `json:"origin"`
	OriginLabel    string             `json:"origin_label"`
	Storage        string             `json:"storage"`
	State          string             `json:"state"`
	PinKind        string             `json:"pin_kind,omitempty"`
	ReleaseLabel   string             `json:"release_label"`
	Quality        offlineFileQuality `json:"quality"`
	DurationMS     int64              `json:"duration_ms,omitempty"`
	SizeBytes      int64              `json:"size_bytes"`
	Verification   string             `json:"verification"`
	VerifiedAtUnix int64              `json:"verified_at_unix,omitempty"`
	Active         bool               `json:"active"`
	Verifiable     bool               `json:"verifiable"`
}

type offlineActiveFile struct {
	FileID       string `json:"file_id"`
	DeterminedBy string `json:"determined_by"`
}

func (r *Router) handleLibraryFilesTrack(ctx context.Context, reqJSON []byte) []byte {
	var req offlineFilesTrackRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.files.track request."))
		}
	}
	req.TrackKey = strings.TrimSpace(req.TrackKey)
	req.RecordingMBID = strings.TrimSpace(req.RecordingMBID)
	req.Title = strings.TrimSpace(req.Title)
	req.Artist = strings.TrimSpace(req.Artist)
	req.Album = strings.TrimSpace(req.Album)
	req.ActiveCandidateID = strings.TrimSpace(req.ActiveCandidateID)
	if len(req.ActiveCandidateID) > offlineInventoryCandidateMax {
		return EncodeErrorCode("invalid_argument", errors.New("active_candidate_id is too long."))
	}
	if req.TrackKey == "" && req.RecordingMBID == "" && req.Title == "" {
		return EncodeErrorCode("invalid_argument", errors.New("library.files.track requires a track_id or a title."))
	}
	trackKey := req.TrackKey
	if trackKey == "" {
		trackKey = library.CanonicalTrackKey(req.RecordingMBID, req.Artist, req.Title)
	}
	limit := clampOfflineLimit(req.Limit, offlineInventoryTrackFiles, 20)

	resp := map[string]any{
		"track": map[string]any{
			"track_key":      trackKey,
			"recording_mbid": req.RecordingMBID,
			"title":          req.Title,
			"artist":         req.Artist,
			"album":          req.Album,
		},
		"files":                  []offlineLocalFile{},
		"active":                 offlineActiveFile{DeterminedBy: "none"},
		"distinct_content_count": 0,
		"bytes":                  int64(0),
		"truncated":              false,
	}
	if r == nil || r.offlineStore == nil {
		return EncodeOK(resp)
	}
	pins, err := r.offlineStore.ListPinsByTrack(ctx, trackKey, req.RecordingMBID, req.Artist, req.Title, limit)
	if err != nil {
		return EncodeErrorCode("internal", fmt.Errorf("Could not read local files: %v", err))
	}
	var mirrors []library.MirrorInventoryRow
	if r.mirrorStore != nil {
		keys := []string{trackKey}
		if alt := library.CanonicalTrackKey("", req.Artist, req.Title); alt != trackKey {
			keys = append(keys, alt)
		}
		mirrors, err = r.mirrorStore.ListMirrorRefsByTrackKeys(ctx, keys, limit)
		if err != nil {
			return EncodeErrorCode("internal", fmt.Errorf("Could not read mirrored files: %v", err))
		}
	}
	idx := r.offlineDaemonIndex(ctx)
	now := time.Now().UTC()
	nameKey := library.CanonicalTrackKey("", req.Artist, req.Title)
	daemonRemote := idx.connected && !idx.local
	daemonFresh := idx.connected

	files := make([]offlineLocalFile, 0, len(pins)+len(mirrors))
	seen := make(map[string]int)
	addFile := func(file offlineLocalFile) {
		key := strings.ToLower(strings.TrimSpace(file.FileID))
		if pos, ok := seen[key]; ok {
			// Keep the best state when two sources describe the same bytes.
			if library.OfflineStateRank(file.State) > library.OfflineStateRank(files[pos].State) {
				files[pos].State = file.State
				files[pos].Verification = file.Verification
			}
			return
		}
		seen[key] = len(files)
		files = append(files, file)
	}

	for _, p := range pins {
		item := idx.itemFor(p, nameKey)
		state, _ := offlinePinLevelState(p, item, daemonRemote, daemonFresh, now)
		identity := strings.TrimSpace(p.ContentID)
		if identity == "" {
			identity = "pin:" + p.PinID
		}
		file := offlineLocalFile{
			FileID:         offlineFileID(offlineStoragePin, identity),
			Origin:         offlineOriginThisDevice,
			OriginLabel:    "This device",
			Storage:        offlineStoragePin,
			State:          state,
			PinKind:        library.NormalizePinKind(p.PinKind),
			SizeBytes:      p.SizeBytes,
			Verification:   offlineVerificationAs,
			VerifiedAtUnix: p.LibraryVerifiedAt,
			ReleaseLabel:   offlineReleaseLabel(req.Album, item),
			Verifiable:     true,
		}
		switch state {
		case library.OfflineStateAvailableHere:
			file.Verification = offlineVerificationOK
		case library.OfflineStateStale:
			file.Verification = offlineVerificationOld
		case library.OfflineStateMissing:
			file.Verification = offlineVerificationNo
		}
		if item != nil && daemonFresh {
			file.Quality = offlineItemQuality(item)
			file.Origin = offlineOriginDaemonLib
			file.OriginLabel = "PeerPolis library"
			if file.SizeBytes == 0 {
				file.SizeBytes = int64(item.GetSizeBytes())
			}
			if library.OfflineStateRank(state) >= library.OfflineStateRank(library.OfflineStateAvailableHere) {
				file.Verification = offlineVerificationOK
				file.VerifiedAtUnix = now.Unix()
			}
		} else if strings.TrimSpace(p.LocalPath) != "" {
			file.Quality = offlineProbeQuality(p.LocalPath)
			if file.SizeBytes == 0 {
				if info, statErr := os.Stat(p.LocalPath); statErr == nil {
					file.SizeBytes = info.Size()
				}
			}
		}
		addFile(file)
	}
	for _, row := range mirrors {
		state, _ := offlineMirrorLevelState(row, now)
		file := offlineLocalFile{
			FileID:         offlineFileID(offlineStorageMirror, row.ContentID),
			Origin:         offlineOriginMirror,
			OriginLabel:    "Mirrored locally",
			Storage:        offlineStorageMirror,
			State:          state,
			PinKind:        library.NormalizePinKind(row.PinKind),
			SizeBytes:      row.SizeBytes,
			Verification:   offlineVerificationAs,
			VerifiedAtUnix: row.LastVerifiedAt,
			ReleaseLabel:   offlineReleaseLabel(req.Album, nil),
		}
		switch state {
		case library.OfflineStateAvailableHere:
			file.Verification = offlineVerificationOK
		case library.OfflineStateStale:
			file.Verification = offlineVerificationOld
		case library.OfflineStateMissing:
			file.Verification = offlineVerificationNo
		}
		if row.LocalPath != "" {
			file.Quality = offlineProbeQuality(row.LocalPath)
			if info, statErr := os.Stat(row.LocalPath); statErr == nil && file.SizeBytes == 0 {
				file.SizeBytes = info.Size()
			}
		}
		addFile(file)
	}
	// A canonical daemon file that no client row references still belongs to this
	// track when the daemon reports it present.
	if daemonFresh && idx != nil {
		if item := idx.byName[nameKey]; item != nil {
			state, _ := library.ClassifyOfflineState(library.OfflineEvidence{
				DaemonState:  item.GetState(),
				DaemonRemote: daemonRemote,
				VerifiedAt:   now,
			}, now)
			addFile(offlineLocalFile{
				FileID:         offlineFileID(offlineStorageDaemon, item.GetContentId()),
				Origin:         offlineOriginDaemonLib,
				OriginLabel:    "PeerPolis library",
				Storage:        offlineStorageDaemon,
				State:          state,
				PinKind:        library.PinKindDeliberate,
				SizeBytes:      int64(item.GetSizeBytes()),
				Quality:        offlineItemQuality(item),
				Verification:   offlineVerificationOK,
				VerifiedAtUnix: now.Unix(),
				ReleaseLabel:   offlineReleaseLabel(req.Album, item),
			})
		}
	}
	if len(files) > limit {
		files = files[:limit]
		resp["truncated"] = true
	}

	active := offlineActiveFile{DeterminedBy: "none"}
	if req.ActiveCandidateID != "" {
		if id, ok := offlineActiveFileID(req.ActiveCandidateID, pins, mirrors, files, idx); ok {
			active = offlineActiveFile{FileID: id, DeterminedBy: "candidate_id"}
			for i := range files {
				if files[i].FileID == id {
					files[i].Active = true
				}
			}
		}
	}

	distinct := make(map[string]bool, len(files))
	var bytesTotal int64
	for _, file := range files {
		distinct[file.FileID] = true
		bytesTotal += file.SizeBytes
	}
	resp["files"] = files
	resp["active"] = active
	resp["distinct_content_count"] = len(distinct)
	resp["bytes"] = bytesTotal
	return EncodeOK(resp)
}

func offlineReleaseLabel(album string, item *pbv1.LibraryItemInfo) string {
	parts := make([]string, 0, 4)
	name := strings.TrimSpace(album)
	if item != nil {
		if a := strings.TrimSpace(item.GetAlbum()); a != "" {
			name = a
		}
	}
	if name != "" {
		parts = append(parts, name)
	}
	if item != nil {
		if year := item.GetYear(); year > 0 {
			parts = append(parts, fmt.Sprintf("%d", year))
		}
		if disc := item.GetDiscNo(); disc > 0 {
			parts = append(parts, fmt.Sprintf("Disc %d", disc))
		}
		if track := item.GetTrackNo(); track > 0 {
			parts = append(parts, fmt.Sprintf("Track %d", track))
		}
	}
	if len(parts) == 0 {
		return "Release unknown"
	}
	return strings.Join(parts, " · ")
}

func offlineItemQuality(item *pbv1.LibraryItemInfo) offlineFileQuality {
	if item == nil {
		return offlineFileQuality{}
	}
	q := offlineFileQuality{
		Codec:        strings.ToUpper(strings.TrimSpace(item.GetCodec())),
		BitrateKbps:  int(item.GetBitrateKbps()),
		SampleRateHz: int(item.GetSampleRateHz()),
		BitDepth:     int(item.GetBitDepth()),
		Channels:     int(item.GetChannels()),
	}
	q.Probed = q.Codec != "" || q.BitrateKbps > 0 || q.SampleRateHz > 0 || q.BitDepth > 0 || q.Channels > 0
	return q
}

// offlineQualityCache bounds local header probes: one entry per file, 10 minutes.
type offlineQualityEntry struct {
	quality offlineFileQuality
	size    int64
	mtime   int64
	at      time.Time
}

var offlineQualityCache = struct {
	mu      sync.Mutex
	entries map[string]offlineQualityEntry
}{entries: make(map[string]offlineQualityEntry)}

const offlineQualityCacheTTL = 10 * time.Minute

func offlineProbeQuality(path string) offlineFileQuality {
	path = strings.TrimSpace(path)
	if path == "" {
		return offlineFileQuality{}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return offlineFileQuality{}
	}
	key := path
	offlineQualityCache.mu.Lock()
	if entry, ok := offlineQualityCache.entries[key]; ok &&
		entry.size == info.Size() && entry.mtime == info.ModTime().Unix() &&
		time.Since(entry.at) < offlineQualityCacheTTL {
		offlineQualityCache.mu.Unlock()
		return entry.quality
	}
	if len(offlineQualityCache.entries) > 512 {
		offlineQualityCache.entries = make(map[string]offlineQualityEntry)
	}
	offlineQualityCache.mu.Unlock()

	probed := resolvers.ProbeLocalAudioFile(path)
	quality := offlineFileQuality{
		Codec:        strings.ToUpper(strings.TrimSpace(probed.Codec)),
		BitrateKbps:  probed.BitrateKbps,
		SampleRateHz: probed.SampleRateHz,
		BitDepth:     probed.BitDepth,
		Channels:     probed.Channels,
		Probed:       probed.Probed,
	}
	offlineQualityCache.mu.Lock()
	offlineQualityCache.entries[key] = offlineQualityEntry{
		quality: quality, size: info.Size(), mtime: info.ModTime().Unix(), at: time.Now(),
	}
	offlineQualityCache.mu.Unlock()
	return quality
}

func offlineActiveFileID(candidateID string, pins []library.OfflinePin, mirrors []library.MirrorInventoryRow, files []offlineLocalFile, idx *offlineDaemonIndex) (string, bool) {
	candidateID = strings.TrimSpace(candidateID)
	switch {
	case strings.HasPrefix(candidateID, "offline:"):
		pinID := strings.TrimPrefix(candidateID, "offline:")
		for _, p := range pins {
			if p.PinID != pinID {
				continue
			}
			identity := strings.TrimSpace(p.ContentID)
			if identity == "" {
				identity = "pin:" + p.PinID
			}
			return offlineFileID(offlineStoragePin, identity), true
		}
	case strings.HasPrefix(candidateID, "daemonlib:"):
		daemonPinID := strings.TrimPrefix(candidateID, "daemonlib:")
		for _, p := range pins {
			if p.DaemonPinID == daemonPinID {
				identity := strings.TrimSpace(p.ContentID)
				if identity == "" {
					identity = "daemonlib:" + daemonPinID
				}
				return offlineFileID(offlineStoragePin, identity), true
			}
		}
		for _, row := range mirrors {
			if row.DaemonPinID == daemonPinID {
				return offlineFileID(offlineStorageMirror, row.ContentID), true
			}
		}
		if idx != nil {
			if item := idx.byPinID[daemonPinID]; item != nil {
				identity := offlineFileID(offlineStorageDaemon, item.GetContentId())
				for _, file := range files {
					if file.FileID == identity {
						return identity, true
					}
				}
			}
		}
		for _, file := range files {
			if file.Storage == offlineStorageDaemon {
				return file.FileID, true
			}
		}
	}
	return "", false
}

type offlineFilesVerifyRequest struct {
	FileID        string `json:"file_id,omitempty"`
	TrackKey      string `json:"track_key,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title,omitempty"`
	Artist        string `json:"artist,omitempty"`
	Album         string `json:"album,omitempty"`
}

func (r *Router) handleLibraryFilesVerify(ctx context.Context, reqJSON []byte) []byte {
	var req offlineFilesVerifyRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.files.verify request."))
	}
	fileID := strings.TrimSpace(req.FileID)
	if fileID == "" || len(fileID) > 32 {
		return EncodeErrorCode("invalid_argument", errors.New("file_id is required."))
	}
	if r == nil || r.offlineStore == nil {
		return EncodeErrorCode("internal", errors.New("Offline inventory is not initialized."))
	}
	trackKey := strings.TrimSpace(req.TrackKey)
	if trackKey == "" {
		trackKey = library.CanonicalTrackKey(req.RecordingMBID, req.Artist, req.Title)
	}
	pins, err := r.offlineStore.ListPinsByTrack(ctx, trackKey, req.RecordingMBID, req.Artist, req.Title, offlineInventoryTrackFiles)
	if err != nil {
		return EncodeErrorCode("internal", fmt.Errorf("Could not verify the local file: %v", err))
	}
	now := time.Now().UTC()
	for _, p := range pins {
		identity := strings.TrimSpace(p.ContentID)
		if identity == "" {
			identity = "pin:" + p.PinID
		}
		if offlineFileID(offlineStoragePin, identity) != fileID {
			continue
		}
		state := library.OfflineStateMissing
		reason := library.OfflineReasonFileUnreadable
		checked := false
		switch {
		case strings.TrimSpace(p.LocalPath) != "":
			checked = true
			if info, statErr := os.Stat(p.LocalPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
				state, reason = library.OfflineStateAvailableHere, library.OfflineReasonDeliberatePin
			}
		case r.offlineDaemonCanResolve() && strings.TrimSpace(p.ContentID) != "":
			checked = true
			if resp, rpcErr := r.daemonClient.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: p.ContentID}); rpcErr == nil && resp != nil {
				if resp.GetFound() && !strings.EqualFold(strings.TrimSpace(resp.GetItem().GetState()), "missing") {
					state, reason = library.OfflineStateAvailableHere, library.OfflineReasonDaemonLibrary
				}
			}
		case p.LibraryState == "present":
			state, reason = library.OfflineStateAvailableHere, library.OfflineReasonDaemonLibrary
		}
		if !checked {
			// Nothing could actually be inspected this request. Report that
			// honestly instead of refreshing an unverified claim.
			return EncodeOK(map[string]any{
				"file_id":          fileID,
				"state":            library.OfflineStateStale,
				"state_reason":     library.OfflineReasonDaemonUnreachable,
				"verification":     offlineVerificationOld,
				"bytes":            p.SizeBytes,
				"verified_at_unix": p.LibraryVerifiedAt,
				"changed":          false,
			})
		}
		persisted := "present"
		if state == library.OfflineStateMissing {
			persisted = "missing"
		}
		if err := r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, persisted); err != nil {
			return EncodeErrorCode("store_error", fmt.Errorf("Could not record the verification: %v", err))
		}
		_ = r.Emit("offline.updated", map[string]any{
			"action": "verify", "track_key": trackKey, "state": state,
		})
		return EncodeOK(map[string]any{
			"file_id":          fileID,
			"state":            state,
			"state_reason":     reason,
			"verification":     offlineVerificationOK,
			"bytes":            p.SizeBytes,
			"verified_at_unix": now.Unix(),
			"changed":          true,
		})
	}
	return EncodeErrorCode("not_found", errors.New("That local file is no longer part of the inventory."))
}

// ---- Explicit local version choice ----

// preferredOfflineFileID reads the opaque file choice from a stream.resolve
// request. The audio layer forwards the whole track map, so the field may arrive
// either top-level or inside "track"; both are accepted for compatibility.
func preferredOfflineFileID(reqJSON []byte) string {
	var raw struct {
		PreferredFileID string `json:"preferred_file_id"`
		Track           struct {
			PreferredFileID string `json:"preferred_file_id"`
		} `json:"track"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &raw); err != nil {
		return ""
	}
	if id := strings.TrimSpace(raw.PreferredFileID); id != "" {
		return id
	}
	return strings.TrimSpace(raw.Track.PreferredFileID)
}

// offlinePreferredReference maps an opaque file id back to the identities the
// resolver understands. It only reads rows already associated with the track.
func (r *Router) offlinePreferredReference(ctx context.Context, fileID string, track metadata.TrackMeta) (pinID, contentID string) {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" || r == nil || r.offlineStore == nil {
		return "", ""
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	pins, err := r.offlineStore.ListPinsByTrack(ctx, trackKey, track.RecordingMBID, track.ArtistName, track.Title, offlineInventoryTrackFiles)
	if err != nil {
		return "", ""
	}
	for _, pin := range pins {
		identity := strings.TrimSpace(pin.ContentID)
		if identity == "" {
			identity = "pin:" + pin.PinID
		}
		if offlineFileID(offlineStoragePin, identity) == fileID {
			return pin.PinID, pin.ContentID
		}
	}
	if r.mirrorStore != nil {
		keys := []string{trackKey}
		if alt := library.CanonicalTrackKey("", track.ArtistName, track.Title); alt != trackKey {
			keys = append(keys, alt)
		}
		if mirrors, mErr := r.mirrorStore.ListMirrorRefsByTrackKeys(ctx, keys, offlineInventoryTrackFiles); mErr == nil {
			for _, row := range mirrors {
				if offlineFileID(offlineStorageMirror, row.ContentID) == fileID {
					return "", row.ContentID
				}
			}
		}
	}
	idx := r.offlineDaemonIndex(ctx)
	if idx != nil {
		for cid := range idx.byContent {
			if offlineFileID(offlineStorageDaemon, cid) == fileID {
				return "", cid
			}
		}
	}
	return "", ""
}

// ---- Remove one local version ----

type offlineFilesRemoveRequest struct {
	FileID            string `json:"file_id,omitempty"`
	TrackKey          string `json:"track_key,omitempty"`
	RecordingMBID     string `json:"recording_mbid,omitempty"`
	Title             string `json:"title,omitempty"`
	Artist            string `json:"artist,omitempty"`
	Album             string `json:"album,omitempty"`
	ActiveCandidateID string `json:"active_candidate_id,omitempty"`
	Confirm           bool   `json:"confirm,omitempty"`
}

// handleLibraryFilesRemove deletes exactly one client-owned local file. The
// command is destructive and therefore requires confirm=true; files the daemon
// library or the mirror owns are refused with an explanation instead of being
// deleted behind their manager's back.
func (r *Router) handleLibraryFilesRemove(ctx context.Context, reqJSON []byte) []byte {
	var req offlineFilesRemoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.files.remove request."))
	}
	fileID := strings.TrimSpace(req.FileID)
	if fileID == "" || len(fileID) > 32 {
		return EncodeErrorCode("invalid_argument", errors.New("file_id is required."))
	}
	if !req.Confirm {
		return EncodeErrorCode("confirm_required", errors.New("Removing a local file requires explicit confirmation."))
	}
	if r == nil || r.offlineStore == nil || r.offlineMgr == nil {
		return EncodeErrorCode("internal", errors.New("Offline inventory is not initialized."))
	}
	trackKey := strings.TrimSpace(req.TrackKey)
	if trackKey == "" {
		trackKey = library.CanonicalTrackKey(req.RecordingMBID, req.Artist, req.Title)
	}
	pins, err := r.offlineStore.ListPinsByTrack(ctx, trackKey, req.RecordingMBID, req.Artist, req.Title, offlineInventoryTrackFiles)
	if err != nil {
		return EncodeErrorCode("internal", fmt.Errorf("Could not read local files: %v", err))
	}
	for _, pin := range pins {
		identity := strings.TrimSpace(pin.ContentID)
		if identity == "" {
			identity = "pin:" + pin.PinID
		}
		if offlineFileID(offlineStoragePin, identity) != fileID {
			continue
		}
		unpinRaw, _ := json.Marshal(map[string]any{"pin_id": pin.PinID})
		result := r.handleOfflineUnpin(ctx, r.offlineMgr, unpinRaw)
		var env struct {
			OK   bool           `json:"ok"`
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(result, &env); err != nil || !env.OK {
			return result
		}
		remaining := 0
		if after, aErr := r.offlineStore.ListPinsByTrack(ctx, trackKey, req.RecordingMBID, req.Artist, req.Title, offlineInventoryTrackFiles); aErr == nil {
			remaining = len(after)
		}
		activeRemoved := strings.EqualFold(strings.TrimSpace(req.ActiveCandidateID), "offline:"+pin.PinID)
		reclaimed, _ := env.Data["reclaimed_bytes"].(float64)
		return EncodeOK(map[string]any{
			"removed":         true,
			"file_id":         fileID,
			"active_removed":  activeRemoved,
			"remaining_files": remaining,
			"reclaimed_bytes": int64(reclaimed),
			"stats":           env.Data["stats"],
		})
	}
	// A mirror or canonical daemon file is managed by the library/mirror
	// managers; deleting it here could break other tracks that reference it.
	return EncodeErrorCode("unsupported",
		errors.New("Only downloaded copies on this device can be removed here. Use the album or Transfers screen for library-managed files."))
}
