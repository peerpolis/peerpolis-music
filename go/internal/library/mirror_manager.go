package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

var (
	ErrMirrorDisabled        = errors.New("library mirror is disabled")
	ErrMirrorContentMismatch = errors.New("mirror content digest mismatch")
	ErrMirrorSizeMismatch    = errors.New("mirror file size mismatch")
	ErrMirrorUnsafePath      = errors.New("mirror relative path is unsafe")
	ErrMirrorBudgetExceeded  = errors.New("library mirror storage budget exceeded")
)

const defaultMirrorMaxBytes uint64 = 10 << 30

// MirrorMaterializeRequest describes one track file to materialize into the local library mirror.
type MirrorMaterializeRequest struct {
	ContentID     string
	RelPath       string
	StreamURL     string
	ExpectedBytes int64
	PinKind       string
	ScopeType     string
	ScopeID       string
	TrackKey      string
	PinID         string
	DaemonPinID   string
	PiecesRoot    string
	Artist        string
	Album         string
	Title         string
	TrackNo       int
	Ext           string
	OnProgress    func(done, total int64)
}

// MirrorEvictResult summarizes one mirror cache eviction pass.
type MirrorEvictResult struct {
	EvictedItems   int   `json:"evicted_items"`
	ReclaimedBytes int64 `json:"reclaimed_bytes"`
	RemainingBytes int64 `json:"remaining_bytes"`
}

type mirrorContentLockEntry struct {
	mu   sync.Mutex
	refs int
}

// MirrorManager coordinates deduplicated, budget-bounded local library mirroring
// when PeerPolis Music is connected to a remote peerpolisd daemon.
type MirrorManager struct {
	store        *MirrorStore
	offlineStore *OfflinePinStore

	cfgMu     sync.RWMutex
	mirrorDir string
	enabled   bool
	maxBytes  uint64

	opMu sync.Mutex // serializes eviction, destination placement, and budget checks

	contentMu    sync.Mutex
	contentLocks map[string]*mirrorContentLockEntry

	remoteMode      func() bool
	trustedOrigins  func() []string
	activeContentID func() map[string]bool
	httpClient      *http.Client
	now             func() time.Time
	dedupeHits      atomic.Int64
}

// NewMirrorManager constructs a MirrorManager targeting mirrorDir.
func NewMirrorManager(store *MirrorStore, mirrorDir string, enabled bool, maxBytes uint64) *MirrorManager {
	dir := strings.TrimSpace(mirrorDir)
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	if maxBytes == 0 {
		maxBytes = defaultMirrorMaxBytes
	}
	return &MirrorManager{
		store:        store,
		mirrorDir:    dir,
		enabled:      enabled,
		maxBytes:     maxBytes,
		contentLocks: make(map[string]*mirrorContentLockEntry),
		httpClient:   &http.Client{Timeout: 5 * time.Minute},
		now:          func() time.Time { return time.Now().UTC() },
	}
}

// WithRemoteMode installs the predicate that reports whether the active daemon is remote.
func (m *MirrorManager) WithRemoteMode(fn func() bool) *MirrorManager {
	if m != nil {
		m.remoteMode = fn
	}
	return m
}

// WithTrustedOrigins installs the provider of trusted non-loopback HTTP/HTTPS daemon origins.
func (m *MirrorManager) WithTrustedOrigins(fn func() []string) *MirrorManager {
	if m != nil {
		m.trustedOrigins = fn
	}
	return m
}

// WithHTTPClient overrides the HTTP client used for mirror downloads.
func (m *MirrorManager) WithHTTPClient(c *http.Client) *MirrorManager {
	if m != nil && c != nil {
		m.httpClient = c
	}
	return m
}

// WithActiveContentIDs installs a callback returning content_ids currently playing or buffered
// so bounded LRU eviction never deletes an actively playing track.
func (m *MirrorManager) WithActiveContentIDs(fn func() map[string]bool) *MirrorManager {
	if m != nil {
		m.activeContentID = fn
	}
	return m
}

// WithClock overrides the clock (used for deterministic tests).
func (m *MirrorManager) WithClock(fn func() time.Time) *MirrorManager {
	if m != nil && fn != nil {
		m.now = fn
	}
	return m
}

