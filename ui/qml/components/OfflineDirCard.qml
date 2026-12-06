import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// Client-owned offline downloads directory card (UI Milestone 13, D8).
//
// Follows the StoragePathCard precedent: it only renders the offline.getDir /
// offline.validateDir projection and emits intent signals. All validation,
// creation, persistence and hot-swapping stays in Go.
Rectangle {
    id: offlineCard

    property var info: ({})
    property string input: ""
    property string configuredPath: ""
    property bool busy: false
    property bool mutationAllowed: true

    signal inputEdited(string value)
    signal validateRequested()
    signal applyRequested()
    signal resetRequested()

    // qmllint disable unqualified
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool readOnlyInput: !mutationAllowed
    readonly property bool applyEnabled: mutationAllowed && !busy
        && input.trim().length > 0 && input.trim() !== configuredPath
    readonly property bool resetEnabled: mutationAllowed && !busy
        && String(info && info.override !== undefined ? info.override : "").length > 0
    readonly property bool spaceSupported: !!(info && info.space_supported === true)
    readonly property int pinsOutside: info && info.pins_outside_dir !== undefined
        ? Number(info.pins_outside_dir) : 0
    readonly property int activeDownloads: info && info.active_downloads !== undefined
        ? Number(info.active_downloads) : 0
    readonly property int pinCount: info && info.pin_count !== undefined ? Number(info.pin_count) : 0
    readonly property string errorText: info && info.error ? String(info.error) : ""
    readonly property bool hasError: errorText.length > 0
    // qmllint enable unqualified

    objectName: "offlineDirCard"
    Layout.fillWidth: true
    implicitHeight: cardColumn.implicitHeight + Theme.spaceMd * 2
    radius: Theme.radiusSm
    color: Theme.bgSurface
    border.color: Theme.borderSubtle
    border.width: 1

    function fmtBytes(value) {
        const n = Number(value || 0)
        if (offlineCard.hasBridge) return coreBridge.formatBytes(n)
        return String(n) + " B"
    }

    function existsLabel(value) {
        return value ? qsTr("exists") : qsTr("missing")
    }

    function writableLabel(value) {
        return value ? qsTr("writable") : qsTr("not writable")
    }

    ColumnLayout {
        id: cardColumn
        anchors.fill: parent
        anchors.margins: Theme.spaceMd
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("Downloads folder")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            Rectangle {
                visible: offlineCard.info && String(offlineCard.info.source || "") === "settings"
                implicitWidth: customLabel.implicitWidth + 12
                implicitHeight: 20
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.accent, 0.18)
                border.color: Theme.accent
                Label {
                    id: customLabel
                    anchors.centerIn: parent
                    text: qsTr("custom")
                    color: Theme.accent
                    font.pixelSize: 10
                    font.bold: true
                }
            }

            Rectangle {
                visible: offlineCard.info && String(offlineCard.info.source || "") === "default"
                implicitWidth: defaultLabel.implicitWidth + 12
                implicitHeight: 20
                radius: Theme.radiusPill
                color: Theme.bgElevated
                border.color: Theme.borderSubtle
                Label {
                    id: defaultLabel
                    anchors.centerIn: parent
                    text: qsTr("default")
                    color: Theme.textSecondary
                    font.pixelSize: 10
                    font.bold: true
                }
            }
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "offline.dir"
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                id: configuredLabel
                Layout.preferredWidth: 96
                text: qsTr("Configured:")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }

            TextField {
                id: pathField
                objectName: "offlineDirField"
                property string helpKey: "offline.dir"
                Accessible.labelledBy: configuredLabel
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                Layout.fillWidth: true
                text: offlineCard.input
                readOnly: offlineCard.readOnlyInput
                selectByMouse: true
                placeholderText: qsTr("/path/to/folder")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                onTextEdited: offlineCard.inputEdited(text)
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: Theme.bgElevated
                    border.color: pathField.activeFocus ? Theme.accent : Theme.borderSubtle
                }
            }

            Button {
                id: browseButton
                objectName: "offlineDirBrowseButton"
                property string helpKey: "offline.path_actions"
                Accessible.name: qsTr("Browse for downloads folder")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: offlineCard.mutationAllowed && !offlineCard.busy
                text: qsTr("Browse...")
                onClicked: browseDialog.open()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label {
                    text: browseButton.text
                    color: browseButton.enabled ? Theme.textPrimary : Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    leftPadding: 10
                    rightPadding: 10
                }
            }
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Active: %1").arg(offlineCard.configuredPath.length > 0
                ? offlineCard.configuredPath : qsTr("(unknown)"))
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            elide: Text.ElideMiddle
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Default: %1").arg(offlineCard.info && offlineCard.info.default_path
                ? String(offlineCard.info.default_path) : qsTr("(unknown)"))
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            elide: Text.ElideMiddle
        }

        Label {
            id: statusLabel
            objectName: "offlineDirStatus"
            Layout.fillWidth: true
            text: {
                // UI M27.1: the legacy folder is created lazily after migration, so an
                // absent folder is the normal retired state, not a red error.
                if (!offlineCard.info || offlineCard.info.exists !== true) {
                    return qsTr("Not created • created only if a legacy download needs it")
                }
                var parts = [
                    offlineCard.existsLabel(offlineCard.info ? offlineCard.info.exists : false),
                    offlineCard.writableLabel(offlineCard.info ? offlineCard.info.writable : false)
                ]
                if (offlineCard.spaceSupported) {
                    parts.push(qsTr("free %1 of %2").arg(
                        offlineCard.fmtBytes(offlineCard.info ? offlineCard.info.free_bytes : 0)).arg(
                        offlineCard.fmtBytes(offlineCard.info ? offlineCard.info.total_bytes : 0)))
                }
                return parts.join(" • ")
            }
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Downloaded tracks: %1 (%2)").arg(offlineCard.pinCount)
                .arg(offlineCard.fmtBytes(offlineCard.info ? offlineCard.info.pinned_bytes : 0))
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
        }

        Label {
            objectName: "offlineDirHint"
            Layout.fillWidth: true
            visible: offlineCard.info && offlineCard.info.created === true
            text: qsTr("Created this folder with owner-only permissions.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "offlineDirPinsElsewhere"
            Layout.fillWidth: true
            visible: offlineCard.pinsOutside > 0
            text: qsTr("%1 downloaded track(s) stay in a previous folder. They keep working and are not moved.").arg(offlineCard.pinsOutside)
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: offlineCard.activeDownloads > 0
            text: qsTr("%1 download(s) continue in the folder they started in.").arg(offlineCard.activeDownloads)
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            id: errorLabel
            objectName: "offlineDirError"
            Layout.fillWidth: true
            visible: offlineCard.hasError
            text: offlineCard.errorText
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Repeater {
            model: offlineCard.info && offlineCard.info.warnings ? offlineCard.info.warnings : []

            delegate: Label {
                required property var modelData
                Layout.fillWidth: true
                text: String(modelData)
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Applies immediately. Existing downloads are never moved or deleted.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                id: validateButton
                objectName: "offlineDirValidateButton"
                property string helpKey: "offline.path_actions"
                Accessible.name: qsTr("Validate downloads folder")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: !offlineCard.busy
                text: qsTr("Validate")
                onClicked: offlineCard.validateRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                contentItem: Label {
                    text: validateButton.text
                    color: Theme.accent
                    font.bold: true
                    font.pixelSize: Theme.fontXs
                    leftPadding: 12
                    rightPadding: 12
                }
            }

            Button {
                id: applyButton
                objectName: "offlineDirApplyButton"
                property string helpKey: "offline.path_actions"
                Accessible.name: qsTr("Use this downloads folder")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: offlineCard.applyEnabled
                text: qsTr("Apply")
                onClicked: offlineCard.applyRequested()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: applyButton.enabled ? Theme.accent : Theme.bgElevated
                    border.color: applyButton.enabled ? Theme.accent : Theme.borderSubtle
                }
                contentItem: Label {
                    text: applyButton.text
                    color: applyButton.enabled ? Theme.bgCanvas : Theme.textMuted
                    font.bold: true
                    font.pixelSize: Theme.fontXs
                    leftPadding: 12
                    rightPadding: 12
                }
            }

            Button {
                id: resetButton
                objectName: "offlineDirResetButton"
                property string helpKey: "offline.path_actions"
                Accessible.name: qsTr("Reset downloads folder to default")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: offlineCard.resetEnabled
                text: qsTr("Reset to default")
                onClicked: offlineCard.resetRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label {
                    text: resetButton.text
                    color: resetButton.enabled ? Theme.textPrimary : Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    leftPadding: 12
                    rightPadding: 12
                }
            }

            Item { Layout.fillWidth: true }
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "offline.path_actions"
        }
    }

    FolderDialog {
        id: browseDialog
        title: qsTr("Select downloads folder")
        onAccepted: {
            // qmllint disable unqualified
            if (typeof coreBridge !== "undefined" && coreBridge !== null) {
                offlineCard.inputEdited(coreBridge.toLocalPath(selectedFolder))
            }
            // qmllint enable unqualified
        }
    }
}
