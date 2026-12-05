import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// Reusable pool/cache path row for the "Daemon Storage (peerpolisd)" card
// (UI Milestone 11 §8.6). It only renders the `storage.get`/`storage.validate`
// projection and emits intent signals; all validation/persistence stays in Go.
// The native FolderDialog is a convenience: the typed path is always the fallback
// and never blocks the flow on platforms without a portal.
Rectangle {
    id: pathCard

    property string kind: "POOL_DIR"
    property string kindLabel: ""
    property var info: ({})
    property string activePath: ""
    property string configuredPath: ""
    property string input: ""
    property bool busy: false
    property bool mutationAllowed: true
    property bool showTrackedBytes: false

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
        && info && info.path !== undefined && info.path !== info.default_path
    readonly property bool restartPending: configuredPath.length > 0 && activePath.length > 0
        && configuredPath !== activePath
    readonly property string directoryNoun: pathCard.kind === "CACHE_DIR"
        ? qsTr("cache directory") : qsTr("pool directory")

    Layout.fillWidth: true
    implicitHeight: cardCol.implicitHeight + Theme.spaceMd * 2
    radius: Theme.radiusSm
    color: Theme.bgSurface
    border.color: restartPending ? Theme.statusWarning : Theme.borderSubtle
    border.width: 1

    function fmtBytes(value) {
        const n = Number(value || 0)
        if (pathCard.hasBridge) return coreBridge.formatBytes(n)
        return String(n) + " B"
    }

    // qmllint enable unqualified

    function existsLabel(value) {
        return value ? qsTr("exists") : qsTr("missing")
    }

    function writableLabel(value) {
        return value ? qsTr("writable") : qsTr("not writable")
    }

    ColumnLayout {
        id: cardCol
        anchors.fill: parent
        anchors.margins: Theme.spaceMd
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: pathCard.kindLabel.length > 0 ? pathCard.kindLabel : pathCard.kind
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            Rectangle {
                visible: pathCard.info && pathCard.info.managed === true
                implicitWidth: managedLabel.implicitWidth + 12
                implicitHeight: 20
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.accent, 0.18)
                border.color: Theme.accent
                Label {
                    id: managedLabel
                    anchors.centerIn: parent
                    text: qsTr("managed")
                    color: Theme.accent
                    font.pixelSize: 10
                    font.bold: true
                }
            }

            Rectangle {
                visible: pathCard.info && String(pathCard.info.foreign_store_uuid || "").length > 0
                implicitWidth: foreignLabel.implicitWidth + 12
                implicitHeight: 20
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.statusError, 0.18)
                border.color: Theme.statusError
                Label {
                    id: foreignLabel
                    anchors.centerIn: parent
                    text: qsTr("foreign store")
                    color: Theme.statusError
                    font.pixelSize: 10
                    font.bold: true
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.preferredWidth: 96
                text: qsTr("Configured:")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }

            TextField {
                objectName: "storagePathField"
                property string helpKey: pathCard.kind === "CACHE_DIR" ? "storage.cache_dir" : "storage.pool_dir"
                Accessible.name: qsTr("%1 path").arg(pathCard.directoryNoun)
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                Layout.fillWidth: true
                text: pathCard.input
                readOnly: pathCard.readOnlyInput
                selectByMouse: true
                placeholderText: qsTr("/path/to/folder")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                onTextEdited: pathCard.inputEdited(text)
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: Theme.bgElevated
                    border.color: pathCard.readOnlyInput ? Theme.borderSubtle : (parent.activeFocus ? Theme.accent : Theme.borderSubtle)
                }
            }

            Button {
                id: browseBtn
                objectName: "storageBrowseButton"
                property string helpKey: "storage.path_actions"
                Accessible.name: qsTr("Browse for %1").arg(pathCard.directoryNoun)
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: pathCard.mutationAllowed && !pathCard.busy
                text: qsTr("Browse...")
                onClicked: browseDialog.open()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: browseBtn.text; color: browseBtn.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
            }
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Active: %1").arg(pathCard.activePath.length > 0 ? pathCard.activePath : qsTr("(unknown)"))
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            elide: Text.ElideMiddle
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Default: %1").arg(pathCard.info && pathCard.info.default_path ? pathCard.info.default_path : qsTr("(unknown)"))
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            elide: Text.ElideMiddle
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("%1 • %2 • used %3 of %4 (free %5)")
                .arg(pathCard.existsLabel(pathCard.info ? pathCard.info.exists : false))
                .arg(pathCard.writableLabel(pathCard.info ? pathCard.info.writable : false))
                .arg(pathCard.fmtBytes(pathCard.info ? pathCard.info.used_bytes : 0))
                .arg(pathCard.fmtBytes(pathCard.info ? pathCard.info.total_bytes : 0))
                .arg(pathCard.fmtBytes(pathCard.info ? pathCard.info.free_bytes : 0))
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: pathCard.showTrackedBytes
            text: qsTr("Tracked by this store: %1").arg(pathCard.fmtBytes(pathCard.info ? pathCard.info.tracked_bytes : 0))
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
        }

        Label {
            Layout.fillWidth: true
            visible: pathCard.info && String(pathCard.info.error || "").length > 0
            text: pathCard.info ? String(pathCard.info.error || "") : ""
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: pathCard.info && String(pathCard.info.foreign_store_uuid || "").length > 0
            text: qsTr("This folder belongs to a different PeerPolis store (UUID %1)")
                .arg(pathCard.info ? String(pathCard.info.foreign_store_uuid || "") : "")
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: pathCard.info && pathCard.info.managed === false
            text: qsTr("This folder is not managed by this store; GC will refuse to sweep it")
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: pathCard.restartPending
            text: qsTr("Configured path differs from the running daemon path. Restart peerpolisd to apply.")
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                id: validateBtn
                objectName: "storageValidateButton"
                property string helpKey: "storage.path_actions"
                Accessible.name: qsTr("Validate %1").arg(pathCard.directoryNoun)
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: !pathCard.busy
                text: qsTr("Validate")
                onClicked: pathCard.validateRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                contentItem: Label { text: validateBtn.text; color: Theme.accent; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }

            Button {
                id: applyBtn
                objectName: "storageApplyButton"
                property string helpKey: "storage.path_actions"
                Accessible.name: qsTr("Apply %1").arg(pathCard.directoryNoun)
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: pathCard.applyEnabled
                text: qsTr("Apply")
                onClicked: pathCard.applyRequested()
                background: Rectangle { radius: Theme.radiusPill; color: applyBtn.enabled ? Theme.accent : Theme.bgElevated; border.color: applyBtn.enabled ? Theme.accent : Theme.borderSubtle }
                contentItem: Label { text: applyBtn.text; color: applyBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }

            Button {
                id: resetBtn
                objectName: "storageResetButton"
                property string helpKey: "storage.path_actions"
                Accessible.name: qsTr("Reset %1 to default").arg(pathCard.directoryNoun)
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: pathCard.resetEnabled
                text: qsTr("Reset to default")
                onClicked: pathCard.resetRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: resetBtn.text; color: resetBtn.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }

            Item { Layout.fillWidth: true }
        }
    }

    FolderDialog {
        id: browseDialog
        title: qsTr("Select %1 folder").arg(pathCard.kindLabel.length > 0 ? pathCard.kindLabel : pathCard.kind)
        onAccepted: {
            // qmllint disable unqualified
            if (typeof coreBridge !== "undefined" && coreBridge !== null) {
                pathCard.inputEdited(coreBridge.toLocalPath(selectedFolder))
            }
            // qmllint enable unqualified
        }
    }
}
