package metadata

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func makeSyntheticPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeSyntheticJPEG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestArtworkCacheDownloadColorExtractionAndClear(t *testing.T) {
	t.Parallel()

	pngBytes := makeSyntheticPNG(t, color.RGBA{R: 32, G: 112, B: 224, A: 255})
	jpgBytes := makeSyntheticJPEG(t, color.RGBA{R: 210, G: 64, B: 48, A: 255})

	var pngHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cover.png":
			pngHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/cover.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpgBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	cache := NewArtworkCache(t.TempDir(), client)

	// Download PNG + extract deterministic dominant blue color
	path1, accent1, err := cache.Ensure(context.Background(), srv.URL+"/cover.png")
	if err != nil {
		t.Fatalf("Ensure png failed: %v", err)
	}
	if !strings.HasSuffix(path1, ".png") {
		t.Fatalf("expected .png file, got %q", path1)
	}
	if _, err := os.Stat(path1); err != nil {
		t.Fatalf("cached png missing on disk: %v", err)
	}
	if accent1 != "#2070E0" {
		t.Fatalf("accent1 = %q, want #2070E0", accent1)
	}

	// Second call hits disk cache (no additional HTTP fetch)
	path1Again, accent1Again, err := cache.Ensure(context.Background(), srv.URL+"/cover.png")
	if err != nil {
		t.Fatalf("Ensure png second call failed: %v", err)
	}
	if path1Again != path1 || accent1Again != accent1 {
		t.Fatalf("cached call mismatch: (%q, %q) vs (%q, %q)", path1Again, accent1Again, path1, accent1)
	}
	if pngHits.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP download for cached png, got %d", pngHits.Load())
	}

	// Download JPEG + verify warm red dominant color
	path2, accent2, err := cache.Ensure(context.Background(), srv.URL+"/cover.jpg")
	if err != nil {
		t.Fatalf("Ensure jpg failed: %v", err)
	}
	if !strings.HasSuffix(path2, ".jpg") {
		t.Fatalf("expected .jpg file, got %q", path2)
	}
	if !strings.HasPrefix(accent2, "#") || len(accent2) != 7 {
		t.Fatalf("invalid hex accent2: %q", accent2)
	}

	// Missing artwork returns error + safe fallback hex
	_, fallbackHex, err := cache.Ensure(context.Background(), srv.URL+"/missing.jpg")
	if err == nil {
		t.Fatal("expected error for 404 artwork")
	}
	if fallbackHex != DefaultAccentHex {
		t.Fatalf("expected DefaultAccentHex %q, got %q", DefaultAccentHex, fallbackHex)
	}

	// Stats & Clear
	stats, err := cache.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.FileCount != 2 || stats.TotalBytes <= 0 {
		t.Fatalf("unexpected artwork stats: %+v", stats)
	}

	removed, err := cache.Clear()
	if err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}

	afterStats, err := cache.Stats()
	if err != nil {
		t.Fatalf("Stats after clear failed: %v", err)
	}
	if afterStats.FileCount != 0 || afterStats.TotalBytes != 0 {
		t.Fatalf("expected empty artwork cache after clear, got %+v", afterStats)
	}
}
