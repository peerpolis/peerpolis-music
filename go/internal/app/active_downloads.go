package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// Active download engines registered by the router (UI M88).
const (
	ActiveDownloadEngineOfflinePin  = "offline_pin"
	ActiveDownloadEngineYouTube     = "youtube"
	ActiveDownloadEngineDebridCloud = "debrid_cloud"
)

// Deterministic slow-download thresholds (UI M88 D6). They are intentionally
// conservative so a normal 1-2 s torrent startup never flips to a preview.
const (
	defaultSlowDownloadMinElapsed       = 4 * time.Second
	defaultSlowDownloadMinBufferedBytes = int64(256 * 1024)
	defaultSlowDownloadMinBytesPerSec   = float64(16 * 1024)
)

// ActiveAlbumDownload describes one user-initiated album download registered in
// the ActiveDownloadRegistry.
type ActiveAlbumDownload struct {
	AlbumKey           string
	AlbumMBID          string
	ScopeKey           string
	ScopeType          string
	ScopeID            string
	ArtistName         string
	AlbumTitle         string
	Engine             string
	JobID              string
	SourceIsYouTube    bool
	InfoHash           string
	InfoHashV2         string
	GroupID            string
	Visibility         string
	ReleaseTitle       string
	Tier               int
	ProviderKind       string
	ProviderName       string
	Delivery           string
	DebridProviderName string
}

// ActiveTrackDownload is the live snapshot of one track inside an active album
// download. Playback resolution reads it to attach to the exact same source and
// the registry uses its progress fields to detect stalled/crawling transfers.
type ActiveTrackDownload struct {
	AlbumKey           string    `json:"album_key,omitempty"`
	AlbumMBID          string    `json:"album_mbid,omitempty"`
	ScopeKey           string    `json:"scope_key,omitempty"`
	Engine             string    `json:"engine,omitempty"`
	JobID              string    `json:"job_id,omitempty"`
	SourceIsYouTube    bool      `json:"source_is_youtube,omitempty"`
	TrackKey           string    `json:"track_key,omitempty"`
	RecordingMBID      string    `json:"recording_mbid,omitempty"`
	Title              string    `json:"title,omitempty"`
	ArtistName         string    `json:"artist_name,omitempty"`
	AlbumTitle         string    `json:"album_title,omitempty"`
	State              string    `json:"state,omitempty"`
	StreamURL          string    `json:"-"`
	TransferID         string    `json:"transfer_id,omitempty"`
	ContentID          string    `json:"content_id,omitempty"`
	PiecesRoot         string    `json:"pieces_root,omitempty"`
	MimeType           string    `json:"mime_type,omitempty"`
	Codec              string    `json:"codec,omitempty"`
	FileName           string    `json:"file_name,omitempty"`
	SizeBytes          uint64    `json:"size_bytes,omitempty"`
	Tier               int       `json:"tier,omitempty"`
	InfoHash           string    `json:"info_hash,omitempty"`
	InfoHashV2         string    `json:"info_hash_v2,omitempty"`
	GroupID            string    `json:"group_id,omitempty"`
	GroupName          string    `json:"group_name,omitempty"`
	ReleaseTitle       string    `json:"release_title,omitempty"`
	Visibility         string    `json:"visibility,omitempty"`
	ProviderKind       string    `json:"provider_kind,omitempty"`
	ProviderName       string    `json:"provider_name,omitempty"`
	Delivery           string    `json:"delivery,omitempty"`
	DebridProviderName string    `json:"debrid_provider_name,omitempty"`
	FileIndex          int       `json:"file_index,omitempty"`
	LocalPath          string    `json:"-"`
	ErrorCode          string    `json:"error_code,omitempty"`
	StartedAt          time.Time `json:"started_at,omitempty"`
	StartTime          time.Time `json:"-"`
	BytesDone          int64     `json:"bytes_done"`
	TotalBytes         int64     `json:"total_bytes"`
	BytesPerSec        float64   `json:"bytes_per_sec"`
	LastUpdatedAt      time.Time `json:"last_updated_at,omitempty"`

	// Opener is the per-(scopeKey,trackKey) single-flight opener bound to the
	// chosen album source. It is nil for non-offline album engines that have no
	// pre-bound opener yet.
	Opener library.OfflineSourceOpener `json:"-"`

	lastProgressAt    time.Time
	lastProgressBytes int64
}

