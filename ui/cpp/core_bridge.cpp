#include "core_bridge.h"

#include "json_list_model.h"
#include "libmusiccore.h"
#include "offline_scope_store.h"

#include <QClipboard>
#include <QDateTime>
#include <QDesktopServices>
#include <QFileInfo>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMetaObject>
#include <QUrlQuery>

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

const QStringList& capabilityFeatureNames() {
    static const QStringList names{
        QStringLiteral("external_streams"),
        QStringLiteral("transfers"),
        QStringLiteral("debrid"),
        QStringLiteral("global_shares"),
        QStringLiteral("storage_config"),
        QStringLiteral("network_diagnostics"),
        QStringLiteral("debrid_source"),
        QStringLiteral("library"),
        QStringLiteral("archive"),
        QStringLiteral("youtube"),
        QStringLiteral("continuity"),
    };
    return names;
}

QVariantMap defaultDaemonCapabilities() {
    QVariantMap out;
    for (const QString& feature : capabilityFeatureNames()) {
        QVariantMap entry;
        entry.insert(QStringLiteral("supported"), false);
        entry.insert(QStringLiteral("message"), QString());
        out.insert(feature, entry);
    }
    out.insert(QStringLiteral("probed"), false);
    out.insert(QStringLiteral("daemon_version"), QString());
    return out;
}

QVariantMap defaultDaemonCapabilityMessages() {
    QVariantMap out;
    for (const QString& feature : capabilityFeatureNames()) {
        out.insert(feature, QString());
    }
    return out;
}

QVariantMap defaultDaemonCompatibility() {
    QVariantMap out;
    out.insert(QStringLiteral("state"), QStringLiteral("disconnected"));
    out.insert(QStringLiteral("daemon_version"), QString());
    out.insert(QStringLiteral("parsed_version"), QString());
    out.insert(QStringLiteral("legacy"), false);
    out.insert(QStringLiteral("missing_features"), QVariantList());
    out.insert(QStringLiteral("message"), QStringLiteral("Daemon disconnected."));
    return out;
}

QString takeCoreString(char* raw) {
    MusicCoreStringPtr owned(raw);
    if (!owned) {
        return QStringLiteral(R"({"ok":false,"error":"null response from libmusiccore"})");
    }
    return QString::fromUtf8(owned.get());
}

} // namespace

CoreBridge::CoreBridge(QObject* parent)
    : QObject(parent)
    , m_daemonCapabilities(defaultDaemonCapabilities())
    , m_daemonCapabilityMessages(defaultDaemonCapabilityMessages())
    , m_daemonCompatibility(defaultDaemonCompatibility()) {
    m_workerPool.setMaxThreadCount(4);
    m_logPool.setMaxThreadCount(1);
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
    setAbiVersion(data.value(QStringLiteral("abi_version")).toInt(m_abiVersion));
    setGoVersion(data.value(QStringLiteral("go_version")).toString(QStringLiteral("unknown")));
    if (data.contains(QStringLiteral("debug_mode")) || data.contains(QStringLiteral("debug_log_file"))) {
        QJsonObject dbg;
        dbg.insert(QStringLiteral("enabled"), data.value(QStringLiteral("debug_mode")).toBool(false));
        const QString logFile = data.value(QStringLiteral("debug_log_file")).toString();
        dbg.insert(QStringLiteral("log_file_path"), logFile);
        if (!logFile.isEmpty()) {
            dbg.insert(QStringLiteral("log_dir"), QFileInfo(logFile).absolutePath());
        }
        applyDebugStatusObject(dbg);
    }
    setLastError(QString());
    setCoreConnected(true);
    return true;
}

