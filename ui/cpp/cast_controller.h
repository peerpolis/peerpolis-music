#pragma once

#include "cast_backend.h"

#include <QList>
#include <QObject>
#include <QString>
#include <QVariantList>
#include <QVariantMap>

class AudioController;
class CoreBridge;

// UI Milestone 66: the local player seam the cast orchestrator needs.
//
// AudioCastPlayer adapts the real AudioController; the offscreen m66_ui test
// injects a fake so the pause/capture/resume ordering is observable without a
// decoder. Keeping this interface small is what lets the C++ layer stay thin:
// every decision still lives in Go or in CastController, never in QML.
class CastLocalPlayer : public QObject {
    Q_OBJECT

public:
    explicit CastLocalPlayer(QObject* parent = nullptr) : QObject(parent) {}
    ~CastLocalPlayer() override = default;

    virtual bool playing() const = 0;
    virtual bool buffering() const = 0;
    virtual bool resolving() const = 0;
    virtual bool hasCurrentTrack() const = 0;
    virtual qint64 positionMs() const = 0;
    virtual qint64 durationMs() const = 0;
    virtual QVariantMap currentTrack() const = 0;
    virtual QString currentStreamUrl() const = 0;
    virtual QString currentStreamContentType() const = 0;
    virtual QString currentStreamCodec() const { return QString(); }
    virtual QString currentContentId() const { return QString(); }
    virtual QString currentPiecesRoot() const { return QString(); }
    virtual QString currentCandidateId() const { return QString(); }
    virtual void resolveCurrentTrackForCast() {}
    virtual void pauseLocal() = 0;
    virtual void playLocal() = 0;
    virtual void seekLocal(qint64 positionMs) = 0;
    virtual void toggleLocal() = 0;
    virtual void nextLocal() = 0;
    virtual void previousLocal() = 0;
    virtual void setCastActive(bool active) = 0;
    virtual bool repeatOne() const = 0;
    virtual bool canGoNext() const = 0;
    virtual bool canGoPrevious() const = 0;
    virtual void setCastQueueAdvance(bool active) = 0;
    virtual void advanceNextForCast() = 0;
    virtual void advancePreviousForCast() = 0;

signals:
    void castStreamReady(const QVariantMap& track, const QString& streamUrl,
                         const QString& contentType, qint64 durationMs);
};

// CastController owns the local half of the handoff and the UI-facing state.
class CastController : public QObject {
    Q_OBJECT

    Q_PROPERTY(bool available READ available NOTIFY stateChanged)
    Q_PROPERTY(bool casting READ casting NOTIFY stateChanged)
    Q_PROPERTY(bool busy READ busy NOTIFY stateChanged)
    Q_PROPERTY(QString state READ state NOTIFY stateChanged)
    Q_PROPERTY(QString pickerState READ pickerState NOTIFY stateChanged)
    Q_PROPERTY(QString deviceName READ deviceName NOTIFY stateChanged)
    Q_PROPERTY(qint64 positionMs READ positionMs NOTIFY positionChanged)
    Q_PROPERTY(qint64 durationMs READ durationMs NOTIFY positionChanged)
    Q_PROPERTY(QString transport READ transport NOTIFY stateChanged)
    Q_PROPERTY(QString notice READ notice NOTIFY noticeChanged)
    Q_PROPERTY(QString errorCode READ errorCode NOTIFY stateChanged)
    Q_PROPERTY(QString capabilityReason READ capabilityReason NOTIFY stateChanged)
    Q_PROPERTY(QString capabilityMessage READ capabilityMessage NOTIFY stateChanged)
    Q_PROPERTY(QVariantList devices READ devices NOTIFY devicesChanged)

public:
    CastController(CoreBridge* bridge, AudioController* audio, QObject* parent = nullptr);
    ~CastController() override;

    // Test seams: replace the platform backend / local player (takes ownership).
    void setBackendForTest(CastBackend* backend);
    void setPlayerForTest(CastLocalPlayer* player);