type activeAlbumEntry struct {
	id                 string
	albumKey           string
	albumMBID          string
	scopeKey           string
	engine             string
	jobID              string
	sourceIsYouTube    bool
	infoHash           string
	infoHashV2         string
	groupID            string
	visibility         string
	releaseTitle       string
	tier               int
	providerKind       string
	providerName       string
	delivery           string
	debridProviderName string
	tracks             map[string]*ActiveTrackDownload
}

type activeOpenerCall struct {
	done chan struct{}
	src  *library.OfflineResolvedSource
	err  error
}

// ActiveDownloadRegistry is the thread-safe live view of user album downloads
// owned by the Router and consumed by playback resolution, auto-cache and
// album warmup (UI M88 D5-D7).
type ActiveDownloadRegistry struct {
	mu          sync.Mutex
	albums      map[string]*activeAlbumEntry
	albumIndex  map[string]map[string]struct{}
	tracks      map[string]*ActiveTrackDownload
	byRecording map[string][]*ActiveTrackDownload
	byTrackKey  map[string][]*ActiveTrackDownload
	byNormTrack map[string][]*ActiveTrackDownload
	openCalls   map[string]*activeOpenerCall
	openResults map[string]*library.OfflineResolvedSource

	// Deterministic test overrides; zero means use the defaults above.
	SlowMinElapsed       time.Duration
	SlowMinBufferedBytes int64
	SlowMinBytesPerSec   float64
	Now                  func() time.Time
}

func newActiveDownloadRegistry() *ActiveDownloadRegistry {
	return &ActiveDownloadRegistry{
		albums:      make(map[string]*activeAlbumEntry),
		albumIndex:  make(map[string]map[string]struct{}),
		tracks:      make(map[string]*ActiveTrackDownload),
		byRecording: make(map[string][]*ActiveTrackDownload),
		byTrackKey:  make(map[string][]*ActiveTrackDownload),
		byNormTrack: make(map[string][]*ActiveTrackDownload),
		openCalls:   make(map[string]*activeOpenerCall),
		openResults: make(map[string]*library.OfflineResolvedSource),
		Now:         func() time.Time { return time.Now().UTC() },
	}
}

func (r *ActiveDownloadRegistry) nowLocked() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now().UTC()
}

func normActiveKey(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func normActiveArtistTitle(artist, title string) string {
	a := strings.ToLower(strings.TrimSpace(artist))
	t := strings.ToLower(strings.TrimSpace(title))
	if a == "" && t == "" {
		return ""
	}
	return a + "|" + t
}

func activeTrackMapKey(scopeKey, trackKey string) string {
	return strings.TrimSpace(scopeKey) + "\x00" + strings.TrimSpace(trackKey)
}

func cloneOfflineResolvedSource(src *library.OfflineResolvedSource) *library.OfflineResolvedSource {
	if src == nil {
		return nil
	}
	cp := *src
	return &cp
}

func activeEntryTrackKey(spec library.OfflineTrackSpec) string {
	if k := strings.TrimSpace(spec.TrackKey); k != "" {
		return k
	}
	return library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)
}

func activeEntryTrackKeyFromJob(track library.DebridCloudTrack) string {
	return library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
}