// WithOfflineStore attaches an OfflinePinStore so automatic eviction can update offline_pins.
func (m *MirrorManager) WithOfflineStore(s *OfflinePinStore) *MirrorManager {
	if m != nil {
		m.offlineStore = s
	}
	return m
}

// MirrorDir returns the configured local library mirror root directory.
func (m *MirrorManager) MirrorDir() string {
	if m == nil {
		return ""
	}
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.mirrorDir
}

// Enabled reports whether the local library mirror is enabled.
func (m *MirrorManager) Enabled() bool {
	if m == nil {
		return false
	}
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.enabled
}

// MaxBytes returns the configured storage budget for the mirror.
func (m *MirrorManager) MaxBytes() uint64 {
	if m == nil {
		return 0
	}
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.maxBytes
}

// IsRemoteMode reports whether the manager is currently operating in remote-daemon mirror mode.
func (m *MirrorManager) IsRemoteMode() bool {
	if m == nil || m.remoteMode == nil {
		return false
	}
	return m.remoteMode()
}

// SetConfig updates mirror directory, enabled flag, and byte budget for subsequent operations.
func (m *MirrorManager) SetConfig(dir string, enabled bool, maxBytes uint64) {
	if m == nil {
		return
	}
	cleanDir := strings.TrimSpace(dir)
	if cleanDir != "" {
		cleanDir = filepath.Clean(cleanDir)
	}
	if maxBytes == 0 {
		maxBytes = defaultMirrorMaxBytes
	}
	m.cfgMu.Lock()
	m.mirrorDir = cleanDir
	m.enabled = enabled
	m.maxBytes = maxBytes
	m.cfgMu.Unlock()
}

func (m *MirrorManager) lockContentID(contentID string) func() {
	m.contentMu.Lock()
	entry := m.contentLocks[contentID]
	if entry == nil {
		entry = &mirrorContentLockEntry{}
		m.contentLocks[contentID] = entry
	}
	entry.refs++
	m.contentMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.contentMu.Lock()
		entry.refs--
		if entry.refs <= 0 {
			delete(m.contentLocks, contentID)
		}
		m.contentMu.Unlock()
	}
}

// SanitizeMirrorRelPath validates and normalizes a daemon-supplied relative library path,
// rejecting path traversal, absolute paths, backslashes, Windows drive prefixes, NUL bytes,
// empty/dot segments, and control characters while preserving clean Unicode Artist/Album/Track paths.
func SanitizeMirrorRelPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrMirrorUnsafePath
	}
	if strings.ContainsRune(trimmed, 0) || strings.ContainsRune(trimmed, '\\') {
		return "", ErrMirrorUnsafePath
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return "", ErrMirrorUnsafePath
		}
	}
	if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) {
		return "", ErrMirrorUnsafePath
	}
	if hasWindowsDrivePrefix(trimmed) {
		return "", ErrMirrorUnsafePath
	}
	parts := strings.Split(trimmed, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || strings.TrimSpace(seg) == "" || seg == "." || seg == ".." {
			return "", ErrMirrorUnsafePath
		}
		if hasWindowsDrivePrefix(seg) {
			return "", ErrMirrorUnsafePath
		}
		cleanParts = append(cleanParts, seg)
	}
	if len(cleanParts) == 0 {
		return "", ErrMirrorUnsafePath
	}
	return strings.Join(cleanParts, "/"), nil
}

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// BuildFallbackMirrorRelPath constructs a safe Artist/Album/Track relative path when the daemon
// did not provide one.
func BuildFallbackMirrorRelPath(artist, album, title string, trackNo int, ext string) string {
	safeArtist := sanitizeMirrorSegment(artist, "Unknown Artist")
	safeAlbum := sanitizeMirrorSegment(album, "Unknown Album")
	safeTitle := sanitizeMirrorSegment(title, "Unknown Track")

	normExt := strings.ToLower(strings.TrimSpace(ext))
	if normExt == "" {
		normExt = ".audio"
	} else if !strings.HasPrefix(normExt, ".") {
		normExt = "." + normExt
	}
	if strings.ContainsAny(normExt, "/\\:\x00") || normExt == "." || normExt == ".." {
		normExt = ".audio"
	}

	fileName := safeTitle + normExt
	if trackNo > 0 {
		fileName = fmt.Sprintf("%02d - %s%s", trackNo, safeTitle, normExt)
	}
	rel := path.Join(safeArtist, safeAlbum, fileName)
	if cleaned, err := SanitizeMirrorRelPath(rel); err == nil {
		return cleaned
	}
	return path.Join("Unknown Artist", "Unknown Album", "track"+normExt)
}

