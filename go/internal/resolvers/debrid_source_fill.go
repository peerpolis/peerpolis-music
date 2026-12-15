package resolvers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// Core M18 owner-side fill worker.
//
// The owner's client is the only holder of the provider key: this worker receives
// a hash-only fill event, resolves the torrent file through the local daemon's
// public-client inspect RPC, mints a provider link with the owner's own account,
// and hands the link to the existing loopback OpenDebridPublicStream RPC. The
// link and key never leave this process; success is inferred by the daemon through
// the transfer it observes, so this worker never reports success.
//
// The event carries no file path (Core M18 contract), therefore fills only work
// for torrents whose metadata is discoverable through the owner's daemon. That
// limitation is explicit: when inspect fails the fill is declined with a
// category instead of inventing file-index semantics in the client.

const (
	// sourceFillMaxExpectedBytes mirrors the daemon default max_file_bytes. It is
	// only a client safety cap because M18 does not expose the effective limit.
	sourceFillMaxExpectedBytes = 8 << 30
	// sourceFillMaxMetainfo bounds the optional metainfo carried by the event.
	sourceFillMaxMetainfo = 2 << 20
	// sourceFillMaxFilePath caps the daemon-resolved display path accepted from
	// an event; it is display-only and never joined to a local filesystem path.
	sourceFillMaxFilePath = 4096
	// sourceFillMaxFileIndex is a defensive upper bound for file_index.
	sourceFillMaxFileIndex = 1_000_000
	// sourceFillSeenTTL bounds request-id dedupe memory.
	sourceFillSeenTTL = 35 * time.Minute
	// sourceFillSeenMax bounds the dedupe LRU.
	sourceFillSeenMax = 512

	sourceFillInspectTimeout  = 20 * time.Second
	sourceFillInspectDeadline = 25 * time.Second
	sourceFillLinkDeadline    = 60 * time.Second
	sourceFillHandoffDeadline = 30 * time.Second
	// sourceFillProviderAttempts bounds how many opted-in providers one fill may
	// touch, so a failure cannot fan out across every account.
	sourceFillProviderAttempts = 2
)

// SourceFillControl is the daemon-side surface the owner fill worker needs. It is
// satisfied by *daemon.Client and kept narrow for hermetic tests.
type SourceFillControl interface {
	InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error)
	OpenDebridPublicStream(ctx context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error)
	ReportDebridSourceFill(ctx context.Context, req *pbv1.ReportDebridSourceFillRequest) (*pbv1.ReportDebridSourceFillResponse, error)
	CloseTransfer(ctx context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error)
	IsConnected() bool
	LocalDaemon() bool
}

// SourceFillJob is a validated fill event.
type SourceFillJob struct {
	RequestID       string
	InfoHash        string
	FileIndex       int32
	ExpectedSize    uint64
	ExpiresAt       time.Time
	RequesterUserID string
	RequesterPeerID string
	HasMetainfo     bool
	Key             string

	// Core M18.1 daemon-resolved file identity. When FilePath is non-empty the
	// worker must mint the provider link from it directly (no public-swarm
	// inspect). MetadataSource distinguishes a 0.20+ event (NONE means "no
	// usable metainfo anywhere") from a legacy event (UNSPECIFIED).
	FilePath       string
	FileSize       uint64
	MimeType       string
	MetadataSource pbv1.DebridSourceMetadataSource
	Metainfo       []byte
}

// SourceFillOutcome is the result of one fill attempt.
type SourceFillOutcome struct {
	TransferID string
	ProviderID string
	Category   string
	Err        error
}

// HandedOff reports whether the fill reached OpenDebridPublicStream.
func (o SourceFillOutcome) HandedOff() bool { return o.TransferID != "" && o.Category == "" }

// SourceFillWorker validates, dedupes and executes owner-side fills.
type SourceFillWorker struct {
	control     SourceFillControl
	logger      *slog.Logger
	clock       func() time.Time
	metainfoDir func() string
	lookup      *MetaInfoLookup
	lookupOn    func() bool

	mu     sync.Mutex
	seen   map[string]time.Time
	active map[string]struct{}
}

// NewSourceFillWorker constructs a worker. control is required.
func NewSourceFillWorker(control SourceFillControl, logger *slog.Logger) *SourceFillWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &SourceFillWorker{
		control: control,
		logger:  logger,
		clock:   func() time.Time { return time.Now().UTC() },
		seen:    make(map[string]time.Time),
		active:  make(map[string]struct{}),
	}
}

