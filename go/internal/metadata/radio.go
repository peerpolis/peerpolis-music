package metadata

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	defaultRadioStartCount = 18
	defaultRadioBatchCount = 12
)

// RadioHistorySource abstracts local play history & liked songs for deduplication and offline fallback.
type RadioHistorySource interface {
	ListPlayHistory(ctx context.Context, limit int, deduplicate bool) ([]library.PlayHistoryEntry, error)
	ListLikedSongs(ctx context.Context, filterQuery string, limit, offset int) ([]library.LikedSong, error)
}

// RadioSeed identifies the seed track or artist for Auto-Radio queue generation.
type RadioSeed struct {
	SeedType   string     `json:"seed_type"` // "track" or "artist"
	Track      *TrackMeta `json:"track,omitempty"`
	ArtistMBID string     `json:"artist_mbid,omitempty"`
	ArtistName string     `json:"artist_name,omitempty"`
}

// RadioBatch is returned by radio.start and radio.nextBatch.
type RadioBatch struct {
	SessionID string      `json:"session_id"`
	SeedLabel string      `json:"seed_label"`
	Seed      RadioSeed   `json:"seed"`
	Tracks    []TrackMeta `json:"tracks"`
	HasMore   bool        `json:"has_more"`
	Degraded  bool        `json:"degraded,omitempty"`
	Warning   string      `json:"warning,omitempty"`
}

type radioSessionState struct {
	id        string
	seed      RadioSeed
	seedLabel string
	served    map[string]struct{}
}

// RadioGenerator creates continuous Auto-Radio queues from any TrackMeta or ArtistMeta
// combining ListenBrainz similar artists + popular recordings with local PeerPolis catalog matching,
// recent-play deduplication, and no back-to-back same-artist interleaving.
type RadioGenerator struct {
	mu            sync.Mutex
	lb            *ListenBrainzClient
	mb            *MusicBrainzClient
	localFallback LocalCatalogFallback
	history       RadioHistorySource
	annotator     AvailabilityAnnotator
	isOfflineFn   func() bool
	sessions      map[string]*radioSessionState
}

// RadioOptions configures a RadioGenerator.
type RadioOptions struct {
	ListenBrainz  *ListenBrainzClient
	MusicBrainz   *MusicBrainzClient
	LocalFallback LocalCatalogFallback
	History       RadioHistorySource
	Annotator     AvailabilityAnnotator
	IsOffline     func() bool
}

// NewRadioGenerator creates a pure-Go Auto-Radio queue generator.
func NewRadioGenerator(opts RadioOptions) *RadioGenerator {
	return &RadioGenerator{
		lb:            opts.ListenBrainz,
		mb:            opts.MusicBrainz,
		localFallback: opts.LocalFallback,
		history:       opts.History,
		annotator:     opts.Annotator,
		isOfflineFn:   opts.IsOffline,
		sessions:      make(map[string]*radioSessionState),
	}
}

// StartRadio generates the initial batch of tracks for a seed track or artist.
func (g *RadioGenerator) StartRadio(ctx context.Context, seed RadioSeed, count int) (RadioBatch, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if count <= 0 {
		count = defaultRadioStartCount
	}
	normSeed, label, err := normalizeRadioSeed(seed)
	if err != nil {
		return RadioBatch{}, err
	}

	sessionID := newRadioSessionID()
	served := make(map[string]struct{})
	if normSeed.Track != nil {
		for _, k := range radioTrackKeys(*normSeed.Track) {
			served[k] = struct{}{}
		}
	}

	batch, nextServed, genErr := g.generateBatch(ctx, normSeed, served, nil, count)
	if genErr != nil {
		return RadioBatch{}, genErr
	}

	g.mu.Lock()
	g.sessions[sessionID] = &radioSessionState{
		id:        sessionID,
		seed:      normSeed,
		seedLabel: label,
		served:    nextServed,
	}
	g.mu.Unlock()

	batch.SessionID = sessionID
	batch.SeedLabel = label
	batch.Seed = normSeed
	return batch, nil
}

