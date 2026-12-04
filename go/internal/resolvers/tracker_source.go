package resolvers

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// M14 tracker seam constants. The request cap is the strict combined budget used
// once at least one managed URL survives; the recorder caps bound passive
// poisoning from a single flow and from a single candidate/metainfo response.
const (
	trackerMaxRequestTrackers        = 32
	trackerRecorderMaxFlowSightings  = 64
	trackerRecorderMaxFetchSightings = 32

	trackerProviderLookupTimeout   = 2 * time.Second
	trackerObservationFlushTimeout = 3 * time.Second
)

// TrackerInjectionMode values exposed through StreamResolver.TrackerInjectionMode.
const (
	// TrackerInjectionGated is the default: a provider may be attached, but the
	// resolver never reads it and never sends managed trackers. This is required
	// until the daemon-side G6 group-merge guard is confirmed.
	TrackerInjectionGated = "gated"
	// TrackerInjectionActive means the app explicitly enabled injection after the
	// connected daemon reported the G6 guard capability.
	TrackerInjectionActive = "active"
)

// Inspect-compat learning values. The client infers whether the daemon honors
// the Trackers field on InspectExternalTorrent by checking whether any tracker
// it sent comes back in the inspect response.
const (
	inspectLearningUnknown     = "unknown"
	inspectLearningSupported   = "supported"
	inspectLearningUnsupported = "unsupported"
)

// Tracker origin strings mirror the library tracker origin values. They are
// untyped constants so they remain assignable whatever the library field type is.
const (
	trackerOriginMagnet   = "magnet"
	trackerOriginMetainfo = "metainfo"
	trackerOriginInspect  = "inspect"
)

type trackerRecorderContextKey struct{}
type managedTrackersDisabledContextKey struct{}
type debridSourceTrackersContextKey struct{}

// WithManagedTrackersDisabled marks a background flow (prefetch, radio
// discovery) so openSingleCandidate never reads the managed provider and never
// merges managed trackers. Observation still happens; only injection is skipped.
func WithManagedTrackersDisabled(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, managedTrackersDisabledContextKey{}, true)
}

// withManagedTrackersDisabled is the in-package alias used by prefetch.
func withManagedTrackersDisabled(ctx context.Context) context.Context {
	return WithManagedTrackersDisabled(ctx)
}

func managedTrackersDisabled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	disabled, _ := ctx.Value(managedTrackersDisabledContextKey{}).(bool)
	return disabled
}

// trackerRecorder collects one deduplicated observation batch per resolver flow.
// It owns no store pointer and never holds a logger that receives URLs.
type trackerRecorder struct {
	mu         sync.Mutex
	observer   TrackerObserver
	identities map[string]struct{}
	// ignoredIdentities holds request-local managed URLs echoed by the daemon:
	// they were injected by us and must not inflate seen_count/origin.
	ignoredIdentities map[string]struct{}
	sightings         []library.TrackerSighting
	skipped           int
	ignored           bool
}

func withTrackerRecorder(ctx context.Context, observer TrackerObserver) (context.Context, *trackerRecorder) {
	if ctx == nil {
		ctx = context.Background()
	}
	rec := &trackerRecorder{
		observer:          observer,
		identities:        make(map[string]struct{}, trackerRecorderMaxFlowSightings),
		ignoredIdentities: make(map[string]struct{}),
	}
	return context.WithValue(ctx, trackerRecorderContextKey{}, rec), rec
}

func trackerRecorderFromContext(ctx context.Context) *trackerRecorder {
	if ctx == nil {
		return nil
	}
	rec, _ := ctx.Value(trackerRecorderContextKey{}).(*trackerRecorder)
	return rec
}

// ignoreTrackers drops every remaining sighting for this flow. It is a safety
// escape hatch for flows where observation must not happen.
func ignoreTrackers(ctx context.Context) {
	rec := trackerRecorderFromContext(ctx)
	if rec == nil {
		return
	}
	rec.mu.Lock()
	rec.ignored = true
	rec.mu.Unlock()
}