// WithClock overrides the clock for deterministic tests.
func (w *SourceFillWorker) WithClock(fn func() time.Time) *SourceFillWorker {
	if w != nil && fn != nil {
		w.clock = fn
	}
	return w
}

// FillKey returns the single-flight key for one torrent file.
func FillKey(infoHash string, fileIndex int32) string {
	return strings.ToLower(strings.TrimSpace(infoHash)) + "|" + fmt.Sprintf("%d", fileIndex)
}

// SetMetainfoDirProvider installs an optional owner-side directory that may hold
// hash-named .torrent files (<info_hash>.torrent). The fill worker treats it as
// a local metainfo source for dead torrents; anything read is size capped and
// verified by the daemon before use.
func (w *SourceFillWorker) SetMetainfoDirProvider(provider func() string) {
	if w == nil {
		return
	}
	w.metainfoDir = provider
}

// SetMetainfoLookup installs the UI M26.7 lookup chain. indexerEnabled is read
// per fill so a setting change applies without rebuilding the worker.
func (w *SourceFillWorker) SetMetainfoLookup(lookup *MetaInfoLookup, indexerEnabled func() bool) {
	if w == nil {
		return
	}
	w.lookup = lookup
	w.lookupOn = indexerEnabled
}

// localMetainfo returns verified-by-daemon-later metainfo bytes from the owner's
// local metadata directory, or nil. It never logs paths or hashes.
func (w *SourceFillWorker) localMetainfo(infoHash string) []byte {
	if w == nil || w.metainfoDir == nil {
		return nil
	}
	dir := strings.TrimSpace(w.metainfoDir())
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if dir == "" || hash == "" {
		return nil
	}
	filePath := filepath.Join(dir, hash+".torrent")
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > sourceFillMaxMetainfo {
		return nil
	}
	raw, err := os.ReadFile(filePath)
	if err != nil || len(raw) == 0 || len(raw) > sourceFillMaxMetainfo {
		return nil
	}
	return raw
}

// Begin validates an event and claims its single-flight slot. It returns:
//   - ok=false, category="" when the event is a duplicate and must be ignored;
//   - ok=false, category!="" when the event is invalid and should be declined;
//   - ok=true with a job when the caller owns the fill and must call Finish.
func (w *SourceFillWorker) Begin(ev *pbv1.DebridSourceFillEvent) (SourceFillJob, string, bool) {
	if w == nil {
		return SourceFillJob{}, "INTERNAL", false
	}
	job, category := w.validate(ev)
	if category != "" {
		return SourceFillJob{}, category, false
	}
	now := w.clock()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gcSeenLocked(now)
	if _, dup := w.seen[job.RequestID]; dup {
		return SourceFillJob{}, "", false
	}
	if _, busy := w.active[job.Key]; busy {
		// The daemon already dedupes per (hash,index); this is defense after a
		// reconnect/replay. Ignore rather than reporting a failure for the peer.
		return SourceFillJob{}, "", false
	}
	w.seen[job.RequestID] = now
	w.active[job.Key] = struct{}{}
	return job, "", true
}

// Finish releases the single-flight slot for job.
func (w *SourceFillWorker) Finish(job SourceFillJob) {
	if w == nil || job.Key == "" {
		return
	}
	w.mu.Lock()
	delete(w.active, job.Key)
	w.mu.Unlock()
}

func (w *SourceFillWorker) gcSeenLocked(now time.Time) {
	for id, at := range w.seen {
		if now.Sub(at) > sourceFillSeenTTL {
			delete(w.seen, id)
		}
	}
	// Bounded map: if still too large, drop the oldest entries.
	for len(w.seen) > sourceFillSeenMax {
		oldestID := ""
		var oldest time.Time
		for id, at := range w.seen {
			if oldestID == "" || at.Before(oldest) {
				oldestID, oldest = id, at
			}
		}
		if oldestID == "" {
			break
		}
		delete(w.seen, oldestID)
	}
}

