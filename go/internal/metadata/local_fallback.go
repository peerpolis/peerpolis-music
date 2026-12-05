package metadata

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// DaemonCatalogSource is the narrow interface required to read PeerPolis local/group
// audio FileEntry.tags from peerpolisd.
type DaemonCatalogSource interface {
	IsConnected() bool
	Status() daemon.DaemonStatus
	ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error)
	Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error)
}

// AvailabilityAnnotator annotates catalog tracks with PeerPolis availability tiers.
type AvailabilityAnnotator interface {
	AnnotateTracks(ctx context.Context, tracks []TrackMeta)
}

// PeerPolisLocalFallback implements LocalCatalogFallback using FileEntry.tags returned
// by peerpolisd's FTS5 search, synthesizing virtual Artist/Album/Track views for private
// or unreleased content absent from MusicBrainz.
type PeerPolisLocalFallback struct {
	source DaemonCatalogSource
}

// NewPeerPolisLocalFallback constructs a PeerPolis local tag fallback provider.
func NewPeerPolisLocalFallback(source DaemonCatalogSource) *PeerPolisLocalFallback {
	return &PeerPolisLocalFallback{source: source}
}

func (p *PeerPolisLocalFallback) SearchLocal(ctx context.Context, query string, limit int) (SearchResults, error) {
	out := SearchResults{
		Query:   query,
		Tracks:  make([]TrackMeta, 0),
		Artists: make([]ArtistSummary, 0),
		Albums:  make([]AlbumMeta, 0),
	}
	if p == nil || p.source == nil || !p.source.IsConnected() {
		return out, nil
	}
	if limit <= 0 {
		limit = 20
	}

	hits, err := p.source.Search(ctx, &pbv1.SearchRequest{
		Query:          strings.TrimSpace(query),
		MimeTypePrefix: "audio/",
		Limit:          uint32(limit * 3),
	})
	if err != nil || len(hits) == 0 {
		return out, err
	}

	groupTiers := p.groupTierMap(ctx)
	localUserID := p.source.Status().UserID

	artistSeen := make(map[string]struct{})
	albumMap := make(map[string]*AlbumMeta)
	trackSeen := make(map[string]struct{})

	for _, hit := range hits {
		tr, artistName, albumTitle := hitToTrackMeta(hit, groupTiers, localUserID)
		if tr.Title == "" {
			continue
		}
		if _, dup := trackSeen[tr.RecordingMBID]; !dup {
			trackSeen[tr.RecordingMBID] = struct{}{}
			if len(out.Tracks) < limit {
				out.Tracks = append(out.Tracks, tr)
			}
		}

		if artistName != "" && tr.ArtistMBID != "" {
			if _, dup := artistSeen[tr.ArtistMBID]; !dup && len(out.Artists) < limit {
				artistSeen[tr.ArtistMBID] = struct{}{}
				out.Artists = append(out.Artists, ArtistSummary{
					MBID:           tr.ArtistMBID,
					Name:           artistName,
					Disambiguation: "PeerPolis Local / Group",
					AccentHex:      DefaultAccentHex,
				})
			}
		}

		if albumTitle != "" && tr.AlbumMBID != "" {
			alb, exists := albumMap[tr.AlbumMBID]
			if !exists {
				alb = &AlbumMeta{
					ReleaseGroupMBID: tr.AlbumMBID,
					Title:            albumTitle,
					ArtistMBID:       tr.ArtistMBID,
					ArtistName:       artistName,
					ReleaseType:      ReleaseTypeAlbum,
					AccentHex:        DefaultAccentHex,
				}
				albumMap[tr.AlbumMBID] = alb
			}
			alb.Tracks = append(alb.Tracks, tr)
			alb.TrackCount = len(alb.Tracks)
			alb.TotalDurationMS += tr.DurationMS
		}
	}

	for _, alb := range albumMap {
		if len(out.Albums) >= limit {
			break
		}
		out.Albums = append(out.Albums, *alb)
	}
	sort.Slice(out.Albums, func(i, j int) bool {
		return out.Albums[i].Title < out.Albums[j].Title
	})
	return out, nil
}

