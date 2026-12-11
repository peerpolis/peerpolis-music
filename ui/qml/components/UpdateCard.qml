import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: honest update status. The Go core verifies the signed
// manifest; this card only displays the result and offers the download page.
// There is deliberately no install, download or restart-to-update control.
Rectangle {
    id: updateCard
    objectName: "updateCard"

    property string state: "not_checked"
    property string reason: ""
    property string currentVersion: ""
    property string latestVersion: ""
    property string signatureStatus: ""
    property string downloadUrl: ""
    property string message: ""
    property bool autoCheck: false
    property string channel: "stable"

    signal checkRequested(bool force)
    signal downloadRequested()
    signal dismissRequested(string version)
    signal autoCheckToggled(bool enabled)
    signal updateChannelChanged(string channel)

    readonly property bool hasUpdate: state === "update_available" || state === "unverified"
    readonly property bool verified: signatureStatus === "verified"
    readonly property bool canDownload: hasUpdate
    readonly property string statusText: {
        switch (state) {
        case "checking":
            return qsTr("Checking for updates…")
        case "up_to_date":
            return qsTr("You're on the latest version (%1).").arg(currentVersion.length > 0 ? currentVersion : qsTr("unknown"))
        case "update_available":
            return qsTr("Version %1 is available. Signature verified.").arg(latestVersion)
        case "unverified":
            return qsTr("Version %1 is available, but this build cannot verify the release signature.").arg(latestVersion)
        case "check_failed":
            if (reason === "offline") return qsTr("You appear to be offline. Check your connection and try again.")
            if (reason === "not_published") return qsTr("Update checks aren't available for this build yet.")
            if (reason === "invalid_signature") return qsTr("The update information failed signature verification. No download link is shown.")
            if (reason === "invalid_manifest") return qsTr("The update information was malformed and was ignored.")
            return qsTr("Couldn't check for updates right now. Try again later.")
        case "disabled":
            return qsTr("Automatic update checks are off. You can check manually at any time.")
        default:
            return qsTr("Not checked yet. PeerPolis Music never installs updates by itself.")
        }
    }
    readonly property string badgeText: {
        if (verified && state === "update_available") return qsTr("Signed release verified")
        if (state === "unverified") return qsTr("Unverified")
        return ""
    }

    implicitHeight: updateCol.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        id: updateCol
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("Updates")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Rectangle {
                visible: updateCard.badgeText.length > 0
                implicitHeight: 24
                implicitWidth: badgeLabel.implicitWidth + 16
                radius: Theme.radiusPill
                color: updateCard.verified ? Theme.tintColor(Theme.accent, 0.22) : Theme.tintColor(Theme.statusWarning, 0.18)
                border.color: updateCard.verified ? Theme.accent : Theme.statusWarning

                Label {
                    id: badgeLabel
                    anchors.centerIn: parent
                    text: updateCard.badgeText
                    color: Theme.textPrimary
                    font.pixelSize: 10
                    font.bold: true
                }
            }
        }

        Label {
            objectName: "updateStatusLabel"
            Layout.fillWidth: true
            text: updateCard.statusText
            color: updateCard.state === "check_failed" ? Theme.statusWarning : Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.name: text
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            ComboBox {
                id: updateChannelCombo
                objectName: "updateChannelCombo"
                property string helpKey: "desktop.update_channel"
                Layout.preferredWidth: 150
                model: [qsTr("Stable"), qsTr("Beta")]
                currentIndex: updateCard.channel === "beta" ? 1 : 0
                Accessible.name: qsTr("Update channel")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                onActivated: updateCard.updateChannelChanged(currentIndex === 1 ? "beta" : "stable")
            }

            Switch {
                id: updateAutoCheckSwitch
                objectName: "updateAutoCheckSwitch"
                property string helpKey: "desktop.update_check"
                text: qsTr("Check at launch")
                checked: updateCard.autoCheck
                Accessible.name: text
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                onToggled: updateCard.autoCheckToggled(checked)
            }

            Item { Layout.fillWidth: true }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                objectName: "updateCheckNowButton"
                property string helpKey: "action.update_check"
                text: qsTr("Check now")
                Accessible.name: text
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: updateCard.state !== "checking"
                onClicked: updateCard.checkRequested(true)
                HoverToolTip { text: qsTr("Check for a newer release now") }
            }

            Button {
                objectName: "updateDownloadPageButton"
                property string helpKey: "action.update_download_page"
                text: qsTr("Download page")
                Accessible.name: qsTr("Open the download page")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                visible: updateCard.canDownload
                onClicked: updateCard.downloadRequested()
                HoverToolTip { text: qsTr("Open the release page in your browser") }
            }

            Button {
                objectName: "updateDismissButton"
                property string helpKey: "desktop.update_check"
                text: qsTr("Not now")
                Accessible.name: qsTr("Dismiss this update")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                visible: updateCard.hasUpdate
                onClicked: updateCard.dismissRequested(updateCard.latestVersion)
                HoverToolTip { text: qsTr("Hide the update notice for this version") }
            }

            Item { Layout.fillWidth: true }
        }

        Rectangle {
            visible: updateCard.state === "unverified"
            Layout.fillWidth: true
            implicitHeight: verifiedNote.implicitHeight + Theme.spaceSm
            radius: Theme.radiusSm
            color: Theme.tintColor(Theme.statusWarning, 0.12)

            Label {
                id: verifiedNote
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                text: qsTr("The release page opens in your browser. No signature was verified, so the update is never presented as signed.")
                color: Theme.textSecondary
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }
        }

        HelpText { Layout.fillWidth: true; helpKey: "desktop.update_check" }
        HelpText { Layout.fillWidth: true; helpKey: "desktop.update_channel" }
        HelpText { Layout.fillWidth: true; helpKey: "action.update_check" }
        HelpText { Layout.fillWidth: true; helpKey: "action.update_download_page" }

        Label {
            Layout.fillWidth: true
            text: qsTr("PeerPolis Music never downloads or installs updates by itself.")
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap
        }
    }
}