func (w *SourceFillWorker) validate(ev *pbv1.DebridSourceFillEvent) (SourceFillJob, string) {
	if ev == nil {
		return SourceFillJob{}, "INTERNAL"
	}
	requestID := strings.TrimSpace(ev.GetRequestId())
	if requestID == "" || len(requestID) > 128 {
		return SourceFillJob{}, "INTERNAL"
	}
	if strings.TrimSpace(ev.GetRequesterUserId()) == "" || strings.TrimSpace(ev.GetRequesterPeerId()) == "" {
		// The daemon derives these from a verified device certificate; an empty
		// value means a broken event, never a reason to guess.
		return SourceFillJob{}, "INTERNAL"
	}
	hash := normalizeInfoHash(ev.GetInfoHash())
	if !isValidInfoHash(hash) {
		return SourceFillJob{}, "INVALID_HASH"
	}
	if len(hash) == 64 {
		// Every bundled provider adapter mints from a v1 btih hash; a v2-only
		// source fill cannot be fulfilled by this client.
		return SourceFillJob{}, "PROVIDER_UNAVAILABLE"
	}
	fileIndex := ev.GetFileIndex()
	if fileIndex < 0 || fileIndex >= sourceFillMaxFileIndex {
		return SourceFillJob{}, "INVALID_HASH"
	}
	if ev.GetExpectedSize() > sourceFillMaxExpectedBytes {
		return SourceFillJob{}, "FILE_TOO_LARGE"
	}
	if len(ev.GetMetainfo()) > sourceFillMaxMetainfo {
		return SourceFillJob{}, "INVALID_METAINFO"
	}
	filePath := strings.TrimSpace(ev.GetFilePath())
	if len(filePath) > sourceFillMaxFilePath {
		return SourceFillJob{}, "INVALID_METAINFO"
	}
	switch ev.GetMetadataSource() {
	case pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_UNSPECIFIED,
		pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_NONE:
	case pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_REQUEST,
		pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_MANIFEST_CACHE:
		if filePath == "" {
			// A daemon that claims resolved metadata must also supply the path.
			return SourceFillJob{}, "INVALID_METAINFO"
		}
	default:
		return SourceFillJob{}, "INVALID_METAINFO"
	}
	if ev.GetFileSize() > 0 && ev.GetExpectedSize() > 0 && ev.GetFileSize() != ev.GetExpectedSize() {
		return SourceFillJob{}, "INVALID_METAINFO"
	}
	now := w.clock()
	created := time.UnixMilli(ev.GetCreatedAtMs())
	if ev.GetCreatedAtMs() <= 0 || created.Before(now.Add(-15*time.Minute)) || created.After(now.Add(2*time.Minute)) {
		return SourceFillJob{}, "INTERNAL"
	}
	expires := time.UnixMilli(ev.GetExpiresAtMs())
	if ev.GetExpiresAtMs() <= 0 || !expires.After(now) {
		return SourceFillJob{}, "TIMEOUT"
	}
	return SourceFillJob{
		RequestID:       requestID,
		InfoHash:        hash,
		FileIndex:       fileIndex,
		ExpectedSize:    ev.GetExpectedSize(),
		ExpiresAt:       expires,
		RequesterUserID: strings.TrimSpace(ev.GetRequesterUserId()),
		RequesterPeerID: strings.TrimSpace(ev.GetRequesterPeerId()),
		HasMetainfo:     len(ev.GetMetainfo()) > 0,
		Key:             FillKey(hash, fileIndex),
		FilePath:        filePath,
		FileSize:        ev.GetFileSize(),
		MimeType:        strings.TrimSpace(ev.GetMimeType()),
		MetadataSource:  ev.GetMetadataSource(),
		Metainfo:        append([]byte(nil), ev.GetMetainfo()...),
	}, ""
}

