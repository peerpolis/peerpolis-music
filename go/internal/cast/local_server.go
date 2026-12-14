package cast

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	localCastPathPrefix      = "/client-cast/"
	localArtPathPrefix       = "/client-art/"
	localCastTokenBytes      = 16
	localCastDefaultTTL      = 2 * time.Hour
	localCastMaxEntries      = 64
	localCastMaxStreams      = 32
	localCastMaxPerClient    = 4
	localCastStallTimeout    = 90 * time.Second
	localCastShutdownTimeout = 2 * time.Second
	localCastHeaderTimeout   = 10 * time.Second
	localCastIdleTimeout     = 60 * time.Second
)

type localMediaEntry struct {
	absPath     string
	contentType string
	sizeBytes   int64
	expires     time.Time
}

// LocalMediaServer is a lazy-started, read-only, LAN-only, token-gated HTTP/1.1
// media feeder for verified client-owned local audio files (offline pins and
// local library mirror) and cached artwork.
//
// It binds 0.0.0.0:0 only on the first registration, enforces strict symlink-
// resolved root containment so arbitrary filesystem paths can never be exposed,
// serves full RFC 9110 Range and media CORS headers, and shuts down cleanly in
// Close().
type LocalMediaServer struct {
	logger   *slog.Logger
	bindAddr string

	mu           sync.Mutex
	closed       bool
	started      bool
	listener     net.Listener
	server       *http.Server
	port         int
	files        map[string]localMediaEntry
	arts         map[string]localMediaEntry
	nowFn        func() time.Time
	ttl          time.Duration
	maxEntries   int
	stallTimeout time.Duration
	maxStreams   int
	maxPerClient int
	lanIPsFn     func() []netip.Addr
	streamMu     sync.Mutex
	activeTotal  int
	activeByPeer map[string]int
}

// NewLocalMediaServer constructs an unstarted LocalMediaServer.
func NewLocalMediaServer(logger *slog.Logger) *LocalMediaServer {
	if logger == nil {
		logger = slog.Default()
	}
	return &LocalMediaServer{
		logger:       logger,
		bindAddr:     "0.0.0.0:0",
		files:        make(map[string]localMediaEntry),
		arts:         make(map[string]localMediaEntry),
		nowFn:        time.Now,
		ttl:          localCastDefaultTTL,
		maxEntries:   localCastMaxEntries,
		stallTimeout: localCastStallTimeout,
		maxStreams:   localCastMaxStreams,
		maxPerClient: localCastMaxPerClient,
		lanIPsFn:     enumerateRankedLANIPv4s,
		activeByPeer: make(map[string]int),
	}
}

// RegisterFile validates that absPath resolves (after EvalSymlinks) to a
// readable regular file strictly contained inside at least one directory in
// allowedRoots, starts the HTTP listener lazily, and returns an opaque
// /client-cast/<token> path along with the inferred MIME type and size.
func (s *LocalMediaServer) RegisterFile(absPath string, allowedRoots []string, contentType string) (string, string, int64, time.Time, error) {
	return s.registerPath(absPath, allowedRoots, contentType, false)
}

// RegisterArt validates and registers a cached artwork file strictly inside
// allowedRoots and returns an opaque /client-art/<token> path (ready for M66.12).
func (s *LocalMediaServer) RegisterArt(absPath string, allowedRoots []string, contentType string) (string, string, int64, time.Time, error) {
	return s.registerPath(absPath, allowedRoots, contentType, true)
}

