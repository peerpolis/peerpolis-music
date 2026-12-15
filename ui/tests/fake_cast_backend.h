#pragma once

#include "cast_backend.h"
#include "cast_controller.h"

#include <QStringList>
#include <QTimer>
#include <QVariantList>
#include <QVariantMap>

// UI Milestone 66 offscreen test doubles: a scriptable backend and local player.
// They record the exact call order so the handoff contract is observable.
class FakeCastBackend : public CastBackend {
    Q_OBJECT

public:
    explicit FakeCastBackend(QObject* parent = nullptr) : CastBackend(parent) {}

    Kind kind() const override { return Kind::Go; }
    bool available() const override { return m_available; }
    QString unavailableReason() const override { return m_reason; }
    QString unavailableHint() const override { return QString(); }
    QVariantMap status() const override { return m_status; }

    void refreshStatus() override {
        calls.append(QStringLiteral("refreshStatus"));
        if (!m_deferStatus) {
            emit statusChanged(m_status);
        }
    }
    void discover() override {
        calls.append(QStringLiteral("discover"));
        if (!m_deferDiscovery) {
            emit devicesChanged(m_devices);
            return;
        }
        QTimer::singleShot(30, this, [this]() { emit devicesChanged(m_devices); });
    }
    void prepare(const QVariantMap& track) override {
        calls.append(QStringLiteral("prepare"));
        lastTrack = track;
        if (m_prepareFail) {
            emit prepareFailed(m_failCode, m_failMessage);
            return;
        }
        emit prepared(m_prepareId, m_title, m_durationMs);
    }
    void connectDevice(const QString& deviceUdn) override {
        calls.append(QStringLiteral("connect"));
        lastConnectUdn = deviceUdn;
        if (m_connectFail) {
            emit connectFailed(m_failCode, m_failMessage);
            return;
        }
        emit connected(m_deviceName);
    }
    void start(const QString& prepareId, const QString& deviceUdn, qint64 positionMs,
               bool localPaused) override {
        calls.append(QStringLiteral("start"));
        lastPrepareId = prepareId;
        lastDeviceUdn = deviceUdn;
        lastStartPosition = positionMs;
        lastLocalPaused = localPaused;
        if (m_startFail) {
            emit startFailed(m_failCode, m_failMessage, m_failFallbackMs);
            return;
        }
        emit started(m_deviceName, positionMs, m_durationMs, m_startTransport);
    }
    void stop(const QString& reason) override {
        calls.append(QStringLiteral("stop"));
        lastStopReason = reason;
        emit stopFinished(m_lastPosition);
    }
    void transport(const QString& action, qint64 positionMs) override {
        calls.append(QStringLiteral("transport:") + action);
        lastTransportPosition = positionMs;
        if (m_transportFail) {
            emit transportFailed(m_failCode, m_failMessage);
            return;
        }
        emit transportChanged(action == QStringLiteral("pause")
                                  ? QStringLiteral("PAUSED")
                                  : QStringLiteral("PLAYING"),
                              positionMs);
    }
    void forgetLastDevice() override { calls.append(QStringLiteral("forget")); }

    // --- scripting -------------------------------------------------------
    void setAvailable(bool value) { m_available = value; }
    void setReason(const QString& value) { m_reason = value; }
    void setStatus(const QVariantMap& value) { m_status = value; }
    void setDevices(const QVariantList& value) { m_devices = value; }
    void setDeferDiscovery(bool value) { m_deferDiscovery = value; }
    void setDeferStatus(bool value) { m_deferStatus = value; }
    void setPrepareFail(bool value) { m_prepareFail = value; }
    void setStartFail(bool value) { m_startFail = value; }
    void setConnectFail(bool value) { m_connectFail = value; }
    void setTransportFail(bool value) { m_transportFail = value; }
    void setStartTransport(const QString& transport) { m_startTransport = transport; }
    void setFailCode(const QString& code, const QString& message) {
        m_failCode = code;
        m_failMessage = message;
    }
    void setStartFallback(qint64 ms) { m_failFallbackMs = ms; }
    void setLastPosition(qint64 ms) { m_lastPosition = ms; }
    void setDeviceName(const QString& name) { m_deviceName = name; }
    void emitCastState(const QVariantMap& state) { emit castStateChanged(state); }
    void emitStatus(const QVariantMap& status) { emit statusChanged(status); }
    void failDiscovery(const QString& code, const QString& message) {
        emit discoveryFailed(code, message);
    }

