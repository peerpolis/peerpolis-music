package metadata

import (
	"context"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

const (
	AvailabilityLocal        = "local"
	AvailabilityPrivateGroup = "private_group"
	AvailabilityPublicGroup  = "public_group"
	AvailabilityExternal     = "external"
	AvailabilityUnknown      = "unknown"
)

const (
	ReleaseTypeAlbum       = "Album"
	ReleaseTypeSingle      = "Single"
	ReleaseTypeEP          = "EP"
	ReleaseTypeCompilation = "Compilation"
	ReleaseTypeLive        = "Live"
)

// Endpoints holds injectable provider base URLs so tests run 100% offline.
type Endpoints struct {
	MusicBrainz      string `json:"musicbrainz,omitempty"`
	CoverArtArchive  string `json:"coverartarchive,omitempty"`
	ListenBrainz     string `json:"listenbrainz,omitempty"`
	ListenBrainzLabs string `json:"listenbrainz_labs,omitempty"`
	LRCLIB           string `json:"lrclib,omitempty"`
	TheAudioDB       string `json:"theaudiodb,omitempty"`
	FanartTV         string `json:"fanarttv,omitempty"`
	LastFM           string `json:"lastfm,omitempty"`
	Deezer           string `json:"deezer,omitempty"`
	AcoustID         string `json:"acoustid,omitempty"`
}

// DefaultEndpoints returns the canonical public API endpoints.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		MusicBrainz:      "https://musicbrainz.org/ws/2",
		CoverArtArchive:  "https://coverartarchive.org",
		ListenBrainz:     "https://api.listenbrainz.org",
		ListenBrainzLabs: "https://labs.api.listenbrainz.org",
		LRCLIB:           "https://lrclib.net/api",
		TheAudioDB:       "https://www.theaudiodb.com/api/v1/json",
		FanartTV:         "https://webservice.fanart.tv/v3/music",
		LastFM:           "https://ws.audioscrobbler.com/2.0",
		Deezer:           "https://api.deezer.com",
		AcoustID:         "https://api.acoustid.org/v2/lookup",
	}
}

// MergeDefaults fills any blank endpoint with its default value.
func (e Endpoints) MergeDefaults() Endpoints {
	def := DefaultEndpoints()
	if e.MusicBrainz == "" {
		e.MusicBrainz = def.MusicBrainz
	}
	if e.CoverArtArchive == "" {
		e.CoverArtArchive = def.CoverArtArchive
	}
	if e.ListenBrainz == "" {
		e.ListenBrainz = def.ListenBrainz
	}
	if e.ListenBrainzLabs == "" {
		// When a caller overrides only the ListenBrainz base URL (tests or a
		// local proxy), default the Labs dataset host to the same override so
		// it never silently escapes to the public host; canonical production
		// configuration still resolves to labs.api.listenbrainz.org.
		if e.ListenBrainz != def.ListenBrainz {
			e.ListenBrainzLabs = e.ListenBrainz
		} else {
			e.ListenBrainzLabs = def.ListenBrainzLabs
		}
	}
	if e.LRCLIB == "" {
		e.LRCLIB = def.LRCLIB
	}
	if e.TheAudioDB == "" {
		e.TheAudioDB = def.TheAudioDB
	}
	if e.FanartTV == "" {
		e.FanartTV = def.FanartTV
	}
	if e.LastFM == "" {
		e.LastFM = def.LastFM
	}
	if e.Deezer == "" {
		e.Deezer = def.Deezer
	}
	if e.AcoustID == "" {
		e.AcoustID = def.AcoustID
	}
	return e
}

// ScoredSimilarArtist is a provider-scored related artist candidate used by the
// statistical Auto-Radio graph walk (UI M94).
type ScoredSimilarArtist struct {
	MBID     string
	DeezerID int64
	Name     string
	Score    float64 // normalized 0..1 where available
}

// ScoredSimilarTrack is a provider-scored track candidate used by Auto-Radio.
type ScoredSimilarTrack struct {
	Track TrackMeta
	Score float64 // normalized 0..1
}

// ArtistSummary is a compact artist card representation for search, shelves, and related artists.
type ArtistSummary struct {
	MBID            string `json:"mbid"`
	Name            string `json:"name"`
	Disambiguation  string `json:"disambiguation,omitempty"`
	Country         string `json:"country,omitempty"`
	AvatarLocalPath string `json:"avatar_local_path,omitempty"`
	AccentHex       string `json:"accent_hex"`
}