// RegisterAlbum registers an active album download and returns a copy of items
// whose OfflineSourceOpeners are wrapped in the per-(scopeKey,trackKey)
// single-flight opener. The caller must pass the returned items to the album
// download worker so Play and the worker share the exact same opened source.
func (r *ActiveDownloadRegistry) RegisterAlbum(info ActiveAlbumDownload, items []library.OfflinePinItem) []library.OfflinePinItem {
	if r == nil {
		return items
	}
	scopeKey := strings.TrimSpace(info.ScopeKey)
	if scopeKey == "" {
		switch {
		case strings.TrimSpace(info.ScopeType) != "" && strings.TrimSpace(info.ScopeID) != "":
			scopeKey = library.OfflineScopeKey(info.ScopeType, info.ScopeID, "")
		case strings.TrimSpace(info.AlbumMBID) != "":
			scopeKey = library.OfflineScopeKey(library.OfflineScopeAlbum, info.AlbumMBID, "")
		case strings.TrimSpace(info.AlbumKey) != "":
			scopeKey = "album:" + strings.TrimSpace(info.AlbumKey)
		case strings.TrimSpace(info.JobID) != "":
			scopeKey = "job:" + strings.TrimSpace(info.JobID)
		}
	}
	if scopeKey == "" {
		return items
	}
	engine := strings.TrimSpace(info.Engine)
	if engine == "" {
		engine = ActiveDownloadEngineOfflinePin
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.albums[scopeKey]; existing != nil {
		r.removeAlbumLocked(existing)
	}

	album := &activeAlbumEntry{
		id:                 scopeKey,
		albumKey:           strings.TrimSpace(info.AlbumKey),
		albumMBID:          strings.TrimSpace(info.AlbumMBID),
		scopeKey:           scopeKey,
		engine:             engine,
		jobID:              strings.TrimSpace(info.JobID),
		sourceIsYouTube:    info.SourceIsYouTube || engine == ActiveDownloadEngineYouTube,
		infoHash:           strings.TrimSpace(info.InfoHash),
		infoHashV2:         strings.TrimSpace(info.InfoHashV2),
		groupID:            strings.TrimSpace(info.GroupID),
		visibility:         strings.TrimSpace(info.Visibility),
		releaseTitle:       strings.TrimSpace(info.ReleaseTitle),
		tier:               info.Tier,
		providerKind:       strings.TrimSpace(info.ProviderKind),
		providerName:       strings.TrimSpace(info.ProviderName),
		delivery:           strings.TrimSpace(info.Delivery),
		debridProviderName: strings.TrimSpace(info.DebridProviderName),
		tracks:             make(map[string]*ActiveTrackDownload, len(items)),
	}
	r.albums[scopeKey] = album
	for _, alias := range []string{
		info.AlbumKey,
		info.AlbumMBID,
		scopeKey,
		library.CanonicalAlbumKey(info.AlbumMBID, info.ArtistName, info.AlbumTitle),
	} {
		key := normActiveKey(alias)
		if key == "" || key == "album:|" {
			continue
		}
		if r.albumIndex[key] == nil {
			r.albumIndex[key] = make(map[string]struct{})
		}
		r.albumIndex[key][scopeKey] = struct{}{}
	}

	out := make([]library.OfflinePinItem, len(items))
	copy(out, items)
	for i := range out {
		item := out[i]
		spec := item.Spec
		trackKey := activeEntryTrackKey(spec)
		if trackKey == "" || trackKey == "track:|" {
			continue
		}
		entry := &ActiveTrackDownload{
			AlbumKey:           album.albumKey,
			AlbumMBID:          album.albumMBID,
			ScopeKey:           scopeKey,
			Engine:             engine,
			JobID:              album.jobID,
			SourceIsYouTube:    album.sourceIsYouTube,
			TrackKey:           trackKey,
			RecordingMBID:      strings.TrimSpace(spec.RecordingMBID),
			Title:              strings.TrimSpace(spec.Title),
			ArtistName:         strings.TrimSpace(spec.ArtistName),
			AlbumTitle:         strings.TrimSpace(spec.AlbumTitle),
			State:              "pending",
			InfoHash:           album.infoHash,
			InfoHashV2:         album.infoHashV2,
			GroupID:            album.groupID,
			Visibility:         album.visibility,
			ReleaseTitle:       album.releaseTitle,
			Tier:               album.tier,
			ProviderKind:       album.providerKind,
			ProviderName:       album.providerName,
			Delivery:           album.delivery,
			DebridProviderName: album.debridProviderName,
			FileIndex:          -1,
		}
		orig := item.Opener
		if orig == nil && item.Source != nil {
			src := cloneOfflineResolvedSource(item.Source)
			orig = func(context.Context, library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
				return cloneOfflineResolvedSource(src), nil
			}
		}
		if item.Source != nil {
			r.applySourceLocked(entry, item.Source)
			entry.State = "downloading"
			now := r.nowLocked()
			if entry.StartedAt.IsZero() {
				entry.StartedAt = now
				entry.StartTime = now
			}
			r.openResults[activeTrackMapKey(scopeKey, trackKey)] = cloneOfflineResolvedSource(item.Source)
		}
		if orig != nil {
			entry.Opener = r.wrapOpener(scopeKey, trackKey, orig)
			out[i].Opener = entry.Opener
		}
		album.tracks[trackKey] = entry
		r.tracks[activeTrackMapKey(scopeKey, trackKey)] = entry
		r.addTrackIndexLocked(entry)
	}
	return out
}

func (r *ActiveDownloadRegistry) addTrackIndexLocked(entry *ActiveTrackDownload) {
	if entry == nil {
		return
	}
	if rec := normActiveKey(entry.RecordingMBID); rec != "" {
		r.byRecording[rec] = append(r.byRecording[rec], entry)
	}
	if tk := normActiveKey(entry.TrackKey); tk != "" {
		r.byTrackKey[tk] = append(r.byTrackKey[tk], entry)
	}
	if norm := normActiveArtistTitle(entry.ArtistName, entry.Title); norm != "" && norm != "|" {
		r.byNormTrack[norm] = append(r.byNormTrack[norm], entry)
	}
}

func removeEntryFromSlice(list []*ActiveTrackDownload, target *ActiveTrackDownload) []*ActiveTrackDownload {
	out := list[:0]
	for _, e := range list {
		if e != nil && e != target {
			out = append(out, e)
		}
	}
	return out
}

func (r *ActiveDownloadRegistry) removeTrackIndexLocked(entry *ActiveTrackDownload) {
	if entry == nil {
		return
	}
	if rec := normActiveKey(entry.RecordingMBID); rec != "" {
		r.byRecording[rec] = removeEntryFromSlice(r.byRecording[rec], entry)
		if len(r.byRecording[rec]) == 0 {
			delete(r.byRecording, rec)
		}
	}
	if tk := normActiveKey(entry.TrackKey); tk != "" {
		r.byTrackKey[tk] = removeEntryFromSlice(r.byTrackKey[tk], entry)
		if len(r.byTrackKey[tk]) == 0 {
			delete(r.byTrackKey, tk)
		}
	}
	if norm := normActiveArtistTitle(entry.ArtistName, entry.Title); norm != "" && norm != "|" {
		r.byNormTrack[norm] = removeEntryFromSlice(r.byNormTrack[norm], entry)
		if len(r.byNormTrack[norm]) == 0 {
			delete(r.byNormTrack, norm)
		}
	}
}

func (r *ActiveDownloadRegistry) removeAlbumLocked(album *activeAlbumEntry) {
	if album == nil {
		return
	}
	delete(r.albums, album.id)
	for _, entry := range album.tracks {
		delete(r.tracks, activeTrackMapKey(entry.ScopeKey, entry.TrackKey))
		r.removeTrackIndexLocked(entry)
		delete(r.openResults, activeTrackMapKey(entry.ScopeKey, entry.TrackKey))
	}
	for alias, ids := range r.albumIndex {
		delete(ids, album.id)
		if len(ids) == 0 {
			delete(r.albumIndex, alias)
		}
	}
}

// UnregisterScope removes an active album registration and all its track keys.
func (r *ActiveDownloadRegistry) UnregisterScope(scopeKey string) {
	if r == nil {
		return
	}
	key := strings.TrimSpace(scopeKey)
	if key == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if album := r.albums[key]; album != nil {
		r.removeAlbumLocked(album)
	}
	// Defensive cleanup for track/open entries that were registered without an
	// owning album map entry.
	prefix := key + "\x00"
	for k, entry := range r.tracks {
		if strings.HasPrefix(k, prefix) {
			delete(r.tracks, k)
			r.removeTrackIndexLocked(entry)
		}
	}
	for k := range r.openResults {
		if strings.HasPrefix(k, prefix) {
			delete(r.openResults, k)
		}
	}
	for k := range r.openCalls {
		if strings.HasPrefix(k, prefix) {
			delete(r.openCalls, k)
		}
	}
}

// UnregisterByJobID removes any active album registered for an engine job id.
func (r *ActiveDownloadRegistry) UnregisterByJobID(jobID string) {
	if r == nil {
		return
	}
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return
	}
	r.mu.Lock()
	var keys []string
	for id, album := range r.albums {
		if album.jobID == jobID {
			keys = append(keys, id)
		}
	}
	r.mu.Unlock()
	for _, key := range keys {
		r.UnregisterScope(key)
	}
}

