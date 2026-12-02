#include "core_bridge.h"

#include "json_list_model.h"
#include "libmusiccore.h"

#include <QClipboard>
#include <QDateTime>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMetaObject>

#include <memory>

namespace {

struct MusicCoreFreeDeleter {
    void operator()(char* ptr) const noexcept {
        if (ptr != nullptr) {
            MusicCoreFree(ptr);
        }
    }
};

using MusicCoreStringPtr = std::unique_ptr<char, MusicCoreFreeDeleter>;

QString takeCoreString(char* raw) {
    MusicCoreStringPtr owned(raw);
    if (!owned) {
        return QStringLiteral(R"({"ok":false,"error":"null response from libmusiccore"})");
    }
    return QString::fromUtf8(owned.get());
}

} // namespace

CoreBridge::CoreBridge(QObject* parent)
    : QObject(parent) {
    m_workerPool.setMaxThreadCount(4);
}

CoreBridge::~CoreBridge() {
    stop();
}

bool CoreBridge::start(const QString& configJson) {
    if (m_started.load(std::memory_order_acquire)) {
        return true;
    }

    const QByteArray cfgUtf8 = configJson.toUtf8();
    const QString responseJson = takeCoreString(
        MusicCoreStart(cfgUtf8.constData(), &CoreBridge::onGoEventCallback, this)
    );

    const QJsonDocument doc = QJsonDocument::fromJson(responseJson.toUtf8());
    const QJsonObject obj = doc.object();
    if (!obj.value(QStringLiteral("ok")).toBool(false)) {
        const QString err = obj.value(QStringLiteral("error")).toString(QStringLiteral("Failed to start Go core"));
        setLastError(err);
        setCoreConnected(false);
        return false;
    }

    m_started.store(true, std::memory_order_release);
    const QJsonObject data = obj.value(QStringLiteral("data")).toObject();
    setCoreVersion(data.value(QStringLiteral("version")).toString(QStringLiteral("unknown")));
    setGoVersion(data.value(QStringLiteral("go_version")).toString(QStringLiteral("unknown")));
    setLastError(QString());
    setCoreConnected(true);
    return true;
}

void CoreBridge::stop() {
    const bool wasStarted = m_started.exchange(false, std::memory_order_acq_rel);
    m_workerPool.waitForDone();
    if (wasStarted) {
        MusicCoreStop();
    }
    setCoreConnected(false);
}

QString CoreBridge::callAsync(const QString& method, const QString& reqJson) {
    const QString requestId = QString::number(m_nextRequestId.fetch_add(1, std::memory_order_relaxed));

    if (!m_started.load(std::memory_order_acquire)) {
        const QString errJson = QStringLiteral(R"({"ok":false,"error":"core is not started"})");
        QMetaObject::invokeMethod(
            this,
            [this, requestId, method, errJson]() {
                handleCallResult(requestId, method, errJson);
            },
            Qt::QueuedConnection
        );
        return requestId;
    }

    m_workerPool.start([this, requestId, method, reqJson]() {
        const QByteArray methodUtf8 = method.toUtf8();
        const QByteArray reqUtf8 = reqJson.toUtf8();
        const QString responseJson = takeCoreString(
            MusicCoreCall(methodUtf8.constData(), reqUtf8.constData())
        );

        QMetaObject::invokeMethod(
            this,
            [this, requestId, method, responseJson]() {
                handleCallResult(requestId, method, responseJson);
            },
            Qt::QueuedConnection
        );
    });

    return requestId;
}

QString CoreBridge::callAsyncParams(const QString& method, const QVariantMap& params) {
    const QJsonDocument doc(QJsonObject::fromVariantMap(params));
    return callAsync(method, QString::fromUtf8(doc.toJson(QJsonDocument::Compact)));
}

void CoreBridge::ping(bool emitEvent) {
    const QString payload = emitEvent
        ? QStringLiteral(R"({"message":"qt-shell","emit_event":true})")
        : QStringLiteral(R"({"message":"qt-shell","emit_event":false})");
    callAsync(QStringLiteral("core.ping"), payload);
}

void CoreBridge::fetchVersion() {
    callAsync(QStringLiteral("core.version"), QStringLiteral("{}"));
}

void CoreBridge::fetchDaemonStatus() {
    callAsync(QStringLiteral("daemon.status"), QStringLiteral("{}"));
}

