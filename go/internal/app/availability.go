package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 29 (D1/D2): truthful, per-track device-local availability.
//
// Two rendered states exist:
//
//   - downloaded: a deliberate pin whose canonical library/local file is present.
//   - cached:     an evictable local copy (auto-cache/prefetch pin) or a streamed
//     track whose whole body was observed locally in this session.
//
// The projection is computed in Go from the client offline-pin store joined with
// daemon library pins, plus a session-scoped tracker fed by daemon transfer
// telemetry and by the C++ playback layer (whole-track buffered over the daemon
// loopback). Session cache facts are deliberately never persisted: without a
// core cache-inventory API there is no truthful way to know that an evictable
// file still exists after an app restart, and a stale "downloaded" badge would
// lie. No new RPC, no SQLite migration and no QML business logic are involved.
const (
	availabilityStateDownloaded = "downloaded"
	availabilityStateCached     = "cached"

	availabilityReasonDeliberatePin = "deliberate_pin"
	availabilityReasonLibraryPin    = "library_pin"
	availabilityReasonBufferFull    = "media_buffer_full"
	availabilityReasonTransferDone  = "transfer_complete"
	availabilityReasonDaemonGone    = "daemon_disconnected"

	availabilityEventType = "library.availability.updated"

	availabilityMaxPlaybackSources = 512
	availabilitySourceMaxAge       = 6 * time.Hour
	availabilityPartialSlackMS     = 500
	availabilityDaemonPinLimit     = 500
)

// localAvailabilityEntry is one row of the library.availability projection. Keys
// are duplicated so QML can match whichever identity a row carries.
type localAvailabilityEntry struct {
	State             string `json:"state"`
	Reason            string `json:"reason"`
	TrackKey          string `json:"track_key"`
	RecordingMBID     string `json:"recording_mbid,omitempty"`
	Title             string `json:"title,omitempty"`
	Artist            string `json:"artist,omitempty"`
	PinKind           string `json:"pin_kind,omitempty"`
	PiecesRoot        string `json:"pieces_root,omitempty"`
	ContentID         string `json:"content_id,omitempty"`
	LibraryState      string `json:"library_state,omitempty"`
	StorageProvenance string `json:"storage_provenance,omitempty"`
	UpdatedAtMS       int64  `json:"updated_at_ms"`
}

// availabilityBufferSource identifies the playback source a buffer observation
// belongs to (plumbing only; never used for policy decisions).
type availabilityBufferSource struct {
	PiecesRoot   string `json:"pieces_root,omitempty"`
	InfoHash     string `json:"info_hash,omitempty"`
	FileIndex    int    `json:"file_index,omitempty"`
	Tier         int    `json:"tier,omitempty"`
	ProviderKind string `json:"provider_kind,omitempty"`
	StreamHost   string `json:"stream_host,omitempty"`
}

type availabilityPlaybackRef struct {
	track  metadata.TrackMeta
	source availabilityBufferSource
	at     time.Time
}

type availabilityTracker struct {
	mu sync.Mutex

	now  func() time.Time
	emit func(string, any)

	session      map[string]localAvailabilityEntry
	byTransfer   map[string]availabilityPlaybackRef
	byPiecesRoot map[string]availabilityPlaybackRef
	byInfoHash   map[string]availabilityPlaybackRef

	revision int64
}

func newAvailabilityTracker(emit func(string, any)) *availabilityTracker {
	return &availabilityTracker{
		now:          func() time.Time { return time.Now().UTC() },
		emit:         emit,
		session:      make(map[string]localAvailabilityEntry),
		byTransfer:   make(map[string]availabilityPlaybackRef),
		byPiecesRoot: make(map[string]availabilityPlaybackRef),
		byInfoHash:   make(map[string]availabilityPlaybackRef),
	}
}

func (t *availabilityTracker) Revision() int64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revision
}

// NoteOpenedSource records the track/source mapping of a transfer the playback
// layer opened (external torrent, Debrid, archive, ...). The transfer id is
// deterministic, so a later completed TransferStatus can be attributed exactly.
func (t *availabilityTracker) NoteOpenedSource(transferID string, track metadata.TrackMeta, source availabilityBufferSource) {
	if t == nil {
		return
	}
	transferID = strings.TrimSpace(transferID)
	if transferID == "" {
		// Without a transfer id, hash/pieces-root matching still works.
		t.NoteResolvedSource(track, source)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recordSourceLocked(transferID, track, source)
}

// NoteResolvedSource records a direct Tier 1-3 playback source (group/pool/local
// loopback) before the daemon registers its transfer; matching happens by pieces
// root or info hash when the transfer snapshot arrives.
func (t *availabilityTracker) NoteResolvedSource(track metadata.TrackMeta, source availabilityBufferSource) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recordSourceLocked("", track, source)
}