// UnregisterAlbum removes any active album matching albumKey or albumMBID.
func (r *ActiveDownloadRegistry) UnregisterAlbum(albumKey, albumMBID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	ids := make(map[string]struct{})
	for _, raw := range []string{albumKey, albumMBID} {
		if k := normActiveKey(raw); k != "" {
			for id := range r.albumIndex[k] {
				ids[id] = struct{}{}
			}
		}
	}
	r.mu.Unlock()
	for id := range ids {
		r.UnregisterScope(id)
	}
}

// HasActiveAlbum reports whether any active album download matches albumKey or
// albumMBID (covers OfflinePinManager, YouTube and Debrid cloud engines).
func (r *ActiveDownloadRegistry) HasActiveAlbum(albumKey, albumMBID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, raw := range []string{albumKey, albumMBID} {
		key := normActiveKey(raw)
		if key == "" {
			continue
		}
		if len(r.albumIndex[key]) > 0 {
			return true
		}
	}
	return false
}

// ScopeRegistered reports whether the exact scope key is currently registered.
func (r *ActiveDownloadRegistry) ScopeRegistered(scopeKey string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.albums[strings.TrimSpace(scopeKey)]
	return ok
}

// HasAnyUserDownload reports whether any user-initiated album download engine is active.
func (r *ActiveDownloadRegistry) HasAnyUserDownload() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.albums) > 0
}

