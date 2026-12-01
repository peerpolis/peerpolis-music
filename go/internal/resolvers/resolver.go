package resolvers

import (
	"context"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// DaemonClient defines the narrow peerpolisd RPC surface required by the Tier 1-3 resolver.
type DaemonClient interface {
	IsConnected() bool
	Status() daemon.DaemonStatus
	ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error)
	ListShareMounts(ctx context.Context, groupID string) (*pbv1.ListSharesResponse, error)
	ListStorageLeases(ctx context.Context, groupID string) (*pbv1.ListPoolLeasesResponse, error)
	Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error)
	GetSwarmHealth(ctx context.Context, groupID, infoHashV2Hex string) (*pbv1.SwarmStatus, error)
	BuildStreamURL(hitStreamURL, groupID, piecesRootHex string) string
}

// StreamResolver resolves TrackMeta items across PeerPolis Tiers 1-3
// (Local/Pool > Private/Dyadic Groups > Public Group), with an optional Tier 4 extension point.
type StreamResolver struct {
	daemon DaemonClient

	mu                sync.RWMutex
	defaultQuality    string
	externalResolvers []ExternalResolver
}

// NewStreamResolver constructs a Tier 1-3 resolver backed by daemonClient.
func NewStreamResolver(daemonClient DaemonClient, defaultQuality string) *StreamResolver {
	return &StreamResolver{
		daemon:         daemonClient,
		defaultQuality: normalizeQuality(defaultQuality),
	}
}

// SetDefaultQuality updates the default audio quality profile ("lossless", "balanced", "fastest").
func (r *StreamResolver) SetDefaultQuality(profile string) {
	r.mu.Lock()
	r.defaultQuality = normalizeQuality(profile)
	r.mu.Unlock()
}

// RegisterExternalResolver registers a Tier 4 provider (used in UI Milestone 3).
func (r *StreamResolver) RegisterExternalResolver(ext ExternalResolver) {
	if ext == nil {
		return
	}
	r.mu.Lock()
	r.externalResolvers = append(r.externalResolvers, ext)
	r.mu.Unlock()
}

