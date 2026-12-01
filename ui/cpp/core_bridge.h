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

    Q_INVOKABLE QString callAsync(const QString& method, const QString& reqJson = QStringLiteral("{}"));
    Q_INVOKABLE QString callAsyncParams(const QString& method, const QVariantMap& params = QVariantMap());
    Q_INVOKABLE void ping(bool emitEvent = true);
    Q_INVOKABLE void fetchVersion();
    Q_INVOKABLE QUrl toFileUrl(const QString& localPath) const;
    Q_INVOKABLE QString formatDurationMs(qint64 ms) const;
    Q_INVOKABLE QString formatBytes(qint64 bytes) const;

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

private:
    static void onGoEventCallback(const char* eventType, const char* payloadJson, void* userData);

    void handleCallResult(const QString& requestId, const QString& method, const QString& responseJson);
    void handleCoreEvent(const QString& eventType, const QString& payloadJson);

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
};