func (s *LocalMediaServer) registerPath(absPath string, allowedRoots []string, contentType string, isArt bool) (string, string, int64, time.Time, error) {
	if s == nil {
		return "", "", 0, time.Time{}, errors.New("local cast media server is not initialized")
	}
	resolved, info, err := validateContainedRegularFile(absPath, allowedRoots)
	if err != nil {
		return "", "", 0, time.Time{}, err
	}
	var mimeType string
	if isArt {
		if info.Size() <= 0 || info.Size() > MaxCastCoverBytes {
			return "", "", 0, time.Time{}, errors.New("cover artwork exceeds 512 KiB size limit")
		}
		f, oerr := os.Open(resolved)
		if oerr != nil {
			return "", "", 0, time.Time{}, fmt.Errorf("open cover artwork: %w", oerr)
		}
		var hdr [16]byte
		n, rerr := io.ReadFull(f, hdr[:])
		_ = f.Close()
		if rerr != nil && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return "", "", 0, time.Time{}, fmt.Errorf("read cover artwork header: %w", rerr)
		}
		detected, ok := ValidateCoverImageBytes(hdr[:n])
		if !ok {
			return "", "", 0, time.Time{}, errors.New("cover artwork is not a valid JPEG, PNG, or WebP image")
		}
		mimeType = detected
	} else {
		mimeType = inferLocalMediaMIME(resolved, contentType, false)
	}

	if err := s.ensureStarted(); err != nil {
		return "", "", 0, time.Time{}, err
	}
	token, err := randomLocalCastToken()
	if err != nil {
		return "", "", 0, time.Time{}, fmt.Errorf("mint cast token: %w", err)
	}

	now := s.nowFn()
	exp := now.Add(s.ttl)
	entry := localMediaEntry{
		absPath:     resolved,
		contentType: mimeType,
		sizeBytes:   info.Size(),
		expires:     exp,
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", "", 0, time.Time{}, errors.New("local cast media server is closed")
	}
	targetMap := s.files
	prefix := localCastPathPrefix
	if isArt {
		targetMap = s.arts
		prefix = localArtPathPrefix
	}
	pruneAndCapEntries(targetMap, now, s.maxEntries)
	targetMap[token] = entry
	s.mu.Unlock()

	return prefix + token, mimeType, info.Size(), exp, nil
}

func (s *LocalMediaServer) ensureStarted() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("local cast media server is closed")
	}
	if s.started {
		s.mu.Unlock()
		return nil
	}
	ln, err := net.Listen("tcp", s.bindAddr)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("listen local cast server: %w", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port <= 0 {
		_ = ln.Close()
		s.mu.Unlock()
		return errors.New("unexpected local cast listener address")
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: localCastHeaderTimeout,
		// WriteTimeout MUST stay 0 so long tracks are never truncated mid-stream;
		// stalled peers are bounded by localStallWriter (90 s per write).
		WriteTimeout: 0,
		IdleTimeout:  localCastIdleTimeout,
	}
	s.listener = ln
	s.server = srv
	s.port = tcpAddr.Port
	s.started = true
	s.mu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Debug("cast local media server exited", "err", err)
		}
	}()
	return nil
}

// HasLAN reports whether this host has at least one non-loopback LAN IPv4
// address suitable for feeding local files to a LAN cast device.
func (s *LocalMediaServer) HasLAN() bool {
	if s == nil {
		return false
	}
	return len(s.lanIPs()) > 0
}

// LANURLs returns the server's advertised LAN base URLs ranked physical-first,
// or nil if the listener has not been started yet.
func (s *LocalMediaServer) LANURLs() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	port := s.port
	started := s.started
	closed := s.closed
	s.mu.Unlock()
	if !started || closed || port <= 0 {
		return nil
	}
	ips := s.lanIPs()
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, "http://"+net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	}
	return out
}

// Port returns the bound TCP port once started, or 0 if not yet started.
func (s *LocalMediaServer) Port() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// Close gracefully stops the HTTP server and clears all registered tokens.
func (s *LocalMediaServer) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	srv := s.server
	ln := s.listener
	s.server = nil
	s.listener = nil
	s.port = 0
	s.started = false
	clear(s.files)
	clear(s.arts)
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), localCastShutdownTimeout)
		defer cancel()
		err := srv.Shutdown(ctx)
		if err != nil {
			_ = srv.Close()
		}
		return err
	}
	if ln != nil {
		return ln.Close()
	}
	return nil
}

// SetLANIPsForTest overrides host LAN IP enumeration for deterministic offline tests.
func (s *LocalMediaServer) SetLANIPsForTest(fn func() []netip.Addr) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.lanIPsFn = fn
	s.mu.Unlock()
}

func (s *LocalMediaServer) lanIPs() []netip.Addr {
	s.mu.Lock()
	fn := s.lanIPsFn
	s.mu.Unlock()
	if fn == nil {
		fn = enumerateRankedLANIPv4s
	}
	return fn()
}