// Resolve finds and ranks playable PeerPolis streams for track across Tiers 1-3.
func (r *StreamResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) (ResolveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res := ResolveResult{
		Candidates: make([]StreamCandidate, 0),
	}
	if r.daemon == nil || !r.daemon.IsConnected() {
		res.DaemonConnected = false
		res.Warning = "peerpolisd is offline; start peerpolisd or check Settings to stream audio."
		return res, nil
	}
	res.DaemonConnected = true

	quality := normalizeQuality(opts.QualityProfile)
	if strings.TrimSpace(opts.QualityProfile) == "" {
		r.mu.RLock()
		quality = r.defaultQuality
		r.mu.RUnlock()
	}
	maxCandidates := opts.MaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = 12
	}

	localGroupID, localPiecesRoot, isDirectLocal := parseLocalTrackID(track.RecordingMBID)

	groups, _ := r.daemon.ListGroups(ctx)
	groupByID := make(map[string]*pbv1.GroupSummary, len(groups))
	for _, g := range groups {
		if g != nil && g.GetGroupId() != "" {
			groupByID[g.GetGroupId()] = g
		}
	}

	localInfoHashes, localPiecesRoots := r.collectLocalInventory(ctx)
	localUserID := r.daemon.Status().UserID

	hits, err := r.queryDaemonHits(ctx, track, localGroupID, isDirectLocal, opts.PreferredGroupIDs)
	if err != nil {
		return res, err
	}

	seenStreamKey := make(map[string]struct{})
	candidates := make([]StreamCandidate, 0, len(hits))
	for _, hit := range hits {
		if hit == nil {
			continue
		}
		if !isAudioHit(hit) {
			continue
		}

		dedupKey := hit.GetGroupId() + "|" + hit.GetPiecesRootHex() + "|" + hit.GetFileName()
		if _, dup := seenStreamKey[dedupKey]; dup {
			continue
		}
		seenStreamKey[dedupKey] = struct{}{}

		var matchScore float64
		if isDirectLocal && hit.GetGroupId() == localGroupID && hit.GetPiecesRootHex() == localPiecesRoot {
			matchScore = 1000
		} else {
			matchScore = scoreTrackMatch(track, hit)
			if matchScore < 35 {
				continue
			}
		}

		streamURL := r.daemon.BuildStreamURL(hit.GetStreamUrl(), hit.GetGroupId(), hit.GetPiecesRootHex())
		if streamURL == "" {
			continue
		}

		group := groupByID[hit.GetGroupId()]
		groupName := strings.TrimSpace(hit.GetGroupName())
		if groupName == "" && group != nil {
			groupName = group.GetName()
		}

		var swarm *pbv1.SwarmStatus
		if hit.GetInfoHashV2Hex() != "" && hit.GetGroupId() != "" {
			if st, sErr := r.daemon.GetSwarmHealth(ctx, hit.GetGroupId(), hit.GetInfoHashV2Hex()); sErr == nil {
				swarm = st
			}
		}

		isLocal := false
		if !hit.GetRemote() {
			if localPiecesRoots[hit.GetPiecesRootHex()] || localInfoHashes[hit.GetInfoHashV2Hex()] {
				isLocal = true
			} else if localUserID != "" && hit.GetOwnerUserId() == localUserID {
				isLocal = true
			} else if swarm != nil && (swarm.GetComplete() || swarm.GetIsSeeding()) {
				isLocal = true
			}
		}

		tier, availTier, sourceLabel := classifyTier(isLocal, group, hit)
		visibility := resolveVisibility(hit, group, swarm)
		codec, bitrateKbps := inferCodecAndBitrate(hit)

		seeders := 0
		activePeers := 0
		complete := isLocal
		if swarm != nil {
			seeders = int(swarm.GetConnectedSeeders())
			activePeers = int(swarm.GetActivePeers())
			if swarm.GetComplete() {
				complete = true
			}
		}
		if isLocal && seeders == 0 {
			seeders = 1
		}

		totalScore := matchScore + qualityBonus(quality, codec, bitrateKbps, seeders, complete)
		candidates = append(candidates, StreamCandidate{
			Tier:             tier,
			AvailabilityTier: availTier,
			SourceLabel:      sourceLabel,
			GroupID:          hit.GetGroupId(),
			GroupName:        groupName,
			Visibility:       visibility,
			InfoHashV2Hex:    hit.GetInfoHashV2Hex(),
			PiecesRoot:       hit.GetPiecesRootHex(),
			StreamURL:        streamURL,
			FileName:         hit.GetFileName(),
			MimeType:         hit.GetMimeType(),
			Codec:            codec,
			BitrateKbps:      bitrateKbps,
			SizeBytes:        hit.GetSizeBytes(),
			Seeders:          seeders,
			ActivePeers:      activePeers,
			Complete:         complete,
			IsLocal:          isLocal,
			Score:            math.Round(totalScore*10) / 10,
		})
	}

	// Strictly enforce Tier 1 (Local/Pool) > Tier 2 (Private/Dyadic) > Tier 3 (Public),
	// then higher match/quality score, then more seeders, then larger file size.
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Tier != candidates[j].Tier {
			return candidates[i].Tier < candidates[j].Tier
		}
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Seeders != candidates[j].Seeders {
			return candidates[i].Seeders > candidates[j].Seeders
		}
		return candidates[i].SizeBytes > candidates[j].SizeBytes
	})

	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}

	res.Candidates = candidates
	if len(candidates) > 0 {
		best := candidates[0]
		res.Best = &best
	}
	return res, nil
}

