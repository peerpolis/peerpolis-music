#pragma once

// UI Milestone 21 — truthful buffered-range math and emission bookkeeping.
//
// This header is intentionally free of libmpv and Qt Gui dependencies: it is compiled by the
// desktop app and by the C++ test target (see `ui/tests/test_audio_controller.cpp`), so the
// range math and the emit/dirty rules can be unit-tested without a media backend. Backends
// translate their native cache description into absolute media-time `BufferedRange` entries;
// the UI only ever consumes the resulting absolute end (ms).

#include <QVector>
#include <QtGlobal>

#include <algorithm>
#include <cstdlib>
#include <optional>

namespace peerpolis::audio {

// Absolute media-time range of contiguous playable/cached data, in milliseconds.
struct BufferedRange {
    qint64 startMs{0};
    qint64 endMs{0};
};

// A position within this distance of a range boundary still counts as inside the range, so
// timer/position jitter cannot flicker the buffered fill right at a range edge.
inline constexpr qint64 kBufferBoundaryToleranceMs = 50;

// Minimum material change of the absolute buffered end before the backend re-notifies.
// Keeps the backend at roughly <= 2 Hz for a continuously growing cache.
inline constexpr qint64 kBufferEmissionThresholdMs = 500;

// Returns the maximum absolute end (ms) among ranges containing `positionMs` (± tolerance).
// Ranges may be unsorted and may overlap. The result is clamped into [0, durationMs] when a
// positive duration is known; -1 means "no active range / unknown" and must draw no fill.
inline qint64 bufferedEndForPositionMs(
    qint64 positionMs,
    qint64 durationMs,
    const QVector<BufferedRange>& ranges
) {
    qint64 bestEndMs = -1;
    for (const BufferedRange& range : ranges) {
        const qint64 startMs = std::min(range.startMs, range.endMs);
        const qint64 endMs = std::max(range.startMs, range.endMs);
        if (positionMs + kBufferBoundaryToleranceMs < startMs) {
            continue;
        }
        if (positionMs - kBufferBoundaryToleranceMs > endMs) {
            continue;
        }
        qint64 clampedEndMs = std::max<qint64>(0, endMs);
        if (durationMs > 0) {
            clampedEndMs = std::min(clampedEndMs, durationMs);
        }
        bestEndMs = std::max(bestEndMs, clampedEndMs);
    }
    return bestEndMs;
}

// Pure emission bookkeeping for a backend buffer-end signal. It owns no media state: the caller
// feeds observations through `onCacheState()` and forwards the returned value when present.
//
// Emission rules (UI M21 plan §3.5):
//   * known -> unknown and unknown -> known transitions,
//   * material change of the absolute end (>= kBufferEmissionThresholdMs),
//   * after a seek/stop marked the tracker dirty: the next cache-state re-read must re-notify
//     even when the end is unchanged, because the UI reset the fill on the seek.
//
// The caller is responsible for the media position/duration, either via `setMedia()` or by
// passing them to `onCacheState()`.
class BufferRangeTracker {
public:
    void setMedia(qint64 positionMs, qint64 durationMs) {
        m_positionMs = positionMs;
        m_durationMs = durationMs;
        if (positionMs >= 0) {
            m_stopped = false;
        }
    }

    // A seek invalidates the reported end; the next cache-state read must re-emit.
    void onSeek(qint64 targetMs) {
        m_positionMs = std::max<qint64>(0, targetMs);
        m_dirty = true;
        m_stopped = false;
    }

    // Stop/idle unloads the media. Returns the explicit unknown value so the backend can emit -1
    // even when the previous value was already undisclosed.
    std::optional<qint64> onStop() {
        m_positionMs = -1;
        m_durationMs = -1;
        m_dirty = false;
        m_stopped = true;
        m_lastEmittedEndMs = -1;
        m_hasEmitted = true;
        return qint64{-1};
    }

    // Feeds one cache-state observation and returns the value to emit, or std::nullopt.
    std::optional<qint64> onCacheState(
        const QVector<BufferedRange>& ranges,
        bool eofCached,
        qint64 positionMs,
        qint64 durationMs
    ) {
        m_positionMs = positionMs;
        m_durationMs = durationMs;

        qint64 endMs = -1;
        if (!m_stopped && positionMs >= 0) {
            if (eofCached && durationMs > 0) {
                endMs = durationMs;
            } else {
                endMs = bufferedEndForPositionMs(positionMs, durationMs, ranges);
            }
        }

        bool shouldEmit = m_dirty || !m_hasEmitted;
        if (!shouldEmit) {
            const bool wasKnown = m_lastEmittedEndMs >= 0;
            const bool isKnown = endMs >= 0;
            if (wasKnown != isKnown) {
                shouldEmit = true;
            } else if (wasKnown && std::llabs(endMs - m_lastEmittedEndMs) >= kBufferEmissionThresholdMs) {
                shouldEmit = true;
            }
        }

        m_dirty = false;
        if (!shouldEmit) {
            return std::nullopt;
        }
        m_hasEmitted = true;
        m_lastEmittedEndMs = endMs;
        return endMs;
    }

    bool isDirty() const { return m_dirty; }
    bool isStopped() const { return m_stopped; }
    bool hasEmitted() const { return m_hasEmitted; }
    qint64 lastEmittedEndMs() const { return m_lastEmittedEndMs; }
    qint64 positionMs() const { return m_positionMs; }
    qint64 durationMs() const { return m_durationMs; }

private:
    qint64 m_positionMs{-1};
    qint64 m_durationMs{-1};
    qint64 m_lastEmittedEndMs{-1};
    bool m_hasEmitted{false};
    bool m_dirty{false};
    bool m_stopped{false};
};

} // namespace peerpolis::audio
