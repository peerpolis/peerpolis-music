#include "notifier.h"

#include <QDateTime>
#include <QCryptographicHash>
#include <QTimer>
#include <QVariantMap>

#ifdef PEERPOLIS_HAS_DBUS
#include <QDBusConnection>
#include <QDBusConnectionInterface>
#include <QDBusMessage>
#endif

namespace {

constexpr int kDedupeCap = 256;
constexpr qint64 kDownloadGlobalMs = 10000;
constexpr qint64 kFailureGlobalMs = 60000;
constexpr qint64 kPlaybackWindowMs = 5 * 60 * 1000;
constexpr qint64 kPlaybackHourMs = 60 * 60 * 1000;
constexpr int kPlaybackPerHour = 3;
constexpr qint64 kUpdateMinMs = 30 * 60 * 1000;

void trimDedupe(QHash<QString, qint64>& seen)
{
    while (seen.size() > kDedupeCap) {
        auto it = seen.begin();
        seen.erase(it);
    }
}

} // namespace

DBusNotificationBackend::DBusNotificationBackend() = default;
DBusNotificationBackend::~DBusNotificationBackend() = default;

QString DBusNotificationBackend::name() const
{
    return QStringLiteral("dbus");
}

bool DBusNotificationBackend::available() const
{
#ifdef PEERPOLIS_HAS_DBUS
    const QDBusConnection bus = QDBusConnection::sessionBus();
    if (!bus.isConnected()) {
        return false;
    }
    const QDBusConnectionInterface* iface = bus.interface();
    return iface != nullptr && iface->isServiceRegistered(QStringLiteral("org.freedesktop.Notifications"));
#else
    return false;
#endif
}

void DBusNotificationBackend::show(const QString& summary, const QString& body, const QString&)
{
#ifdef PEERPOLIS_HAS_DBUS
    QDBusMessage msg = QDBusMessage::createMethodCall(
        QStringLiteral("org.freedesktop.Notifications"),
        QStringLiteral("/org/freedesktop/Notifications"),
        QStringLiteral("org.freedesktop.Notifications"),
        QStringLiteral("Notify"));
    QVariantMap hints;
    hints.insert(QStringLiteral("desktop-entry"), QStringLiteral("org.peerpolis.music"));
    msg << QStringLiteral("PeerPolis Music")
        << 0u
        << QStringLiteral("org.peerpolis.music")
        << summary
        << body
        << QStringList()
        << hints
        << 8000;
    QDBusConnection::sessionBus().call(msg, QDBus::NoBlock);
#else
    Q_UNUSED(summary);
    Q_UNUSED(body);
#endif
}

class Notifier::PendingTimer : public QTimer {
public:
    using QTimer::QTimer;
};

Notifier::Notifier(QObject* parent)
    : QObject(parent)
    , m_now([]() { return QDateTime::currentMSecsSinceEpoch(); })
{
    m_pendingTimer = new PendingTimer(this);
    m_pendingTimer->setSingleShot(true);
    connect(m_pendingTimer, &QTimer::timeout, this, &Notifier::flushPendingDownloads);
}

void Notifier::setBackend(std::unique_ptr<NotificationBackend> backend)
{
    m_backend = std::move(backend);
}

void Notifier::setTrayFallback(std::function<void(const QString&, const QString&)> fallback)
{
    m_trayFallback = std::move(fallback);
}

void Notifier::applySettings(const QVariantMap& desktop)
{
    if (desktop.contains(QStringLiteral("notifications_enabled"))) {
        m_enabled = desktop.value(QStringLiteral("notifications_enabled")).toBool();
    }
    if (desktop.contains(QStringLiteral("notify_downloads"))) {
        m_downloads = desktop.value(QStringLiteral("notify_downloads")).toBool();
    }
    if (desktop.contains(QStringLiteral("notify_playback_errors"))) {
        m_errors = desktop.value(QStringLiteral("notify_playback_errors")).toBool();
    }
    if (desktop.contains(QStringLiteral("notify_update_available"))) {
        m_updates = desktop.value(QStringLiteral("notify_update_available")).toBool();
    }
    if (desktop.contains(QStringLiteral("notifications_include_titles"))) {
        m_titles = desktop.value(QStringLiteral("notifications_include_titles")).toBool();
    }
}

