#pragma once

#include "audio_backend.h"

#include <QAudioOutput>
#include <QMediaPlayer>

class QtMultimediaBackend : public AudioBackend {
    Q_OBJECT

public:
    explicit QtMultimediaBackend(QObject* parent = nullptr);
    ~QtMultimediaBackend() override;

    QString backendName() const override { return QStringLiteral("qt"); }
    bool supportsGapless() const override { return false; }
    bool supportsCrossfade() const override { return true; }
    bool supportsEqualizer() const override { return false; }
    // Qt Multimedia has no audio-filter graph, so silence removal cannot be
    // implemented without a DSP chain; the UI disables the toggle on this backend.
    bool supportsSilenceSkip() const override { return false; }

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

    double effectiveLinearVolume() const;

private:
    void applyEffectiveVolume();

    QMediaPlayer m_player;
    QAudioOutput m_audioOutput;

    qreal m_userVolume{0.8};
    double m_rgLinearScale{1.0};
    double m_crossfadeGain{1.0};
    double m_crossfadeSec{0.0};
    double m_playbackSpeed{1.0};
    bool m_silenceSkip{false};
};
