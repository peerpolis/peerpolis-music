#pragma once

#include <QAudioDevice>
#include <QLocale>
#include <QObject>
#include <QString>
#include <QStringList>
#include <QUrl>

#include <algorithm>
#include <array>
#include <cmath>

namespace peerpolis::audio {

inline constexpr std::array<int, 10> kIsoEqFrequencies = {
    31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000
};

inline constexpr double kMinEqBandDb = -12.0;
inline constexpr double kMaxEqBandDb = 12.0;
inline constexpr double kMinPreampDb = -6.0;
inline constexpr double kMaxPreampDb = 6.0;
inline constexpr double kMinCrossfadeSec = 0.0;
inline constexpr double kMaxCrossfadeSec = 12.0;
// UI Milestone 64: playback speed and optional silence skipping.
inline constexpr double kMinPlaybackSpeed = 0.5;
inline constexpr double kMaxPlaybackSpeed = 2.0;

inline double sanitizeFinite(double value, double fallback = 0.0) {
    return std::isfinite(value) ? value : fallback;
}

inline double clampEqBandDb(double db) {
    return std::clamp(sanitizeFinite(db, 0.0), kMinEqBandDb, kMaxEqBandDb);
}

inline double clampPreampDb(double db) {
    return std::clamp(sanitizeFinite(db, 0.0), kMinPreampDb, kMaxPreampDb);
}

inline double clampCrossfadeSec(double sec) {
    return std::clamp(sanitizeFinite(sec, 0.0), kMinCrossfadeSec, kMaxCrossfadeSec);
}

inline double clampPlaybackSpeed(double speed) {
    return std::clamp(sanitizeFinite(speed, 1.0), kMinPlaybackSpeed, kMaxPlaybackSpeed);
}

// Computes effective ReplayGain dB after applying peak anti-clipping.
// When preventClipping is enabled, ensures linearScale * peak <= 1.0 (defaulting
// conservatively to peak = 1.0 when peak is unknown/<= 0).
inline double computePeakSafeReplayGainDb(double gainDb, double peak, bool preventClipping) {
    const double safeGainDb = sanitizeFinite(gainDb, 0.0);
    if (!preventClipping) {
        return safeGainDb;
    }
    const double safePeak = (std::isfinite(peak) && peak > 0.0) ? peak : 1.0;
    const double rawLinear = std::pow(10.0, safeGainDb / 20.0);
    if (rawLinear * safePeak > 1.0) {
        return 20.0 * std::log10(1.0 / safePeak);
    }
    return safeGainDb;
}

inline double computePeakSafeLinearScale(double gainDb, double peak, bool preventClipping) {
    const double effDb = computePeakSafeReplayGainDb(gainDb, peak, preventClipping);
    const double linear = std::pow(10.0, effDb / 20.0);
    return std::isfinite(linear) && linear >= 0.0 ? linear : 1.0;
}

// Formats a floating-point number strictly in the C locale (dot decimal separator),
// immune to LC_NUMERIC or QLocale::default() (e.g. pt_BR.UTF-8 comma decimals).
inline QString formatCLocaleDouble(double value, int decimals = 2) {
    double safe = sanitizeFinite(value, 0.0);
    if (std::abs(safe) < 1e-9) {
        safe = 0.0; // Avoid "-0.00"
    }
    return QLocale::c().toString(safe, 'f', decimals);
}

// Builds a deterministic, C-locale-safe FFmpeg lavfi audio filter graph for libmpv:
//   - Optional ReplayGain + EQ preamp volume stage (`volume=<db>dB`)
//   - 10-band ISO equalizer (`equalizer=f=<freq>:t=o:w=1:g=<db>` across 31..16000 Hz)
//   - Anti-clipping safety limiter (`alimiter=limit=0.99:attack=5:release=50:level=disabled`)
// Returns an empty QString for bit-perfect passthrough when no DSP stage is needed.
inline QString buildLavfiAudioFilterGraph(
    bool eqEnabled,
    const std::array<double, 10>& bandsDb,
    double eqPreampDb,
    double replayGainDb,
    double replayGainPeak,
    bool preventClipping,
    bool silenceSkip = false
) {
    const double effRgDb = computePeakSafeReplayGainDb(replayGainDb, replayGainPeak, preventClipping);
    const double clampedEqPreamp = eqEnabled ? clampPreampDb(eqPreampDb) : 0.0;
    const double totalGainDb = effRgDb + clampedEqPreamp;
    const bool hasVolumeStage = std::abs(totalGainDb) >= 0.01;

    if (!eqEnabled && !hasVolumeStage && !silenceSkip) {
        return {};
    }

    QStringList stages;
    stages.reserve(12);

    if (hasVolumeStage) {
        stages.append(QStringLiteral("volume=%1dB").arg(formatCLocaleDouble(totalGainDb, 2)));
    }

    if (eqEnabled) {
        for (std::size_t i = 0; i < kIsoEqFrequencies.size(); ++i) {
            const double g = clampEqBandDb(bandsDb[i]);
            stages.append(
                QStringLiteral("equalizer=f=%1:t=o:w=1:g=%2")
                    .arg(kIsoEqFrequencies[i])
                    .arg(formatCLocaleDouble(g, 2))
            );
        }
    }

    if (silenceSkip) {
        // Remove leading and interior silence only; the -45 dB threshold keeps quiet
        // musical passages intact while trimming real dead air.
        stages.append(QStringLiteral(
            "silenceremove=start_periods=1:start_duration=0.35:start_threshold=-45dB:"
            "stop_periods=-1:stop_duration=0.35:stop_threshold=-45dB"));
    }

    if (preventClipping && (eqEnabled || totalGainDb > 0.0)) {
        stages.append(QStringLiteral("alimiter=limit=0.99:attack=5:release=50:level=disabled"));
    }

    return QStringLiteral("lavfi=[%1]").arg(stages.join(QLatin1Char(',')));
}

} // namespace peerpolis::audio