func sanitizeMirrorSegment(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f || unicode.IsControl(r):
			b.WriteByte('_')
		case r == '/' || r == '\\' || r == 0:
			b.WriteByte('-')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." || hasWindowsDrivePrefix(out) {
		return fallback
	}
	return out
}

// ValidateMirrorDirPath validates candidate mirror directory paths using the same syntax rules
// as client offline storage directories.
func ValidateMirrorDirPath(dir string) error {
	return ValidateOfflineDirPath(dir)
}

// ProbeMirrorDir validates, optionally creates, and probes disk space/writability for dir.
func ProbeMirrorDir(dir string, createIfMissing bool) OfflineDirProbe {
	return ProbeOfflineDir(dir, createIfMissing)
}

// Materialize ensures one track is present in the local library mirror, deduplicating across
// overlapping pin scopes, verifying size and SHA-256 content_id, enforcing max_bytes via bounded
// LRU eviction of evictable items, and storing the file under mirrorDir/Artist/Album/Track.
func (m *MirrorManager) Materialize(ctx context.Context, req MirrorMaterializeRequest) (*MirrorItem, bool, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return nil, false, errors.New("mirror manager is not initialized")
	}

	m.cfgMu.RLock()
	mirrorDir := m.mirrorDir
	enabled := m.enabled
	maxBytes := m.maxBytes
	m.cfgMu.RUnlock()

	if !enabled {
		return nil, false, ErrMirrorDisabled
	}
	if err := ValidateMirrorDirPath(mirrorDir); err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrMirrorUnsafePath, err)
	}
	mirrorDir = filepath.Clean(mirrorDir)

	var (
		cleanRel string
		err      error
	)
	if strings.TrimSpace(req.RelPath) != "" {
		cleanRel, err = SanitizeMirrorRelPath(req.RelPath)
		if err != nil {
			return nil, false, err
		}
	} else {
		cleanRel = BuildFallbackMirrorRelPath(req.Artist, req.Album, req.Title, req.TrackNo, req.Ext)
	}

	contentID := normalizeContentID(req.ContentID)
	var unlockContent func()
	if contentID != "" {
		unlockContent = m.lockContentID(contentID)
		defer unlockContent()

		if existing, deduped, dErr := m.tryDedupeExisting(ctx, mirrorDir, contentID, req); dErr == nil && deduped {
			return existing, true, nil
		}
	}

	streamURL := strings.TrimSpace(req.StreamURL)
	var origins []string
	if m.trustedOrigins != nil {
		origins = m.trustedOrigins()
	}
	if !IsTrustedStreamURL(streamURL, origins) {
		return nil, false, ErrOfflineUnsafeURL
	}

	if err := ensureMirrorRootSafe(mirrorDir); err != nil {
		return nil, false, err
	}
	stagingDir := filepath.Join(mirrorDir, ".mirror-staging")
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create mirror staging dir: %w", err)
	}

	tmpPath, written, actualDigest, dlErr := m.downloadToStaging(ctx, stagingDir, streamURL, req.ExpectedBytes, req.OnProgress)
	if dlErr != nil {
		return nil, false, dlErr
	}
	cleanupTemp := true
	defer func() {
		if cleanupTemp && tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	if written <= 0 {
		return nil, false, ErrMirrorSizeMismatch
	}
	if req.ExpectedBytes > 0 && written != req.ExpectedBytes {
		return nil, false, fmt.Errorf("%w: got %d bytes, expected %d", ErrMirrorSizeMismatch, written, req.ExpectedBytes)
	}
	actualContentID := "sha256:" + actualDigest
	if contentID != "" && actualContentID != contentID {
		return nil, false, fmt.Errorf("%w: got %s, expected %s", ErrMirrorContentMismatch, actualContentID, contentID)
	}
	if contentID == "" {
		contentID = actualContentID
		unlockPost := m.lockContentID(contentID)
		defer unlockPost()

		if existing, deduped, dErr := m.tryDedupeExisting(ctx, mirrorDir, contentID, req); dErr == nil && deduped {
			return existing, true, nil
		}
	}

	m.opMu.Lock()
	defer m.opMu.Unlock()

	if maxBytes > 0 {
		if err := m.ensureBudgetForNewBytesLocked(ctx, contentID, written, maxBytes); err != nil {
			return nil, false, err
		}
	}

	destRel, destPath, err := m.resolveSafeDestPathLocked(ctx, mirrorDir, cleanRel, contentID)
	if err != nil {
		return nil, false, err
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		return nil, false, fmt.Errorf("promote mirror file: %w", err)
	}
	cleanupTemp = false

	pinKind := NormalizePinKind(req.PinKind)
	item := MirrorItem{
		ContentID:   contentID,
		RelPath:     destRel,
		MirrorRoot:  mirrorDir,
		LocalPath:   destPath,
		SizeBytes:   written,
		PinKind:     pinKind,
		State:       MirrorStatePresent,
		DaemonPinID: strings.TrimSpace(req.DaemonPinID),
		PiecesRoot:  strings.TrimSpace(req.PiecesRoot),
		Artist:      strings.TrimSpace(req.Artist),
		Album:       strings.TrimSpace(req.Album),
		Title:       strings.TrimSpace(req.Title),
	}
	ref := MirrorRef{
		ScopeType: req.ScopeType,
		ScopeID:   req.ScopeID,
		TrackKey:  req.TrackKey,
		ContentID: contentID,
		PinID:     req.PinID,
		PinKind:   pinKind,
	}
	saved, err := m.store.UpsertItemAndRef(ctx, item, ref)
	if err != nil {
		_ = os.Remove(destPath)
		pruneEmptyMirrorDirs(mirrorDir, filepath.Dir(destPath))
		return nil, false, err
	}
	return &saved, false, nil
}