// AnnotateTracks populates AvailabilityTier on catalog TrackMeta slices using PeerPolis search hits.
func (r *StreamResolver) AnnotateTracks(ctx context.Context, tracks []metadata.TrackMeta) {
	if len(tracks) == 0 || r.daemon == nil || !r.daemon.IsConnected() {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	groups, _ := r.daemon.ListGroups(ctx)
	groupByID := make(map[string]*pbv1.GroupSummary, len(groups))
	for _, g := range groups {
		if g != nil && g.GetGroupId() != "" {
			groupByID[g.GetGroupId()] = g
		}
	}
	localInfoHashes, localPiecesRoots := r.collectLocalInventory(ctx)
	localUserID := r.daemon.Status().UserID

	// Group searches by unique album/artist query to keep gRPC fan-out minimal.
	querySet := make(map[string]struct{})
	for _, tr := range tracks {
		if tr.AvailabilityTier != "" && tr.AvailabilityTier != metadata.AvailabilityUnknown {
			continue
		}
		q := strings.TrimSpace(tr.ArtistName)
		if q == "" {
			q = strings.TrimSpace(tr.Title)
		}
		if q != "" {
			querySet[q] = struct{}{}
		}
		if len(querySet) >= 3 {
			break
		}
	}

	var allHits []*pbv1.SearchHit
	for q := range querySet {
		if ctx.Err() != nil {
			return
		}
		hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
			Query:          q,
			MimeTypePrefix: "audio/",
			Limit:          50,
		})
		if err == nil {
			allHits = append(allHits, hits...)
		}
	}
	if len(allHits) == 0 {
		return
	}

	for i := range tracks {
		bestRank := availabilityPriority(tracks[i].AvailabilityTier)
		bestTier := tracks[i].AvailabilityTier
		if bestTier == "" {
			bestTier = metadata.AvailabilityUnknown
		}
		for _, hit := range allHits {
			if hit == nil || !isAudioHit(hit) {
				continue
			}
			if scoreTrackMatch(tracks[i], hit) < 40 {
				continue
			}
			isLocal := !hit.GetRemote() && (localPiecesRoots[hit.GetPiecesRootHex()] ||
				localInfoHashes[hit.GetInfoHashV2Hex()] ||
				(localUserID != "" && hit.GetOwnerUserId() == localUserID))
			_, avail, _ := classifyTier(isLocal, groupByID[hit.GetGroupId()], hit)
			if p := availabilityPriority(avail); p > bestRank {
				bestRank = p
				bestTier = avail
			}
		}
		tracks[i].AvailabilityTier = bestTier
	}
}

func (r *StreamResolver) queryDaemonHits(ctx context.Context, track metadata.TrackMeta, localGroupID string, isDirectLocal bool, preferredGroups []string) ([]*pbv1.SearchHit, error) {
	if isDirectLocal {
		q := strings.TrimSpace(track.Title)
		hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
			Query:          q,
			GroupIds:       []string{localGroupID},
			MimeTypePrefix: "audio/",
			Limit:          40,
		})
		if err != nil {
			return nil, err
		}
		if len(hits) > 0 {
			return hits, nil
		}
	}

	primaryQuery := strings.TrimSpace(strings.TrimSpace(track.ArtistName) + " " + strings.TrimSpace(track.Title))
	if primaryQuery == "" {
		primaryQuery = strings.TrimSpace(track.Title)
	}
	if primaryQuery == "" {
		return nil, nil
	}

	hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
		Query:          primaryQuery,
		GroupIds:       preferredGroups,
		MimeTypePrefix: "audio/",
		Limit:          40,
	})
	if err != nil {
		return nil, err
	}
	if len(hits) > 0 || strings.TrimSpace(track.Title) == "" || strings.TrimSpace(track.Title) == primaryQuery {
		return hits, nil
	}

	// Fallback query by track title alone if artist+title returned zero FTS hits.
	return r.daemon.Search(ctx, &pbv1.SearchRequest{
		Query:          strings.TrimSpace(track.Title),
		GroupIds:       preferredGroups,
		MimeTypePrefix: "audio/",
		Limit:          40,
	})
}

func (r *StreamResolver) collectLocalInventory(ctx context.Context) (infoHashes map[string]bool, piecesRoots map[string]bool) {
	infoHashes = make(map[string]bool)
	piecesRoots = make(map[string]bool)

	if mountsResp, err := r.daemon.ListShareMounts(ctx, ""); err == nil && mountsResp != nil {
		for _, m := range mountsResp.GetMounts() {
			if m != nil && m.GetInfoHashV2Hex() != "" {
				infoHashes[m.GetInfoHashV2Hex()] = true
			}
		}
	}
	if leasesResp, err := r.daemon.ListStorageLeases(ctx, ""); err == nil && leasesResp != nil {
		for _, l := range leasesResp.GetLeases() {
			if l == nil {
				continue
			}
			if l.GetInfoHashV2Hex() != "" {
				infoHashes[l.GetInfoHashV2Hex()] = true
			}
			if l.GetPiecesRootHex() != "" {
				piecesRoots[l.GetPiecesRootHex()] = true
			}
		}
	}
	return infoHashes, piecesRoots
}