// resolveFillFile returns the file identity for a fill. A Core M18.1 event
// already carries the daemon-resolved path; only when it does not does the
// worker fall back to local sources, the daemon's inspect RPC and finally the
// bounded UI M26.7 indexer probe (UI M26.7). The returned category is non-empty
// on failure and is already truthful for the remote peer.
func (w *SourceFillWorker) resolveFillFile(ctx context.Context, job SourceFillJob) (string, uint64, string, string) {
	if job.FilePath != "" {
		size := job.FileSize
		if size == 0 {
			size = job.ExpectedSize
		}
		return job.FilePath, size, job.MimeType, ""
	}

	// Event metainfo is trusted only after client-side verification. A mismatch
	// is reported as INVALID_METAINFO and never forwarded (never silently served).
	if len(job.Metainfo) > 0 {
		if _, _, err := VerifyTorrentMetainfo(job.Metainfo, job.InfoHash); err != nil {
			return "", 0, "", "INVALID_METAINFO"
		}
		if w.lookup != nil {
			w.lookup.Cache().Put(job.Metainfo, job.InfoHash)
		}
		return w.inspectFillFile(ctx, job, job.Metainfo)
	}

	// Owner folder then client auto-cache, both verified before use.
	metainfo := w.localMetainfoDir(job.InfoHash)
	if len(metainfo) > 0 {
		if _, _, err := VerifyTorrentMetainfo(metainfo, job.InfoHash); err != nil {
			metainfo = nil
		} else if w.lookup != nil {
			w.lookup.Cache().Put(metainfo, job.InfoHash)
		}
	}
	if len(metainfo) == 0 && w.lookup != nil {
		// The folder was already attempted above; only consult the cache now.
		metainfo = w.lookup.ResolveLocal(job.InfoHash, "")
	}
	if len(metainfo) > 0 {
		return w.inspectFillFile(ctx, job, metainfo)
	}

	// Existing public-swarm inspect (no metainfo) runs before any indexer lookup
	// so alive torrents never leak their hash to a configured indexer.
	path, size, mime, inspectCategory := w.inspectFillFile(ctx, job, nil)
	if inspectCategory == "" {
		return path, size, mime, ""
	}

	if w.lookup == nil || w.lookupOn == nil || !w.lookupOn() {
		return "", 0, "", inspectCategory
	}
	now := w.clock()
	if !job.ExpiresAt.IsZero() && job.ExpiresAt.Sub(now) < MetaInfoLookupOwnerTimeout+10*time.Second {
		return "", 0, "", inspectCategory
	}
	lookupCtx, lookupCancel := context.WithTimeout(ctx, MetaInfoLookupOwnerTimeout)
	result := w.lookup.LookupIndexers(lookupCtx, MetaInfoLookupRequest{InfoHash: job.InfoHash})
	lookupCancel()
	if len(result.Bytes) == 0 {
		// Local audit categories never leave this client: preserve the daemon's
		// truthful inspect category (METAINFO_UNAVAILABLE for Core M18.1 NONE).
		return "", 0, "", inspectCategory
	}
	return w.inspectFillFile(ctx, job, result.Bytes)
}

// localMetainfoDir reads the configured owner folder for infoHash (unverified
// raw bytes; the caller verifies).
func (w *SourceFillWorker) localMetainfoDir(infoHash string) []byte {
	if w == nil || w.metainfoDir == nil {
		return nil
	}
	return w.localMetainfo(infoHash)
}

// inspectFillFile asks the daemon to resolve the file identity, forwarding
// verified metainfo when available. Categories are the existing client-facing
// ones.
func (w *SourceFillWorker) inspectFillFile(ctx context.Context, job SourceFillJob, metainfo []byte) (string, uint64, string, string) {
	req := &pbv1.InspectExternalTorrentRequest{
		InfoHash:  job.InfoHash,
		TimeoutMs: uint32(sourceFillInspectTimeout / time.Millisecond),
	}
	if len(metainfo) > 0 {
		// A requester-supplied, client-obtained or owner-local .torrent lets the
		// daemon resolve the file without public-swarm metadata (Core M18.1).
		req.Metainfo = metainfo
	}
	inspectCtx, cancel := context.WithTimeout(ctx, sourceFillInspectDeadline)
	inspect, err := w.control.InspectExternalTorrent(inspectCtx, req)
	cancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
			return "", 0, "", "TIMEOUT"
		}
		if len(metainfo) > 0 {
			// Metadata was supplied but the daemon rejected it.
			return "", 0, "", "INVALID_METAINFO"
		}
		if job.MetadataSource == pbv1.DebridSourceMetadataSource_DEBRID_SOURCE_METADATA_SOURCE_NONE {
			// Core M18.1 explicitly reports that the daemon has no usable metainfo;
			// do not pretend this is a provider outage.
			return "", 0, "", "METAINFO_UNAVAILABLE"
		}
		return "", 0, "", "PROVIDER_UNAVAILABLE"
	}
	path, size, ok := sourceFillFile(inspect, job.FileIndex)
	if !ok {
		return "", 0, "", "INVALID_METAINFO"
	}
	return path, size, "", ""
}

