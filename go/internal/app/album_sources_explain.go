package app

import (
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// albumSourcesEmptyInput is the pure input for the empty-result explanation
// contract. All fields are derived by the interactive resolve handler.
type albumSourcesEmptyInput struct {
	DaemonConnected    bool
	ExternalMode       string
	ExternalRequested  bool
	ExternalIncluded   bool
	ExternalProviders  int
	ProviderQueries    int
	ProviderQueryLimit int
	InspectCalls       int
	InspectCallLimit   int
	ProviderErrorCount int
	SourceCount        int
	TrackCount         int
	// UI Milestone 60: the pass reached its budget before any provider answered.
	TimedOut bool
}

// Empty-result reason codes surfaced by album.sources.resolve. They are stable
// machine identifiers; the UI maps them to localized copy and actions.
const (
	albumSourcesEmptyDaemonOffline        = "daemon_offline"
	albumSourcesEmptyExternalDisabledAsk  = "external_disabled_ask"
	albumSourcesEmptyNoExternalProviders  = "no_external_providers"
	albumSourcesEmptyAllProvidersFailed   = "all_providers_failed"
	albumSourcesEmptyQueryBudgetExhausted = "query_budget_exhausted"
	albumSourcesEmptyExternalNotRequested = "external_not_requested"
	albumSourcesEmptySearchTimeout        = "search_timeout"
	albumSourcesEmptyNoSourcesFound       = "no_sources_found"
)

// explainEmptyAlbumSources derives the most actionable reason for an empty
// album-source result. Ordering is intentional and unit-tested: the first
// condition that fully explains the emptiness wins.
func explainEmptyAlbumSources(in albumSourcesEmptyInput) (string, string) {
	if in.SourceCount > 0 {
		return "", ""
	}
	if in.TimedOut {
		return albumSourcesEmptySearchTimeout, "The source search reached its time budget before any provider answered. Results still arriving are added automatically; retry, or raise the album source budget in Settings -> Sources."
	}
	if !in.DaemonConnected {
		return albumSourcesEmptyDaemonOffline, "peerpolisd is offline, so local and group sources could not be checked. Reconnect the daemon and try again."
	}
	if !in.ExternalIncluded {
		if in.ExternalMode == config.ExternalFallbackAsk {
			if in.ExternalProviders > 0 {
				return albumSourcesEmptyExternalDisabledAsk, "No local or group release matched, and external search is set to Ask. Enable external sources for this search to query your providers."
			}
			return albumSourcesEmptyNoExternalProviders, "No local or group release matched, and no external providers are enabled. Add a provider in Settings -> Addons."
		}
		if in.ExternalProviders == 0 {
			return albumSourcesEmptyNoExternalProviders, "No local or group release matched, and no external providers are enabled. Add a provider in Settings -> Addons."
		}
		return albumSourcesEmptyExternalNotRequested, "No local or group release matched. External search is off for this search; enable it to look for public releases."
	}
	if in.ExternalProviders == 0 {
		return albumSourcesEmptyNoExternalProviders, "No local or group release matched, and no external providers are enabled. Add a provider in Settings -> Addons."
	}
	if in.ProviderErrorCount > 0 && in.ProviderQueries > 0 {
		return albumSourcesEmptyAllProvidersFailed, "External providers were queried but every request failed. Check the provider status in Settings -> Addons and retry."
	}
	if (in.ProviderQueryLimit > 0 && in.ProviderQueries >= in.ProviderQueryLimit) ||
		(in.InspectCallLimit > 0 && in.InspectCalls >= in.InspectCallLimit) {
		return albumSourcesEmptyQueryBudgetExhausted, "The provider query budget was reached before a matching release was found. Try again later."
	}
	return albumSourcesEmptyNoSourcesFound, "No release matched this album among the checked local, group, and external sources. Retry or check your providers."
}

// albumSourcesLogInput carries the privacy-safe diagnostics fields for one
// interactive album-source resolution. It never contains titles, hashes,
// magnets, URLs, or tokens.
type albumSourcesLogInput struct {
	AlbumMBIDPresent   bool
	AlbumTitlePresent  bool
	ArtistPresent      bool
	TrackCount         int
	IncludeRequested   bool
	IncludeEffective   bool
	ExternalMode       string
	ProvidersAvailable int
	ForceRefresh       bool
	Cached             bool
	State              string
	SourceCount        int
	ProviderErrorCount int
	EmptyReason        string
	StartedAt          time.Time
}

// logAlbumSourcesResolve emits one structured, privacy-safe diagnostic line.
func (r *Router) logAlbumSourcesResolve(in albumSourcesLogInput) {
	if r == nil || r.logger == nil {
		return
	}
	elapsedMS := int64(0)
	if !in.StartedAt.IsZero() {
		elapsedMS = time.Since(in.StartedAt).Milliseconds()
	}
	r.logger.Debug("album.sources.resolve",
		"album_mbid_present", in.AlbumMBIDPresent,
		"album_title_present", in.AlbumTitlePresent,
		"artist_present", in.ArtistPresent,
		"track_count", in.TrackCount,
		"include_external_requested", in.IncludeRequested,
		"include_external_effective", in.IncludeEffective,
		"external_mode", in.ExternalMode,
		"external_providers_available", in.ProvidersAvailable,
		"force_refresh", in.ForceRefresh,
		"cached", in.Cached,
		"state", in.State,
		"source_count", in.SourceCount,
		"provider_error_count", in.ProviderErrorCount,
		"empty_reason", in.EmptyReason,
		"elapsed_ms", elapsedMS,
	)
}

// externalFallbackMode returns the configured Auto/Ask policy without
// panicking on a missing settings store.
func (r *Router) externalFallbackMode() string {
	if r == nil || r.settingsStore == nil {
		return config.ExternalFallbackAuto
	}
	if strings.EqualFold(strings.TrimSpace(r.settingsStore.Get().Playback.ExternalFallbackMode), config.ExternalFallbackAsk) {
		return config.ExternalFallbackAsk
	}
	return config.ExternalFallbackAuto
}

// debridEnabled reports the user's Debrid enrichment toggle. The UI uses it to
// distinguish "no provider configured" from "Debrid disabled" instead of
// silently omitting every cache-status line.
func (r *Router) debridEnabled() bool {
	if r == nil || r.settingsStore == nil {
		return false
	}
	return r.settingsStore.Get().Debrid.Enabled
}

// isDaemonConnected reports daemon connectivity through the injectable probe
// installed by Start (tests may override it after Start).
func (r *Router) isDaemonConnected() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	probe := r.daemonConnectedFn
	r.mu.RUnlock()
	if probe != nil {
		return probe()
	}
	return false
}