void CoreBridge::stop() {
    const bool wasStarted = m_started.exchange(false, std::memory_order_acq_rel);
    m_logPool.waitForDone();
    m_workerPool.waitForDone();
    if (wasStarted) {
        MusicCoreStop();
    }
    setCoreConnected(false);
    setLastErrorCode(QString());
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

QString CoreBridge::callBlockingParams(const QString& method, const QVariantMap& params) {
    if (!m_started.load(std::memory_order_acquire)) {
        return QStringLiteral(R"({"ok":false,"error":"core is not started"})");
    }
    const QJsonDocument doc(QJsonObject::fromVariantMap(params));
    const QByteArray methodUtf8 = method.toUtf8();
    const QByteArray reqUtf8 = doc.toJson(QJsonDocument::Compact);
    return takeCoreString(MusicCoreCall(methodUtf8.constData(), reqUtf8.constData()));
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

void CoreBridge::fetchDebugStatus() {
    callAsync(QStringLiteral("debug.status"), QStringLiteral("{}"));
}

void CoreBridge::setDebugMode(bool enabled) {
    QVariantMap params;
    params.insert(QStringLiteral("enabled"), enabled);
    params.insert(QStringLiteral("persist"), true);
    callAsyncParams(QStringLiteral("debug.setEnabled"), params);
}

void CoreBridge::appendClientLog(const QString& level, const QString& source, const QString& component, const QString& message) {
    if (!m_started.load(std::memory_order_acquire) || message.trimmed().isEmpty()) {
        return;
    }
    if (m_pendingLogCount.fetch_add(1, std::memory_order_relaxed) >= 64) {
        m_pendingLogCount.fetch_sub(1, std::memory_order_relaxed);
        return;
    }

    QJsonObject obj;
    obj.insert(QStringLiteral("level"), level);
    obj.insert(QStringLiteral("source"), source);
    obj.insert(QStringLiteral("component"), component);
    obj.insert(QStringLiteral("message"), message);
    const QByteArray payloadUtf8 = QJsonDocument(obj).toJson(QJsonDocument::Compact);

    m_logPool.start([this, payloadUtf8]() {
        struct PendingGuard {
            std::atomic<int>& counter;
            ~PendingGuard() { counter.fetch_sub(1, std::memory_order_relaxed); }
        } guard{m_pendingLogCount};

        if (!m_started.load(std::memory_order_acquire)) {
            return;
        }
        char* raw = MusicCoreCall("debug.appendClientLog", payloadUtf8.constData());
        if (raw != nullptr) {
            MusicCoreFree(raw);
        }
    });
}

bool CoreBridge::openLocalPath(const QString& localPath) const {
    const QString trimmed = localPath.trimmed();
    if (trimmed.isEmpty()) {
        return false;
    }
    return QDesktopServices::openUrl(QUrl::fromLocalFile(trimmed));
}

bool CoreBridge::openAuthUrl(const QString& authUrl) const {
    const QString trimmed = authUrl.trimmed();
    if (trimmed.isEmpty()) {
        return false;
    }
    const QUrl parsed(trimmed, QUrl::StrictMode);
    if (!parsed.isValid() || parsed.scheme() != QStringLiteral("https")) {
        return false;
    }
    if (parsed.host() != QStringLiteral("www.last.fm")) {
        return false;
    }
    // No userinfo, no fragment, no port, and no redirect tricks: only the two
    // documented Last.fm pages the scrobbling flow needs.
    if (!parsed.userInfo().isEmpty() || !parsed.fragment().isEmpty()) {
        return false;
    }
    if (parsed.port() != -1) {
        return false;
    }
    const QString path = parsed.path();
    if (path != QStringLiteral("/api/auth/") && path != QStringLiteral("/api/auth")) {
        if (path != QStringLiteral("/settings/applications")) {
            return false;
        }
        if (!parsed.query().isEmpty()) {
            return false;
        }
        return QDesktopServices::openUrl(parsed);
    }
    const QUrlQuery query(parsed);
    for (const auto& pair : query.queryItems(QUrl::FullyDecoded)) {
        if (pair.first != QStringLiteral("api_key") && pair.first != QStringLiteral("token")) {
            return false;
        }
    }
    // Never log the URL: it carries a single-use authorization token.
    return QDesktopServices::openUrl(parsed);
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
        setLastErrorCode(obj.value(QStringLiteral("code")).toString());
        if (method == QStringLiteral("core.ping")) {
            setLastPingStatus(QStringLiteral("Ping failed: %1").arg(errMsg));
        }
    } else {
        setLastError(QString());
        setLastErrorCode(QString());
        const QJsonValue dataVal = obj.value(QStringLiteral("data"));
        parsedData = dataVal.toVariant();
        const QJsonObject data = dataVal.toObject();

        if (method == QStringLiteral("core.version")) {
            setCoreVersion(data.value(QStringLiteral("version")).toString(m_coreVersion));
            setAbiVersion(data.value(QStringLiteral("abi_version")).toInt(m_abiVersion));
            setGoVersion(data.value(QStringLiteral("go_version")).toString(m_goVersion));
        } else if (method == QStringLiteral("core.ping")) {
            const qint64 uptimeMs = static_cast<qint64>(data.value(QStringLiteral("uptime_ms")).toDouble(0));
            const QString version = data.value(QStringLiteral("version")).toString(m_coreVersion);
            setCoreVersion(version);
            setLastPingStatus(QStringLiteral("PONG • %1 • uptime %2 ms").arg(version).arg(uptimeMs));
        } else if (method == QStringLiteral("daemon.status") || method == QStringLiteral("daemon.reconnect")) {
            applyDaemonStatusObject(data);
        } else if (method == QStringLiteral("transfers.summary")) {
            m_transferTelemetry = data.toVariantMap();
            emit transferTelemetryChanged();
            emit transfersUpdated(m_transferTelemetry);
        } else if (method == QStringLiteral("debug.status") || method == QStringLiteral("debug.setEnabled") || method == QStringLiteral("debug.clear")) {
            applyDebugStatusObject(data);
        }
    }

    emit callFinished(requestId, method, responseJson);
    emit callCompleted(requestId, method, ok, parsedData, errMsg);
}

void CoreBridge::handleCoreEvent(const QString& eventType, const QString& payloadJson) {
    if (eventType != QStringLiteral("debug.updated") &&
        eventType != QStringLiteral("transfers.updated") &&
        eventType != QStringLiteral("offline.progress") &&
        eventType != QStringLiteral("debrid.source.fill") &&
        eventType != QStringLiteral("debrid.source.updated") &&
        // UI M35: high-volume progressive events carry candidate/magnet data;
        // never copy them into the debug last-event summary.
        eventType != QStringLiteral("stream.resolve.progress") &&
        eventType != QStringLiteral("album.sources.progress")) {
        setLastEventSummary(QStringLiteral("%1 • %2").arg(eventType, payloadJson));
    }
    if (eventType == QStringLiteral("transfers.updated")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            const QVariantMap snapshot = doc.object().toVariantMap();
            m_transferTelemetry = snapshot;
            emit transferTelemetryChanged();
            emit transfersUpdated(snapshot);
        }
    } else if (eventType == QStringLiteral("offline.progress")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            const QVariantMap scope = doc.object().toVariantMap();
            const QString key = scope.value(QStringLiteral("scope_key")).toString();
            if (OfflineScopeStore::applyProgress(m_offlineScopes, scope)) {
                emit offlineScopesChanged();
                emit offlineScopeUpdated(key);
            }
        }
    } else if (eventType == QStringLiteral("offline.updated")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            if (OfflineScopeStore::applyUpdated(m_offlineScopes, doc.object().toVariantMap())) {
                emit offlineScopesChanged();
            }
        }
    }
    if (eventType == QStringLiteral("daemon.status")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            applyDaemonStatusObject(doc.object());
        }
    } else if (eventType == QStringLiteral("debug.updated")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            const QJsonObject root = doc.object();
            if (root.value(QStringLiteral("status")).isObject()) {
                applyDebugStatusObject(root.value(QStringLiteral("status")).toObject());
            } else {
                applyDebugStatusObject(root);
            }
        }
    }
    if (eventType == QStringLiteral("prefetch.updated")) {
        emit prefetchUpdated(payloadJson);
    }
    emit coreEvent(eventType, payloadJson);
}

