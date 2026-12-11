#include "qt_multimedia_backend.h"

#include <QLoggingCategory>

#include <algorithm>

namespace {

Q_LOGGING_CATEGORY(lcPeerPolisAudioQt, "peerpolis.audio")

QString qtPlaybackStateToString(QMediaPlayer::PlaybackState st) {
    switch (st) {
    case QMediaPlayer::PlayingState:
        return QStringLiteral("playing");
    case QMediaPlayer::PausedState:
        return QStringLiteral("paused");
    case QMediaPlayer::StoppedState:
    default:
        return QStringLiteral("stopped");
    }
}

} // namespace

QtMultimediaBackend::QtMultimediaBackend(QObject* parent)
    : AudioBackend(parent) {
    m_audioOutput.setVolume(static_cast<float>(m_userVolume));
    m_audioOutput.setMuted(false);
    m_player.setAudioOutput(&m_audioOutput);

    connect(&m_player, &QMediaPlayer::playbackStateChanged, this, [this](QMediaPlayer::PlaybackState st) {
        const QString s = qtPlaybackStateToString(st);
        qCDebug(lcPeerPolisAudioQt) << "qtmultimedia playback state ->" << s;
        emit playbackStateChanged(s);
    });

    // UI Milestone 21: Qt Multimedia exposes NO media-time buffered-range API. Its
    // `bufferProgressChanged` is a byte/progress fill and must never be mapped to timeline
    // media time (VBR could overstate playable data), so this backend deliberately never emits
    // AudioBackend::bufferEndChanged and the controller keeps the truthful "unknown" state
    // (spinner/text only). The existing buffer-progress forwarding is unchanged.
    connect(&m_player, &QMediaPlayer::bufferProgressChanged, this, [this](float progress) {
        emit bufferProgressChanged(progress);
    });

    connect(&m_player, &QMediaPlayer::mediaStatusChanged, this, [this](QMediaPlayer::MediaStatus st) {
        const bool isBuf = (st == QMediaPlayer::LoadingMedia ||
                            st == QMediaPlayer::BufferingMedia ||
                            st == QMediaPlayer::StalledMedia);
        emit bufferingChanged(isBuf);
        if (st == QMediaPlayer::EndOfMedia) {
            emit endOfMedia();
        }
    });

    connect(&m_player, &QMediaPlayer::positionChanged, this, [this](qint64 pos) {
        emit positionChanged(pos);
    });

    connect(&m_player, &QMediaPlayer::durationChanged, this, [this](qint64 dur) {
        emit durationChanged(dur);
    });

    connect(&m_player, &QMediaPlayer::errorOccurred, this, [this](QMediaPlayer::Error, const QString& errStr) {
        emit bufferingChanged(false);
        if (!errStr.isEmpty()) {
            qCWarning(lcPeerPolisAudioQt) << "qtmultimedia error:" << errStr;
            emit errorOccurred(errStr);
        }
    });
}

QtMultimediaBackend::~QtMultimediaBackend() {
    m_player.stop();
}

void QtMultimediaBackend::setSource(const QUrl& url) {
    m_player.setSource(url);
}

void QtMultimediaBackend::play() {
    m_player.play();
}

void QtMultimediaBackend::pause() {
    m_player.pause();
}

void QtMultimediaBackend::stop() {
    m_player.stop();
}

void QtMultimediaBackend::seekToMs(qint64 positionMs) {
    m_player.setPosition(std::max<qint64>(0, positionMs));
}

void QtMultimediaBackend::setVolume(qreal volume) {
    m_userVolume = std::clamp(volume, 0.0, 1.0);
    applyEffectiveVolume();
}

void QtMultimediaBackend::setMuted(bool muted) {
    m_audioOutput.setMuted(muted);
}

void QtMultimediaBackend::setAudioDevice(const QAudioDevice& device, const QString& /*encodedDeviceId*/) {
    if (!device.isNull()) {
        m_audioOutput.setDevice(device);
    }
}

void QtMultimediaBackend::setNextSource(const QUrl& /*url*/) {
    // QtMultimedia fallback does not support true sample-accurate gapless playlist appending.
}

void QtMultimediaBackend::clearNextSource() {
    // No-op on QtMultimedia fallback.
}

void QtMultimediaBackend::setCrossfadeSeconds(double seconds) {
    m_crossfadeSec = peerpolis::audio::clampCrossfadeSec(seconds);
}

void QtMultimediaBackend::setCrossfadeGain(double gain) {
    m_crossfadeGain = std::clamp(peerpolis::audio::sanitizeFinite(gain, 1.0), 0.0, 1.0);
    applyEffectiveVolume();
}

void QtMultimediaBackend::setReplayGain(double gainDb, double peak, bool preventClipping) {
    m_rgLinearScale = peerpolis::audio::computePeakSafeLinearScale(gainDb, peak, preventClipping);
    applyEffectiveVolume();
}

void QtMultimediaBackend::setEqualizer(bool /*enabled*/, const std::array<double, 10>& /*bandsDb*/, double /*preampDb*/) {
    // QtMultimedia fallback accurately reports supportsEqualizer() == false.
}

void QtMultimediaBackend::setPlaybackSpeed(double speed) {
    m_playbackSpeed = peerpolis::audio::clampPlaybackSpeed(speed);
    m_player.setPlaybackRate(m_playbackSpeed);
}

void QtMultimediaBackend::setSilenceSkip(bool enabled) {
    // No filter graph on this backend; supportsSilenceSkip() reports the limitation.
    m_silenceSkip = enabled;
}

double QtMultimediaBackend::effectiveLinearVolume() const {
    return std::clamp(static_cast<double>(m_userVolume) * m_rgLinearScale * m_crossfadeGain, 0.0, 1.0);
}

void QtMultimediaBackend::applyEffectiveVolume() {
    m_audioOutput.setVolume(static_cast<float>(effectiveLinearVolume()));
}
