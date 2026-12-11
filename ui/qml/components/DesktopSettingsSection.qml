import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: desktop integration policy. The card owns presentation only;
// SettingsView binds the persisted values and forwards changes to
// settings.update. Crash reporting asks for informed consent before enabling.
Rectangle {
    id: desktopSection
    objectName: "desktopSettingsSection"

    property bool trayAvailable: false
    property bool trayEnabled: true
    property bool closeToTray: true
    property bool notificationsEnabled: true
    property bool notifyDownloads: true
    property bool notifyPlaybackErrors: true
    property bool notifyUpdates: true
    property bool notificationTitles: false
    property bool crashReportsEnabled: false
    property bool crashReportAvailable: false
    property string crashReportSummary: ""
    property string notificationBackend: "none"

    signal settingChanged(string key, bool value)
    signal crashPreviewRequested()
    signal crashDeleteRequested()

    implicitHeight: desktopCol.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1

    function requestCrashToggle(enabled) {
        if (enabled) {
            crashConsentDialog.open()
        } else {
            desktopSection.settingChanged("crash_reports_enabled", false)
        }
    }

    ColumnLayout {
        id: desktopCol
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        Label {
            text: qsTr("Desktop integration")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Keep the music playing from the tray, receive one notification for actionable events, and control what stays on this computer.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: !desktopSection.trayAvailable
            text: qsTr("This desktop does not provide a system tray. Closing the window quits PeerPolis Music.")
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Switch {
            id: desktopTraySwitch
            objectName: "desktopTraySwitch"
            property string helpKey: "desktop.tray"
            Layout.fillWidth: true
            text: qsTr("Keep a tray icon")
            checked: desktopSection.trayEnabled
            enabled: desktopSection.trayAvailable
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("tray_enabled", checked)
        }

        Switch {
            id: desktopCloseToTraySwitch
            objectName: "desktopCloseToTraySwitch"
            property string helpKey: "desktop.close_to_tray"
            Layout.fillWidth: true
            text: qsTr("Closing the window keeps the music playing")
            checked: desktopSection.closeToTray
            enabled: desktopSection.trayAvailable && desktopSection.trayEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("close_to_tray", checked)
        }

        Rectangle {
            Layout.fillWidth: true
            height: 1
            color: Theme.borderSubtle
        }

        Label {
            text: qsTr("Notifications")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontMd
            font.bold: true
        }

        Label {
            Layout.fillWidth: true
            text: desktopSection.notificationBackend === "none"
                ? qsTr("Desktop notifications are unavailable in this session; in-app messages still appear.")
                : qsTr("Delivered by %1. Notifications never include file paths.").arg(desktopSection.notificationBackend)
            color: desktopSection.notificationBackend === "none" ? Theme.statusWarning : Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Switch {
            id: desktopNotificationsSwitch
            objectName: "desktopNotificationsSwitch"
            property string helpKey: "desktop.notifications"
            Layout.fillWidth: true
            text: qsTr("Desktop notifications")
            checked: desktopSection.notificationsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("notifications_enabled", checked)
        }

        Switch {
            id: desktopNotifyDownloadsSwitch
            objectName: "desktopNotifyDownloadsSwitch"
            property string helpKey: "desktop.notifications"
            Layout.fillWidth: true
            text: qsTr("Finished and failed downloads")
            checked: desktopSection.notifyDownloads
            enabled: desktopSection.notificationsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("notify_downloads", checked)
        }

        Switch {
            id: desktopNotifyPlaybackErrorsSwitch
            objectName: "desktopNotifyPlaybackErrorsSwitch"
            property string helpKey: "desktop.notifications"
            Layout.fillWidth: true
            text: qsTr("Playback errors that stop the music")
            checked: desktopSection.notifyPlaybackErrors
            enabled: desktopSection.notificationsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("notify_playback_errors", checked)
        }

        Switch {
            id: desktopNotifyUpdatesSwitch
            objectName: "desktopNotifyUpdatesSwitch"
            property string helpKey: "desktop.notifications"
            Layout.fillWidth: true
            text: qsTr("Update available")
            checked: desktopSection.notifyUpdates
            enabled: desktopSection.notificationsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("notify_update_available", checked)
        }

        Switch {
            id: desktopNotificationTitlesSwitch
            objectName: "desktopNotificationTitlesSwitch"
            property string helpKey: "desktop.notification_titles"
            Layout.fillWidth: true
            text: qsTr("Include album and track names")
            checked: desktopSection.notificationTitles
            enabled: desktopSection.notificationsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.settingChanged("notifications_include_titles", checked)
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Off by default: notifications then say only that a download finished. File paths are never included.")
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap
        }

        Rectangle {
            Layout.fillWidth: true
            height: 1
            color: Theme.borderSubtle
        }

        Label {
            text: qsTr("Crash reports")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontMd
            font.bold: true
        }

        Switch {
            id: desktopCrashReportSwitch
            objectName: "desktopCrashReportSwitch"
            property string helpKey: "desktop.crash_reports"
            Layout.fillWidth: true
            text: qsTr("Save a local crash report")
            checked: desktopSection.crashReportsEnabled
            Accessible.name: text
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            onToggled: desktopSection.requestCrashToggle(checked)
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Off by default. When on, a crash saves the last log lines and a best-effort stack trace on this computer. Nothing is uploaded.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        HelpText { Layout.fillWidth: true; helpKey: "desktop.tray" }
        HelpText { Layout.fillWidth: true; helpKey: "desktop.close_to_tray" }
        HelpText { Layout.fillWidth: true; helpKey: "desktop.notifications" }
        HelpText { Layout.fillWidth: true; helpKey: "desktop.notification_titles" }
        HelpText { Layout.fillWidth: true; helpKey: "desktop.crash_reports" }

        Rectangle {
            visible: desktopSection.crashReportAvailable
            Layout.fillWidth: true
            implicitHeight: crashBannerRow.implicitHeight + Theme.spaceMd
            radius: Theme.radiusSm
            color: Theme.tintColor(Theme.statusWarning, 0.14)
            border.color: Theme.statusWarning
            border.width: 1

            RowLayout {
                id: crashBannerRow
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: desktopSection.crashReportSummary
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Button {
                    objectName: "desktopCrashPreviewButton"
                    property string helpKey: "desktop.crash_reports"
                    text: qsTr("Preview")
                    Accessible.name: qsTr("Preview the crash report")
                    Accessible.description: SettingsHelp.describe(helpKey)
                    onClicked: desktopSection.crashPreviewRequested()
                    HoverToolTip { text: qsTr("Preview the crash report") }
                }

                Button {
                    objectName: "desktopCrashDeleteButton"
                    property string helpKey: "desktop.crash_reports"
                    text: qsTr("Delete")
                    Accessible.name: qsTr("Delete the crash report")
                    Accessible.description: SettingsHelp.describe(helpKey)
                    onClicked: desktopSection.crashDeleteRequested()
                    HoverToolTip { text: qsTr("Delete the crash report") }
                }
            }
        }
    }

    Dialog {
        id: crashConsentDialog
        objectName: "crashConsentDialog"
        title: qsTr("Enable local crash reports?")
        modal: true
        anchors.centerIn: Overlay.overlay
        standardButtons: Dialog.NoButton

        ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("If PeerPolis Music crashes, it will save the app version, Qt version, the last 100 log lines and a best-effort stack trace in this computer's app data folder.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }

            Label {
                Layout.fillWidth: true
                text: qsTr("Not collected: your identity, library, file paths, network traffic, environment variables, command line or usage statistics. Nothing is uploaded; you can preview, save or delete the report at any time.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.alignment: Qt.AlignRight
                spacing: Theme.spaceSm

                Button {
                    objectName: "desktopCrashConsentCancel"
                    property string helpKey: "desktop.crash_reports"
                    text: qsTr("Cancel")
                    Accessible.name: text
                    Accessible.description: SettingsHelp.describe(helpKey)
                    onClicked: crashConsentDialog.close()
                }

                Button {
                    objectName: "desktopCrashConsentEnable"
                    property string helpKey: "desktop.crash_reports"
                    text: qsTr("Enable")
                    Accessible.name: qsTr("Enable local crash reports")
                    Accessible.description: SettingsHelp.describe(helpKey)
                    onClicked: {
                        crashConsentDialog.close()
                        desktopSection.settingChanged("crash_reports_enabled", true)
                    }
                }
            }
        }
    }
}
