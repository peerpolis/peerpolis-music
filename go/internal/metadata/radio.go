package metadata

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	defaultRadioStartCount = 18
	defaultRadioBatchCount = 12
)

// RadioHistorySource abstracts local play history for deduplication. UI M94 no
// longer queues unrelated liked songs as a radio fallback.
type RadioHistorySource interface {
	ListPlayHistory(ctx context.Context, limit int, deduplicate bool) ([]library.PlayHistoryEntry, error)
	ListLikedSongs(ctx context.Context, filterQuery string, limit, offset int) ([]library.LikedSong, error)
}

// RadioHashtagSource is the subset of UI M80 HashtagStore used for tag-coherent
// offline fallback (implemented by *library.HashtagStore).
type RadioHashtagSource interface {
	HashtagsForEntities(ctx context.Context, entities []library.HashtagEntityQuery, limitTags int) ([]library.HashtagEntityTags, error)
	Page(ctx context.Context, rawTag string, kinds []string, limit, offset int) (library.HashtagPage, error)
}

// YouTubeAutomixTrack is a sanitized automix candidate returned by a
// YouTubeAutomixSource (Core M45).
type YouTubeAutomixTrack struct {
	VideoID    string
	Title      string
	Artist     string
	Album      string
	AlbumID    string
	DurationMS int64
	VideoType  string
	Official   bool
}

// YouTubeAutomixSource resolves the Core M45 RDAMVM automix queue for a seed
// track. Sources that cannot resolve a seed or target a daemon without the RPC
// return ErrYouTubeAutomixUnsupported so the provider is skipped silently.
type YouTubeAutomixSource interface {
	ResolveAutomix(ctx context.Context, seed TrackMeta, limit int) ([]YouTubeAutomixTrack, error)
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
	SessionID      string      `json:"session_id"`
	SeedLabel      string      `json:"seed_label"`
	Seed           RadioSeed   `json:"seed"`
	Tracks         []TrackMeta `json:"tracks"`
	HasMore        bool        `json:"has_more"`
	Mode           string      `json:"mode"`
	ProvidersUsed  []string    `json:"providers_used"`
	Degraded       bool        `json:"degraded,omitempty"`
	DegradedReason string      `json:"degraded_reason"`
	Warning        string      `json:"warning,omitempty"`
}

// RadioGenerator creates continuous statistical Auto-Radio queues from a track
// or artist seed with multi-provider fusion, a bounded 2-hop graph walk,
// deterministic scoring, session feedback and tag-coherent offline fallback.
type RadioGenerator struct {
	mu            sync.Mutex
	opMu          sync.Mutex
	lb            *ListenBrainzClient
	mb            *MusicBrainzClient
	localFallback LocalCatalogFallback
	history       RadioHistorySource
	annotator     AvailabilityAnnotator
	isOfflineFn   func() bool
	settingsFn    func() config.MetadataSettings
	enrichers     *EnricherSuite
	secrets       ScrobbleSecrets
	hashtags      RadioHashtagSource
	youtube       YouTubeAutomixSource

	sessions     map[string]*radioSessionState
	sessionOrder []string
}

// RadioOptions configures a RadioGenerator.
type RadioOptions struct {
	ListenBrainz   *ListenBrainzClient
	MusicBrainz    *MusicBrainzClient
	LocalFallback  LocalCatalogFallback
	History        RadioHistorySource
	Annotator      AvailabilityAnnotator
	IsOffline      func() bool
	Settings       func() config.MetadataSettings
	Enrichers      *EnricherSuite
	Secrets        ScrobbleSecrets
	Hashtags       RadioHashtagSource
	YouTubeAutomix YouTubeAutomixSource
}

// NewRadioGenerator creates a pure-Go statistical Auto-Radio queue generator.
func NewRadioGenerator(opts RadioOptions) *RadioGenerator {
	return &RadioGenerator{
		lb:            opts.ListenBrainz,
		mb:            opts.MusicBrainz,
		localFallback: opts.LocalFallback,
		history:       opts.History,
		annotator:     opts.Annotator,
		isOfflineFn:   opts.IsOffline,
		settingsFn:    opts.Settings,
		enrichers:     opts.Enrichers,
		secrets:       opts.Secrets,
		hashtags:      opts.Hashtags,
		youtube:       opts.YouTubeAutomix,
		sessions:      make(map[string]*radioSessionState),
	}
}

func (g *RadioGenerator) settings() config.MetadataSettings {
	if g.settingsFn != nil {
		return g.settingsFn()
	}
	return config.DefaultSettings().Metadata
}

func (g *RadioGenerator) isOffline() bool {
	if g.isOfflineFn != nil {
		return g.isOfflineFn()
	}
	return false
}

func (g *RadioGenerator) lookupSession(id string) (*radioSessionState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	sess, ok := g.sessions[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrRadioSessionNotFound, id)
	}
	return sess, nil
}

func (g *RadioGenerator) storeSession(sess *radioSessionState) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.sessions[sess.id]; !exists {
		g.sessionOrder = append(g.sessionOrder, sess.id)
	} else {
		// Move to most-recent position.
		out := g.sessionOrder[:0]
		for _, id := range g.sessionOrder {
			if id != sess.id {
				out = append(out, id)
			}
		}
		g.sessionOrder = append(out, sess.id)
	}
	g.sessions[sess.id] = sess
	for len(g.sessionOrder) > maxRadioSessions {
		oldest := g.sessionOrder[0]
		g.sessionOrder = g.sessionOrder[1:]
		delete(g.sessions, oldest)
	}
}

func (g *RadioGenerator) touchSession(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.sessions[id]; !ok {
		return
	}
	out := make([]string, 0, len(g.sessionOrder))
	for _, existing := range g.sessionOrder {
		if existing != id {
			out = append(out, existing)
		}
	}
	g.sessionOrder = append(out, id)
}