void Notifier::setWindowActive(bool active)
{
    m_windowActive = active;
}

bool Notifier::allowed(Event event) const
{
    if (!m_enabled || m_windowActive) {
        return false;
    }
    switch (event) {
    case Event::DownloadFinished:
    case Event::DownloadFailed:
        return m_downloads;
    case Event::PlaybackError:
        return m_errors;
    case Event::UpdateAvailable:
        return m_updates;
    }
    return false;
}

qint64 Notifier::nowMs() const
{
    return m_now ? m_now() : QDateTime::currentMSecsSinceEpoch();
}

QString Notifier::scopeKey(const QVariantMap& scope)
{
    QString raw = scope.value(QStringLiteral("scope_key")).toString();
    if (raw.trimmed().isEmpty()) {
        raw = scope.value(QStringLiteral("info_hash")).toString();
    }
    if (raw.trimmed().isEmpty()) {
        raw = scope.value(QStringLiteral("title")).toString() + QLatin1Char('|')
            + scope.value(QStringLiteral("album")).toString();
    }
    const QByteArray hash = QCryptographicHash::hash(raw.trimmed().toUtf8(), QCryptographicHash::Sha256).toHex();
    return QString::fromLatin1(hash.left(16));
}

QString Notifier::scopeTitle(const QVariantMap& scope)
{
    for (const char* key : {"title", "album", "name"}) {
        const QString value = scope.value(QLatin1String(key)).toString().trimmed();
        if (!value.isEmpty()) {
            return value.left(120);
        }
    }
    return {};
}

QString Notifier::pendingDownloadTitle() const
{
    return m_pendingTitle;
}

void Notifier::notifyDownloadFinished(const QVariantMap& scope)
{
    if (!allowed(Event::DownloadFinished)) {
        return;
    }
    const QString key = QStringLiteral("dl:done:") + scopeKey(scope);
    if (m_seen.contains(key)) {
        return;
    }
    m_seen.insert(key, nowMs());
    trimDedupe(m_seen);
    ++m_pendingDownloads;
    if (m_pendingDownloads == 1) {
        m_pendingTitle = m_titles ? scopeTitle(scope) : QString();
        m_pendingTimer->start(m_aggregationMs);
    }
}

void Notifier::flushPendingDownloads()
{
    if (m_pendingDownloads <= 0) {
        return;
    }
    const int count = m_pendingDownloads;
    const QString title = m_pendingTitle;
    m_pendingDownloads = 0;
    m_pendingTitle.clear();
    m_pendingTimer->stop();

    const qint64 now = nowMs();
    if (m_lastDownloadMs >= 0 && now - m_lastDownloadMs < kDownloadGlobalMs) {
        return;
    }
    m_lastDownloadMs = now;

    QString summary;
    QString body;
    if (count == 1) {
        summary = tr("Download finished");
        body = (m_titles && !title.isEmpty()) ? tr("Downloaded — %1.").arg(title)
                                              : tr("Your music is ready to play offline.");
    } else {
        summary = tr("%1 downloads finished").arg(count);
        body = tr("Your downloads are ready to play offline.");
    }
    show(summary, body, QStringLiteral("downloads"));
}

