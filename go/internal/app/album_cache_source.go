package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// historyRecordRequest is the additive library.history.record payload. The source object
// is decoded separately (and leniently) so a malformed hint can never fail history.
type historyRecordRequest struct {
	library.PlayHistoryEntry
	Source           json.RawMessage `json:"source,omitempty"`
	TemporaryPreview bool            `json:"temporary_preview,omitempty"`
}

// HistoryRecordRequest is the exported alias of the additive history record payload.
type HistoryRecordRequest = historyRecordRequest

// playbackSourceHintPayload is the C++-provided identity object. Tier is decoded
// leniently (number or numeric string) and all fields are validated/normalized before use.
type playbackSourceHintPayload struct {
	InfoHash       string          `json:"info_hash,omitempty"`
	InfoHashV2     string          `json:"info_hash_v2,omitempty"`
	PiecesRoot     string          `json:"pieces_root,omitempty"`
	GroupID        string          `json:"group_id,omitempty"`
	Visibility     string          `json:"visibility,omitempty"`
	Tier           json.RawMessage `json:"tier,omitempty"`
	ReleaseTitle   string          `json:"release_title,omitempty"`
	ProviderKind   string          `json:"provider_kind,omitempty"`
	ExternalID     string          `json:"external_id,omitempty"`
	YouTubeAlbumID string          `json:"youtube_album_id,omitempty"`
	YouTubeVideoID string          `json:"youtube_video_id,omitempty"`
}

// parsePlaybackSourceHint decodes and normalizes the additive playback source object.
// It returns ok=false (without erroring the caller) for malformed or identity-less hints.
func parsePlaybackSourceHint(raw json.RawMessage) (library.AlbumSourceHint, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return library.AlbumSourceHint{}, false
	}
	var payload playbackSourceHintPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return library.AlbumSourceHint{}, false
	}
	providerKind := payload.ProviderKind
	externalID := payload.ExternalID
	if externalID == "" {
		externalID = firstNonEmpty(payload.YouTubeAlbumID, payload.YouTubeVideoID)
	}
	if providerKind == "" && externalID != "" {
		providerKind = resolvers.ProviderKindYouTubeMusic
	}
	hint := library.NormalizeAlbumSourceHint(library.AlbumSourceHint{
		InfoHash:     payload.InfoHash,
		InfoHashV2:   payload.InfoHashV2,
		PiecesRoot:   payload.PiecesRoot,
		GroupID:      payload.GroupID,
		Visibility:   payload.Visibility,
		Tier:         parsePlaybackSourceTier(payload.Tier),
		ReleaseTitle: payload.ReleaseTitle,
		ProviderKind: providerKind,
		ExternalID:   externalID,
	})
	if !hint.HasIdentity() {
		return library.AlbumSourceHint{}, false
	}
	return hint, true
}

func parsePlaybackSourceTier(raw json.RawMessage) int {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0
	}
	var number int
	if err := json.Unmarshal(raw, &number); err == nil {
		return number
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
			return parsed
		}
	}
	return 0
}

// albumCacheSourcePlannerDeps keeps the planner hermetic: every external dependency is a
// function so tests can exercise planning without a daemon, provider or network.
type albumCacheSourcePlannerDeps struct {
	resolve func(ctx context.Context, albumKey, albumMBID, albumTitle, artistName string, tracks []metadata.TrackMeta, includeExternal bool) (resolvers.AlbumSourcesResult, error)
	open    func(ctx context.Context, candidate resolvers.StreamCandidate, spec library.OfflineTrackSpec) (string, error)
	pin     func(ctx context.Context, candidate resolvers.StreamCandidate, spec library.OfflineTrackSpec, scopeType, scopeID string) (*library.OfflineLibraryItem, error)
	// includeExternal mirrors the album-warmup external policy gate (warmup.go).
	includeExternal func() bool
	isTrustedURL    func(string) bool
	logger          *slog.Logger
}

// albumCacheSourcePlanner turns one album-level resolution result into an immutable warm
// plan: external sources keyed by canonical hash, group-plane per-file sources merged by
// GroupID+visibility, one primary logical source plus at most one secondary for unmatched
// tracks. It performs no session creation and writes no result-cache entry.
type albumCacheSourcePlanner struct {
	resolve         albumCacheSourcePlannerDeps
	includeExternal func() bool
	logger          *slog.Logger
}

