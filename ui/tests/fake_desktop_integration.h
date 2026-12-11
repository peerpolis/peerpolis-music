#pragma once

#include <QObject>
#include <QString>
#include <QVariantMap>

// UI Milestone 68 deterministic double for the QML-facing DesktopIntegration
// context property. It records calls and exposes settable state; it never
// touches a tray, a notification daemon or the file system.
class FakeDesktopIntegration : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool trayAvailable MEMBER trayAvailable NOTIFY trayStateChanged)
    Q_PROPERTY(bool trayEnabled MEMBER trayEnabled NOTIFY settingsChanged)
    Q_PROPERTY(bool closeToTray MEMBER closeToTray NOTIFY settingsChanged)
    Q_PROPERTY(bool notificationsAvailable MEMBER notificationsAvailable NOTIFY notificationsStateChanged)
    Q_PROPERTY(QString notificationBackend MEMBER notificationBackend NOTIFY notificationsStateChanged)
    Q_PROPERTY(bool crashReportsEnabled MEMBER crashReportsEnabled NOTIFY crashStateChanged)
    Q_PROPERTY(bool crashReportAvailable MEMBER crashReportAvailable NOTIFY crashStateChanged)
    Q_PROPERTY(QString crashReportSummary MEMBER crashReportSummary NOTIFY crashStateChanged)
    Q_PROPERTY(QString updateState MEMBER updateState NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateReason MEMBER updateReason NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateCurrentVersion MEMBER updateCurrentVersion NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateLatestVersion MEMBER updateLatestVersion NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateSignatureStatus MEMBER updateSignatureStatus NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateDownloadUrl MEMBER updateDownloadUrl NOTIFY updateStateChanged)
    Q_PROPERTY(QString updateMessage MEMBER updateMessage NOTIFY updateStateChanged)
    Q_PROPERTY(bool updateCheckEnabled MEMBER updateCheckEnabled NOTIFY settingsChanged)
    Q_PROPERTY(QString updateChannel MEMBER updateChannel NOTIFY settingsChanged)
    Q_PROPERTY(QString qtVersion MEMBER qtVersion CONSTANT)
    Q_PROPERTY(QString clientPlatform MEMBER clientPlatform CONSTANT)
    Q_PROPERTY(QString sessionType MEMBER sessionType CONSTANT)
    Q_PROPERTY(QString desktopName MEMBER desktopName CONSTANT)
    Q_PROPERTY(QString packageKind MEMBER packageKind CONSTANT)

public:
    explicit FakeDesktopIntegration(QObject* parent = nullptr) : QObject(parent) {}

    Q_INVOKABLE void applyDesktopSettings(const QVariantMap& desktop) {
        lastSettings = desktop;
        ++applySettingsCalls;
        if (desktop.contains(QStringLiteral("close_to_tray"))) {
            closeToTray = desktop.value(QStringLiteral("close_to_tray")).toBool();
        }
        emit settingsChanged();
    }
    Q_INVOKABLE void setWindowActive(bool active) { windowActive = active; ++windowActiveCalls; }
    Q_INVOKABLE void notifyDownloadFinished(const QVariantMap& scope) { ++downloadFinishedCalls; lastScope = scope; }
    Q_INVOKABLE void notifyDownloadFailed(const QVariantMap& scope) { ++downloadFailedCalls; lastScope = scope; }
    Q_INVOKABLE void notifyPlaybackError() { ++playbackErrorCalls; }
    Q_INVOKABLE void notifyCloseToTrayHint() { ++closeToTrayHintCalls; }
    Q_INVOKABLE void checkForUpdates(bool force = false) { ++checkCalls; lastForce = force; }
    Q_INVOKABLE void openDownloadPage() { ++openDownloadPageCalls; }
    Q_INVOKABLE void dismissUpdateVersion(const QString& version) { lastDismissedVersion = version; }
    Q_INVOKABLE void refreshCrashState() { ++refreshCrashCalls; }
    Q_INVOKABLE QString previewCrashReport() const { return crashReportText; }
    Q_INVOKABLE bool saveCrashReport(const QString& path) { lastCrashSavePath = path; return saveCrashResult; }
    Q_INVOKABLE void discardCrashReport() { ++discardCrashCalls; crashReportAvailable = false; emit crashStateChanged(); }
    Q_INVOKABLE void requestQuitNow() { ++quitCalls; }
    Q_INVOKABLE void markCloseToTrayHintShown() { ++hintShownCalls; }

    bool trayAvailable = false;
    bool trayEnabled = true;
    bool closeToTray = false;
    bool notificationsAvailable = true;
    QString notificationBackend = QStringLiteral("fake");
    bool crashReportsEnabled = false;
    bool crashReportAvailable = false;
    QString crashReportSummary;
    QString updateState = QStringLiteral("not_checked");
    QString updateReason;
    QString updateCurrentVersion = QStringLiteral("0.78.0");
    QString updateLatestVersion;
    QString updateSignatureStatus;
    QString updateDownloadUrl;
    QString updateMessage;
    bool updateCheckEnabled = false;
    QString updateChannel = QStringLiteral("stable");
    QString qtVersion = QStringLiteral("6.8.3");
    QString clientPlatform = QStringLiteral("Linux");
    QString sessionType = QStringLiteral("wayland");
    QString desktopName = QStringLiteral("GNOME");
    QString packageKind = QStringLiteral("system");

    int applySettingsCalls = 0;
    int windowActiveCalls = 0;
    bool windowActive = false;
    int downloadFinishedCalls = 0;
    int downloadFailedCalls = 0;
    int playbackErrorCalls = 0;
    int closeToTrayHintCalls = 0;
    int checkCalls = 0;
    bool lastForce = false;
    int openDownloadPageCalls = 0;
    int refreshCrashCalls = 0;
    int discardCrashCalls = 0;
    int quitCalls = 0;
    int hintShownCalls = 0;
    QString lastDismissedVersion;
    QString lastCrashSavePath;
    QString crashReportText;
    bool saveCrashResult = true;
    QVariantMap lastSettings;
    QVariantMap lastScope;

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
};