func (t *availabilityTracker) recordSourceLocked(transferID string, track metadata.TrackMeta, source availabilityBufferSource) {
	if strings.TrimSpace(track.Title) == "" && strings.TrimSpace(track.RecordingMBID) == "" {
		return
	}
	source.PiecesRoot = strings.ToLower(strings.TrimSpace(source.PiecesRoot))
	source.InfoHash = strings.ToLower(strings.TrimSpace(source.InfoHash))
	ref := availabilityPlaybackRef{track: track, source: source, at: t.now()}
	if transferID != "" {
		t.byTransfer[transferID] = ref
	}
	if source.PiecesRoot != "" {
		t.byPiecesRoot[source.PiecesRoot] = ref
	}
	if source.InfoHash != "" {
		t.byInfoHash[source.InfoHash] = ref
	}
	t.pruneSourcesLocked(ref.at)
}

func (t *availabilityTracker) pruneSourcesLocked(now time.Time) {
	prune := func(m map[string]availabilityPlaybackRef) {
		for key, ref := range m {
			if now.Sub(ref.at) > availabilitySourceMaxAge {
				delete(m, key)
			}
		}
	}
	prune(t.byTransfer)
	prune(t.byPiecesRoot)
	prune(t.byInfoHash)
	// Hard bound: a long session must not grow the map without limit.
	if len(t.byTransfer) > availabilityMaxPlaybackSources {
		t.byTransfer = make(map[string]availabilityPlaybackRef)
	}
	if len(t.byPiecesRoot) > availabilityMaxPlaybackSources {
		t.byPiecesRoot = make(map[string]availabilityPlaybackRef)
	}
	if len(t.byInfoHash) > availabilityMaxPlaybackSources {
		t.byInfoHash = make(map[string]availabilityPlaybackRef)
	}
}

// OnTransfer is the daemon transfer observer hook. It only turns a *completed*
// transfer into a session cache fact; partial transfers are never marked local.
func (t *availabilityTracker) OnTransfer(kind string, st *pbv1.TransferStatus) {
	if t == nil || st == nil {
		return
	}
	_ = kind
	if !availabilityTransferCompleted(st) {
		return
	}
	t.mu.Lock()
	ref, ok := t.byTransfer[st.GetTransferId()]
	if !ok || !availabilityRefMatches(ref, st) {
		ref, ok = t.byPiecesRoot[strings.ToLower(strings.TrimSpace(st.GetPiecesRoot()))]
	}
	if !ok || !availabilityRefMatches(ref, st) {
		ref, ok = t.byInfoHash[strings.ToLower(strings.TrimSpace(st.GetInfoHash()))]
	}
	t.mu.Unlock()
	if !ok {
		return
	}
	source := ref.source
	if source.PiecesRoot == "" {
		source.PiecesRoot = strings.ToLower(strings.TrimSpace(st.GetPiecesRoot()))
	}
	if source.InfoHash == "" {
		source.InfoHash = strings.ToLower(strings.TrimSpace(st.GetInfoHash()))
	}
	if source.FileIndex < 0 && st.GetFileIndex() >= 0 {
		source.FileIndex = int(st.GetFileIndex())
	}
	t.NoteBuffered(ref.track, source, availabilityReasonTransferDone)
}

// NoteBuffered stores one session cache fact and emits a delta event only when
// it actually changes the session state.
func (t *availabilityTracker) NoteBuffered(track metadata.TrackMeta, source availabilityBufferSource, reason string) (localAvailabilityEntry, bool) {
	if t == nil {
		return localAvailabilityEntry{}, false
	}
	key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	if key == "" {
		return localAvailabilityEntry{}, false
	}
	entry := localAvailabilityEntry{
		State:         availabilityStateCached,
		Reason:        reason,
		TrackKey:      key,
		RecordingMBID: strings.TrimSpace(track.RecordingMBID),
		Title:         strings.TrimSpace(track.Title),
		Artist:        strings.TrimSpace(track.ArtistName),
		PiecesRoot:    strings.ToLower(strings.TrimSpace(source.PiecesRoot)),
		UpdatedAtMS:   t.now().UnixMilli(),
	}
	t.mu.Lock()
	if previous, ok := t.session[key]; ok && previous.State == entry.State && previous.Reason == entry.Reason {
		t.mu.Unlock()
		return previous, false
	}
	t.session[key] = entry
	t.revision++
	revision := t.revision
	t.mu.Unlock()
	t.emitUpdated([]localAvailabilityEntry{entry}, nil, reason, revision)
	return entry, true
}

