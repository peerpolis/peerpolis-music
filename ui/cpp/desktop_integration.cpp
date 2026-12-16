#include "desktop_integration.h"

#include "audio_controller.h"
#include "core_bridge.h"
#include "crash_handler.h"
#include "notifier.h"
#include "tray_controller.h"
#include "update_checker.h"

#include <QCoreApplication>
#include <QDesktopServices>
#include <QFile>
#include <QSysInfo>
#include <QUrl>
#include <QVariantMap>

DesktopIntegration::DesktopIntegration(CoreBridge* bridge, AudioController* audio, QObject* parent)
    : QObject(parent)
    , m_bridge(bridge)
    , m_audio(audio)
    , m_notifier(std::make_unique<Notifier>(this))
    , m_updateChecker(std::make_unique<UpdateChecker>(this))
    , m_crashHandler(std::make_unique<CrashHandler>(this))
{
#ifdef PEERPOLIS_HAS_DBUS
    m_notifier->setBackend(std::make_unique<DBusNotificationBackend>());
#else
    m_notifier->setBackend(std::make_unique<NullNotificationBackend>());
#endif

    m_updateChecker->setRpc([this](const QString& method, const QVariantMap& params) {
        if (m_bridge == nullptr) {
            return QString();
        }
        return m_bridge->callAsyncParams(method, params);
    });
    if (m_bridge != nullptr) {
        connect(m_bridge, &CoreBridge::callCompleted, this,
                [this](const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error) {
                    m_updateChecker->handleReply(requestId, method, ok, data, error);
                });
    }
    connect(m_updateChecker.get(), &UpdateChecker::changed, this, &DesktopIntegration::refreshUpdateState);
    connect(m_updateChecker.get(), &UpdateChecker::updateAvailable, this,
            [this](const QString& version, bool verified) {
                m_notifier->notifyUpdateAvailable(version, verified);
            });
    connect(m_crashHandler.get(), &CrashHandler::reportStateChanged, this, &DesktopIntegration::crashStateChanged);
}

DesktopIntegration::~DesktopIntegration() = default;

void DesktopIntegration::attachTrayPresenter(std::unique_ptr<TrayPresenter> presenter)
{
    m_trayPresenter = std::move(presenter);
    if (m_trayPresenter != nullptr) {
        m_notifier->setTrayFallback([this](const QString& summary, const QString& body) {
            if (m_trayPresenter != nullptr && m_trayPresenter->available()) {
                m_trayPresenter->showMessage(summary, body);
            }
        });
    }
    m_tray = std::make_unique<TrayController>(m_audio, this);
    m_tray->setCastController(m_cast);
    m_tray->setPresenter(m_trayPresenter.get());
    connect(m_tray.get(), &TrayController::showMainWindowRequested, this, &DesktopIntegration::showMainWindowRequested);
    connect(m_tray.get(), &TrayController::toggleMiniPlayerRequested, this, &DesktopIntegration::toggleMiniPlayerRequested);
    connect(m_tray.get(), &TrayController::quitRequested, this, &DesktopIntegration::quitRequested);
    emit trayStateChanged();
    emit notificationsStateChanged();
}

void DesktopIntegration::setCastController(CastController* cast)
{
    m_cast = cast;
    if (m_tray != nullptr) {
        m_tray->setCastController(cast);
    }
}

bool DesktopIntegration::trayAvailable() const
{
    return m_tray != nullptr && m_tray->available();
}

bool DesktopIntegration::closeToTray() const
{
    return m_trayEnabled && m_closeToTraySetting && trayAvailable();
}

bool DesktopIntegration::notificationsAvailable() const
{
    return m_notifier->available();
}

QString DesktopIntegration::notificationBackend() const
{
    return m_notifier->backendName();
}

bool DesktopIntegration::crashReportsEnabled() const
{
    return m_crashHandler->enabled();
}

bool DesktopIntegration::crashReportAvailable() const
{
    return m_crashHandler->reportAvailable();
}

QString DesktopIntegration::crashReportSummary() const
{
    return m_crashHandler->reportSummary();
}

QString DesktopIntegration::updateState() const
{
    return m_updateChecker->state();
}

QString DesktopIntegration::updateReason() const
{
    return m_updateChecker->reason();
}

QString DesktopIntegration::updateCurrentVersion() const
{
    return m_updateChecker->currentVersion();
}

QString DesktopIntegration::updateLatestVersion() const
{
    return m_updateChecker->latestVersion();
}

QString DesktopIntegration::updateSignatureStatus() const
{
    return m_updateChecker->signatureStatus();
}

QString DesktopIntegration::updateDownloadUrl() const
{
    return m_updateChecker->downloadUrl();
}

QString DesktopIntegration::updateMessage() const
{
    return m_updateChecker->message();
}

bool DesktopIntegration::updateCheckEnabled() const
{
    return m_updateChecker->checkEnabled();
}