func newAlbumCacheSourcePlanner(deps albumCacheSourcePlannerDeps) *albumCacheSourcePlanner {
	return &albumCacheSourcePlanner{
		resolve:         deps,
		includeExternal: deps.includeExternal,
		logger:          deps.logger,
	}
}

// PlanAlbumWarm resolves the album sources once and snapshots the selected sources and
// openers into a plan that has no session/TTL dependency.
func (p *albumCacheSourcePlanner) PlanAlbumWarm(ctx context.Context, req library.AlbumWarmPlanRequest) (library.AlbumWarmPlan, error) {
	plan := library.AlbumWarmPlan{Targets: map[string]library.AlbumWarmTarget{}}
	if p == nil || p.resolve.resolve == nil || p.resolve.open == nil {
		return plan, errors.New("album cache warm planner is not initialized")
	}
	specs := normalizeAlbumWarmPlanSpecs(req)
	if len(specs) == 0 {
		return plan, errors.New("album warm plan has no tracks")
	}
	metaTracks := make([]metadata.TrackMeta, 0, len(specs))
	for _, spec := range specs {
		metaTracks = append(metaTracks, metadata.TrackMeta{
			RecordingMBID: spec.RecordingMBID,
			Title:         spec.Title,
			ArtistName:    spec.ArtistName,
			AlbumTitle:    spec.AlbumTitle,
			DurationMS:    spec.DurationMS,
		})
	}
	includeExternal := false
	if p.includeExternal != nil {
		includeExternal = p.includeExternal()
	}
	result, err := p.resolve.resolve(ctx, req.AlbumKey, req.AlbumMBID, req.AlbumTitle, req.ArtistName, metaTracks, includeExternal)
	if err != nil {
		return plan, fmt.Errorf("resolve album sources for warm plan: %w", err)
	}
	logical := buildLogicalAlbumSources(result, req.Hint)
	primary, ok := selectLogicalAlbumSource(logical, req.Hint, len(specs))
	if !ok {
		return plan, library.ErrAlbumWarmNoSource
	}
	return p.buildAlbumWarmPlan(primary, logical, specs), nil
}

func (p *albumCacheSourcePlanner) buildAlbumWarmPlan(primary *logicalAlbumSource, logical []*logicalAlbumSource, specs []library.OfflineTrackSpec) library.AlbumWarmPlan {
	plan := library.AlbumWarmPlan{
		SourceKey:        primary.key,
		SourceRelease:    primary.release,
		SourceTier:       primary.tier,
		SourceVisibility: primary.visibility,
		InfoHash:         primary.infoHash,
		Mixed:            false,
		Targets:          make(map[string]library.AlbumWarmTarget, len(specs)),
	}
	unmatched := make([]string, 0, len(specs))
	for _, spec := range specs {
		cand, ok := primary.candidates[spec.TrackKey]
		if !ok || !albumCandidateOpenable(cand) {
			unmatched = append(unmatched, spec.TrackKey)
			continue
		}
		plan.Targets[spec.TrackKey] = p.albumWarmTarget(primary.key, spec.TrackKey, cand)
	}
	if len(unmatched) > 0 {
		secondary, covered := bestSecondaryLogicalSource(logical, primary, unmatched)
		if secondary != nil && covered > 0 {
			remaining := make([]string, 0, len(unmatched))
			added := 0
			for _, trackKey := range unmatched {
				cand, ok := secondary.candidates[trackKey]
				if !ok || !albumCandidateOpenable(cand) {
					remaining = append(remaining, trackKey)
					continue
				}
				plan.Targets[trackKey] = p.albumWarmTarget(secondary.key, trackKey, cand)
				added++
			}
			if added > 0 {
				plan.Mixed = true
				unmatched = remaining
			}
		}
	}
	plan.Unmatched = unmatched
	return plan
}

func (p *albumCacheSourcePlanner) isTrustedStreamURL(raw string) bool {
	if p != nil && p.resolve.isTrustedURL != nil {
		return p.resolve.isTrustedURL(raw)
	}
	return library.IsLoopbackStreamURL(raw)
}