// StartRadio generates the initial statistical batch for a track or artist
// seed. The optional mode argument is focused|balanced|discovery.
func (g *RadioGenerator) StartRadio(ctx context.Context, seed RadioSeed, count int, modeOverride ...string) (RadioBatch, error) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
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
	mode := RadioModeBalanced
	if len(modeOverride) > 0 {
		mode, err = NormalizeRadioMode(modeOverride[0])
		if err != nil {
			return RadioBatch{}, err
		}
	}

	sessionID := newRadioSessionID()
	sess := newRadioSession(sessionID, normSeed, label, mode)
	// Exclude the seed track (and remaster/live base variants) from candidates.
	if normSeed.Track != nil {
		for _, k := range radioTrackKeys(*normSeed.Track) {
			sess.served[k] = struct{}{}
		}
	}
	seedArtist := sess.seedArtistName()
	seedMBID := sess.seedArtistMBID()
	if seedArtist != "" || seedMBID != "" {
		key := radioFrontierKey(seedMBID, 0, seedArtist)
		if key != "" {
			sess.addFrontierArtist(radioFrontierArtist{
				Key:       key,
				MBID:      seedMBID,
				Name:      seedArtist,
				BaseScore: 1.0,
				Hop:       0,
				Providers: map[string]struct{}{},
				Expanded:  true,
			})
		}
	}

	if err := g.runInitialProviders(ctx, sess, nil); err != nil {
		return RadioBatch{}, err
	}
	g.selectAndAnnotate(ctx, sess, count, nil, true)
	if err := ctx.Err(); err != nil {
		return RadioBatch{}, err
	}
	g.storeSession(sess)
	return g.batchForSession(ctx, sess, sess.lastSelected), nil
}

// NextBatch refills an active radio session (or creates one from a seed
// override). Optional modeOverride switches exploration width mid-session.
func (g *RadioGenerator) NextBatch(ctx context.Context, sessionID string, seedOverride *RadioSeed, excludeKeys []string, count int, modeOverride ...string) (RadioBatch, error) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if count <= 0 {
		count = defaultRadioBatchCount
	}
	sid := strings.TrimSpace(sessionID)
	var sess *radioSessionState
	if sid != "" {
		if existing, err := g.lookupSession(sid); err == nil {
			sess = existing
		}
	}
	if sess == nil {
		if seedOverride == nil {
			if sid != "" {
				return RadioBatch{}, fmt.Errorf("%w: %s", ErrRadioSessionNotFound, sid)
			}
			return RadioBatch{}, errors.New("radio.nextBatch requires a valid session_id or seed")
		}
		normSeed, label, err := normalizeRadioSeed(*seedOverride)
		if err != nil {
			return RadioBatch{}, err
		}
		mode := RadioModeBalanced
		if len(modeOverride) > 0 {
			mode, err = NormalizeRadioMode(modeOverride[0])
			if err != nil {
				return RadioBatch{}, err
			}
		}
		if sid == "" {
			sid = newRadioSessionID()
		}
		sess = newRadioSession(sid, normSeed, label, mode)
		if normSeed.Track != nil {
			for _, k := range radioTrackKeys(*normSeed.Track) {
				sess.served[k] = struct{}{}
			}
		}
		if seedArtist := sess.seedArtistName(); seedArtist != "" || sess.seedArtistMBID() != "" {
			key := radioFrontierKey(sess.seedArtistMBID(), 0, seedArtist)
			if key != "" {
				sess.addFrontierArtist(radioFrontierArtist{
					Key: key, MBID: sess.seedArtistMBID(), Name: seedArtist,
					BaseScore: 1.0, Hop: 0, Providers: map[string]struct{}{}, Expanded: true,
				})
			}
		}
		if err := g.runInitialProviders(ctx, sess, encodeExcludeKeys(excludeKeys)); err != nil {
			return RadioBatch{}, err
		}
		g.selectAndAnnotate(ctx, sess, count, encodeExcludeKeys(excludeKeys), true)
		g.storeSession(sess)
		return g.batchForSession(ctx, sess, sess.lastSelected), nil
	}

	if len(modeOverride) > 0 && strings.TrimSpace(modeOverride[0]) != "" {
		normMode, err := NormalizeRadioMode(modeOverride[0])
		if err != nil {
			return RadioBatch{}, err
		}
		sess.mode = normMode
	}
	extraBlocked := encodeExcludeKeys(excludeKeys)
	if g.usableCandidateCount(sess, extraBlocked) < count {
		g.expandFrontier(ctx, sess)
	}
	g.selectAndAnnotate(ctx, sess, count, extraBlocked, false)
	g.touchSession(sess.id)
	return g.batchForSession(ctx, sess, sess.lastSelected), nil
}

