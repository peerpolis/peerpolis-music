package app

import (
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type playbackTransfer struct {
	TransferID string
	TrackKey   string
	At         time.Time
}

// recordPlaybackTransfer tracks the last few stream.openCandidate results so
// offline cancellation never closes a transfer the audio controller is using,
// and updates active local-mirror playback tracking + LRU touch.
func (r *Router) recordPlaybackTransfer(res resolvers.OpenCandidateResult, track metadata.TrackMeta) {
	if r == nil {
		return
	}
	r.recordActiveMirrorPlayback(res.Candidate)
	id := transferIDForOpenedCandidate(res.Candidate)
	if id == "" {
		return
	}
	key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	r.playbackMu.Lock()
	now := time.Now().UTC()
	kept := r.playbackTransfers[:0]
	for _, p := range r.playbackTransfers {
		if now.Sub(p.At) < 6*time.Hour {
			kept = append(kept, p)
		}
	}
	kept = append(kept, playbackTransfer{TransferID: id, TrackKey: key, At: now})
	if len(kept) > 4 {
		kept = kept[len(kept)-4:]
	}
	r.playbackTransfers = kept
	r.playbackMu.Unlock()
	// UI Milestone 29: remember the track/source identity of an opened transfer so
	// a later completed TransferStatus can produce a truthful cached-availability
	// entry (no business decision is made here).
	if r.availability != nil {
		r.availability.NoteOpenedSource(id, track, availabilitySourceFromCandidate(res.Candidate))
	}
}

func (r *Router) isPlaybackTransfer(id string) bool {
	if r == nil || strings.TrimSpace(id) == "" {
		return false
	}
	r.playbackMu.Lock()
	defer r.playbackMu.Unlock()
	for _, p := range r.playbackTransfers {
		if p.TransferID == id {
			return true
		}
	}
	return false
}

func (r *Router) recordActiveMirrorPlayback(cand resolvers.StreamCandidate) {
	if r == nil {
		return
	}
	streamURL := strings.TrimSpace(cand.StreamURL)
	if !strings.HasPrefix(strings.ToLower(streamURL), "file://") {
		r.setActiveMirrorPlayback("", "")
		return
	}
	parsed, err := url.Parse(streamURL)
	if err != nil || strings.TrimSpace(parsed.Path) == "" {
		r.setActiveMirrorPlayback("", "")
		return
	}
	localPath := filepath.Clean(filepath.FromSlash(parsed.Path))
	if r.mirrorStore == nil {
		r.setActiveMirrorPlayback("", "")
		return
	}
	ctx := r.ctxOrBackground()
	item, found, err := r.mirrorStore.GetItemByPath(ctx, localPath)
	if err != nil || !found || item == nil {
		r.setActiveMirrorPlayback("", "")
		return
	}
	_ = r.mirrorStore.TouchByPath(ctx, localPath)
	r.setActiveMirrorPlayback(item.ContentID, localPath)
}

func (r *Router) setActiveMirrorPlayback(contentID, localPath string) {
	if r == nil {
		return
	}
	r.playbackMu.Lock()
	r.activeMirrorContentID = strings.ToLower(strings.TrimSpace(contentID))
	r.activeMirrorPath = strings.TrimSpace(localPath)
	r.playbackMu.Unlock()
}

func (r *Router) activeMirrorContentIDs() map[string]bool {
	if r == nil {
		return nil
	}
	r.playbackMu.Lock()
	cid := r.activeMirrorContentID
	r.playbackMu.Unlock()
	if cid == "" {
		return nil
	}
	return map[string]bool{cid: true}
}