func (p *albumCacheSourcePlanner) albumWarmTarget(sourceKey, trackKey string, cand resolvers.StreamCandidate) library.AlbumWarmTarget {
	snapshot := cloneStreamCandidate(cand)
	return library.AlbumWarmTarget{
		TrackKey:  trackKey,
		SourceKey: sourceKey,
		InfoHash:  albumCandidatePrimaryHash(snapshot),
		Open: func(ctx context.Context, spec library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
			urlStr, err := p.resolve.open(ctx, snapshot, spec)
			if err != nil {
				return nil, err
			}
			urlStr = strings.TrimSpace(urlStr)
			if urlStr != "" && !p.isTrustedStreamURL(urlStr) {
				return nil, library.ErrOfflineUnsafeURL
			}
			return &library.OfflineResolvedSource{StreamURL: urlStr, FileIndex: -1}, nil
		},
		Pin: func(ctx context.Context, spec library.OfflineTrackSpec, scopeType, scopeID string) (*library.OfflineLibraryItem, error) {
			if p.resolve.pin == nil {
				return nil, library.ErrOfflineLibraryUnavailable
			}
			return p.resolve.pin(ctx, snapshot, spec, scopeType, scopeID)
		},
	}
}

// logicalAlbumSource is one coherent logical album source: the external plane is keyed by
// canonical hash, while the group plane merges per-file Tier 1-3 sources by GroupID and
// visibility (the resolver groups those per file, see C10 in the plan).
type logicalAlbumSource struct {
	key          string
	tier         int
	visibility   string
	groupID      string
	providerKind string
	externalID   string
	release      string
	seeders      int
	infoHash     string
	infoHashV2   string
	hashes       map[string]struct{}
	candidates   map[string]resolvers.StreamCandidate
	coverage     int
	downloadable bool
	rank         int
}

func buildLogicalAlbumSources(result resolvers.AlbumSourcesResult, hint library.AlbumSourceHint) []*logicalAlbumSource {
	byKey := map[string]*logicalAlbumSource{}
	order := make([]*logicalAlbumSource, 0, len(result.Sources))
	newLogical := func(key string, src resolvers.AlbumSource) *logicalAlbumSource {
		return &logicalAlbumSource{
			key:          key,
			tier:         src.Tier,
			visibility:   strings.ToUpper(strings.TrimSpace(src.Visibility)),
			groupID:      strings.TrimSpace(src.GroupID),
			providerKind: strings.TrimSpace(src.ProviderKind),
			externalID:   firstNonEmpty(src.YouTubeAlbumID, src.YouTubeVideoID, src.ArchiveIdentifier),
			release:      firstNonEmpty(src.ReleaseTitle, src.GroupName),
			seeders:      src.Seeders,
			hashes:       map[string]struct{}{},
			candidates:   map[string]resolvers.StreamCandidate{},
			downloadable: true,
			rank:         len(order),
		}
	}
	for _, src := range result.Sources {
		if !src.Downloadable {
			continue
		}
		if src.Tier >= resolvers.TierExternal {
			hash := albumExternalSourceHash(src)
			key := "external:" + hash
			if hash == "" {
				key = "external:src:" + strings.TrimSpace(src.SourceID)
			}
			logical := byKey[key]
			if logical == nil {
				logical = newLogical(key, src)
				byKey[key] = logical
				order = append(order, logical)
			}
			if v := normalizeAlbumSourceHash(src.InfoHash); v != "" {
				logical.hashes[v] = struct{}{}
				if logical.infoHash == "" {
					logical.infoHash = v
				}
			}
			if v := normalizeAlbumSourceHash(src.InfoHashV2); v != "" {
				logical.hashes[v] = struct{}{}
				if logical.infoHashV2 == "" {
					logical.infoHashV2 = v
				}
			}
			if hash != "" {
				logical.hashes[hash] = struct{}{}
			}
			for trackKey, cand := range src.TrackCandidates {
				if _, exists := logical.candidates[trackKey]; exists {
					continue
				}
				logical.candidates[trackKey] = cand
			}
			if src.MatchedTracks > logical.coverage {
				logical.coverage = src.MatchedTracks
			}
			if src.Seeders > logical.seeders {
				logical.seeders = src.Seeders
			}
			if src.Tier > 0 && (logical.tier <= 0 || src.Tier < logical.tier) {
				logical.tier = src.Tier
			}
			if logical.visibility == "" {
				logical.visibility = strings.ToUpper(strings.TrimSpace(src.Visibility))
			}
			if logical.release == "" {
				logical.release = firstNonEmpty(src.ReleaseTitle, src.GroupName)
			}
			continue
		}
		groupID := strings.TrimSpace(src.GroupID)
		visibility := strings.ToUpper(strings.TrimSpace(src.Visibility))
		if visibility == "" {
			visibility = "UNKNOWN"
		}
		key := "group:" + strings.ToLower(groupID) + "|" + visibility
		if groupID == "" {
			key = "group:src:" + strings.TrimSpace(src.SourceID)
		}
		logical := byKey[key]
		if logical == nil {
			logical = newLogical(key, src)
			byKey[key] = logical
			order = append(order, logical)
		}
		if logical.groupID == "" {
			logical.groupID = groupID
		}
		if logical.visibility == "" {
			logical.visibility = visibility
		}
		if logical.release == "" {
			logical.release = firstNonEmpty(src.ReleaseTitle, src.GroupName)
		} else if hint.ReleaseTitle != "" && normalizeAlbumSourceText(logical.release) != normalizeAlbumSourceText(hint.ReleaseTitle) {
			// Prefer a release label that matches the captured hint when one exists.
			if candidate := firstNonEmpty(src.ReleaseTitle, src.GroupName); candidate != "" && normalizeAlbumSourceText(candidate) == normalizeAlbumSourceText(hint.ReleaseTitle) {
				logical.release = candidate
			}
		}
		if src.Seeders > logical.seeders {
			logical.seeders = src.Seeders
		}
		if src.Tier > 0 && (logical.tier <= 0 || src.Tier < logical.tier) {
			logical.tier = src.Tier
		}
		for trackKey, cand := range src.TrackCandidates {
			mergeLogicalGroupCandidate(logical, trackKey, cand, hint)
		}
	}
	for _, logical := range order {
		if logical.tier < resolvers.TierExternal {
			logical.coverage = len(logical.candidates)
		}
		if logical.infoHash == "" {
			logical.infoHash = firstLogicalCandidateHash(logical)
		}
		if logical.infoHashV2 == "" {
			logical.infoHashV2 = firstLogicalCandidateHashV2(logical)
		}
		if logical.release == "" {
			logical.release = logical.key
		}
	}
	return order
}