// ArtistMeta is the canonical artist detail model anchored on MusicBrainz IDs.
type ArtistMeta struct {
	MBID               string          `json:"mbid"`
	Name               string          `json:"name"`
	SortName           string          `json:"sort_name,omitempty"`
	Disambiguation     string          `json:"disambiguation,omitempty"`
	Country            string          `json:"country,omitempty"`
	Genres             []string        `json:"genres,omitempty"`
	Bio                string          `json:"bio,omitempty"`
	AvatarLocalPath    string          `json:"avatar_local_path,omitempty"`
	BannerLocalPath    string          `json:"banner_local_path,omitempty"`
	AccentHex          string          `json:"accent_hex"`
	PopularTracks      []TrackMeta     `json:"popular_tracks,omitempty"`
	SimilarArtistMBIDs []string        `json:"similar_artist_mbids,omitempty"`
	SimilarArtists     []ArtistSummary `json:"similar_artists,omitempty"`
	Albums             []AlbumMeta     `json:"albums,omitempty"`
	SinglesAndEPs      []AlbumMeta     `json:"singles_and_eps,omitempty"`
	Compilations       []AlbumMeta     `json:"compilations,omitempty"`
	LiveAlbums         []AlbumMeta     `json:"live_albums,omitempty"`
}

// AlbumMeta is the canonical album / release-group model.
type AlbumMeta struct {
	ReleaseGroupMBID     string      `json:"release_group_mbid"`
	PreferredReleaseMBID string      `json:"preferred_release_mbid,omitempty"`
	Title                string      `json:"title"`
	ArtistMBID           string      `json:"artist_mbid,omitempty"`
	ArtistName           string      `json:"artist_name"`
	ReleaseType          string      `json:"release_type"`
	ReleaseDate          string      `json:"release_date,omitempty"`
	Label                string      `json:"label,omitempty"`
	CoverThumbPath       string      `json:"cover_thumb_path,omitempty"`
	CoverFullPath        string      `json:"cover_full_path,omitempty"`
	AccentHex            string      `json:"accent_hex"`
	TrackCount           int         `json:"track_count,omitempty"`
	TotalDurationMS      int64       `json:"total_duration_ms,omitempty"`
	Tracks               []TrackMeta `json:"tracks,omitempty"`
}

// TrackMeta is the canonical track / recording model.
type TrackMeta struct {
	RecordingMBID    string `json:"recording_mbid"`
	YouTubeVideoID   string `json:"youtube_video_id,omitempty"`
	ISRC             string `json:"isrc,omitempty"`
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	AlbumMBID        string `json:"album_mbid,omitempty"`
	AlbumTitle       string `json:"album_title,omitempty"`
	DiscNumber       int    `json:"disc_number,omitempty"`
	TrackNumber      int    `json:"track_number,omitempty"`
	DurationMS       int64  `json:"duration_ms,omitempty"`
	CoverPath        string `json:"cover_path,omitempty"`
	Explicit         bool   `json:"explicit,omitempty"`
	AvailabilityTier string `json:"availability_tier"`
}

// LyricLine represents a single time-synced LRC line.
type LyricLine struct {
	TimestampMS int64  `json:"timestamp_ms"`
	Text        string `json:"text"`
}

// LyricsData holds time-synced and plain lyrics for a track.
type LyricsData struct {
	RecordingMBID  string      `json:"recording_mbid,omitempty"`
	ArtistName     string      `json:"artist_name,omitempty"`
	TrackName      string      `json:"track_name,omitempty"`
	SyncedLines    []LyricLine `json:"synced_lines,omitempty"`
	PlainText      string      `json:"plain_text,omitempty"`
	IsInstrumental bool        `json:"is_instrumental"`
}

// LyricsQuery identifies a track when querying LRCLIB.
type LyricsQuery struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	ArtistName    string `json:"artist_name"`
	TrackName     string `json:"track_name"`
	AlbumName     string `json:"album_name,omitempty"`
	DurationSec   int    `json:"duration_sec,omitempty"`
}

