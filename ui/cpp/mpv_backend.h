#pragma once

#ifdef PEERPOLIS_HAS_MPV

#include "audio_backend.h"
#include "buffer_math.h"

#include <mpv/client.h>

#include <QVector>

#include <atomic>

// UI Milestone 21: converts a libmpv `demuxer-cache-state` node into absolute media-time ranges
// (ms) and reports the `eof-cached` flag as 0/1. Declared here (inside the libmpv build guard)
// so the C++ tests can cover the conversion without a live mpv instance.
QVector<peerpolis::audio::BufferedRange> bufferRangesFromCacheNode(const mpv_node& node, qint64* eofCached);

class MpvBackend : public AudioBackend {
    Q_OBJECT

public:
    explicit MpvBackend(QObject* parent = nullptr);
    ~MpvBackend() override;

    bool isInitialized() const { return m_mpv != nullptr; }

    QString backendName() const override { return QStringLiteral("mpv"); }
    bool supportsGapless() const override { return true; }
    bool supportsCrossfade() const override { return true; }
    bool supportsEqualizer() const override { return true; }
    bool supportsSilenceSkip() const override { return true; }

    void setSource(const QUrl& url) override;
    void play() override;
    void pause() override;
    void stop() override;
    void seekToMs(qint64 positionMs) override;

    void setVolume(qreal volume) override;
    void setMuted(bool muted) override;
    void setAudioDevice(const QAudioDevice& device, const QString& encodedDeviceId) override;

    void setNextSource(const QUrl& url) override;
    void clearNextSource() override;
    void setCrossfadeSeconds(double seconds) override;
    void setCrossfadeGain(double gain) override;

    void setReplayGain(double gainDb, double peak, bool preventClipping) override;
    void setEqualizer(bool enabled, const std::array<double, 10>& bandsDb, double preampDb) override;
    void setPlaybackSpeed(double speed) override;
    void setSilenceSkip(bool enabled) override;

private:
    static void onMpvWakeup(void* ctx);

    void drainEvents();
    void handlePropertyChange(const mpv_event_property* prop);
    void refreshBufferState();
    void emitBufferEndForCacheState(const QVector<peerpolis::audio::BufferedRange>& ranges, bool eofCached);
    void updatePlaybackState();
    void applyEffectiveVolume();
    void applyFilterGraph();
    QString resolveMpvAudioDevice(const QAudioDevice& device, const QString& encodedDeviceId) const;

    mpv_handle* m_mpv{nullptr};
    std::atomic<bool> m_shuttingDown{false};

    QUrl m_currentUrl;
    QUrl m_nextUrl;
    QString m_lastState{QStringLiteral("stopped")};
    bool m_paused{true};
    bool m_idleActive{true};
    bool m_buffering{false};
    qint64 m_lastPositionMs{-1};
    qint64 m_lastDurationMs{-1};
    int m_audioBitrateKbps{0};
    int m_audioSampleRateHz{0};
    int m_audioBitDepth{0};
    int m_audioChannels{0};
    // UI Milestone 21: emission/throttle bookkeeping for the truthful buffered-range signal.
    peerpolis::audio::BufferRangeTracker m_bufferTracker;

    qreal m_userVolume{0.8};
    double m_crossfadeSec{0.0};
    double m_crossfadeGain{1.0};

    bool m_eqEnabled{false};
    std::array<double, 10> m_eqBands{};
    double m_eqPreampDb{0.0};

    double m_replayGainDb{0.0};
    double m_replayGainPeak{1.0};
    bool m_preventClipping{true};
    double m_playbackSpeed{1.0};
    bool m_silenceSkip{false};
};

#endif // PEERPOLIS_HAS_MPV
