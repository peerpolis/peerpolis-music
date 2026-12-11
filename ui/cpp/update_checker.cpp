#include "update_checker.h"

#include <QUrl>

UpdateChecker::UpdateChecker(QObject* parent)
    : QObject(parent)
{
}

void UpdateChecker::setChannel(const QString& channel)
{
    const QString next = channel.compare(QStringLiteral("beta"), Qt::CaseInsensitive) == 0
        ? QStringLiteral("beta") : QStringLiteral("stable");
    if (m_channel == next) {
        return;
    }
    m_channel = next;
    emit changed();
}

void UpdateChecker::setCheckEnabled(bool enabled)
{
    if (m_checkEnabled == enabled) {
        return;
    }
    m_checkEnabled = enabled;
    emit changed();
}

void UpdateChecker::check(bool force)
{
    if (!inFlight()) {
        m_requestId = QStringLiteral("pending");
        m_state = QStringLiteral("checking");
        m_reason.clear();
        emit changed();
    }
    if (!m_rpc) {
        m_requestId.clear();
        m_state = QStringLiteral("check_failed");
        m_reason = QStringLiteral("offline");
        emit changed();
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("channel"), m_channel);
    params.insert(QStringLiteral("force"), force);
    const QString id = m_rpc(QStringLiteral("update.check"), params);
    if (id.isEmpty()) {
        m_requestId.clear();
        m_state = QStringLiteral("check_failed");
        m_reason = QStringLiteral("offline");
        emit changed();
        return;
    }
    m_requestId = id;
}

void UpdateChecker::handleReply(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error)
{
    if (method != QStringLiteral("update.check") || requestId.isEmpty() || requestId != m_requestId) {
        return;
    }
    m_requestId.clear();
    Q_UNUSED(error);
    if (!ok) {
        m_state = QStringLiteral("check_failed");
        m_reason = QStringLiteral("offline");
        m_downloadUrl.clear();
        m_latestVersion.clear();
        emit changed();
        return;
    }
    applyMap(data.toMap());
}

void UpdateChecker::applyMap(const QVariantMap& data)
{
    const QString previousVersion = m_latestVersion;
    const bool previousVerified = m_signatureStatus == QStringLiteral("verified");

    m_state = data.value(QStringLiteral("state")).toString().trimmed();
    if (m_state.isEmpty()) {
        m_state = QStringLiteral("check_failed");
    }
    m_reason = data.value(QStringLiteral("reason")).toString();
    m_currentVersion = data.value(QStringLiteral("current_version")).toString();
    m_latestVersion = data.value(QStringLiteral("latest_version")).toString();
    m_signatureStatus = data.value(QStringLiteral("signature_status")).toString();
    m_downloadUrl = data.value(QStringLiteral("download_page_url")).toString();
    m_message = data.value(QStringLiteral("message")).toString();
    const QString responseChannel = data.value(QStringLiteral("channel")).toString();
    if (!responseChannel.isEmpty()) {
        m_channel = responseChannel == QStringLiteral("beta") ? QStringLiteral("beta") : QStringLiteral("stable");
    }
    if (m_state == QStringLiteral("check_failed")) {
        m_downloadUrl.clear();
    }
    emit changed();
    const bool verified = m_signatureStatus == QStringLiteral("verified");
    if ((m_state == QStringLiteral("update_available") || m_state == QStringLiteral("unverified"))
        && !m_latestVersion.isEmpty()
        && (m_latestVersion != previousVersion || verified != previousVerified)) {
        emit updateAvailable(m_latestVersion, verified);
    }
}

bool UpdateChecker::isAllowedDownloadUrl(const QString& url)
{
    const QUrl parsed(url);
    return parsed.isValid()
        && parsed.scheme() == QStringLiteral("https")
        && parsed.host() == QStringLiteral("github.com")
        && parsed.path().startsWith(QStringLiteral("/peerpolis/peerpolis-music/releases/tag/v"));
}

void UpdateChecker::resetForTesting()
{
    m_requestId.clear();
    m_state = QStringLiteral("not_checked");
    m_reason.clear();
    m_latestVersion.clear();
    m_signatureStatus.clear();
    m_downloadUrl.clear();
    m_message.clear();
    m_currentVersion.clear();
}