func mergeLogicalGroupCandidate(logical *logicalAlbumSource, trackKey string, cand resolvers.StreamCandidate, hint library.AlbumSourceHint) {
	for _, hash := range []string{normalizeAlbumSourceHash(cand.InfoHash), normalizeAlbumSourceHash(cand.InfoHashV2Hex)} {
		if hash != "" {
			logical.hashes[hash] = struct{}{}
		}
	}
	existing, exists := logical.candidates[trackKey]
	if !exists {
		logical.candidates[trackKey] = cand
		return
	}
	// A group can host more than one rip of the same album: prefer the per-track
	// candidate whose hash matches the captured hint, otherwise keep the first one.
	if !albumCandidateMatchesHintHash(existing, hint) && albumCandidateMatchesHintHash(cand, hint) {
		logical.candidates[trackKey] = cand
	}
}

func firstLogicalCandidateHash(logical *logicalAlbumSource) string {
	if logical == nil || len(logical.candidates) == 0 {
		return ""
	}
	keys := make([]string, 0, len(logical.candidates))
	for key := range logical.candidates {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if hash := normalizeAlbumSourceHash(logical.candidates[key].InfoHash); hash != "" {
			return hash
		}
	}
	return ""
}

func firstLogicalCandidateHashV2(logical *logicalAlbumSource) string {
	if logical == nil || len(logical.candidates) == 0 {
		return ""
	}
	keys := make([]string, 0, len(logical.candidates))
	for key := range logical.candidates {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if hash := normalizeAlbumSourceHash(logical.candidates[key].InfoHashV2Hex); hash != "" {
			return hash
		}
	}
	return ""
}

func selectLogicalAlbumSource(logical []*logicalAlbumSource, hint library.AlbumSourceHint, totalTracks int) (*logicalAlbumSource, bool) {
	if totalTracks < 1 {
		totalTracks = 1
	}
	candidates := make([]*logicalAlbumSource, 0, len(logical))
	for _, source := range logical {
		if source.downloadable {
			candidates = append(candidates, source)
		}
	}
	if len(candidates) == 0 {
		return nil, false
	}
	best := candidates[0]
	bestScore := albumSourceHintScore(best, hint, totalTracks)
	for _, source := range candidates[1:] {
		score := albumSourceHintScore(source, hint, totalTracks)
		if score > bestScore || (score == bestScore && logicalSourcePreferred(source, best)) {
			best = source
			bestScore = score
		}
	}
	if bestScore >= 20 || albumSourceMatchesHintHash(best, hint) {
		return best, true
	}
	// No identity matched: fall back to the downloadable source with the best coverage.
	fallback := candidates[0]
	for _, source := range candidates[1:] {
		if source.coverage > fallback.coverage || (source.coverage == fallback.coverage && logicalSourcePreferred(source, fallback)) {
			fallback = source
		}
	}
	return fallback, true
}