func classifyTier(isLocal bool, group *pbv1.GroupSummary, hit *pbv1.SearchHit) (int, string, string) {
	if isLocal {
		return TierLocal, metadata.AvailabilityLocal, "Local / Pool"
	}
	if group != nil {
		switch group.GetTier() {
		case pbv1.GroupTier_GROUP_TIER_SELF, pbv1.GroupTier_GROUP_TIER_DYADIC, pbv1.GroupTier_GROUP_TIER_PRIVATE:
			return TierPrivateGroup, metadata.AvailabilityPrivateGroup, "Private Group"
		case pbv1.GroupTier_GROUP_TIER_PUBLIC:
			return TierPublicGroup, metadata.AvailabilityPublicGroup, "Public Group"
		}
	}
	if hit.GetRemote() || hit.GetSwarmVisibility() == pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN {
		return TierPublicGroup, metadata.AvailabilityPublicGroup, "Public Group"
	}
	return TierPrivateGroup, metadata.AvailabilityPrivateGroup, "Private Group"
}

func resolveVisibility(hit *pbv1.SearchHit, group *pbv1.GroupSummary, swarm *pbv1.SwarmStatus) string {
	if swarm != nil {
		if s := daemon.FormatSwarmVisibility(swarm.GetSwarmVisibility()); s != "" {
			return s
		}
	}
	if s := daemon.FormatSwarmVisibility(hit.GetSwarmVisibility()); s != "" {
		return s
	}
	if group != nil {
		if s := daemon.FormatSwarmVisibility(group.GetDefaultSwarmVisibility()); s != "" {
			return s
		}
		if group.GetTier() == pbv1.GroupTier_GROUP_TIER_PUBLIC {
			return "PUBLIC_OPEN"
		}
	}
	return "ISOLATED"
}

func scoreTrackMatch(track metadata.TrackMeta, hit *pbv1.SearchHit) float64 {
	tags := hit.GetTags()
	hitTitle := strings.TrimSpace(tags["title"])
	if hitTitle == "" {
		hitTitle = stripTrackNumberPrefix(strings.TrimSuffix(hit.GetFileName(), filepath.Ext(hit.GetFileName())))
	}
	hitArtist := strings.TrimSpace(tags["artist"])
	hitAlbum := strings.TrimSpace(tags["album"])
	if hitAlbum == "" {
		dir := filepath.Base(filepath.Dir(hit.GetRelativePath()))
		if dir != "." && dir != "/" {
			hitAlbum = dir
		}
	}

	titleScore := stringMatchScore(track.Title, hitTitle, 60)
	if titleScore < 20 {
		return 0
	}

	score := titleScore

	// Artist matching
	normTrackArtist := normalizeText(track.ArtistName)
	normHitArtist := normalizeText(hitArtist)
	if normTrackArtist != "" {
		if normHitArtist != "" {
			artScore := stringMatchScore(track.ArtistName, hitArtist, 30)
			if artScore == 0 {
				score -= 25
			} else {
				score += artScore
			}
		} else {
			// Check if artist name appears in relative path / filename when tags omit artist.
			pathNorm := normalizeText(hit.GetRelativePath() + " " + hit.GetFileName())
			if strings.Contains(pathNorm, normTrackArtist) {
				score += 18
			}
		}
	}

	// Album matching
	if strings.TrimSpace(track.AlbumTitle) != "" && hitAlbum != "" {
		score += stringMatchScore(track.AlbumTitle, hitAlbum, 15)
	}

	// Duration proximity
	if track.DurationMS > 0 {
		if hitDurMS := parseDurationTagMS(tags); hitDurMS > 0 {
			diff := math.Abs(float64(track.DurationMS - hitDurMS))
			switch {
			case diff <= 2000:
				score += 20
			case diff <= 5000:
				score += 10
			case diff > 30000:
				score -= 20
			}
		}
	}

	return score
}

func stringMatchScore(want, got string, maxPoints float64) float64 {
	a := normalizeText(want)
	b := normalizeText(got)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return maxPoints
	}
	if strings.Contains(b, a) || strings.Contains(a, b) {
		shorter := float64(min(len(a), len(b)))
		longer := float64(max(len(a), len(b)))
		ratio := shorter / longer
		return maxPoints * (0.65 + 0.30*ratio)
	}

	tokensA := strings.Fields(a)
	tokensB := strings.Fields(b)
	if len(tokensA) == 0 || len(tokensB) == 0 {
		return 0
	}
	setB := make(map[string]struct{}, len(tokensB))
	for _, t := range tokensB {
		setB[t] = struct{}{}
	}
	common := 0
	seenA := make(map[string]struct{}, len(tokensA))
	for _, t := range tokensA {
		if _, dup := seenA[t]; dup {
			continue
		}
		seenA[t] = struct{}{}
		if _, ok := setB[t]; ok {
			common++
		}
	}
	union := len(seenA) + len(setB) - common
	if union <= 0 || common == 0 {
		return 0
	}
	return maxPoints * (float64(common) / float64(union)) * 0.85
}

