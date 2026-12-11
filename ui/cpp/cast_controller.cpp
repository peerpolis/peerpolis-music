#include "cast_controller.h"

#include "audio_controller.h"
#include "core_bridge.h"

#include <QTimer>

#include <algorithm>

namespace {

class AudioCastPlayer : public CastLocalPlayer {
public:
    explicit AudioCastPlayer(AudioController* audio, QObject* parent = nullptr)
        : CastLocalPlayer(parent)
        , m_audio(audio) {}

    bool playing() const override { return m_audio != nullptr && m_audio->playing(); }
    bool buffering() const override {
        return m_audio != nullptr && (m_audio->buffering() || m_audio->isBuffering());
    }
    bool resolving() const override { return m_audio != nullptr && m_audio->resolving(); }
    bool hasCurrentTrack() const override { return m_audio != nullptr && m_audio->hasCurrentTrack(); }
    qint64 positionMs() const override { return m_audio != nullptr ? m_audio->positionMs() : 0; }
    qint64 durationMs() const override { return m_audio != nullptr ? m_audio->durationMs() : 0; }
    QVariantMap currentTrack() const override {
        return m_audio != nullptr ? m_audio->currentTrack() : QVariantMap();
    }
    void pauseLocal() override {
        if (m_audio != nullptr) {
            m_audio->pause();
        }
    }
    void playLocal() override {
        if (m_audio != nullptr) {
            m_audio->play();
        }
    }
    void seekLocal(qint64 positionMs) override {
        if (m_audio != nullptr) {
            m_audio->seekToMs(positionMs);
        }
    }
    void toggleLocal() override {
        if (m_audio != nullptr) {
            m_audio->togglePlayPause();
        }
    }
    void nextLocal() override {
        if (m_audio != nullptr) {
            m_audio->next();
        }
    }
    void previousLocal() override {
        if (m_audio != nullptr) {
            m_audio->previous();
        }
    }
    void setCastActive(bool active) override {
        if (m_audio != nullptr) {
            m_audio->setCastActive(active);
        }
    }

private:
    AudioController* m_audio = nullptr;
};

QVariantMap mapValue(const QVariant& value) {
    return value.canConvert<QVariantMap>() ? value.toMap() : QVariantMap();
}

QString mapString(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toString();
}

qint64 mapLong(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toLongLong();
}

bool mapBool(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toBool();
}

} // namespace

CastController::CastController(CoreBridge* bridge, AudioController* audio, QObject* parent)
    : QObject(parent)
    , m_bridge(bridge) {
    m_player = new AudioCastPlayer(audio, this);
    m_backend = new DlnaCastBackend(bridge, this);
    wireBackend();
    if (m_bridge != nullptr) {
        connect(m_bridge, &CoreBridge::daemonStatusChanged, this, [this]() { refresh(); });
    }
}

CastController::~CastController() = default;

void CastController::setBackendForTest(CastBackend* backend) {
    if (backend == nullptr || backend == m_backend) {
        return;
    }
    if (m_backend != nullptr) {
        m_backend->deleteLater();
    }
    // Test doubles are owned by the test; only the production backend is a
    // QObject child of this controller. Reparenting a stack object would make
    // QObject delete it again.
    m_backend = backend;
    wireBackend();
    emit stateChanged();
}

void CastController::setPlayerForTest(CastLocalPlayer* player) {
    if (player == nullptr || player == m_player) {
        return;
    }
    if (m_player != nullptr) {
        m_player->deleteLater();
    }
    m_player = player;
    emit stateChanged();
}

void CastController::wireBackend() {
    if (m_backend == nullptr) {
        return;
    }
    connect(m_backend, &CastBackend::statusChanged, this, &CastController::onStatusChanged);
    connect(m_backend, &CastBackend::devicesChanged, this, &CastController::onDevicesChanged);
    connect(m_backend, &CastBackend::discoveryFailed, this, &CastController::onDiscoveryFailed);
    connect(m_backend, &CastBackend::prepared, this, &CastController::onPrepared);
    connect(m_backend, &CastBackend::prepareFailed, this, &CastController::onPrepareFailed);
    connect(m_backend, &CastBackend::started, this, &CastController::onStarted);
    connect(m_backend, &CastBackend::startFailed, this, &CastController::onStartFailed);
    connect(m_backend, &CastBackend::stopFinished, this, &CastController::onStopFinished);
    connect(m_backend, &CastBackend::castStateChanged, this, &CastController::onCastState);
    connect(m_backend, &CastBackend::transportChanged, this,
            [this](const QString& transport, qint64 positionMs) {
                m_transport = transport;
                m_positionMs = positionMs;
                emit positionChanged();
                emit stateChanged();
            });
}

