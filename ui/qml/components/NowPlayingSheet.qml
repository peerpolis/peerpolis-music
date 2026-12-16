import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Popup {
    id: sheet

    property string accentHex: "#1DB954"
    property var likedKeys: ({})

    signal openArtist(string mbid, var hint)
    signal openAlbum(string mbid, var hint)
    signal toggleLikeTrack(var track)
    signal openAddons()
    signal openLocalFilesRequested(var track)
    signal escapePressed()

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCast: typeof castController !== "undefined" && castController !== null
    readonly property bool castActive: hasCast && castController.casting
    readonly property bool playActive: castActive
        ? (castController.transport === "PLAYING" || castController.transport === "BUFFERING")
        : (hasCtrl && audioController.playing)
    readonly property real playPositionMs: castActive
        ? castController.positionMs
        : (hasCtrl ? audioController.positionMs : 0)
    readonly property real playDurationMs: castActive
        ? (castController.durationMs > 0 ? castController.durationMs : (hasCtrl ? audioController.durationMs : 0))
        : (hasCtrl ? audioController.durationMs : 0)
    readonly property var currentTrack: hasCtrl ? audioController.currentTrack : ({})
    readonly property bool hasTrack: hasCtrl ? audioController.hasCurrentTrack : false
    readonly property var tabNames: ["Player", "Queue", "Lyrics", "Sources"]
    readonly property string activeTab: tabNames[swipeView.currentIndex] ? tabNames[swipeView.currentIndex] : "Player"

    readonly property string currentTrackKey: {
        if (!hasTrack) return ""
        if (currentTrack.track_key && currentTrack.track_key.length > 0) return currentTrack.track_key
        if (currentTrack.recording_mbid && currentTrack.recording_mbid.length > 0) return currentTrack.recording_mbid
        var a = currentTrack.artist_name ? currentTrack.artist_name.toLowerCase().trim() : ""
        var t = currentTrack.title ? currentTrack.title.toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }
    readonly property bool currentTrackLiked: currentTrackKey.length > 0 && likedKeys && likedKeys[currentTrackKey] === true
    // UI Milestone 93: preset rows read the persisted Go-first arrays.
    function sleepPresetAt(slot) {
        var defaults = [15, 30, 60, 90]
        if (hasCtrl && audioController.sleepPresetMinutes
                && audioController.sleepPresetMinutes.length === 4) {
            var v = Number(audioController.sleepPresetMinutes[slot])
            if (!isNaN(v)) return v
        }
        return defaults[slot]
    }
    function speedPresetAt(slot) {
        var defaults = [0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0]
        if (hasCtrl && audioController.speedPresetValues
                && audioController.speedPresetValues.length === 8) {
            var v = Number(audioController.speedPresetValues[slot])
            if (!isNaN(v)) return v
        }
        return defaults[slot]
    }
    // UI Milestone 93.1: support angleDelta, pixelDelta, or both.
    function wheelDirection(event) {
        if (!event) return 0
        var angle = event.angleDelta ? event.angleDelta.y : 0
        if (angle > 0) return 1
        if (angle < 0) return -1
        var pixel = event.pixelDelta ? event.pixelDelta.y : 0
        if (pixel > 0) return 1
        if (pixel < 0) return -1
        return 0
    }
    // UI Milestone 93.2: rate-limit wheel adjustments per control.
    readonly property int wheelAdjustIntervalMs: 100
    function wheelAdjustAllowed(target) {
        if (!target) return false
        var now = Date.now()
        var last = Number(target.lastWheelAdjustMs || 0)
        if (last > 0 && now - last < wheelAdjustIntervalMs) return false
        target.lastWheelAdjustMs = now
        return true
    }
    readonly property int speedIndex: {
        if (!hasCtrl) return -1
        for (var i = 0; i < 8; ++i) {
            if (Math.abs(speedPresetAt(i) - audioController.playbackSpeed) < 0.005) return i
        }
        return -1
    }
    property double comfortNowMs: Date.now()
    readonly property int sleepTimerIndex: {
        if (!hasCtrl) return 0
        if (audioController.sleepTimerMode === "end_of_track") return 1
        if (audioController.sleepTimerMode === "end_of_album") return 2
        if (audioController.sleepTimerMode === "deadline") {
            var armed = Number(audioController.sleepTimerMinutes)
            for (var s = 0; s < 4; ++s) {
                if (Number(sleepPresetAt(s)) === armed) return 3 + s
            }
            return -1
        }
        return 0
    }
    Timer {
        interval: 1000
        repeat: true
        running: sheet.hasCtrl && audioController.sleepTimerMode === "deadline"
        onTriggered: sheet.comfortNowMs = Date.now()
    }
    readonly property url coverUrl: {
        if (!hasTrack || !hasBridge) return ""
        var p = currentTrack.cover_path ? currentTrack.cover_path : ""
        return p.length > 0 ? coreBridge.toFileUrl(p) : ""
    }

    function openTab(tabName) {
        var idx = tabNames.indexOf(tabName)
        if (idx < 0) idx = 0
        swipeView.currentIndex = idx
        open()
    }

    function focusRest() {
        sheetFocusRest.forceActiveFocus()
    }

    x: 0
    y: 0
    width: parent ? parent.width : 390
    height: parent ? parent.height : 844
    modal: true
    focus: true
    padding: 0
    // Escape is owned by Main.handleEscape() so exiting a focused sheet list
    // happens before dismissing the sheet.
    closePolicy: Popup.CloseOnPressOutside
    readonly property string focusRegionId: "sheet"

    background: Rectangle {
        color: Theme.bgCanvas

        Rectangle {
            anchors.fill: parent
            gradient: Gradient {
                GradientStop { position: 0.0; color: Theme.tintColor(sheet.accentHex, 0.34) }
                GradientStop { position: 0.55; color: Theme.tintColor(sheet.accentHex, 0.08) }
                GradientStop { position: 1.0; color: Theme.bgCanvas }
            }
        }
    }

    contentItem: ColumnLayout {
        readonly property string focusRegionId: "sheet"
        anchors.fill: parent
        spacing: 0

        Item {
            id: sheetFocusRest
            readonly property string focusRegionId: "sheet"
            Layout.preferredWidth: 0
            Layout.preferredHeight: 0
        }

        Shortcut {
            objectName: "shortcut_escape"
            sequences: Shortcuts.sequences("escape")
            enabled: sheet.opened && FocusContext.escapeBlockers === 0
            onActivated: sheet.escapePressed()
        }

        // Sheet top dismiss bar
        RowLayout {
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceSm
            Layout.leftMargin: Theme.spaceSm
            Layout.rightMargin: Theme.spaceSm
            spacing: Theme.spaceSm

            ToolButton {
                id: dismissBtn
                objectName: "sheetCloseButton"
                implicitWidth: Theme.touchTargetMin
                implicitHeight: Theme.touchTargetMin
                text: "v"
                Accessible.name: qsTr("Close Now Playing")
                HoverToolTip { text: qsTr("Close Now Playing") }
                onClicked: sheet.close()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: dismissBtn.hovered ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: dismissBtn.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 0

                Label {
                    Layout.fillWidth: true
                    text: qsTr("NOW PLAYING")
                    color: Theme.textSecondary
                    font.pixelSize: 10
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                }

                Label {
                    Layout.fillWidth: true
                    visible: sheet.hasTrack && !!(sheet.currentTrack.album_title)
                    text: sheet.currentTrack.album_title ? sheet.currentTrack.album_title : ""
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignHCenter
                }
            }

            // Symmetric spacer to keep header title centered
            Item {
                implicitWidth: Theme.touchTargetMin
                implicitHeight: Theme.touchTargetMin
            }
        }

        // Swipeable / Tappable Tab Switcher (Player / Queue / Lyrics / Sources)
        RowLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            Layout.topMargin: Theme.spaceXs
            Layout.bottomMargin: Theme.spaceSm
            spacing: Theme.spaceXs

            Repeater {
                model: sheet.tabNames

                delegate: Button {
                    id: sheetTabBtn
                    required property int index
                    required property string modelData
                    readonly property bool isSelected: swipeView.currentIndex === index

                    objectName: "sheetTab_" + modelData
                    Layout.fillWidth: true
                    implicitHeight: Theme.touchTargetMin
                    text: modelData
                    Accessible.checkable: true
                    Accessible.checked: sheetTabBtn.isSelected
                    onClicked: swipeView.currentIndex = index

                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: sheetTabBtn.isSelected ? Theme.bgHover : "transparent"
                        border.color: sheetTabBtn.isSelected ? Theme.accent : Theme.borderSubtle
                        border.width: 1
                    }

                    contentItem: Label {
                        text: sheetTabBtn.text
                        color: sheetTabBtn.isSelected ? Theme.textPrimary : Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: sheetTabBtn.isSelected
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                    }
                }
            }
        }

        // SwipeView hosting Player + Queue / Lyrics / Sources panels
        SwipeView {
            id: swipeView
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true

            // Page 0: Full-screen Player
            ScrollView {
                id: playerScroll
                contentWidth: availableWidth
                clip: true

                ColumnLayout {
                    width: playerScroll.availableWidth
                    spacing: Theme.spaceMd

                    // Responsive Cover Art
                    Item {
                        Layout.fillWidth: true
                        Layout.topMargin: Theme.spaceSm
                        readonly property real artSide: Math.max(
                            160,
                            Math.min(playerScroll.availableWidth - Theme.spaceLg * 2, 320, Math.max(160, sheet.height - 430))
                        )
                        implicitHeight: artSide

                        Rectangle {
                            anchors.centerIn: parent
                            width: parent.artSide
                            height: parent.artSide
                            radius: Theme.radiusMd
                            color: Theme.bgElevated
                            border.color: Theme.borderSubtle
                            border.width: 1
                            clip: true

                            Image {
                                id: sheetArtImg
                                anchors.fill: parent
                                source: sheet.coverUrl
                                fillMode: Image.PreserveAspectCrop
                                asynchronous: true
                                visible: status === Image.Ready
                            }

                            Icon {
                                anchors.centerIn: parent
                                visible: sheetArtImg.status !== Image.Ready
                                name: "music_note"
                                size: Theme.iconLg
                                color: Theme.textMuted
                            }
                        }
                    }

                    // Track Title / Artist + Like button
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 4

                            Label {
                                Layout.fillWidth: true
                                text: sheet.hasTrack && sheet.currentTrack.title
                                    ? sheet.currentTrack.title
                                    : qsTr("Nothing Playing")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontLg
                                font.bold: true
                                elide: Text.ElideRight

                                MouseArea {
                                    anchors.fill: parent
                                    enabled: sheet.hasTrack && !!(sheet.currentTrack.album_mbid)
                                    cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                                    onClicked: {
                                        sheet.close()
                                        sheet.openAlbum(sheet.currentTrack.album_mbid, { title: sheet.currentTrack.album_title, artist_name: sheet.currentTrack.artist_name, artist_mbid: sheet.currentTrack.artist_mbid })
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: {
                                    if (sheet.hasCtrl && audioController.errorString.length > 0) {
                                        return audioController.errorString
                                    }
                                    if (sheet.hasTrack && sheet.currentTrack.artist_name) {
                                        return sheet.currentTrack.artist_name
                                    }
                                    return qsTr("Choose a track to start streaming")
                                }
                                color: (sheet.hasCtrl && audioController.errorString.length > 0)
                                    ? Theme.statusError
                                    : Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                elide: Text.ElideRight

                                MouseArea {
                                    anchors.fill: parent
                                    enabled: sheet.hasTrack && !!(sheet.currentTrack.artist_mbid)
                                    cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                                    onClicked: {
                                        sheet.close()
                                        sheet.openArtist(sheet.currentTrack.artist_mbid, { title: sheet.currentTrack.artist_name })
                                    }
                                }
                            }
                        }

                        ToolButton {
                            id: sheetLikeBtn
                            objectName: "sheetLikeButton"
                            Accessible.name: sheet.currentTrackLiked ? qsTr("Unlike track") : qsTr("Like track")
                            Accessible.description: sheet.currentTrackLiked
                                ? qsTr("Removes the track from your liked tracks.")
                                : qsTr("Saves the track to your liked tracks.")
                            visible: sheet.hasTrack
                            implicitWidth: Theme.touchTargetMin
                            implicitHeight: Theme.touchTargetMin
                            onClicked: sheet.toggleLikeTrack(sheet.currentTrack)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetLikeBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "favorite"
                                filled: sheet.currentTrackLiked
                                size: Theme.iconLg
                                color: sheet.currentTrackLiked ? Theme.accent : Theme.textSecondary
                            }
                            HoverToolTip { text: qsTr("Toggle this track in your likes") }
                        }
                    }

                    // Active Stream Codec + Swarm Visibility Badges
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: Theme.spaceSm
                        visible: sheet.hasCtrl && audioController.currentStreamUrl.toString().length > 0

                        Button {
                            id: sheetSourcePill
                            objectName: "sheetSourceChip"
                            property bool hintStateBearing: true
                            readonly property string tierName: sheet.hasCtrl
                                ? Theme.formatStreamOrigin(
                                      audioController.streamTier,
                                      audioController.streamProviderName,
                                      audioController.streamSourceLabel,
                                      audioController.streamDelivery,
                                      audioController.streamProviderKind,
                                      audioController.streamGroupName,
                                      audioController.streamDebridProviderName,
                                      false)
                                : ""
                            readonly property string qualityText: sheet.hasCtrl
                                ? Theme.formatAudioQuality(
                                      audioController.streamCodec,
                                      audioController.streamBitrateKbps,
                                      audioController.streamSampleRateHz,
                                      audioController.streamBitDepth,
                                      false)
                                : ""
                            readonly property string codecName: {
                                if (!sheet.hasCtrl) return ""
                                return qualityText.length > 0 ? qualityText : qsTr("unknown codec")
                            }
                            readonly property string stateName: sheet.hasCtrl && tierName.length > 0
                                ? qsTr("%1 stream, %2").arg(tierName).arg(codecName)
                                : qsTr("No active stream")
                            readonly property string stateHint: sheet.hasCtrl && tierName.length > 0
                                ? qsTr("%1 stream via %2; opens Sources to inspect or switch it.").arg(tierName).arg(codecName)
                                : qsTr("No active stream; play a track to show its codec and swarm tier.")
                            implicitHeight: 28
                            text: {
                                if (!sheet.hasCtrl) return ""
                                var parts = []
                                if (qualityText.length > 0) parts.push(qualityText)
                                if (tierName.length > 0) parts.push(tierName)
                                return parts.join(" • ")
                            }
                            visible: text.length > 0
                            Accessible.role: Accessible.StaticText
                            Accessible.name: sheetSourcePill.stateName
                            Accessible.description: sheetSourcePill.stateHint
                            onClicked: swipeView.currentIndex = 3
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetSourcePill.hovered ? Theme.bgHover : Theme.bgElevated
                                border.color: Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: sheetSourcePill.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: 10
                                rightPadding: 10
                                horizontalAlignment: Text.AlignHCenter
                                verticalAlignment: Text.AlignVCenter
                            }
                            HoverToolTip { text: sheetSourcePill.stateHint }
                        }

                        VisibilityBadge {
                            visibilityMode: sheet.hasCtrl ? audioController.streamVisibility : ""
                            seeders: sheet.hasCtrl ? audioController.streamSeeders : -1
                            compact: true
                        }

                        Item { Layout.fillWidth: true }
                    }

                    // UI Milestone 89: availability, original source and reciprocal
                    // seeding are shown as distinct rows for downloaded items.
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: Theme.spaceSm
                        visible: sheet.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                            && audioController.streamIsLocal

                        Rectangle {
                            objectName: "sheetAvailabilityBadge"
                            implicitHeight: 24
                            implicitWidth: sheetAvailabilityLbl.implicitWidth + 16
                            radius: Theme.radiusPill
                            color: Theme.tintColor(Theme.statusWarning, 0.20)
                            border.color: Theme.statusWarning
                            border.width: 1
                            Label {
                                id: sheetAvailabilityLbl
                                anchors.centerIn: parent
                                text: qsTr("Offline")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                            }
                        }

                        Label {
                            objectName: "sheetOriginalSourceText"
                            readonly property string originText: sheet.hasCtrl
                                ? Theme.formatStreamOrigin(
                                      audioController.streamTier,
                                      audioController.streamProviderName,
                                      audioController.streamSourceLabel,
                                      audioController.streamDelivery,
                                      audioController.streamProviderKind,
                                      audioController.streamGroupName,
                                      audioController.streamDebridProviderName,
                                      false)
                                : ""
                            Layout.fillWidth: true
                            text: originText.length > 0
                                ? qsTr("Downloaded from %1").arg(originText)
                                : qsTr("Local Library (origin unknown)")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                    }

                    Label {
                        objectName: "sheetSeedingStatus"
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        visible: sheet.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                            && audioController.streamIsLocal
                        text: sheet.hasCtrl && audioController.streamIsLocal
                            ? Theme.formatSeedingStatus(audioController.streamSeedingActive,
                                                        audioController.streamUploadedBytes,
                                                        audioController.streamProviderKind,
                                                        audioController.streamDelivery,
                                                        true)
                            : ""
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    // UI Milestone 75: local file inspector entry point.
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: Theme.spaceSm
                        visible: sheet.hasTrack

                        Button {
                            id: sheetLocalFilesButton
                            objectName: "sheetLocalFilesButton"
                            text: qsTr("Local files")
                            implicitHeight: 28
                            Accessible.name: qsTr("Inspect local files for the current track")
                            Accessible.description: qsTr("Lists every local file for this track and which one is playing.")
                            HoverToolTip { text: qsTr("Show every local file for this track and which one is playing") }
                            onClicked: sheet.openLocalFilesRequested(sheet.currentTrack)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetLocalFilesButton.hovered ? Theme.bgHover : Theme.bgElevated
                                border.color: Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: sheetLocalFilesButton.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: 10
                                rightPadding: 10
                                horizontalAlignment: Text.AlignHCenter
                                verticalAlignment: Text.AlignVCenter
                            }
                        }

                        Item { Layout.fillWidth: true }
                    }

                    // Scrubbable Seek Slider + Timestamps
                    ColumnLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: 2

                        Slider {
                            id: sheetSeekSlider
                            objectName: "sheetSeekSlider"
                            Layout.fillWidth: true
                            implicitHeight: Theme.touchTargetMin
                            enabled: (sheet.hasTrack || sheet.castActive) && sheet.playDurationMs > 0
                            from: 0
                            to: sheet.playDurationMs > 0 ? sheet.playDurationMs : 1
                            Accessible.name: qsTr("Seek")
                            Accessible.description: {
                                if (!sheet.hasCtrl && !sheet.castActive) return ""
                                var pos = sheet.playPositionMs
                                var dur = sheet.playDurationMs
                                var posText = sheet.hasBridge ? coreBridge.formatDurationMs(pos) : String(pos)
                                var durText = sheet.hasBridge ? coreBridge.formatDurationMs(dur) : String(dur)
                                return qsTr("Position %1 of %2").arg(posText, durText)
                            }
                            onPressedChanged: {
                                if (!pressed && enabled) {
                                    if (sheet.castActive) {
                                        castController.seekToMs(Math.round(value))
                                    } else if (sheet.hasCtrl) {
                                        audioController.seekToMs(Math.round(value))
                                    }
                                }
                            }

                            Binding on value {
                                when: !sheetSeekSlider.pressed
                                value: (sheet.hasCtrl || sheet.castActive) ? Math.min(sheet.playPositionMs, sheetSeekSlider.to) : 0
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true

                            Label {
                                text: {
                                    var pos = sheetSeekSlider.pressed ? sheetSeekSlider.value : sheet.playPositionMs
                                    return sheet.hasBridge ? coreBridge.formatDurationMs(pos) : "0:00"
                                }
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                            }

                            Item { Layout.fillWidth: true }

                            Label {
                                text: {
                                    var dur = sheet.playDurationMs
                                    return sheet.hasBridge ? coreBridge.formatDurationMs(dur) : "--:--"
                                }
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }

                    // Touch-Friendly Primary Transport Controls (>= 44px)
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        spacing: Theme.spaceSm

                        ToolButton {
                            id: sheetShuffleBtn
                            objectName: "sheetShuffleButton"
                            Accessible.name: qsTr("Shuffle queue")
                            Accessible.description: (sheet.hasCtrl && audioController.shuffle)
                                ? qsTr("Plays the queue in its original order.")
                                : qsTr("Randomizes the order of the play queue.")
                            implicitWidth: Theme.touchTargetMin
                            implicitHeight: Theme.touchTargetMin
                            onClicked: if (sheet.hasCtrl) audioController.toggleShuffle()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetShuffleBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "shuffle"
                                size: Theme.iconMd
                                color: (sheet.hasCtrl && audioController.shuffle) ? Theme.accent : Theme.textSecondary
                            }
                            HoverToolTip { text: qsTr("Shuffle the play queue") }
                        }

                        Item { Layout.fillWidth: true }

                        ToolButton {
                            id: sheetPrevBtn
                            objectName: "sheetPrevButton"
                            Accessible.name: qsTr("Previous track")
                            Accessible.description: qsTr("Moves back one track in the play queue.")
                            enabled: sheet.hasCtrl && audioController.canGoPrevious
                            implicitWidth: 48
                            implicitHeight: 48
                            onClicked: {
                                if (sheet.castActive) castController.previous()
                                else if (sheet.hasCtrl) audioController.previous()
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetPrevBtn.hovered && sheetPrevBtn.enabled ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "skip_previous"
                                size: Theme.iconMd
                                color: sheetPrevBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            }
                            HoverToolTip { text: qsTr("Go to the previous track") }
                        }

                        Button {
                            id: sheetPlayBtn
                            objectName: "sheetPlayButton"
                            Accessible.name: sheet.playActive ? qsTr("Pause") : qsTr("Play")
                            Accessible.description: sheet.playActive
                                ? qsTr("Pauses playback of the current track.")
                                : qsTr("Starts playback of the current track.")
                            enabled: sheet.hasTrack || sheet.castActive
                            implicitWidth: 60
                            implicitHeight: 60
                            onClicked: {
                                if (sheet.castActive) castController.togglePlayPause()
                                else if (sheet.hasCtrl) audioController.togglePlayPause()
                            }

                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetPlayBtn.enabled
                                    ? (sheetPlayBtn.hovered ? Theme.accentHover : Theme.textPrimary)
                                    : Theme.bgHover
                            }

                            contentItem: Item {
                                BusyIndicator {
                                    anchors.centerIn: parent
                                    implicitWidth: 26
                                    implicitHeight: 26
                                    visible: !sheet.castActive && sheet.hasCtrl && (audioController.resolving || audioController.buffering)
                                    running: visible
                                }

                                Icon {
                                    anchors.centerIn: parent
                                    visible: sheet.castActive || !(sheet.hasCtrl && (audioController.resolving || audioController.buffering))
                                    name: sheet.playActive ? "pause" : "play_arrow"
                                    size: Theme.iconLg
                                    color: sheetPlayBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                }
                            }
                            HoverToolTip { text: qsTr("Start or pause playback") }
                        }

                        ToolButton {
                            id: sheetNextBtn
                            objectName: "sheetNextButton"
                            Accessible.name: qsTr("Next track")
                            Accessible.description: qsTr("Moves forward one track in the play queue.")
                            enabled: sheet.hasCtrl && audioController.canGoNext
                            implicitWidth: 48
                            implicitHeight: 48
                            onClicked: {
                                if (sheet.castActive) castController.next()
                                else if (sheet.hasCtrl) audioController.next()
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetNextBtn.hovered && sheetNextBtn.enabled ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: "skip_next"
                                size: Theme.iconMd
                                color: sheetNextBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            }
                            HoverToolTip { text: qsTr("Go to the next track") }
                        }

                        Item { Layout.fillWidth: true }

                        ToolButton {
                            id: sheetRepeatBtn
                            objectName: "sheetRepeatButton"
                            readonly property string repeatModeName: {
                                if (!sheet.hasCtrl) return qsTr("Off")
                                if (audioController.repeatMode === "one") return qsTr("Track")
                                if (audioController.repeatMode === "all") return qsTr("All")
                                return qsTr("Off")
                            }
                            Accessible.name: qsTr("Repeat mode: %1").arg(sheetRepeatBtn.repeatModeName)
                            Accessible.description: qsTr("Cycles repeat off, all tracks, and the current track.")
                            implicitWidth: Theme.touchTargetMin
                            implicitHeight: Theme.touchTargetMin
                            onClicked: if (sheet.hasCtrl) audioController.cycleRepeatMode()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetRepeatBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: (sheet.hasCtrl && audioController.repeatMode === "one") ? "repeat_one" : "repeat"
                                size: Theme.iconMd
                                color: (sheet.hasCtrl && audioController.repeatMode !== "off") ? Theme.accent : Theme.textSecondary
                            }
                            HoverToolTip { text: qsTr("Change the repeat mode") }
                        }
                    }

                    // Compact Volume Row
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        Layout.bottomMargin: Theme.spaceLg
                        spacing: Theme.spaceSm

                        ToolButton {
                            id: sheetMuteBtn
                            objectName: "sheetMuteButton"
                            Accessible.name: (sheet.hasCtrl && audioController.muted) ? qsTr("Unmute") : qsTr("Mute")
                            Accessible.description: qsTr("Silences playback without changing the volume level.")
                            implicitWidth: Theme.touchTargetMin
                            implicitHeight: Theme.touchTargetMin
                            onClicked: if (sheet.hasCtrl) audioController.toggleMute()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: sheetMuteBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Icon {
                                name: (sheet.hasCtrl && (audioController.muted || audioController.volume <= 0.01))
                                    ? "volume_off"
                                    : "volume_up"
                                size: Theme.iconMd
                                color: Theme.textSecondary
                            }
                            HoverToolTip { text: qsTr("Mute or unmute playback") }
                        }

                        Slider {
                            id: sheetVolumeSlider
                            objectName: "sheetVolumeSlider"
                            Layout.fillWidth: true
                            implicitHeight: Theme.touchTargetMin
                            from: 0.0
                            to: 1.0
                            Accessible.name: qsTr("Volume")
                            Accessible.description: qsTr("Current volume: %1%").arg(sheet.hasCtrl
                                ? Math.round(audioController.volume * 100)
                                : Math.round(sheetVolumeSlider.value * 100))
                            onMoved: {
                                if (sheet.hasCtrl) {
                                    audioController.setMuted(false)
                                    audioController.setVolume(value)
                                }
                            }
                            // UI Milestone 93.1: wheel over the sheet volume adjusts by 0.05.
                            MouseArea {
                                id: sheetVolumeWheelArea
                                property double lastWheelAdjustMs: 0
                                anchors.fill: parent
                                acceptedButtons: Qt.NoButton
                                enabled: !sheet.castActive
                                onWheel: function(wheel) {
                                    wheel.accepted = true
                                    if (!sheet.hasCtrl || sheet.castActive) return
                                    var dir = sheet.wheelDirection(wheel)
                                    if (dir === 0 || !sheet.wheelAdjustAllowed(sheetVolumeWheelArea)) return
                                    var next = Math.max(0, Math.min(1, audioController.volume + (dir > 0 ? 0.05 : -0.05)))
                                    audioController.setMuted(false)
                                    audioController.setVolume(next)
                                }
                            }

                            Binding on value {
                                when: !sheetVolumeSlider.pressed
                                value: sheet.hasCtrl ? audioController.volume : 0.8
                            }
                        }
                    }

                    // UI Milestone 64: playback comforts (speed, sleep timer, silence skip).
                    RowLayout {
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        Layout.bottomMargin: Theme.spaceLg
                        spacing: Theme.spaceSm

                        // UI Milestone 87: icon buttons with popup menus drive
                        // the exact same audioController contract the
                        // selectors used.
                        ToolButton {
                            id: sheetSpeedBtn
                            objectName: "sheetSpeedButton"
                            implicitWidth: 40
                            implicitHeight: 40
                            readonly property string accessibleName: qsTr("Playback speed")
                            Accessible.name: accessibleName
                            Accessible.description: qsTr("Current speed %1. Changing it applies immediately and is stored on this device.")
                                .arg(sheet.hasCtrl ? audioController.playbackSpeed.toFixed(2) + "×" : "1.00×")
                            onClicked: {
                                // UI M87.1: anchor above the button (see the
                                // player bar menus for the rationale).
                                sheetSpeedMenu.popup(sheetSpeedBtn, 0, -sheetSpeedMenu.implicitHeight)
                            }
                            background: Rectangle {
                                radius: Theme.radiusSm
                                color: sheetSpeedBtn.hovered ? Theme.bgElevated : "transparent"
                            }
                            contentItem: Icon {
                                name: "speed"
                                size: Theme.iconMd
                                color: sheet.hasCtrl && audioController.playbackSpeed !== 1.0
                                    ? Theme.accent
                                    : (sheetSpeedBtn.hovered ? Theme.textPrimary : Theme.textSecondary)
                            }
                            HoverToolTip {
                                text: sheet.hasCtrl
                                    ? qsTr("Current speed %1. Applies immediately and is stored on this device.")
                                        .arg(audioController.playbackSpeed.toFixed(2) + "×")
                                    : qsTr("Current speed 1.00. Applies immediately and is stored on this device.")
                            }
                            // UI Milestone 93: middle-click restores 1.00x without opening.
                            TapHandler {
                                acceptedButtons: Qt.MiddleButton
                                onTapped: {
                                    if (sheet.hasCtrl) audioController.resetPlaybackSpeedToDefault()
                                }
                            }
                            // UI Milestone 93: wheel nudges playback speed by 0.10x.
                            MouseArea {
                                id: sheetSpeedButtonWheelArea
                                property double lastWheelAdjustMs: 0
                                anchors.fill: parent
                                acceptedButtons: Qt.NoButton
                                onWheel: function(wheel) {
                                    wheel.accepted = true
                                    if (!sheet.hasCtrl) return
                                    var dir = sheet.wheelDirection(wheel)
                                    if (dir === 0 || !sheet.wheelAdjustAllowed(sheetSpeedButtonWheelArea)) return
                                    if (dir > 0) audioController.nudgePlaybackSpeed(0.10)
                                    else audioController.nudgePlaybackSpeed(-0.10)
                                }
                            }
                        }

                        Menu {
                            id: sheetSpeedMenu
                            objectName: "sheetSpeedMenu"

                            Instantiator {
                                model: 8
                                delegate: MenuItem {
                                    id: sheetSpeedItem
                                    readonly property int slot: index
                                    readonly property real value: sheet.speedPresetAt(index)
                                    readonly property string label: value.toFixed(2) + "×"
                                    readonly property bool editable: index !== 3
                                    objectName: "sheetSpeedItem_" + index
                                    text: label
                                    checkable: true
                                    checked: sheet.speedIndex === index
                                    onTriggered: {
                                        if (sheet.hasCtrl) {
                                            audioController.userSetPlaybackSpeed(value)
                                        }
                                    }
                                    // UI M87.1: right-edge check mark (see the
                                    // player bar menus).
                                    indicator: Icon {
                                        objectName: sheetSpeedItem.objectName + "_check"
                                        visible: sheetSpeedItem.checked
                                        name: "check"
                                        size: Theme.iconSm
                                        color: Theme.accent
                                        anchors.verticalCenter: sheetSpeedItem.verticalCenter
                                        anchors.right: sheetSpeedItem.right
                                        anchors.rightMargin: Theme.spaceMd
                                    }
                                    contentItem: RowLayout {
                                        id: sheetSpeedItemContent
                                        property real rightPadding: Theme.iconSm + 2 * Theme.spaceMd
                                        spacing: 2
                                        Label {
                                            Layout.fillWidth: true
                                            Layout.leftMargin: Theme.spaceMd
                                            text: sheetSpeedItem.text
                                            font: sheetSpeedItem.font
                                            color: sheetSpeedItem.checked ? Theme.accent : Theme.textPrimary
                                            verticalAlignment: Text.AlignVCenter
                                            elide: Text.ElideRight
                                        }
                                        ToolButton {
                                            id: sheetSpeedMinusBtn
                                            objectName: sheetSpeedItem.editable ? "sheetSpeedItemMinus_" + index : ""
                                            visible: sheetSpeedItem.editable && (sheetSpeedItem.hovered || sheetSpeedItem.highlighted
                                                || sheetSpeedMinusBtn.hovered || sheetSpeedPlusBtn.hovered)
                                            implicitWidth: 22
                                            implicitHeight: 22
                                            padding: 0
                                            Accessible.name: qsTr("Decrease %1 by 0.05×").arg(sheetSpeedItem.text)
                                            Accessible.description: qsTr("Reduces this speed preset by 0.05×.")
                                            contentItem: Icon {
                                                name: "remove"
                                                size: Theme.iconXs
                                                color: sheetSpeedItem.checked ? Theme.accent : Theme.textPrimary
                                            }
                                            background: Rectangle {
                                                radius: Theme.radiusSm
                                                color: sheetSpeedMinusBtn.hovered ? Theme.bgHover : "transparent"
                                            }
                                            onClicked: {
                                                if (sheet.hasCtrl) audioController.adjustSpeedPreset(sheetSpeedItem.slot, -0.05)
                                            }
                                            HoverToolTip { text: qsTr("Decrease %1 by 0.05×").arg(sheetSpeedItem.text) }
                                        }
                                        ToolButton {
                                            id: sheetSpeedPlusBtn
                                            objectName: sheetSpeedItem.editable ? "sheetSpeedItemPlus_" + index : ""
                                            visible: sheetSpeedItem.editable && (sheetSpeedItem.hovered || sheetSpeedItem.highlighted
                                                || sheetSpeedMinusBtn.hovered || sheetSpeedPlusBtn.hovered)
                                            implicitWidth: 22
                                            implicitHeight: 22
                                            padding: 0
                                            Accessible.name: qsTr("Increase %1 by 0.05×").arg(sheetSpeedItem.text)
                                            Accessible.description: qsTr("Adds 0.05× to this speed preset.")
                                            contentItem: Icon {
                                                name: "add"
                                                size: Theme.iconXs
                                                color: sheetSpeedItem.checked ? Theme.accent : Theme.textPrimary
                                            }
                                            background: Rectangle {
                                                radius: Theme.radiusSm
                                                color: sheetSpeedPlusBtn.hovered ? Theme.bgHover : "transparent"
                                            }
                                            onClicked: {
                                                if (sheet.hasCtrl) audioController.adjustSpeedPreset(sheetSpeedItem.slot, 0.05)
                                            }
                                            HoverToolTip { text: qsTr("Increase %1 by 0.05×").arg(sheetSpeedItem.text) }
                                        }
                                        Item {
                                            Layout.preferredWidth: Theme.iconSm + 2 * Theme.spaceMd
                                            Layout.preferredHeight: 1
                                        }
                                    }
                                    TapHandler {
                                        acceptedButtons: Qt.MiddleButton
                                        onTapped: {
                                            if (sheetSpeedItem.editable && sheet.hasCtrl)
                                                audioController.resetSpeedPreset(sheetSpeedItem.slot)
                                        }
                                    }
                                    MouseArea {
                                        id: sheetSpeedRowWheelArea
                                        property double lastWheelAdjustMs: 0
                                        anchors.fill: parent
                                        acceptedButtons: Qt.NoButton
                                        onWheel: function(wheel) {
                                            wheel.accepted = true
                                            if (!sheetSpeedItem.editable || !sheet.hasCtrl) return
                                            var dir = sheet.wheelDirection(wheel)
                                            if (dir === 0 || !sheet.wheelAdjustAllowed(sheetSpeedRowWheelArea)) return
                                            if (dir > 0) audioController.adjustSpeedPreset(sheetSpeedItem.slot, 0.10)
                                            else audioController.adjustSpeedPreset(sheetSpeedItem.slot, -0.10)
                                        }
                                    }
                                }
                                onObjectAdded: function(index, object) { sheetSpeedMenu.insertItem(index, object) }
                                onObjectRemoved: function(index, object) { sheetSpeedMenu.removeItem(object) }
                            }
                        }

                        ToolButton {
                            id: sheetSleepBtn
                            objectName: "sheetSleepTimerButton"
                            implicitWidth: 40
                            implicitHeight: 40
                            readonly property string accessibleName: qsTr("Sleep timer")
                            Accessible.name: accessibleName
                            Accessible.description: sheet.hasCtrl && audioController.sleepTimerMode === "deadline"
                                ? qsTr("Playback stops in %1 minutes. Choose Sleep off to cancel.")
                                    .arg(Math.max(1, Math.ceil(Math.max(0, audioController.sleepTimerDeadlineUnix - sheet.comfortNowMs / 1000) / 60)))
                                : (sheet.hasCtrl && audioController.sleepTimerMode === "end_of_track"
                                    ? qsTr("Playback stops at the end of the current track. Choose Sleep off to cancel.")
                                    : (sheet.hasCtrl && audioController.sleepTimerMode === "end_of_album"
                                        ? qsTr("Playback stops at the end of the current album. Choose Sleep off to cancel.")
                                        : qsTr("Stop playback after a delay or at the end of the current track.")))
                            onClicked: {
                                sheetSleepMenu.popup(sheetSleepBtn, 0, -sheetSleepMenu.implicitHeight)
                            }
                            background: Rectangle {
                                radius: Theme.radiusSm
                                color: sheetSleepBtn.hovered ? Theme.bgElevated : "transparent"
                            }
                            contentItem: Icon {
                                name: "bedtime"
                                size: Theme.iconMd
                                color: sheet.hasCtrl && audioController.sleepTimerMode !== "off"
                                    ? Theme.accent
                                    : (sheetSleepBtn.hovered ? Theme.textPrimary : Theme.textSecondary)
                            }
                            // Live state moved from the old selector's displayText.
                            HoverToolTip {
                                text: {
                                    if (sheet.hasCtrl && audioController.sleepTimerMode === "deadline") {
                                        var left = Math.max(0, Math.ceil(audioController.sleepTimerDeadlineUnix - sheet.comfortNowMs / 1000))
                                        return qsTr("Sleep %1m").arg(Math.max(1, Math.ceil(left / 60)))
                                    }
                                    if (sheet.hasCtrl && audioController.sleepTimerMode === "end_of_track") {
                                        return qsTr("Sleep @ end")
                                    }
                                    if (sheet.hasCtrl && audioController.sleepTimerMode === "end_of_album") {
                                        return qsTr("Sleep @ album end")
                                    }
                                    return qsTr("Sleep off")
                                }
                            }
                            // UI Milestone 93: middle-click disarms the timer without opening.
                            TapHandler {
                                acceptedButtons: Qt.MiddleButton
                                onTapped: {
                                    if (sheet.hasCtrl) audioController.cancelSleepTimer()
                                }
                            }
                        }

                        Menu {
                            id: sheetSleepMenu
                            objectName: "sheetSleepTimerMenu"

                            Instantiator {
                                model: 7
                                delegate: MenuItem {
                                    id: sheetSleepItem
                                    readonly property int slot: index - 3
                                    readonly property bool timed: index >= 3
                                    readonly property int minutes: timed ? sheet.sleepPresetAt(slot) : 0
                                    objectName: "sheetSleepTimerItem_" + index
                                    text: index === 0 ? qsTr("Sleep off")
                                        : (index === 1 ? qsTr("End of track")
                                        : (index === 2 ? qsTr("End of album")
                                        : qsTr("%1 min").arg(minutes)))
                                    checkable: true
                                    checked: sheet.sleepTimerIndex === index
                                    onTriggered: {
                                        if (!sheet.hasCtrl) return
                                        if (index === 0) {
                                            audioController.cancelSleepTimer()
                                        } else if (index === 1) {
                                            audioController.startSleepTimerEndOfTrack()
                                        } else if (index === 2) {
                                            audioController.startSleepTimerEndOfAlbum()
                                        } else {
                                            audioController.startSleepTimer(minutes)
                                        }
                                    }
                                    // UI M87.1: right-edge check mark (see the
                                    // player bar menus).
                                    indicator: Icon {
                                        objectName: sheetSleepItem.objectName + "_check"
                                        visible: sheetSleepItem.checked
                                        name: "check"
                                        size: Theme.iconSm
                                        color: Theme.accent
                                        anchors.verticalCenter: sheetSleepItem.verticalCenter
                                        anchors.right: sheetSleepItem.right
                                        anchors.rightMargin: Theme.spaceMd
                                    }
                                    contentItem: RowLayout {
                                        id: sheetSleepItemContent
                                        property real rightPadding: Theme.iconSm + 2 * Theme.spaceMd
                                        spacing: 2
                                        Label {
                                            Layout.fillWidth: true
                                            Layout.leftMargin: Theme.spaceMd
                                            text: sheetSleepItem.text
                                            font: sheetSleepItem.font
                                            color: sheetSleepItem.checked ? Theme.accent : Theme.textPrimary
                                            verticalAlignment: Text.AlignVCenter
                                            elide: Text.ElideRight
                                        }
                                        ToolButton {
                                            id: sheetSleepMinusBtn
                                            objectName: sheetSleepItem.timed ? "sheetSleepTimerItemMinus_" + index : ""
                                            visible: sheetSleepItem.timed && (sheetSleepItem.hovered || sheetSleepItem.highlighted
                                                || sheetSleepMinusBtn.hovered || sheetSleepPlusBtn.hovered)
                                            implicitWidth: 22
                                            implicitHeight: 22
                                            padding: 0
                                            Accessible.name: qsTr("Subtract 5 minutes from %1").arg(sheetSleepItem.text)
                                            Accessible.description: qsTr("Reduces this sleep timer preset by 5 minutes.")
                                            contentItem: Icon {
                                                name: "remove"
                                                size: Theme.iconXs
                                                color: sheetSleepItem.checked ? Theme.accent : Theme.textPrimary
                                            }
                                            background: Rectangle {
                                                radius: Theme.radiusSm
                                                color: sheetSleepMinusBtn.hovered ? Theme.bgHover : "transparent"
                                            }
                                            onClicked: {
                                                if (sheet.hasCtrl) audioController.adjustSleepPreset(sheetSleepItem.slot, -5)
                                            }
                                            HoverToolTip { text: qsTr("Subtract 5 minutes from %1").arg(sheetSleepItem.text) }
                                        }
                                        ToolButton {
                                            id: sheetSleepPlusBtn
                                            objectName: sheetSleepItem.timed ? "sheetSleepTimerItemPlus_" + index : ""
                                            visible: sheetSleepItem.timed && (sheetSleepItem.hovered || sheetSleepItem.highlighted
                                                || sheetSleepMinusBtn.hovered || sheetSleepPlusBtn.hovered)
                                            implicitWidth: 22
                                            implicitHeight: 22
                                            padding: 0
                                            Accessible.name: qsTr("Add 5 minutes to %1").arg(sheetSleepItem.text)
                                            Accessible.description: qsTr("Adds 5 minutes to this sleep timer preset.")
                                            contentItem: Icon {
                                                name: "add"
                                                size: Theme.iconXs
                                                color: sheetSleepItem.checked ? Theme.accent : Theme.textPrimary
                                            }
                                            background: Rectangle {
                                                radius: Theme.radiusSm
                                                color: sheetSleepPlusBtn.hovered ? Theme.bgHover : "transparent"
                                            }
                                            onClicked: {
                                                if (sheet.hasCtrl) audioController.adjustSleepPreset(sheetSleepItem.slot, 5)
                                            }
                                            HoverToolTip { text: qsTr("Add 5 minutes to %1").arg(sheetSleepItem.text) }
                                        }
                                        Item {
                                            Layout.preferredWidth: Theme.iconSm + 2 * Theme.spaceMd
                                            Layout.preferredHeight: 1
                                        }
                                    }
                                    TapHandler {
                                        acceptedButtons: Qt.MiddleButton
                                        onTapped: {
                                            if (sheetSleepItem.timed && sheet.hasCtrl)
                                                audioController.resetSleepPreset(sheetSleepItem.slot)
                                        }
                                    }
                                    MouseArea {
                                        id: sheetSleepRowWheelArea
                                        property double lastWheelAdjustMs: 0
                                        anchors.fill: parent
                                        acceptedButtons: Qt.NoButton
                                        onWheel: function(wheel) {
                                            wheel.accepted = true
                                            if (!sheetSleepItem.timed || !sheet.hasCtrl) return
                                            var dir = sheet.wheelDirection(wheel)
                                            if (dir === 0 || !sheet.wheelAdjustAllowed(sheetSleepRowWheelArea)) return
                                            if (dir > 0) audioController.adjustSleepPreset(sheetSleepItem.slot, 5)
                                            else audioController.adjustSleepPreset(sheetSleepItem.slot, -5)
                                        }
                                    }
                                }
                                onObjectAdded: function(index, object) { sheetSleepMenu.insertItem(index, object) }
                                onObjectRemoved: function(index, object) { sheetSleepMenu.removeItem(object) }
                            }
                        }

                        Switch {
                            id: sheetSilenceSwitch
                            objectName: "sheetSilenceSkipSwitch"
                            Accessible.name: qsTr("Skip silence")
                            Accessible.description: qsTr("Trims near-silent passages at playback time. The preference is saved, but it is inactive on the Qt Multimedia fallback, which has no audio filter graph.")
                            enabled: !sheet.hasCtrl || audioController.supportsSilenceSkip
                            checked: sheet.hasCtrl && audioController.silenceSkipEnabled
                            onToggled: if (sheet.hasCtrl) audioController.userSetSilenceSkipEnabled(checked)
                        }
                    }

                    Label {
                        objectName: "sheetSilenceSkipStatus"
                        Layout.fillWidth: true
                        Layout.leftMargin: Theme.spaceLg
                        Layout.rightMargin: Theme.spaceLg
                        Layout.bottomMargin: Theme.spaceLg
                        visible: sheet.hasCtrl && !audioController.supportsSilenceSkip
                        text: qsTr("Silence skip is inactive with Qt Multimedia. Your preference is saved for when libmpv is active.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        Accessible.name: text
                    }
                }
            }

            // Page 1: Queue
            Item {
                QueuePanel {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    keyboardRegion: "sheet"
                    listIdPrefix: "sheet_"
                }
            }

            // Page 2: Synced Lyrics
            Item {
                LyricsPanel {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                }
            }

            // Page 3: Sources & Swarm Telemetry
            Item {
                SourcesPanel {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    keyboardRegion: "sheet"
                    listIdPrefix: "sheet_"
                    onOpenAddons: {
                        sheet.close()
                        sheet.openAddons()
                    }
                }
            }
        }
    }
}