func (p *PeerPolisLocalFallback) GetLocalArtist(ctx context.Context, id string) (*ArtistMeta, error) {
	if p == nil || p.source == nil || !p.source.IsConnected() || !strings.HasPrefix(id, "local:artist:") {
		return nil, nil
	}
	slug := strings.TrimPrefix(id, "local:artist:")
	query := strings.ReplaceAll(slug, "-", " ")
	if decoded, ok := decodeLocalEntitySlug(slug); ok {
		query = decoded
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	hits, err := p.source.Search(ctx, &pbv1.SearchRequest{
		Query:          query,
		MimeTypePrefix: "audio/",
		Limit:          100,
	})
	if err != nil || len(hits) == 0 {
		return nil, err
	}

	groupTiers := p.groupTierMap(ctx)
	localUserID := p.source.Status().UserID

	var (
		artistName string
		genresSet  = make(map[string]struct{})
		tracks     = make([]TrackMeta, 0)
		albumMap   = make(map[string]*AlbumMeta)
	)
	for _, hit := range hits {
		tr, aName, albTitle := hitToTrackMeta(hit, groupTiers, localUserID)
		if tr.ArtistMBID != id {
			continue
		}
		if artistName == "" {
			artistName = aName
		}
		if g := strings.TrimSpace(hit.GetTags()["genre"]); g != "" {
			genresSet[g] = struct{}{}
		}
		tracks = append(tracks, tr)
		if albTitle != "" && tr.AlbumMBID != "" {
			alb, exists := albumMap[tr.AlbumMBID]
			if !exists {
				alb = &AlbumMeta{
					ReleaseGroupMBID: tr.AlbumMBID,
					Title:            albTitle,
					ArtistMBID:       id,
					ArtistName:       artistName,
					ReleaseType:      ReleaseTypeAlbum,
					AccentHex:        DefaultAccentHex,
				}
				albumMap[tr.AlbumMBID] = alb
			}
			alb.Tracks = append(alb.Tracks, tr)
			alb.TrackCount = len(alb.Tracks)
			alb.TotalDurationMS += tr.DurationMS
		}
	}
	if len(tracks) == 0 {
		return nil, nil
	}

	genres := make([]string, 0, len(genresSet))
	for g := range genresSet {
		genres = append(genres, g)
	}
	sort.Strings(genres)

	albums := make([]AlbumMeta, 0, len(albumMap))
	for _, alb := range albumMap {
		albums = append(albums, *alb)
	}
	sort.Slice(albums, func(i, j int) bool { return albums[i].Title < albums[j].Title })

	return &ArtistMeta{
		MBID:           id,
		Name:           artistName,
		Disambiguation: "Synthesized from PeerPolis group tags",
		Genres:         genres,
		AccentHex:      DefaultAccentHex,
		PopularTracks:  tracks,
		Albums:         albums,
	}, nil
}

func (p *PeerPolisLocalFallback) GetLocalAlbum(ctx context.Context, id string) (*AlbumMeta, error) {
	if p == nil || p.source == nil || !p.source.IsConnected() || !strings.HasPrefix(id, "local:album:") {
		return nil, nil
	}
	parts := strings.SplitN(strings.TrimPrefix(id, "local:album:"), ":", 2)
	titleSlug := parts[len(parts)-1]
	query := strings.ReplaceAll(titleSlug, "-", " ")
	if decoded, ok := decodeLocalEntitySlug(titleSlug); ok {
		query = decoded
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	hits, err := p.source.Search(ctx, &pbv1.SearchRequest{
		Query:          query,
		MimeTypePrefix: "audio/",
		Limit:          100,
	})
	if err != nil || len(hits) == 0 {
		return nil, err
	}

	groupTiers := p.groupTierMap(ctx)
	localUserID := p.source.Status().UserID

	var album *AlbumMeta
	for _, hit := range hits {
		tr, artistName, albumTitle := hitToTrackMeta(hit, groupTiers, localUserID)
		if tr.AlbumMBID != id {
			continue
		}
		if album == nil {
			album = &AlbumMeta{
				ReleaseGroupMBID: id,
				Title:            albumTitle,
				ArtistMBID:       tr.ArtistMBID,
				ArtistName:       artistName,
				ReleaseType:      ReleaseTypeAlbum,
				AccentHex:        DefaultAccentHex,
			}
		}
		album.Tracks = append(album.Tracks, tr)
		album.TotalDurationMS += tr.DurationMS
	}
	if album == nil {
		return nil, nil
	}

	sort.SliceStable(album.Tracks, func(i, j int) bool {
		if album.Tracks[i].DiscNumber != album.Tracks[j].DiscNumber {
			return album.Tracks[i].DiscNumber < album.Tracks[j].DiscNumber
		}
		if album.Tracks[i].TrackNumber != album.Tracks[j].TrackNumber {
			return album.Tracks[i].TrackNumber < album.Tracks[j].TrackNumber
		}
		return album.Tracks[i].Title < album.Tracks[j].Title
	})
	album.TrackCount = len(album.Tracks)
	return album, nil
}

func (p *PeerPolisLocalFallback) groupTierMap(ctx context.Context) map[string]pbv1.GroupTier {
	groups, err := p.source.ListGroups(ctx)
	out := make(map[string]pbv1.GroupTier, len(groups))
	if err != nil {
		return out
	}
	for _, g := range groups {
		if g != nil && g.GetGroupId() != "" {
			out[g.GetGroupId()] = g.GetTier()
		}
	}
	return out
}

func hitToTrackMeta(hit *pbv1.SearchHit, groupTiers map[string]pbv1.GroupTier, localUserID string) (TrackMeta, string, string) {
	if hit == nil {
		return TrackMeta{}, "", ""
	}
	tags := hit.GetTags()
	title := strings.TrimSpace(tags["title"])
	if title == "" {
		base := strings.TrimSuffix(hit.GetFileName(), filepath.Ext(hit.GetFileName()))
		title = strings.TrimSpace(base)
	}
	artistName := strings.TrimSpace(tags["artist"])
	if artistName == "" {
		artistName = "Unknown Artist"
	}
	albumTitle := strings.TrimSpace(tags["album"])
	if albumTitle == "" {
		dir := filepath.Base(filepath.Dir(hit.GetRelativePath()))
		if dir != "." && dir != "/" && dir != "" {
			albumTitle = dir
		}
	}

	artistID := "local:artist:" + localEntitySlug(artistName)
	albumID := ""
	if albumTitle != "" {
		albumID = "local:album:" + localEntitySlug(artistName) + ":" + localEntitySlug(albumTitle)
	}

	recID := strings.TrimSpace(tags["recording_mbid"])
	if recID == "" {
		recID = "local:track:" + hit.GetGroupId() + ":" + hit.GetPiecesRootHex()
	}

	trackNum, _ := strconv.Atoi(strings.Split(strings.TrimSpace(tags["track"]), "/")[0])
	discNum, _ := strconv.Atoi(strings.Split(strings.TrimSpace(tags["disc"]), "/")[0])
	if discNum <= 0 {
		discNum = 1
	}
	durMS, _ := strconv.ParseInt(strings.TrimSpace(tags["duration_ms"]), 10, 64)

	avail := AvailabilityPrivateGroup
	if !hit.GetRemote() && localUserID != "" && hit.GetOwnerUserId() == localUserID {
		avail = AvailabilityLocal
	} else if groupTiers[hit.GetGroupId()] == pbv1.GroupTier_GROUP_TIER_PUBLIC || hit.GetRemote() || hit.GetSwarmVisibility() == pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN {
		avail = AvailabilityPublicGroup
	}

	tr := TrackMeta{
		RecordingMBID:    recID,
		Title:            title,
		ArtistMBID:       artistID,
		ArtistName:       artistName,
		AlbumMBID:        albumID,
		AlbumTitle:       albumTitle,
		DiscNumber:       discNum,
		TrackNumber:      trackNum,
		DurationMS:       durMS,
		AvailabilityTier: avail,
	}
	return tr, artistName, albumTitle
}

// localEntitySlug returns a stable, unique slug segment for a local entity
// name. Names without any letter/digit (e.g. "@", "!!!") would all collapse to
// slugify's "unknown" fallback, so they are hex-encoded with a "sym-" prefix.
func localEntitySlug(name string) string {
	slug := slugify(name)
	if hasAlnumRune(name) {
		return slug
	}
	return "sym-" + hex.EncodeToString([]byte(strings.ToLower(strings.TrimSpace(name))))
}

// decodeLocalEntitySlug decodes a "sym-<hex>" segment. It reports false for
// ordinary slugs.
func decodeLocalEntitySlug(slug string) (string, bool) {
	if !strings.HasPrefix(slug, "sym-") {
		return "", false
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(slug, "sym-"))
	if err != nil {
		return "", false
	}
	return string(decoded), true
}

func hasAlnumRune(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func slugify(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "unknown"
	}
	return out
}