bool CastController::available() const {
    return m_backend != nullptr && m_backend->available();
}

QString CastController::state() const {
    switch (m_phase) {
    case Phase::Discovering:
        return QStringLiteral("discovering");
    case Phase::Preparing:
        return QStringLiteral("preparing");
    case Phase::Pausing:
        return QStringLiteral("pausing");
    case Phase::Starting:
        return QStringLiteral("starting");
    case Phase::Casting:
        return QStringLiteral("casting");
    case Phase::Idle:
        break;
    }
    return QStringLiteral("idle");
}

QString CastController::pickerState() const {
    if (!available()) {
        return QStringLiteral("unsupported");
    }
    if (m_phase == Phase::Discovering) {
        return QStringLiteral("discovering");
    }
    if (m_casting) {
        return QStringLiteral("casting");
    }
    if (!m_errorCode.isEmpty() && m_devices.isEmpty()) {
        return QStringLiteral("error");
    }
    if (m_devices.isEmpty()) {
        return QStringLiteral("empty");
    }
    return QStringLiteral("list");
}

void CastController::refresh() {
    if (m_backend == nullptr) {
        return;
    }
    m_errorCode.clear();
    setPhase(Phase::Discovering);
    m_backend->refreshStatus();
    m_backend->discover();
}

void CastController::startCast(const QString& deviceUdn) {
    if (m_backend == nullptr || deviceUdn.trimmed().isEmpty()) {
        return;
    }
    if (m_casting || m_startInFlight) {
        return;
    }
    if (!available()) {
        setNotice(m_capabilityMessage.isEmpty() ? m_backend->unavailableReason() : m_capabilityMessage,
                  false);
        return;
    }
    if (m_player == nullptr || !m_player->hasCurrentTrack()) {
        setNotice(QStringLiteral("Nothing is playing."), false);
        return;
    }
    if (m_player->resolving() || m_player->buffering()) {
        setNotice(QStringLiteral("Wait until the track starts playing, then cast."), false);
        return;
    }
    m_errorCode.clear();
    m_selectedUdn = deviceUdn;
    m_startInFlight = true;
    m_prepareId.clear();
    setPhase(Phase::Preparing);
    QVariantMap track = m_player->currentTrack();
    track.insert(QStringLiteral("device_udn"), deviceUdn);
    m_backend->prepare(track);
}

void CastController::onPrepared(const QString& prepareId, const QString&, qint64 durationMs) {
    if (!m_startInFlight) {
        return;
    }
    m_prepareId = prepareId;
    m_durationMs = durationMs;
    m_wasPlayingBeforeCast = m_player != nullptr && m_player->playing();
    m_capturedMs = m_player != nullptr ? std::max<qint64>(0, m_player->positionMs()) : 0;
    if (m_player != nullptr && m_player->durationMs() > 0) {
        m_capturedMs = std::min(m_capturedMs,
                                std::max<qint64>(0, m_player->durationMs() - 1000));
    }
    m_pausedForCast = true;
    setPhase(Phase::Pausing);
    if (m_player != nullptr) {
        m_player->pauseLocal();
    }
    QTimer::singleShot(250, this, &CastController::confirmPausedAndStart);
}

void CastController::confirmPausedAndStart() {
    if (m_phase != Phase::Pausing || !m_startInFlight) {
        return;
    }
    if (m_player != nullptr && m_player->playing()) {
        m_startInFlight = false;
        m_pausedForCast = false;
        if (m_wasPlayingBeforeCast && m_player != nullptr) {
            m_player->playLocal();
        }
        setPhase(Phase::Idle);
        setNotice(QStringLiteral("Couldn't pause playback on this device."), true);
        return;
    }
    setPhase(Phase::Starting);
    m_backend->start(m_prepareId, m_selectedUdn, m_capturedMs, true);
}

void CastController::onPrepareFailed(const QString& code, const QString& message) {
    m_startInFlight = false;
    m_prepareId.clear();
    m_errorCode = code;
    setPhase(Phase::Idle);
    setNotice(message, false);
}

void CastController::onStarted(const QString& deviceName, qint64 positionMs) {
    m_startInFlight = false;
    m_casting = true;
    m_deviceName = deviceName;
    m_positionMs = positionMs;
    m_transport = QStringLiteral("PLAYING");
    setPhase(Phase::Casting);
    if (m_player != nullptr) {
        m_player->setCastActive(true);
    }
    setNotice(QStringLiteral("Playing on %1").arg(deviceName), true);
}