func albumSourceHintScore(source *logicalAlbumSource, hint library.AlbumSourceHint, totalTracks int) int {
	score := 0
	if albumSourceMatchesHintHash(source, hint) {
		score += 100
	}
	if hint.ExternalID != "" && source.externalID != "" && strings.EqualFold(strings.TrimSpace(hint.ExternalID), strings.TrimSpace(source.externalID)) {
		score += 100
	}
	if hint.GroupID != "" && strings.EqualFold(strings.TrimSpace(hint.GroupID), source.groupID) {
		score += 20
	}
	if hint.ReleaseTitle != "" && normalizeAlbumSourceText(hint.ReleaseTitle) == normalizeAlbumSourceText(source.release) {
		score += 15
	}
	if hint.PiecesRoot != "" && albumSourceHasPiecesRoot(source, hint.PiecesRoot) {
		score += 30
	}
	coverage := 0
	if totalTracks > 0 {
		coverage = source.coverage * 10 / totalTracks
	}
	if coverage > 10 {
		coverage = 10
	}
	if coverage > 0 {
		score += coverage
	}
	return score
}

func albumSourceMatchesHintHash(source *logicalAlbumSource, hint library.AlbumSourceHint) bool {
	if source == nil {
		return false
	}
	for _, hash := range hintSourceHashes(hint) {
		if _, ok := source.hashes[hash]; ok {
			return true
		}
	}
	return false
}

func albumSourceHasPiecesRoot(source *logicalAlbumSource, piecesRoot string) bool {
	root := strings.ToLower(strings.TrimSpace(piecesRoot))
	if root == "" || source == nil {
		return false
	}
	for _, cand := range source.candidates {
		if strings.EqualFold(strings.TrimSpace(cand.PiecesRoot), root) {
			return true
		}
	}
	return false
}

func logicalSourcePreferred(a, b *logicalAlbumSource) bool {
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if a.seeders != b.seeders {
		return a.seeders > b.seeders
	}
	return a.rank < b.rank
}

func bestSecondaryLogicalSource(logical []*logicalAlbumSource, primary *logicalAlbumSource, unmatched []string) (*logicalAlbumSource, int) {
	var best *logicalAlbumSource
	bestCount := 0
	for _, source := range logical {
		if source == primary || !source.downloadable {
			continue
		}
		count := 0
		for _, trackKey := range unmatched {
			if cand, ok := source.candidates[trackKey]; ok && albumCandidateOpenable(cand) {
				count++
			}
		}
		if count > bestCount || (count == bestCount && count > 0 && logicalSourcePreferred(source, best)) {
			best = source
			bestCount = count
		}
	}
	return best, bestCount
}

func albumCandidateOpenable(cand resolvers.StreamCandidate) bool {
	return strings.TrimSpace(cand.StreamURL) != "" ||
		strings.TrimSpace(cand.InfoHash) != "" ||
		strings.TrimSpace(cand.InfoHashV2Hex) != "" ||
		strings.TrimSpace(cand.MagnetURI) != "" ||
		strings.TrimSpace(cand.HTTPSURL) != "" ||
		strings.TrimSpace(cand.YouTubeVideoID) != "" ||
		strings.TrimSpace(cand.ArchiveIdentifier) != ""
}

func albumCandidatePrimaryHash(cand resolvers.StreamCandidate) string {
	if hash := normalizeAlbumSourceHash(cand.InfoHash); hash != "" {
		return hash
	}
	return normalizeAlbumSourceHash(cand.InfoHashV2Hex)
}

func albumCandidateMatchesHintHash(cand resolvers.StreamCandidate, hint library.AlbumSourceHint) bool {
	hashes := []string{normalizeAlbumSourceHash(cand.InfoHash), normalizeAlbumSourceHash(cand.InfoHashV2Hex)}
	for _, hash := range hashes {
		if hash == "" {
			continue
		}
		for _, want := range hintSourceHashes(hint) {
			if hash == want {
				return true
			}
		}
	}
	return false
}

