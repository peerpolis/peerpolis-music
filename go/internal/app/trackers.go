package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// Stable, non-leaking tracker error messages from the M14 plan. Handlers never
// interpolate submitted URLs, hosts, paths, or query strings.
const (
	trackerInvalidRequestMessage = "The tracker request is invalid."
	trackerURLInvalidMessage     = "That tracker URL is not valid."
	trackerImportEmptyMessage    = "Paste at least one tracker URL or a magnet link."
	trackerStoreFailedMessage    = "The tracker list could not be updated."
	trackerLocalCopyMessage      = "This is a local-network tracker and cannot be enabled here."
)

// trackerDeps groups the router-owned collaborators used by tracker handlers.
// A nil store yields tracker_store_failed instead of a panic so a partially
// initialized router degrades safely in tests and startup failures.
type trackerDeps struct {
	store    *library.TrackerStore
	settings *config.SettingsStore
	runtime  *trackerRuntime
	resolver *resolvers.StreamResolver
	daemon   *daemon.Client
}

// TrackerSettingsDTO is the two-boolean tracker preference projection shared by
// trackers.list and trackers.usage. It never carries records or URLs.
type TrackerSettingsDTO struct {
	UseManagedTrackers   bool `json:"use_managed_trackers"`
	AutoEnableDiscovered bool `json:"auto_enable_discovered"`
}

func trackerSettingsDTO(settings *config.SettingsStore) TrackerSettingsDTO {
	if settings == nil {
		return TrackerSettingsDTO{UseManagedTrackers: true}
	}
	prefs := settings.Get().Trackers
	return TrackerSettingsDTO{
		UseManagedTrackers:   prefs.UseManagedTrackers,
		AutoEnableDiscovered: prefs.AutoEnableDiscovered,
	}
}

// TrackerListResponse is the trackers.list success payload.
type TrackerListResponse struct {
	Trackers []library.TrackerRecord `json:"trackers"`
	Counts   library.TrackerCounts   `json:"counts"`
	Settings TrackerSettingsDTO      `json:"settings"`
}

