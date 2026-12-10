package app

import (
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI Milestone 60: one derivation point for every source-resolution budget.
// Nothing else in the client should invent a timeout for album or track source
// resolution; callers read a sourceBudgetPlan and pass the values down through
// the existing per-call options (no resolver state, no restart).
//
// The numbers are measured, not arbitrary:
//   - album B = 45 s is local p95 (≈6 s) + cold provider p95 (≈16 s) + YouTube
//     reserve (10 s) + an inspection slice (13 s);
//   - G = 20 s covers a late provider chain plus the remaining inspections;
//   - track TT = 10 s is local + a 5 s external phase + Debrid/rank + margin.
const (
	sourceBudgetAlbumMinSec = config.MinAlbumSourceBudgetSec
	sourceBudgetAlbumMaxSec = config.MaxAlbumSourceBudgetSec
	sourceBudgetTrackMinSec = config.MinTrackSourceBudgetSec
	sourceBudgetTrackMaxSec = config.MaxTrackSourceBudgetSec

	albumLocalBudget        = 5 * time.Second
	albumProviderSoftMin    = 8 * time.Second
	albumProviderSoftMax    = 20 * time.Second
	albumProviderCallMax    = 8 * time.Second
	albumInspectConcurrency = 2
	albumInspectCallMin     = 4 * time.Second
	albumInspectCallMax     = 12 * time.Second
	albumYouTubeReserveMax  = 10 * time.Second
	albumLateGraceMin       = 5 * time.Second
	albumLateGraceMax       = 20 * time.Second

	trackExternalMax           = 5 * time.Second
	trackExternalFloor         = time.Second
	trackExternalMaxConfigured = 10 * time.Second

	debridJobMin      = 4 * time.Second
	debridJobMax      = 10 * time.Second
	debridProviderMax = 2 * time.Second
)

// sourceBudgetPlan is the immutable per-call budget snapshot.
type sourceBudgetPlan struct {
	AlbumTotal         time.Duration // B: visible album deadline
	AlbumGrace         time.Duration // G: late provider window
	AlbumLocal         time.Duration // L: local/group phase cap
	AlbumProviderPhase time.Duration // P: provider fan-out phase cap
	AlbumProviderCall  time.Duration // C: one provider call cap
	AlbumInspectCall   time.Duration // I: one BEP 9 inspection cap
	AlbumInspectConcur int           // N: inspection workers
	AlbumYouTube       time.Duration // Y: Stage B reserve
	TrackTotal         time.Duration // TT: whole stream.resolve handler
	TrackExternal      time.Duration // E: external fan-out phase
	DebridJob          time.Duration // D: post-render Debrid job
	DebridProvider     time.Duration // Dp: one Debrid provider
}

// defaultSourceBudgetPlan is used when no settings store is available.
func defaultSourceBudgetPlan() sourceBudgetPlan {
	return deriveSourceBudgetPlan(
		time.Duration(config.DefaultAlbumSourceBudgetSec)*time.Second,
		time.Duration(config.DefaultTrackSourceBudgetSec)*time.Second,
	)
}

// sourceBudgetPlanFor snapshots the effective budgets for one request.
func sourceBudgetPlanFor(playback config.PlaybackSettings) sourceBudgetPlan {
	return deriveSourceBudgetPlan(
		time.Duration(clampBudgetSeconds(playback.AlbumSourceBudgetSec,
			config.DefaultAlbumSourceBudgetSec, sourceBudgetAlbumMinSec, sourceBudgetAlbumMaxSec))*time.Second,
		time.Duration(clampBudgetSeconds(playback.TrackSourceBudgetSec,
			config.DefaultTrackSourceBudgetSec, sourceBudgetTrackMinSec, sourceBudgetTrackMaxSec))*time.Second,
	)
}

// sourceBudgets returns the per-call plan, honoring the test-only override.
func (r *Router) sourceBudgets() sourceBudgetPlan {
	if r != nil && r.budgetOverride != nil {
		return *r.budgetOverride
	}
	if r != nil && r.settingsStore != nil {
		return sourceBudgetPlanFor(r.settingsStore.Get().Playback)
	}
	return defaultSourceBudgetPlan()
}

func deriveSourceBudgetPlan(album, track time.Duration) sourceBudgetPlan {
	if album <= 0 {
		album = time.Duration(config.DefaultAlbumSourceBudgetSec) * time.Second
	}
	if track <= 0 {
		track = time.Duration(config.DefaultTrackSourceBudgetSec) * time.Second
	}

	grace := clampDuration(album/2, albumLateGraceMin, albumLateGraceMax)
	hard := album + grace

	local := minDuration(albumLocalBudget, hard/8)

	providerPhase := clampDuration(
		time.Duration(float64(hard)*0.35),
		albumProviderSoftMin,
		albumProviderSoftMax,
	)
	providerCall := minDuration(albumProviderCallMax, providerPhase/2)
	inspectCall := clampDuration((hard-providerPhase)/2, albumInspectCallMin, albumInspectCallMax)
	youtube := minDuration(albumYouTubeReserveMax, maxDuration(0, hard-providerPhase-local))

	external := clampDuration(
		minDuration(trackExternalMax, maxDuration(trackExternalFloor, track-trackExternalFloor)),
		trackExternalFloor,
		trackExternalMaxConfigured,
	)

	debridJob := clampDuration(album/6, debridJobMin, debridJobMax)
	debridProvider := minDuration(debridProviderMax, debridJob/2)

	return sourceBudgetPlan{
		AlbumTotal:         album,
		AlbumGrace:         grace,
		AlbumLocal:         local,
		AlbumProviderPhase: providerPhase,
		AlbumProviderCall:  providerCall,
		AlbumInspectCall:   inspectCall,
		AlbumInspectConcur: albumInspectConcurrency,
		AlbumYouTube:       youtube,
		TrackTotal:         track,
		TrackExternal:      external,
		DebridJob:          debridJob,
		DebridProvider:     debridProvider,
	}
}

func clampBudgetSeconds(value, fallback, minValue, maxValue int) int {
	if value <= 0 {
		return fallback
	}
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func clampDuration(value, minValue, maxValue time.Duration) time.Duration {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
