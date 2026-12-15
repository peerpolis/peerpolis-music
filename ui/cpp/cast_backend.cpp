#include "cast_backend.h"

#include "core_bridge.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QUrl>
#include <QVariantMap>

Q_LOGGING_CATEGORY(lcPeerPolisCast, "peerpolis.cast")

namespace {

QVariantMap mapValue(const QVariant& data) {
    if (data.canConvert<QVariantMap>()) {
        const QVariantMap map = data.toMap();
        if (!map.isEmpty()) {
            return map;
        }
    }
    if (data.canConvert<QJsonObject>()) {
        return data.toJsonObject().toVariantMap();
    }
    return {};
}

QString stringValue(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toString();
}

qint64 longValue(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toLongLong();
}

bool boolValue(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toBool();
}

QVariantList listValue(const QVariantMap& map, const char* key) {
    return map.value(QString::fromLatin1(key)).toList();
}

} // namespace

UnavailableCastBackend::UnavailableCastBackend(Kind kind, QString reason, QString hint, QObject* parent)
    : CastBackend(parent)
    , m_kind(kind)
    , m_reason(std::move(reason))
    , m_hint(std::move(hint)) {}

QVariantMap UnavailableCastBackend::status() const {
    QVariantMap out;
    out.insert(QStringLiteral("supported"), false);
    out.insert(QStringLiteral("reason"), QStringLiteral("platform_unavailable"));
    out.insert(QStringLiteral("message"), m_reason);
    return out;
}

GoCastBackend::GoCastBackend(CoreBridge* bridge, QObject* parent)
    : CastBackend(parent)
    , m_bridge(bridge) {
    if (m_bridge != nullptr) {
        connect(m_bridge, &CoreBridge::callCompleted, this, &GoCastBackend::onCallCompleted);
        connect(m_bridge, &CoreBridge::coreEvent, this, &GoCastBackend::onCoreEvent);
    }
}

bool GoCastBackend::available() const {
    const QVariantMap capability = m_status.value(QStringLiteral("capability")).toMap();
    return boolValue(capability, "supported");
}

QString GoCastBackend::unavailableReason() const {
    const QVariantMap capability = m_status.value(QStringLiteral("capability")).toMap();
    return stringValue(capability, "message");
}

QString GoCastBackend::unavailableHint() const {
    return QStringLiteral("Casting uses the peerpolisd LAN media server. It stays off until you enable it.");
}

void GoCastBackend::refreshStatus() {
    if (m_bridge == nullptr) {
        return;
    }
    m_bridge->callAsyncParams(QStringLiteral("cast.status"), {});
}

void GoCastBackend::discover() {
    if (m_bridge == nullptr) {
        emit discoveryFailed(QStringLiteral("not_connected"), QStringLiteral("Connect to PeerPolis Core to cast."));
        return;
    }
    m_bridge->callAsyncParams(QStringLiteral("cast.discover"), {});
}

void GoCastBackend::prepare(const QVariantMap& track) {
    if (m_bridge == nullptr) {
        emit prepareFailed(QStringLiteral("not_connected"), QStringLiteral("Connect to PeerPolis Core to cast."));
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("device_udn"), track.value(QStringLiteral("device_udn")));
    QVariantMap trackPayload;
    trackPayload.insert(QStringLiteral("title"), track.value(QStringLiteral("title")));
    trackPayload.insert(QStringLiteral("artist_name"), track.value(QStringLiteral("artist_name")));
    trackPayload.insert(QStringLiteral("album_title"), track.value(QStringLiteral("album_title")));
    trackPayload.insert(QStringLiteral("album_artist"), track.value(QStringLiteral("album_artist")));
    if (const int trackNum = track.value(QStringLiteral("track_number")).toInt(); trackNum > 0) {
        trackPayload.insert(QStringLiteral("track_number"), trackNum);
    }
    QString coverPath = track.value(QStringLiteral("cover_path")).toString().trimmed();
    if (coverPath.startsWith(QStringLiteral("file://"), Qt::CaseInsensitive)) {
        coverPath = QUrl(coverPath).toLocalFile();
    }
    if (!coverPath.isEmpty()) {
        trackPayload.insert(QStringLiteral("cover_path"), coverPath);
    }
    trackPayload.insert(QStringLiteral("codec"), track.value(QStringLiteral("codec")));
    trackPayload.insert(QStringLiteral("duration_ms"), track.value(QStringLiteral("duration_ms")));
    trackPayload.insert(QStringLiteral("track_key"), track.value(QStringLiteral("track_key")));
    trackPayload.insert(QStringLiteral("recording_mbid"), track.value(QStringLiteral("recording_mbid")));
    trackPayload.insert(QStringLiteral("candidate_id"), track.value(QStringLiteral("candidate_id")));
    trackPayload.insert(QStringLiteral("content_id"), track.value(QStringLiteral("content_id")));
    trackPayload.insert(QStringLiteral("pieces_root"), track.value(QStringLiteral("pieces_root")));
    trackPayload.insert(QStringLiteral("stream_url"), track.value(QStringLiteral("stream_url")));
    trackPayload.insert(QStringLiteral("content_type"), track.value(QStringLiteral("content_type")));
    params.insert(QStringLiteral("track"), trackPayload);
    m_bridge->callAsyncParams(QStringLiteral("cast.prepare"), params);
}

