package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// DebridDiagnosticsDTO is the token-free Debrid telemetry section. No field can hold
// a token, signed URL, header, magnet, tracker, or provider response body.
type DebridDiagnosticsDTO struct {
	Configured         bool                         `json:"configured"`
	Enabled            bool                         `json:"enabled"`
	DaemonConnected    bool                         `json:"daemon_connected"`
	TransfersSupported bool                         `json:"transfers_supported"`
	Cloud              DebridCloudSummaryDTO        `json:"cloud"`
	Cache              DebridCacheStatsDTO          `json:"cache"`
	Availability       DebridAvailabilityStatsDTO   `json:"availability"`
	Mapping            DebridContentMappingStatsDTO `json:"mapping"`
	Providers          []DebridProviderHealthDTO    `json:"providers"`
	Reciprocity        DebridReciprocityDTO         `json:"reciprocity"`
	Degraded           bool                         `json:"degraded"`
	Messages           []string                     `json:"messages"`
	UpdatedAtUnix      int64                        `json:"updated_at_unix"`
}

type DebridCloudSummaryDTO struct {
	Mode                    string                  `json:"mode"`
	MaxConcurrentJobs       int                     `json:"max_concurrent_jobs"`
	PerProviderCap          int                     `json:"per_provider_cap"`
	AutoDownloadAfterCache  bool                    `json:"auto_download_after_cache"`
	CacheDownloadedTorrents bool                    `json:"cache_downloaded_torrents"`
	CacheProviderIDs        []string                `json:"cache_provider_ids,omitempty"`
	Jobs                    DebridCloudJobCountsDTO `json:"jobs"`
	Slots                   DebridCloudSlotsDTO     `json:"slots"`
	ActiveJobs              []DebridCloudJobDTO     `json:"active_jobs"`
}

// DebridContentMappingStatsDTO is aggregate-only: it never exposes album
// identity, hashes, paths or provider details.
type DebridContentMappingStatsDTO struct {
	Rows    int `json:"rows"`
	Cached  int `json:"cached"`
	Pending int `json:"pending"`
	Failed  int `json:"failed"`
	Stale   int `json:"stale"`
	Files   int `json:"files"`
}

type DebridCloudJobCountsDTO struct {
	Queued      int `json:"queued"`
	Downloading int `json:"downloading"`
	Ready       int `json:"ready"`
	Error       int `json:"error"`
	Canceled    int `json:"canceled"`
	Total       int `json:"total"`
}

type DebridCloudSlotsDTO struct {
	GlobalUsed int                       `json:"global_used"`
	GlobalMax  int                       `json:"global_max"`
	Providers  []DebridCloudProviderSlot `json:"providers"`
}

type DebridCloudProviderSlot struct {
	ProviderID string `json:"provider_id"`
	Used       int    `json:"used"`
	Max        int    `json:"max"`
}

type DebridCloudJobDTO struct {
	JobID                  string   `json:"job_id"`
	ProviderID             string   `json:"provider_id"`
	Origin                 string   `json:"origin,omitempty"`
	MappingID              string   `json:"mapping_id,omitempty"`
	ProviderName           string   `json:"provider_name"`
	AlbumMBID              string   `json:"album_mbid,omitempty"`
	AlbumTitle             string   `json:"album_title"`
	ArtistName             string   `json:"artist_name,omitempty"`
	InfoHash               string   `json:"info_hash"`
	Status                 string   `json:"status"`
	WaitReason             string   `json:"wait_reason,omitempty"`
	HandoffState           string   `json:"handoff_state"`
	ProgressPercent        int      `json:"progress_percent"`
	Seeders                int      `json:"seeders"`
	SpeedBps               int64    `json:"speed_bps"`
	FileCount              int      `json:"file_count"`
	MatchedTracks          int      `json:"matched_tracks"`
	TotalTracks            int      `json:"total_tracks"`
	UnmatchedTrackTitles   []string `json:"unmatched_track_titles,omitempty"`
	AutoDownloadAfterCache bool     `json:"auto_download_after_cache"`
	ErrorCode              string   `json:"error_code,omitempty"`
	ErrorText              string   `json:"error_text,omitempty"`
	TransferIDs            []string `json:"transfer_ids,omitempty"`
	CreatedAt              int64    `json:"created_at"`
	UpdatedAt              int64    `json:"updated_at"`
	ReadyAt                int64    `json:"ready_at,omitempty"`
}

type DebridCacheStatsDTO struct {
	Entries           int                     `json:"entries"`
	ExpiredEntries    int                     `json:"expired_entries"`
	Providers         []DebridCacheByProvider `json:"providers"`
	LastClearedAtUnix int64                   `json:"last_cleared_at_unix"`
	ClearedEntries    int                     `json:"cleared_entries,omitempty"`
}