// OnDaemonStatus drops session cache facts when the daemon connection is lost:
// the local cache a previous epoch advertised cannot be verified (or played)
// through a new/absent daemon, so keeping the badge would lie.
func (t *availabilityTracker) OnDaemonStatus(st daemon.DaemonStatus) {
	if t == nil || st.Connected {
		return
	}
	t.mu.Lock()
	if len(t.session) == 0 {
		t.mu.Unlock()
		return
	}
	removes := make([]string, 0, len(t.session))
	for key := range t.session {
		removes = append(removes, key)
	}
	t.session = make(map[string]localAvailabilityEntry)
	t.revision++
	revision := t.revision
	t.mu.Unlock()
	sort.Strings(removes)
	t.emitUpdated(nil, removes, availabilityReasonDaemonGone, revision)
}

func (t *availabilityTracker) emitUpdated(upserts []localAvailabilityEntry, removes []string, reason string, revision int64) {
	if t == nil || t.emit == nil {
		return
	}
	if upserts == nil {
		upserts = []localAvailabilityEntry{}
	}
	if removes == nil {
		removes = []string{}
	}
	t.emit(availabilityEventType, map[string]any{
		"upserts":  upserts,
		"removes":  removes,
		"reason":   reason,
		"revision": revision,
	})
}

// Snapshot merges the session cache facts with the durable pin/library truth.
// downloaded wins over cached for the same track key.
func (t *availabilityTracker) Snapshot(daemonPins []*pbv1.LibraryPinInfo, pins []library.OfflinePin) []localAvailabilityEntry {
	out := make(map[string]localAvailabilityEntry)
	if t != nil {
		t.mu.Lock()
		for key, entry := range t.session {
			out[key] = entry
		}
		t.mu.Unlock()
	}

	clientByDaemonPinID := make(map[string]library.OfflinePin)
	clientByContentID := make(map[string]library.OfflinePin)
	clientByTrackKey := make(map[string]library.OfflinePin)
	for _, pin := range pins {
		if pin.Status != library.OfflineStatusPinned {
			continue
		}
		state, ok := availabilityStateForPinKind(pin.PinKind)
		if !ok {
			continue
		}
		if !availabilityPinFilePresent(pin) {
			continue
		}
		entry := availabilityEntryFromPin(pin, state, availabilityReasonDeliberatePin)
		if state == availabilityStateCached {
			entry.Reason = availabilityReasonLibraryPin
		}
		mergeAvailabilityEntry(out, entry)
		if id := strings.TrimSpace(pin.DaemonPinID); id != "" {
			clientByDaemonPinID[id] = pin
		}
		if id := strings.TrimSpace(pin.ContentID); id != "" {
			clientByContentID[id] = pin
		}
		if tk := strings.TrimSpace(pin.TrackKey); tk != "" {
			clientByTrackKey[tk] = pin
		}
	}

	for _, daemonPin := range daemonPins {
		if daemonPin == nil || daemonPin.GetItem() == nil {
			continue
		}
		if state := strings.ToLower(strings.TrimSpace(daemonPin.GetItem().GetState())); state != "" && state != "present" {
			continue
		}
		state, ok := availabilityStateForPinKind(daemonPin.GetPinKind())
		if !ok {
			continue
		}
		clientPin, matched := clientByDaemonPinID[strings.TrimSpace(daemonPin.GetPinId())]
		if !matched {
			clientPin, matched = clientByContentID[strings.TrimSpace(daemonPin.GetContentId())]
		}
		if !matched && strings.EqualFold(strings.TrimSpace(daemonPin.GetItem().GetOrigin()), "youtube_music") {
			item := daemonPin.GetItem()
			canonicalKey := library.CanonicalTrackKey("", item.GetArtist(), item.GetTitle())
			if existing, ok := clientByTrackKey[canonicalKey]; ok {
				clientPin = existing
				matched = true
			} else if canonicalKey != "" && strings.TrimSpace(item.GetTitle()) != "" {
				clientPin = library.OfflinePin{
					TrackKey:     canonicalKey,
					Title:        strings.TrimSpace(item.GetTitle()),
					Artist:       strings.TrimSpace(item.GetArtist()),
					Album:        strings.TrimSpace(item.GetAlbum()),
					PinKind:      strings.TrimSpace(daemonPin.GetPinKind()),
					ContentID:    strings.TrimSpace(daemonPin.GetContentId()),
					DaemonPinID:  strings.TrimSpace(daemonPin.GetPinId()),
					LibraryState: "present",
				}
				matched = true
			}
		}
		if !matched {
			// No client identity join: the row cannot be attributed truthfully.
			continue
		}
		entry := availabilityEntryFromPin(clientPin, state, availabilityReasonLibraryPin)
		entry.ContentID = strings.TrimSpace(daemonPin.GetContentId())
		entry.LibraryState = "present"
		entry.PinKind = strings.TrimSpace(daemonPin.GetPinKind())
		mergeAvailabilityEntry(out, entry)
	}

	entries := make([]localAvailabilityEntry, 0, len(out))
	for _, entry := range out {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].TrackKey != entries[j].TrackKey {
			return entries[i].TrackKey < entries[j].TrackKey
		}
		return entries[i].State > entries[j].State
	})
	return entries
}

