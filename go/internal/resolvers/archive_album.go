package resolvers

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 92: album-level Internet Archive resolution.
//
// ResolveArchiveAlbumSources mirrors the proven YouTube Music album pass
// (ResolveYouTubeAlbumSources): a few targeted album queries, a bounded set of
// item fetches, then one full-tracklist match per item so an Archive.org album
// competes on true coverage (15/15) instead of the legacy 3-representative
// track path that was starved behind Torznab's shared call budget.
const (
	archiveAlbumMaxQueries     = 3
	archiveAlbumTargetItems    = 6
	archiveAlbumMaxItems       = 6
	archiveAlbumItemConcurrent = 3
	archiveAlbumMaxSources     = 3
	archiveAlbumSearchLimit    = 8
)

var reCrypticArchiveStem = regexp.MustCompile(`(?i)^(?:(?:cd|disc|disk)\s*[\s_.-]*\d{1,2}[\s_.-]*)?(?:track|tr|faixa|canción|cancion)?[\s_.-]*\d{0,3}[\s_.-]*$`)

// ResolveArchiveAlbumSources queries Core M20's archive.org provider for an
// album release and maps the full album tracklist onto each candidate item.
// It never talks to archive.org directly and never embeds upstream URLs: the
// returned candidates carry only the Archive identifier and file name, and
// playback opens Core's loopback proxy (DeliveryArchive).
//
// Degradation: a daemon without Core M20 archive support is a normal
// capability gap and returns (nil, nil), never a provider error.
func ResolveArchiveAlbumSources(
	ctx context.Context,
	bridge ArchiveBridge,
	artistName string,
	albumTitle string,
	tracks []metadata.TrackMeta,
	qualityProfile string,
) ([]AlbumSource, error) {
	if bridge == nil || !bridge.SupportsArchive() {
		// Older daemons are a normal capability gap, not a provider error.
		return nil, nil
	}
	artist := strings.TrimSpace(artistName)
	album := strings.TrimSpace(albumTitle)
	if len(tracks) == 0 {
		return nil, nil
	}
	if artist == "" {
		artist = strings.TrimSpace(tracks[0].ArtistName)
	}
	if album == "" {
		album = strings.TrimSpace(tracks[0].AlbumTitle)
	}
	queries := archiveAlbumQueries(artist, album)
	if len(queries) == 0 {
		return nil, nil
	}

	// At most 3 targeted album queries; stop as soon as 6 distinct clean
	// candidate items have been found.
	seen := make(map[string]bool)
	items := make([]*pbv1.ArchiveSearchItem, 0, archiveAlbumTargetItems)
	var lastErr error
	for _, query := range queries {
		if len(items) >= archiveAlbumTargetItems || ctx.Err() != nil {
			break
		}
		page, err := bridge.SearchArchive(ctx, &pbv1.SearchArchiveRequest{Query: query, Limit: archiveAlbumSearchLimit})
		if err != nil {
			if status.Code(err) == codes.FailedPrecondition {
				return nil, nil
			}
			lastErr = err
			continue
		}
		for _, item := range page.GetItems() {
			if item == nil || item.GetIdentifier() == "" || seen[item.GetIdentifier()] {
				continue
			}
			if item.GetRestricted() || item.GetDark() {
				continue
			}
			seen[item.GetIdentifier()] = true
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		if lastErr != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("archive album search: %w", lastErr)
		}
		return nil, nil
	}
	if len(items) > archiveAlbumMaxItems {
		items = items[:archiveAlbumMaxItems]
	}

	// Fetch up to 6 candidate items in parallel with bounded concurrency 3.
	responses := make([]*pbv1.GetArchiveItemResponse, len(items))
	sem := make(chan struct{}, archiveAlbumItemConcurrent)
	var wg sync.WaitGroup
	for i, item := range items {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(slot int, id string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			resp, err := bridge.GetArchiveItem(ctx, id)
			if err != nil || resp == nil {
				return
			}
			responses[slot] = resp
		}(i, item.GetIdentifier())
	}
	wg.Wait()

	type scoredItem struct {
		src   AlbumSource
		score float64
	}
	scored := make([]scoredItem, 0, len(responses))
	for _, resp := range responses {
		if resp == nil || ctx.Err() != nil {
			continue
		}
		if resp.GetItem().GetRestricted() || resp.GetItem().GetDark() {
			continue
		}
		src, score, ok := buildArchiveAlbumSource(resp, artist, album, tracks, qualityProfile)
		if !ok {
			continue
		}
		scored = append(scored, scoredItem{src: src, score: score})
	}
	if len(scored) == 0 {
		return nil, nil
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].src.MatchedTracks != scored[j].src.MatchedTracks {
			return scored[i].src.MatchedTracks > scored[j].src.MatchedTracks
		}
		if scored[i].src.Percent != scored[j].src.Percent {
			return scored[i].src.Percent > scored[j].src.Percent
		}
		return scored[i].score > scored[j].score
	})
	out := make([]AlbumSource, 0, min(len(scored), archiveAlbumMaxSources))
	for _, s := range scored {
		out = append(out, s.src)
		if len(out) >= archiveAlbumMaxSources {
			break
		}
	}
	return out, nil
}

