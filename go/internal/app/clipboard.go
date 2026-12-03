package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type clipboardTrackPayload struct {
	TrackKey      string `json:"track_key,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	Field         string `json:"field,omitempty"`
}

type clipboardAlbumPayload struct {
	AlbumMBID  string `json:"album_mbid,omitempty"`
	Title      string `json:"title,omitempty"`
	ArtistName string `json:"artist_name,omitempty"`
	Field      string `json:"field,omitempty"`
}

type clipboardArtistPayload struct {
	ArtistMBID string `json:"artist_mbid,omitempty"`
	Name       string `json:"name,omitempty"`
	Field      string `json:"field,omitempty"`
}

type clipboardSourcePayload struct {
	CandidateID string `json:"candidate_id"`
	Field       string `json:"field"`
}

// isSyntheticLocalID reports whether id is a tag-derived identifier
// (local:artist:…, local:album:…) rather than a real MusicBrainz ID.
// Synthetic ids are shown to the user but must never be copied as MBIDs.
func isSyntheticLocalID(id string) bool {
	return strings.HasPrefix(strings.TrimSpace(id), "local:")
}

func (r *Router) handleClipboardTrack(reqJSON []byte) []byte {
	var req clipboardTrackPayload
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid clipboard.track request"))
	}
	field := strings.ToLower(strings.TrimSpace(req.Field))
	switch field {
	case "mbid":
		if strings.TrimSpace(req.RecordingMBID) == "" {
			return EncodeErrorCode("missing_field", errors.New("This track has no MusicBrainz ID."))
		}
		if isSyntheticLocalID(req.RecordingMBID) {
			return EncodeErrorCode("not_a_mbid", errors.New("This track comes from local file tags and has no MusicBrainz ID."))
		}
		return EncodeOK(map[string]any{"text": strings.TrimSpace(req.RecordingMBID), "label": "MusicBrainz ID"})
	case "", "info":
		text := strings.TrimSpace(req.ArtistName)
		if text == "" {
			text = strings.TrimSpace(req.Title)
		} else if strings.TrimSpace(req.Title) != "" {
			text += " - " + strings.TrimSpace(req.Title)
		}
		if text == "" {
			return EncodeErrorCode("missing_field", errors.New("Track has no copyable title."))
		}
		return EncodeOK(map[string]any{"text": text, "label": "artist and title"})
	default:
		return EncodeErrorCode("invalid_argument", errors.New("unsupported clipboard.track field"))
	}
}

func (r *Router) handleClipboardAlbum(reqJSON []byte) []byte {
	var req clipboardAlbumPayload
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid clipboard.album request"))
	}
	switch strings.ToLower(strings.TrimSpace(req.Field)) {
	case "mbid":
		if strings.TrimSpace(req.AlbumMBID) == "" {
			return EncodeErrorCode("missing_field", errors.New("This album has no MusicBrainz ID."))
		}
		if isSyntheticLocalID(req.AlbumMBID) {
			return EncodeErrorCode("not_a_mbid", errors.New("This release comes from local file tags and has no MusicBrainz ID."))
		}
		return EncodeOK(map[string]any{"text": strings.TrimSpace(req.AlbumMBID), "label": "MusicBrainz ID"})
	case "", "title":
		text := strings.TrimSpace(req.Title)
		if text == "" {
			return EncodeErrorCode("missing_field", errors.New("Album has no copyable title."))
		}
		if artist := strings.TrimSpace(req.ArtistName); artist != "" {
			text = artist + " - " + text
		}
		return EncodeOK(map[string]any{"text": text, "label": "album title"})
	default:
		return EncodeErrorCode("invalid_argument", errors.New("unsupported clipboard.album field"))
	}
}

func (r *Router) handleClipboardArtist(reqJSON []byte) []byte {
	var req clipboardArtistPayload
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid clipboard.artist request"))
	}
	switch strings.ToLower(strings.TrimSpace(req.Field)) {
	case "mbid":
		if strings.TrimSpace(req.ArtistMBID) == "" {
			return EncodeErrorCode("missing_field", errors.New("This artist has no MusicBrainz ID."))
		}
		if isSyntheticLocalID(req.ArtistMBID) {
			return EncodeErrorCode("not_a_mbid", errors.New("This artist comes from local file tags and has no MusicBrainz ID."))
		}
		return EncodeOK(map[string]any{"text": strings.TrimSpace(req.ArtistMBID), "label": "MusicBrainz ID"})
	case "", "name":
		text := strings.TrimSpace(req.Name)
		if text == "" {
			return EncodeErrorCode("missing_field", errors.New("Artist has no copyable name."))
		}
		return EncodeOK(map[string]any{"text": text, "label": "artist name"})
	default:
		return EncodeErrorCode("invalid_argument", errors.New("unsupported clipboard.artist field"))
	}
}

func (r *Router) handleClipboardSource(reqJSON []byte) []byte {
	var req clipboardSourcePayload
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("invalid clipboard.source request"))
	}
	if r.candidateCache == nil {
		return EncodeErrorCode("candidate_expired", errors.New("Source selection expired. Refresh sources and try again."))
	}
	candidate, err := r.candidateCache.Get(req.CandidateID, "")
	if err != nil {
		return EncodeErrorCode("candidate_expired", errors.New("Source selection expired. Refresh sources and try again."))
	}
	field := strings.ToLower(strings.TrimSpace(req.Field))
	switch field {
	case "infohash":
		hash := strings.TrimSpace(candidate.InfoHash)
		if hash == "" {
			hash = strings.TrimSpace(candidate.InfoHashV2Hex)
		}
		if hash == "" {
			return EncodeErrorCode("missing_field", errors.New("This source has no info hash."))
		}
		return EncodeOK(map[string]any{"text": hash, "label": "info hash"})
	case "magnet":
		v1 := strings.TrimSpace(candidate.InfoHash)
		if len(v1) != 40 {
			return EncodeErrorCode("missing_field", errors.New("This source has no v1 info hash for a magnet link."))
		}
		title := strings.TrimSpace(candidate.ReleaseTitle)
		if title == "" {
			title = strings.TrimSpace(candidate.FileName)
		}
		text := "magnet:?xt=urn:btih:" + v1
		if title != "" {
			text += "&dn=" + url.QueryEscape(title)
		}
		return EncodeOK(map[string]any{"text": text, "label": "magnet link"})
	case "stream_url":
		raw := strings.TrimSpace(candidate.StreamURL)
		if raw == "" || !isShareableStreamURL(raw) {
			return EncodeErrorCode("unsafe_url", errors.New("This source has no shareable local stream URL."))
		}
		return EncodeOK(map[string]any{"text": raw, "label": "stream URL"})
	case "details":
		return EncodeOK(map[string]any{"text": sourceDetailsText(candidate), "label": "source details"})
	default:
		return EncodeErrorCode("invalid_argument", errors.New("unsupported clipboard.source field"))
	}
}

// isShareableStreamURL accepts only loopback HTTP(S) stream URLs. Unlike
// library.IsLoopbackStreamURL it rejects file:// URLs: a pinned download's
// local path must never be copied to the clipboard as a "stream URL".
func isShareableStreamURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		host := strings.ToLower(u.Hostname())
		return host == "127.0.0.1" || host == "::1" || host == "localhost" ||
			strings.HasPrefix(host, "127.")
	default:
		return false
	}
}

func sourceDetailsText(candidate resolvers.StreamCandidate) string {
	var b strings.Builder
	write := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s: %s", label, strings.TrimSpace(value))
	}
	write("Source", firstNonEmpty(candidate.SourceLabel, candidate.ProviderName))
	write("Release", candidate.ReleaseTitle)
	write("Tier", fmt.Sprintf("%d", candidate.Tier))
	write("Codec", strings.ToUpper(candidate.Codec))
	write("Visibility", candidate.Visibility)
	write("Group", candidate.GroupName)
	write("InfoHash", firstNonEmpty(candidate.InfoHash, candidate.InfoHashV2Hex))
	write("PiecesRoot", candidate.PiecesRoot)
	write("Seeders", fmt.Sprintf("%d", candidate.Seeders))
	return b.String()
}