func (m *MirrorManager) tryDedupeExisting(ctx context.Context, mirrorDir, contentID string, req MirrorMaterializeRequest) (*MirrorItem, bool, error) {
	existing, found, err := m.store.GetItem(ctx, contentID)
	if err != nil || !found || existing == nil {
		return nil, false, err
	}
	if existing.State != MirrorStatePresent {
		return nil, false, nil
	}
	if filepath.Clean(existing.MirrorRoot) != filepath.Clean(mirrorDir) {
		return nil, false, nil
	}
	if !isPathWithinDir(mirrorDir, existing.LocalPath) {
		return nil, false, nil
	}
	info, statErr := os.Lstat(existing.LocalPath)
	if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, false, nil
	}
	if existing.SizeBytes > 0 && info.Size() != existing.SizeBytes {
		return nil, false, nil
	}
	if req.ExpectedBytes > 0 && info.Size() != req.ExpectedBytes {
		return nil, false, nil
	}

	if strings.TrimSpace(req.ScopeType) != "" && strings.TrimSpace(req.TrackKey) != "" {
		if err := m.store.AddRef(ctx, MirrorRef{
			ScopeType: req.ScopeType,
			ScopeID:   req.ScopeID,
			TrackKey:  req.TrackKey,
			ContentID: contentID,
			PinID:     req.PinID,
			PinKind:   NormalizePinKind(req.PinKind),
		}); err != nil {
			return nil, false, err
		}
	} else {
		_ = m.store.Touch(ctx, contentID)
	}
	m.dedupeHits.Add(1)
	updated, _, err := m.store.GetItem(ctx, contentID)
	if err != nil {
		return nil, false, err
	}
	return updated, true, nil
}

func ensureMirrorRootSafe(mirrorDir string) error {
	info, err := os.Lstat(mirrorDir)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: mirror root is a symlink", ErrMirrorUnsafePath)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: mirror root is not a directory", ErrMirrorUnsafePath)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat mirror root: %w", err)
	}
	if mkErr := os.MkdirAll(mirrorDir, 0o700); mkErr != nil {
		return fmt.Errorf("create mirror root: %w", mkErr)
	}
	return nil
}