// TrackerAddRequest is the trackers.add request payload.
type TrackerAddRequest struct {
	URL     string `json:"url"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// TrackerAddResponse is the trackers.add success payload.
type TrackerAddResponse struct {
	Tracker    library.TrackerRecord `json:"tracker"`
	Created    bool                  `json:"created"`
	Enabled    bool                  `json:"enabled"`
	CapReached bool                  `json:"cap_reached"`
	Counts     library.TrackerCounts `json:"counts"`
}

// TrackerIDRequest covers trackers.remove and clipboard.tracker.
type TrackerIDRequest struct {
	ID string `json:"id"`
}

// TrackerRemoveResponse is the trackers.remove success payload.
type TrackerRemoveResponse struct {
	Removed bool                  `json:"removed"`
	ID      string                `json:"id"`
	Counts  library.TrackerCounts `json:"counts"`
}

// TrackerToggleRequest is the trackers.toggle request payload. Enabled is a
// pointer so a missing field is invalid rather than silently "false".
type TrackerToggleRequest struct {
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// TrackerToggleResponse is the trackers.toggle success payload.
type TrackerToggleResponse struct {
	Tracker library.TrackerRecord `json:"tracker"`
	Counts  library.TrackerCounts `json:"counts"`
}

// TrackerEnableAllRequest is the trackers.enableAll request payload.
type TrackerEnableAllRequest struct {
	Scope string `json:"scope"`
}

// TrackerEnableAllResponse is the trackers.enableAll success payload.
type TrackerEnableAllResponse struct {
	Enabled        int                   `json:"enabled"`
	AlreadyEnabled int                   `json:"already_enabled"`
	LocalSkipped   int                   `json:"local_skipped"`
	CapReached     bool                  `json:"cap_reached"`
	Counts         library.TrackerCounts `json:"counts"`
}

// TrackerImportRequest is the trackers.import request payload.
type TrackerImportRequest struct {
	Text    string `json:"text"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// TrackerImportResponse is the trackers.import success payload. Private/invalid
// counts come from ParseTrackerImport; store-side counts are defensive zeros.
type TrackerImportResponse struct {
	Imported         int                   `json:"imported"`
	Duplicates       int                   `json:"duplicates"`
	PrivateSkipped   int                   `json:"private_skipped"`
	LocalSkipped     int                   `json:"local_skipped"`
	InvalidSkipped   int                   `json:"invalid_skipped"`
	DisabledByCap    int                   `json:"disabled_by_cap"`
	RecordCapReached int                   `json:"record_cap_reached"`
	Counts           library.TrackerCounts `json:"counts"`
}

// TrackerUsageResponse is the trackers.usage success payload. It contains counts
// and capability/compat state only: never tracker URLs.
type TrackerUsageResponse struct {
	EnabledOpen          int    `json:"enabled_open"`
	Total                int    `json:"total"`
	Private              int    `json:"private"`
	Local                int    `json:"local"`
	Discovered           int    `json:"discovered"`
	UseManagedTrackers   bool   `json:"use_managed_trackers"`
	AutoEnableDiscovered bool   `json:"auto_enable_discovered"`
	EnabledLimit         int    `json:"enabled_limit"`
	InspectLearning      string `json:"inspect_learning"`
	InjectionMode        string `json:"injection_mode"`
	InjectionReason      string `json:"injection_reason"`
}

// TrackersUpdatedPayload is the trackers.updated push event payload. It carries
// action + counts only (no URLs, hosts, infohashes, or tracker ids).
type TrackersUpdatedPayload struct {
	Action        string                `json:"action"`
	Added         int                   `json:"added"`
	Updated       int                   `json:"updated"`
	PrivateAdded  int                   `json:"private_added"`
	DisabledByCap int                   `json:"disabled_by_cap"`
	Counts        library.TrackerCounts `json:"counts"`
}

// encodeTrackerError maps a typed store error to a stable non-leaking envelope.
func encodeTrackerError(err error) []byte {
	var trackerErr *library.TrackerError
	if errors.As(err, &trackerErr) && trackerErr != nil && strings.TrimSpace(trackerErr.Code) != "" {
		message := strings.TrimSpace(trackerErr.Message)
		if message == "" {
			message = trackerStoreFailedMessage
		}
		return EncodeErrorCode(trackerErr.Code, errors.New(message))
	}
	return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
}

// emitTrackersUpdated publishes the counts-only tracker mutation event.
func (r *Router) emitTrackersUpdated(action string, added, updated, privateAdded, disabledByCap int, counts library.TrackerCounts) {
	if r == nil {
		return
	}
	_ = r.Emit("trackers.updated", TrackersUpdatedPayload{
		Action:        action,
		Added:         added,
		Updated:       updated,
		PrivateAdded:  privateAdded,
		DisabledByCap: disabledByCap,
		Counts:        counts,
	})
}

// applyTrackerDaemonStatus derives the managed-tracker injection gate from the
// daemon connection: active only when the client build supports Option B, the
// daemon is connected, and it reports the G6 tracker group-merge guard. It also
// syncs the inspect-compat epoch so a daemon restart at the same address clears
// a stale supported/unsupported note.
func (r *Router) applyTrackerDaemonStatus(d *daemon.Client, resolver *resolvers.StreamResolver, runtime *trackerRuntime) {
	if d == nil {
		return
	}
	status := d.Status()
	if resolver != nil && status.Connected {
		resolver.SyncTrackerInspectEpoch(status.Capabilities.ProbedAtUnixMS)
	}
	active := trackerInjectionClientSupported && status.Connected && status.TrackerGroupMergeGuard
	if resolver != nil {
		resolver.SetTrackerInjectionEnabled(active)
	}
	if runtime != nil {
		runtime.SetInjectionEnabled(active)
	}
}

// syncTrackerInjectionFromDaemon applies the gate from an explicit call dependency
// set (used by handlers that already snapshot the router dependencies).
func (r *Router) syncTrackerInjectionFromDaemon(deps trackerDeps) {
	r.applyTrackerDaemonStatus(deps.daemon, deps.resolver, deps.runtime)
}

// syncTrackerInjectionFromDaemonEvent applies the gate from the router's live
// dependencies when a daemon.status event arrives from the client background loop.
func (r *Router) syncTrackerInjectionFromDaemonEvent() {
	r.mu.RLock()
	d := r.daemonClient
	resolver := r.resolver
	runtime := r.trackerRuntime
	r.mu.RUnlock()
	r.applyTrackerDaemonStatus(d, resolver, runtime)
}

// resetTrackerInjectionGate forgets learned inspect state and returns the
// resolver/runtime to gated until a fresh guard-capable status arrives.
func (r *Router) resetTrackerInjectionGate(resolver *resolvers.StreamResolver, runtime *trackerRuntime) {
	if resolver != nil {
		resolver.ResetTrackerInspectLearning()
		resolver.SetTrackerInjectionEnabled(false)
	}
	if runtime != nil {
		runtime.SetInjectionEnabled(false)
	}
}

func decodeTrackerObject(reqJSON []byte, method string, required bool) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		if required {
			return nil, errors.New(trackerInvalidRequestMessage)
		}
		return map[string]json.RawMessage{}, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("invalid %s request", method)
	}
	return obj, nil
}