func hintSourceHashes(hint library.AlbumSourceHint) []string {
	out := make([]string, 0, 2)
	for _, raw := range []string{hint.InfoHash, hint.InfoHashV2} {
		if hash := normalizeAlbumSourceHash(raw); hash != "" {
			out = append(out, hash)
		}
	}
	return out
}

func albumExternalSourceHash(src resolvers.AlbumSource) string {
	if hash := normalizeAlbumSourceHash(src.InfoHashV2); hash != "" {
		return hash
	}
	return normalizeAlbumSourceHash(src.InfoHash)
}

func normalizeAlbumSourceHash(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func normalizeAlbumSourceText(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.ReplaceAll(value, "_", " ")
	for strings.Contains(value, "  ") {
		value = strings.ReplaceAll(value, "  ", " ")
	}
	return value
}

func normalizeAlbumWarmPlanSpecs(req library.AlbumWarmPlanRequest) []library.OfflineTrackSpec {
	out := make([]library.OfflineTrackSpec, 0, len(req.Tracks))
	seen := make(map[string]bool, len(req.Tracks))
	for _, spec := range req.Tracks {
		spec.TrackKey = strings.TrimSpace(spec.TrackKey)
		if spec.TrackKey == "" {
			spec.TrackKey = library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)
		}
		if spec.TrackKey == "" || spec.TrackKey == "track:|" || seen[spec.TrackKey] {
			continue
		}
		seen[spec.TrackKey] = true
		if strings.TrimSpace(spec.AlbumTitle) == "" {
			spec.AlbumTitle = req.AlbumTitle
		}
		if strings.TrimSpace(spec.ArtistName) == "" {
			spec.ArtistName = req.ArtistName
		}
		out = append(out, spec)
	}
	return out
}

func cloneStreamCandidate(cand resolvers.StreamCandidate) resolvers.StreamCandidate {
	out := cand
	if cand.Trackers != nil {
		out.Trackers = append([]string(nil), cand.Trackers...)
	}
	if cand.HTTPHeaders != nil {
		out.HTTPHeaders = make(map[string]string, len(cand.HTTPHeaders))
		for key, value := range cand.HTTPHeaders {
			out.HTTPHeaders[key] = value
		}
	}
	if cand.FileIndex != nil {
		index := *cand.FileIndex
		out.FileIndex = &index
	}
	return out
}

// albumCacheExternalAllowed is the pure external-provider gate for the background warm
// planner. It mirrors the album-warmup policy in warmup.go: external queries are only
// made when the daemon supports external streams, the network is not offline/metered,
// prefetch tier 4 is enabled and the fallback mode is "auto" (the "ask" mode never
// resolves external sources in the background).
func albumCacheExternalAllowed(daemonConnected, externalSupported, offline, metered, prefetchTier4 bool, fallbackMode string) bool {
	if !daemonConnected || !externalSupported || offline || metered || !prefetchTier4 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(fallbackMode), config.ExternalFallbackAuto)
}

// albumCacheIncludeExternal evaluates the external gate against the live router state.
func (r *Router) albumCacheIncludeExternal() bool {
	if r == nil {
		return false
	}
	offline, metered := false, false
	if r.resolver != nil {
		offline, metered = r.resolver.NetworkSnapshot()
	}
	connected := r.daemonClient != nil && r.daemonClient.IsConnected()
	externalSupported := connected && r.daemonClient.SupportsExternalStreams()
	settings := config.Settings{}
	if r.settingsStore != nil {
		settings = r.settingsStore.Get()
	}
	return albumCacheExternalAllowed(connected, externalSupported, offline, metered,
		settings.Playback.PrefetchTier4, settings.Playback.ExternalFallbackMode)
}