void Notifier::notifyDownloadFailed(const QVariantMap& scope)
{
    if (!allowed(Event::DownloadFailed)) {
        return;
    }
    const QString key = QStringLiteral("dl:fail:") + scopeKey(scope);
    if (m_seen.contains(key)) {
        return;
    }
    const qint64 now = nowMs();
    if (m_lastFailureMs >= 0 && now - m_lastFailureMs < kFailureGlobalMs) {
        m_seen.insert(key, now);
        return;
    }
    m_seen.insert(key, now);
    trimDedupe(m_seen);
    m_lastFailureMs = now;
    const QString title = m_titles ? scopeTitle(scope) : QString();
    const QString body = title.isEmpty() ? tr("Open Transfers to retry.")
                                         : tr("Could not download %1.").arg(title);
    show(tr("Download failed"), body, key);
}

void Notifier::notifyPlaybackError()
{
    if (!allowed(Event::PlaybackError)) {
        return;
    }
    const qint64 now = nowMs();
    if (m_seen.contains(QStringLiteral("playback:error"))
        && m_lastPlaybackErrorMs >= 0 && now - m_lastPlaybackErrorMs < kPlaybackWindowMs) {
        return;
    }
    if (m_playbackErrorWindowStartMs == 0 || now - m_playbackErrorWindowStartMs >= kPlaybackHourMs) {
        m_playbackErrorWindowStartMs = now;
        m_playbackErrorsThisHour = 0;
    }
    if (m_playbackErrorsThisHour >= kPlaybackPerHour) {
        return;
    }
    ++m_playbackErrorsThisHour;
    m_lastPlaybackErrorMs = now;
    m_seen.insert(QStringLiteral("playback:error"), now);
    trimDedupe(m_seen);
    show(tr("Playback stopped"), tr("Open PeerPolis Music for details."), QStringLiteral("playback:error"));
}

void Notifier::notifyCloseToTray()
{
    if (!m_enabled || m_windowActive || m_seen.contains(QStringLiteral("tray:hint"))) {
        return;
    }
    m_seen.insert(QStringLiteral("tray:hint"), nowMs());
    trimDedupe(m_seen);
    show(tr("Still playing in the tray"), tr("PeerPolis Music keeps playing. Use the tray icon to reopen it."), QStringLiteral("tray:hint"));
}

void Notifier::notifyUpdateAvailable(const QString& version, bool verified)
{
    if (!allowed(Event::UpdateAvailable) || version.trimmed().isEmpty()) {
        return;
    }
    const QString key = QStringLiteral("update:") + version.trimmed();
    if (m_seen.contains(key)) {
        return;
    }
    const qint64 now = nowMs();
    if (m_lastUpdateMs >= 0 && now - m_lastUpdateMs < kUpdateMinMs) {
        return;
    }
    m_seen.insert(key, now);
    trimDedupe(m_seen);
    m_lastUpdateMs = now;
    const QString body = verified
        ? tr("PeerPolis Music %1 is available.").arg(version.trimmed())
        : tr("PeerPolis Music %1 is available (unverified).").arg(version.trimmed());
    show(tr("Update available"), body, key);
}

void Notifier::show(const QString& summary, const QString& body, const QString& dedupeKey)
{
    if (m_backend && m_backend->available()) {
        m_backend->show(summary, body, dedupeKey);
        return;
    }
    if (m_trayFallback) {
        m_trayFallback(summary, body);
    }
}

QString Notifier::backendName() const
{
    if (m_backend && m_backend->available()) {
        return m_backend->name();
    }
    if (m_trayFallback) {
        return QStringLiteral("tray");
    }
    return QStringLiteral("none");
}

bool Notifier::available() const
{
    return backendName() != QStringLiteral("none");
}

void Notifier::resetForTesting()
{
    m_seen.clear();
    m_lastDownloadMs = -1;
    m_lastFailureMs = -1;
    m_lastPlaybackErrorMs = -1;
    m_lastUpdateMs = -1;
    m_playbackErrorsThisHour = 0;
    m_playbackErrorWindowStartMs = 0;
    m_pendingDownloads = 0;
    m_pendingTitle.clear();
    m_pendingTimer->stop();
    m_windowActive = false;
    m_enabled = true;
    m_downloads = true;
    m_errors = true;
    m_updates = true;
    m_titles = false;
}