// ensureSafeMirrorPathComponents verifies that no existing component below mirrorDir
// is a symbolic link and creates parent directories safely.
func ensureSafeMirrorDestPath(mirrorDir, relPath string) (string, error) {
	cleanRoot := filepath.Clean(mirrorDir)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("resolve mirror root: %w", err)
	}
	parts := strings.Split(relPath, "/")
	if len(parts) == 0 {
		return "", ErrMirrorUnsafePath
	}

	cur := cleanRoot
	for i := 0; i < len(parts)-1; i++ {
		cur = filepath.Join(cur, parts[i])
		info, lErr := os.Lstat(cur)
		if lErr == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return "", fmt.Errorf("%w: symlink or non-directory component %q", ErrMirrorUnsafePath, parts[i])
			}
			continue
		}
		if !errors.Is(lErr, os.ErrNotExist) {
			return "", fmt.Errorf("inspect mirror path %q: %w", cur, lErr)
		}
		if mkErr := os.Mkdir(cur, 0o750); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return "", fmt.Errorf("create mirror subdir %q: %w", cur, mkErr)
		}
		info, lErr = os.Lstat(cur)
		if lErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("%w: unsafe directory component %q", ErrMirrorUnsafePath, parts[i])
		}
	}

	destPath := filepath.Join(cur, parts[len(parts)-1])
	if info, lErr := os.Lstat(destPath); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			return "", fmt.Errorf("%w: destination is a symlink or directory", ErrMirrorUnsafePath)
		}
	}
	if !isPathWithinDir(realRoot, destPath) {
		return "", fmt.Errorf("%w: destination escapes mirror root", ErrMirrorUnsafePath)
	}
	return destPath, nil
}

func (m *MirrorManager) resolveSafeDestPathLocked(ctx context.Context, mirrorDir, cleanRel, contentID string) (string, string, error) {
	candidateRel := cleanRel
	ext := path.Ext(cleanRel)
	stem := strings.TrimSuffix(cleanRel, ext)
	shortHex := strings.TrimPrefix(contentID, "sha256:")
	if len(shortHex) > 8 {
		shortHex = shortHex[:8]
	}

	for attempt := 0; attempt < 64; attempt++ {
		destPath, err := ensureSafeMirrorDestPath(mirrorDir, candidateRel)
		if err != nil {
			return "", "", err
		}
		collision := false
		if existing, found, gErr := m.store.GetItemByPath(ctx, destPath); gErr == nil && found && existing != nil {
			if existing.ContentID != contentID {
				collision = true
			}
		} else if _, statErr := os.Lstat(destPath); statErr == nil {
			// File exists on disk without a matching content_id item in DB.
			collision = true
		}
		if !collision {
			return candidateRel, destPath, nil
		}
		if attempt == 0 {
			candidateRel = fmt.Sprintf("%s [%s]%s", stem, shortHex, ext)
		} else {
			candidateRel = fmt.Sprintf("%s [%s-%d]%s", stem, shortHex, attempt+1, ext)
		}
	}
	return "", "", fmt.Errorf("%w: could not allocate unique path for %q", ErrMirrorUnsafePath, cleanRel)
}