func encodeExcludeKeys(keys []string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if tk := strings.ToLower(strings.TrimSpace(k)); tk != "" {
			out[tk] = struct{}{}
		}
	}
	return out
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
	if st != "track" {
		st = "artist"
		seed.SeedType = st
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

type radioHardHistory struct {
	hard    map[string]struct{}
	relaxed map[string]struct{}
}

func (g *RadioGenerator) loadRadioHistory(ctx context.Context) radioHardHistory {
	out := radioHardHistory{hard: map[string]struct{}{}, relaxed: map[string]struct{}{}}
	if g.history == nil {
		return out
	}
	recent, err := g.history.ListPlayHistory(ctx, 30, true)
	if err != nil {
		return out
	}
	now := time.Now()
	for _, h := range recent {
		target := out.hard
		if h.PlayedAtUnix > 0 {
			played := time.Unix(h.PlayedAtUnix, 0)
			if now.Sub(played) > 24*time.Hour {
				target = out.relaxed
			}
		}
		tr := TrackMeta{
			RecordingMBID: h.RecordingMBID,
			Title:         h.Title,
			ArtistName:    h.ArtistName,
		}
		if h.TrackKey != "" {
			target[strings.ToLower(strings.TrimSpace(h.TrackKey))] = struct{}{}
		}
		for _, k := range radioTrackKeys(tr) {
			target[k] = struct{}{}
		}
		if h.RecordingMBID != "" {
			target[strings.ToLower(h.RecordingMBID)] = struct{}{}
		}
		canon := strings.ToLower(library.CanonicalTrackKey("", h.ArtistName, h.Title))
		if canon != "" && canon != "track:|" {
			target[canon] = struct{}{}
		}
	}
	// A track played within 24 h is hard-blocked even if an older relaxed row
	// also exists.
	for k := range out.hard {
		delete(out.relaxed, k)
	}
	return out
}

type radioCandidateInput struct {
	Track  TrackMeta
	Score  float64
	Hop    int
	Direct bool
}

type radioProviderResult struct {
	provider   string
	attempted  bool
	skipped    bool
	candidates []radioCandidateInput
	frontier   []radioFrontierArtist
	warnings   []string
}

func (g *RadioGenerator) foldProviderResults(sess *radioSessionState, results []radioProviderResult, history radioHardHistory, extraBlocked map[string]struct{}) int {
	addedOnline := 0
	apply := func(tr TrackMeta, provider string, score float64, hop int, direct bool) bool {
		tr.Title = strings.TrimSpace(tr.Title)
		tr.ArtistName = strings.TrimSpace(tr.ArtistName)
		if tr.Title == "" {
			return false
		}
		tr.AvailabilityTier = strings.TrimSpace(tr.AvailabilityTier)
		if tr.AvailabilityTier == "" {
			tr.AvailabilityTier = AvailabilityUnknown
		}
		keys := radioTrackKeys(tr)
		for _, k := range keys {
			if _, hard := history.hard[k]; hard {
				return false
			}
		}
		for _, k := range keys {
			if _, blocked := extraBlocked[k]; blocked {
				return false
			}
		}
		relaxedOnly := false
		for _, k := range keys {
			if _, rel := history.relaxed[k]; rel {
				relaxedOnly = true
				break
			}
		}
		if sess.addCandidate(tr, provider, score, hop, direct, relaxedOnly) {
			if provider != "" {
				sess.markProviderUsed(provider)
			}
			return true
		}
		return false
	}
	seedTrack := sess.seed.Track
	for _, res := range results {
		for _, w := range res.warnings {
			sess.addWarning(w)
		}
		for _, c := range res.candidates {
			// Never return the seed track itself even if a provider echoes it.
			if seedTrack != nil && radioSameTrack(c.Track, *seedTrack) {
				continue
			}
			if apply(c.Track, res.provider, c.Score, c.Hop, c.Direct) {
				addedOnline++
			}
		}
		for _, f := range res.frontier {
			sess.addFrontierArtist(f)
		}
	}
	sess.seedVideoResolved = true
	return addedOnline
}

func radioSameTrack(a, b TrackMeta) bool {
	if a.RecordingMBID != "" && b.RecordingMBID != "" && strings.EqualFold(a.RecordingMBID, b.RecordingMBID) {
		return true
	}
	if a.YouTubeVideoID != "" && b.YouTubeVideoID != "" && a.YouTubeVideoID == b.YouTubeVideoID {
		return true
	}
	return radioMergeKey(a) != "" && radioMergeKey(a) == radioMergeKey(b)
}

func radioFrontierKey(mbid string, deezerID int64, name string) string {
	if id := strings.ToLower(strings.TrimSpace(mbid)); id != "" && !strings.HasPrefix(id, "deezer:") {
		return id
	}
	if deezerID != 0 {
		return fmt.Sprintf("deezer:%d", deezerID)
	}
	if id := strings.ToLower(strings.TrimSpace(mbid)); strings.HasPrefix(id, "deezer:") {
		return id
	}
	if n := foldRadioName(name); n != "" {
		return "name:" + n
	}
	return ""
}

func radioFrontierFromScored(provider string, s ScoredSimilarArtist, hop int) radioFrontierArtist {
	deezerID := s.DeezerID
	if deezerID == 0 && strings.HasPrefix(s.MBID, "deezer:") {
		if parsed, err := strconv.ParseInt(strings.TrimPrefix(s.MBID, "deezer:"), 10, 64); err == nil {
			deezerID = parsed
		}
	}
	mbid := strings.TrimSpace(s.MBID)
	if strings.HasPrefix(mbid, "deezer:") {
		mbid = ""
	}
	return radioFrontierArtist{
		Key:       radioFrontierKey(mbid, deezerID, s.Name),
		MBID:      mbid,
		DeezerID:  deezerID,
		Name:      strings.TrimSpace(s.Name),
		BaseScore: clamp01(s.Score),
		Hop:       hop,
		Providers: map[string]struct{}{provider: {}},
	}
}

func (g *RadioGenerator) runInitialProviders(ctx context.Context, sess *radioSessionState, extraBlocked map[string]struct{}) error {
	history := g.loadRadioHistory(ctx)
	if extraBlocked == nil {
		extraBlocked = map[string]struct{}{}
	}
	offline := g.isOffline()
	settings := g.settings()
	seed := sess.seed
	var results []radioProviderResult
	onlineAttempted := false
	unsupportedSkipped := false
	onlineProduced := 0

	if !offline {
		startCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		type providerJob struct {
			run func(context.Context) radioProviderResult
		}
		jobs := make([]providerJob, 0, 4)
		if g.lb != nil && settings.ListenBrainzEnabled {
			jobs = append(jobs, providerJob{run: func(c context.Context) radioProviderResult {
				return g.collectListenBrainz(c, seed, sess.mode)
			}})
		}
		if g.enrichers != nil && settings.DeezerEnabled {
			jobs = append(jobs, providerJob{run: func(c context.Context) radioProviderResult {
				return g.collectDeezer(c, seed, sess.mode)
			}})
		}
		if g.enrichers != nil && settings.LastFMEnabled && strings.TrimSpace(settings.LastFMAPIKey) != "" {
			jobs = append(jobs, providerJob{run: func(c context.Context) radioProviderResult {
				return g.collectLastFM(c, seed, settings.LastFMAPIKey)
			}})
		}
		if g.youtube != nil && seed.SeedType == "track" && seed.Track != nil {
			jobs = append(jobs, providerJob{run: func(c context.Context) radioProviderResult {
				return g.collectYouTubeAutomix(c, *seed.Track)
			}})
		}
		resCh := make(chan radioProviderResult, len(jobs))
		var wg sync.WaitGroup
		for _, job := range jobs {
			wg.Add(1)
			go func(run func(context.Context) radioProviderResult) {
				defer wg.Done()
				pctx, pcancel := context.WithTimeout(startCtx, 3500*time.Millisecond)
				defer pcancel()
				resCh <- run(pctx)
			}(job.run)
		}
		wg.Wait()
		close(resCh)
		for res := range resCh {
			if res.attempted {
				onlineAttempted = true
			}
			if res.skipped {
				unsupportedSkipped = true
			}
			results = append(results, res)
		}
	}

	onlineProduced = g.foldProviderResults(sess, results, history, extraBlocked)
	// Verified local catalog matches (exact/feature-aware artist match only).
	g.collectLocalCandidates(ctx, sess, seed, history, extraBlocked)

	// Offline or completely failed online providers: coherent fallback tiers.
	totalCandidates := sess.candidateCount()
	if unsupportedSkipped && !onlineAttempted && totalCandidates == 0 {
		// An older daemon does not expose the Core M45 automix RPC: skip the
		// provider silently without degrading.
		return ctx.Err()
	}
	fallbackNeeded := offline || (onlineAttempted && onlineProduced == 0 && totalCandidates == 0) || (!onlineAttempted && totalCandidates == 0)
	if totalCandidates == 0 || (offline && totalCandidates == 0) {
		fallbackNeeded = true
	}
	if offline {
		sess.degraded = true
		if totalCandidates > 0 {
			sess.degradedReason = RadioDegradedOfflineLocalCatalog
			sess.addWarning("Offline: using verified local catalog matches.")
		}
	}
	if fallbackNeeded && (!offline || totalCandidates == 0) {
		if !offline {
			// Try tag fallback for online provider failure/disabled state too.
			labels, added := g.addHashtagFallback(ctx, sess, seed, history, extraBlocked)
			if added > 0 {
				sess.degraded = true
				sess.degradedReason = RadioDegradedProvidersTag
				if len(labels) > 0 {
					sess.addWarning(fmt.Sprintf("Using local genre tags (%s) because online radio providers are unavailable.", strings.Join(labels, ", ")))
				} else {
					sess.addWarning("Using local genre tags because online radio providers are unavailable.")
				}
			} else if totalCandidates == 0 {
				sess.degraded = true
				sess.degradedReason = RadioDegradedNoSimilarTracks
				sess.addWarning(fmt.Sprintf("No similar tracks found for %s. Try enabling ListenBrainz, Deezer, or Last.fm, or add genre tags to your library.", seedDisplayLabel(seed)))
			}
		} else {
			labels, added := g.addHashtagFallback(ctx, sess, seed, history, extraBlocked)
			if added > 0 {
				sess.degraded = true
				sess.degradedReason = RadioDegradedOfflineTag
				if len(labels) > 0 {
					sess.addWarning(fmt.Sprintf("Using local genre tags (%s) because online radio providers are unavailable.", strings.Join(labels, ", ")))
				} else {
					sess.addWarning("Using local genre tags because online radio providers are unavailable.")
				}
			} else {
				sess.degraded = true
				sess.degradedReason = RadioDegradedNoSimilarTracks
				sess.addWarning(fmt.Sprintf("No similar tracks found for %s. Try enabling online metadata providers or adding genre tags to your library.", seedDisplayLabel(seed)))
			}
		}
	}
	if onlineAttempted && onlineProduced == 0 && totalCandidates == 0 && !offline && sess.degradedReason == "" {
		sess.degraded = true
		sess.degradedReason = RadioDegradedNoSimilarTracks
	}
	return ctx.Err()
}

func seedDisplayLabel(seed RadioSeed) string {
	if seed.SeedType == "track" && seed.Track != nil {
		if t := strings.TrimSpace(seed.Track.Title); t != "" {
			return t
		}
	}
	if name := strings.TrimSpace(seed.ArtistName); name != "" {
		return name
	}
	if mbid := strings.TrimSpace(seed.ArtistMBID); mbid != "" {
		return mbid
	}
	return "this seed"
}

func (s *radioSessionState) candidateCount() int {
	return len(s.candidates)
}

func (g *RadioGenerator) usableCandidateCount(sess *radioSessionState, extraBlocked map[string]struct{}) int {
	strict := 0
	total := 0
	for _, c := range sess.candidates {
		if !sess.candidateUsable(c, extraBlocked) {
			continue
		}
		total++
		if !c.RelaxedOnly {
			strict++
		}
	}
	if strict >= 4 {
		return strict
	}
	return total
}

func (g *RadioGenerator) collectListenBrainz(ctx context.Context, seed RadioSeed, mode string) radioProviderResult {
	res := radioProviderResult{provider: "listenbrainz", attempted: true}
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
	if artistMBID != "" && !strings.HasPrefix(artistMBID, "local:") {
		// Seed artist top tracks (hop 0).
		if tracks, err := g.lb.GetArtistPopularTracks(ctx, artistMBID, artistName, 6); err == nil {
			for i, tr := range tracks {
				res.candidates = append(res.candidates, radioCandidateInput{
					Track: tr, Score: 0.80 - float64(i)*0.02, Hop: 0,
				})
			}
		} else if ctx.Err() == nil {
			res.warnings = append(res.warnings, "ListenBrainz artist tracks unavailable.")
		}
		if seed.SeedType == "track" && seed.Track != nil && strings.TrimSpace(seed.Track.RecordingMBID) != "" &&
			!strings.HasPrefix(seed.Track.RecordingMBID, "local:") {
			if sims, err := g.lb.GetSimilarRecordingsScored(ctx, seed.Track.RecordingMBID, 12); err == nil {
				for i, s := range sims {
					score := s.Score
					if score <= 0 {
						score = 0.85 - float64(i)*0.02
					}
					res.candidates = append(res.candidates, radioCandidateInput{
						Track: s.Track, Score: score, Hop: 0, Direct: true,
					})
				}
			}
		}
		if sims, err := g.lb.GetSimilarArtistsScored(ctx, artistMBID, 10); err == nil {
			for i, s := range sims {
				frontier := radioFrontierFromScored("listenbrainz", s, 1)
				if i < 4 {
					if tracks, terr := g.lb.GetArtistPopularTracks(ctx, s.MBID, s.Name, 5); terr == nil {
						frontier.Expanded = true
						for j, tr := range tracks {
							score := 0.72*clamp01(s.Score) - float64(j)*0.015
							if score < 0.3 {
								score = 0.3
							}
							res.candidates = append(res.candidates, radioCandidateInput{
								Track: tr, Score: score, Hop: 1,
							})
						}
					}
				}
				res.frontier = append(res.frontier, frontier)
			}
		} else if ctx.Err() == nil {
			res.warnings = append(res.warnings, "ListenBrainz similarity unavailable.")
		}
	}
	if g.secrets != nil && artistMBID != "" && !strings.HasPrefix(artistMBID, "local:") {
		if token, err := g.secrets.ListenBrainz(ctx); err == nil && strings.TrimSpace(token) != "" {
			if tracks, lerr := g.lb.GetLBRadioTracks(ctx, token, artistMBID, lbModeForRadioMode(mode), 12); lerr == nil {
				for i, tr := range tracks {
					res.candidates = append(res.candidates, radioCandidateInput{
						Track: tr, Score: 0.78 - float64(i)*0.012, Hop: 0,
					})
				}
			}
		}
	}
	return res
}

func lbModeForRadioMode(mode string) string {
	switch mode {
	case RadioModeFocused:
		return "easy"
	case RadioModeDiscovery:
		return "hard"
	default:
		return "medium"
	}
}

func (g *RadioGenerator) collectDeezer(ctx context.Context, seed RadioSeed, _ string) radioProviderResult {
	res := radioProviderResult{provider: "deezer", attempted: true}
	artistName := strings.TrimSpace(seed.ArtistName)
	hint := ""
	if seed.Track != nil {
		if artistName == "" {
			artistName = strings.TrimSpace(seed.Track.ArtistName)
		}
		hint = firstNonEmpty(seed.Track.AlbumTitle, seed.Track.Title)
	}
	if artistName == "" {
		return res
	}
	artistID, err := g.enrichers.GetDeezerArtistID(ctx, artistName, hint)
	if err != nil {
		if ctx.Err() == nil {
			res.warnings = append(res.warnings, "Deezer artist lookup unavailable.")
		}
		return res
	}
	if artistID == 0 {
		return res
	}
	if radioTracks, rerr := g.enrichers.GetDeezerArtistRadio(ctx, artistID, 12); rerr == nil {
		for _, t := range radioTracks {
			res.candidates = append(res.candidates, radioCandidateInput{
				Track: t.Track, Score: t.Score, Hop: 0,
			})
		}
	}
	if top, terr := g.enrichers.GetDeezerArtistTopTracks(ctx, artistID, 6); terr == nil {
		for _, t := range top {
			res.candidates = append(res.candidates, radioCandidateInput{
				Track: t.Track, Score: t.Score, Hop: 0,
			})
		}
	}
	if related, qerr := g.enrichers.GetDeezerRelatedArtists(ctx, artistID, 8); qerr == nil {
		for i, s := range related {
			frontier := radioFrontierFromScored("deezer", s, 1)
			if i < 1 {
				if tracks, ter := g.enrichers.GetDeezerArtistTopTracks(ctx, s.DeezerID, 5); ter == nil {
					frontier.Expanded = true
					for _, t := range tracks {
						res.candidates = append(res.candidates, radioCandidateInput{
							Track: t.Track, Score: 0.62 * clamp01(s.Score), Hop: 1,
						})
					}
				}
			}
			res.frontier = append(res.frontier, frontier)
		}
	}
	return res
}

func (g *RadioGenerator) collectLastFM(ctx context.Context, seed RadioSeed, apiKey string) radioProviderResult {
	res := radioProviderResult{provider: "lastfm", attempted: true}
	artistName := strings.TrimSpace(seed.ArtistName)
	artistMBID := strings.TrimSpace(seed.ArtistMBID)
	if seed.Track != nil {
		if artistName == "" {
			artistName = strings.TrimSpace(seed.Track.ArtistName)
		}
		if artistMBID == "" {
			artistMBID = strings.TrimSpace(seed.Track.ArtistMBID)
		}
		if strings.TrimSpace(seed.Track.Title) != "" {
			if sims, err := g.enrichers.GetLastFMSimilarTracks(ctx, apiKey, artistName, seed.Track.Title, seed.Track.RecordingMBID, 12); err == nil {
				for _, t := range sims {
					res.candidates = append(res.candidates, radioCandidateInput{
						Track: t.Track, Score: t.Score, Hop: 0, Direct: true,
					})
				}
			}
		}
	}
	if artistName != "" || artistMBID != "" {
		if top, err := g.enrichers.GetLastFMArtistTopTracks(ctx, apiKey, artistName, artistMBID, 6); err == nil {
			for _, t := range top {
				res.candidates = append(res.candidates, radioCandidateInput{
					Track: t.Track, Score: t.Score, Hop: 0,
				})
			}
		}
		if sims, err := g.enrichers.GetLastFMSimilarArtists(ctx, apiKey, artistName, artistMBID, 8); err == nil {
			for i, s := range sims {
				frontier := radioFrontierFromScored("lastfm", s, 1)
				if i < 2 {
					if tracks, ter := g.enrichers.GetLastFMArtistTopTracks(ctx, apiKey, s.Name, s.MBID, 4); ter == nil {
						frontier.Expanded = true
						for _, t := range tracks {
							res.candidates = append(res.candidates, radioCandidateInput{
								Track: t.Track, Score: 0.62 * clamp01(s.Score), Hop: 1,
							})
						}
					}
				}
				res.frontier = append(res.frontier, frontier)
			}
		}
	}
	return res
}

func (g *RadioGenerator) collectYouTubeAutomix(ctx context.Context, seed TrackMeta) radioProviderResult {
	res := radioProviderResult{provider: "youtube_automix", attempted: false}
	if g.youtube == nil {
		return res
	}
	tracks, err := g.youtube.ResolveAutomix(ctx, seed, 12)
	if err != nil {
		if errors.Is(err, ErrYouTubeAutomixUnsupported) {
			// Older daemon / disabled YouTube: silently skip without degradation.
			res.skipped = true
			return res
		}
		if ctx.Err() == nil {
			res.attempted = true
			res.warnings = append(res.warnings, "YouTube Music automix unavailable.")
		}
		return res
	}
	res.attempted = true
	for i, t := range tracks {
		title := strings.TrimSpace(t.Title)
		if title == "" || strings.TrimSpace(t.VideoID) == "" {
			continue
		}
		tr := TrackMeta{
			Title:            title,
			ArtistName:       strings.TrimSpace(t.Artist),
			AlbumTitle:       strings.TrimSpace(t.Album),
			DurationMS:       t.DurationMS,
			AvailabilityTier: AvailabilityUnknown,
			YouTubeVideoID:   strings.TrimSpace(t.VideoID),
		}
		if strings.TrimSpace(t.AlbumID) != "" {
			tr.AlbumMBID = strings.TrimSpace(t.AlbumID)
		}
		res.candidates = append(res.candidates, radioCandidateInput{
			Track:  tr,
			Score:  0.86 - float64(i)*0.02,
			Hop:    0,
			Direct: true,
		})
	}
	return res
}

func (g *RadioGenerator) collectLocalCandidates(ctx context.Context, sess *radioSessionState, seed RadioSeed, history radioHardHistory, extraBlocked map[string]struct{}) int {
	if g.localFallback == nil {
		return 0
	}
	type querySpec struct {
		query  string
		artist string
		hop    int
		score  float64
	}
	queries := make([]querySpec, 0, 6)
	seedArtist := strings.TrimSpace(sess.seedArtistName())
	if seedArtist != "" {
		queries = append(queries, querySpec{query: seedArtist, artist: seedArtist, hop: 0, score: 0.74})
	}
	// Top hop-1 frontier names (bounded 4).
	var frontierNames []string
	for _, f := range sess.frontier {
		if f.Hop != 1 || strings.TrimSpace(f.Name) == "" {
			continue
		}
		frontierNames = append(frontierNames, f.Name)
	}
	sort.Strings(frontierNames)
	for _, name := range frontierNames {
		if len(queries) >= 5 {
			break
		}
		if foldRadioName(name) == foldRadioName(seedArtist) {
			continue
		}
		queries = append(queries, querySpec{query: name, artist: name, hop: 1, score: 0.68})
	}
	added := 0
	apply := func(tr TrackMeta, provider string, score float64, hop int, direct bool) {
		tr.Title = strings.TrimSpace(tr.Title)
		if tr.Title == "" {
			return
		}
		keys := radioTrackKeys(tr)
		for _, k := range keys {
			if _, hard := history.hard[k]; hard {
				return
			}
		}
		for _, k := range keys {
			if _, blocked := extraBlocked[k]; blocked {
				return
			}
		}
		relaxedOnly := false
		for _, k := range keys {
			if _, rel := history.relaxed[k]; rel {
				relaxedOnly = true
				break
			}
		}
		if sess.addCandidate(tr, provider, score, hop, direct, relaxedOnly) {
			sess.markProviderUsed(provider)
			added++
		}
	}
	seedTrack := seed.Track
	for _, spec := range queries {
		localRes, err := g.localFallback.SearchLocal(ctx, spec.query, 6)
		if err != nil {
			continue
		}
		for i, tr := range localRes.Tracks {
			if !radioArtistMatches(tr.ArtistName, spec.artist) {
				continue
			}
			if seedTrack != nil && radioSameTrack(tr, *seedTrack) {
				continue
			}
			score := spec.score - float64(i)*0.01
			if score < 0.3 {
				score = 0.3
			}
			apply(tr, "local", score, spec.hop, false)
		}
	}
	return added
}

func (g *RadioGenerator) addHashtagFallback(ctx context.Context, sess *radioSessionState, seed RadioSeed, history radioHardHistory, extraBlocked map[string]struct{}) ([]string, int) {
	if g.hashtags == nil {
		return nil, 0
	}
	queries := make([]library.HashtagEntityQuery, 0, 2)
	artistID := strings.TrimSpace(sess.seedArtistMBID())
	artistName := strings.TrimSpace(sess.seedArtistName())
	if artistID != "" {
		queries = append(queries, library.HashtagEntityQuery{
			Kind: library.HashtagKindArtist, ID: artistID, ArtistMBID: artistID, ArtistName: artistName,
		})
	}
	if seed.Track != nil {
		trackKey := library.CanonicalTrackKey(seed.Track.RecordingMBID, seed.Track.ArtistName, seed.Track.Title)
		if trackKey != "" && trackKey != "track:|" {
			queries = append(queries, library.HashtagEntityQuery{
				Kind:       library.HashtagKindTrack,
				ID:         trackKey,
				ArtistMBID: seed.Track.ArtistMBID,
				AlbumMBID:  seed.Track.AlbumMBID,
				Title:      seed.Track.Title,
				ArtistName: seed.Track.ArtistName,
				AlbumTitle: seed.Track.AlbumTitle,
				DurationMS: seed.Track.DurationMS,
				CoverPath:  seed.Track.CoverPath,
			})
		}
	}
	if len(queries) == 0 {
		return nil, 0
	}
	tagEntities, err := g.hashtags.HashtagsForEntities(ctx, queries, 3)
	if err != nil {
		return nil, 0
	}
	refs := make([]library.HashtagRef, 0, 3)
	seenKey := map[string]struct{}{}
	for _, et := range tagEntities {
		for _, ref := range et.Hashtags {
			if ref.Key == "" {
				continue
			}
			if _, dup := seenKey[ref.Key]; dup {
				continue
			}
			seenKey[ref.Key] = struct{}{}
			refs = append(refs, ref)
			if len(refs) >= 3 {
				break
			}
		}
		if len(refs) >= 3 {
			break
		}
	}
	if len(refs) == 0 {
		return nil, 0
	}
	type tagTrackAgg struct {
		track   library.HashtagTrack
		overlap int
	}
	agg := map[string]*tagTrackAgg{}
	usedLabels := make([]string, 0, len(refs))
	for _, ref := range refs {
		page, perr := g.hashtags.Page(ctx, ref.Key, []string{library.HashtagKindTrack}, 40, 0)
		if perr != nil {
			continue
		}
		used := false
		for _, ht := range page.Tracks {
			key := strings.TrimSpace(ht.TrackKey)
			if key == "" {
				key = library.CanonicalTrackKey(ht.RecordingMBID, ht.ArtistName, ht.Title)
			}
			if key == "" || key == "track:|" {
				key = strings.ToLower(strings.TrimSpace(ht.ArtistName)) + "|" + strings.ToLower(strings.TrimSpace(ht.Title))
			}
			entry, ok := agg[key]
			if !ok {
				entry = &tagTrackAgg{track: ht}
				agg[key] = entry
			}
			entry.overlap++
			used = true
		}
		if used {
			label := strings.TrimSpace(ref.Label)
			if label == "" {
				label = ref.Key
			}
			if label != "" && len(usedLabels) < 3 {
				usedLabels = append(usedLabels, sanitizeHashtagLabel(label))
			}
		}
	}
	list := make([]*tagTrackAgg, 0, len(agg))
	for _, entry := range agg {
		list = append(list, entry)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].overlap != list[j].overlap {
			return list[i].overlap > list[j].overlap
		}
		if list[i].track.ArtistName != list[j].track.ArtistName {
			return list[i].track.ArtistName < list[j].track.ArtistName
		}
		return list[i].track.Title < list[j].track.Title
	})
	added := 0
	for _, entry := range list {
		tr := TrackMeta{
			RecordingMBID:    htField(entry.track.RecordingMBID),
			Title:            htField(entry.track.Title),
			ArtistMBID:       htField(entry.track.ArtistMBID),
			ArtistName:       htField(entry.track.ArtistName),
			AlbumMBID:        htField(entry.track.AlbumMBID),
			AlbumTitle:       htField(entry.track.AlbumTitle),
			DurationMS:       entry.track.DurationMS,
			CoverPath:        htField(entry.track.CoverPath),
			AvailabilityTier: firstNonEmpty(strings.TrimSpace(entry.track.AvailabilityTier), AvailabilityUnknown),
		}
		if tr.Title == "" {
			continue
		}
		keys := radioTrackKeys(tr)
		blocked := false
		for _, k := range keys {
			if _, hard := history.hard[k]; hard {
				blocked = true
				break
			}
			if _, ex := extraBlocked[k]; ex {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		score := 0.28 + float64(entry.overlap)*0.10
		if sess.addCandidate(tr, "local", score, 0, false, false) {
			sess.markProviderUsed("local")
			added++
		}
	}
	return usedLabels, added
}

func htField(v string) string { return strings.TrimSpace(v) }

func sanitizeHashtagLabel(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.TrimSpace(raw))
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > 48 {
		cleaned = strings.TrimSpace(string(runes[:48]))
	}
	return cleaned
}