// Execute runs one validated fill against the opted-in providers. It never
// reports success; the caller reports only non-empty Category values.
func (w *SourceFillWorker) Execute(ctx context.Context, job SourceFillJob, providers []DebridProvider) SourceFillOutcome {
	if w == nil || w.control == nil {
		return SourceFillOutcome{Category: "INTERNAL", Err: errors.New("source fill worker is not configured")}
	}
	if !w.control.IsConnected() {
		return SourceFillOutcome{Category: "SOURCE_OWNER_OFFLINE", Err: errors.New("daemon is not connected")}
	}
	if !w.control.LocalDaemon() {
		return SourceFillOutcome{Category: "CANCELLED", Err: errors.New("owner fills require a local daemon")}
	}
	if expired(job, w.clock()) {
		return SourceFillOutcome{Category: "TIMEOUT", Err: errors.New("fill event expired")}
	}

	usable := make([]DebridProvider, 0, len(providers))
	for _, p := range providers {
		if p == nil || !p.SupportsPerFileLink() {
			continue
		}
		usable = append(usable, p)
	}
	if len(usable) == 0 {
		return SourceFillOutcome{Category: "PROVIDER_UNAVAILABLE", Err: errors.New("no opted-in provider can mint a per-file link")}
	}
	if len(usable) > sourceFillProviderAttempts {
		usable = usable[:sourceFillProviderAttempts]
	}

	path, size, mime, category := w.resolveFillFile(ctx, job)
	if category != "" {
		return SourceFillOutcome{Category: category, Err: errors.New("resolve torrent metadata")}
	}
	if path == "" {
		return SourceFillOutcome{Category: "INVALID_METAINFO", Err: errors.New("daemon resolved an empty file path")}
	}
	if job.ExpectedSize > 0 && size > 0 && job.ExpectedSize != size {
		return SourceFillOutcome{Category: "INVALID_METAINFO", Err: fmt.Errorf("file size mismatch: expected %d, torrent has %d", job.ExpectedSize, size)}
	}
	magnet := buildMagnetURI(job.InfoHash, "", nil)

	var lastErr error
	lastCategory := "PROVIDER_UNAVAILABLE"
	for _, provider := range usable {
		if expired(job, w.clock()) {
			return SourceFillOutcome{Category: "TIMEOUT", Err: errors.New("fill event expired")}
		}
		linkCtx, linkCancel := context.WithTimeout(ctx, sourceFillLinkDeadline)
		link, linkErr := provider.ResolveLink(linkCtx, DebridLinkRequest{
			InfoHashV1: job.InfoHash,
			MagnetURI:  magnet,
			FilePath:   path,
			SizeBytes:  size,
			FileIndex:  job.FileIndex,
		})
		linkCancel()
		if linkErr != nil {
			if errors.Is(linkErr, ErrDebridUnavailable) && !expired(job, w.clock()) {
				// One pre-link transport retry only; never after a URL exists.
				linkCtx, linkCancel = context.WithTimeout(ctx, sourceFillLinkDeadline)
				link, linkErr = provider.ResolveLink(linkCtx, DebridLinkRequest{
					InfoHashV1: job.InfoHash,
					MagnetURI:  magnet,
					FilePath:   path,
					SizeBytes:  size,
					FileIndex:  job.FileIndex,
				})
				linkCancel()
			}
		}
		if linkErr != nil {
			lastErr = linkErr
			lastCategory = SourceFillCategoryForError(linkErr)
			if w.logger != nil {
				w.logger.Debug("debrid source fill provider failed",
					"request_id", job.RequestID, "provider_id", provider.ID(), "category", lastCategory)
			}
			continue
		}
		if strings.TrimSpace(link.URL) == "" {
			lastErr = errors.New("provider returned an empty link")
			lastCategory = "PROVIDER_UNAVAILABLE"
			continue
		}
		if link.SizeBytes != 0 && size != 0 && link.SizeBytes != size {
			lastErr = errors.New("provider link size does not match the torrent file")
			lastCategory = "PROVIDER_UNAVAILABLE"
			continue
		}
		if err := validateDebridLinkURL(link.URL); err != nil {
			lastErr = err
			lastCategory = "PROVIDER_UNAVAILABLE"
			continue
		}
		if link.SizeBytes == 0 {
			link.SizeBytes = size
		}

		handoffCtx, handoffCancel := context.WithTimeout(ctx, sourceFillHandoffDeadline)
		openResp, openErr := w.control.OpenDebridPublicStream(handoffCtx, &pbv1.OpenDebridPublicStreamRequest{
			InfoHash:    job.InfoHash,
			MagnetUri:   magnet,
			FileIndex:   job.FileIndex,
			FilePath:    path,
			SizeBytes:   link.SizeBytes,
			HttpsUrl:    link.URL,
			MimeType:    firstNonEmpty(link.MimeType, mime),
			HttpHeaders: link.Headers,
			Provenance: &pbv1.LibraryProvenanceHint{
				ProviderKind:   "debrid",
				ProviderName:   sanitizedResolverProviderName(provider.Name()),
				Delivery:       "debrid",
				DebridProvider: sanitizedResolverProviderName(provider.Name()),
			},
		})
		handoffCancel()
		if openErr != nil {
			return SourceFillOutcome{Category: "PROVIDER_UNAVAILABLE", Err: fmt.Errorf("start debrid transfer: %w", openErr)}
		}
		transferID := ""
		if openResp != nil {
			transferID = strings.TrimSpace(openResp.GetTransferId())
		}
		return SourceFillOutcome{TransferID: transferID, ProviderID: provider.ID()}
	}
	if lastErr == nil {
		lastErr = errors.New("no provider could mint a link")
	}
	return SourceFillOutcome{Category: lastCategory, Err: lastErr}
}