func (m *MirrorManager) downloadToStaging(
	ctx context.Context,
	stagingDir, streamURL string,
	expectedBytes int64,
	onProgress func(done, total int64),
) (tmpPath string, written int64, shaHex string, err error) {
	tmpFile, err := os.CreateTemp(stagingDir, "mirror-*.tmp")
	if err != nil {
		return "", 0, "", fmt.Errorf("create mirror staging file: %w", err)
	}
	tmpPath = tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	mw := io.MultiWriter(tmpFile, hasher)

	lower := strings.ToLower(streamURL)
	switch {
	case strings.HasPrefix(lower, "file://"):
		parsed, pErr := url.Parse(streamURL)
		if pErr != nil {
			cleanup()
			return "", 0, "", fmt.Errorf("parse file url: %w", pErr)
		}
		src, oErr := os.Open(parsed.Path)
		if oErr != nil {
			cleanup()
			return "", 0, "", fmt.Errorf("open mirror file source: %w", oErr)
		}
		total := expectedBytes
		if total <= 0 {
			if info, stErr := src.Stat(); stErr == nil {
				total = info.Size()
			}
		}
		n, cErr := copyWithProgress(ctx, mw, src, total, onProgress)
		_ = src.Close()
		if cErr != nil {
			cleanup()
			return "", 0, "", cErr
		}
		written = n

	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
		n, hErr := m.downloadHTTPToWriter(ctx, mw, streamURL, expectedBytes, onProgress)
		if hErr != nil {
			cleanup()
			return "", 0, "", hErr
		}
		written = n

	default:
		cleanup()
		return "", 0, "", ErrOfflineUnsafeURL
	}

	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("close mirror staging file: %w", err)
	}
	return tmpPath, written, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (m *MirrorManager) downloadHTTPToWriter(
	ctx context.Context,
	dst io.Writer,
	streamURL string,
	expectedBytes int64,
	onProgress func(done, total int64),
) (int64, error) {
	client := m.httpClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}

	var (
		offset     int64
		totalKnown int64 = expectedBytes
	)

	for chunkIdx := 0; chunkIdx < 1024; chunkIdx++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
		if err != nil {
			return offset, fmt.Errorf("create mirror download request: %w", err)
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := client.Do(req)
		if err != nil {
			return offset, fmt.Errorf("download mirror stream: %w", err)
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			return offset, fmt.Errorf("download mirror stream returned HTTP %d", resp.StatusCode)
		}

		var rangeEnd, rangeTotal int64
		hasRange := false
		if resp.StatusCode == http.StatusPartialContent {
			if _, end, total, ok := parseContentRangeHeader(resp.Header.Get("Content-Range")); ok {
				hasRange = true
				rangeEnd = end
				rangeTotal = total
				if total > 0 {
					totalKnown = total
				}
			}
		}
		if totalKnown <= 0 && resp.ContentLength > 0 {
			totalKnown = offset + resp.ContentLength
		}

		n, copyErr := copyChunkWithProgress(ctx, dst, resp.Body, offset, totalKnown, onProgress)
		_ = resp.Body.Close()
		if copyErr != nil {
			return offset + n, copyErr
		}
		offset += n
		if resp.StatusCode == http.StatusOK || !hasRange || rangeTotal <= 0 || offset >= rangeTotal || rangeEnd+1 >= rangeTotal || n == 0 {
			break
		}
	}
	return offset, nil
}

func parseContentRangeHeader(raw string) (start, end, total int64, ok bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(raw), "bytes ") {
		return 0, 0, 0, false
	}
	spec := strings.TrimSpace(raw[6:])
	slash := strings.IndexByte(spec, '/')
	if slash < 0 {
		return 0, 0, 0, false
	}
	rangePart := strings.TrimSpace(spec[:slash])
	totalPart := strings.TrimSpace(spec[slash+1:])
	dash := strings.IndexByte(rangePart, '-')
	if dash < 0 {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	e, err2 := strconv.ParseInt(strings.TrimSpace(rangePart[dash+1:]), 10, 64)
	if err1 != nil || err2 != nil || s < 0 || e < s {
		return 0, 0, 0, false
	}
	if totalPart != "*" {
		t, err3 := strconv.ParseInt(totalPart, 10, 64)
		if err3 != nil || t <= 0 {
			return 0, 0, 0, false
		}
		total = t
	}
	return s, e, total, true
}

func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, total int64, onProgress func(done, total int64)) (int64, error) {
	return copyChunkWithProgress(ctx, dst, src, 0, total, onProgress)
}

func copyChunkWithProgress(ctx context.Context, dst io.Writer, src io.Reader, baseOffset, total int64, onProgress func(done, total int64)) (int64, error) {
	buf := make([]byte, 64*1024)
	var written int64
	lastEmit := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			wn, writeErr := dst.Write(buf[:n])
			written += int64(wn)
			if writeErr != nil {
				return written, fmt.Errorf("write mirror file: %w", writeErr)
			}
			if wn != n {
				return written, io.ErrShortWrite
			}
			if onProgress != nil && time.Since(lastEmit) >= 150*time.Millisecond {
				lastEmit = time.Now()
				onProgress(baseOffset+written, total)
			}
		}
		if readErr == io.EOF {
			if onProgress != nil && written > 0 {
				onProgress(baseOffset+written, total)
			}
			return written, nil
		}
		if readErr != nil {
			return written, fmt.Errorf("read mirror stream: %w", readErr)
		}
	}
}

func (m *MirrorManager) activeProtectedSet(extra map[string]bool) map[string]bool {
	out := make(map[string]bool)
	if m.activeContentID != nil {
		for k, v := range m.activeContentID() {
			if v {
				if norm := normalizeContentID(k); norm != "" {
					out[norm] = true
				}
			}
		}
	}
	for k, v := range extra {
		if v {
			if norm := normalizeContentID(k); norm != "" {
				out[norm] = true
			}
		}
	}
	return out
}