void CastController::onStartFailed(const QString& code, const QString& message, qint64 fallbackPositionMs) {
    m_startInFlight = false;
    m_prepareId.clear();
    m_errorCode = code;
    const qint64 resumeAt = fallbackPositionMs > 0 ? fallbackPositionMs : m_capturedMs;
    if (m_player != nullptr && m_pausedForCast) {
        m_player->setCastActive(false);
        m_player->seekLocal(resumeAt);
        if (m_wasPlayingBeforeCast) {
            m_player->playLocal();
        }
    }
    m_pausedForCast = false;
    m_casting = false;
    setPhase(Phase::Idle);
    const QString device = m_deviceName.isEmpty() ? QStringLiteral("this device") : m_deviceName;
    setNotice(QStringLiteral("Couldn't cast to %1 — still playing here.").arg(device), true);
    Q_UNUSED(message)
}

void CastController::onDevicesChanged(const QVariantList& devices) {
    m_devices = devices;
    emit devicesChanged();
    if (m_phase == Phase::Discovering) {
        setPhase(m_casting ? Phase::Casting : Phase::Idle);
    } else {
        emit stateChanged();
    }
}

void CastController::onDiscoveryFailed(const QString& code, const QString& message) {
    m_errorCode = code;
    if (m_phase == Phase::Discovering) {
        setPhase(Phase::Idle);
    }
    setNotice(message, false);
}

void CastController::onStatusChanged(const QVariantMap& status) {
    applyStatus(status);
}

void CastController::applyStatus(const QVariantMap& status) {
    const QVariantMap capability = status.value(QStringLiteral("capability")).toMap();
    const bool supported = mapBool(capability, "supported");
    m_capabilityReason = mapString(capability, "reason");
    m_capabilityMessage = mapString(capability, "message");
    if (!supported) {
        m_devices.clear();
        emit devicesChanged();
    }
    const QVariantMap session = status.value(QStringLiteral("session")).toMap();
    const QString sessionState = mapString(session, "state");
    if ((sessionState == QLatin1String("active") || sessionState == QLatin1String("paused"))
        && !m_casting) {
        // Adopt a live renderer session (e.g. the sheet was reopened).
        m_casting = true;
        m_phase = Phase::Casting;
        m_deviceName = mapString(session, "device_name");
        m_positionMs = mapLong(session, "position_ms");
        m_durationMs = mapLong(session, "duration_ms");
        m_transport = mapString(session, "transport");
        if (m_player != nullptr) {
            m_player->setCastActive(true);
        }
    } else if (sessionState == QLatin1String("idle") && m_casting) {
        m_casting = false;
        m_deviceName.clear();
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
    }
    emit stateChanged();
}

void CastController::setNotice(const QString& notice, bool toast) {
    if (m_notice == notice) {
        return;
    }
    m_notice = notice;
    emit noticeChanged();
    if (toast) {
        emit toastRequested(notice);
    }
}

void CastController::setPhase(Phase phase) {
    if (m_phase == phase) {
        return;
    }
    m_phase = phase;
    emit stateChanged();
}

void CastController::resetSession() {
    m_casting = false;
    m_startInFlight = false;
    m_pausedForCast = false;
    m_prepareId.clear();
    m_deviceName.clear();
    m_selectedUdn.clear();
    m_transport.clear();
    m_positionMs = 0;
    m_durationMs = 0;
}

void CastController::stopCast() {
    if (!m_casting || m_backend == nullptr) {
        return;
    }
    m_pendingAfterStop.clear();
    m_backend->stop(QStringLiteral("user"));
}

void CastController::onStopFinished(qint64 lastPositionMs) {
    if (m_player != nullptr) {
        m_player->setCastActive(false);
        if (m_casting && m_pendingAfterStop.isEmpty()) {
            m_player->seekLocal(lastPositionMs);
        }
    }
    const bool wasCasting = m_casting;
    const QString device = m_deviceName;
    resetSession();
    setPhase(Phase::Idle);
    if (wasCasting) {
        if (m_pendingAfterStop == QLatin1String("next")) {
            setNotice(QStringLiteral("Cast ended — playing on this device."), true);
            if (m_player != nullptr) {
                m_player->nextLocal();
            }
        } else if (m_pendingAfterStop == QLatin1String("prev")) {
            setNotice(QStringLiteral("Cast ended — playing on this device."), true);
            if (m_player != nullptr) {
                m_player->previousLocal();
            }
        } else if (m_pendingAfterStop == QLatin1String("device_stopped")) {
            setNotice(QStringLiteral("%1 stopped playback.").arg(device), true);
            if (m_player != nullptr && lastPositionMs >= 0) {
                m_player->seekLocal(lastPositionMs);
            }
        } else if (m_pendingAfterStop == QLatin1String("lost")) {
            setNotice(QStringLiteral("Lost %1 — playing here again.").arg(device), true);
            if (m_player != nullptr) {
                m_player->seekLocal(lastPositionMs);
                m_player->playLocal();
            }
        } else {
            setNotice(QStringLiteral("Cast stopped. Playback is paused here."), true);
        }
    }
    m_pendingAfterStop.clear();
    emit positionChanged();
}