// archiveAlbumQueries builds at most 3 targeted album queries in decreasing
// precision order: creator-scoped, mediatype-scoped, then the broad
// artist+album fallback for items whose title combines both.
func archiveAlbumQueries(artist, album string) []string {
	var out []string
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		for _, existing := range out {
			if existing == q {
				return
			}
		}
		out = append(out, q)
	}
	if album != "" {
		if artist != "" {
			add(`title:"` + archiveQueryQuote(album) + `" AND creator:"` + archiveQueryQuote(artist) + `" AND mediatype:audio`)
		}
		add(`title:"` + archiveQueryQuote(album) + `" AND mediatype:audio`)
	}
	if artist != "" && album != "" {
		add(artist + " " + album)
	}
	return out
}

// archiveAlbumFile is one deduplicated, playable Archive file prepared for
// tracklist matching.
type archiveAlbumFile struct {
	file     *pbv1.ArchiveFile
	codec    string
	matchPat string
}

// buildArchiveAlbumSource matches one Archive item against the full album
// tracklist and assembles a ready AlbumSource. ok is false when nothing
// matched or the item is an unrelated/tribute/live decoy.
func buildArchiveAlbumSource(
	resp *pbv1.GetArchiveItemResponse,
	artist, album string,
	tracks []metadata.TrackMeta,
	qualityProfile string,
) (AlbumSource, float64, bool) {
	item := resp.GetItem()
	identifier := strings.TrimSpace(item.GetIdentifier())
	if identifier == "" {
		return AlbumSource{}, 0, false
	}
	itemTitle := strings.TrimSpace(item.GetTitle())

	// Unrelated live/tribute/compilation decoys are rejected unless the
	// requested album itself is one of those.
	wantLiveOrComp := reLiveOrCompFolder.MatchString(album)
	if !wantLiveOrComp {
		if reLiveOrCompFolder.MatchString(itemTitle) || strings.Contains(strings.ToLower(itemTitle), "tribute") {
			return AlbumSource{}, 0, false
		}
	}
	if !archiveArtistCompatible(artist, item.GetCreator(), itemTitle) {
		return AlbumSource{}, 0, false
	}

	files := dedupeArchiveAlbumFiles(resp.GetFiles(), qualityProfile)
	if len(files) == 0 {
		return AlbumSource{}, 0, false
	}

	// Synthesize matchable torrent-style file entries from the Archive
	// metadata: ID3 track/disc numbers order the files and the ID3 title
	// replaces cryptic names like "01.flac" or "track01.mp3".
	protoFiles := make([]*pbv1.ExternalTorrentFile, len(files))
	for i, af := range files {
		protoFiles[i] = &pbv1.ExternalTorrentFile{
			FileIndex: int32(i),
			Path:      af.matchPat,
			SizeBytes: af.file.GetSizeBytes(),
		}
	}
	outcome := MatchAlbumTracksWithTorrentName(protoFiles, artist, album, itemTitle, itemTitle, tracks, qualityProfile)

	trackCands := make(map[string]StreamCandidate, len(outcome.Matches))
	unmatched := make([]UnmatchedTrack, 0)
	for ti, match := range outcome.Matches {
		if ti < 0 || ti >= len(tracks) {
			continue
		}
		tr := tracks[ti]
		if match.FileIndex < 0 || int(match.FileIndex) >= len(files) {
			continue
		}
		af := files[match.FileIndex]
		// Lightweight Archive guards on top of the torrent matcher: the
		// file's own artist metadata and its ID3 duration must agree with
		// the requested recording.
		if !archiveArtistCompatible(firstNonEmpty(tr.ArtistName, artist), af.file.GetArtist(), af.matchPat) {
			continue
		}
		if _, ok := archiveDurationScore(tr.DurationMS, int64(af.file.GetDurationMs())); !ok {
			continue
		}
		trackCands[albumTrackKey(tr)] = archiveAlbumTrackCandidate(item, af)
	}

	total := len(tracks)
	for _, tr := range tracks {
		if _, ok := trackCands[albumTrackKey(tr)]; ok {
			continue
		}
		unmatched = append(unmatched, UnmatchedTrack{
			TrackKey: albumTrackKey(tr),
			Title:    tr.Title,
			Reason:   "not_in_archive_item",
		})
	}
	matched := len(trackCands)
	if matched == 0 {
		return AlbumSource{}, 0, false
	}
	// Album relevance gate: the item title must relate to the requested
	// album, or at least half the tracklist must have matched.
	albumRelated := archiveTokenOverlap(normalizeArchiveToken(album), normalizeArchiveToken(itemTitle)) ||
		albumFolderScore(album, itemTitle, artist) >= 25
	if !albumRelated && matched < (total+1)/2 {
		return AlbumSource{}, 0, false
	}

	percent := matched * 100 / max(total, 1)
	size := uint64(0)
	codecCounts := map[string]int{}
	for _, af := range files {
		if af.codec == "" {
			continue
		}
		codecCounts[af.codec]++
	}
	dominant := ""
	dominantN := 0
	for codec, n := range codecCounts {
		if n > dominantN || (n == dominantN && codec < dominant) {
			dominant, dominantN = codec, n
		}
	}
	for key := range trackCands {
		size += trackCands[key].SizeBytes
	}
	quality := "lossy"
	if isLosslessCodec(dominant) {
		quality = "lossless"
	}
	releaseTitle := itemTitle
	if releaseTitle == "" {
		releaseTitle = firstNonEmpty(album, "Internet Archive Album")
	}
	src := AlbumSource{
		SourceID:          "src_archive_" + identifier,
		SourceKey:         "external:archive:" + identifier,
		InspectState:      "ready",
		ReleaseTitle:      releaseTitle,
		Tier:              TierExternal,
		AvailabilityTier:  metadata.AvailabilityExternal,
		Visibility:        "PUBLIC_OPEN",
		ProviderID:        "archive_org",
		ProviderKind:      ProviderKindArchive,
		ProviderName:      "Internet Archive",
		ArchiveIdentifier: identifier,
		Delivery:          DeliveryArchive,
		Codec:             strings.ToUpper(dominant),
		Quality:           quality,
		SizeBytes:         size,
		MatchedTracks:     matched,
		TotalTracks:       total,
		Percent:           percent,
		CoverageComplete:  len(unmatched) == 0,
		UnmatchedCount:    len(unmatched),
		Unmatched:         truncateUnmatched(unmatched),
		Downloadable:      true,
		TrackCandidates:   trackCands,
	}
	score := float64(matched)*10 + float64(percent) + albumFolderScore(album, itemTitle, artist)
	return src, score, true
}