func mergeAvailabilityEntry(out map[string]localAvailabilityEntry, entry localAvailabilityEntry) {
	key := strings.TrimSpace(entry.TrackKey)
	if key == "" {
		return
	}
	if previous, ok := out[key]; ok && previous.State == availabilityStateDownloaded {
		return
	}
	out[key] = entry
}

func availabilityEntryFromPin(pin library.OfflinePin, state, reason string) localAvailabilityEntry {
	trackKey := strings.TrimSpace(pin.TrackKey)
	if trackKey == "" {
		trackKey = library.CanonicalTrackKey(pin.RecordingMBID, pin.Artist, pin.Title)
	}
	entry := localAvailabilityEntry{
		State:         state,
		Reason:        reason,
		TrackKey:      trackKey,
		RecordingMBID: strings.TrimSpace(pin.RecordingMBID),
		Title:         strings.TrimSpace(pin.Title),
		Artist:        strings.TrimSpace(pin.Artist),
		PinKind:       strings.TrimSpace(pin.PinKind),
		PiecesRoot:    strings.ToLower(strings.TrimSpace(pin.PiecesRoot)),
		ContentID:     strings.TrimSpace(pin.ContentID),
		LibraryState:  strings.TrimSpace(pin.LibraryState),
	}
	if entry.PinKind == "" {
		entry.PinKind = library.PinKindDeliberate
	}
	return entry
}

// availabilityPinFilePresent verifies the durable file state. Rows created by UI
// M27 carry library_state; legacy client-side copies are stat-checked so a
// deleted file never produces a downloaded badge.
func availabilityPinFilePresent(pin library.OfflinePin) bool {
	switch strings.ToLower(strings.TrimSpace(pin.LibraryState)) {
	case "present":
		return true
	case "missing", "staging":
		return false
	}
	path := strings.TrimSpace(pin.LocalPath)
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func availabilityStateForPinKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", library.PinKindDeliberate:
		return availabilityStateDownloaded, true
	case library.PinKindAutoCache, library.PinKindPrefetch, "pool_seed":
		return availabilityStateCached, true
	default:
		return "", false
	}
}

func availabilityTransferCompleted(st *pbv1.TransferStatus) bool {
	switch st.GetState() {
	case pbv1.TransferState_TRANSFER_STATE_COMPLETED, pbv1.TransferState_TRANSFER_STATE_SEEDING:
		return true
	}
	total := st.GetTotalBytes()
	if total == 0 {
		return false
	}
	return st.GetBytesDownloaded() >= total || st.GetBufferReadyBytes() >= total
}

func availabilityRefMatches(ref availabilityPlaybackRef, st *pbv1.TransferStatus) bool {
	if st.GetFileIndex() >= 0 && ref.source.FileIndex >= 0 && int(st.GetFileIndex()) != ref.source.FileIndex {
		return false
	}
	return true
}

// handleLibraryAvailability returns the current per-track local availability
// projection. Daemon pins are advisory enrichment: an old/absent daemon degrades
// to the client store instead of failing the request.
func (r *Router) handleLibraryAvailability(ctx context.Context) []byte {
	if r.availability == nil {
		return EncodeError(errors.New("availability tracker is not initialized"))
	}
	var pins []library.OfflinePin
	if r.offlineStore != nil {
		listed, err := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
		if err != nil {
			return EncodeError(fmt.Errorf("library.availability: %w", err))
		}
		pins = listed
	}
	var daemonPins []*pbv1.LibraryPinInfo
	daemonPinsAvailable := false
	if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary() {
		if resp, err := r.daemonClient.ListLibraryPins(ctx, "", "", availabilityDaemonPinLimit); err == nil && resp != nil {
			daemonPins = resp.GetPins()
			daemonPinsAvailable = true
		}
	}
	entries := r.availability.Snapshot(daemonPins, pins)
	r.annotateAvailabilityProvenance(ctx, entries, pins)
	return EncodeOK(map[string]any{
		"entries":               entries,
		"daemon_pins_available": daemonPinsAvailable,
		"revision":              r.availability.Revision(),
		"generated_at_ms":       time.Now().UTC().UnixMilli(),
	})
}

