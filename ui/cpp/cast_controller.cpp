#include "cast_controller.h"

#include "audio_controller.h"
#include "core_bridge.h"

#include <QTimer>
#include <QUrl>

#include <algorithm>

namespace {

class AudioCastPlayer : public CastLocalPlayer {
public:
    explicit AudioCastPlayer(AudioController* audio, QObject* parent = nullptr)
        : CastLocalPlayer(parent)
        , m_audio(audio) {
        if (m_audio != nullptr) {
            connect(m_audio, &AudioController::castStreamReady,
                    this, &CastLocalPlayer::castStreamReady);
        }
    }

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
    QString currentStreamUrl() const override {
        return m_audio != nullptr ? m_audio->currentStreamUrl().toString() : QString();
    }
    QString currentStreamContentType() const override {
        return m_audio != nullptr ? m_audio->currentStreamContentType() : QString();
    }
    QString currentStreamCodec() const override {
        return m_audio != nullptr ? m_audio->streamCodec() : QString();
    }
    QString currentContentId() const override {
        return m_audio != nullptr ? m_audio->currentContentId() : QString();
    }
    QString currentPiecesRoot() const override {
        return m_audio != nullptr ? m_audio->currentPiecesRoot() : QString();
    }
    QString currentCandidateId() const override {
        return m_audio != nullptr ? m_audio->currentCandidateId() : QString();
    }
    void resolveCurrentTrackForCast() override {
        if (m_audio != nullptr) {
            m_audio->resolveCurrentTrackForCast();
        }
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
    bool repeatOne() const override {
        return m_audio != nullptr && m_audio->repeatMode() == QStringLiteral("one");
    }
    bool canGoNext() const override { return m_audio != nullptr && m_audio->canGoNext(); }
    bool canGoPrevious() const override {
        return m_audio != nullptr && m_audio->canGoPrevious();
    }
    void setCastQueueAdvance(bool active) override {
        if (m_audio != nullptr) {
            m_audio->setCastQueueAdvance(active);
        }
    }
    void advanceNextForCast() override {
        if (m_audio == nullptr) {
            return;
        }
        m_audio->setCastActive(false);
        m_audio->setCastQueueAdvance(true);
        m_audio->next();
        m_audio->setCastActive(true);
    }
    void advancePreviousForCast() override {
        if (m_audio == nullptr) {
            return;
        }
        m_audio->setCastActive(false);
        m_audio->setCastQueueAdvance(true);
        // previous() restarts the current track when the local playhead is past
        // 3 s; a cast "previous" should always change tracks.
        m_audio->seekToMs(0);
        m_audio->previous();
        m_audio->setCastActive(true);
    }

private:
    AudioController* m_audio = nullptr;
};

QString mapString(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toString();
}

qint64 mapLong(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toLongLong();
}

bool mapBool(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toBool();
}

QString normalizeLocalCoverPath(const QString& raw) {
    const QString trimmed = raw.trimmed();
    if (trimmed.isEmpty()) {
        return {};
    }
    if (trimmed.startsWith(QStringLiteral("file://"), Qt::CaseInsensitive)) {
        return QUrl(trimmed).toLocalFile();
    }
    return trimmed;
}

} // namespace

CastController::CastController(CoreBridge* bridge, AudioController* audio, QObject* parent)
    : QObject(parent)
    , m_bridge(bridge) {
    m_player = new AudioCastPlayer(audio, this);
    connect(m_player, &CastLocalPlayer::castStreamReady, this,
            &CastController::onCastStreamReady);
    m_backend = new GoCastBackend(bridge, this);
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
    connect(m_player, &CastLocalPlayer::castStreamReady, this,
            &CastController::onCastStreamReady);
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
    connect(m_backend, &CastBackend::connected, this, &CastController::onConnected);
    connect(m_backend, &CastBackend::connectFailed, this, &CastController::onConnectFailed);
    connect(m_backend, &CastBackend::stopFinished, this, &CastController::onStopFinished);
    connect(m_backend, &CastBackend::castStateChanged, this, &CastController::onCastState);
    connect(m_backend, &CastBackend::transportChanged, this,
            [this](const QString& transport, qint64 positionMs) {
                m_transport = transport;
                m_positionMs = positionMs;
                emit positionChanged();
                emit stateChanged();
            });
    connect(m_backend, &CastBackend::transportFailed, this, &CastController::onTransportFailed);
}

bool CastController::available() const {
    return m_backend != nullptr && m_backend->available();
}

QString CastController::state() const {
    switch (m_phase) {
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
    if (m_casting) {
        return QStringLiteral("casting");
    }
    if (m_discovering && m_devices.isEmpty()) {
        return QStringLiteral("discovering");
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
    m_discovering = true;
    emit stateChanged();
    m_pendingStatusGens.append(m_sessionGen);
    m_backend->refreshStatus();
    m_backend->discover();
}

void CastController::startCast(const QString& deviceUdn) {
    if (m_backend == nullptr || deviceUdn.trimmed().isEmpty()) {
        return;
    }
    if (m_startInFlight) {
        return;
    }
    if (m_casting) {
        if (deviceUdn != m_selectedUdn) {
            // UI M66.13: Seamless one-click switch to another cast device:
            // stop the previous device cleanly and start casting to the new one.
            qCInfo(lcPeerPolisCast) << "switching cast target; stopping previous session";
            ++m_sessionGen;
            m_pendingSwitchUdn = deviceUdn;
            m_pendingAfterStop = QStringLiteral("switch");
            m_backend->stop(QStringLiteral("switch"));
            return;
        }
        if ((m_transport.isEmpty() || m_transport == QLatin1String("IDLE")) &&
            m_player != nullptr && m_player->hasCurrentTrack()) {
            loadCurrentTrackOnConnectedDevice();
        }
        return;
    }
    if (!available()) {
        setNotice(m_capabilityMessage.isEmpty() ? m_backend->unavailableReason() : m_capabilityMessage,
                  false, QStringLiteral("warning"));
        return;
    }
    if (m_player == nullptr) {
        return;
    }
    ++m_sessionGen;
    m_errorCode.clear();
    m_selectedUdn = deviceUdn;
    m_prepareId.clear();
    m_pendingSwitchUdn.clear();
    m_suppressNextStartToast = false;
    m_armedStart = false;
    m_armedTrack.clear();
    m_armedStreamUrl.clear();
    m_armedContentType.clear();
    m_armedDurationMs = 0;
    qCInfo(lcPeerPolisCast) << "startCast requested; hasTrack=" << m_player->hasCurrentTrack()
                            << "resolving=" << m_player->resolving()
                            << "hasStreamUrl=" << !m_player->currentStreamUrl().trimmed().isEmpty();
    if (!m_player->hasCurrentTrack() || m_player->resolving()) {
        // Connect first, Spotify-style: launch the receiver now and hand off the
        // next resolved track (or the one already resolving) when it is ready.
        m_startInFlight = true;
        m_armedStart = true;
        m_player->setCastQueueAdvance(true);
        setPhase(Phase::Preparing);
        m_backend->connectDevice(deviceUdn);
        return;
    }
    if (m_player->currentStreamUrl().trimmed().isEmpty()) {
        // UI M66.10.1: restored/paused/stopped track with no open stream yet.
        // Connect to the receiver and silently resolve the track without
        // starting local playback; castStreamReady triggers prepare + start.
        m_startInFlight = true;
        m_armedStart = true;
        m_player->setCastQueueAdvance(true);
        setPhase(Phase::Preparing);
        m_backend->connectDevice(deviceUdn);
        m_player->resolveCurrentTrackForCast();
        return;
    }
    m_startInFlight = true;
    setPhase(Phase::Preparing);
    QVariantMap track = m_player->currentTrack();
    enrichTrackIdentity(track);
    track.insert(QStringLiteral("device_udn"), deviceUdn);
    track.insert(QStringLiteral("stream_url"), m_player->currentStreamUrl());
    track.insert(QStringLiteral("content_type"), m_player->currentStreamContentType());
    m_backend->prepare(track);
}

void CastController::onConnected(const QString& deviceName) {
    if (!m_startInFlight) {
        return;
    }
    ++m_sessionGen;
    m_startInFlight = false;
    m_casting = true;
    m_deviceName = deviceName;
    m_transport = QStringLiteral("IDLE");
    setPhase(Phase::Casting);
    if (m_player != nullptr) {
        m_player->setCastActive(true);
    }
    qCInfo(lcPeerPolisCast) << "connected to cast device:" << deviceName
                            << "hasArmedStream=" << !m_armedStreamUrl.isEmpty();
    if (!m_armedStreamUrl.isEmpty()) {
        beginArmedHandoff();
        return;
    }
    setNotice(QStringLiteral("Connected to %1. Play something to cast there.").arg(deviceName),
              true, QStringLiteral("info"));
    m_armedStart = true;
    if (m_player != nullptr) {
        m_player->setCastQueueAdvance(true);
    }
}

void CastController::onConnectFailed(const QString& code, const QString& message) {
    if (!m_startInFlight) {
        return;
    }
    m_startInFlight = false;
    m_armedStart = false;
    m_errorCode = code;
    m_queueStart = false;
    m_queueAdvance = false;
    if (m_player != nullptr) {
        m_player->setCastQueueAdvance(false);
    }
    resetSession();
    setPhase(Phase::Idle);
    setNotice(message.isEmpty() ? QStringLiteral("Couldn't connect to this device.") : message,
              true, QStringLiteral("error"));
}

bool CastController::loadCurrentTrackOnConnectedDevice() {
    if (m_backend == nullptr || m_player == nullptr || m_selectedUdn.isEmpty() ||
        !m_player->hasCurrentTrack() || m_startInFlight) {
        return false;
    }
    qCInfo(lcPeerPolisCast) << "loading current track on connected cast device:" << m_deviceName;
    if (m_player->currentStreamUrl().trimmed().isEmpty()) {
        m_armedStart = true;
        m_player->setCastQueueAdvance(true);
        setPhase(Phase::Preparing);
        m_player->resolveCurrentTrackForCast();
        return true;
    }
    m_startInFlight = true;
    m_prepareId.clear();
    setPhase(Phase::Preparing);
    QVariantMap track = m_player->currentTrack();
    enrichTrackIdentity(track);
    track.insert(QStringLiteral("device_udn"), m_selectedUdn);
    track.insert(QStringLiteral("stream_url"), m_player->currentStreamUrl());
    track.insert(QStringLiteral("content_type"), m_player->currentStreamContentType());
    m_backend->prepare(track);
    return true;
}

void CastController::beginArmedHandoff() {
    if (m_backend == nullptr || m_selectedUdn.isEmpty()) {
        endCastQueue();
        return;
    }
    if (m_armedTrack.isEmpty() || m_armedStreamUrl.isEmpty()) {
        m_armedStart = true;
        return;
    }
    const QString streamUrl = m_armedStreamUrl;
    const QString contentType = m_armedContentType;
    const qint64 duration = m_armedDurationMs;
    QVariantMap track = m_armedTrack;
    m_armedTrack.clear();
    m_armedStreamUrl.clear();
    m_armedContentType.clear();
    m_armedDurationMs = 0;
    m_armedStart = false;
    m_queueStart = true;
    m_startInFlight = true;
    m_durationMs = duration > 0 ? duration : 0;
    setPhase(Phase::Preparing);
    enrichTrackIdentity(track);
    track.insert(QStringLiteral("stream_url"), streamUrl);
    track.insert(QStringLiteral("content_type"), contentType);
    track.insert(QStringLiteral("duration_ms"), duration);
    track.insert(QStringLiteral("device_udn"), m_selectedUdn);
    m_backend->prepare(track);
}

void CastController::enrichTrackIdentity(QVariantMap& track) const {
    const auto firstNonEmptyCover = [&]() -> QString {
        static const QStringList kKeys = {
            QStringLiteral("cover_path"),
            QStringLiteral("cover_full_path"),
            QStringLiteral("cover_thumb_path"),
        };
        for (const QString& key : kKeys) {
            const QString normalized = normalizeLocalCoverPath(track.value(key).toString());
            if (!normalized.isEmpty()) {
                return normalized;
            }
        }
        return {};
    };
    if (const QString cover = firstNonEmptyCover(); !cover.isEmpty()) {
        track.insert(QStringLiteral("cover_path"), cover);
    }
    if (m_player == nullptr) {
        return;
    }
    const auto setFromPlayer = [&](const QString& key, const QString& value) {
        const QString trimmed = value.trimmed();
        if (!trimmed.isEmpty()) {
            track.insert(key, trimmed);
        }
    };
    setFromPlayer(QStringLiteral("content_id"), m_player->currentContentId());
    setFromPlayer(QStringLiteral("pieces_root"), m_player->currentPiecesRoot());
    setFromPlayer(QStringLiteral("candidate_id"), m_player->currentCandidateId());
    if (track.value(QStringLiteral("codec")).toString().trimmed().isEmpty()) {
        setFromPlayer(QStringLiteral("codec"), m_player->currentStreamCodec());
    }
}

void CastController::onPrepared(const QString& prepareId, const QString&, qint64 durationMs) {
    if (!m_startInFlight) {
        return;
    }
    m_prepareId = prepareId;
    m_durationMs = durationMs;
    m_wasPlayingBeforeCast = m_player != nullptr && m_player->playing();
    if (m_queueStart) {
        m_capturedMs = 0;
        m_queueStart = false;
    } else {
        m_capturedMs = m_player != nullptr ? std::max<qint64>(0, m_player->positionMs()) : 0;
    }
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
    m_queueStart = false;
    m_queueAdvance = false;
    m_suppressNextStartToast = false;
    m_errorCode = code;
    if (m_casting) {
        // Keep the live cast session open so the user can pick another track.
        m_armedStart = true;
        setPhase(Phase::Casting);
        setNotice(message, true, QStringLiteral("error"));
        return;
    }
    setPhase(Phase::Idle);
    setNotice(message, false, QStringLiteral("warning"));
}

void CastController::onStarted(const QString& deviceName, qint64 positionMs, qint64 durationMs,
                               const QString& transport) {
    ++m_sessionGen;
    m_startInFlight = false;
    m_queueStart = false;
    m_queueAdvance = false;
    const bool suppressToast = m_suppressNextStartToast;
    m_suppressNextStartToast = false;
    m_casting = true;
    m_deviceName = deviceName;
    m_positionMs = positionMs;
    if (durationMs > 0) {
        m_durationMs = durationMs;
    }
    const QString trimmedTransport = transport.trimmed();
    m_transport = trimmedTransport.isEmpty() ? QStringLiteral("PLAYING") : trimmedTransport;
    setPhase(Phase::Casting);
    if (m_player != nullptr) {
        m_player->setCastActive(true);
    }
    emit positionChanged();
    qCInfo(lcPeerPolisCast) << "cast started on" << deviceName
                            << "transport=" << m_transport
                            << "position_ms=" << m_positionMs
                            << "duration_ms=" << m_durationMs;
    setNotice(QStringLiteral("Playing on %1").arg(deviceName), !suppressToast,
              QStringLiteral("info"));
}

void CastController::onTransportFailed(const QString& code, const QString& message) {
    qCWarning(lcPeerPolisCast) << "transport command failed:" << code << message
                               << "resyncing cast.status";
    if (m_backend != nullptr) {
        m_pendingStatusGens.append(m_sessionGen);
        m_backend->refreshStatus();
    }
}

void CastController::onStartFailed(const QString& code, const QString& message, qint64 fallbackPositionMs) {
    m_startInFlight = false;
    m_prepareId.clear();
    m_queueStart = false;
    m_queueAdvance = false;
    m_suppressNextStartToast = false;
    m_armedTrack.clear();
    m_armedStreamUrl.clear();
    m_armedContentType.clear();
    m_armedDurationMs = 0;
    m_errorCode = code;
    if (code == QLatin1String("renderer_maybe_playing")) {
        // Core could not confirm that the receiver stopped. Resuming local audio
        // here would play on both devices; leave the local player paused and let
        // the user stop the TV.
        m_armedStart = false;
        if (m_player != nullptr) {
            m_player->setCastQueueAdvance(false);
            m_player->setCastActive(false);
        }
        m_pausedForCast = false;
        m_casting = false;
        setPhase(Phase::Idle);
        setNotice(message.isEmpty()
                      ? QStringLiteral("The TV may still be playing. Stop it on the device.")
                      : message,
                  true, QStringLiteral("warning"));
        return;
    }
    if (m_casting && code == QLatin1String("renderer_rejected_load")) {
        // An already-connected receiver rejected one track (e.g. LOAD_FAILED code 104):
        // keep the receiver connected-idle so the user can choose another track without
        // re-picking the TV and without starting local audio.
        m_pausedForCast = false;
        m_armedStart = true;
        m_transport = QStringLiteral("IDLE");
        setPhase(Phase::Casting);
        if (m_player != nullptr) {
            m_player->setCastActive(true);
            m_player->setCastQueueAdvance(true);
        }
        const QString device = m_deviceName.isEmpty() ? QStringLiteral("this device") : m_deviceName;
        const QString detail = message.trimmed();
        setNotice(detail.isEmpty()
                      ? QStringLiteral("Couldn't play this track on %1.").arg(device)
                      : QStringLiteral("Couldn't cast to %1 — %2").arg(device, detail),
                  true, QStringLiteral("error"));
        return;
    }
    m_armedStart = false;
    if (m_player != nullptr) {
        m_player->setCastQueueAdvance(false);
    }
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
    const QString detail = message.trimmed();
    if (!detail.isEmpty()) {
        setNotice(QStringLiteral("Couldn't cast to %1 — %2").arg(device, detail), true,
                  QStringLiteral("error"));
    } else {
        setNotice(QStringLiteral("Couldn't cast to %1 — still playing here.").arg(device), true,
                  QStringLiteral("error"));
    }
}

void CastController::onDevicesChanged(const QVariantList& devices) {
    m_devices = devices;
    m_discovering = false;
    emit devicesChanged();
    emit stateChanged();
}

void CastController::onDiscoveryFailed(const QString& code, const QString& message) {
    m_errorCode = code;
    m_discovering = false;
    emit stateChanged();
    setNotice(message, false);
}

void CastController::onStatusChanged(const QVariantMap& status) {
    const quint64 reqGen = !m_pendingStatusGens.isEmpty()
                               ? m_pendingStatusGens.takeFirst()
                               : m_sessionGen;
    const bool allowSessionUpdate = (reqGen >= m_sessionGen);
    applyStatus(status, allowSessionUpdate);
}

void CastController::applyStatus(const QVariantMap& status, bool allowSessionUpdate) {
    const QVariantMap capability = status.value(QStringLiteral("capability")).toMap();
    const bool supported = mapBool(capability, "supported");
    m_capabilityReason = mapString(capability, "reason");
    m_capabilityMessage = mapString(capability, "message");
    if (!supported) {
        m_devices.clear();
        emit devicesChanged();
    }
    if (!allowSessionUpdate) {
        // Stale cast.status response captured before a newer connect/start/stop
        // mutation: keep capability fresh, never clobber live session ownership.
        emit stateChanged();
        return;
    }
    const QVariantMap session = status.value(QStringLiteral("session")).toMap();
    const QString sessionState = mapString(session, "state");
    const QString sessionDevice = mapString(session, "device_name");
    const QString sessionUdn = mapString(session, "device_udn");
    const bool sessionConnected = mapBool(session, "connected");
    if (sessionState == QLatin1String("active") || sessionState == QLatin1String("paused")) {
        m_positionMs = mapLong(session, "position_ms");
        if (const qint64 duration = mapLong(session, "duration_ms"); duration > 0) {
            m_durationMs = duration;
        }
        m_transport = mapString(session, "transport");
        if (!sessionUdn.isEmpty()) {
            m_selectedUdn = sessionUdn;
        }
        if (!m_casting) {
            // Adopt a live renderer session (e.g. the sheet was reopened).
            m_casting = true;
            if (m_phase == Phase::Idle) {
                m_phase = Phase::Casting;
            }
            m_deviceName = sessionDevice;
            if (m_player != nullptr) {
                m_player->setCastActive(true);
            }
        }
        emit positionChanged();
    } else if (sessionState == QLatin1String("idle")) {
        if (sessionConnected || !sessionDevice.isEmpty()) {
            // Connected but idle (receiver open between tracks). The renderer is
            // still the owner: keep local transport blocked and controls remote.
            m_casting = true;
            if (m_phase == Phase::Idle) {
                m_phase = Phase::Casting;
            }
            if (!sessionDevice.isEmpty()) {
                m_deviceName = sessionDevice;
            }
            if (!sessionUdn.isEmpty()) {
                m_selectedUdn = sessionUdn;
            }
            if (m_player != nullptr) {
                m_player->setCastActive(true);
            }
        } else if (m_casting && !m_startInFlight) {
            m_casting = false;
            m_deviceName.clear();
            m_selectedUdn.clear();
            m_phase = Phase::Idle;
            if (m_player != nullptr) {
                m_player->setCastActive(false);
            }
        }
    }
    emit stateChanged();
}

void CastController::setNotice(const QString& notice, bool toast, const QString& severity) {
    const QString trimmed = notice.trimmed();
    const bool warn = (severity == QLatin1String("warning") || severity == QLatin1String("error"));
    if (!trimmed.isEmpty()) {
        if (warn) {
            qCWarning(lcPeerPolisCast) << "cast notice"
                                       << "severity=" << severity
                                       << "toast=" << toast
                                       << "phase=" << state()
                                       << "error_code=" << m_errorCode
                                       << "device=" << m_deviceName
                                       << "message=" << trimmed;
        } else {
            qCInfo(lcPeerPolisCast) << "cast notice"
                                    << "severity=" << severity
                                    << "toast=" << toast
                                    << "phase=" << state()
                                    << "device=" << m_deviceName
                                    << "message=" << trimmed;
        }
    }
    if (m_notice != notice) {
        m_notice = notice;
        emit noticeChanged();
    }
    if (toast && !trimmed.isEmpty()) {
        emit toastRequested(notice, severity);
    }
}

void CastController::setPhase(Phase phase) {
    if (m_phase == phase) {
        return;
    }
    m_phase = phase;
    emit stateChanged();
}

void CastController::beginQueueAdvance(bool forward) {
    if (m_player == nullptr || m_selectedUdn.isEmpty()) {
        endCastQueue();
        return;
    }
    if (forward ? !m_player->canGoNext() : !m_player->canGoPrevious()) {
        // No adjacent track: the session was (or will be) stopped; disconnect.
        m_queueAdvance = false;
        m_queueStart = false;
        m_queueAction.clear();
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
        resetSession();
        setPhase(Phase::Idle);
        setNotice(QStringLiteral("Cast ended."), true);
        emit positionChanged();
        return;
    }
    m_queueAdvance = true;
    m_queueStart = true;
    m_suppressNextStartToast = m_casting;
    setPhase(Phase::Preparing);
    qCInfo(lcPeerPolisCast) << "queue advance for cast; forward=" << forward;
    if (forward) {
        m_player->advanceNextForCast();
    } else {
        m_player->advancePreviousForCast();
    }
}

void CastController::onCastStreamReady(const QVariantMap& track, const QString& streamUrl,
                                       const QString& contentType, qint64 durationMs) {
    if (!m_casting && !m_armedStart && !m_queueAdvance) {
        return;
    }
    if (m_armedStart && !m_casting) {
        QVariantMap enriched = track;
        enrichTrackIdentity(enriched);
        m_armedTrack = enriched;
        m_armedStreamUrl = streamUrl;
        m_armedContentType = contentType;
        m_armedDurationMs = durationMs;
        return;
    }
    const bool wasActiveTrack = m_casting && (m_transport == QLatin1String("PLAYING") ||
                                              m_transport == QLatin1String("BUFFERING") ||
                                              m_transport == QLatin1String("PAUSED") ||
                                              m_queueAdvance);
    m_queueAdvance = false;
    m_armedStart = false;
    m_armedTrack.clear();
    m_armedStreamUrl.clear();
    m_armedContentType.clear();
    m_armedDurationMs = 0;
    if (m_backend == nullptr || m_selectedUdn.isEmpty()) {
        endCastQueue();
        return;
    }
    m_queueStart = true;
    m_suppressNextStartToast = wasActiveTrack;
    m_durationMs = durationMs > 0 ? durationMs : 0;
    m_startInFlight = true;
    m_prepareId.clear();
    setPhase(Phase::Preparing);
    QVariantMap next = track;
    enrichTrackIdentity(next);
    next.insert(QStringLiteral("stream_url"), streamUrl);
    next.insert(QStringLiteral("content_type"), contentType);
    next.insert(QStringLiteral("duration_ms"), durationMs);
    next.insert(QStringLiteral("device_udn"), m_selectedUdn);
    m_backend->prepare(next);
}

void CastController::endCastQueue() {
    // The queue finished, but the device stays connected (Spotify-style): the
    // next track the user plays is handed to the same receiver.
    m_queueAdvance = false;
    m_queueStart = false;
    m_queueAction.clear();
    m_armedStart = true;
    if (m_player != nullptr) {
        m_player->setCastActive(true);
        m_player->setCastQueueAdvance(true);
    }
    setPhase(Phase::Casting);
    setNotice(QStringLiteral("Connected to %1. Play something to cast there.").arg(m_deviceName), true);
    emit positionChanged();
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
    ++m_sessionGen;
    m_pendingAfterStop.clear();
    m_backend->stop(QStringLiteral("user"));
}

void CastController::onStopFinished(qint64 lastPositionMs) {
    ++m_sessionGen;
    if (!m_pendingSwitchUdn.isEmpty()) {
        const QString targetUdn = m_pendingSwitchUdn;
        m_pendingSwitchUdn.clear();
        m_pendingAfterStop.clear();
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
        resetSession();
        setPhase(Phase::Idle);
        qCInfo(lcPeerPolisCast) << "previous cast stopped; starting cast on switched device";
        startCast(targetUdn);
        return;
    }
    if (!m_queueAction.isEmpty()) {
        const QString action = m_queueAction;
        m_queueAction.clear();
        m_pausedForCast = true;
        if (m_player != nullptr) {
            m_player->setCastActive(true);
        }
        beginQueueAdvance(action == QLatin1String("next"));
        return;
    }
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
            // UI M66.11: never auto-play locally on unconfirmed lost.
            if (m_player != nullptr) {
                m_player->seekLocal(lastPositionMs);
            }
            setNotice(QStringLiteral("Lost connection to %1. Playback is paused here.").arg(device), true);
        } else {
            setNotice(QStringLiteral("Cast stopped. Playback is paused here."), true);
        }
    }
    m_pendingAfterStop.clear();
    emit positionChanged();
}

void CastController::onCastState(const QVariantMap& state) {
    ++m_sessionGen;
    const QString name = mapString(state, "state");
    const qint64 position = mapLong(state, "position_ms");
    const qint64 duration = mapLong(state, "duration_ms");
    const QString eventDevice = mapString(state, "device_name");
    const QString eventUdn = mapString(state, "device_udn");
    const bool eventConnected = mapBool(state, "connected");
    if (!eventUdn.isEmpty()) {
        m_selectedUdn = eventUdn;
    }
    if (!name.isEmpty()) {
        m_positionMs = position;
        if (duration > 0) {
            m_durationMs = duration;
        }
        const QString transport = mapString(state, "transport");
        if (!transport.isEmpty()) {
            m_transport = transport;
        } else if (name == QLatin1String("active")) {
            m_transport = QStringLiteral("PLAYING");
        } else if (name == QLatin1String("paused")) {
            m_transport = QStringLiteral("PAUSED");
        } else if (name == QLatin1String("idle")) {
            m_transport = QStringLiteral("IDLE");
        }
        emit positionChanged();
    }
    if (name == QLatin1String("active") || name == QLatin1String("paused")) {
        if (!m_casting && !eventDevice.isEmpty()) {
            // UI M66.13: self-heal UI ownership if live active/paused events
            // arrive after an earlier transient desync.
            m_casting = true;
            m_deviceName = eventDevice;
            if (m_phase == Phase::Idle) {
                m_phase = Phase::Casting;
            }
            if (m_player != nullptr) {
                m_player->setCastActive(true);
            }
        } else if (!eventDevice.isEmpty() && m_deviceName.isEmpty()) {
            m_deviceName = eventDevice;
        }
        emit stateChanged();
        return;
    }
    if (name == QLatin1String("idle")) {
        m_transport = QStringLiteral("IDLE");
        if (eventConnected || m_casting) {
            m_casting = true;
            if (!eventDevice.isEmpty()) {
                m_deviceName = eventDevice;
            }
            if (m_phase == Phase::Idle) {
                m_phase = Phase::Casting;
            }
            if (m_player != nullptr) {
                m_player->setCastActive(true);
            }
        }
        emit stateChanged();
        return;
    }
    if (name == QLatin1String("lost")) {
        // UI M66.11: NEVER call m_player->playLocal() on unconfirmed lost; the TV
        // may still be playing buffered audio. Release cast ownership, seek to
        // fallback, and leave local playback paused.
        const qint64 fallback = mapLong(state, "fallback_position_ms");
        const QString device = eventDevice.isEmpty() ? m_deviceName : eventDevice;
        if (m_player != nullptr) {
            m_player->setCastActive(false);
            m_player->setCastQueueAdvance(false);
        }
        m_pendingAfterStop.clear();
        m_pendingSwitchUdn.clear();
        resetSession();
        setPhase(Phase::Idle);
        if (m_player != nullptr) {
            m_player->seekLocal(fallback > 0 ? fallback : position);
        }
        setNotice(QStringLiteral("Lost connection to %1. Playback is paused here.").arg(device),
                  true, QStringLiteral("warning"));
        emit positionChanged();
        return;
    }
    if (name == QLatin1String("ended")) {
        const QString reason = mapString(state, "ended_reason");
        if (reason == QLatin1String("track_end")) {
            if (!m_casting || m_startInFlight || m_queueAdvance) {
                qCInfo(lcPeerPolisCast) << "ignoring stale track_end during transition; casting="
                                        << m_casting << "startInFlight=" << m_startInFlight
                                        << "queueAdvance=" << m_queueAdvance;
                return;
            }
            if (m_player != nullptr && m_player->repeatOne()) {
                m_queueStart = true;
                m_suppressNextStartToast = true;
                m_startInFlight = true;
                m_prepareId.clear();
                setPhase(Phase::Preparing);
                QVariantMap track = m_player->currentTrack();
                enrichTrackIdentity(track);
                track.insert(QStringLiteral("device_udn"), m_selectedUdn);
                track.insert(QStringLiteral("stream_url"), m_player->currentStreamUrl());
                track.insert(QStringLiteral("content_type"), m_player->currentStreamContentType());
                m_backend->prepare(track);
                return;
            }
            if (m_player != nullptr && m_player->canGoNext()) {
                beginQueueAdvance(true);
                return;
            }
            endCastQueue();
            return;
        }
        if (m_player != nullptr) {
            m_player->setCastActive(false);
        }
        resetSession();
        setPhase(Phase::Idle);
        if (reason == QLatin1String("no_media")) {
            setNotice(QStringLiteral("Cast ended."), true, QStringLiteral("info"));
        } else {
            if (m_player != nullptr) {
                m_player->seekLocal(position);
            }
            setNotice(QStringLiteral("%1 stopped playback.")
                          .arg(eventDevice),
                      true, QStringLiteral("warning"));
        }
        emit positionChanged();
    }
}

void CastController::play() {
    if (m_casting) {
        if ((m_transport.isEmpty() || m_transport == QLatin1String("IDLE")) &&
            loadCurrentTrackOnConnectedDevice()) {
            return;
        }
        if (m_backend != nullptr) {
            m_backend->transport(QStringLiteral("play"), 0);
        }
        return;
    }
    if (m_player != nullptr) {
        m_player->playLocal();
    }
}

void CastController::pause() {
    if (m_casting) {
        if (m_backend != nullptr) {
            m_backend->transport(QStringLiteral("pause"), 0);
        }
        return;
    }
    if (m_player != nullptr) {
        m_player->pauseLocal();
    }
}

void CastController::togglePlayPause() {
    if (m_casting) {
        if (m_transport == QLatin1String("PLAYING") || m_transport == QLatin1String("BUFFERING")) {
            if (m_backend != nullptr) {
                m_backend->transport(QStringLiteral("pause"), 0);
            }
            return;
        }
        if (m_transport == QLatin1String("PAUSED") ||
            m_transport == QLatin1String("PAUSED_PLAYBACK")) {
            if (m_backend != nullptr) {
                m_backend->transport(QStringLiteral("play"), 0);
            }
            return;
        }
        // Connected-idle: load the current track on the connected TV instead of
        // sending a doomed cast.transport("play") that returns no_session.
        if (loadCurrentTrackOnConnectedDevice()) {
            return;
        }
        if (m_backend != nullptr) {
            m_backend->transport(QStringLiteral("play"), 0);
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
    if (m_startInFlight || m_queueAdvance) {
        return;
    }
    if (m_player != nullptr && !m_player->canGoNext()) {
        return;
    }
    // UI M66.11: keep the cast receiver alive and replace media in-session
    // instead of tearing down CC1AD845 via cast.stop("queue").
    if (m_player != nullptr) {
        m_player->setCastActive(true);
    }
    beginQueueAdvance(true);
}

void CastController::previous() {
    if (!m_casting) {
        if (m_player != nullptr) {
            m_player->previousLocal();
        }
        return;
    }
    if (m_startInFlight || m_queueAdvance) {
        return;
    }
    if (m_positionMs > 3000) {
        if (m_backend != nullptr) {
            m_backend->transport(QStringLiteral("seek"), 0);
        }
        return;
    }
    if (m_player != nullptr && !m_player->canGoPrevious()) {
        return;
    }
    // UI M66.11: keep the cast receiver alive and replace media in-session.
    if (m_player != nullptr) {
        m_player->setCastActive(true);
    }
    beginQueueAdvance(false);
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
