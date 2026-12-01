#include "core_bridge.h"

#include "libmusiccore.h"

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

void CoreBridge::ping(bool emitEvent) {
    const QString payload = emitEvent
        ? QStringLiteral(R"({"message":"qt-shell","emit_event":true})")
        : QStringLiteral(R"({"message":"qt-shell","emit_event":false})");
    callAsync(QStringLiteral("core.ping"), payload);
}

void CoreBridge::fetchVersion() {
    callAsync(QStringLiteral("core.version"), QStringLiteral("{}"));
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

    if (!ok) {
        const QString err = obj.value(QStringLiteral("error")).toString(QStringLiteral("Unknown Go core error"));
        setLastError(err);
        if (method == QStringLiteral("core.ping")) {
            setLastPingStatus(QStringLiteral("Ping failed: %1").arg(err));
        }
    } else {
        setLastError(QString());
        const QJsonObject data = obj.value(QStringLiteral("data")).toObject();

        if (method == QStringLiteral("core.version")) {
            setCoreVersion(data.value(QStringLiteral("version")).toString(m_coreVersion));
            setGoVersion(data.value(QStringLiteral("go_version")).toString(m_goVersion));
        } else if (method == QStringLiteral("core.ping")) {
            const qint64 uptimeMs = static_cast<qint64>(data.value(QStringLiteral("uptime_ms")).toDouble(0));
            const QString version = data.value(QStringLiteral("version")).toString(m_coreVersion);
            setCoreVersion(version);
            setLastPingStatus(QStringLiteral("PONG • %1 • uptime %2 ms").arg(version).arg(uptimeMs));
        }
    }

    emit callFinished(requestId, method, responseJson);
}

void CoreBridge::handleCoreEvent(const QString& eventType, const QString& payloadJson) {
    setLastEventSummary(QStringLiteral("%1 • %2").arg(eventType, payloadJson));
    emit coreEvent(eventType, payloadJson);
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