func decodeTrackerField[T any](obj map[string]json.RawMessage, key string) (T, bool, error) {
	var zero T
	raw, ok := obj[key]
	if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return zero, false, nil
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return zero, false, fmt.Errorf("invalid %q field", key)
	}
	return value, true, nil
}

func (r *Router) handleTrackersList(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.list", false)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	includePrivate, _, err := decodeTrackerField[bool](obj, "include_private")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	records, counts, err := deps.store.List(ctx, includePrivate)
	if err != nil {
		return encodeTrackerError(err)
	}
	if records == nil {
		records = []library.TrackerRecord{}
	}
	return EncodeOK(TrackerListResponse{
		Trackers: records,
		Counts:   counts,
		Settings: trackerSettingsDTO(deps.settings),
	})
}

func (r *Router) handleTrackersAdd(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.add", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	rawURL, _, err := decodeTrackerField[string](obj, "url")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	enabledPtr, hasEnabled, err := decodeTrackerField[bool](obj, "enabled")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	enabled := true
	if hasEnabled {
		enabled = enabledPtr
	}
	if strings.TrimSpace(rawURL) == "" {
		return EncodeErrorCode("tracker_url_empty", errors.New("Enter a tracker URL beginning with http://, https://, or udp://."))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	res, err := deps.store.AddManual(ctx, rawURL, enabled)
	if err != nil {
		return encodeTrackerError(err)
	}
	added, updated := 1, 0
	if !res.Created {
		added, updated = 0, 1
	}
	disabledByCap := 0
	if res.CapReached {
		disabledByCap = 1
	}
	r.emitTrackersUpdated("add", added, updated, 0, disabledByCap, res.Counts)
	return EncodeOK(TrackerAddResponse{
		Tracker:    res.Tracker,
		Created:    res.Created,
		Enabled:    res.Tracker.Enabled,
		CapReached: res.CapReached,
		Counts:     res.Counts,
	})
}

func (r *Router) handleTrackersRemove(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.remove", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	id, hasID, err := decodeTrackerField[string](obj, "id")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	id = strings.TrimSpace(id)
	if !hasID || id == "" {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	if err := deps.store.Remove(ctx, id); err != nil {
		return encodeTrackerError(err)
	}
	counts, err := deps.store.Counts(ctx)
	if err != nil {
		return encodeTrackerError(err)
	}
	r.emitTrackersUpdated("remove", 0, 0, 0, 0, counts)
	return EncodeOK(TrackerRemoveResponse{Removed: true, ID: id, Counts: counts})
}

func (r *Router) handleTrackersToggle(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.toggle", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	id, _, err := decodeTrackerField[string](obj, "id")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	enabled, hasEnabled, err := decodeTrackerField[bool](obj, "enabled")
	if err != nil || !hasEnabled {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	record, counts, err := deps.store.SetEnabled(ctx, id, enabled)
	if err != nil {
		return encodeTrackerError(err)
	}
	r.emitTrackersUpdated("toggle", 0, 1, 0, 0, counts)
	return EncodeOK(TrackerToggleResponse{Tracker: record, Counts: counts})
}

func (r *Router) handleTrackersScan(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	if _, err := decodeTrackerObject(reqJSON, "trackers.scan", false); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	summary, err := deps.store.Scan(ctx)
	if err != nil {
		return encodeTrackerError(err)
	}
	counts, err := deps.store.Counts(ctx)
	if err != nil {
		return encodeTrackerError(err)
	}
	r.emitTrackersUpdated("scan", 0, 0, 0, 0, counts)
	return EncodeOK(summary)
}

func (r *Router) handleTrackersEnableAll(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.enableAll", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	scope, _, err := decodeTrackerField[string](obj, "scope")
	if err != nil || strings.TrimSpace(scope) != "discovered_open" {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	res, err := deps.store.EnableAllOpenDiscovered(ctx, library.TrackerMaxEnabled)
	if err != nil {
		return encodeTrackerError(err)
	}
	r.emitTrackersUpdated("enable_all", res.Enabled, 0, 0, 0, res.Counts)
	return EncodeOK(TrackerEnableAllResponse{
		Enabled:        res.Enabled,
		AlreadyEnabled: res.AlreadyEnabled,
		LocalSkipped:   res.LocalSkipped,
		CapReached:     res.CapReached,
		Counts:         res.Counts,
	})
}

func (r *Router) handleTrackersImport(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "trackers.import", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	text, _, err := decodeTrackerField[string](obj, "text")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	enabledPtr, hasEnabled, err := decodeTrackerField[bool](obj, "enabled")
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	enabled := true
	if hasEnabled {
		enabled = enabledPtr
	}
	if strings.TrimSpace(text) == "" {
		return EncodeErrorCode("tracker_import_empty", errors.New(trackerImportEmptyMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	openURLs, invalid, private, local := library.ParseTrackerImport(text)
	res, err := deps.store.Import(ctx, openURLs, enabled)
	if err != nil {
		return encodeTrackerError(err)
	}
	counts := res.Counts
	privateSkipped := private + res.PrivateSkipped
	localSkipped := local + res.LocalSkipped
	invalidSkipped := invalid + res.InvalidSkipped
	r.emitTrackersUpdated("import", res.Imported, 0, 0, res.DisabledByCap, counts)
	return EncodeOK(TrackerImportResponse{
		Imported:         res.Imported,
		Duplicates:       res.Duplicates,
		PrivateSkipped:   privateSkipped,
		LocalSkipped:     localSkipped,
		InvalidSkipped:   invalidSkipped,
		DisabledByCap:    res.DisabledByCap,
		RecordCapReached: res.RecordCapReached,
		Counts:           counts,
	})
}

func (r *Router) handleTrackersUsage(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	if _, err := decodeTrackerObject(reqJSON, "trackers.usage", false); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	settings := trackerSettingsDTO(deps.settings)
	counts, err := deps.store.Counts(ctx)
	if err != nil {
		return encodeTrackerError(err)
	}

	connected := deps.daemon != nil && deps.daemon.Status().Connected
	if connected {
		r.syncTrackerInjectionFromDaemon(deps)
	}
	inspectLearning := "unknown"
	injectionMode := resolvers.TrackerInjectionGated
	injectionReason := "group_isolation"
	if connected {
		if deps.resolver != nil {
			inspectLearning = deps.resolver.TrackerInspectLearning()
			injectionMode = deps.resolver.TrackerInjectionMode()
		}
		if injectionMode == resolvers.TrackerInjectionActive {
			injectionReason = ""
		}
	}
	return EncodeOK(TrackerUsageResponse{
		EnabledOpen:          counts.Enabled,
		Total:                counts.Total,
		Private:              counts.Private,
		Local:                counts.Local,
		Discovered:           counts.Discovered,
		UseManagedTrackers:   settings.UseManagedTrackers,
		AutoEnableDiscovered: settings.AutoEnableDiscovered,
		EnabledLimit:         library.TrackerMaxEnabled,
		InspectLearning:      inspectLearning,
		InjectionMode:        injectionMode,
		InjectionReason:      injectionReason,
	})
}

func (r *Router) handleClipboardTracker(ctx context.Context, deps trackerDeps, reqJSON []byte) []byte {
	obj, err := decodeTrackerObject(reqJSON, "clipboard.tracker", true)
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	id, hasID, err := decodeTrackerField[string](obj, "id")
	if err != nil || !hasID || strings.TrimSpace(id) == "" {
		return EncodeErrorCode("invalid_argument", errors.New(trackerInvalidRequestMessage))
	}
	if deps.store == nil {
		return EncodeErrorCode("tracker_store_failed", errors.New(trackerStoreFailedMessage))
	}
	record, err := deps.store.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return encodeTrackerError(err)
	}
	if record.Private {
		return EncodeErrorCode("tracker_private", errors.New("This tracker is private and cannot be enabled or copied."))
	}
	if record.Local || record.HostScope != "public" {
		return EncodeErrorCode("tracker_local", errors.New(trackerLocalCopyMessage))
	}
	if strings.TrimSpace(record.URL) == "" {
		return EncodeErrorCode("tracker_url_invalid", errors.New(trackerURLInvalidMessage))
	}
	return EncodeOK(map[string]any{"text": record.URL, "label": "tracker URL"})
}
