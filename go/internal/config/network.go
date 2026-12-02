package config

import (
	"strings"
	"sync"
	"time"
)

const (
	ConnWiFi    = "wifi"
	ConnMetered = "metered"
	ConnOffline = "offline"

	DeferReasonOffline     = "offline"
	DeferReasonMetered     = "deferred_metered"
	DeferReasonNotCharging = "deferred_not_charging"
)

// NetworkState holds the current runtime connectivity and power state.
// On desktop this can be controlled manually via network.state.update; on Android
// it will be updated from ConnectivityManager/BatteryManager in UI Milestone 10.
type NetworkState struct {
	ConnectionType string `json:"connection_type"` // "wifi" | "metered" | "offline"
	IsCharging     bool   `json:"is_charging"`
	UpdatedAtUnix  int64  `json:"updated_at_unix"`
}

// NetworkPolicyDecision is the evaluated runtime policy derived from NetworkState
// and persisted NetworkSettings.
type NetworkPolicyDecision struct {
	EffectiveOffline        bool   `json:"effective_offline"`
	EffectiveQualityProfile string `json:"effective_quality_profile"`
	Tier0SyncAllowed        bool   `json:"tier0_sync_allowed"`
	Tier0SyncDeferReason    string `json:"tier0_sync_defer_reason,omitempty"`
	ProactiveSeedingAllowed bool   `json:"proactive_seeding_allowed"`
	ProactiveSeedingReason  string `json:"proactive_seeding_reason,omitempty"`
}

// NormalizeConnectionType canonicalizes a network connection type string.
func NormalizeConnectionType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ConnMetered, "cellular", "mobile":
		return ConnMetered
	case ConnOffline, "none", "disconnected":
		return ConnOffline
	default:
		return ConnWiFi
	}
}

// EvaluateNetworkPolicy computes effective offline state, quality profile, and sync/seeding gates.
func EvaluateNetworkPolicy(state NetworkState, netCfg NetworkSettings, fallbackQuality string) NetworkPolicyDecision {
	conn := NormalizeConnectionType(state.ConnectionType)
	effectiveOffline := netCfg.OfflineModeForced || conn == ConnOffline

	fallback := normalizeQualityProfile(fallbackQuality, "lossless")
	effQuality := fallback
	switch conn {
	case ConnMetered:
		effQuality = normalizeQualityProfile(netCfg.MeteredQualityProfile, "balanced")
	case ConnWiFi:
		effQuality = normalizeQualityProfile(netCfg.WiFiQualityProfile, fallback)
	}

	decision := NetworkPolicyDecision{
		EffectiveOffline:        effectiveOffline,
		EffectiveQualityProfile: effQuality,
		Tier0SyncAllowed:        true,
		ProactiveSeedingAllowed: true,
	}

	switch {
	case effectiveOffline:
		decision.Tier0SyncAllowed = false
		decision.Tier0SyncDeferReason = DeferReasonOffline
	case netCfg.WiFiOnlyTier0Sync && conn == ConnMetered:
		decision.Tier0SyncAllowed = false
		decision.Tier0SyncDeferReason = DeferReasonMetered
	case netCfg.ChargingOnlySync && !state.IsCharging:
		decision.Tier0SyncAllowed = false
		decision.Tier0SyncDeferReason = DeferReasonNotCharging
	}

	switch {
	case effectiveOffline:
		decision.ProactiveSeedingAllowed = false
		decision.ProactiveSeedingReason = DeferReasonOffline
	case netCfg.WiFiOnlyProactiveSeeding && conn == ConnMetered:
		decision.ProactiveSeedingAllowed = false
		decision.ProactiveSeedingReason = DeferReasonMetered
	case netCfg.ChargingOnlySync && !state.IsCharging:
		decision.ProactiveSeedingAllowed = false
		decision.ProactiveSeedingReason = DeferReasonNotCharging
	}

	return decision
}

// NetworkStateTracker stores runtime NetworkState safely across goroutines.
type NetworkStateTracker struct {
	mu    sync.RWMutex
	state NetworkState
	now   func() time.Time
}

// NewNetworkStateTracker initializes runtime network state (default: Wi-Fi + charging).
func NewNetworkStateTracker(initialOffline bool) *NetworkStateTracker {
	conn := ConnWiFi
	if initialOffline {
		conn = ConnOffline
	}
	nowFn := func() time.Time { return time.Now().UTC() }
	return &NetworkStateTracker{
		state: NetworkState{
			ConnectionType: conn,
			IsCharging:     true,
			UpdatedAtUnix:  nowFn().Unix(),
		},
		now: nowFn,
	}
}

// Get returns a snapshot of the active NetworkState.
func (t *NetworkStateTracker) Get() NetworkState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.state
}

// Update atomically updates connection type (if non-empty) and charging state (if non-nil).
func (t *NetworkStateTracker) Update(connType string, isCharging *bool) NetworkState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if strings.TrimSpace(connType) != "" {
		t.state.ConnectionType = NormalizeConnectionType(connType)
	}
	if isCharging != nil {
		t.state.IsCharging = *isCharging
	}
	t.state.UpdatedAtUnix = t.now().UTC().Unix()
	return t.state
}