type DebridCacheByProvider struct {
	ProviderID string `json:"provider_id"`
	Entries    int    `json:"entries"`
}

type DebridAvailabilityStatsDTO struct {
	Checks               uint64  `json:"checks"`
	Hits                 uint64  `json:"hits"`
	Misses               uint64  `json:"misses"`
	HitRatePct           float64 `json:"hit_rate_pct"`
	CacheMemoryHits      uint64  `json:"cache_memory_hits"`
	CacheSQLiteHits      uint64  `json:"cache_sqlite_hits"`
	Errors               uint64  `json:"errors"`
	SessionChecks        uint64  `json:"session_checks"`
	SessionHits          uint64  `json:"session_hits"`
	SessionHitRatePct    float64 `json:"session_hit_rate_pct"`
	LatencyMSLast        int64   `json:"latency_ms_last"`
	LatencyMSAvgRolling  float64 `json:"latency_ms_avg_rolling"`
	LatencyMSAvgLifetime float64 `json:"latency_ms_avg_lifetime"`
}

type DebridProviderHealthDTO struct {
	ProviderID           string            `json:"provider_id"`
	Kind                 string            `json:"kind"`
	Name                 string            `json:"name"`
	Priority             int               `json:"priority"`
	Enabled              bool              `json:"enabled"`
	CloudSupported       bool              `json:"cloud_supported"`
	CloudUnsupportedWhy  string            `json:"cloud_unsupported_reason,omitempty"`
	AccountLabel         string            `json:"account_label,omitempty"`
	Plan                 string            `json:"plan,omitempty"`
	PlanExpiresAtUnix    int64             `json:"plan_expires_at_unix,omitempty"`
	PlanExpiresInDays    int               `json:"plan_expires_in_days,omitempty"`
	Reachable            bool              `json:"reachable"`
	LastTestAtUnix       int64             `json:"last_test_at_unix,omitempty"`
	LastTestOK           bool              `json:"last_test_ok"`
	LastAPIAtUnix        int64             `json:"last_api_at_unix,omitempty"`
	LastErrorCode        string            `json:"last_error_code,omitempty"`
	RateLimitedUntilUnix int64             `json:"rate_limited_until_unix,omitempty"`
	LatencyMSAvgRolling  float64           `json:"latency_ms_avg_rolling"`
	APICalls             uint64            `json:"api_calls"`
	APIFailures          uint64            `json:"api_failures"`
	JobsActive           int               `json:"jobs_active"`
	JobsReady            int               `json:"jobs_ready"`
	Errors               DebridErrorCounts `json:"errors"`
}

type DebridErrorCounts struct {
	Auth        uint64 `json:"auth"`
	RateLimited uint64 `json:"rate_limited"`
	NoCache     uint64 `json:"no_cache"`
	Unavailable uint64 `json:"unavailable"`
	Other       uint64 `json:"other"`
}

type DebridReciprocityDTO struct {
	StreamsOpened          uint64 `json:"streams_opened"`
	BytesIngestedFinalized uint64 `json:"bytes_ingested_finalized"`
	BytesIngestedPending   uint64 `json:"bytes_ingested_pending"`
	BytesSeededEstimated   uint64 `json:"bytes_seeded_estimated"`
	SeedMethod             string `json:"seed_method"`
	OpenTransfers          int    `json:"open_transfers"`
	Stale                  bool   `json:"stale"`
}