// newAlbumCacheSourcePlanner wires the production planner used by the album cache worker.
// Resolutions reuse the shared album-source result cache read-only (the interactive
// handler remains the only writer) and every open goes through openerForCandidate with
// managed trackers disabled and trusted-origin validation.
func (r *Router) newAlbumCacheSourcePlanner(albumResolver *resolvers.AlbumSourceResolver, sessions *sourceSessionStore, streamResolver *resolvers.StreamResolver) *albumCacheSourcePlanner {
	return newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		pin: func(ctx context.Context, candidate resolvers.StreamCandidate, spec library.OfflineTrackSpec, scopeType, scopeID string) (*library.OfflineLibraryItem, error) {
			if candidate.Delivery == resolvers.DeliveryYouTubeMusic && strings.TrimSpace(candidate.YouTubeVideoID) != "" {
				return r.pinYouTubeAlbumCacheTrack(ctx, candidate, spec, scopeType, scopeID)
			}
			full, err := r.openerForCandidate(streamResolver, candidate, spec)(ctx, spec)
			if err != nil || full == nil {
				return nil, library.ErrOfflineLibraryUnavailable
			}
			item, pinErr := newDaemonLibraryPinner(r.daemonClient).PinOfflineTrack(ctx, spec, *full, library.PinKindAutoCache, scopeType, scopeID)
			if r.isRemoteMirrorMode() && r.mirrorMgr != nil {
				if pinErr != nil && !errors.Is(pinErr, library.ErrOfflineLibraryUnavailable) {
					return nil, pinErr
				}
				return r.materializeAlbumCacheMirrorTrack(ctx, spec, *full, item, scopeType, scopeID)
			}
			return item, pinErr
		},
		resolve: func(ctx context.Context, albumKey, albumMBID, albumTitle, artistName string, tracks []metadata.TrackMeta, includeExternal bool) (resolvers.AlbumSourcesResult, error) {
			res, _, err := resolveAlbumSourcesForCache(ctx, albumResolver, sessions, albumKey, albumTitle, artistName, tracks, includeExternal, false, false, r.sourceBudgets())
			return res, err
		},
		open: func(ctx context.Context, candidate resolvers.StreamCandidate, spec library.OfflineTrackSpec) (string, error) {
			opened, err := r.openerForCandidate(streamResolver, candidate, spec)(ctx, spec)
			if err != nil {
				return "", err
			}
			if opened == nil {
				return "", library.ErrOfflineNoSource
			}
			urlStr := strings.TrimSpace(opened.StreamURL)
			if urlStr != "" && !r.isTrustedStreamURL(urlStr) {
				return "", library.ErrOfflineUnsafeURL
			}
			return urlStr, nil
		},
		includeExternal: r.albumCacheIncludeExternal,
		isTrustedURL:    r.isTrustedStreamURL,
		logger:          r.logger,
	})
}