// archiveAlbumTrackCandidate maps one Archive file onto the same stream
// candidate shape the single-track ArchiveResolver produces, so openers and
// ranking treat both identically. No upstream URL ever leaves this type.
func archiveAlbumTrackCandidate(item *pbv1.ArchiveItem, af archiveAlbumFile) StreamCandidate {
	return StreamCandidate{
		CandidateID:       "archive:" + item.GetIdentifier() + ":" + url.PathEscape(af.file.GetName()),
		Tier:              TierExternal,
		AvailabilityTier:  metadata.AvailabilityExternal,
		Visibility:        "PUBLIC_OPEN",
		SourceLabel:       "Internet Archive",
		ProviderID:        "archive_org",
		ProviderKind:      ProviderKindArchive,
		ProviderName:      "Internet Archive",
		ProviderPriority:  40,
		Delivery:          DeliveryArchive,
		ReleaseTitle:      item.GetTitle(),
		FileName:          af.file.GetName(),
		MimeType:          af.file.GetMimeType(),
		Codec:             af.codec,
		SizeBytes:         af.file.GetSizeBytes(),
		Complete:          af.file.GetSeedable(),
		ArchiveIdentifier: item.GetIdentifier(),
		ArchiveFileName:   af.file.GetName(),
		ArchiveTransport:  "http_file",
		ArchiveSeedable:   af.file.GetSeedable(),
	}
}

