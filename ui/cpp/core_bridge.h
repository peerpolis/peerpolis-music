#pragma once

#include <QObject>
#include <QString>
#include <QThreadPool>
#include <QUrl>
#include <QVariant>
#include <QVariantMap>

#include <atomic>

class CoreBridge : public QObject {
    Q_OBJECT

    Q_PROPERTY(bool coreConnected READ coreConnected NOTIFY coreConnectedChanged)
    Q_PROPERTY(QString coreVersion READ coreVersion NOTIFY coreVersionChanged)
    Q_PROPERTY(QString goVersion READ goVersion NOTIFY goVersionChanged)
    Q_PROPERTY(QString lastPingStatus READ lastPingStatus NOTIFY lastPingStatusChanged)
    Q_PROPERTY(QString lastEventSummary READ lastEventSummary NOTIFY lastEventSummaryChanged)
    Q_PROPERTY(QString lastError READ lastError NOTIFY lastErrorChanged)

    Q_PROPERTY(bool daemonConnected READ daemonConnected NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonState READ daemonState NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonAddr READ daemonAddr NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonVersion READ daemonVersion NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonUserId READ daemonUserId NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonNodePeerId READ daemonNodePeerId NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonDeviceName READ daemonDeviceName NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonStreamBaseUrl READ daemonStreamBaseUrl NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonError READ daemonError NOTIFY daemonStatusChanged)
    Q_PROPERTY(int daemonGroupCount READ daemonGroupCount NOTIFY daemonStatusChanged)
    Q_PROPERTY(int daemonActiveSwarms READ daemonActiveSwarms NOTIFY daemonStatusChanged)

public:
    explicit CoreBridge(QObject* parent = nullptr);
    ~CoreBridge() override;

    CoreBridge(const CoreBridge&) = delete;
    CoreBridge& operator=(const CoreBridge&) = delete;

    bool start(const QString& configJson = QStringLiteral("{}"));
    void stop();

    bool coreConnected() const { return m_coreConnected; }
    QString coreVersion() const { return m_coreVersion; }
    QString goVersion() const { return m_goVersion; }
    QString lastPingStatus() const { return m_lastPingStatus; }
    QString lastEventSummary() const { return m_lastEventSummary; }
    QString lastError() const { return m_lastError; }

    bool daemonConnected() const { return m_daemonConnected; }
    QString daemonState() const { return m_daemonState; }
    QString daemonAddr() const { return m_daemonAddr; }
    QString daemonVersion() const { return m_daemonVersion; }
    QString daemonUserId() const { return m_daemonUserId; }
    QString daemonNodePeerId() const { return m_daemonNodePeerId; }
    QString daemonDeviceName() const { return m_daemonDeviceName; }
    QString daemonStreamBaseUrl() const { return m_daemonStreamBaseUrl; }
    QString daemonError() const { return m_daemonError; }
    int daemonGroupCount() const { return m_daemonGroupCount; }
    int daemonActiveSwarms() const { return m_daemonActiveSwarms; }

    Q_INVOKABLE QString callAsync(const QString& method, const QString& reqJson = QStringLiteral("{}"));
    Q_INVOKABLE QString callAsyncParams(const QString& method, const QVariantMap& params = QVariantMap());
    Q_INVOKABLE void ping(bool emitEvent = true);
    Q_INVOKABLE void fetchVersion();
    Q_INVOKABLE void fetchDaemonStatus();
    Q_INVOKABLE void reconnectDaemon(const QString& grpcAddr = QString(), const QString& streamBaseOverride = QString());
    Q_INVOKABLE QUrl toFileUrl(const QString& localPath) const;
    Q_INVOKABLE QString toLocalPath(const QUrl& url) const;
    Q_INVOKABLE bool copyToClipboard(const QString& text) const;
    Q_INVOKABLE void clearClipboard() const;
    Q_INVOKABLE QString formatDurationMs(qint64 ms) const;
    Q_INVOKABLE QString formatBytes(qint64 bytes) const;
    Q_INVOKABLE QString formatUnixTimestamp(qint64 unixSeconds) const;

signals:
    void callFinished(const QString& requestId, const QString& method, const QString& responseJson);
    void callCompleted(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error);
    void coreEvent(const QString& eventType, const QString& payloadJson);

    void coreConnectedChanged();
    void coreVersionChanged();
    void goVersionChanged();
    void lastPingStatusChanged();
    void lastEventSummaryChanged();
    void lastErrorChanged();
    void daemonStatusChanged();

private:
    static void onGoEventCallback(const char* eventType, const char* payloadJson, void* userData);

    void handleCallResult(const QString& requestId, const QString& method, const QString& responseJson);
    void handleCoreEvent(const QString& eventType, const QString& payloadJson);
    void applyDaemonStatusObject(const QJsonObject& obj);

    void setCoreConnected(bool connected);
    void setCoreVersion(const QString& version);
    void setGoVersion(const QString& goVersion);
    void setLastPingStatus(const QString& status);
    void setLastEventSummary(const QString& summary);
    void setLastError(const QString& error);

    QThreadPool m_workerPool;
    std::atomic<bool> m_started{false};
    std::atomic<quint64> m_nextRequestId{1};

    bool m_coreConnected{false};
    QString m_coreVersion{QStringLiteral("unknown")};
    QString m_goVersion{QStringLiteral("unknown")};
    QString m_lastPingStatus{QStringLiteral("Waiting for Go core...")};
    QString m_lastEventSummary{QStringLiteral("No push events received yet")};
    QString m_lastError;

    bool m_daemonConnected{false};
    QString m_daemonState{QStringLiteral("disconnected")};
    QString m_daemonAddr;
    QString m_daemonVersion;
    QString m_daemonUserId;
    QString m_daemonNodePeerId;
    QString m_daemonDeviceName;
    QString m_daemonStreamBaseUrl;
    QString m_daemonError;
    int m_daemonGroupCount{0};
    int m_daemonActiveSwarms{0};
};