// collectDebridDiagnostics reads only local state; it never requires the daemon.
func (r *Router) collectDebridDiagnostics(ctx context.Context) DebridDiagnosticsDTO {
	dto := DebridDiagnosticsDTO{
		Cloud: DebridCloudSummaryDTO{
			Mode: "manual", MaxConcurrentJobs: 2, PerProviderCap: 1,
			ActiveJobs: []DebridCloudJobDTO{},
			Slots:      DebridCloudSlotsDTO{Providers: []DebridCloudProviderSlot{}},
		},
		Cache:         DebridCacheStatsDTO{Providers: []DebridCacheByProvider{}},
		Providers:     []DebridProviderHealthDTO{},
		Reciprocity:   DebridReciprocityDTO{SeedMethod: "rate_integration"},
		Messages:      []string{},
		UpdatedAtUnix: time.Now().UTC().Unix(),
	}
	settings := configSettingsSnapshot(r)
	dto.Configured = len(settings.Debrid.Providers) > 0
	dto.Enabled = settings.Debrid.Enabled
	cloud := settings.Debrid.Cloud
	dto.Cloud.Mode = cloud.Mode
	dto.Cloud.MaxConcurrentJobs = cloud.MaxConcurrentJobs
	dto.Cloud.PerProviderCap = cloud.PerProviderCap
	dto.Cloud.AutoDownloadAfterCache = cloud.AutoDownloadAfterCache
	dto.Cloud.CacheDownloadedTorrents = cloud.CacheDownloadedTorrents
	dto.Cloud.CacheProviderIDs = append([]string(nil), cloud.CacheProviderIDs...)
	if r.debridContentStore != nil {
		if counts, err := r.debridContentStore.Counts(ctx); err == nil {
			dto.Mapping = DebridContentMappingStatsDTO{
				Rows: counts.Rows, Cached: counts.Cached, Pending: counts.Pending,
				Failed: counts.Failed, Stale: counts.Stale, Files: counts.Files,
			}
		}
	}

	if r.daemonClient != nil {
		dto.DaemonConnected = r.daemonClient.IsConnected()
		dto.TransfersSupported = r.daemonClient.SupportsTransfers()
	}

	var snap resolvers.DebridMetricsSnapshot
	if r.debridMetrics != nil {
		snap = r.debridMetrics.Snapshot()
	}
	dto.Availability = DebridAvailabilityStatsDTO{
		Checks:               uint64(snap.Global.AvailabilityChecks),
		Hits:                 uint64(snap.Global.AvailabilityHits),
		Misses:               uint64(snap.Global.AvailabilityMisses),
		CacheMemoryHits:      uint64(snap.Global.AvailabilityCacheMemory),
		CacheSQLiteHits:      uint64(snap.Global.AvailabilityCacheSQLite),
		Errors:               uint64(snap.Global.AvailabilityErrors),
		SessionChecks:        uint64(snap.SessionGlobal.AvailabilityChecks),
		SessionHits:          uint64(snap.SessionGlobal.AvailabilityHits),
		LatencyMSAvgLifetime: avgLatency(snap.Global.LatencyMSSum, snap.Global.LatencySamples),
	}
	dto.Availability.HitRatePct = resolvers.HitRatePct(snap.Global.AvailabilityHits, snap.Global.AvailabilityChecks)
	dto.Availability.SessionHitRatePct = resolvers.HitRatePct(snap.SessionGlobal.AvailabilityHits, snap.SessionGlobal.AvailabilityChecks)

	// Cache rows.
	if r.debridAvailability != nil {
		entries, expired, err := r.debridAvailability.Count(ctx, "")
		if err != nil {
			dto.Degraded = true
			dto.Messages = append(dto.Messages, "Debrid cache statistics are partially unavailable.")
		} else {
			dto.Cache.Entries = entries
			dto.Cache.ExpiredEntries = expired
		}
		if byProvider, err := r.debridAvailability.CountByProvider(ctx); err == nil {
			for _, p := range settings.Debrid.Providers {
				dto.Cache.Providers = append(dto.Cache.Providers, DebridCacheByProvider{ProviderID: p.ID, Entries: byProvider[p.ID]})
			}
		}
	}

	// Cloud jobs.
	var counts map[string]library.DebridCloudCounts
	if r.debridCloudStore != nil {
		if c, err := r.debridCloudStore.Counts(ctx); err == nil {
			dto.Cloud.Jobs = DebridCloudJobCountsDTO{
				Queued: c.Queued, Downloading: c.Downloading, Ready: c.Ready,
				Error: c.Error, Canceled: c.Canceled, Total: c.Total,
			}
		}
		if byProvider, err := r.debridCloudStore.CountsByProvider(ctx); err == nil {
			counts = byProvider
		}
		active, err := r.debridCloudStore.List(ctx, library.DebridCloudJobFilter{Limit: 10})
		if err == nil {
			usedGlobal := 0
			for _, j := range active {
				if j.Status == library.DebridCloudDownloading {
					usedGlobal++
				}
				dto.Cloud.ActiveJobs = append(dto.Cloud.ActiveJobs, r.cloudJobDTO(j))
			}
			dto.Cloud.Slots.GlobalUsed = usedGlobal
			dto.Cloud.Slots.GlobalMax = cloud.MaxConcurrentJobs
			for _, p := range settings.Debrid.Providers {
				used := 0
				if c, ok := counts[p.ID]; ok {
					used = c.Downloading
				}
				dto.Cloud.Slots.Providers = append(dto.Cloud.Slots.Providers, DebridCloudProviderSlot{
					ProviderID: p.ID, Used: used, Max: cloud.PerProviderCap,
				})
			}
		}
	}

	// Provider health.
	for _, p := range settings.Debrid.Providers {
		health := DebridProviderHealthDTO{
			ProviderID: p.ID, Kind: p.Kind, Name: p.Name, Priority: p.PriorityOrder,
			Enabled: p.Enabled, AccountLabel: p.AccountLabel, Plan: p.Plan,
			PlanExpiresAtUnix: p.PlanExpiresAt, LastTestAtUnix: p.LastTestAtUnix,
			LastTestOK: p.LastTestOK,
		}
		health.CloudSupported = cloudCapableKind(p.Kind)
		health.CloudUnsupportedWhy = cloudUnsupportedReason(p.Kind)
		if p.PlanExpiresAt > 0 {
			days := int(time.Until(time.Unix(p.PlanExpiresAt, 0)).Hours() / 24)
			if days < 0 {
				days = 0
			}
			health.PlanExpiresInDays = days
		}
		if c, ok := snap.Providers[p.ID]; ok {
			health.APICalls = uint64(c.APICalls)
			health.APIFailures = uint64(c.APIFailures)
			health.Errors = DebridErrorCounts{
				Auth: uint64(c.ErrAuth), RateLimited: uint64(c.ErrRateLimited),
				NoCache: uint64(c.ErrNoCache), Unavailable: uint64(c.ErrUnavailable), Other: uint64(c.ErrOther),
			}
			health.LatencyMSAvgRolling = snap.LatencyMSRolling[p.ID]
			health.LastAPIAtUnix = snap.LastAPIAt[p.ID]
			health.LastErrorCode = snap.LastAPIErr[p.ID]
			health.RateLimitedUntilUnix = snap.RateLimitedUntil[p.ID]
		}
		health.Reachable = p.LastTestOK || (health.LastAPIAtUnix > 0 && health.LastErrorCode == "" &&
			time.Now().Unix()-health.LastAPIAtUnix < 24*3600)
		if counts != nil {
			health.JobsActive = counts[p.ID].Queued + counts[p.ID].Downloading
			health.JobsReady = counts[p.ID].Ready
		}
		dto.Providers = append(dto.Providers, health)
	}

	// Reciprocity.
	dto.Reciprocity.StreamsOpened = uint64(snap.Global.StreamsOpened)
	dto.Reciprocity.BytesIngestedFinalized = uint64(maxInt64(snap.Global.BytesIngested, 0))
	dto.Reciprocity.BytesIngestedPending = uint64(maxInt64(snap.BytesIngestedLive, 0))
	dto.Reciprocity.BytesSeededEstimated = uint64(maxInt64(snap.Global.BytesSeededEstimated, 0))
	dto.Reciprocity.OpenTransfers = len(snap.OpenTransferIDs)
	watchActive := r.transferWatcher != nil && r.transferWatcher.Active()
	dto.Reciprocity.Stale = !watchActive || !dto.DaemonConnected
	if !dto.Configured {
		dto.Reciprocity.Stale = true
	}
	return dto
}