void GoCastBackend::connectDevice(const QString& deviceUdn) {
    if (m_bridge == nullptr) {
        emit connectFailed(QStringLiteral("not_connected"),
                           QStringLiteral("Connect to PeerPolis Core to cast."));
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("device_udn"), deviceUdn);
    m_bridge->callAsyncParams(QStringLiteral("cast.connect"), params);
}

void GoCastBackend::start(const QString& prepareId, const QString& deviceUdn, qint64 positionMs,
                            bool localPaused) {
    if (m_bridge == nullptr) {
        emit startFailed(QStringLiteral("not_connected"),
                         QStringLiteral("Connect to PeerPolis Core to cast."), positionMs);
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("prepare_id"), prepareId);
    params.insert(QStringLiteral("device_udn"), deviceUdn);
    params.insert(QStringLiteral("position_ms"), QVariant::fromValue(positionMs));
    params.insert(QStringLiteral("local_paused"), localPaused);
    m_bridge->callAsyncParams(QStringLiteral("cast.start"), params);
}

void GoCastBackend::stop(const QString& reason) {
    if (m_bridge == nullptr) {
        emit stopFinished(0);
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("reason"), reason);
    m_bridge->callAsyncParams(QStringLiteral("cast.stop"), params);
}

void GoCastBackend::transport(const QString& action, qint64 positionMs) {
    if (m_bridge == nullptr) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("action"), action);
    params.insert(QStringLiteral("position_ms"), QVariant::fromValue(positionMs));
    m_bridge->callAsyncParams(QStringLiteral("cast.transport"), params);
}

void GoCastBackend::forgetLastDevice() {
    if (m_bridge == nullptr) {
        return;
    }
    m_bridge->callAsyncParams(QStringLiteral("cast.forget"), {});
}

void GoCastBackend::failForMethod(const QString& method, const QString& code, const QString& message) {
    if (method == QLatin1String("cast.discover")) {
        emit discoveryFailed(code, message);
    } else if (method == QLatin1String("cast.connect")) {
        emit connectFailed(code, message);
    } else if (method == QLatin1String("cast.prepare")) {
        emit prepareFailed(code, message);
    } else if (method == QLatin1String("cast.start")) {
        emit startFailed(code, message, 0);
    } else if (method == QLatin1String("cast.transport")) {
        qCWarning(lcPeerPolisCast) << "cast.transport RPC failed:" << code << message;
        emit transportFailed(code, message);
    }
}

void GoCastBackend::onCallCompleted(const QString&, const QString& method, bool ok,
                                      const QVariant& data, const QString& error) {
    const QVariantMap payload = mapValue(data);
    if (!ok) {
        failForMethod(method, QStringLiteral("core_error"), error);
        return;
    }
    if (method == QLatin1String("cast.status")) {
        m_status = payload;
        emit statusChanged(m_status);
        return;
    }
    if (method == QLatin1String("cast.discover")) {
        const QString code = stringValue(payload, "error_code");
        if (!code.isEmpty()) {
            emit discoveryFailed(code, stringValue(payload, "message"));
        }
        const QVariantList devices = listValue(payload, "devices");
        emit devicesChanged(devices);
        return;
    }
    if (method == QLatin1String("cast.connect")) {
        if (!boolValue(payload, "connected")) {
            emit connectFailed(stringValue(payload, "code"), stringValue(payload, "message"));
            return;
        }
        emit connected(stringValue(payload, "device_name"));
        return;
    }
    if (method == QLatin1String("cast.prepare")) {
        if (!boolValue(payload, "castable")) {
            emit prepareFailed(stringValue(payload, "reason"), stringValue(payload, "message"));
            return;
        }
        emit prepared(stringValue(payload, "prepare_id"), stringValue(payload, "title"),
                      longValue(payload, "duration_ms"));
        return;
    }
    if (method == QLatin1String("cast.start")) {
        if (!boolValue(payload, "started")) {
            emit startFailed(stringValue(payload, "code"), stringValue(payload, "message"),
                             longValue(payload, "fallback_position_ms"));
            return;
        }
        emit started(stringValue(payload, "device_name"), longValue(payload, "position_ms"),
                     longValue(payload, "duration_ms"), stringValue(payload, "transport"));
        return;
    }
    if (method == QLatin1String("cast.transport")) {
        if (boolValue(payload, "ok")) {
            emit transportChanged(stringValue(payload, "transport"), longValue(payload, "position_ms"));
        } else {
            const QString code = stringValue(payload, "code");
            const QString message = stringValue(payload, "message");
            qCWarning(lcPeerPolisCast) << "cast.transport rejected:" << code << message;
            emit transportFailed(code, message);
        }
        return;
    }
    if (method == QLatin1String("cast.stop")) {
        emit stopFinished(longValue(payload, "last_position_ms"));
        return;
    }
}

void GoCastBackend::onCoreEvent(const QString& eventType, const QString& payloadJson) {
    const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
    if (eventType == QLatin1String("cast.devices")) {
        if (doc.isObject()) {
            emit devicesChanged(doc.object().value(QStringLiteral("devices")).toArray().toVariantList());
        }
        return;
    }
    if (eventType != QLatin1String("cast.state") || !doc.isObject()) {
        return;
    }
    emit castStateChanged(doc.object().toVariantMap());
}
