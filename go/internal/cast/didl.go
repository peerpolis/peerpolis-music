package cast

import (
	"fmt"
	"strings"
)

const didlNamespace = `xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" ` +
	`xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
	`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`

// Track is the metadata embedded in CurrentURIMetaData for one cast item.
type Track struct {
	ObjectID   string
	Title      string
	Artist     string
	Album      string
	MimeType   string
	SizeBytes  int64
	DurationMS int64
	MediaURL   string
}

// DIDL renders the one-item DIDL-Lite document a renderer expects.
//
// parentID is "-1": the album container id is only derivable from a core hash
// we deliberately do not duplicate, and a standalone item is legal UPnP. No
// album art is emitted in M66.
func DIDL(t Track) string {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = "Unknown title"
	}
	mime := strings.TrimSpace(t.MimeType)
	if mime == "" {
		mime = "audio/mpeg"
	}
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