void CoreBridge::applyDebugStatusObject(const QJsonObject& obj) {
    const bool nextEnabled = obj.value(QStringLiteral("enabled")).toBool(m_debugMode.load(std::memory_order_acquire));
    const QString nextPath = obj.contains(QStringLiteral("log_file_path"))
        ? obj.value(QStringLiteral("log_file_path")).toString()
        : m_debugLogFilePath;
    QString nextDir = obj.contains(QStringLiteral("log_dir"))
        ? obj.value(QStringLiteral("log_dir")).toString()
        : m_debugLogDir;
    if (nextDir.isEmpty() && !nextPath.isEmpty()) {
        nextDir = QFileInfo(nextPath).absolutePath();
    }
    const qint64 nextSize = obj.contains(QStringLiteral("log_file_size_bytes"))
        ? static_cast<qint64>(obj.value(QStringLiteral("log_file_size_bytes")).toDouble(0))
        : m_debugLogFileSizeBytes;

    const bool prevEnabled = m_debugMode.load(std::memory_order_acquire);
    if (prevEnabled == nextEnabled &&
        m_debugLogFilePath == nextPath &&
        m_debugLogDir == nextDir &&
        m_debugLogFileSizeBytes == nextSize) {
        return;
    }

    m_debugMode.store(nextEnabled, std::memory_order_release);
    m_debugLogFilePath = nextPath;
    m_debugLogDir = nextDir;
    m_debugLogFileSizeBytes = nextSize;
    emit debugStatusChanged();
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

    // UI Milestone 11: capabilities are probed at runtime by the daemon. Merge into the
    // constructor-initialized maps so QML never reads an undefined feature entry.
    QVariantMap nextCapabilities = m_daemonCapabilities;
    QVariantMap nextCapabilityMessages = m_daemonCapabilityMessages;
    if (obj.contains(QStringLiteral("capabilities"))) {
        const QJsonObject caps = obj.value(QStringLiteral("capabilities")).toObject();
        const QJsonObject features = caps.value(QStringLiteral("features")).toObject();
        const QJsonObject messages = obj.value(QStringLiteral("capability_messages")).toObject();
        for (const QString& feature : capabilityFeatureNames()) {
            QVariantMap entry = nextCapabilities.value(feature).toMap();
            entry.insert(QStringLiteral("supported"), features.value(feature).toBool(false));
            if (messages.contains(feature)) {
                const QString message = messages.value(feature).toString();
                entry.insert(QStringLiteral("message"), message);
                nextCapabilityMessages.insert(feature, message);
            } else if (!entry.contains(QStringLiteral("message"))) {
                entry.insert(QStringLiteral("message"), QString());
            }
            nextCapabilities.insert(feature, entry);
        }
        nextCapabilities.insert(QStringLiteral("probed"), caps.value(QStringLiteral("probed")).toBool(false));
        nextCapabilities.insert(QStringLiteral("daemon_version"), caps.value(QStringLiteral("daemon_version")).toString());
    }
    QVariantMap nextCompatibility = m_daemonCompatibility;
    if (obj.contains(QStringLiteral("compatibility")) && obj.value(QStringLiteral("compatibility")).isObject()) {
        const QJsonObject compat = obj.value(QStringLiteral("compatibility")).toObject();
        nextCompatibility = defaultDaemonCompatibility();
        nextCompatibility.insert(QStringLiteral("state"), compat.value(QStringLiteral("state")).toString(nextConnected ? QStringLiteral("unknown") : QStringLiteral("disconnected")));
        nextCompatibility.insert(QStringLiteral("daemon_version"), compat.value(QStringLiteral("daemon_version")).toString(nextVersion));
        nextCompatibility.insert(QStringLiteral("parsed_version"), compat.value(QStringLiteral("parsed_version")).toString());
        nextCompatibility.insert(QStringLiteral("legacy"), compat.value(QStringLiteral("legacy")).toBool(false));
        nextCompatibility.insert(QStringLiteral("missing_features"), compat.value(QStringLiteral("missing_features")).toVariant());
        nextCompatibility.insert(QStringLiteral("message"), compat.value(QStringLiteral("message")).toString());
    } else if (!nextConnected) {
        nextCompatibility = defaultDaemonCompatibility();
    }
    if (!nextConnected) {
        // Disconnected daemons must never leave a stale "supported" snapshot on screen.
        nextCapabilities.insert(QStringLiteral("probed"), false);
    }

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
        m_daemonActiveSwarms == nextSwarms &&
        m_daemonCapabilities == nextCapabilities &&
        m_daemonCapabilityMessages == nextCapabilityMessages &&
        m_daemonCompatibility == nextCompatibility) {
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
    m_daemonCapabilities = nextCapabilities;
    m_daemonCapabilityMessages = nextCapabilityMessages;
    m_daemonCompatibility = nextCompatibility;
    emit daemonStatusChanged();
}

void CoreBridge::setCoreConnected(bool connected) {
    if (m_coreConnected == connected) {
        return;
    }
    m_coreConnected = connected;
    if (!connected) {
        if (!m_transferTelemetry.isEmpty()) {
            m_transferTelemetry.clear();
            emit transferTelemetryChanged();
            emit transfersUpdated(m_transferTelemetry);
        }
        if (!m_offlineScopes.isEmpty()) {
            m_offlineScopes.clear();
            emit offlineScopesChanged();
        }
    }
    emit coreConnectedChanged();
}

void CoreBridge::setCoreVersion(const QString& version) {
    if (m_coreVersion == version) {
        return;
    }
    m_coreVersion = version;
    emit coreVersionChanged();
}

void CoreBridge::setAbiVersion(int abiVersion) {
    if (m_abiVersion == abiVersion) {
        return;
    }
    m_abiVersion = abiVersion;
    emit abiVersionChanged();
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

void CoreBridge::setLastErrorCode(const QString& code) {
    if (m_lastErrorCode == code) {
        return;
    }
    m_lastErrorCode = code;
    emit lastErrorChanged();
}