// TopResult highlights the best matching entity in categorized search results.
type TopResult struct {
	EntityType string `json:"entity_type"` // "artist", "album", or "track"
	ID         string `json:"id"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	ArtistMBID string `json:"artist_mbid,omitempty"`
	AlbumMBID  string `json:"album_mbid,omitempty"`
	CoverPath  string `json:"cover_path,omitempty"`
	AccentHex  string `json:"accent_hex"`
}

// SearchResults groups categorized catalog search hits across tracks, artists, and albums.
type SearchResults struct {
	Query     string          `json:"query"`
	Filter    string          `json:"filter"`
	TopResult *TopResult      `json:"top_result,omitempty"`
	Tracks    []TrackMeta     `json:"tracks"`
	Artists   []ArtistSummary `json:"artists"`
	Albums    []AlbumMeta     `json:"albums"`
	Degraded  bool            `json:"degraded,omitempty"`
	// DegradedCategories lists the canonical category keys ("artists", "albums",
	// "tracks") that could not be resolved remotely for this response, so the UI
	// can surface a per-category partial/offline notice without parsing Warnings.
	DegradedCategories []string `json:"degraded_categories,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

// AddDegradedCategory records a category as partially or fully unavailable,
// keeping the list deduplicated and in first-failure order.
func (r *SearchResults) AddDegradedCategory(category string) {
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" {
		return
	}
	for _, existing := range r.DegradedCategories {
		if existing == category {
			return
		}
	}
	r.DegradedCategories = append(r.DegradedCategories, category)
}

// HomeItem is a card item displayed on a HomeView discovery shelf.
type HomeItem struct {
	EntityType  string `json:"entity_type"` // "album" or "artist"
	ID          string `json:"id"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	ArtistMBID  string `json:"artist_mbid,omitempty"`
	CoverPath   string `json:"cover_path,omitempty"`
	AccentHex   string `json:"accent_hex"`
	ReleaseDate string `json:"release_date,omitempty"`
}

// HomeShelf is a categorized horizontal/grid section on the Home screen.
type HomeShelf struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Subtitle string     `json:"subtitle,omitempty"`
	Items    []HomeItem `json:"items"`
}

// HomeFeed is returned by catalog.home.
type HomeFeed struct {
	Shelves       []HomeShelf                 `json:"shelves"`
	Config        config.HomeDiscoverSettings `json:"config"`
	Offline       bool                        `json:"offline,omitempty"`
	Warnings      []string                    `json:"warnings,omitempty"`
	UpdatedAtUnix int64                       `json:"updated_at_unix"`
}

// CacheStatsSummary aggregates SQLite metadata cache and local artwork cache usage.
type CacheStatsSummary struct {
	MetadataEntries int64            `json:"metadata_entries"`
	ExpiredEntries  int64            `json:"expired_entries"`
	ProviderCounts  map[string]int64 `json:"provider_counts"`
	MetadataDBBytes int64            `json:"metadata_db_bytes"`
	ArtworkFiles    int64            `json:"artwork_files"`
	ArtworkBytes    int64            `json:"artwork_bytes"`
	TotalBytes      int64            `json:"total_bytes"`
}

// LocalCatalogFallback is the clean Go interface hook for PeerPolis local FileEntry.tags
// fallback (wired to peerpolisd in UI Milestone 2).
type LocalCatalogFallback interface {
	SearchLocal(ctx context.Context, query string, limit int) (SearchResults, error)
	GetLocalArtist(ctx context.Context, id string) (*ArtistMeta, error)
	GetLocalAlbum(ctx context.Context, id string) (*AlbumMeta, error)
}

// KnownEntitySource matches locally known library entities by display text.
// It lets Search surface followed/saved/liked artists and albums for queries
// that the local FTS index cannot tokenize (symbol-only names).
type KnownEntitySource interface {
	MatchKnownArtists(ctx context.Context, needle string, limit int) ([]ArtistSummary, error)
	MatchKnownAlbums(ctx context.Context, needle string, limit int) ([]AlbumMeta, error)
}

// NoopLocalFallback is the default Milestone 1 fallback when no daemon is attached.
type NoopLocalFallback struct{}

func (NoopLocalFallback) SearchLocal(context.Context, string, int) (SearchResults, error) {
	return SearchResults{}, nil
}

func (NoopLocalFallback) GetLocalArtist(context.Context, string) (*ArtistMeta, error) {
	return nil, nil
}

func (NoopLocalFallback) GetLocalAlbum(context.Context, string) (*AlbumMeta, error) {
	return nil, nil
}