// ignoreTrackerURLs excludes specific request-local managed URLs from
// observation. The daemon echoes injected trackers in the inspect response;
// without this the managed row's seen_count would be incremented by our own
// injection.
func ignoreTrackerURLs(ctx context.Context, urls []string) {
	rec := trackerRecorderFromContext(ctx)
	if rec == nil || len(urls) == 0 {
		return
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, raw := range urls {
		if canonical, _, _, ok := normalizeTrackerForPolicy(raw); ok {
			rec.ignoredIdentities[canonical] = struct{}{}
		}
	}
}

// recordTrackers normalizes, classifies, dedupes and bounds one fetch of
// candidate/metainfo/inspect trackers. Private sightings are only recorded when
// a valid bound infohash is available. No URL is logged here.
func recordTrackers(ctx context.Context, origin string, infoHash string, trackers []string) {
	rec := trackerRecorderFromContext(ctx)
	if rec == nil || len(trackers) == 0 {
		return
	}
	rec.record(origin, infoHash, trackers)
}

// recordResolvedDownloadTrackers records lazy download_url resolution output.
// .torrent announce lists keep metainfo provenance; magnet redirects are magnet.
func recordResolvedDownloadTrackers(ctx context.Context, resolved resolvedDownload) {
	if len(resolved.Trackers) == 0 {
		return
	}
	origin := trackerOriginMagnet
	if resolved.Method == "torrent_file" {
		origin = trackerOriginMetainfo
	}
	infoHash := normalizeInfoHash(resolved.InfoHash)
	if infoHash == "" {
		infoHash = extractInfoHashFromMagnet(resolved.MagnetURI)
	}
	recordTrackers(ctx, origin, infoHash, resolved.Trackers)
}

// recordInspectTrackers records the tracker list echoed by an inspect response.
func recordInspectTrackers(ctx context.Context, infoHash string, trackers []string) {
	recordTrackers(ctx, trackerOriginInspect, infoHash, trackers)
}

func (rec *trackerRecorder) record(origin string, infoHash string, trackers []string) {
	if rec == nil {
		return
	}
	rec.mu.Lock()
	observer := rec.observer
	ignored := rec.ignored
	rec.mu.Unlock()
	if observer == nil || ignored || len(trackers) == 0 {
		return
	}

	boundHash := ""
	if isValidInfoHash(infoHash) {
		boundHash = normalizeInfoHash(infoHash)
	}

	fetchCap := len(trackers)
	if fetchCap > trackerRecorderMaxFetchSightings {
		fetchCap = trackerRecorderMaxFetchSightings
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.ignored || rec.observer == nil {
		return
	}
	for _, raw := range trackers[:fetchCap] {
		canonical, private, _, ok := normalizeTrackerForPolicy(raw)
		if !ok {
			rec.skipped++
			continue
		}
		if _, ignored := rec.ignoredIdentities[canonical]; ignored {
			continue
		}
		key := canonical
		sighting := library.TrackerSighting{URL: strings.TrimSpace(raw), Origin: origin}
		if private {
			if boundHash == "" {
				// A private tracker without an origin infohash cannot satisfy the
				// binding invariant; drop it instead of storing unbound secrets.
				rec.skipped++
				continue
			}
			key = canonical + "\x00" + boundHash
			sighting.InfoHash = boundHash
		}
		if _, dup := rec.identities[key]; dup {
			continue
		}
		if len(rec.identities) >= trackerRecorderMaxFlowSightings {
			rec.skipped++
			continue
		}
		rec.identities[key] = struct{}{}
		rec.sightings = append(rec.sightings, sighting)
	}
}

// flushTrackerRecorder writes the flow batch once. It is synchronous with a
// short timeout because the store write is local WAL SQLite work. Failures are
// logged count-only and never fail playback.
func flushTrackerRecorder(ctx context.Context, logger *slog.Logger) {
	rec := trackerRecorderFromContext(ctx)
	if rec == nil {
		return
	}
	rec.mu.Lock()
	if rec.ignored || rec.observer == nil || len(rec.sightings) == 0 {
		rec.mu.Unlock()
		return
	}
	observer := rec.observer
	batch := rec.sightings
	rec.sightings = nil
	rec.mu.Unlock()

	flushCtx := context.Background()
	if ctx != nil {
		flushCtx = context.WithoutCancel(ctx)
	}
	flushCtx, cancel := context.WithTimeout(flushCtx, trackerObservationFlushTimeout)
	defer cancel()
	if err := observer.ObserveTrackers(flushCtx, batch); err != nil && logger != nil {
		logger.Warn("tracker observation flush failed", "error", err, "sightings", len(batch))
	}
}

// normalizeTrackerForPolicy is the single normalization point used by the
// resolver recorder and the injection merge. It never logs or persists input.
func normalizeTrackerForPolicy(raw string) (canonical string, private bool, public bool, ok bool) {
	nt, err := library.NormalizeTrackerURL(raw)
	if err != nil {
		return "", false, false, false
	}
	canonical = fmt.Sprint(nt.Canonical)
	if canonical == "" {
		return "", false, false, false
	}
	return canonical, nt.Private, fmt.Sprint(nt.HostScope) == "public", true
}

// mergeManagedTrackers merges provider-supplied managed trackers after the
// source list. It preserves the source strings and order, appends normalized
// managed canonicals only when unseen, drops private/non-public managed URLs,
// and enforces the strict combined cap: once at least one managed URL survives,
// the combined request is truncated to 32 source-first. When no managed URL
// survives, the source is returned untouched (mandatory empty/no-op case),
// even if the source alone exceeds 32. The input slice is never mutated.
func mergeManagedTrackers(existing []string, managed []string) (merged []string, added []string) {
	source := append([]string(nil), existing...)
	if len(managed) == 0 {
		return source, nil
	}
	seen := make(map[string]struct{}, len(existing)+len(managed))
	for _, raw := range existing {
		if canonical, _, _, ok := normalizeTrackerForPolicy(raw); ok {
			seen[canonical] = struct{}{}
		}
	}
	additions := make([]string, 0, min(len(managed), trackerMaxRequestTrackers))
	for _, raw := range managed {
		canonical, private, public, ok := normalizeTrackerForPolicy(raw)
		if !ok || private || !public {
			continue
		}
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		additions = append(additions, canonical)
		if len(additions) >= trackerMaxRequestTrackers {
			break
		}
	}
	if len(additions) == 0 {
		return source, nil
	}
	if len(source) >= trackerMaxRequestTrackers {
		// Source alone fills the request budget: no managed URL survives, and the
		// source-driven total is returned unchanged (not an M14 addition).
		return source, nil
	}
	combined := make([]string, 0, len(source)+len(additions))
	combined = append(combined, source...)
	combined = append(combined, additions...)
	if len(combined) > trackerMaxRequestTrackers {
		combined = combined[:trackerMaxRequestTrackers]
	}
	survived := make([]string, len(combined)-len(source))
	copy(survived, combined[len(source):])
	return combined, survived
}

// noteTrackerInspectResult infers whether the daemon honored the Trackers field
// on InspectExternalTorrent: if any tracker the client sent is echoed back, the
// field is supported; if trackers were sent and none came back, it is not.
// The state is exposed only for the Trackers usage note (never for injection).
func (r *StreamResolver) noteTrackerInspectResult(sent, returned []string) {
	// Only public, non-private request trackers are guaranteed to be echoed by
	// an M13 daemon; userinfo trackers are filtered from the response, so using
	// them for the support inference would false-positive "unsupported".
	publicSent := make([]string, 0, len(sent))
	for _, raw := range sent {
		if canonical, private, public, ok := normalizeTrackerForPolicy(raw); ok && !private && public {
			publicSent = append(publicSent, canonical)
		}
	}
	if len(publicSent) == 0 {
		return
	}
	echoed := make(map[string]struct{}, len(returned))
	for _, raw := range returned {
		if canonical, _, _, ok := normalizeTrackerForPolicy(raw); ok {
			echoed[canonical] = struct{}{}
		}
	}
	supported := false
	for _, canonical := range publicSent {
		if _, found := echoed[canonical]; found {
			supported = true
			break
		}
	}
	r.mu.Lock()
	if supported {
		r.trackerInspectLearn = inspectLearningSupported
	} else {
		r.trackerInspectLearn = inspectLearningUnsupported
	}
	r.mu.Unlock()
}

// withDebridSourceTrackers carries the source-only tracker list across the
// DebridService handoff so debrid.go can restore it on the returned candidate
// and the resolver's caller never receives managed URLs.
func withDebridSourceTrackers(ctx context.Context, source []string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	copied := append([]string(nil), source...)
	return context.WithValue(ctx, debridSourceTrackersContextKey{}, copied)
}

func debridSourceTrackersFromContext(ctx context.Context) ([]string, bool) {
	if ctx == nil {
		return nil, false
	}
	source, ok := ctx.Value(debridSourceTrackersContextKey{}).([]string)
	if !ok {
		return nil, false
	}
	return append([]string(nil), source...), true
}
