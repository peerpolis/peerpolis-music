package cast

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestM66_10_1LocalMediaServerRangeCORSAndLANGuard(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()

	// Create a valid FLAC file strictly inside root.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64) // 1024 bytes
	trackPath := filepath.Join(root, "Artist", "Album", "track.flac")
	if err := os.MkdirAll(filepath.Dir(trackPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(trackPath, payload, 0o600); err != nil {
		t.Fatalf("write track: %v", err)
	}

	// Create an outside file and a symlink inside root pointing outside.
	secretPath := filepath.Join(outside, "secret.flac")
	if err := os.WriteFile(secretPath, []byte("secret-bytes"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	escapeLink := filepath.Join(root, "escape.flac")
	if err := os.Symlink(secretPath, escapeLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	)
	srv := NewLocalMediaServer(nil)
	srv.bindAddr = "127.0.0.1:0"
	srv.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	srv.SetLANIPsForTest(func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("192.168.100.10"), netip.MustParseAddr("172.17.0.1")}
	})
	defer func() { _ = srv.Close() }()

	// Lazy lifecycle: no port bound before first registration, yet HasLAN works.
	if srv.Port() != 0 {
		t.Fatalf("expected lazy server port 0 before registration, got %d", srv.Port())
	}
	if !srv.HasLAN() {
		t.Fatal("HasLAN should report true when LAN IPv4 exists")
	}

	// Reject outside path, symlink escape, directory, and empty allowedRoots.
	if _, _, _, _, err := srv.RegisterFile(secretPath, []string{root}, ""); err == nil {
		t.Fatal("accepted file outside allowed roots")
	}
	if _, _, _, _, err := srv.RegisterFile(escapeLink, []string{root}, ""); err == nil {
		t.Fatal("accepted symlink escaping allowed root")
	}
	if _, _, _, _, err := srv.RegisterFile(root, []string{root}, ""); err == nil {
		t.Fatal("accepted directory instead of regular file")
	}
	if _, _, _, _, err := srv.RegisterFile(trackPath, nil, ""); err == nil {
		t.Fatal("accepted empty allowedRoots")
	}

	// Register valid file -> infers audio/flac, starts listener, returns /client-cast/<32-hex>.
	relPath, mimeType, sizeBytes, exp, err := srv.RegisterFile(trackPath, []string{root}, "")
	if err != nil {
		t.Fatalf("RegisterFile: %v", err)
	}
	if !strings.HasPrefix(relPath, "/client-cast/") || len(strings.TrimPrefix(relPath, "/client-cast/")) != 32 {
		t.Fatalf("unexpected relPath = %q", relPath)
	}
	if mimeType != "audio/flac" {
		t.Fatalf("mimeType = %q, want audio/flac", mimeType)
	}
	if sizeBytes != int64(len(payload)) {
		t.Fatalf("sizeBytes = %d, want %d", sizeBytes, len(payload))
	}
	if exp.Sub(now) != localCastDefaultTTL {
		t.Fatalf("ttl = %v, want %v", exp.Sub(now), localCastDefaultTTL)
	}
	if srv.Port() <= 0 {
		t.Fatalf("expected bound port after RegisterFile, got %d", srv.Port())
	}
	lanURLs := srv.LANURLs()
	if len(lanURLs) != 2 || lanURLs[0] != fmt.Sprintf("http://192.168.100.10:%d", srv.Port()) {
		t.Fatalf("LANURLs = %v", lanURLs)
	}

	// Live HTTP loopback test: OPTIONS, HEAD, full GET, and 206 Range.
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. OPTIONS preflight -> 204 + full media CORS.
	optReq, _ := http.NewRequest(http.MethodOptions, baseURL+relPath, nil)
	optRes, err := client.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS: %v", err)
	}
	_ = optRes.Body.Close()
	if optRes.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", optRes.StatusCode)
	}
	if optRes.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(optRes.Header.Get("Access-Control-Allow-Headers"), "Range") ||
		!strings.Contains(optRes.Header.Get("Access-Control-Expose-Headers"), "Content-Range") ||
		optRes.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Fatalf("missing CORS headers: %+v", optRes.Header)
	}

	// 2. HEAD -> 200, audio/flac, Accept-Ranges: bytes, Content-Length.
	headRes, err := client.Head(baseURL + relPath)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	_ = headRes.Body.Close()
	if headRes.StatusCode != http.StatusOK || headRes.Header.Get("Content-Type") != "audio/flac" ||
		headRes.Header.Get("Accept-Ranges") != "bytes" || headRes.ContentLength != int64(len(payload)) {
		t.Fatalf("HEAD status=%d ct=%q ar=%q cl=%d", headRes.StatusCode, headRes.Header.Get("Content-Type"), headRes.Header.Get("Accept-Ranges"), headRes.ContentLength)
	}

	// 3. GET with Range: bytes=100-199 -> 206 Partial Content.
	rangeReq, _ := http.NewRequest(http.MethodGet, baseURL+relPath, nil)
	rangeReq.Header.Set("Range", "bytes=100-199")
	rangeRes, err := client.Do(rangeReq)
	if err != nil {
		t.Fatalf("Range GET: %v", err)
	}
	gotRange, _ := io.ReadAll(rangeRes.Body)
	_ = rangeRes.Body.Close()
	if rangeRes.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range status = %d, want 206", rangeRes.StatusCode)
	}
	if !bytes.Equal(gotRange, payload[100:200]) {
		t.Fatalf("Range body mismatch: len=%d", len(gotRange))
	}
	if rangeRes.Header.Get("Content-Range") != "bytes 100-199/1024" {
		t.Fatalf("Content-Range = %q", rangeRes.Header.Get("Content-Range"))
	}

	// 4. Full GET -> 200 OK with exact bytes.
	fullRes, err := client.Get(baseURL + relPath)
	if err != nil {
		t.Fatalf("Full GET: %v", err)
	}
	gotFull, _ := io.ReadAll(fullRes.Body)
	_ = fullRes.Body.Close()
	if fullRes.StatusCode != http.StatusOK || !bytes.Equal(gotFull, payload) {
		t.Fatalf("Full GET status=%d len=%d", fullRes.StatusCode, len(gotFull))
	}

	// 5. LAN peer guard: reject public IP even when X-Forwarded-For spoofs 192.168.1.5.
	rec := httptest.NewRecorder()
	pubReq := httptest.NewRequest(http.MethodGet, relPath, nil)
	pubReq.RemoteAddr = "203.0.113.42:54321"
	pubReq.Header.Set("X-Forwarded-For", "192.168.1.5")
	srv.serveHTTP(rec, pubReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("public peer status = %d, want 403", rec.Code)
	}

	// 6. Unknown token -> 404.
	unknownRes, err := client.Get(baseURL + "/client-cast/" + strings.Repeat("ab", 16))
	if err != nil {
		t.Fatalf("unknown token GET: %v", err)
	}
	_ = unknownRes.Body.Close()
	if unknownRes.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown token status = %d, want 404", unknownRes.StatusCode)
	}

	// 7. 64-entry cap evicts oldest expiry.
	firstToken := relPath
	for i := 0; i < localCastMaxEntries; i++ {
		clockMu.Lock()
		now = now.Add(time.Second)
		clockMu.Unlock()
		if _, _, _, _, err := srv.RegisterFile(trackPath, []string{root}, "audio/flac"); err != nil {
			t.Fatalf("cap register %d: %v", i, err)
		}
	}
	evictedRes, err := client.Get(baseURL + firstToken)
	if err != nil {
		t.Fatalf("evicted GET: %v", err)
	}
	_ = evictedRes.Body.Close()
	if evictedRes.StatusCode != http.StatusNotFound {
		t.Fatalf("evicted token status = %d, want 404", evictedRes.StatusCode)
	}

	// 8. Expired token -> 404.
	freshPath, _, _, _, err := srv.RegisterFile(trackPath, []string{root}, "audio/flac")
	if err != nil {
		t.Fatalf("fresh register: %v", err)
	}
	clockMu.Lock()
	now = now.Add(localCastDefaultTTL + time.Minute)
	clockMu.Unlock()
	expRes, err := client.Get(baseURL + freshPath)
	if err != nil {
		t.Fatalf("expired GET: %v", err)
	}
	_ = expRes.Body.Close()
	if expRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expired token status = %d, want 404", expRes.StatusCode)
	}

	// 9. Virtual interface ranking helper.
	if !isVirtualInterfaceName("docker0") || !isVirtualInterfaceName("virbr0") || !isVirtualInterfaceName("tailscale0") || !isVirtualInterfaceName("wg0") {
		t.Fatal("expected virtual interfaces to be classified as virtual")
	}
	if isVirtualInterfaceName("wlp0s20f3") || isVirtualInterfaceName("eth0") || isVirtualInterfaceName("enp3s0") {
		t.Fatal("expected physical interfaces to be classified as physical")
	}
}
