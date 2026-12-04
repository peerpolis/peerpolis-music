import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Rectangle {
    id: aboutSection
    objectName: "aboutSection"

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property string clientVersionText: Qt.application.version && Qt.application.version.length > 0
        ? Qt.application.version
        : qsTr("unknown")
    readonly property string coreVersionText: hasBridge && coreBridge.coreVersion && coreBridge.coreVersion.length > 0
        ? coreBridge.coreVersion
        : qsTr("unknown")
    readonly property string abiVersionText: hasBridge && coreBridge.abiVersion > 0
        ? String(coreBridge.abiVersion)
        : qsTr("unknown")
    readonly property string goVersionText: hasBridge && coreBridge.goVersion && coreBridge.goVersion.length > 0
        ? coreBridge.goVersion
        : qsTr("unknown")
    readonly property string daemonVersionText: {
        if (!hasBridge || !coreBridge.daemonConnected) {
            return qsTr("Disconnected")
        }
        return coreBridge.daemonVersion && coreBridge.daemonVersion.length > 0
            ? coreBridge.daemonVersion
            : qsTr("unknown")
    }
    readonly property string compatibilityState: hasBridge && coreBridge.daemonCompatibility && coreBridge.daemonCompatibility.state
        ? String(coreBridge.daemonCompatibility.state)
        : "disconnected"
    readonly property string compatibilityMessageText: {
        if (hasBridge && coreBridge.daemonCompatibility && coreBridge.daemonCompatibility.message && String(coreBridge.daemonCompatibility.message).length > 0) {
            return String(coreBridge.daemonCompatibility.message)
        }
        return hasBridge && coreBridge.daemonConnected
            ? qsTr("Probing daemon capabilities...")
            : qsTr("Daemon disconnected.")
    }

    implicitHeight: aboutCol.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        id: aboutCol
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        Label {
            text: qsTr("About PeerPolis Music")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontMd
            font.bold: true
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Runtime version and daemon compatibility summary. Capability probes remain authoritative; version checks provide upgrade hints only.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        GridLayout {
            Layout.fillWidth: true
            columns: 2
            columnSpacing: Theme.spaceMd
            rowSpacing: Theme.spaceXs

            Label {
                text: qsTr("Client")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutClientVersion"
                Layout.fillWidth: true
                text: aboutSection.clientVersionText
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Label {
                text: qsTr("Core")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutCoreVersion"
                Layout.fillWidth: true
                text: aboutSection.coreVersionText
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Label {
                text: qsTr("C ABI")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutAbiVersion"
                Layout.fillWidth: true
                text: aboutSection.abiVersionText
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Label {
                text: qsTr("Go runtime")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutGoVersion"
                Layout.fillWidth: true
                text: aboutSection.goVersionText
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Label {
                text: qsTr("Daemon")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutDaemonVersion"
                Layout.fillWidth: true
                text: aboutSection.daemonVersionText
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Label {
                text: qsTr("Compatibility")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
            Label {
                objectName: "aboutCompatibility"
                Layout.fillWidth: true
                text: aboutSection.compatibilityMessageText
                color: aboutSection.compatibilityState === "limited"
                    ? Theme.statusWarning
                    : (aboutSection.compatibilityState === "ok" ? Theme.accent : Theme.textSecondary)
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }
    }
}
