package app

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI Milestone 64: playback comforts. The Go core owns the persistent speed /
// silence-skip preference and the sleep-timer state machine; the C++ audio
// controller only applies the resulting rate/filter and performs the fade-out
// when the core reports that the timer fired.
const (
	sleepTimerModeOff        = "off"
	sleepTimerModeDeadline   = "deadline"
	sleepTimerModeEndOfTrack = "end_of_track"

	minSleepTimerMinutes = 1
	maxSleepTimerMinutes = 720
)

type comfortsTimer interface {
	Stop() bool
}

type playbackSleepTimerState struct {
	Mode         string `json:"mode"`
	Minutes      int    `json:"minutes"`
	RemainingSec int    `json:"remaining_sec"`
	DeadlineUnix int64  `json:"deadline_unix"`
}

type playbackComfortsState struct {
	Speed       float64                 `json:"speed"`
	SilenceSkip bool                    `json:"silence_skip"`
	SleepTimer  playbackSleepTimerState `json:"sleep_timer"`
}

type playbackComforts struct {
	mu    sync.Mutex
	store *config.SettingsStore
	emit  func(eventType string, payload any) error
	now   func() time.Time
	after func(time.Duration, func()) comfortsTimer

	speed       float64
	silenceSkip bool
	mode        string
	minutes     int
	deadline    time.Time
	timer       comfortsTimer
}

func newPlaybackComforts(store *config.SettingsStore, emit func(string, any) error) *playbackComforts {
	speed := config.DefaultPlaybackSpeed
	silenceSkip := false
	if store != nil {
		pb := store.Get().Playback
		speed = clampPlaybackSpeed(pb.Speed)
		silenceSkip = pb.SilenceSkip
	}
	return &playbackComforts{
		store:       store,
		emit:        emit,
		now:         time.Now,
		after:       func(d time.Duration, f func()) comfortsTimer { return time.AfterFunc(d, f) },
		speed:       speed,
		silenceSkip: silenceSkip,
		mode:        sleepTimerModeOff,
	}
}

func clampPlaybackSpeed(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return config.DefaultPlaybackSpeed
	}
	if value < config.MinPlaybackSpeed {
		return config.MinPlaybackSpeed
	}
	if value > config.MaxPlaybackSpeed {
		return config.MaxPlaybackSpeed
	}
	return value
}