func (r *Router) materializeAlbumCacheMirrorTrack(
	ctx context.Context,
	spec library.OfflineTrackSpec,
	full library.OfflineResolvedSource,
	daemonItem *library.OfflineLibraryItem,
	scopeType, scopeID string,
) (*library.OfflineLibraryItem, error) {
	if r == nil || r.mirrorMgr == nil {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	if !r.mirrorMgr.Enabled() {
		return nil, library.ErrMirrorDisabled
	}

	var (
		daemonPinID string
		contentID   string
		relPath     string
		expectedSz  = int64(full.SizeBytes)
		artist      = spec.ArtistName
		album       = spec.AlbumTitle
		title       = spec.Title
		trackNo     int
	)
	if daemonItem != nil {
		daemonPinID = daemonItem.PinID
		contentID = daemonItem.ContentID
		relPath = daemonItem.RelPath
		if daemonItem.SizeBytes > 0 {
			expectedSz = daemonItem.SizeBytes
		}
		if strings.TrimSpace(daemonItem.Artist) != "" {
			artist = daemonItem.Artist
		}
		if strings.TrimSpace(daemonItem.Album) != "" {
			album = daemonItem.Album
		}
		if strings.TrimSpace(daemonItem.Title) != "" {
			title = daemonItem.Title
		}
		if daemonItem.TrackNo > 0 {
			trackNo = daemonItem.TrackNo
		}
	}

	tk := canonicalSpecKey(spec)
	var existingPin library.OfflinePin
	var hasExisting bool
	if r.offlineStore != nil {
		existingPin, hasExisting, _ = r.offlineStore.GetPin(ctx, scopeType, scopeID, tk)
	}

	matItem, _, err := r.mirrorMgr.Materialize(ctx, library.MirrorMaterializeRequest{
		ContentID:     contentID,
		RelPath:       relPath,
		StreamURL:     full.StreamURL,
		ExpectedBytes: expectedSz,
		PinKind:       library.PinKindAutoCache,
		ScopeType:     scopeType,
		ScopeID:       scopeID,
		TrackKey:      tk,
		PinID:         existingPin.PinID,
		DaemonPinID:   daemonPinID,
		PiecesRoot:    full.PiecesRoot,
		Artist:        artist,
		Album:         album,
		Title:         title,
		TrackNo:       trackNo,
		Ext:           inferAlbumCacheAudioExt(full.FileName, full.StreamURL),
	})
	if err != nil {
		return nil, err
	}

	if r.offlineStore != nil {
		if hasExisting && existingPin.Status == library.OfflineStatusPinned && existingPin.PinKind == library.PinKindDeliberate {
			_ = r.offlineStore.SetPinLibrary(ctx, existingPin.PinID, daemonPinID, matItem.ContentID, matItem.RelPath, matItem.LocalPath, matItem.SizeBytes)
		} else {
			prov := library.ProvenanceForOfflineSource(&full)
			if prov == (library.OfflinePinProvenance{}) && daemonItem != nil {
				prov = library.NormalizeOfflineProvenance(library.OfflinePinProvenance{
					ProviderKind: daemonItem.ProviderKind, ProviderName: daemonItem.ProviderName,
					Delivery: daemonItem.Delivery, DebridProvider: daemonItem.DebridProviderName,
					ReleaseTitle: daemonItem.ReleaseTitle, GroupName: daemonItem.GroupName,
				})
			}
			quality := library.QualityForOfflineSource(&full)
			if daemonItem != nil {
				quality = library.MergeOfflineAudioQuality(quality, library.OfflineAudioQuality{
					Codec: daemonItem.Codec, BitrateKbps: daemonItem.BitrateKbps,
					SampleRateHz: daemonItem.SampleRateHz, BitDepth: daemonItem.BitDepth,
					Channels: daemonItem.Channels,
				})
			}
			quality = library.MergeOfflineAudioQuality(quality, library.ProbeAudioFile(matItem.LocalPath))
			_, _ = r.offlineStore.UpsertPin(ctx, library.OfflinePin{
				ScopeType:            scopeType,
				ScopeID:              scopeID,
				TrackKey:             tk,
				RecordingMBID:        spec.RecordingMBID,
				Title:                firstNonEmpty(title, spec.Title),
				Artist:               firstNonEmpty(artist, spec.ArtistName),
				Album:                firstNonEmpty(album, spec.AlbumTitle),
				GroupID:              full.GroupID,
				PiecesRoot:           full.PiecesRoot,
				LocalPath:            matItem.LocalPath,
				RootPath:             matItem.MirrorRoot,
				SizeBytes:            matItem.SizeBytes,
				Status:               library.OfflineStatusPinned,
				PinKind:              library.PinKindAutoCache,
				DaemonPinID:          daemonPinID,
				ContentID:            matItem.ContentID,
				RelPath:              matItem.RelPath,
				LibraryState:         "present",
				OriginProviderKind:   prov.ProviderKind,
				OriginProviderName:   prov.ProviderName,
				OriginDelivery:       prov.Delivery,
				OriginDebridProvider: prov.DebridProvider,
				OriginSourceLabel:    prov.SourceLabel,
				OriginReleaseTitle:   prov.ReleaseTitle,
				OriginGroupName:      prov.GroupName,
				OriginInfoHash:       prov.InfoHash,
				Codec:                quality.Codec,
				BitrateKbps:          quality.BitrateKbps,
				SampleRateHz:         quality.SampleRateHz,
				BitDepth:             quality.BitDepth,
				Channels:             quality.Channels,
			})
		}
	}

	return &library.OfflineLibraryItem{
		PinID:        daemonPinID,
		ContentID:    matItem.ContentID,
		AbsPath:      matItem.LocalPath,
		RelPath:      matItem.RelPath,
		State:        "present",
		SizeBytes:    matItem.SizeBytes,
		Artist:       matItem.Artist,
		Album:        matItem.Album,
		Title:        matItem.Title,
		RemoteDaemon: true,
	}, nil
}

func inferAlbumCacheAudioExt(fileName, streamURL string) string {
	for _, candidate := range []string{strings.TrimSpace(fileName), strings.TrimSpace(streamURL)} {
		if candidate == "" {
			continue
		}
		if parsed, err := url.Parse(candidate); err == nil && parsed.Path != "" {
			candidate = parsed.Path
		}
		if ext := strings.ToLower(path.Ext(candidate)); ext != "" && len(ext) <= 8 {
			return ext
		}
	}
	return ".audio"
}