func (r *Router) annotateAvailabilityProvenance(ctx context.Context, entries []localAvailabilityEntry, pins []library.OfflinePin) {
	if len(entries) == 0 {
		return
	}
	mirrorSet := r.mirrorContentSet(ctx)
	pinByTrack := make(map[string]library.OfflinePin, len(pins))
	pinByContent := make(map[string]library.OfflinePin, len(pins))
	for _, p := range pins {
		if p.Status != library.OfflineStatusPinned || !availabilityPinFilePresent(p) {
			continue
		}
		if tk := strings.TrimSpace(p.TrackKey); tk != "" {
			prev, exists := pinByTrack[tk]
			if !exists || (library.NormalizePinKind(prev.PinKind) != library.PinKindDeliberate && library.NormalizePinKind(p.PinKind) == library.PinKindDeliberate) {
				pinByTrack[tk] = p
			}
		}
		if cid := strings.ToLower(strings.TrimSpace(p.ContentID)); cid != "" {
			prev, exists := pinByContent[cid]
			if !exists || (library.NormalizePinKind(prev.PinKind) != library.PinKindDeliberate && library.NormalizePinKind(p.PinKind) == library.PinKindDeliberate) {
				pinByContent[cid] = p
			}
		}
	}
	for i := range entries {
		e := &entries[i]
		if e.Reason == availabilityReasonBufferFull || e.Reason == availabilityReasonTransferDone {
			continue
		}
		cid := strings.ToLower(strings.TrimSpace(e.ContentID))
		if cid != "" && mirrorSet[cid] {
			e.StorageProvenance = provenanceMirror
			continue
		}
		if cid != "" {
			if p, ok := pinByContent[cid]; ok {
				e.StorageProvenance = r.pinStorageProvenance(ctx, p, mirrorSet)
				continue
			}
		}
		if p, ok := pinByTrack[strings.TrimSpace(e.TrackKey)]; ok {
			e.StorageProvenance = r.pinStorageProvenance(ctx, p, mirrorSet)
			continue
		}
		if cid != "" {
			e.StorageProvenance = provenanceDaemonLibrary
		}
	}
}

// availabilityBufferRequest is the C++ -> Go whole-track-buffered report.
type availabilityBufferRequest struct {
	Track      metadata.TrackMeta       `json:"track"`
	Source     availabilityBufferSource `json:"source"`
	Reason     string                   `json:"reason"`
	BufferedMS int64                    `json:"buffered_ms"`
	DurationMS int64                    `json:"duration_ms"`
	TotalBytes uint64                   `json:"total_bytes"`
}

func (r *Router) handleAvailabilityBuffer(reqJSON []byte) []byte {
	if r.availability == nil {
		return EncodeError(errors.New("availability tracker is not initialized"))
	}
	var req availabilityBufferRequest
	if len(reqJSON) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.availability.buffer request."))
		}
	}
	reason := strings.ToLower(strings.TrimSpace(req.Reason))
	switch reason {
	case availabilityReasonBufferFull, availabilityReasonTransferDone:
	default:
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported local-availability reason."))
	}
	track := req.Track
	if strings.TrimSpace(track.RecordingMBID) == "" && strings.TrimSpace(track.Title) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("library.availability.buffer requires track title or recording_mbid."))
	}
	if reason == availabilityReasonBufferFull {
		if req.DurationMS <= 0 || req.BufferedMS < req.DurationMS-availabilityPartialSlackMS {
			return EncodeErrorCode("invalid_argument", errors.New("A partially buffered track is not locally available."))
		}
	}
	entry, _ := r.availability.NoteBuffered(track, req.Source, reason)
	return EncodeOK(map[string]any{"accepted": true, "entry": entry})
}

// availabilityStateForResolvedCandidate is used by the play path to remember the
// source identity a direct Tier 1-3 playback will use.
func availabilitySourceFromCandidate(c resolvers.StreamCandidate) availabilityBufferSource {
	source := availabilityBufferSource{
		PiecesRoot: c.PiecesRoot,
		InfoHash:   c.InfoHash,
		Tier:       c.Tier,
	}
	if c.FileIndex != nil {
		source.FileIndex = int(*c.FileIndex)
	}
	return source
}
