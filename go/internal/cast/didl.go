package cast

import (
	"bytes"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

const didlNamespace = `xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" ` +
	`xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
	`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`

// MaxCastCoverBytes caps cover artwork accepted for casting (512 KiB, matching
// Core M34.4 maxCastArtBytes).
const MaxCastCoverBytes = 512 * 1024

// Track is the metadata embedded in CurrentURIMetaData and CASTV2 LOAD for one
// cast item.
type Track struct {
	ObjectID    string
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	TrackNumber int
	ArtURL      string
	MimeType    string
	SizeBytes   int64
	DurationMS  int64
	MediaURL    string
}

// InferAudioMIME resolves an accurate audio Content-Type from an explicit MIME
// hint, codec name, or file/URL extension before falling back to "audio/mpeg".
func InferAudioMIME(mimeHint, codecHint, urlOrFileHint string) string {
	trimmed := strings.TrimSpace(mimeHint)
	if idx := strings.IndexByte(trimmed, ';'); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	lowerMIME := strings.ToLower(trimmed)
	if lowerMIME != "" && lowerMIME != "application/octet-stream" && strings.HasPrefix(lowerMIME, "audio/") {
		return lowerMIME
	}

	switch strings.ToLower(strings.TrimSpace(codecHint)) {
	case "flac":
		return "audio/flac"
	case "mp3", "mpeg", "mpga":
		return "audio/mpeg"
	case "opus", "ogg", "vorbis", "oga":
		return "audio/ogg"
	case "aac", "m4a", "mp4", "alac", "mp4a":
		return "audio/mp4"
	case "webm":
		return "audio/webm"
	case "wav", "pcm":
		return "audio/wav"
	case "aiff", "aif":
		return "audio/aiff"
	case "wv", "wavpack":
		return "audio/x-wavpack"
	}

	pathHint := strings.TrimSpace(urlOrFileHint)
	if pathHint != "" {
		if parsed, err := url.Parse(pathHint); err == nil && parsed.Scheme != "" && parsed.Path != "" {
			pathHint = parsed.Path
		}
		if q := strings.IndexAny(pathHint, "?#"); q >= 0 {
			pathHint = pathHint[:q]
		}
		switch strings.ToLower(filepath.Ext(pathHint)) {
		case ".flac":
			return "audio/flac"
		case ".mp3":
			return "audio/mpeg"
		case ".opus", ".ogg", ".oga":
			return "audio/ogg"
		case ".m4a", ".mp4", ".alac":
			return "audio/mp4"
		case ".aac":
			return "audio/aac"
		case ".webm":
			return "audio/webm"
		case ".wav":
			return "audio/wav"
		case ".aif", ".aiff":
			return "audio/aiff"
		case ".wv":
			return "audio/x-wavpack"
		}
	}
	return "audio/mpeg"
}

// ValidateCoverImageBytes checks size bounds (1..512 KiB) and magic bytes for
// JPEG, PNG, or WebP artwork. It rejects SVG, HTML, GIF, and arbitrary files.
func ValidateCoverImageBytes(data []byte) (string, bool) {
	if len(data) == 0 || len(data) > MaxCastCoverBytes {
		return "", false
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg", true
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}) {
		return "image/png", true
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", true
	}
	return "", false
}

// DIDL renders the one-item DIDL-Lite document a DLNA renderer expects.
//
// parentID stays "-1": the album container id is only derivable from a core
// hash we deliberately do not duplicate, and a standalone item is legal UPnP.
func DIDL(t Track) string {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = "Unknown title"
	}
	mime := InferAudioMIME(t.MimeType, "", t.MediaURL)
	var b strings.Builder
	b.WriteString(`<DIDL-Lite ` + didlNamespace + `>`)
	b.WriteString(`<item id="` + escapeXML(t.ObjectID) + `" parentID="-1" restricted="1">`)
	b.WriteString(`<dc:title>` + escapeXML(title) + `</dc:title>`)
	b.WriteString(`<upnp:class>object.item.audioItem.musicTrack</upnp:class>`)
	if artist := strings.TrimSpace(t.Artist); artist != "" {
		b.WriteString(`<upnp:artist>` + escapeXML(artist) + `</upnp:artist>`)
	}
	if album := strings.TrimSpace(t.Album); album != "" {
		b.WriteString(`<upnp:album>` + escapeXML(album) + `</upnp:album>`)
	}
	if t.TrackNumber > 0 {
		fmt.Fprintf(&b, `<upnp:originalTrackNumber>%d</upnp:originalTrackNumber>`, t.TrackNumber)
	}
	if artURL := strings.TrimSpace(t.ArtURL); artURL != "" {
		lowerArt := strings.ToLower(artURL)
		if strings.HasPrefix(lowerArt, "http://") || strings.HasPrefix(lowerArt, "https://") {
			b.WriteString(`<upnp:albumArtURI>` + escapeXML(artURL) + `</upnp:albumArtURI>`)
		}
	}
	b.WriteString(`<res protocolInfo="http-get:*:` + escapeXML(mime) + `:*"`)
	fmt.Fprintf(&b, ` size="%d"`, t.SizeBytes)
	if t.DurationMS > 0 {
		b.WriteString(` duration="` + FormatClock(t.DurationMS) + `"`)
	}
	b.WriteString(`>` + escapeXML(t.MediaURL) + `</res>`)
	b.WriteString(`</item>`)
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}