func (s *LocalMediaServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	setLocalMediaCORS(w)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	peerIP, ok := parsePeerIP(r.RemoteAddr)
	if !ok || !isLocalCastLANPeer(peerIP) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var (
		token string
		isArt bool
	)
	switch {
	case strings.HasPrefix(r.URL.Path, localCastPathPrefix):
		token = strings.TrimPrefix(r.URL.Path, localCastPathPrefix)
	case strings.HasPrefix(r.URL.Path, localArtPathPrefix):
		token = strings.TrimPrefix(r.URL.Path, localArtPathPrefix)
		isArt = true
	default:
		http.NotFound(w, r)
		return
	}
	if !isValidLocalCastToken(token) {
		http.NotFound(w, r)
		return
	}

	now := s.nowFn()
	s.mu.Lock()
	targetMap := s.files
	if isArt {
		targetMap = s.arts
	}
	entry, found := targetMap[token]
	if found && now.After(entry.expires) {
		delete(targetMap, token)
		found = false
	}
	s.mu.Unlock()
	if !found {
		http.NotFound(w, r)
		return
	}

	peerKey := peerIP.String()
	if !s.acquireStreamSlot(peerKey) {
		http.Error(w, "too many concurrent streams", http.StatusTooManyRequests)
		return
	}
	defer s.releaseStreamSlot(peerKey)

	f, err := os.Open(entry.absPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", fmt.Sprintf(`"%s-%d-%d"`, token[:12], info.Size(), info.ModTime().Unix()))

	sw := &localStallWriter{
		ResponseWriter: w,
		rc:             http.NewResponseController(w),
		timeout:        s.stallTimeout,
	}
	http.ServeContent(sw, r, "", info.ModTime(), f)
}

func (s *LocalMediaServer) acquireStreamSlot(peerKey string) bool {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if s.activeTotal >= s.maxStreams || s.activeByPeer[peerKey] >= s.maxPerClient {
		return false
	}
	s.activeTotal++
	s.activeByPeer[peerKey]++
	return true
}

func (s *LocalMediaServer) releaseStreamSlot(peerKey string) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if s.activeTotal > 0 {
		s.activeTotal--
	}
	if n := s.activeByPeer[peerKey]; n <= 1 {
		delete(s.activeByPeer, peerKey)
	} else {
		s.activeByPeer[peerKey] = n - 1
	}
}

func setLocalMediaCORS(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Range, If-Range, Accept, Content-Type")
	h.Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Length, Content-Range, ETag")
	h.Set("Access-Control-Max-Age", "600")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
}

// localStallWriter refreshes the socket write deadline on every write chunk so
// long tracks stream indefinitely while stalled clients time out after 90 s.
type localStallWriter struct {
	http.ResponseWriter
	rc      *http.ResponseController
	timeout time.Duration
}

func (w *localStallWriter) Write(p []byte) (int, error) {
	if w.rc != nil && w.timeout > 0 {
		_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	}
	return w.ResponseWriter.Write(p)
}

