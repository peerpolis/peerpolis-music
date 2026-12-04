package app

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// trackerInjectionClientSupported reports that this client build contains the
// Option B injection path. Actual injection additionally requires the connected
// daemon to report the G6 tracker group-merge guard; an older/unguarded daemon
// keeps the runtime and resolver gated.
const trackerInjectionClientSupported = true

// trackerRuntime adapts library.TrackerStore to the resolver's
// ManagedTrackerProvider and TrackerObserver seams. It reads settings live so a
// preference change needs no resolver setter, and it never logs or emits tracker
// URLs: events carry counts only.
type trackerRuntime struct {
	store    *library.TrackerStore
	settings *config.SettingsStore
	emit     func(eventType string, payload any)
	logger   *slog.Logger

	mu               sync.RWMutex
	injectionEnabled bool
}

func newTrackerRuntime(
	store *library.TrackerStore,
	settings *config.SettingsStore,
	emit func(eventType string, payload any),
	logger *slog.Logger,
) *trackerRuntime {
	if logger == nil {
		logger = slog.Default()
	}
	return &trackerRuntime{
		store:    store,
		settings: settings,
		emit:     emit,
		logger:   logger,
	}
}

// SetInjectionEnabled gates managed tracker reads. The app sets this true only
// when the client build supports Option B and the connected daemon reports the
// group-merge guard.
func (t *trackerRuntime) SetInjectionEnabled(enabled bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	changed := t.injectionEnabled != enabled
	t.injectionEnabled = enabled
	t.mu.Unlock()
	if changed {
		t.logger.Debug("managed tracker injection state", "enabled", enabled)
	}
}

// InjectionEnabled reports the current app-side injection gate.
func (t *trackerRuntime) InjectionEnabled() bool {
	if t == nil {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.injectionEnabled
}

// EnabledOpenTrackers implements resolvers.ManagedTrackerProvider. It returns
// nil while gated, when the master preference is off, or when the store fails
// (fail open: the resolver then keeps the source tracker list untouched).
func (t *trackerRuntime) EnabledOpenTrackers(ctx context.Context, limit int) ([]string, error) {
	if t == nil || t.store == nil || !t.InjectionEnabled() {
		return nil, nil
	}
	if t.settings != nil && !t.settings.Get().Trackers.UseManagedTrackers {
		return nil, nil
	}
	if limit <= 0 || limit > library.TrackerMaxEnabled {
		limit = library.TrackerMaxEnabled
	}
	urls, err := t.store.EnabledOpenTrackers(ctx, limit)
	if err != nil {
		// Fail open: the resolver keeps the source list. Log counts only.
		t.logger.Warn("managed tracker lookup failed", "error", err)
		return nil, err
	}
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		if canonical, ok := normalizeManagedTrackerURL(raw); ok {
			out = append(out, canonical)
		}
	}
	return out, nil
}

// ObserveTrackers implements resolvers.TrackerObserver. It stores one batch per
// flow and emits a counts-only trackers.updated event when anything changed.
// Store errors are returned for the resolver's count-only logging.
func (t *trackerRuntime) ObserveTrackers(ctx context.Context, sightings []library.TrackerSighting) error {
	if t == nil || t.store == nil || len(sightings) == 0 {
		return nil
	}
	autoEnable := false
	if t.settings != nil {
		autoEnable = t.settings.Get().Trackers.AutoEnableDiscovered
	}
	res, err := t.store.ObserveTrackers(ctx, sightings, autoEnable)
	if err != nil {
		return err
	}
	if res.Added+res.Updated+res.PrivateAdded <= 0 {
		return nil
	}
	counts, countsErr := t.store.Counts(ctx)
	if countsErr != nil {
		t.logger.Warn("tracker observation counts unavailable", "error", countsErr,
			"added", res.Added, "updated", res.Updated, "private_added", res.PrivateAdded)
		return nil
	}
	if t.emit != nil {
		t.emit("trackers.updated", TrackersUpdatedPayload{
			Action:        "learn",
			Added:         res.Added,
			Updated:       res.Updated,
			PrivateAdded:  res.PrivateAdded,
			DisabledByCap: res.DisabledByCap,
			Counts:        counts,
		})
	}
	t.logger.Debug("managed trackers observed",
		"added", res.Added,
		"updated", res.Updated,
		"private_added", res.PrivateAdded,
		"disabled_by_cap", res.DisabledByCap,
		"skipped", res.Skipped,
	)
	return nil
}

// normalizeManagedTrackerURL is a small defensive helper kept for provider
// re-validation tests: it accepts only open public canonical tracker URLs.
func normalizeManagedTrackerURL(raw string) (string, bool) {
	normalized, err := library.NormalizeTrackerURL(strings.TrimSpace(raw))
	if err != nil || normalized.Private || normalized.HostScope != "public" {
		return "", false
	}
	return normalized.Canonical, true
}
