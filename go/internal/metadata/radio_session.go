package metadata

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// UI M94: stateful Auto-Radio graph walk, deterministic scoring, diversity
// selection and session feedback. All state is in-memory per session.

const (
	RadioModeFocused   = "focused"
	RadioModeBalanced  = "balanced"
	RadioModeDiscovery = "discovery"

	RadioDegradedOfflineTag          = "offline_tag_radio"
	RadioDegradedProvidersTag        = "providers_unavailable_tag_fallback"
	RadioDegradedNoSimilarTracks     = "no_similar_tracks"
	RadioDegradedOfflineLocalCatalog = "offline_local_catalog"

	maxRadioSessions    = 16
	maxRadioFrontier    = 64
	maxRadioRecent      = 4
	radioSelectionSlots = 12
)

// NormalizeRadioMode validates and canonicalizes a mode string, defaulting to balanced.
func NormalizeRadioMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "":
		return RadioModeBalanced, nil
	case RadioModeFocused, RadioModeBalanced, RadioModeDiscovery:
		return mode, nil
	default:
		return "", fmt.Errorf("%w: radio mode must be focused, balanced, or discovery", ErrInvalidRadioInput)
	}
}

// ErrInvalidRadioInput marks invalid radio command inputs.
var ErrInvalidRadioInput = errors.New("invalid radio input")

// ErrRadioSessionNotFound marks an unknown radio session id.
var ErrRadioSessionNotFound = errors.New("radio session not found")

// ErrYouTubeAutomixUnsupported marks an older daemon or disabled YouTube source
// that the radio provider should skip silently.
var ErrYouTubeAutomixUnsupported = errors.New("youtube music automix unsupported")

