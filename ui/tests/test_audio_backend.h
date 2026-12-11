#pragma once

// Deterministic, header-only audio backend double shared by the C++ controller tests and the
// offscreen QML playback tests (UI Milestone 18, plan §8 T4-T11).
//
// Registration note (integrator): list this header in the test target sources, e.g.
//   qt_add_executable(test_audio_controller test_audio_controller.cpp test_audio_backend.h)
// so AUTOMOC generates the meta-object for the Q_OBJECT class below. Behavior, triggers, and
// counters are identical to the previous test-local mock so existing tests stay green.

#include "audio_backend.h"

#include <QList>
#include <QString>
#include <QStringList>
#include <QUrl>

#include <array>

class MockAudioBackend : public AudioBackend {
    Q_OBJECT

public:
    explicit MockAudioBackend(bool gapless = true, bool crossfade = true, bool eq = true,
                              bool silenceSkip = true, QObject* parent = nullptr)
        : AudioBackend(parent)
        , m_gapless(gapless)
        , m_crossfade(crossfade)
        , m_eq(eq)
        , m_silence(silenceSkip) {}

    QString backendName() const override { return QStringLiteral("mock"); }
    bool supportsGapless() const override { return m_gapless; }
    bool supportsCrossfade() const override { return m_crossfade; }
    bool supportsEqualizer() const override { return m_eq; }
    bool supportsSilenceSkip() const override { return m_silence; }

    void setSource(const QUrl& url) override {
        lastSource = url;
        ++setSourceCalls;
        events.append(QStringLiteral("source"));
    }
    void play() override {
        ++playCalls;
        events.append(QStringLiteral("play"));
        emit playbackStateChanged(QStringLiteral("playing"));
    }
    void pause() override {
        ++pauseCalls;
        emit playbackStateChanged(QStringLiteral("paused"));
    }
    void stop() override {
        ++stopCalls;
        emit playbackStateChanged(QStringLiteral("stopped"));
    }
    void seekToMs(qint64 positionMs) override {
        ++seekCalls;
        lastSeekMs = positionMs;
        events.append(QStringLiteral("seek:%1").arg(positionMs));
    }
    void setVolume(qreal volume) override {
        lastVolume = volume;
    }
    void setMuted(bool muted) override {
        lastMuted = muted;
    }
    void emitBufferingForTest(bool buffering) { emit bufferingChanged(buffering); }
    void emitBufferProgressForTest(qreal fraction) { emit bufferProgressChanged(fraction); }
    // UI Milestone 21: deterministic truthful buffered-range telemetry.
    void emitBufferEndForTest(qint64 bufferedEndMs) { emit bufferEndChanged(bufferedEndMs); }
    // UI Milestone 29: deterministic backend playback failure.
    void emitErrorForTest(const QString& message) { emit errorOccurred(message); }
    void setAudioDevice(const QAudioDevice& /*device*/, const QString& encodedDeviceId) override {
        lastDeviceId = encodedDeviceId;
    }
    void setNextSource(const QUrl& url) override {
        nextSource = url;
        ++setNextSourceCalls;
    }
    void clearNextSource() override {
        nextSource.clear();
        ++clearNextSourceCalls;
    }
    void setCrossfadeSeconds(double seconds) override {
        lastCrossfadeSec = seconds;
    }
    void setCrossfadeGain(double gain) override {
        lastCrossfadeGain = gain;
        crossfadeGains.append(gain);
    }
    void setReplayGain(double gainDb, double peak, bool preventClipping) override {
        lastReplayGainDb = gainDb;
        lastReplayGainPeak = peak;
        lastPreventClipping = preventClipping;
    }
    void setEqualizer(bool enabled, const std::array<double, 10>& bandsDb, double preampDb) override {
        lastEqEnabled = enabled;
        lastEqBands = bandsDb;
        lastEqPreampDb = preampDb;
    }
    void setPlaybackSpeed(double speed) override {
        lastPlaybackSpeed = speed;
        speedCalls.append(speed);
    }
    void setSilenceSkip(bool enabled) override {
        lastSilenceSkip = enabled;
        silenceSkipCalls.append(enabled);
    }

    void triggerGaplessTransition(const QUrl& url) {
        emit gaplessTransitioned(url);
    }

    void triggerEndOfMedia() {
        emit endOfMedia();
    }

    bool m_gapless{true};
    bool m_crossfade{true};
    bool m_eq{true};
    bool m_silence{true};

    QUrl lastSource;
    QUrl nextSource;
    int setSourceCalls{0};
    // UI Milestone 56: ordered backend call log so resume ordering is assertable.
    QStringList events;
    int playCalls{0};
    int pauseCalls{0};
    int stopCalls{0};
    int seekCalls{0};
    int setNextSourceCalls{0};
    int clearNextSourceCalls{0};
    qint64 lastSeekMs{-1};
    qreal lastVolume{0.8};
    bool lastMuted{false};
    QString lastDeviceId;
    double lastCrossfadeSec{0.0};
    double lastCrossfadeGain{1.0};
    QList<double> crossfadeGains;
    double lastReplayGainDb{0.0};
    double lastReplayGainPeak{1.0};
    bool lastPreventClipping{true};
    bool lastEqEnabled{false};
    std::array<double, 10> lastEqBands{};
    double lastEqPreampDb{0.0};
    double lastPlaybackSpeed{1.0};
    bool lastSilenceSkip{false};
    QList<double> speedCalls;
    QList<bool> silenceSkipCalls;
};