func normalizeText(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, trimmed)
	if err != nil {
		folded = trimmed
	}
	folded = strings.ToLower(folded)

	var b strings.Builder
	prevSpace := false
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func stripTrackNumberPrefix(name string) string {
	s := strings.TrimSpace(name)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9') {
		i++
	}
	if i == 0 {
		return s
	}
	rest := strings.TrimSpace(s[i:])
	rest = strings.TrimLeft(rest, ".-_ ")
	if rest == "" {
		return s
	}
	return rest
}

func parseDurationTagMS(tags map[string]string) int64 {
	if len(tags) == 0 {
		return 0
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(tags["duration_ms"]), 10, 64); err == nil && v > 0 {
		return v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(tags["duration_sec"]), 64); err == nil && v > 0 {
		return int64(v * 1000)
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(tags["duration"]), 64); err == nil && v > 0 {
		if v > 10000 {
			return int64(v)
		}
		return int64(v * 1000)
	}
	return 0
}

func inferCodecAndBitrate(hit *pbv1.SearchHit) (string, int) {
	tags := hit.GetTags()
	codec := strings.ToLower(strings.TrimSpace(tags["codec"]))
	if codec == "" {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(hit.GetFileName()), "."))
		switch ext {
		case "flac", "opus", "ogg", "mp3", "m4a", "aac", "wav", "alac":
			codec = ext
		}
	}
	if codec == "" {
		mime := strings.ToLower(hit.GetMimeType())
		switch {
		case strings.Contains(mime, "flac"):
			codec = "flac"
		case strings.Contains(mime, "opus"):
			codec = "opus"
		case strings.Contains(mime, "ogg"):
			codec = "ogg"
		case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
			codec = "mp3"
		case strings.Contains(mime, "mp4"), strings.Contains(mime, "aac"):
			codec = "aac"
		case strings.Contains(mime, "wav"):
			codec = "wav"
		}
	}

	bitrate, _ := strconv.Atoi(strings.TrimSpace(tags["bitrate_kbps"]))
	if bitrate == 0 {
		if bps, err := strconv.Atoi(strings.TrimSpace(tags["bitrate"])); err == nil && bps > 0 {
			if bps > 10000 {
				bitrate = bps / 1000
			} else {
				bitrate = bps
			}
		}
	}
	return strings.ToUpper(codec), bitrate
}

func qualityBonus(profile, codec string, bitrateKbps, seeders int, complete bool) float64 {
	c := strings.ToLower(codec)
	isLossless := c == "flac" || c == "wav" || c == "alac"
	switch profile {
	case QualityBalanced:
		switch {
		case c == "opus" || c == "ogg":
			return 12
		case c == "mp3" || c == "aac" || c == "m4a":
			if bitrateKbps >= 256 {
				return 11
			}
			return 8
		case isLossless:
			return 9
		default:
			return 4
		}
	case QualityFastest:
		bonus := float64(min(seeders, 20))
		if complete {
			bonus += 10
		}
		return bonus
	default: // QualityLossless
		switch {
		case isLossless:
			return 15
		case c == "opus" || c == "ogg":
			return 9
		case c == "mp3" || c == "aac" || c == "m4a":
			return 5
		default:
			return 2
		}
	}
}

func isAudioHit(hit *pbv1.SearchHit) bool {
	mime := strings.ToLower(strings.TrimSpace(hit.GetMimeType()))
	if strings.HasPrefix(mime, "audio/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(hit.GetFileName())) {
	case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".aac", ".wav", ".alac":
		return true
	}
	return mime == "" && len(hit.GetTags()) > 0
}

func parseLocalTrackID(id string) (groupID, piecesRoot string, ok bool) {
	if !strings.HasPrefix(id, "local:track:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(id, "local:track:")
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func normalizeQuality(profile string) string {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case QualityBalanced:
		return QualityBalanced
	case QualityFastest:
		return QualityFastest
	default:
		return QualityLossless
	}
}

func availabilityPriority(tier string) int {
	switch tier {
	case metadata.AvailabilityLocal:
		return 4
	case metadata.AvailabilityPrivateGroup:
		return 3
	case metadata.AvailabilityPublicGroup:
		return 2
	case metadata.AvailabilityExternal:
		return 1
	default:
		return 0
	}
}