// RadioFeedbackRequest is the in-memory session feedback contract.
type RadioFeedbackRequest struct {
	SessionID     string `json:"session_id"`
	ArtistMBID    string `json:"artist_mbid,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Action        string `json:"action"`
}

// RadioFeedback actions.
const (
	RadioFeedbackSkipEarly  = "skip_early"
	RadioFeedbackCompleted  = "completed"
	RadioFeedbackLiked      = "liked"
	RadioFeedbackThumbsDown = "thumbs_down"
)

type radioFrontierArtist struct {
	Key       string
	MBID      string
	DeezerID  int64
	Name      string
	BaseScore float64
	Hop       int
	Providers map[string]struct{}
	Expanded  bool
}

type scoredRadioTrack struct {
	Track         TrackMeta
	RawScore      float64
	Hop           int
	Providers     map[string]struct{}
	DirectSimilar bool
	// RelaxedOnly marks a track excluded by the last-30 strict history window
	// only because it was played more than 24 h ago; it may be served when the
	// strict pool is sparse (<4 eligible candidates).
	RelaxedOnly bool
}

type radioSessionState struct {
	id             string
	seed           RadioSeed
	seedLabel      string
	mode           string
	served         map[string]struct{}
	candidates     map[string]*scoredRadioTrack
	frontier       map[string]*radioFrontierArtist
	recentArtists  []string
	artistWeights  map[string]float64
	providersUsed  map[string]struct{}
	degraded       bool
	degradedReason string
	warnings       []string
	// seedVideoResolved memoizes the one-time YouTube seed lookup so refills do
	// not re-search the network.
	seedVideoResolved bool
	lastSelected      []TrackMeta
	lastProviders     map[string]struct{}
}

func newRadioSession(id string, seed RadioSeed, label, mode string) *radioSessionState {
	if mode == "" {
		mode = RadioModeBalanced
	}
	return &radioSessionState{
		id:            id,
		seed:          seed,
		seedLabel:     label,
		mode:          mode,
		served:        make(map[string]struct{}),
		candidates:    make(map[string]*scoredRadioTrack),
		frontier:      make(map[string]*radioFrontierArtist),
		artistWeights: make(map[string]float64),
		providersUsed: make(map[string]struct{}),
	}
}

func radioHopDecay(hop int, mode string) float64 {
	if hop < 0 {
		hop = 0
	}
	if hop > 2 {
		hop = 2
	}
	switch mode {
	case RadioModeFocused:
		switch hop {
		case 0:
			return 1.0
		case 1:
			return 0.95
		default:
			return 0.45
		}
	case RadioModeDiscovery:
		switch hop {
		case 0:
			return 0.55
		case 1:
			return 0.95
		default:
			return 0.90
		}
	default:
		switch hop {
		case 0:
			return 0.90
		case 1:
			return 1.0
		default:
			return 0.72
		}
	}
}

func radioConsensusBoost(providerCount int) float64 {
	switch {
	case providerCount >= 3:
		return 1.35
	case providerCount == 2:
		return 1.20
	default:
		return 1.0
	}
}

func radioAvailabilityTieBreak(tier string) float64 {
	switch strings.TrimSpace(tier) {
	case AvailabilityLocal, AvailabilityPrivateGroup, AvailabilityPublicGroup:
		return 0.08
	default:
		return 0.0
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampRadioWeight(v float64) float64 {
	if v < 0.10 {
		return 0.10
	}
	if v > 2.0 {
		return 2.0
	}
	return v
}

func radioArtistWeightKey(mbid, name string) string {
	if n := foldRadioName(name); n != "" {
		return n
	}
	if id := strings.ToLower(strings.TrimSpace(mbid)); id != "" {
		return "mbid:" + id
	}
	return ""
}

func (s *radioSessionState) artistWeightFor(tr TrackMeta) float64 {
	if s == nil {
		return 1.0
	}
	if key := foldRadioName(tr.ArtistName); key != "" {
		if w, ok := s.artistWeights[key]; ok && w > 0 {
			return w
		}
	}
	if mbid := strings.ToLower(strings.TrimSpace(tr.ArtistMBID)); mbid != "" {
		if w, ok := s.artistWeights["mbid:"+mbid]; ok && w > 0 {
			return w
		}
	}
	return 1.0
}

func (s *radioSessionState) finalScore(c *scoredRadioTrack) float64 {
	if c == nil {
		return 0
	}
	mode := s.mode
	if mode == "" {
		mode = RadioModeBalanced
	}
	score := clamp01(c.RawScore) *
		radioHopDecay(c.Hop, mode) *
		radioConsensusBoost(len(c.Providers)) *
		s.artistWeightFor(c.Track)
	return score + radioAvailabilityTieBreak(c.Track.AvailabilityTier)
}

var radioParentheticalRe = func() func(string) string {
	return func(title string) string {
		trimmed := strings.TrimSpace(title)
		for {
			changed := false
			for _, suffix := range []string{")", "]"} {
				if strings.HasSuffix(trimmed, suffix) {
					open := "("
					if suffix == "]" {
						open = "["
					}
					if idx := strings.LastIndex(trimmed, open); idx > 0 {
						candidate := strings.TrimSpace(trimmed[:idx])
						if candidate != "" {
							trimmed = candidate
							changed = true
						}
					}
				}
			}
			if !changed {
				break
			}
		}
		return trimmed
	}
}()

func radioBaseTitle(title string) string {
	return foldRadioName(radioParentheticalRe(title))
}

func radioNormalizedTitle(title string) string {
	return foldRadioName(title)
}

// radioCandidateKey merges the same recording across providers by recording
// identity or normalized base artist/title (stripping remaster/live suffixes).
func radioCandidateKey(tr TrackMeta) string {
	if mbid := strings.ToLower(strings.TrimSpace(tr.RecordingMBID)); mbid != "" {
		return "mbid:" + mbid
	}
	artist := foldRadioName(tr.ArtistName)
	title := radioBaseTitle(tr.Title)
	if title == "" {
		title = radioNormalizedTitle(tr.Title)
	}
	if artist != "" || title != "" {
		return "track:" + artist + "|" + title
	}
	if vid := strings.TrimSpace(tr.YouTubeVideoID); vid != "" {
		return "yt:" + vid
	}
	return ""
}

// radioMergeKey groups the same musical track even when one provider lacks an
// MBID while another has one.
func radioMergeKey(tr TrackMeta) string {
	artist := foldRadioName(tr.ArtistName)
	title := radioBaseTitle(tr.Title)
	if title == "" {
		title = radioNormalizedTitle(tr.Title)
	}
	if artist != "" || title != "" {
		return "track:" + artist + "|" + title
	}
	return radioCandidateKey(tr)
}

func radioTrackKeys(tr TrackMeta) []string {
	keys := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	if mbid := strings.ToLower(strings.TrimSpace(tr.RecordingMBID)); mbid != "" {
		add(mbid)
	}
	canon := strings.ToLower(libraryCanonicalKey("", tr.ArtistName, tr.Title))
	if canon != "" && canon != "track:|" {
		add(canon)
	}
	if base := radioBaseTitle(tr.Title); base != "" {
		add("base:" + foldRadioName(tr.ArtistName) + "|" + base)
	}
	return keys
}

// libraryCanonicalKey mirrors library.CanonicalTrackKey without importing a
// second copy in hot scoring paths.
func libraryCanonicalKey(recordingMBID, artist, title string) string {
	if id := strings.TrimSpace(recordingMBID); id != "" {
		return id
	}
	return "track:" + strings.ToLower(strings.TrimSpace(artist)) + "|" + strings.ToLower(strings.TrimSpace(title))
}

func (s *radioSessionState) isServedKeys(keys []string) bool {
	for _, k := range keys {
		if _, ok := s.served[k]; ok {
			return true
		}
	}
	return false
}

func (s *radioSessionState) addCandidate(tr TrackMeta, provider string, score float64, hop int, direct bool, relaxedOnly bool) bool {
	tr.Title = strings.TrimSpace(tr.Title)
	tr.ArtistName = strings.TrimSpace(tr.ArtistName)
	if tr.Title == "" {
		return false
	}
	if tr.ArtistName == "" {
		tr.ArtistName = "Unknown Artist"
	}
	if tr.AvailabilityTier == "" {
		tr.AvailabilityTier = AvailabilityUnknown
	}
	if hop < 0 {
		hop = 0
	}
	if hop > 2 {
		hop = 2
	}
	keys := radioTrackKeys(tr)
	if s.isServedKeys(keys) {
		return false
	}
	mergeKey := radioMergeKey(tr)
	if mergeKey == "" {
		return false
	}
	if existing, ok := s.candidates[mergeKey]; ok {
		if score > existing.RawScore {
			existing.RawScore = clamp01(score)
		}
		if hop < existing.Hop {
			existing.Hop = hop
		}
		if direct {
			existing.DirectSimilar = true
		}
		if existing.Providers == nil {
			existing.Providers = make(map[string]struct{})
		}
		if strings.TrimSpace(provider) != "" {
			existing.Providers[provider] = struct{}{}
		}
		// Prefer richer display/identity metadata when the merged row has gaps.
		if existing.Track.RecordingMBID == "" && tr.RecordingMBID != "" {
			existing.Track.RecordingMBID = tr.RecordingMBID
		}
		if existing.Track.ArtistMBID == "" && tr.ArtistMBID != "" {
			existing.Track.ArtistMBID = tr.ArtistMBID
		}
		if existing.Track.AlbumMBID == "" && tr.AlbumMBID != "" {
			existing.Track.AlbumMBID = tr.AlbumMBID
		}
		if existing.Track.AlbumTitle == "" && tr.AlbumTitle != "" {
			existing.Track.AlbumTitle = tr.AlbumTitle
		}
		if existing.Track.DurationMS == 0 && tr.DurationMS > 0 {
			existing.Track.DurationMS = tr.DurationMS
		}
		if existing.Track.YouTubeVideoID == "" && tr.YouTubeVideoID != "" {
			existing.Track.YouTubeVideoID = tr.YouTubeVideoID
		}
		if existing.Track.CoverPath == "" && tr.CoverPath != "" {
			existing.Track.CoverPath = tr.CoverPath
		}
		if existing.Track.AvailabilityTier == AvailabilityUnknown && tr.AvailabilityTier != "" {
			existing.Track.AvailabilityTier = tr.AvailabilityTier
		}
		existing.RelaxedOnly = existing.RelaxedOnly && relaxedOnly
		return true
	}
	s.candidates[mergeKey] = &scoredRadioTrack{
		Track:         tr,
		RawScore:      clamp01(score),
		Hop:           hop,
		Providers:     map[string]struct{}{provider: {}},
		DirectSimilar: direct,
		RelaxedOnly:   relaxedOnly,
	}
	return true
}

func (s *radioSessionState) addFrontierArtist(art radioFrontierArtist) {
	if len(s.frontier) >= maxRadioFrontier {
		if _, exists := s.frontier[art.Key]; !exists {
			return
		}
	}
	if strings.TrimSpace(art.Key) == "" {
		return
	}
	if art.Providers == nil {
		art.Providers = make(map[string]struct{})
	}
	if existing, ok := s.frontier[art.Key]; ok {
		if art.BaseScore > existing.BaseScore {
			existing.BaseScore = clamp01(art.BaseScore)
		}
		if art.Hop < existing.Hop {
			existing.Hop = art.Hop
		}
		if existing.MBID == "" && art.MBID != "" {
			existing.MBID = art.MBID
		}
		if existing.DeezerID == 0 && art.DeezerID != 0 {
			existing.DeezerID = art.DeezerID
		}
		if existing.Name == "" && art.Name != "" {
			existing.Name = art.Name
		}
		for p := range art.Providers {
			existing.Providers[p] = struct{}{}
		}
		return
	}
	if art.Hop < 0 {
		art.Hop = 0
	}
	if art.Hop > 2 {
		art.Hop = 2
	}
	art.BaseScore = clamp01(art.BaseScore)
	s.frontier[art.Key] = &art
}

// selectTracks picks a diverse batch honoring artist cooldown, per-batch caps,
// track-seed direct-similar prioritization and strict/relaxed history windows.
func (s *radioSessionState) selectTracks(count int, extraBlocked map[string]struct{}, initial bool) []TrackMeta {
	if count <= 0 {
		return nil
	}
	// Snapshot eligible candidates.
	strict := make([]*scoredRadioTrack, 0, len(s.candidates))
	for _, c := range s.candidates {
		if !s.candidateUsable(c, extraBlocked) {
			continue
		}
		if c.RelaxedOnly {
			continue
		}
		strict = append(strict, c)
	}
	pool := strict
	if len(strict) < 4 {
		relaxed := make([]*scoredRadioTrack, 0, len(s.candidates))
		for _, c := range s.candidates {
			if !s.candidateUsable(c, extraBlocked) {
				continue
			}
			relaxed = append(relaxed, c)
		}
		pool = relaxed
	}
	if len(pool) == 0 {
		return nil
	}
	sort.SliceStable(pool, func(i, j int) bool {
		si, sj := s.finalScore(pool[i]), s.finalScore(pool[j])
		if si != sj {
			return si > sj
		}
		if pool[i].Track.ArtistName != pool[j].Track.ArtistName {
			return pool[i].Track.ArtistName < pool[j].Track.ArtistName
		}
		return pool[i].Track.Title < pool[j].Track.Title
	})

	seedArtistNorm := foldRadioName(s.seedArtistName())
	recent := append([]string(nil), s.recentArtists...)
	picked := make(map[string]struct{}, count)
	batchCounts := make(map[string]int, 4)
	selected := make([]TrackMeta, 0, count)
	s.lastProviders = make(map[string]struct{}, 4)

	capFor := func(artistNorm string) int {
		cap := 2
		if s.mode == RadioModeFocused && artistNorm == seedArtistNorm {
			cap = 3
		}
		if initial && s.seed.SeedType == "track" && artistNorm == seedArtistNorm {
			seedCap := 2
			switch s.mode {
			case RadioModeFocused:
				seedCap = 3
			case RadioModeDiscovery:
				seedCap = 1
			}
			if seedCap < cap {
				cap = seedCap
			}
		}
		return cap
	}

	canPick := func(c *scoredRadioTrack) bool {
		key := radioMergeKey(c.Track)
		if _, ok := picked[key]; ok {
			return false
		}
		artistNorm := foldRadioName(c.Track.ArtistName)
		if batchCounts[artistNorm] >= capFor(artistNorm) {
			return false
		}
		distinct := distinctArtistCount(pool, picked)
		recentWindow := recent
		if len(recentWindow) > 3 {
			recentWindow = recentWindow[len(recentWindow)-3:]
		}
		switch {
		case distinct >= 4:
			if containsString(recentWindow, artistNorm) {
				return false
			}
		case distinct >= 2:
			if len(recentWindow) > 0 && recentWindow[len(recentWindow)-1] == artistNorm {
				return false
			}
		}
		return true
	}

	pick := func(c *scoredRadioTrack) bool {
		if !canPick(c) {
			return false
		}
		key := radioMergeKey(c.Track)
		picked[key] = struct{}{}
		artistNorm := foldRadioName(c.Track.ArtistName)
		batchCounts[artistNorm]++
		recent = append(recent, artistNorm)
		if len(recent) > maxRadioRecent {
			recent = recent[len(recent)-maxRadioRecent:]
		}
		selected = append(selected, c.Track)
		for p := range c.Providers {
			s.lastProviders[p] = struct{}{}
		}
		for _, k := range radioTrackKeys(c.Track) {
			s.served[k] = struct{}{}
		}
		delete(s.candidates, key)
		return true
	}

	// Track seeds prioritize direct similar recordings in the first 6 slots
	// while still honoring artist spacing/caps.
	directSlots := 0
	if s.seed.SeedType == "track" {
		directSlots = min(6, count)
	}
	if directSlots > 0 {
		for _, c := range pool {
			if len(selected) >= directSlots {
				break
			}
			if !c.DirectSimilar {
				continue
			}
			pick(c)
		}
	}
	for _, c := range pool {
		if len(selected) >= count {
			break
		}
		pick(c)
	}
	s.recentArtists = recent
	if len(s.recentArtists) > maxRadioRecent {
		s.recentArtists = s.recentArtists[len(s.recentArtists)-maxRadioRecent:]
	}
	return selected
}

func (s *radioSessionState) candidateUsable(c *scoredRadioTrack, extraBlocked map[string]struct{}) bool {
	if c == nil {
		return false
	}
	keys := radioTrackKeys(c.Track)
	if s.isServedKeys(keys) {
		return false
	}
	for _, k := range keys {
		if _, blocked := extraBlocked[k]; blocked {
			return false
		}
	}
	return true
}

func distinctArtistCount(pool []*scoredRadioTrack, picked map[string]struct{}) int {
	seen := make(map[string]struct{}, 8)
	for _, c := range pool {
		key := radioMergeKey(c.Track)
		if _, ok := picked[key]; ok {
			continue
		}
		seen[foldRadioName(c.Track.ArtistName)] = struct{}{}
	}
	return len(seen)
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func (s *radioSessionState) seedArtistName() string {
	if strings.TrimSpace(s.seed.ArtistName) != "" {
		return s.seed.ArtistName
	}
	if s.seed.Track != nil {
		return s.seed.Track.ArtistName
	}
	return ""
}

func (s *radioSessionState) seedArtistMBID() string {
	if strings.TrimSpace(s.seed.ArtistMBID) != "" {
		return s.seed.ArtistMBID
	}
	if s.seed.Track != nil {
		return s.seed.Track.ArtistMBID
	}
	return ""
}

func (s *radioSessionState) markProviderUsed(p string) {
	p = strings.TrimSpace(p)
	if p != "" {
		s.providersUsed[p] = struct{}{}
	}
}

func (s *radioSessionState) addWarning(msg string) {
	msg = sanitizeRadioWarning(msg)
	if msg == "" {
		return
	}
	if len(s.warnings) >= 6 {
		return
	}
	for _, existing := range s.warnings {
		if existing == msg {
			return
		}
	}
	s.warnings = append(s.warnings, msg)
}

func sanitizeRadioWarning(raw string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return ""
	}
	// Strip URLs and query-like secret material aggressively; radio warnings
	// are user-facing and must never carry URLs, API keys or tokens.
	var b strings.Builder
	fields := strings.Fields(msg)
	for i, f := range fields {
		lower := strings.ToLower(f)
		if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") ||
			strings.Contains(lower, "api_key=") || strings.Contains(lower, "token=") ||
			strings.Contains(lower, "authorization") || strings.Contains(lower, "bearer ") {
			continue
		}
		// Drop token-looking long opaque strings.
		if len(f) >= 24 && isOpaqueTokenLike(f) {
			continue
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(f)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return "Radio provider unavailable."
	}
	runes := []rune(cleaned)
	if len(runes) > 240 {
		cleaned = strings.TrimSpace(string(runes[:240]))
	}
	return cleaned
}

func isOpaqueTokenLike(s string) bool {
	hasDigit := false
	hasLetter := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			hasLetter = true
		case r == '-' || r == '_':
		default:
			return false
		}
	}
	return hasDigit && hasLetter
}

func (s *radioSessionState) applyFeedback(req RadioFeedbackRequest) (float64, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	var factor float64
	switch action {
	case RadioFeedbackSkipEarly:
		factor = 0.50
	case RadioFeedbackThumbsDown:
		factor = 0.15
	case RadioFeedbackCompleted:
		factor = 1.20
	case RadioFeedbackLiked:
		factor = 1.35
	default:
		return 0, fmt.Errorf("%w: unknown feedback action %q", ErrInvalidRadioInput, req.Action)
	}
	key := radioArtistWeightKey(req.ArtistMBID, req.ArtistName)
	if key == "" {
		return 0, fmt.Errorf("%w: feedback requires artist_mbid or artist_name", ErrInvalidRadioInput)
	}
	current := s.artistWeights[key]
	if current <= 0 {
		current = 1.0
	}
	next := clampRadioWeight(current * factor)
	s.artistWeights[key] = next
	if action == RadioFeedbackThumbsDown {
		for mergeKey, c := range s.candidates {
			if foldRadioName(c.Track.ArtistName) == foldRadioName(req.ArtistName) ||
				(strings.TrimSpace(req.ArtistMBID) != "" && strings.EqualFold(c.Track.ArtistMBID, strings.TrimSpace(req.ArtistMBID))) {
				delete(s.candidates, mergeKey)
			}
		}
	}
	return next, nil
}

// SetMode switches a live session's exploration width; ordering is recomputed
// from session candidate scores on the next selection.
func (g *RadioGenerator) SetMode(ctx context.Context, sessionID, mode string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", fmt.Errorf("%w: session_id is required", ErrInvalidRadioInput)
	}
	normMode, err := NormalizeRadioMode(mode)
	if err != nil {
		return "", err
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	sess, err := g.lookupSession(sid)
	if err != nil {
		return "", err
	}
	sess.mode = normMode
	g.touchSession(sid)
	return normMode, nil
}

// Feedback applies in-memory session feedback weights and returns the updated
// artist weight.
func (g *RadioGenerator) Feedback(ctx context.Context, req RadioFeedbackRequest) (float64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		return 0, fmt.Errorf("%w: session_id is required", ErrInvalidRadioInput)
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	sess, err := g.lookupSession(sid)
	if err != nil {
		return 0, err
	}
	weight, err := sess.applyFeedback(req)
	if err != nil {
		return 0, err
	}
	g.touchSession(sid)
	return weight, nil
}