// Snapshot returns the current comfort state.
func (m *playbackComforts) Snapshot() playbackComfortsState {
	if m == nil {
		return playbackComfortsState{Speed: config.DefaultPlaybackSpeed, SleepTimer: playbackSleepTimerState{Mode: sleepTimerModeOff}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *playbackComforts) snapshotLocked() playbackComfortsState {
	remaining := 0
	if m.mode == sleepTimerModeDeadline && !m.deadline.IsZero() {
		left := m.deadline.Sub(m.now())
		if left > 0 {
			remaining = int(math.Ceil(left.Seconds()))
		}
	}
	deadlineUnix := int64(0)
	if !m.deadline.IsZero() {
		deadlineUnix = m.deadline.Unix()
	}
	return playbackComfortsState{
		Speed:       m.speed,
		SilenceSkip: m.silenceSkip,
		SleepTimer: playbackSleepTimerState{
			Mode:         m.mode,
			Minutes:      m.minutes,
			RemainingSec: remaining,
			DeadlineUnix: deadlineUnix,
		},
	}
}

// ApplySettings adopts persisted speed/silence preferences without rewriting them.
func (m *playbackComforts) ApplySettings(playback config.PlaybackSettings) {
	if m == nil {
		return
	}
	m.mu.Lock()
	nextSpeed := clampPlaybackSpeed(playback.Speed)
	nextSilence := playback.SilenceSkip
	changed := nextSpeed != m.speed || nextSilence != m.silenceSkip
	m.speed = nextSpeed
	m.silenceSkip = nextSilence
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	if changed {
		m.emitState(snapshot)
	}
}

// SetSpeed clamps, persists and applies a new playback rate.
func (m *playbackComforts) SetSpeed(speed float64) (playbackComfortsState, error) {
	if m == nil {
		return playbackComfortsState{}, fmt.Errorf("playback comforts are not initialized")
	}
	next := clampPlaybackSpeed(speed)
	if err := m.persistSpeed(next); err != nil {
		return m.Snapshot(), err
	}
	m.mu.Lock()
	m.speed = next
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitState(snapshot)
	return snapshot, nil
}

// SetSilenceSkip persists and applies the optional silence-skipping preference.
func (m *playbackComforts) SetSilenceSkip(enabled bool) (playbackComfortsState, error) {
	if m == nil {
		return playbackComfortsState{}, fmt.Errorf("playback comforts are not initialized")
	}
	if err := m.persistSilenceSkip(enabled); err != nil {
		return m.Snapshot(), err
	}
	m.mu.Lock()
	m.silenceSkip = enabled
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitState(snapshot)
	return snapshot, nil
}

func (m *playbackComforts) persistSpeed(speed float64) error {
	if m.store == nil {
		return nil
	}
	current := m.store.Get()
	current.Playback.Speed = speed
	updated, err := m.store.Update(current)
	if err != nil {
		return fmt.Errorf("persist playback speed: %w", err)
	}
	m.mu.Lock()
	m.speed = clampPlaybackSpeed(updated.Playback.Speed)
	m.mu.Unlock()
	return nil
}

func (m *playbackComforts) persistSilenceSkip(enabled bool) error {
	if m.store == nil {
		return nil
	}
	current := m.store.Get()
	current.Playback.SilenceSkip = enabled
	if _, err := m.store.Update(current); err != nil {
		return fmt.Errorf("persist silence skip: %w", err)
	}
	return nil
}

// StartSleepTimer arms a deadline timer after the given number of minutes.
func (m *playbackComforts) StartSleepTimer(minutes int) (playbackComfortsState, error) {
	if m == nil {
		return playbackComfortsState{}, fmt.Errorf("playback comforts are not initialized")
	}
	if minutes < minSleepTimerMinutes || minutes > maxSleepTimerMinutes {
		return m.Snapshot(), fmt.Errorf("sleep timer minutes must be within %d..%d", minSleepTimerMinutes, maxSleepTimerMinutes)
	}
	m.mu.Lock()
	m.stopTimerLocked()
	m.mode = sleepTimerModeDeadline
	m.minutes = minutes
	m.deadline = m.now().Add(time.Duration(minutes) * time.Minute)
	duration := time.Duration(minutes) * time.Minute
	m.timer = m.after(duration, m.fireDeadline)
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitState(snapshot)
	return snapshot, nil
}

// StartSleepTimerEndOfTrack arms the end-of-track variant.
func (m *playbackComforts) StartSleepTimerEndOfTrack() (playbackComfortsState, error) {
	if m == nil {
		return playbackComfortsState{}, fmt.Errorf("playback comforts are not initialized")
	}
	m.mu.Lock()
	m.stopTimerLocked()
	m.mode = sleepTimerModeEndOfTrack
	m.minutes = 0
	m.deadline = time.Time{}
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitState(snapshot)
	return snapshot, nil
}

// CancelSleepTimer disarms any pending timer.
func (m *playbackComforts) CancelSleepTimer() playbackComfortsState {
	if m == nil {
		return playbackComfortsState{Speed: config.DefaultPlaybackSpeed, SleepTimer: playbackSleepTimerState{Mode: sleepTimerModeOff}}
	}
	m.mu.Lock()
	m.stopTimerLocked()
	m.mode = sleepTimerModeOff
	m.minutes = 0
	m.deadline = time.Time{}
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitState(snapshot)
	return snapshot
}

// OnTrackEnded reports whether playback must stop now. It clears an armed
// end-of-track timer and notifies the UI exactly once.
func (m *playbackComforts) OnTrackEnded() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	if m.mode != sleepTimerModeEndOfTrack {
		m.mu.Unlock()
		return false
	}
	m.mode = sleepTimerModeOff
	m.minutes = 0
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitFired("end_of_track")
	m.emitState(snapshot)
	return true
}

func (m *playbackComforts) fireDeadline() {
	m.mu.Lock()
	if m.mode != sleepTimerModeDeadline {
		m.mu.Unlock()
		return
	}
	m.mode = sleepTimerModeOff
	m.minutes = 0
	m.deadline = time.Time{}
	m.timer = nil
	snapshot := m.snapshotLocked()
	m.mu.Unlock()
	m.emitFired("deadline")
	m.emitState(snapshot)
}

func (m *playbackComforts) stopTimerLocked() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

// Stop cancels the timer during router shutdown.
func (m *playbackComforts) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopTimerLocked()
	m.mode = sleepTimerModeOff
	m.minutes = 0
	m.deadline = time.Time{}
	m.mu.Unlock()
}