void CoreBridge::reconnectDaemon(const QString& grpcAddr, const QString& streamBaseOverride) {
    QVariantMap params;
    if (!grpcAddr.isNull()) {
        params.insert(QStringLiteral("grpc_addr"), grpcAddr.trimmed());
    }
    if (!streamBaseOverride.isNull()) {
        params.insert(QStringLiteral("stream_base_url_override"), streamBaseOverride.trimmed());
    }
    callAsyncParams(QStringLiteral("daemon.reconnect"), params);
}

QUrl CoreBridge::toFileUrl(const QString& localPath) const {
    if (localPath.isEmpty()) {
        return {};
    }
    if (localPath.startsWith(QStringLiteral("file://")) || localPath.startsWith(QStringLiteral("qrc:/"))) {
        return QUrl(localPath);
    }
    return QUrl::fromLocalFile(localPath);
}

QString CoreBridge::toLocalPath(const QUrl& url) const {
    if (url.isEmpty()) {
        return {};
    }
    if (url.isLocalFile()) {
        return url.toLocalFile();
    }
    return url.toString();
}

bool CoreBridge::copyToClipboard(const QString& text) const {
    QClipboard* cb = QGuiApplication::clipboard();
    if (cb == nullptr) {
        return false;
    }
    cb->setText(text);
    return true;
}

void CoreBridge::clearClipboard() const {
    QClipboard* cb = QGuiApplication::clipboard();
    if (cb != nullptr) {
        cb->clear();
    }
}

QString CoreBridge::formatDurationMs(qint64 ms) const {
    return JsonListModel::formatDurationMs(ms);
}

QString CoreBridge::formatBytes(qint64 bytes) const {
    if (bytes <= 0) {
        return QStringLiteral("0 B");
    }
    constexpr double kKiB = 1024.0;
    constexpr double kMiB = kKiB * 1024.0;
    constexpr double kGiB = kMiB * 1024.0;
    const double val = static_cast<double>(bytes);
    if (val >= kGiB) {
        return QStringLiteral("%1 GiB").arg(val / kGiB, 0, 'f', 2);
    }
    if (val >= kMiB) {
        return QStringLiteral("%1 MiB").arg(val / kMiB, 0, 'f', 1);
    }
    if (val >= kKiB) {
        return QStringLiteral("%1 KiB").arg(val / kKiB, 0, 'f', 1);
    }
    return QStringLiteral("%1 B").arg(bytes);
}

QString CoreBridge::formatUnixTimestamp(qint64 unixSeconds) const {
    if (unixSeconds <= 0) {
        return QStringLiteral("Never");
    }
    const QDateTime dt = QDateTime::fromSecsSinceEpoch(unixSeconds).toLocalTime();
    if (!dt.isValid()) {
        return QStringLiteral("Unknown");
    }
    return dt.toString(QStringLiteral("yyyy-MM-dd HH:mm"));
}

void CoreBridge::onGoEventCallback(const char* eventType, const char* payloadJson, void* userData) {
    if (userData == nullptr) {
        return;
    }

    // Copy C strings immediately before returning to Go so pointers are never retained.
    const QString eventTypeCopy = eventType != nullptr ? QString::fromUtf8(eventType) : QString();
    const QString payloadCopy = payloadJson != nullptr ? QString::fromUtf8(payloadJson) : QStringLiteral("{}");

    auto* self = static_cast<CoreBridge*>(userData);
    QMetaObject::invokeMethod(
        self,
        [self, eventTypeCopy, payloadCopy]() {
            self->handleCoreEvent(eventTypeCopy, payloadCopy);
        },
        Qt::QueuedConnection
    );
}

void CoreBridge::handleCallResult(const QString& requestId, const QString& method, const QString& responseJson) {
    const QJsonDocument doc = QJsonDocument::fromJson(responseJson.toUtf8());
    const QJsonObject obj = doc.object();
    const bool ok = obj.value(QStringLiteral("ok")).toBool(false);
    QVariant parsedData;
    QString errMsg;

    if (!ok) {
        errMsg = obj.value(QStringLiteral("error")).toString(QStringLiteral("Unknown Go core error"));
        setLastError(errMsg);
        if (method == QStringLiteral("core.ping")) {
            setLastPingStatus(QStringLiteral("Ping failed: %1").arg(errMsg));
        }
    } else {
        setLastError(QString());
        const QJsonValue dataVal = obj.value(QStringLiteral("data"));
        parsedData = dataVal.toVariant();
        const QJsonObject data = dataVal.toObject();

        if (method == QStringLiteral("core.version")) {
            setCoreVersion(data.value(QStringLiteral("version")).toString(m_coreVersion));
            setGoVersion(data.value(QStringLiteral("go_version")).toString(m_goVersion));
        } else if (method == QStringLiteral("core.ping")) {
            const qint64 uptimeMs = static_cast<qint64>(data.value(QStringLiteral("uptime_ms")).toDouble(0));
            const QString version = data.value(QStringLiteral("version")).toString(m_coreVersion);
            setCoreVersion(version);
            setLastPingStatus(QStringLiteral("PONG • %1 • uptime %2 ms").arg(version).arg(uptimeMs));
        } else if (method == QStringLiteral("daemon.status") || method == QStringLiteral("daemon.reconnect")) {
            applyDaemonStatusObject(data);
        }
    }

    emit callFinished(requestId, method, responseJson);
    emit callCompleted(requestId, method, ok, parsedData, errMsg);
}