// NextBatch refills an active radio session (or stateless seed) avoiding recently played & already-queued tracks.
func (g *RadioGenerator) NextBatch(ctx context.Context, sessionID string, seedOverride *RadioSeed, excludeKeys []string, count int) (RadioBatch, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if count <= 0 {
		count = defaultRadioBatchCount
	}

	var (
		seed      RadioSeed
		seedLabel string
		served    map[string]struct{}
	)

	sid := strings.TrimSpace(sessionID)
	if sid != "" {
		g.mu.Lock()
		if sess, ok := g.sessions[sid]; ok {
			seed = sess.seed
			seedLabel = sess.seedLabel
			served = make(map[string]struct{}, len(sess.served))
			for k := range sess.served {
				served[k] = struct{}{}
			}
		}
		g.mu.Unlock()
	}

	if seed.ArtistMBID == "" && seed.ArtistName == "" && seed.Track == nil {
		if seedOverride == nil {
			return RadioBatch{}, errors.New("radio.nextBatch requires a valid session_id or seed")
		}
		var err error
		seed, seedLabel, err = normalizeRadioSeed(*seedOverride)
		if err != nil {
			return RadioBatch{}, err
		}
		if sid == "" {
			sid = newRadioSessionID()
		}
		served = make(map[string]struct{})
	}

	batch, nextServed, err := g.generateBatch(ctx, seed, served, excludeKeys, count)
	if err != nil {
		return RadioBatch{}, err
	}

	g.mu.Lock()
	g.sessions[sid] = &radioSessionState{
		id:        sid,
		seed:      seed,
		seedLabel: seedLabel,
		served:    nextServed,
	}
	g.mu.Unlock()

	batch.SessionID = sid
	batch.SeedLabel = seedLabel
	batch.Seed = seed
	return batch, nil
}

func (g *RadioGenerator) isOffline() bool {
	if g.isOfflineFn != nil {
		return g.isOfflineFn()
	}
	return false
}