// dedupeArchiveAlbumFiles keeps only playable, non-private, non-restricted
// audio files and collapses original vs derivative formats of the same
// logical track onto the best format for the quality profile: lossless
// originals under "highest", compact OPUS/OGG/MP3 under "balanced"/"fastest".
func dedupeArchiveAlbumFiles(raw []*pbv1.ArchiveFile, qualityProfile string) []archiveAlbumFile {
	groups := make(map[string]*archiveAlbumFile, len(raw))
	order := make([]string, 0, len(raw))
	for _, f := range raw {
		if f == nil || f.GetName() == "" {
			continue
		}
		if f.GetPrivate() || f.GetRestricted() {
			continue
		}
		if !isArchiveAudioFile(f.GetName(), f.GetFormat(), f.GetMimeType()) {
			continue
		}
		key := ""
		if orig := strings.TrimSpace(f.GetOriginal()); orig != "" {
			origBase := path.Base(strings.ReplaceAll(orig, "\\", "/"))
			key = normalizeArchiveToken(strings.TrimSuffix(origBase, path.Ext(origBase)))
		}
		if key == "" {
			base := path.Base(strings.ReplaceAll(f.GetName(), "\\", "/"))
			key = normalizeArchiveToken(strings.TrimSuffix(base, path.Ext(base)))
		}
		if key == "" {
			key = normalizeArchiveToken(f.GetName())
		}
		if key == "" {
			continue
		}
		af := &archiveAlbumFile{
			file:     f,
			codec:    archiveCodec(f.GetFormat(), f.GetName()),
			matchPat: archiveAlbumMatchPath(f),
		}
		if cur, ok := groups[key]; !ok {
			groups[key] = af
			order = append(order, key)
		} else if archiveAlbumFormatRank(af, qualityProfile) > archiveAlbumFormatRank(cur, qualityProfile) {
			groups[key] = af
		}
	}
	out := make([]archiveAlbumFile, 0, len(order))
	for _, key := range order {
		out = append(out, *groups[key])
	}
	return out
}

// archiveAlbumFormatRank scores one file format against the quality profile.
// Higher wins inside the same logical-track group.
func archiveAlbumFormatRank(af *archiveAlbumFile, qualityProfile string) int {
	isOriginal := strings.EqualFold(strings.TrimSpace(af.file.GetSource()), "original")
	codec := af.codec
	lossless := codec == "flac" || codec == "alac" || codec == "wav" || codec == "aiff" || codec == "pcm" || codec == "ape" || codec == "wv"
	if normalizeQuality(qualityProfile) == QualityLossless { // "highest"
		switch {
		case isOriginal && lossless:
			return 100
		case lossless:
			return 80
		case isOriginal:
			return 60
		case codec == "opus" || codec == "vorbis" || codec == "mp3" || codec == "aac" || codec == "m4a":
			return 40
		default:
			return 20
		}
	}
	// balanced / fastest prefer compact streaming formats.
	switch {
	case codec == "opus":
		return 100
	case codec == "vorbis":
		return 90
	case codec == "mp3" || codec == "aac" || codec == "m4a":
		return 80
	case lossless && !isOriginal:
		return 50
	case lossless:
		return 45
	default:
		return 20
	}
}

// archiveAlbumMatchPath builds the path the torrent matcher will score. The
// real file name is kept when it is informative; a cryptic stem
// ("01", "track01", "cd2_05") is replaced by an "NN - Title" form built from
// the ID3 track number and title so title and position matching both work.
func archiveAlbumMatchPath(f *pbv1.ArchiveFile) string {
	name := strings.ReplaceAll(strings.TrimSpace(f.GetName()), "\\", "/")
	base := path.Base(name)
	if base == "" || base == "." || base == "/" {
		return name
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	ext := path.Ext(base)
	title := strings.TrimSpace(f.GetTitle())
	dir := ""
	if disc := int(f.GetDiscNo()); disc > 1 {
		dir = fmt.Sprintf("CD%d/", disc)
	}
	if title == "" || !reCrypticArchiveStem.MatchString(stem) {
		if disc := int(f.GetDiscNo()); disc > 1 && !reFolderDisc.MatchString(path.Base(path.Dir(name))) {
			return dir + base
		}
		return name
	}
	prefix := ""
	if track := int(f.GetTrackNo()); track > 0 {
		prefix = fmt.Sprintf("%02d - ", track)
	}
	safeTitle := strings.TrimSpace(title)
	return dir + prefix + safeTitle + ext
}