void CastController::onCastState(const QVariantMap& state) {
    const QString name = mapString(state, "state");
    const qint64 position = mapLong(state, "position_ms");
    const qint64 duration = mapLong(state, "duration_ms");
    if (!name.isEmpty()) {
        m_positionMs = position;
        if (duration > 0) {
            m_durationMs = duration;
        }
        m_transport = mapString(state, "transport");
        emit positionChanged();
    }
    if (name == QLatin1String("active") || name == QLatin1String("paused")) {
        emit stateChanged();
        return;
    }
    if (name == QLatin1String("lost")) {
        m_pendingAfterStop = QStringLiteral("lost");
        const qint64 fallback = mapLong(state, "fallback_position_ms");
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
        m_pendingAfterStop.clear();
        resetSession();
        setPhase(Phase::Idle);
        if (m_player != nullptr) {
            m_player->seekLocal(fallback > 0 ? fallback : position);
            m_player->playLocal();
        }
        setNotice(QStringLiteral("Lost %1 — playing here again.")
                      .arg(mapString(state, "device_name")),
                  true);
        emit positionChanged();
        return;
    }
    if (name == QLatin1String("ended")) {
        const QString reason = mapString(state, "ended_reason");
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
        resetSession();
        setPhase(Phase::Idle);
        if (reason == QLatin1String("track_end")) {
            if (m_player != nullptr) {
                m_player->nextLocal();
            }
            setNotice(QStringLiteral("Cast ended — playing on this device."), true);
        } else if (reason == QLatin1String("no_media")) {
            setNotice(QStringLiteral("Cast ended."), true);
        } else {
            if (m_player != nullptr) {
                m_player->seekLocal(position);
            }
            setNotice(QStringLiteral("%1 stopped playback.")
                          .arg(mapString(state, "device_name")),
                      true);
        }
        emit positionChanged();
    }
}

void CastController::togglePlayPause() {
    if (m_casting) {
        if (m_backend != nullptr) {
            m_backend->transport(m_transport == QLatin1String("PLAYING")
                                     ? QStringLiteral("pause")
                                     : QStringLiteral("play"),
                                 0);
        }
        return;
    }
    if (m_player != nullptr) {
        m_player->toggleLocal();
    }
}

void CastController::seekToMs(qint64 positionMs) {
    if (m_casting) {
        if (m_backend != nullptr) {
            m_backend->transport(QStringLiteral("seek"), positionMs);
        }
        return;
    }
    if (m_player != nullptr) {
        m_player->seekLocal(positionMs);
    }
}

void CastController::next() {
    if (!m_casting) {
        if (m_player != nullptr) {
            m_player->nextLocal();
        }
        return;
    }
    m_pendingAfterStop = QStringLiteral("next");
    if (m_backend != nullptr) {
        m_backend->stop(QStringLiteral("next"));
    }
}

void CastController::previous() {
    if (!m_casting) {
        if (m_player != nullptr) {
            m_player->previousLocal();
        }
        return;
    }
    m_pendingAfterStop = QStringLiteral("prev");
    if (m_backend != nullptr) {
        m_backend->stop(QStringLiteral("prev"));
    }
}

void CastController::failBeforePause(const QString& message) {
    m_startInFlight = false;
    m_prepareId.clear();
    setPhase(Phase::Idle);
    setNotice(message, false);
}

void CastController::forgetLastDevice() {
    if (m_backend != nullptr) {
        m_backend->forgetLastDevice();
    }
}

void CastController::flushStopBlocking() {
    if (!m_casting || m_bridge == nullptr) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("reason"), QStringLiteral("app_quit"));
    m_bridge->callBlockingParams(QStringLiteral("cast.stop"), params);
    m_casting = false;
    if (m_player != nullptr) {
        m_player->setCastActive(false);
    }
}