func (g *RadioGenerator) generateBatch(
	ctx context.Context,
	seed RadioSeed,
	alreadyServed map[string]struct{},
	extraExclude []string,
	count int,
) (RadioBatch, map[string]struct{}, error) {
	blocked := make(map[string]struct{}, len(alreadyServed)+len(extraExclude)+64)
	for k := range alreadyServed {
		blocked[k] = struct{}{}
	}
	for _, k := range extraExclude {
		if tk := strings.ToLower(strings.TrimSpace(k)); tk != "" {
			blocked[tk] = struct{}{}
		}
	}

	// Exclude recently played tracks from play_history so radio feels fresh.
	if g.history != nil {
		if recent, err := g.history.ListPlayHistory(ctx, 50, true); err == nil {
			for _, h := range recent {
				if h.TrackKey != "" {
					blocked[strings.ToLower(h.TrackKey)] = struct{}{}
				}
				if h.RecordingMBID != "" {
					blocked[strings.ToLower(h.RecordingMBID)] = struct{}{}
				}
				blocked[strings.ToLower(library.CanonicalTrackKey("", h.ArtistName, h.Title))] = struct{}{}
			}
		}
	}

	artistMBID := strings.TrimSpace(seed.ArtistMBID)
	artistName := strings.TrimSpace(seed.ArtistName)
	if seed.Track != nil {
		if artistMBID == "" {
			artistMBID = strings.TrimSpace(seed.Track.ArtistMBID)
		}
		if artistName == "" {
			artistName = strings.TrimSpace(seed.Track.ArtistName)
		}
	}

	offline := g.isOffline()
	degraded := offline
	var warnings []string

	// Resolve artist MBID via MusicBrainz when online if only artistName was supplied.
	if !offline && (artistMBID == "" || strings.HasPrefix(artistMBID, "local:")) && artistName != "" && g.mb != nil {
		if matches, err := g.mb.SearchArtists(ctx, artistName, 1); err == nil && len(matches) > 0 {
			artistMBID = matches[0].MBID
		}
	}

	type artistPool struct {
		artistName string
		tracks     []TrackMeta
	}
	pools := make([]artistPool, 0, 12)
	artistIndex := make(map[string]int)

	addCandidate := func(tr TrackMeta) {
		tr.Title = strings.TrimSpace(tr.Title)
		tr.ArtistName = strings.TrimSpace(tr.ArtistName)
		if tr.Title == "" {
			return
		}
		if tr.ArtistName == "" {
			tr.ArtistName = "Unknown Artist"
		}
		for _, k := range radioTrackKeys(tr) {
			if _, skip := blocked[k]; skip {
				return
			}
		}
		// Mark blocked immediately to prevent duplicate entries in the same pool.
		for _, k := range radioTrackKeys(tr) {
			blocked[k] = struct{}{}
		}
		normArtist := strings.ToLower(tr.ArtistName)
		idx, ok := artistIndex[normArtist]
		if !ok {
			idx = len(pools)
			artistIndex[normArtist] = idx
			pools = append(pools, artistPool{artistName: tr.ArtistName})
		}
		pools[idx].tracks = append(pools[idx].tracks, tr)
	}

	similarArtists := make([]ArtistSummary, 0)
	if !offline && g.lb != nil && artistMBID != "" && !strings.HasPrefix(artistMBID, "local:") {
		if sims, err := g.lb.GetSimilarArtists(ctx, artistMBID, 10); err == nil {
			similarArtists = sims
		} else {
			degraded = true
			warnings = append(warnings, fmt.Sprintf("ListenBrainz similar artists unavailable: %v", err))
		}

		// Pull top recordings from similar artists first for broad discovery.
		for i, sim := range similarArtists {
			if i >= 8 {
				break
			}
			if tracks, err := g.lb.GetArtistPopularTracks(ctx, sim.MBID, sim.Name, 5); err == nil {
				for _, tr := range tracks {
					addCandidate(tr)
				}
			}
		}

		// Add up to 3 top recordings from the seed artist as well.
		if seedTracks, err := g.lb.GetArtistPopularTracks(ctx, artistMBID, artistName, 3); err == nil {
			for _, tr := range seedTracks {
				addCandidate(tr)
			}
		}
	}

	// Merge local PeerPolis catalog matches for seed & similar artists.
	if g.localFallback != nil {
		queries := make([]string, 0, 5)
		if artistName != "" {
			queries = append(queries, artistName)
		}
		for i, sim := range similarArtists {
			if i >= 4 {
				break
			}
			if strings.TrimSpace(sim.Name) != "" {
				queries = append(queries, sim.Name)
			}
		}
		for _, q := range queries {
			if localRes, err := g.localFallback.SearchLocal(ctx, q, 6); err == nil {
				for _, tr := range localRes.Tracks {
					addCandidate(tr)
				}
			}
		}
	}

	// Offline / sparse fallback: supplement from local Liked Songs so Radio remains usable.
	if len(pools) == 0 && g.history != nil {
		if liked, err := g.history.ListLikedSongs(ctx, "", 50, 0); err == nil {
			for _, ls := range liked {
				addCandidate(TrackMeta{
					RecordingMBID:    ls.RecordingMBID,
					Title:            ls.Title,
					ArtistMBID:       ls.ArtistMBID,
					ArtistName:       ls.ArtistName,
					AlbumMBID:        ls.AlbumMBID,
					AlbumTitle:       ls.AlbumTitle,
					DurationMS:       ls.DurationMS,
					CoverPath:        ls.CoverPath,
					AvailabilityTier: ls.AvailabilityTier,
				})
			}
		}
	}

	// Round-robin interleave across artist pools so no two consecutive tracks share the same artist
	// whenever >= 2 distinct artists have remaining tracks.
	ordered := make([]TrackMeta, 0, count)
	lastArtist := ""
	for len(ordered) < count {
		pickedIdx := -1
		// First pass: pick the first pool with remaining tracks whose artist != lastArtist.
		for i := range pools {
			if len(pools[i].tracks) == 0 {
				continue
			}
			normA := strings.ToLower(pools[i].artistName)
			if normA != lastArtist {
				pickedIdx = i
				break
			}
		}
		// Second pass: if only one artist remains, pick it to fill batch cleanly.
		if pickedIdx < 0 {
			for i := range pools {
				if len(pools[i].tracks) > 0 {
					pickedIdx = i
					break
				}
			}
		}
		if pickedIdx < 0 {
			break
		}
		tr := pools[pickedIdx].tracks[0]
		pools[pickedIdx].tracks = pools[pickedIdx].tracks[1:]
		ordered = append(ordered, tr)
		lastArtist = strings.ToLower(pools[pickedIdx].artistName)

		// Rotate picked pool to the back for balanced round-robin fairness across artists.
		moved := pools[pickedIdx]
		pools = append(pools[:pickedIdx], pools[pickedIdx+1:]...)
		pools = append(pools, moved)
	}

	if g.annotator != nil && len(ordered) > 0 {
		g.annotator.AnnotateTracks(ctx, ordered)
	}

	// Track everything actually served in nextServed so subsequent NextBatch calls skip them.
	nextServed := make(map[string]struct{}, len(alreadyServed)+len(ordered)*2)
	for k := range alreadyServed {
		nextServed[k] = struct{}{}
	}
	for _, tr := range ordered {
		for _, k := range radioTrackKeys(tr) {
			nextServed[k] = struct{}{}
		}
	}

	remaining := 0
	for _, p := range pools {
		remaining += len(p.tracks)
	}

	batch := RadioBatch{
		Tracks:   ordered,
		HasMore:  remaining > 0 || len(ordered) >= count,
		Degraded: degraded,
		Warning:  strings.Join(warnings, "; "),
	}
	return batch, nextServed, nil
}

