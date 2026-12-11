import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 71: passive launch banner. It never steals focus and never modifies the
// queue by itself; Continue is the same explicit action as the devices sheet's Continue.
Rectangle {
    id: prompt

    objectName: "continuityPrompt"
    readonly property var candidateData: candidate && typeof candidate === "object" ? candidate : ({})
    readonly property bool offered: candidateData.allowed === true
    readonly property string deviceName: {
        var name = candidateData.device_name ? String(candidateData.device_name).trim() : ""
        return name.length > 0 ? name : qsTr("your other device")
    }
    readonly property string titleText: qsTr("Continue where you left off on %1?").arg(deviceName)
    readonly property string detailText: {
        if (!offered) return ""
        var track = candidateData.track && typeof candidateData.track === "object" ? candidateData.track : ({})
        var title = track.title ? String(track.title).trim() : ""
        var artist = track.artist ? String(track.artist).trim() : ""
        var parts = []
        if (title.length > 0) parts.push(artist.length > 0 ? (title + " — " + artist) : title)
        parts.push(qsTr("paused at %1").arg(positionText))
        if (Number(candidateData.age_ms || 0) >= 0) {
            parts.push(qsTr("last seen %1").arg(relativeAge(Number(candidateData.age_ms || 0))))
        }
        return parts.join(" · ")
    }
    readonly property string positionText: {
        var ms = Math.max(0, Number(candidateData.position_ms || 0))
        return prompt.hasBridge ? coreBridge.formatDurationMs(ms) : formatLocal(ms)
    }
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null

    property var candidate: ({})
    property bool busy: false

    signal continueRequested()
    signal notNowRequested()
    signal neverAskRequested()

    function formatLocal(ms) {
        var total = Math.floor(Math.max(0, ms) / 1000)
        var minutes = Math.floor(total / 60)
        var seconds = total % 60
        return minutes + ":" + (seconds < 10 ? "0" + seconds : String(seconds))
    }

    function relativeAge(ms) {
        var seconds = Math.floor(Math.max(0, ms) / 1000)
        if (seconds < 60) return qsTr("just now")
        var minutes = Math.floor(seconds / 60)
        if (minutes < 60) return qsTr("%1 minutes ago").arg(minutes)
        var hours = Math.floor(minutes / 60)
        if (hours < 24) return qsTr("%1 hours ago").arg(hours)
        return qsTr("%1 days ago").arg(Math.floor(hours / 24))
    }

    visible: offered
    implicitHeight: visible ? bannerColumn.implicitHeight + 2 * Theme.spaceSm : 0
    radius: Theme.radiusSm
    color: Theme.bgSurface
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        id: bannerColumn
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: Theme.spaceSm
        spacing: Theme.spaceXs

        Label {
            objectName: "continuityPromptTitle"
            Layout.fillWidth: true
            text: prompt.titleText
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            font.bold: true
            elide: Text.ElideRight
            readonly property string stateName: qsTr("Continuation offered")
            readonly property string stateHint: qsTr("Another of your devices last reported playback. Continuing loads it here, paused, and never changes that device.")
            Accessible.role: Accessible.StaticText
            Accessible.name: prompt.titleText
            Accessible.description: prompt.detailText.length > 0 ? (prompt.titleText + ". " + prompt.detailText) : prompt.titleText

            HoverToolTip { text: prompt.detailText }
        }

        Label {
            objectName: "continuityPromptDetail"
            Layout.fillWidth: true
            text: prompt.detailText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
            Accessible.role: Accessible.StaticText
            Accessible.name: prompt.detailText
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }

            Button {
                objectName: "continuityPromptContinue"
                text: qsTr("Continue on this device")
                enabled: !prompt.busy
                implicitHeight: Theme.touchTargetMin
                highlighted: true
                Accessible.name: qsTr("Continue on this device from %1").arg(prompt.deviceName)
                Accessible.description: qsTr("Loads that track, queue and position here, paused until you press Play")
                onClicked: prompt.continueRequested()
                HoverToolTip { text: qsTr("Loads here paused; %1 is not affected").arg(prompt.deviceName) }
            }

            Button {
                objectName: "continuityPromptNotNow"
                text: qsTr("Not now")
                implicitHeight: Theme.touchTargetMin
                Accessible.name: qsTr("Not now")
                Accessible.description: qsTr("Hides this offer until the next launch")
                onClicked: prompt.notNowRequested()
                HoverToolTip { text: qsTr("Hide this offer for the rest of this session") }
            }

            Button {
                objectName: "continuityPromptNever"
                text: qsTr("Never for this device")
                implicitHeight: Theme.touchTargetMin
                Accessible.name: qsTr("Never ask about %1").arg(prompt.deviceName)
                Accessible.description: qsTr("Stops offering this device on launch; you can change this in Settings")
                onClicked: prompt.neverAskRequested()
                HoverToolTip { text: qsTr("Stop offering %1 on launch; the devices list still shows it").arg(prompt.deviceName) }
            }

            ToolButton {
                objectName: "continuityPromptDismiss"
                implicitWidth: Theme.touchTargetMin
                implicitHeight: Theme.touchTargetMin
                text: "×"
                Accessible.name: qsTr("Dismiss the continuation offer")
                Accessible.description: qsTr("Same as Not now: hides this offer until the next launch")
                onClicked: prompt.notNowRequested()
                contentItem: Label {
                    text: "×"
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontLg
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip { text: qsTr("Dismiss") }
            }
        }
    }
}