func (m *MirrorManager) ensureBudgetForNewBytesLocked(ctx context.Context, incomingContentID string, incomingBytes int64, maxBytes uint64) error {
	if maxBytes == 0 {
		return nil
	}
	stats, err := m.store.Stats(ctx)
	if err != nil {
		return err
	}
	if uint64(incomingBytes) > maxBytes {
		return ErrMirrorBudgetExceeded
	}
	currentUsed := stats.TotalBytes
	if existing, ok, gErr := m.store.GetItem(ctx, incomingContentID); gErr == nil && ok && existing != nil && existing.State == MirrorStatePresent {
		// Replacing an existing item in place reuses its size slot.
		currentUsed -= existing.SizeBytes
		if currentUsed < 0 {
			currentUsed = 0
		}
	}
	if uint64(currentUsed+incomingBytes) <= maxBytes {
		return nil
	}

	protected := m.activeProtectedSet(map[string]bool{incomingContentID: true})
	candidates, err := m.store.ListEvictableLRU(ctx)
	if err != nil {
		return err
	}

	var reclaimable int64
	evictList := make([]MirrorItem, 0, len(candidates))
	for _, it := range candidates {
		if it.PinKind == PinKindDeliberate || it.DeliberateRefs > 0 {
			continue
		}
		if protected[normalizeContentID(it.ContentID)] {
			continue
		}
		evictList = append(evictList, it)
		reclaimable += it.SizeBytes
	}
	if uint64(currentUsed-reclaimable+incomingBytes) > maxBytes {
		return ErrMirrorBudgetExceeded
	}

	for _, it := range evictList {
		if uint64(currentUsed+incomingBytes) <= maxBytes {
			break
		}
		reclaimed, evErr := m.evictSingleItemLocked(ctx, m.offlineStore, it)
		if evErr != nil {
			return evErr
		}
		if it.SizeBytes > 0 {
			currentUsed -= it.SizeBytes
		} else {
			currentUsed -= reclaimed
		}
		if currentUsed < 0 {
			currentUsed = 0
		}
	}
	if uint64(currentUsed+incomingBytes) > maxBytes {
		return ErrMirrorBudgetExceeded
	}
	return nil
}

func (m *MirrorManager) evictSingleItemLocked(ctx context.Context, offlineStore *OfflinePinStore, item MirrorItem) (int64, error) {
	var reclaimed int64
	if item.LocalPath != "" && item.MirrorRoot != "" && isPathWithinDir(item.MirrorRoot, item.LocalPath) {
		if info, err := os.Lstat(item.LocalPath); err == nil && info.Mode().IsRegular() {
			if rmErr := os.Remove(item.LocalPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return 0, fmt.Errorf("remove evicted mirror file %q: %w", item.LocalPath, rmErr)
			}
			reclaimed = info.Size()
			pruneEmptyMirrorDirs(item.MirrorRoot, filepath.Dir(item.LocalPath))
		}
	}
	if reclaimed == 0 && item.SizeBytes > 0 {
		reclaimed = item.SizeBytes
	}
	if err := m.store.DeleteRefsForContent(ctx, item.ContentID); err != nil {
		return reclaimed, err
	}
	if err := m.store.SetItemState(ctx, item.ContentID, MirrorStateEvicted); err != nil {
		return reclaimed, err
	}
	if offlineStore != nil {
		if err := offlineStore.MarkMirrorContentMissing(ctx, item.ContentID, true); err != nil {
			return reclaimed, err
		}
	}
	return reclaimed, nil
}