// expandFrontier performs a bounded 2-hop graph expansion for a refill: at most
// 3 unexpanded artists, ≤6 provider operations (one HTTP call each), 4 s total.
func (g *RadioGenerator) expandFrontier(ctx context.Context, sess *radioSessionState) {
	offline := g.isOffline()
	if offline {
		return
	}
	settings := g.settings()
	mode := sess.mode
	if mode == "" {
		mode = RadioModeBalanced
	}
	type candidateArtist struct {
		art   *radioFrontierArtist
		order float64
	}
	unexpanded := make([]candidateArtist, 0, len(sess.frontier))
	for _, a := range sess.frontier {
		if a == nil || a.Expanded {
			continue
		}
		if a.Hop > 2 {
			continue
		}
		weight := sess.artistWeights[foldRadioName(a.Name)]
		if weight <= 0 {
			weight = 1.0
		}
		oh := a.Hop
		if oh < 0 {
			oh = 0
		}
		unexpanded = append(unexpanded, candidateArtist{art: a, order: a.BaseScore * radioHopDecay(oh, mode) * weight})
	}
	if len(unexpanded) == 0 {
		return
	}
	sort.SliceStable(unexpanded, func(i, j int) bool {
		if unexpanded[i].order != unexpanded[j].order {
			return unexpanded[i].order > unexpanded[j].order
		}
		return unexpanded[i].art.Key < unexpanded[j].art.Key
	})
	selected := unexpanded
	if len(selected) > 3 {
		selected = selected[:3]
	}

	type opResult struct {
		candidates []radioCandidateInput
		frontier   []radioFrontierArtist
		warnings   []string
		provider   string
		attempted  bool
	}
	type opSpec struct {
		run func(context.Context) opResult
	}
	ops := make([]opSpec, 0, 8)
	for _, sel := range selected {
		art := *sel.art
		nextHop := art.Hop + 1
		if nextHop > 2 {
			nextHop = 2
		}
		if g.lb != nil && settings.ListenBrainzEnabled && art.MBID != "" && !strings.HasPrefix(art.MBID, "local:") {
			artCopy := art
			ops = append(ops, opSpec{run: func(c context.Context) opResult {
				res := opResult{provider: "listenbrainz", attempted: true}
				if tracks, err := g.lb.GetArtistPopularTracks(c, artCopy.MBID, artCopy.Name, 5); err == nil {
					for i, tr := range tracks {
						res.candidates = append(res.candidates, radioCandidateInput{Track: tr, Score: 0.72 - float64(i)*0.018, Hop: artCopy.Hop})
					}
				}
				return res
			}})
			if art.Hop < 2 {
				artCopy := art
				ops = append(ops, opSpec{run: func(c context.Context) opResult {
					res := opResult{provider: "listenbrainz", attempted: true}
					if sims, err := g.lb.GetSimilarArtistsScored(c, artCopy.MBID, 5); err == nil {
						for _, s := range sims {
							res.frontier = append(res.frontier, radioFrontierFromScored("listenbrainz", s, nextHop))
						}
					}
					return res
				}})
			}
		}
		if g.enrichers != nil && settings.DeezerEnabled && art.DeezerID != 0 {
			artCopy := art
			ops = append(ops, opSpec{run: func(c context.Context) opResult {
				res := opResult{provider: "deezer", attempted: true}
				if tracks, err := g.enrichers.GetDeezerArtistTopTracks(c, artCopy.DeezerID, 5); err == nil {
					for _, t := range tracks {
						res.candidates = append(res.candidates, radioCandidateInput{Track: t.Track, Score: t.Score * 0.85, Hop: artCopy.Hop})
					}
				}
				return res
			}})
			if art.Hop < 2 {
				artCopy := art
				ops = append(ops, opSpec{run: func(c context.Context) opResult {
					res := opResult{provider: "deezer", attempted: true}
					if related, err := g.enrichers.GetDeezerRelatedArtists(c, artCopy.DeezerID, 5); err == nil {
						for _, s := range related {
							res.frontier = append(res.frontier, radioFrontierFromScored("deezer", s, nextHop))
						}
					}
					return res
				}})
			}
		}
		if g.enrichers != nil && settings.LastFMEnabled && strings.TrimSpace(settings.LastFMAPIKey) != "" && (art.Name != "" || art.MBID != "") {
			artCopy := art
			apiKey := settings.LastFMAPIKey
			ops = append(ops, opSpec{run: func(c context.Context) opResult {
				res := opResult{provider: "lastfm", attempted: true}
				if tracks, err := g.enrichers.GetLastFMArtistTopTracks(c, apiKey, artCopy.Name, artCopy.MBID, 5); err == nil {
					for _, t := range tracks {
						res.candidates = append(res.candidates, radioCandidateInput{Track: t.Track, Score: t.Score * 0.85, Hop: artCopy.Hop})
					}
				}
				return res
			}})
			if art.Hop < 2 {
				artCopy := art
				ops = append(ops, opSpec{run: func(c context.Context) opResult {
					res := opResult{provider: "lastfm", attempted: true}
					if sims, err := g.enrichers.GetLastFMSimilarArtists(c, apiKey, artCopy.Name, artCopy.MBID, 5); err == nil {
						for _, s := range sims {
							res.frontier = append(res.frontier, radioFrontierFromScored("lastfm", s, nextHop))
						}
					}
					return res
				}})
			}
		}
		// Mark selected artists expanded regardless of provider results so each
		// refill walks fresh frontier nodes.
		sel.art.Expanded = true
	}
	if len(ops) == 0 {
		return
	}
	if len(ops) > 6 {
		ops = ops[:6]
	}
	// Ensure selected artists are marked expanded even if their ops were trimmed.
	for _, sel := range selected {
		sel.art.Expanded = true
	}
	expandCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	results := make([]opResult, len(ops))
	var wg sync.WaitGroup
	for i := range ops {
		wg.Add(1)
		go func(idx int, spec opSpec) {
			defer wg.Done()
			opCtx, opCancel := context.WithTimeout(expandCtx, 3500*time.Millisecond)
			defer opCancel()
			results[idx] = spec.run(opCtx)
		}(i, ops[i])
	}
	wg.Wait()
	history := g.loadRadioHistory(ctx)
	for _, res := range results {
		for _, w := range res.warnings {
			sess.addWarning(w)
		}
		for _, f := range res.frontier {
			sess.addFrontierArtist(f)
		}
		for _, c := range res.candidates {
			if sess.seed.Track != nil && radioSameTrack(c.Track, *sess.seed.Track) {
				continue
			}
			keys := radioTrackKeys(c.Track)
			hardBlocked := false
			for _, k := range keys {
				if _, hard := history.hard[k]; hard {
					hardBlocked = true
					break
				}
			}
			if hardBlocked {
				continue
			}
			relaxedOnly := false
			for _, k := range keys {
				if _, rel := history.relaxed[k]; rel {
					relaxedOnly = true
					break
				}
			}
			if sess.addCandidate(c.Track, res.provider, c.Score, c.Hop, c.Direct, relaxedOnly) {
				sess.markProviderUsed(res.provider)
			}
		}
	}
}

