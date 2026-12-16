#pragma once

#include <QObject>
#include <QString>
#include <QVariantMap>

#include <functional>
#include <memory>

class AudioController;
class CastController;
class CoreBridge;
class CrashHandler;
class Notifier;
class TrayController;
class TrayPresenter;
class UpdateChecker;

// UI Milestone 68: the single QML-facing desktop integration object.
//
// It aggregates the tray, the notification policy, the update-check
// presentation state and the local crash handler. QML uses it through the
// "desktopIntegration" context property; tests inject a fake with the same
// property/invokable surface. No transport logic lives here.

class DesktopIntegration : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool trayAvailable READ trayAvailable NOTIFY trayStateChanged)
    Q_PROPERTY(bool trayEnabled READ trayEnabled NOTIFY settingsChanged)
    Q_PROPERTY(bool closeToTray READ closeToTray NOTIFY settingsChanged)
    Q_PROPERTY(bool notificationsAvailable READ notificationsAvailable NOTIFY notificationsStateChanged)
    Q_PROPERTY(QString notificationBackend READ notificationBackend NOTIFY notificationsStateChanged)
    Q_PROPERTY(bool crashReportsEnabled READ crashReportsEnabled NOTIFY crashStateChanged)
    Q_PROPERTY(bool crashReportAvailable READ crashReportAvailable NOTIFY crashStateChanged)
    Q_PROPERTY(QString crashReportSummary READ crashReportSummary NOTIFY crashStateChanged)
    Q_PROPERTY(QString updateState READ updateState NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateReason READ updateReason NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateCurrentVersion READ updateCurrentVersion NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateLatestVersion READ updateLatestVersion NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateSignatureStatus READ updateSignatureStatus NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateDownloadUrl READ updateDownloadUrl NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateMessage READ updateMessage NOTIFY updateStateChanged)
    Q_PROPERTY(bool updateCheckEnabled READ updateCheckEnabled NOTIFY settingsChanged)
    Q_PROPERTY(QString updateChannel READ updateChannel NOTIFY settingsChanged)
    Q_PROPERTY(QString qtVersion READ qtVersion CONSTANT)
    Q_PROPERTY(QString clientPlatform READ clientPlatform CONSTANT)
    Q_PROPERTY(QString sessionType READ sessionType CONSTANT)
    Q_PROPERTY(QString desktopName READ desktopName CONSTANT)
    Q_PROPERTY(QString packageKind READ packageKind CONSTANT)

public:
    DesktopIntegration(CoreBridge* bridge, AudioController* audio, QObject* parent = nullptr);
    ~DesktopIntegration() override;

    void attachTrayPresenter(std::unique_ptr<TrayPresenter> presenter);
    void setCastController(CastController* cast);

    bool trayAvailable() const;
    bool trayEnabled() const { return m_trayEnabled; }
    bool closeToTray() const;
    bool notificationsAvailable() const;
    QString notificationBackend() const;
    bool crashReportsEnabled() const;
    bool crashReportAvailable() const;
    QString crashReportSummary() const;
    QString updateState() const;
    QString updateReason() const;
    QString updateCurrentVersion() const;
    QString updateLatestVersion() const;
    QString updateSignatureStatus() const;
    QString updateDownloadUrl() const;
    QString updateMessage() const;
    bool updateCheckEnabled() const;
    QString updateChannel() const;
    QString qtVersion() const;
    QString clientPlatform() const;
    QString sessionType() const;
    QString desktopName() const;
    QString packageKind() const;

    Q_INVOKABLE void applyDesktopSettings(const QVariantMap& desktop);
    Q_INVOKABLE void setWindowActive(bool active);
    Q_INVOKABLE void notifyDownloadFinished(const QVariantMap& scope);
    Q_INVOKABLE void notifyDownloadFailed(const QVariantMap& scope);
    Q_INVOKABLE void notifyPlaybackError();
    Q_INVOKABLE void notifyCloseToTrayHint();
    Q_INVOKABLE void checkForUpdates(bool force = false);
    Q_INVOKABLE void openDownloadPage();
    Q_INVOKABLE void dismissUpdateVersion(const QString& version);
    Q_INVOKABLE void refreshCrashState();
    Q_INVOKABLE QString previewCrashReport() const;
    Q_INVOKABLE bool saveCrashReport(const QString& path);
    Q_INVOKABLE void discardCrashReport();
    Q_INVOKABLE void requestQuit();
    Q_INVOKABLE void requestQuitNow();
    Q_INVOKABLE void markCloseToTrayHintShown();

signals:
    void showMainWindowRequested();
    void toggleMiniPlayerRequested();
    void quitRequested();
    void updateStateChanged();
    void crashStateChanged();
    void notificationsStateChanged();
    void trayStateChanged();
    void settingsChanged();
    void closeToTrayHintRequested();

private:
    void refreshUpdateState();

    CoreBridge* m_bridge{nullptr};
    AudioController* m_audio{nullptr};
    CastController* m_cast{nullptr};
    std::unique_ptr<TrayPresenter> m_trayPresenter;
    std::unique_ptr<TrayController> m_tray;
    std::unique_ptr<Notifier> m_notifier;
    std::unique_ptr<UpdateChecker> m_updateChecker;
    std::unique_ptr<CrashHandler> m_crashHandler;

    bool m_trayEnabled{true};
    bool m_closeToTraySetting{true};
    bool m_notificationsEnabled{true};
    bool m_crashReportsEnabled{false};
    bool m_hintShown{false};
    QString m_dismissedVersion;
};