func (m *playbackComforts) emitState(snapshot playbackComfortsState) {
	if m == nil || m.emit == nil {
		return
	}
	_ = m.emit("playback.comforts.updated", snapshot)
}

func (m *playbackComforts) emitFired(reason string) {
	if m == nil || m.emit == nil {
		return
	}
	_ = m.emit("playback.comforts.sleep_timer_fired", map[string]any{"reason": reason})
}

// --- Router command handlers -------------------------------------------------

func (r *Router) handlePlaybackComfortsGet(comforts *playbackComforts, _ []byte) []byte {
	if comforts == nil {
		return EncodeError(fmt.Errorf("playback comforts are not initialized"))
	}
	return EncodeOK(comforts.Snapshot())
}

func (r *Router) handlePlaybackComfortsSet(comforts *playbackComforts, reqJSON []byte) []byte {
	if comforts == nil {
		return EncodeError(fmt.Errorf("playback comforts are not initialized"))
	}
	var req struct {
		Speed       *float64 `json:"speed"`
		SilenceSkip *bool    `json:"silence_skip"`
	}
	if len(reqJSON) > 0 {
		if err := json.Unmarshal(reqJSON, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid playback.comforts.set request: %w", err))
		}
	}
	state := comforts.Snapshot()
	if req.Speed != nil {
		next, err := comforts.SetSpeed(*req.Speed)
		if err != nil {
			return EncodeError(err)
		}
		state = next
	}
	if req.SilenceSkip != nil {
		next, err := comforts.SetSilenceSkip(*req.SilenceSkip)
		if err != nil {
			return EncodeError(err)
		}
		state = next
	}
	return EncodeOK(state)
}

func (r *Router) handlePlaybackComfortsSleepTimerSet(comforts *playbackComforts, reqJSON []byte) []byte {
	if comforts == nil {
		return EncodeError(fmt.Errorf("playback comforts are not initialized"))
	}
	var req struct {
		Minutes    int  `json:"minutes"`
		EndOfTrack bool `json:"end_of_track"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid playback.comforts.sleep_timer.set request: %w", err))
	}
	var (
		state playbackComfortsState
		err   error
	)
	if req.EndOfTrack {
		state, err = comforts.StartSleepTimerEndOfTrack()
	} else {
		state, err = comforts.StartSleepTimer(req.Minutes)
	}
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	return EncodeOK(state)
}

func (r *Router) handlePlaybackComfortsSleepTimerCancel(comforts *playbackComforts, _ []byte) []byte {
	if comforts == nil {
		return EncodeError(fmt.Errorf("playback comforts are not initialized"))
	}
	return EncodeOK(comforts.CancelSleepTimer())
}

func (r *Router) handlePlaybackComfortsTrackEnded(comforts *playbackComforts, _ []byte) []byte {
	if comforts == nil {
		return EncodeError(fmt.Errorf("playback comforts are not initialized"))
	}
	return EncodeOK(map[string]bool{"stop": comforts.OnTrackEnded()})
}