// Pluggable thin C++20 audio playback backend abstraction (Qt Multimedia fallback or libmpv).
class AudioBackend : public QObject {
    Q_OBJECT

public:
    explicit AudioBackend(QObject* parent = nullptr) : QObject(parent) {}
    ~AudioBackend() override = default;

    virtual QString backendName() const = 0;
    virtual bool supportsGapless() const = 0;
    virtual bool supportsCrossfade() const = 0;
    virtual bool supportsEqualizer() const = 0;
    virtual bool supportsSilenceSkip() const = 0;

    virtual void setSource(const QUrl& url) = 0;
    virtual void play() = 0;
    virtual void pause() = 0;
    virtual void stop() = 0;
    virtual void seekToMs(qint64 positionMs) = 0;

    virtual void setVolume(qreal volume) = 0;
    virtual void setMuted(bool muted) = 0;
    virtual void setAudioDevice(const QAudioDevice& device, const QString& encodedDeviceId) = 0;

    virtual void setNextSource(const QUrl& url) = 0;
    virtual void clearNextSource() = 0;
    virtual void setCrossfadeSeconds(double seconds) = 0;
    virtual void setCrossfadeGain(double gain) = 0;

    virtual void setReplayGain(double gainDb, double peak, bool preventClipping) = 0;
    virtual void setEqualizer(bool enabled, const std::array<double, 10>& bandsDb, double preampDb) = 0;
    virtual void setPlaybackSpeed(double speed) = 0;
    virtual void setSilenceSkip(bool enabled) = 0;

signals:
    void playbackStateChanged(const QString& state);
    void bufferingChanged(bool buffering);
    void bufferProgressChanged(qreal fraction);
    // UI Milestone 21: truthful buffered-range telemetry.
    // `bufferedEndMs` is the absolute media-time end (ms) of the contiguous data the backend can
    // consume without a network wait, or -1 when unknown/unavailable (Qt Multimedia always
    // reports -1; a byte/percent estimate is never converted for this signal). Backends emit it
    // only on material changes (>= 500 ms), on known<->unknown transitions, and after a
    // seek/stop invalidated the previously reported value. This is NOT cache fill health and
    // must never be derived from byte counters or transfer progress.
    void bufferEndChanged(qint64 bufferedEndMs);
    void positionChanged(qint64 positionMs);
    void durationChanged(qint64 durationMs);
    void endOfMedia();
    void gaplessTransitioned(const QUrl& newUrl);
    void audioParamsChanged(int bitrateKbps, int sampleRateHz, int bitDepth, int channels);
    void errorOccurred(const QString& errorString);
};