func normalizeRadioSeed(seed RadioSeed) (RadioSeed, string, error) {
	st := strings.ToLower(strings.TrimSpace(seed.SeedType))
	if st == "" {
		if seed.Track != nil && (strings.TrimSpace(seed.Track.Title) != "" || strings.TrimSpace(seed.Track.RecordingMBID) != "") {
			st = "track"
		} else {
			st = "artist"
		}
	}
	seed.SeedType = st
	seed.ArtistMBID = strings.TrimSpace(seed.ArtistMBID)
	seed.ArtistName = strings.TrimSpace(seed.ArtistName)

	if st == "track" && seed.Track != nil {
		if seed.ArtistMBID == "" {
			seed.ArtistMBID = strings.TrimSpace(seed.Track.ArtistMBID)
		}
		if seed.ArtistName == "" {
			seed.ArtistName = strings.TrimSpace(seed.Track.ArtistName)
		}
		title := strings.TrimSpace(seed.Track.Title)
		if title == "" && seed.ArtistName == "" && seed.ArtistMBID == "" {
			return seed, "", errors.New("radio track seed requires title or artist")
		}
		if title != "" {
			return seed, title + " Radio", nil
		}
		return seed, seed.ArtistName + " Radio", nil
	}

	if seed.ArtistMBID == "" && seed.ArtistName == "" {
		return seed, "", errors.New("radio seed requires artist_mbid, artist_name, or track")
	}
	label := seed.ArtistName
	if label == "" {
		label = seed.ArtistMBID
	}
	return seed, label + " Radio", nil
}

func radioTrackKeys(tr TrackMeta) []string {
	keys := make([]string, 0, 2)
	if mbid := strings.ToLower(strings.TrimSpace(tr.RecordingMBID)); mbid != "" {
		keys = append(keys, mbid)
	}
	canon := strings.ToLower(library.CanonicalTrackKey("", tr.ArtistName, tr.Title))
	if canon != "track:|" {
		keys = append(keys, canon)
	}
	return keys
}

func newRadioSessionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "radio-" + hex.EncodeToString(b[:])
}