func (r *Router) resolversProviders() []resolvers.DebridProvider {
	if r.resolver == nil {
		return nil
	}
	svc := r.resolver.DebridService()
	if svc == nil {
		return nil
	}
	return svc.RegistryProviders()
}

func providerByID(providers []resolvers.DebridProvider, id string) resolvers.DebridProvider {
	for _, p := range providers {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

func avgLatency(sum, samples int64) float64 {
	if samples <= 0 {
		return 0
	}
	return float64(sum) / float64(samples)
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// handleDebridStats returns the Debrid-only telemetry payload.
func (r *Router) handleDebridStats(reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "debrid.stats"); err != nil {
		return EncodeError(err)
	}
	return EncodeOK(r.collectDebridDiagnostics(context.Background()))
}

// handleDebridCacheClear clears the availability cache and returns refreshed stats.
func (r *Router) handleDebridCacheClear(ctx context.Context, reqJSON []byte) []byte {
	var req struct {
		ProviderID string `json:"provider_id"`
	}
	if trimmed := bytesTrim(reqJSON); len(trimmed) > 0 {
		if err := jsonUnmarshalStrict(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
	}
	clearedMemory := 0
	clearedRows := 0
	if r.resolver != nil {
		if svc := r.resolver.DebridService(); svc != nil {
			mem, rows, err := svc.ClearAvailability(ctx, req.ProviderID)
			clearedMemory, clearedRows = mem, rows
			if err != nil {
				return EncodeErrorCode("store_error", errors.New("Could not clear the availability cache."))
			}
		}
	}
	stats := r.collectDebridDiagnostics(ctx)
	stats.Cache.ClearedEntries = clearedRows
	return EncodeOK(map[string]any{
		"provider_id": req.ProviderID, "cleared_entries": clearedRows,
		"cleared_memory": clearedMemory, "stats": stats,
	})
}

// configSettingsSnapshot returns current settings, or zero defaults when unavailable.
func configSettingsSnapshot(r *Router) config.Settings {
	if r == nil || r.settingsStore == nil {
		return config.DefaultSettings()
	}
	return r.settingsStore.Get()
}

// jsonUnmarshalStrict rejects unknown fields (used by the cloud command surface).
func jsonUnmarshalStrict(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	return nil
}