QString DesktopIntegration::updateChannel() const
{
    return m_updateChecker->channel();
}

QString DesktopIntegration::qtVersion() const
{
    return QString::fromLatin1(qVersion());
}

QString DesktopIntegration::clientPlatform() const
{
    return QSysInfo::prettyProductName();
}

QString DesktopIntegration::sessionType() const
{
    const QString value = qEnvironmentVariable("XDG_SESSION_TYPE").trimmed();
    return value.isEmpty() ? QStringLiteral("unknown") : value;
}

QString DesktopIntegration::desktopName() const
{
    const QString value = qEnvironmentVariable("XDG_CURRENT_DESKTOP").trimmed();
    return value.isEmpty() ? QStringLiteral("unknown") : value;
}

QString DesktopIntegration::packageKind() const
{
    if (!qEnvironmentVariable("APPIMAGE").trimmed().isEmpty()) {
        return QStringLiteral("appimage");
    }
    if (QFile::exists(QStringLiteral("/.flatpak-info"))) {
        return QStringLiteral("flatpak");
    }
    return QStringLiteral("system");
}

void DesktopIntegration::applyDesktopSettings(const QVariantMap& desktop)
{
    if (desktop.contains(QStringLiteral("tray_enabled"))) {
        m_trayEnabled = desktop.value(QStringLiteral("tray_enabled")).toBool();
    }
    if (desktop.contains(QStringLiteral("close_to_tray"))) {
        m_closeToTraySetting = desktop.value(QStringLiteral("close_to_tray")).toBool();
    }
    if (desktop.contains(QStringLiteral("notifications_enabled"))) {
        m_notificationsEnabled = desktop.value(QStringLiteral("notifications_enabled")).toBool();
    }
    if (desktop.contains(QStringLiteral("crash_reports_enabled"))) {
        m_crashReportsEnabled = desktop.value(QStringLiteral("crash_reports_enabled")).toBool();
    }
    m_notifier->applySettings(desktop);
    if (desktop.contains(QStringLiteral("update_channel"))) {
        m_updateChecker->setChannel(desktop.value(QStringLiteral("update_channel")).toString());
    }
    if (desktop.contains(QStringLiteral("update_check_enabled"))) {
        m_updateChecker->setCheckEnabled(desktop.value(QStringLiteral("update_check_enabled")).toBool());
    }
    m_crashHandler->refresh();
    emit settingsChanged();
    emit trayStateChanged();
    emit notificationsStateChanged();
    emit crashStateChanged();
}

void DesktopIntegration::setWindowActive(bool active)
{
    m_notifier->setWindowActive(active);
}

void DesktopIntegration::notifyDownloadFinished(const QVariantMap& scope)
{
    m_notifier->notifyDownloadFinished(scope);
}

void DesktopIntegration::notifyDownloadFailed(const QVariantMap& scope)
{
    m_notifier->notifyDownloadFailed(scope);
}

void DesktopIntegration::notifyPlaybackError()
{
    m_notifier->notifyPlaybackError();
}

void DesktopIntegration::notifyCloseToTrayHint()
{
    m_notifier->notifyCloseToTray();
}

void DesktopIntegration::checkForUpdates(bool force)
{
    m_updateChecker->check(force);
    refreshUpdateState();
}

void DesktopIntegration::openDownloadPage()
{
    const QString url = m_updateChecker->downloadUrl();
    if (!UpdateChecker::isAllowedDownloadUrl(url)) {
        return;
    }
    const QUrl parsed(url);
    if (m_dismissedVersion == m_updateChecker->latestVersion()
        && !m_updateChecker->latestVersion().isEmpty()) {
        // Still allowed: dismissal suppresses notifications, not the page.
    }
    QDesktopServices::openUrl(parsed);
}

void DesktopIntegration::dismissUpdateVersion(const QString& version)
{
    m_dismissedVersion = version.trimmed();
    emit settingsChanged();
}

void DesktopIntegration::refreshCrashState()
{
    m_crashHandler->refresh();
    emit crashStateChanged();
}

QString DesktopIntegration::previewCrashReport() const
{
    return m_crashHandler->previewReport();
}

bool DesktopIntegration::saveCrashReport(const QString& path)
{
    return m_crashHandler->saveReport(path);
}

void DesktopIntegration::discardCrashReport()
{
    m_crashHandler->discardReport();
    emit crashStateChanged();
}

void DesktopIntegration::requestQuit()
{
    emit quitRequested();
}

void DesktopIntegration::requestQuitNow()
{
    QCoreApplication::quit();
}

void DesktopIntegration::markCloseToTrayHintShown()
{
    m_hintShown = true;
    emit settingsChanged();
}

void DesktopIntegration::refreshUpdateState()
{
    emit updateStateChanged();
    emit settingsChanged();
}
