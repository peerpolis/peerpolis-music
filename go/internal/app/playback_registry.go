package app

import (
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
// offline cancellation never closes a transfer the audio controller is using.
func (r *Router) recordPlaybackTransfer(res resolvers.OpenCandidateResult, track metadata.TrackMeta) {
	id := transferIDForOpenedCandidate(res.Candidate)
	if id == "" || r == nil {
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