func (g *RadioGenerator) selectAndAnnotate(ctx context.Context, sess *radioSessionState, count int, extraBlocked map[string]struct{}, initial bool) {
	if extraBlocked == nil {
		extraBlocked = map[string]struct{}{}
	}
	selected := sess.selectTracks(count, extraBlocked, initial)
	if g.annotator != nil && len(selected) > 0 {
		g.annotator.AnnotateTracks(ctx, selected)
	}
	sess.lastSelected = selected
}

func (g *RadioGenerator) batchForSession(ctx context.Context, sess *radioSessionState, tracks []TrackMeta) RadioBatch {
	providerSet := make(map[string]struct{})
	for p := range sess.lastProviders {
		providerSet[p] = struct{}{}
	}
	if len(providerSet) == 0 {
		for p := range sess.providersUsed {
			providerSet[p] = struct{}{}
		}
	}
	providers := make([]string, 0, len(providerSet))
	for p := range providerSet {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	remaining := 0
	for _, c := range sess.candidates {
		if !sess.candidateUsable(c, nil) {
			continue
		}
		remaining++
	}
	hasUnexpanded := false
	for _, f := range sess.frontier {
		if f != nil && !f.Expanded && f.Hop <= 2 {
			hasUnexpanded = true
			break
		}
	}
	hasMore := remaining > 0 || hasUnexpanded
	outTracks := append([]TrackMeta(nil), tracks...)
	if outTracks == nil {
		outTracks = []TrackMeta{}
	}
	return RadioBatch{
		SessionID:      sess.id,
		SeedLabel:      sess.seedLabel,
		Seed:           sess.seed,
		Tracks:         outTracks,
		HasMore:        hasMore,
		Mode:           sess.mode,
		ProvidersUsed:  providers,
		Degraded:       sess.degraded,
		DegradedReason: sess.degradedReason,
		Warning:        sanitizeRadioWarning(strings.Join(sess.warnings, "; ")),
	}
}

func newRadioSessionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "radio-" + hex.EncodeToString(b[:])
}
