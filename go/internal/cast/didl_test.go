package cast

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestM66_12DIDLIncludesAlbumArtURI(t *testing.T) {
	t.Parallel()

	didl := DIDL(Track{
		ObjectID:    "tr2d26df985c269c3b7894e902",
		Title:       "Song <A> & B",
		Artist:      "Artist & Co",
		Album:       "Album Name",
		AlbumArtist: "Album Artist",
		TrackNumber: 4,
		ArtURL:      "http://192.168.1.42:17424/art/tr2d26df985c269c3b7894e902?v=1&s=500",
		MimeType:    "",
		SizeBytes:   4_200_000,
		DurationMS:  240_000,
		MediaURL:    "http://192.168.1.42:17424/media/track.flac",
	})
	if !strings.Contains(didl, `<upnp:albumArtURI>http://192.168.1.42:17424/art/tr2d26df985c269c3b7894e902?v=1&amp;s=500</upnp:albumArtURI>`) {
		t.Fatalf("missing escaped albumArtURI in DIDL:\n%s", didl)
	}
	if !strings.Contains(didl, `<upnp:originalTrackNumber>4</upnp:originalTrackNumber>`) {
		t.Fatalf("missing originalTrackNumber in DIDL:\n%s", didl)
	}
	if !strings.Contains(didl, `protocolInfo="http-get:*:audio/flac:*"`) {
		t.Fatalf("expected inferred audio/flac protocolInfo in DIDL:\n%s", didl)
	}
	if !strings.Contains(didl, `parentID="-1"`) {
		t.Fatalf("expected parentID=-1 in DIDL:\n%s", didl)
	}

	// Empty ArtURL and TrackNumber 0 must omit those elements cleanly.
	noArt := DIDL(Track{
		ObjectID: "tr0001",
		Title:    "Plain Track",
		MediaURL: "http://192.168.1.42:17424/media/track.opus",
	})
	if strings.Contains(noArt, "albumArtURI") {
		t.Fatalf("empty ArtURL must omit albumArtURI:\n%s", noArt)
	}
	if strings.Contains(noArt, "originalTrackNumber") {
		t.Fatalf("zero TrackNumber must omit originalTrackNumber:\n%s", noArt)
	}
	if !strings.Contains(noArt, `protocolInfo="http-get:*:audio/ogg:*"`) {
		t.Fatalf("expected inferred audio/ogg protocolInfo for .opus:\n%s", noArt)
	}

	// Non-HTTP ArtURL (e.g. file://) must never be emitted.
	fileArt := DIDL(Track{
		ObjectID: "tr0002",
		Title:    "Local Art Attempt",
		ArtURL:   "file:///tmp/cover.jpg",
		MediaURL: "http://192.168.1.42:17424/media/track.mp3",
	})
	if strings.Contains(fileArt, "albumArtURI") {
		t.Fatalf("file:// ArtURL must not be emitted:\n%s", fileArt)
	}

	// Verify InferAudioMIME and ValidateCoverImageBytes directly.
	if got := InferAudioMIME("audio/flac; codecs=flac", "", ""); got != "audio/flac" {
		t.Fatalf("InferAudioMIME(mime) = %q, want audio/flac", got)
	}
	if got := InferAudioMIME("application/octet-stream", "opus", ""); got != "audio/ogg" {
		t.Fatalf("InferAudioMIME(codec=opus) = %q, want audio/ogg", got)
	}
	if got := InferAudioMIME("", "", "http://192.168.1.10/stream/song.m4a?token=abc"); got != "audio/mp4" {
		t.Fatalf("InferAudioMIME(url .m4a) = %q, want audio/mp4", got)
	}
	if got := InferAudioMIME("", "", ""); got != "audio/mpeg" {
		t.Fatalf("InferAudioMIME(empty) = %q, want audio/mpeg", got)
	}

	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0x00}
	webp := []byte{'R', 'I', 'F', 'F', 0x10, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}
	if m, ok := ValidateCoverImageBytes(jpeg); !ok || m != "image/jpeg" {
		t.Fatalf("jpeg validation = %q, %v", m, ok)
	}
	if m, ok := ValidateCoverImageBytes(png); !ok || m != "image/png" {
		t.Fatalf("png validation = %q, %v", m, ok)
	}
	if m, ok := ValidateCoverImageBytes(webp); !ok || m != "image/webp" {
		t.Fatalf("webp validation = %q, %v", m, ok)
	}
	if _, ok := ValidateCoverImageBytes([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); ok {
		t.Fatal("SVG must be rejected by ValidateCoverImageBytes")
	}
	if _, ok := ValidateCoverImageBytes(bytes.Repeat([]byte{0xFF, 0xD8, 0xFF}, MaxCastCoverBytes)); ok {
		t.Fatal("oversized image must be rejected by ValidateCoverImageBytes")
	}

	// RegisterArt must enforce 512 KiB cap and magic-byte validation.
	dir := t.TempDir()
	svgPath := filepath.Join(dir, "evil.svg")
	if err := os.WriteFile(svgPath, []byte("<svg></svg>"), 0o600); err != nil {
		t.Fatalf("write svg: %v", err)
	}
	bigPath := filepath.Join(dir, "big.jpg")
	bigData := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, MaxCastCoverBytes+64)...)
	if err := os.WriteFile(bigPath, bigData, 0o600); err != nil {
		t.Fatalf("write big jpg: %v", err)
	}
	srv := NewLocalMediaServer(nil)
	defer srv.Close()
	if _, _, _, _, err := srv.RegisterArt(svgPath, []string{dir}, "image/svg+xml"); err == nil {
		t.Fatal("RegisterArt accepted SVG file")
	}
	if _, _, _, _, err := srv.RegisterArt(bigPath, []string{dir}, "image/jpeg"); err == nil {
		t.Fatal("RegisterArt accepted oversized >512 KiB file")
	}
}