func (w *localStallWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func parsePeerIP(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func isLocalCastLANPeer(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

func validateContainedRegularFile(absPath string, allowedRoots []string) (string, os.FileInfo, error) {
	cleaned := strings.TrimSpace(absPath)
	if cleaned == "" {
		return "", nil, errors.New("empty local file path")
	}
	if len(allowedRoots) == 0 {
		return "", nil, errors.New("no allowed roots configured")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(cleaned))
	if err != nil {
		return "", nil, fmt.Errorf("resolve local file path: %w", err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", nil, fmt.Errorf("abs local file path: %w", err)
	}

	contained := false
	for _, root := range allowedRoots {
		r := strings.TrimSpace(root)
		if r == "" {
			continue
		}
		resolvedRoot, rErr := filepath.EvalSymlinks(filepath.Clean(r))
		if rErr != nil {
			continue
		}
		resolvedRoot, rErr = filepath.Abs(resolvedRoot)
		if rErr != nil {
			continue
		}
		rel, relErr := filepath.Rel(resolvedRoot, resolved)
		if relErr != nil {
			continue
		}
		if rel == "" || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		contained = true
		break
	}
	if !contained {
		return "", nil, errors.New("local file is outside allowed storage roots")
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, fmt.Errorf("stat local file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", nil, errors.New("local path is not a non-empty regular file")
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", nil, fmt.Errorf("open local file: %w", err)
	}
	_ = f.Close()
	return resolved, info, nil
}

func inferLocalMediaMIME(absPath, hint string, isArt bool) string {
	trimmed := strings.TrimSpace(hint)
	if idx := strings.IndexByte(trimmed, ';'); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	lowerHint := strings.ToLower(trimmed)
	if lowerHint != "" && lowerHint != "application/octet-stream" {
		if !isArt && strings.HasPrefix(lowerHint, "audio/") {
			return lowerHint
		}
		if isArt && strings.HasPrefix(lowerHint, "image/") {
			return lowerHint
		}
	}

	ext := strings.ToLower(filepath.Ext(absPath))
	if isArt {
		switch ext {
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".png":
			return "image/png"
		case ".webp":
			return "image/webp"
		}
	} else {
		switch ext {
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
		case ".wma":
			return "audio/x-ms-wma"
		}
	}

	if f, err := os.Open(absPath); err == nil {
		defer f.Close()
		var buf [512]byte
		if n, rErr := io.ReadFull(f, buf[:]); rErr == nil || errors.Is(rErr, io.ErrUnexpectedEOF) {
			if n > 0 {
				detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(buf[:n])))
				if isArt && strings.HasPrefix(detected, "image/") {
					return detected
				}
				if !isArt && strings.HasPrefix(detected, "audio/") {
					return detected
				}
			}
		}
	}
	if isArt {
		return "image/jpeg"
	}
	return "application/octet-stream"
}

func randomLocalCastToken() (string, error) {
	var raw [localCastTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func isValidLocalCastToken(token string) bool {
	if len(token) != localCastTokenBytes*2 {
		return false
	}
	for _, r := range token {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func pruneAndCapEntries(m map[string]localMediaEntry, now time.Time, maxEntries int) {
	for k, v := range m {
		if now.After(v.expires) {
			delete(m, k)
		}
	}
	for maxEntries > 0 && len(m) >= maxEntries {
		var (
			oldestKey string
			oldestExp time.Time
			hasOldest bool
		)
		for k, v := range m {
			if !hasOldest || v.expires.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expires
				hasOldest = true
			}
		}
		if !hasOldest {
			break
		}
		delete(m, oldestKey)
	}
}

// enumerateRankedLANIPv4s enumerates non-loopback UP LAN IPv4 addresses ranked
// physical-first (demoting container/VPN/virtual bridge interfaces to the end,
// matching Core M34.4).
func enumerateRankedLANIPv4s() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	type rankedIP struct {
		addr    netip.Addr
		virtual bool
		order   int
	}
	seen := make(map[netip.Addr]struct{})
	items := make([]rankedIP, 0, len(ifaces))
	order := 0
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, aErr := iface.Addrs()
		if aErr != nil {
			continue
		}
		isVirtual := isVirtualInterfaceName(iface.Name)
		for _, raw := range addrs {
			ipNet, ok := raw.(*net.IPNet)
			if !ok || ipNet == nil || ipNet.IP == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if !addr.Is4() || addr.IsLoopback() || addr.IsUnspecified() {
				continue
			}
			if !addr.IsPrivate() && !addr.IsLinkLocalUnicast() {
				continue
			}
			if _, dup := seen[addr]; dup {
				continue
			}
			seen[addr] = struct{}{}
			items = append(items, rankedIP{addr: addr, virtual: isVirtual, order: order})
			order++
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].virtual != items[j].virtual {
			return !items[i].virtual
		}
		return items[i].order < items[j].order
	})
	out := make([]netip.Addr, len(items))
	for i, it := range items {
		out[i] = it.addr
	}
	return out
}

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	virtualPrefixes := []string{
		"docker", "virbr", "br-", "veth", "cni", "flannel", "cali",
		"kube", "podman", "tailscale", "wg", "tun", "tap", "utun",
		"zt", "ham", "vboxnet", "vmnet", "lo", "dummy", "lxcbr", "incusbr",
	}
	for _, prefix := range virtualPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