// UnpinMirrorRefs removes matching refs from library_mirror_refs; only when an item's
// remaining ref count reaches 0 does it remove the regular file inside mirrorRoot,
// prune empty parent directories up to mirrorRoot, and delete the MirrorItem row.
func (m *MirrorManager) UnpinMirrorRefs(ctx context.Context, pinID, scopeType, scopeID, trackKey string) (removedFiles int, reclaimedBytes int64, err error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return 0, 0, errors.New("mirror manager is not initialized")
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()

	_, zeroRefItems, err := m.store.RemoveRefsByScopeOrPin(ctx, pinID, scopeType, scopeID, trackKey)
	if err != nil {
		return 0, 0, err
	}
	for _, item := range zeroRefItems {
		deletedOnDisk := false
		if item.LocalPath != "" && item.MirrorRoot != "" && isPathWithinDir(item.MirrorRoot, item.LocalPath) {
			if info, lErr := os.Lstat(item.LocalPath); lErr == nil {
				if info.Mode().IsRegular() {
					if rmErr := os.Remove(item.LocalPath); rmErr == nil {
						removedFiles++
						reclaimedBytes += info.Size()
						deletedOnDisk = true
						pruneEmptyMirrorDirs(item.MirrorRoot, filepath.Dir(item.LocalPath))
					}
				}
			} else if errors.Is(lErr, os.ErrNotExist) {
				deletedOnDisk = true
			}
		} else {
			deletedOnDisk = true
		}
		if deletedOnDisk {
			_ = m.store.DeleteItem(ctx, item.ContentID)
		}
	}
	return removedFiles, reclaimedBytes, nil
}

// Evict removes oldest-accessed evictable mirror items down to max_bytes (or all evictable items
// when evictAllCache is true), protecting deliberate pins and activeContentIDs/extraProtected.
func (m *MirrorManager) Evict(ctx context.Context, offlineStore *OfflinePinStore, evictAllCache bool, extraProtected map[string]bool) (MirrorEvictResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return MirrorEvictResult{}, errors.New("mirror manager is not initialized")
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()

	maxBytes := m.MaxBytes()
	stats, err := m.store.Stats(ctx)
	if err != nil {
		return MirrorEvictResult{}, err
	}
	if !evictAllCache && (maxBytes == 0 || uint64(stats.TotalBytes) <= maxBytes) {
		return MirrorEvictResult{RemainingBytes: stats.TotalBytes}, nil
	}

	protected := m.activeProtectedSet(extraProtected)
	candidates, err := m.store.ListEvictableLRU(ctx)
	if err != nil {
		return MirrorEvictResult{}, err
	}

	var res MirrorEvictResult
	currentTotal := stats.TotalBytes
	for _, it := range candidates {
		if !evictAllCache && uint64(currentTotal) <= maxBytes {
			break
		}
		if it.PinKind == PinKindDeliberate || it.DeliberateRefs > 0 {
			continue
		}
		if protected[normalizeContentID(it.ContentID)] {
			continue
		}
		reclaimed, evErr := m.evictSingleItemLocked(ctx, offlineStore, it)
		if evErr != nil {
			return res, evErr
		}
		res.EvictedItems++
		res.ReclaimedBytes += reclaimed
		if it.SizeBytes > 0 {
			currentTotal -= it.SizeBytes
		} else {
			currentTotal -= reclaimed
		}
		if currentTotal < 0 {
			currentTotal = 0
		}
	}
	if after, aErr := m.store.Stats(ctx); aErr == nil {
		res.RemainingBytes = after.TotalBytes
	} else {
		res.RemainingBytes = currentTotal
	}
	return res, nil
}

// Stats returns mirror storage counts, config state, dedupe stats, and filesystem free space.
func (m *MirrorManager) Stats(ctx context.Context) (MirrorStats, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return MirrorStats{}, errors.New("mirror manager is not initialized")
	}
	st, err := m.store.Stats(ctx)
	if err != nil {
		return MirrorStats{}, err
	}
	m.cfgMu.RLock()
	st.MirrorDir = m.mirrorDir
	st.Enabled = m.enabled
	st.MaxBytes = m.maxBytes
	m.cfgMu.RUnlock()

	if hits := int(m.dedupeHits.Load()); hits > st.DedupeHits {
		st.DedupeHits = hits
	}
	if st.MirrorDir != "" {
		st.FreeBytes, st.DiskTotalBytes, st.SpaceSupported = DiskSpace(st.MirrorDir)
	}
	return st, nil
}

func pruneEmptyMirrorDirs(mirrorRoot, dir string) {
	rootClean := filepath.Clean(mirrorRoot)
	cur := filepath.Clean(dir)
	for cur != rootClean && cur != "." && cur != string(filepath.Separator) && isPathWithinDir(rootClean, cur) {
		if filepath.Base(cur) == ".mirror-staging" {
			break
		}
		if err := os.Remove(cur); err != nil {
			break
		}
		cur = filepath.Dir(cur)
	}
}