    bool available() const;
    bool casting() const { return m_casting; }
    bool busy() const {
        return m_phase == Phase::Preparing || m_phase == Phase::Pausing ||
               m_phase == Phase::Starting;
    }
    QString state() const;
    QString pickerState() const;
    QString deviceName() const { return m_deviceName; }
    qint64 positionMs() const { return m_positionMs; }
    qint64 durationMs() const { return m_durationMs; }
    QString transport() const { return m_transport; }
    QString notice() const { return m_notice; }
    QString errorCode() const { return m_errorCode; }
    QString capabilityReason() const { return m_capabilityReason; }
    QString capabilityMessage() const { return m_capabilityMessage; }
    QVariantList devices() const { return m_devices; }

    Q_INVOKABLE void refresh();
    Q_INVOKABLE void startCast(const QString& deviceUdn);
    Q_INVOKABLE void stopCast();
    Q_INVOKABLE void play();
    Q_INVOKABLE void pause();
    Q_INVOKABLE void togglePlayPause();
    Q_INVOKABLE void seekToMs(qint64 positionMs);
    Q_INVOKABLE void next();
    Q_INVOKABLE void previous();
    Q_INVOKABLE void forgetLastDevice();

    // Best-effort synchronous stop used on quit/suspend.
    void flushStopBlocking();

signals:
    void stateChanged();
    void positionChanged();
    void devicesChanged();
    void noticeChanged();
    void toastRequested(const QString& message, const QString& severity = QStringLiteral("info"));

private:
    enum class Phase { Idle, Preparing, Pausing, Starting, Casting };

    void wireBackend();
    void applyStatus(const QVariantMap& status, bool allowSessionUpdate);
    void onStatusChanged(const QVariantMap& status);
    void onDevicesChanged(const QVariantList& devices);
    void onDiscoveryFailed(const QString& code, const QString& message);
    void onPrepared(const QString& prepareId, const QString& title, qint64 durationMs);
    void onPrepareFailed(const QString& code, const QString& message);
    void onStarted(const QString& deviceName, qint64 positionMs, qint64 durationMs = 0,
                   const QString& transport = QString());
    void onStartFailed(const QString& code, const QString& message, qint64 fallbackPositionMs);
    void onTransportFailed(const QString& code, const QString& message);
    void onStopFinished(qint64 lastPositionMs);
    void onCastState(const QVariantMap& state);
    void onConnected(const QString& deviceName);
    void onConnectFailed(const QString& code, const QString& message);
    void beginArmedHandoff();
    bool loadCurrentTrackOnConnectedDevice();
    void enrichTrackIdentity(QVariantMap& track) const;
    void onCastStreamReady(const QVariantMap& track, const QString& streamUrl,
                           const QString& contentType, qint64 durationMs);
    void beginQueueAdvance(bool forward);
    void endCastQueue();
    void confirmPausedAndStart();
    void failBeforePause(const QString& message);
    void resetSession();
    void setNotice(const QString& notice, bool toast,
                   const QString& severity = QStringLiteral("info"));
    void setPhase(Phase phase);

    CoreBridge* m_bridge = nullptr;
    CastLocalPlayer* m_player = nullptr;
    CastBackend* m_backend = nullptr;

    Phase m_phase = Phase::Idle;
    bool m_discovering = false;
    bool m_casting = false;
    bool m_startInFlight = false;
    bool m_pausedForCast = false;
    bool m_wasPlayingBeforeCast = false;
    quint64 m_sessionGen = 0;
    QList<quint64> m_pendingStatusGens;

    QString m_selectedUdn;
    QString m_prepareId;
    QString m_deviceName;
    QString m_notice;
    QString m_errorCode;
    QString m_capabilityReason;
    QString m_capabilityMessage;
    QString m_transport;
    QString m_pendingAfterStop;
    QString m_pendingSwitchUdn;
    QString m_queueAction;
    bool m_queueAdvance = false;
    bool m_queueStart = false;
    bool m_suppressNextStartToast = false;
    bool m_armedStart = false;
    QVariantMap m_armedTrack;
    QString m_armedStreamUrl;
    QString m_armedContentType;
    qint64 m_armedDurationMs = 0;

    qint64 m_capturedMs = 0;
    qint64 m_positionMs = 0;
    qint64 m_durationMs = 0;
    QVariantList m_devices;
};