void CoreBridge::handleCoreEvent(const QString& eventType, const QString& payloadJson) {
    setLastEventSummary(QStringLiteral("%1 • %2").arg(eventType, payloadJson));
    if (eventType == QStringLiteral("daemon.status")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            applyDaemonStatusObject(doc.object());
        }
    }
    emit coreEvent(eventType, payloadJson);
}

void CoreBridge::applyDaemonStatusObject(const QJsonObject& obj) {
    const bool nextConnected = obj.value(QStringLiteral("connected")).toBool(false);
    const QString nextState = obj.value(QStringLiteral("state")).toString(QStringLiteral("disconnected"));
    const QString nextAddr = obj.value(QStringLiteral("grpc_addr")).toString();
    const QString nextVersion = obj.value(QStringLiteral("version")).toString();
    const QString nextUserId = obj.value(QStringLiteral("user_id")).toString();
    const QString nextPeerId = obj.value(QStringLiteral("node_peer_id")).toString();
    const QString nextDeviceName = obj.value(QStringLiteral("device_name")).toString();
    const QString nextStreamBaseUrl = obj.value(QStringLiteral("http_stream_base_url")).toString();
    const QString nextErr = obj.value(QStringLiteral("last_error")).toString();
    const int nextGroups = obj.value(QStringLiteral("group_count")).toInt(0);
    const int nextSwarms = obj.value(QStringLiteral("active_private_swarms")).toInt(0)
        + obj.value(QStringLiteral("active_public_swarms")).toInt(0);

    if (m_daemonConnected == nextConnected &&
        m_daemonState == nextState &&
        m_daemonAddr == nextAddr &&
        m_daemonVersion == nextVersion &&
        m_daemonUserId == nextUserId &&
        m_daemonNodePeerId == nextPeerId &&
        m_daemonDeviceName == nextDeviceName &&
        m_daemonStreamBaseUrl == nextStreamBaseUrl &&
        m_daemonError == nextErr &&
        m_daemonGroupCount == nextGroups &&
        m_daemonActiveSwarms == nextSwarms) {
        return;
    }

    m_daemonConnected = nextConnected;
    m_daemonState = nextState;
    m_daemonAddr = nextAddr;
    m_daemonVersion = nextVersion;
    m_daemonUserId = nextUserId;
    m_daemonNodePeerId = nextPeerId;
    m_daemonDeviceName = nextDeviceName;
    m_daemonStreamBaseUrl = nextStreamBaseUrl;
    m_daemonError = nextErr;
    m_daemonGroupCount = nextGroups;
    m_daemonActiveSwarms = nextSwarms;
    emit daemonStatusChanged();
}

void CoreBridge::setCoreConnected(bool connected) {
    if (m_coreConnected == connected) {
        return;
    }
    m_coreConnected = connected;
    emit coreConnectedChanged();
}

void CoreBridge::setCoreVersion(const QString& version) {
    if (m_coreVersion == version) {
        return;
    }
    m_coreVersion = version;
    emit coreVersionChanged();
}

void CoreBridge::setGoVersion(const QString& goVersion) {
    if (m_goVersion == goVersion) {
        return;
    }
    m_goVersion = goVersion;
    emit goVersionChanged();
}

void CoreBridge::setLastPingStatus(const QString& status) {
    if (m_lastPingStatus == status) {
        return;
    }
    m_lastPingStatus = status;
    emit lastPingStatusChanged();
}

void CoreBridge::setLastEventSummary(const QString& summary) {
    if (m_lastEventSummary == summary) {
        return;
    }
    m_lastEventSummary = summary;
    emit lastEventSummaryChanged();
}

void CoreBridge::setLastError(const QString& error) {
    if (m_lastError == error) {
        return;
    }
    m_lastError = error;
    emit lastErrorChanged();
}