    QVariantList devices;
    QStringList calls;
    QVariantMap lastTrack;
    QString lastPrepareId;
    QString lastDeviceUdn;
    QString lastConnectUdn;
    QString lastStopReason;
    qint64 lastStartPosition = -1;
    qint64 lastTransportPosition = -1;
    bool lastLocalPaused = false;

private:
    bool m_available = true;
    QString m_reason;
    QVariantMap m_status{{QStringLiteral("capability"),
                          QVariantMap{{QStringLiteral("supported"), true}}}};
    QVariantList m_devices;
    bool m_deferDiscovery = false;
    bool m_deferStatus = false;
    bool m_prepareFail = false;
    bool m_startFail = false;
    bool m_connectFail = false;
    bool m_transportFail = false;
    QString m_startTransport{QStringLiteral("PLAYING")};
    QString m_failCode{QStringLiteral("renderer_unreachable")};
    QString m_failMessage{QStringLiteral("Could not reach the device.")};
    qint64 m_failFallbackMs = 0;
    qint64 m_lastPosition = 0;
    QString m_prepareId{QStringLiteral("prep-1")};
    QString m_title{QStringLiteral("Song A")};
    qint64 m_durationMs = 240000;
    QString m_deviceName{QStringLiteral("Living Room TV")};
};

class FakeCastPlayer : public CastLocalPlayer {
    Q_OBJECT

public:
    explicit FakeCastPlayer(QObject* parent = nullptr) : CastLocalPlayer(parent) {}

    bool playing() const override { return isPlaying; }
    bool buffering() const override { return isBuffering; }
    bool resolving() const override { return isResolving; }
    bool hasCurrentTrack() const override { return hasTrack; }
    qint64 positionMs() const override { return position; }
    qint64 durationMs() const override { return duration; }
    QVariantMap currentTrack() const override { return track; }
    QString currentStreamUrl() const override { return streamUrl; }
    QString currentStreamContentType() const override { return streamContentType; }

    void pauseLocal() override {
        calls.append(QStringLiteral("pause"));
        if (pauseSucceeds) isPlaying = false;
    }
    void playLocal() override {
        calls.append(QStringLiteral("play"));
        isPlaying = true;
    }
    void seekLocal(qint64 positionMs) override {
        calls.append(QStringLiteral("seek:%1").arg(positionMs));
        position = positionMs;
    }
    void toggleLocal() override { calls.append(QStringLiteral("toggle")); }
    void nextLocal() override { calls.append(QStringLiteral("next")); }
    void previousLocal() override { calls.append(QStringLiteral("previous")); }
    void setCastActive(bool active) override {
        calls.append(QStringLiteral("castActive:%1").arg(active ? 1 : 0));
        castActive = active;
    }
    void emitStreamReady(const QVariantMap& track, const QString& url, const QString& mime,
                         qint64 durationMs) {
        emit castStreamReady(track, url, mime, durationMs);
    }
    bool repeatOne() const override { return repeatOneFlag; }
    bool canGoNext() const override { return nextAvailable; }
    bool canGoPrevious() const override { return prevAvailable; }
    void setCastQueueAdvance(bool active) override {
        queueAdvance = active;
        calls.append(QStringLiteral("castQueueAdvance:%1").arg(active ? 1 : 0));
    }
    void advanceNextForCast() override {
        calls.append(QStringLiteral("advanceNextForCast"));
        if (nextTrackReady) {
            emit castStreamReady(nextTrack, nextStreamUrl, nextContentType, nextDurationMs);
        }
    }
    void advancePreviousForCast() override {
        calls.append(QStringLiteral("advancePreviousForCast"));
        if (nextTrackReady) {
            emit castStreamReady(nextTrack, nextStreamUrl, nextContentType, nextDurationMs);
        }
    }

    bool isPlaying = true;
    bool isBuffering = false;
    bool isResolving = false;
    bool hasTrack = true;
    bool pauseSucceeds = true;
    bool castActive = false;
    bool repeatOneFlag = false;
    bool nextAvailable = true;
    bool prevAvailable = true;
    bool queueAdvance = false;
    bool nextTrackReady = true;
    QVariantMap nextTrack{{QStringLiteral("title"), QStringLiteral("Song B")},
                          {QStringLiteral("artist_name"), QStringLiteral("Artist A")},
                          {QStringLiteral("album_title"), QStringLiteral("Test Album")},
                          {QStringLiteral("duration_ms"), 180000}};
    QString nextStreamUrl{QStringLiteral("http://127.0.0.1:17420/stream/youtube/token")};
    QString nextContentType{QStringLiteral("audio/ogg")};
    qint64 nextDurationMs = 180000;
    QString streamUrl{QStringLiteral("http://127.0.0.1:17420/stream/youtube/token")};
    QString streamContentType{QStringLiteral("audio/ogg")};
    qint64 position = 87400;
    qint64 duration = 240000;
    QVariantMap track{{QStringLiteral("title"), QStringLiteral("Song A")},
                      {QStringLiteral("artist_name"), QStringLiteral("Artist A")},
                      {QStringLiteral("pieces_root"), QString(64, QLatin1Char('a'))}};
    QStringList calls;
};