// Decline reports a failed/declined fill with a category. Best effort: the daemon
// may have already expired the request, in which case the error is ignored.
func (w *SourceFillWorker) Decline(ctx context.Context, requestID, category string) {
	if w == nil || w.control == nil || strings.TrimSpace(requestID) == "" || category == "" {
		return
	}
	reportCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := w.control.ReportDebridSourceFill(reportCtx, &pbv1.ReportDebridSourceFillRequest{
		RequestId:  requestID,
		Accepted:   false,
		ReasonCode: category,
	})
	if err != nil && w.logger != nil {
		w.logger.Debug("report debrid source fill failed", "request_id", requestID)
	}
}

// StopTransfer closes an already handed-off transfer during revocation. It uses
// the existing Core M14 CloseTransfer RPC; drop_cache is false because the
// daemon's own retention policy owns the cache.
func (w *SourceFillWorker) StopTransfer(ctx context.Context, transferID string) error {
	if w == nil || w.control == nil || strings.TrimSpace(transferID) == "" {
		return nil
	}
	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := w.control.CloseTransfer(closeCtx, &pbv1.CloseTransferRequest{
		TransferId: strings.TrimSpace(transferID),
		DropCache:  false,
	})
	return err
}

// SourceFillCategoryForError maps a provider error to the closed M18 category
// vocabulary. It never includes provider detail.
func SourceFillCategoryForError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	case errors.Is(err, ErrDebridAuth):
		return "UNAUTHORIZED"
	case errors.Is(err, ErrDebridRateLimited):
		return "PROVIDER_RATE_LIMITED"
	case errors.Is(err, ErrDebridNoCache):
		return "PROVIDER_NO_CACHE"
	case errors.Is(err, ErrDebridUnavailable):
		return "PROVIDER_UNAVAILABLE"
	default:
		return "PROVIDER_UNAVAILABLE"
	}
}

func sourceFillFile(resp *pbv1.InspectExternalTorrentResponse, fileIndex int32) (string, uint64, bool) {
	if resp == nil {
		return "", 0, false
	}
	for _, f := range resp.GetFiles() {
		if f.GetFileIndex() != fileIndex {
			continue
		}
		path := strings.TrimSpace(f.GetPath())
		if path == "" {
			return "", 0, false
		}
		return path, f.GetSizeBytes(), true
	}
	return "", 0, false
}

func expired(job SourceFillJob, now time.Time) bool {
	return !job.ExpiresAt.IsZero() && !now.Before(job.ExpiresAt)
}

// BuildSourcePeerPlayMagnet builds a v1 magnet for a verified source request and
// appends the source peer's public swarm hints as x.pe. Hints are strictly
// validated as public unicast host:port; invalid hints are dropped. No tracker is
// ever embedded.
func BuildSourcePeerPlayMagnet(infoHash string, hints []string) string {
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return ""
	}
	magnet := buildMagnetURI(hash, "", nil)
	if magnet == "" {
		return ""
	}
	seen := map[string]struct{}{}
	added := 0
	for _, raw := range hints {
		hint := strings.TrimSpace(raw)
		if hint == "" || added >= 8 {
			continue
		}
		host, port, err := net.SplitHostPort(hint)
		if err != nil || port == "" {
			continue
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip == nil || !isPublicUnicastIP(ip) {
			continue
		}
		if _, dup := seen[hint]; dup {
			continue
		}
		seen[hint] = struct{}{}
		magnet += "&x.pe=" + url.QueryEscape(hint)
		added++
	}
	return magnet
}

func isPublicUnicastIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	return true
}