// LookupTrack matches an active track download by RecordingMBID, TrackKey, or
// normalized artist|title. It returns a safe snapshot copy.
func (r *ActiveDownloadRegistry) LookupTrack(track metadata.TrackMeta) (*ActiveTrackDownload, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var candidates []*ActiveTrackDownload
	if rec := normActiveKey(track.RecordingMBID); rec != "" {
		candidates = append(candidates, r.byRecording[rec]...)
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	if tk := normActiveKey(trackKey); tk != "" {
		candidates = append(candidates, r.byTrackKey[tk]...)
	}
	if norm := normActiveArtistTitle(track.ArtistName, track.Title); norm != "" && norm != "|" {
		candidates = append(candidates, r.byNormTrack[norm]...)
	}
	seen := make(map[*ActiveTrackDownload]bool, len(candidates))
	for _, entry := range candidates {
		if entry == nil || seen[entry] {
			continue
		}
		seen[entry] = true
		if entry.State == "pinned" || entry.State == "error" || entry.State == "canceled" {
			continue
		}
		cp := *entry
		return &cp, true
	}
	return nil, false
}

// IsTrackDownloadSlow applies the deterministic slow-download threshold:
// elapsed >= 4s AND BytesDone < 256 KiB AND EWMA BytesPerSec < 16 KiB/s.
func (r *ActiveDownloadRegistry) IsTrackDownloadSlow(entry *ActiveTrackDownload, now time.Time) bool {
	if entry == nil {
		return false
	}
	minElapsed := defaultSlowDownloadMinElapsed
	minBuffered := defaultSlowDownloadMinBufferedBytes
	minRate := defaultSlowDownloadMinBytesPerSec
	if r != nil {
		if r.SlowMinElapsed > 0 {
			minElapsed = r.SlowMinElapsed
		}
		if r.SlowMinBufferedBytes > 0 {
			minBuffered = r.SlowMinBufferedBytes
		}
		if r.SlowMinBytesPerSec > 0 {
			minRate = r.SlowMinBytesPerSec
		}
	}
	started := entry.StartedAt
	if started.IsZero() {
		started = entry.StartTime
	}
	if started.IsZero() {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if now.Sub(started) < minElapsed {
		return false
	}
	if entry.BytesDone >= minBuffered {
		return false
	}
	if entry.BytesPerSec >= minRate {
		return false
	}
	return true
}

func (r *ActiveDownloadRegistry) wrapOpener(scopeKey, trackKey string, orig library.OfflineSourceOpener) library.OfflineSourceOpener {
	if orig == nil {
		return nil
	}
	return func(ctx context.Context, spec library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
		return r.openSingleFlight(ctx, scopeKey, trackKey, orig, spec)
	}
}

func (r *ActiveDownloadRegistry) openSingleFlight(
	ctx context.Context,
	scopeKey, trackKey string,
	orig library.OfflineSourceOpener,
	spec library.OfflineTrackSpec,
) (*library.OfflineResolvedSource, error) {
	if orig == nil {
		return nil, library.ErrOfflineNoSource
	}
	mapKey := activeTrackMapKey(scopeKey, trackKey)
	r.mu.Lock()
	if cached := r.openResults[mapKey]; cached != nil {
		cp := cloneOfflineResolvedSource(cached)
		r.mu.Unlock()
		return cp, nil
	}
	if call := r.openCalls[mapKey]; call != nil {
		r.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneOfflineResolvedSource(call.src), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &activeOpenerCall{done: make(chan struct{})}
	r.openCalls[mapKey] = call
	if entry := r.tracks[mapKey]; entry != nil {
		if entry.State == "" || entry.State == "pending" {
			entry.State = "opening"
		}
		if entry.StartedAt.IsZero() {
			now := r.nowLocked()
			entry.StartedAt = now
			entry.StartTime = now
		}
		entry.LastUpdatedAt = r.nowLocked()
	}
	r.mu.Unlock()

	src, err := orig(ctx, spec)

	r.mu.Lock()
	call.src = cloneOfflineResolvedSource(src)
	call.err = err
	entry := r.tracks[mapKey]
	if err == nil && src != nil && entry != nil {
		r.openResults[mapKey] = cloneOfflineResolvedSource(src)
		r.applySourceLocked(entry, src)
		if entry.State == "" || entry.State == "pending" || entry.State == "opening" {
			entry.State = "downloading"
		}
		if entry.StartedAt.IsZero() {
			now := r.nowLocked()
			entry.StartedAt = now
			entry.StartTime = now
		}
		entry.LastUpdatedAt = r.nowLocked()
	} else if entry != nil && entry.State == "opening" {
		entry.State = "pending"
	}
	if r.openCalls[mapKey] == call {
		delete(r.openCalls, mapKey)
	}
	close(call.done)
	r.mu.Unlock()
	return cloneOfflineResolvedSource(src), err
}

func (r *ActiveDownloadRegistry) applySourceLocked(entry *ActiveTrackDownload, src *library.OfflineResolvedSource) {
	if entry == nil || src == nil {
		return
	}
	if v := strings.TrimSpace(src.StreamURL); v != "" {
		entry.StreamURL = v
	}
	if v := strings.TrimSpace(src.TransferID); v != "" {
		entry.TransferID = v
	}
	if v := strings.TrimSpace(src.ContentID); v != "" {
		entry.ContentID = v
	}
	if v := strings.TrimSpace(src.PiecesRoot); v != "" {
		entry.PiecesRoot = v
	}
	if v := strings.TrimSpace(src.MimeType); v != "" {
		entry.MimeType = v
	}
	if v := strings.TrimSpace(src.Codec); v != "" {
		entry.Codec = strings.ToUpper(v)
	}
	if v := strings.TrimSpace(src.FileName); v != "" {
		entry.FileName = v
	}
	if v := strings.TrimSpace(src.GroupID); v != "" {
		entry.GroupID = v
	}
	if v := strings.TrimSpace(src.GroupName); v != "" {
		entry.GroupName = v
	}
	if v := strings.TrimSpace(src.InfoHashV2Hex); v != "" {
		entry.InfoHashV2 = v
	}
	if src.SizeBytes > 0 {
		entry.SizeBytes = src.SizeBytes
		if entry.TotalBytes <= 0 {
			entry.TotalBytes = int64(src.SizeBytes)
		}
	}
	if src.Tier > 0 {
		entry.Tier = src.Tier
	}
	if src.FileIndex >= 0 {
		entry.FileIndex = src.FileIndex
	}
	if v := strings.TrimSpace(src.InfoHash); v != "" {
		entry.InfoHash = v
	}
	if v := strings.TrimSpace(src.ProviderKind); v != "" {
		entry.ProviderKind = v
	}
	if v := strings.TrimSpace(src.ProviderName); v != "" {
		entry.ProviderName = v
	}
	if v := strings.TrimSpace(src.Delivery); v != "" {
		entry.Delivery = v
	}
	if v := strings.TrimSpace(src.DebridProviderName); v != "" {
		entry.DebridProviderName = v
	}
	if strings.TrimSpace(src.YouTubeVideoID) != "" || strings.EqualFold(src.Delivery, "youtube_music") {
		entry.SourceIsYouTube = true
		if entry.ProviderKind == "" {
			entry.ProviderKind = "youtube_music"
		}
		if entry.ProviderName == "" {
			entry.ProviderName = "YouTube Music"
		}
		if entry.Delivery == "" {
			entry.Delivery = "youtube_music"
		}
	}
	if entry.StartedAt.IsZero() {
		now := r.nowLocked()
		entry.StartedAt = now
		entry.StartTime = now
		entry.lastProgressAt = now
		entry.lastProgressBytes = 0
	}
	if entry.State == "" || entry.State == "pending" || entry.State == "opening" {
		entry.State = "downloading"
	}
}

// OnOfflineTrackUpdate consumes OfflinePinManager observer events for active
// offline album downloads.
func (r *ActiveDownloadRegistry) OnOfflineTrackUpdate(update library.OfflineTrackUpdate) {
	if r == nil {
		return
	}
	scopeKey := strings.TrimSpace(update.ScopeKey)
	if scopeKey == "" {
		scopeKey = library.OfflineScopeKey(update.ScopeType, update.ScopeID, "")
	}
	trackKey := strings.TrimSpace(update.TrackKey)
	if scopeKey == "" || trackKey == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.tracks[activeTrackMapKey(scopeKey, trackKey)]
	if entry == nil {
		return
	}
	now := r.nowLocked()
	if st := strings.TrimSpace(update.State); st != "" {
		entry.State = st
	}
	if update.Source != nil {
		r.applySourceLocked(entry, update.Source)
	}
	if strings.TrimSpace(update.LocalPath) != "" {
		entry.LocalPath = strings.TrimSpace(update.LocalPath)
	}
	if update.ErrorCode != "" {
		entry.ErrorCode = update.ErrorCode
	} else if update.State == "pinned" || update.State == "downloading" {
		entry.ErrorCode = ""
	}
	if update.State == "downloading" || update.State == "opening" || update.BytesDone > 0 || update.TotalBytes > 0 {
		if entry.StartedAt.IsZero() && (update.State == "downloading" || update.State == "opening" || update.BytesDone > 0) {
			entry.StartedAt = now
			entry.StartTime = now
			entry.lastProgressAt = now
			entry.lastProgressBytes = 0
		}
		if entry.lastProgressAt.IsZero() {
			entry.lastProgressAt = now
			entry.lastProgressBytes = entry.BytesDone
		}
		if update.BytesDone != entry.BytesDone || update.State == "downloading" {
			deltaT := now.Sub(entry.lastProgressAt).Seconds()
			deltaBytes := update.BytesDone - entry.lastProgressBytes
			if deltaBytes < 0 {
				deltaBytes = 0
			}
			if deltaT > 0 {
				instant := float64(deltaBytes) / deltaT
				if entry.BytesPerSec <= 0 {
					entry.BytesPerSec = instant
				} else {
					entry.BytesPerSec = 0.3*instant + 0.7*entry.BytesPerSec
				}
			}
			entry.lastProgressAt = now
			entry.lastProgressBytes = update.BytesDone
			entry.BytesDone = update.BytesDone
		}
		if update.TotalBytes > 0 {
			entry.TotalBytes = update.TotalBytes
		}
	}
	entry.LastUpdatedAt = now
}

// UpdateTrackProgress updates live byte counters for a registered track and
// refreshes the EWMA throughput. Exposed for deterministic tests and engines
// (YouTube/Debrid cloud) that report bytes directly.
func (r *ActiveDownloadRegistry) UpdateTrackProgress(scopeKey, trackKey string, bytesDone, totalBytes int64) {
	if r == nil {
		return
	}
	mapKey := activeTrackMapKey(scopeKey, trackKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.tracks[mapKey]
	if entry == nil {
		return
	}
	now := r.nowLocked()
	if entry.StartedAt.IsZero() {
		entry.StartedAt = now
		entry.StartTime = now
		entry.lastProgressAt = now
		entry.lastProgressBytes = 0
	}
	if entry.lastProgressAt.IsZero() {
		entry.lastProgressAt = now
		entry.lastProgressBytes = entry.BytesDone
	}
	deltaT := now.Sub(entry.lastProgressAt).Seconds()
	deltaBytes := bytesDone - entry.lastProgressBytes
	if deltaBytes < 0 {
		deltaBytes = 0
	}
	if deltaT > 0 {
		instant := float64(deltaBytes) / deltaT
		if entry.BytesPerSec <= 0 {
			entry.BytesPerSec = instant
		} else {
			entry.BytesPerSec = 0.3*instant + 0.7*entry.BytesPerSec
		}
	}
	entry.BytesDone = bytesDone
	if totalBytes > 0 {
		entry.TotalBytes = totalBytes
	}
	entry.lastProgressAt = now
	entry.lastProgressBytes = bytesDone
	entry.LastUpdatedAt = now
}

// UpdateTrackState updates one track's lifecycle state and (optionally)
// source/opener fields. Used by YouTube and Debrid cloud album registrations.
func (r *ActiveDownloadRegistry) UpdateTrackState(scopeKey, trackKey, state string, src *library.OfflineResolvedSource, bytesDone, totalBytes int64) {
	if r == nil {
		return
	}
	mapKey := activeTrackMapKey(scopeKey, trackKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.tracks[mapKey]
	if entry == nil {
		return
	}
	if st := strings.TrimSpace(state); st != "" {
		entry.State = st
	}
	if src != nil {
		r.applySourceLocked(entry, src)
	}
	now := r.nowLocked()
	if entry.StartedAt.IsZero() && (state == "downloading" || state == "opening" || bytesDone > 0) {
		entry.StartedAt = now
		entry.StartTime = now
		entry.lastProgressAt = now
		entry.lastProgressBytes = 0
	}
	entry.BytesDone = bytesDone
	if totalBytes > 0 {
		entry.TotalBytes = totalBytes
	}
	entry.LastUpdatedAt = now
}

// RegisterYouTubeAlbum binds a YouTube album download job to the registry.
func (r *ActiveDownloadRegistry) RegisterYouTubeAlbum(info ActiveAlbumDownload, specs []library.OfflineTrackSpec, openers map[string]library.OfflineSourceOpener) {
	if r == nil {
		return
	}
	info.Engine = ActiveDownloadEngineYouTube
	info.SourceIsYouTube = true
	if info.ProviderKind == "" {
		info.ProviderKind = "youtube_music"
	}
	if info.ProviderName == "" {
		info.ProviderName = "YouTube Music"
	}
	if info.Delivery == "" {
		info.Delivery = "youtube_music"
	}
	if info.ScopeKey == "" && strings.TrimSpace(info.ScopeID) != "" {
		info.ScopeKey = library.OfflineScopeKey(library.OfflineScopeAlbum, info.ScopeID, "")
	}
	items := make([]library.OfflinePinItem, 0, len(specs))
	for _, spec := range specs {
		key := activeEntryTrackKey(spec)
		var opener library.OfflineSourceOpener
		if openers != nil {
			opener = openers[key]
		}
		items = append(items, library.OfflinePinItem{Spec: spec, Opener: opener})
	}
	r.RegisterAlbum(info, items)
}

// RegisterDebridCloudAlbum binds an active Debrid cloud album job to the registry.
func (r *ActiveDownloadRegistry) RegisterDebridCloudAlbum(info ActiveAlbumDownload, tracks []library.DebridCloudTrack) {
	if r == nil {
		return
	}
	info.Engine = ActiveDownloadEngineDebridCloud
	if info.ProviderKind == "" {
		info.ProviderKind = "debrid"
	}
	if info.Delivery == "" {
		info.Delivery = "debrid"
	}
	items := make([]library.OfflinePinItem, 0, len(tracks))
	for _, tr := range tracks {
		items = append(items, library.OfflinePinItem{
			Spec: library.OfflineTrackSpec{
				TrackKey:      activeEntryTrackKeyFromJob(tr),
				RecordingMBID: strings.TrimSpace(tr.RecordingMBID),
				Title:         strings.TrimSpace(tr.Title),
				ArtistName:    strings.TrimSpace(tr.ArtistName),
				AlbumTitle:    strings.TrimSpace(tr.AlbumTitle),
				DurationMS:    tr.DurationMS,
			},
		})
	}
	r.RegisterAlbum(info, items)
}
