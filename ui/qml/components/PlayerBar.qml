import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: playerBar
    readonly property string focusRegionId: "player"

    function focusTransport() {
        var candidates = playerBar.compactLayout
            ? [miniPlayBtn, miniNextBtn]
            : [playPauseBtn, prevBtn, nextBtn, shuffleBtn, repeatBtn, eqBtn, sourcesBtn, lyricsBtn, fullscreenLyricsBtn, queueBtn, muteBtn]
        for (var i = 0; i < candidates.length; ++i) {
            var btn = candidates[i]
            if (btn && btn.visible && btn.enabled) {
                btn.forceActiveFocus()
                return true
            }
        }
        return false
    }

    property bool compactLayout: false
    readonly property bool wideDesktop: !playerBar.compactLayout && playerBar.width >= 1120
    readonly property bool mediumDesktop: !playerBar.compactLayout && playerBar.width >= 880 && playerBar.width < 1120
    readonly property bool narrowDesktop: !playerBar.compactLayout && playerBar.width < 880
    readonly property bool hasStatusTelemetry: {
        if (playerBar.isPartyMode || playerBar.remoteControlled || playerBar.castActive) return true
        if (playerBar.offlineModeActive) return true
        if (!playerBar.hasCtrl) return false
        if (audioController.radioActive || audioController.sessionRestored
                || audioController.sessionRestoreNotice.length > 0
                || audioController.continuityRestored
                || audioController.streamIsLocal
                || audioController.streamSourceLabel === "Offline Pinned"
                || audioController.currentStreamUrl.toString().length > 0) return true
        if (playerBar.width >= 1040
                && Theme.visibilityLabel(audioController.streamVisibility).length > 0) return true
        return false
    }
    property bool rightDrawerOpen: false
    property string activeDrawerTab: "Queue"
    property var likedKeys: ({})
    property bool offlineModeActive: false
    property bool partyActive: false
    property bool partyIsHost: false
    property string partyGroupName: ""
    // UI M84: volume is restored from and persisted to the playback settings.
    property string pendingVolumeGetReqId: ""
    property string pendingVolumeSetReqId: ""
    property bool volumeDirty: false

    // UI Milestone 81: keyboard focus returns here when the fullscreen closes.
    function focusLyricsEntry() {
        if (fullscreenLyricsBtn && fullscreenLyricsBtn.visible && fullscreenLyricsBtn.enabled) {
            fullscreenLyricsBtn.forceActiveFocus()
            return true
        }
        return false
    }

    function loadVolumeSettings() {
        if (!playerBar.hasBridge || !playerBar.hasCtrl) return
        pendingVolumeGetReqId = coreBridge.callAsyncParams("playback.volume.get", {})
    }

    function scheduleVolumeSave() {
        volumeDirty = true
        volumeSaveTimer.restart()
    }

    function saveVolumeNow() {
        if (!playerBar.hasBridge || !playerBar.hasCtrl) return
        volumeDirty = false
        pendingVolumeSetReqId = coreBridge.callAsyncParams("playback.volume.set", {
            volume: audioController.volume,
            pause_on_mute: audioController.pauseOnMute
        })
    }

    Component.onCompleted: loadVolumeSettings()
    Component.onDestruction: if (volumeDirty) saveVolumeNow()

    onWideDesktopChanged: {
        if ((playerBar.wideDesktop || playerBar.compactLayout) && moreControlsMenu && moreControlsMenu.opened)
            moreControlsMenu.close()
    }
    onCompactLayoutChanged: {
        if ((playerBar.wideDesktop || playerBar.compactLayout) && moreControlsMenu && moreControlsMenu.opened)
            moreControlsMenu.close()
    }

    Timer {
        id: volumeSaveTimer
        interval: 350
        onTriggered: playerBar.saveVolumeNow()
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === playerBar.pendingVolumeGetReqId && method === "playback.volume.get") {
                playerBar.pendingVolumeGetReqId = ""
                if (ok && data) {
                    audioController.volume = Math.max(0, Math.min(1, Number(data.volume)))
                    audioController.pauseOnMute = !!data.pause_on_mute
                }
            } else if (requestId === playerBar.pendingVolumeSetReqId && method === "playback.volume.set") {
                playerBar.pendingVolumeSetReqId = ""
            }
        }
    }

    signal openArtist(string mbid, var hint)
    signal openAlbum(string mbid, var hint)
    signal toggleLikeTrack(var track)
    signal toggleDrawerTab(string tabName)
    // UI Milestone 81: opens the independent fullscreen karaoke window.
    signal openFullscreenLyricsRequested()
    signal expandNowPlaying()
    signal openEqualizer()
    signal openPartyView()
    signal partyTogglePlayPause()
    signal partySeekToMs(double posMs)
    signal partyNext()
    signal openDebugTraceRequested()
    signal openDownloadsRequested()
    signal openContinuityRequested()
    signal openCastRequested()
    signal openLocalFilesRequested(var track)

    readonly property bool isPartyMode: partyActive || (hasCtrl && audioController.partyModeActive)
    readonly property bool isPartyHost: isPartyMode && (partyIsHost || (hasCtrl && audioController.partyIsHost))
    readonly property bool canControlTransport: !isPartyMode || isPartyHost

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    // UI Milestone 66: casting state. When castController is absent (stub-based tests)
    // every property below degrades to the existing local-only behavior.
    // UI Milestone 70: true while another device holds the remote-control lease.
    property bool remoteControlled: false
    property string remoteControllerLabel: ""
    readonly property bool hasCast: typeof castController !== "undefined" && castController !== null
    readonly property bool castActive: hasCast && castController.casting
    readonly property bool castBusy: hasCast && castController.busy
    readonly property bool playActive: castActive
        ? (castController.transport === "PLAYING" || castController.transport === "BUFFERING")
        : (hasCtrl && audioController.playing)
    readonly property real playPositionMs: castActive ? castController.positionMs
                                                        : (hasCtrl ? audioController.positionMs : 0)
    readonly property real playDurationMs: castActive
        ? (castController.durationMs > 0 ? castController.durationMs : (hasCtrl ? audioController.durationMs : 0))
        : (hasCtrl ? audioController.durationMs : 0)
    readonly property var currentTrack: hasCtrl ? audioController.currentTrack : ({})
    readonly property bool hasTrack: hasCtrl ? audioController.hasCurrentTrack : false
    readonly property string currentTrackKey: {
        if (!hasTrack) return ""
        if (currentTrack.track_key && currentTrack.track_key.length > 0) return currentTrack.track_key
        if (currentTrack.recording_mbid && currentTrack.recording_mbid.length > 0) return currentTrack.recording_mbid
        var a = currentTrack.artist_name ? currentTrack.artist_name.toLowerCase().trim() : ""
        var t = currentTrack.title ? currentTrack.title.toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }
    readonly property bool currentTrackLiked: currentTrackKey.length > 0 && likedKeys && likedKeys[currentTrackKey] === true
    readonly property int transferCount: hasCtrl ? audioController.activeDownloadsCount : 0
    readonly property url coverUrl: {
        if (!hasTrack || !hasBridge) return ""
        var p = currentTrack.cover_path ? currentTrack.cover_path : ""
        return p.length > 0 ? coreBridge.toFileUrl(p) : ""
    }
    readonly property real progressFraction: {
        if (playDurationMs <= 0) return 0
        return Math.max(0, Math.min(1, playPositionMs / playDurationMs))
    }
    // UI Milestone 21: truthful buffered-ahead range. bufferedEndMs is an absolute media time
    // provided by the audio backend (mpv demuxer cache); -1 means the metric is unknown (e.g.
    // Qt Multimedia) and no fill is ever drawn from a guessed value.
    readonly property real bufferFraction: {
        if (!hasCtrl || !hasTrack || castActive) return -1
        var dur = audioController.durationMs
        if (dur <= 0) return -1
        var end = audioController.bufferedEndMs
        if (end === undefined || end === null || end < 0) return -1
        return Math.max(0, Math.min(1, end / dur))
    }
    readonly property real bufferAheadMs: {
        if (!hasCtrl || !hasTrack || bufferFraction < 0) return -1
        var dur = audioController.durationMs
        if (dur <= 0) return -1
        return Math.max(0, bufferFraction * dur - audioController.positionMs)
    }
    readonly property bool bufferVisible: {
        if (!hasCtrl || !hasTrack || castActive) return false
        if (!audioController.bufferState || audioController.bufferState !== "partial") return false
        if (bufferFraction <= 0) return false
        if (seekSlider.pressed) return false
        return (bufferFraction - progressFraction) > 0.001 && bufferFraction < 0.999
    }
    readonly property string bufferText: {
        if (!hasCtrl) return ""
        if (audioController.isBuffering) return audioController.bufferStatusText
        if (bufferVisible && bufferAheadMs >= 0 && bufferAheadMs < 10000) {
            if (!hasBridge) return qsTr("Low buffer")
            return qsTr("Low buffer • %1").arg(coreBridge.formatDurationMs(bufferAheadMs))
        }
        return ""
    }
    readonly property string seekAccessibleName: qsTr("Seek")
    // UI Milestone 64: selector indices track the authoritative core state.
    // UI Milestone 93: rows read the persisted Go-first preset arrays with
    // fixed defaults when an older core omits them.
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
    // UI Milestone 93.1: wheel devices may report angleDelta, pixelDelta, or
    // both (touchpads/smooth/high-resolution wheels often send pixelDelta only).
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
    // UI Milestone 93.2: cap wheel-driven value changes at one step per
    // interval per control so OS scroll speed/inertia cannot runaway-adjust.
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
        running: playerBar.hasCtrl && audioController.sleepTimerMode === "deadline"
        onTriggered: playerBar.comfortNowMs = Date.now()
    }
    readonly property string seekAccessibleDescription: {
        if (!hasCtrl) return ""
        var dur = playDurationMs
        var pos = playPositionMs
        var posText = hasBridge ? coreBridge.formatDurationMs(pos) : String(pos)
        var durText = hasBridge ? coreBridge.formatDurationMs(dur) : String(dur)
        var desc = qsTr("Position %1 of %2").arg(posText, durText)
        if (bufferFraction >= 0 && bufferAheadMs >= 0) {
            var aheadText = hasBridge ? coreBridge.formatDurationMs(bufferAheadMs) : String(bufferAheadMs)
            desc += qsTr(". Buffered ahead %1").arg(aheadText)
        }
        return desc
    }

    color: compactLayout ? Theme.bgElevated : Theme.bgCanvas
    border.color: Theme.borderSubtle
    border.width: 1
    clip: true
    implicitHeight: compactLayout ? Theme.miniPlayerHeight : Theme.playerBarHeight

    // Compact Mini-Player thin progress bar along top edge
    Rectangle {
        objectName: "miniSeekTrack"
        visible: playerBar.compactLayout
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        height: 2
        color: Theme.bgHover

        Rectangle {
            objectName: "miniSeekBuffered"
            visible: playerBar.bufferVisible
            anchors.top: parent.top
            anchors.bottom: parent.bottom
            x: playerBar.progressFraction * parent.width
            width: Math.max(0, (playerBar.bufferFraction - playerBar.progressFraction) * parent.width)
            color: Theme.bufferFill
        }

        Rectangle {
            objectName: "miniSeekPlayed"
            anchors.left: parent.left
            anchors.top: parent.top
            anchors.bottom: parent.bottom
            width: parent.width * playerBar.progressFraction
            color: Theme.accent
        }
    }

    // -----------------------------------------------------------------------
    // Compact Mobile Mini-Player (tapping opens full-screen NowPlayingSheet)
    // -----------------------------------------------------------------------
    RowLayout {
        visible: playerBar.compactLayout
        anchors.fill: parent
        anchors.topMargin: 2
        anchors.leftMargin: Theme.spaceSm
        anchors.rightMargin: Theme.spaceSm
        spacing: Theme.spaceSm

        // Tappable Track Info Region -> opens full-screen NowPlayingSheet
        Item {
            Layout.fillWidth: true
            Layout.fillHeight: true

            MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: playerBar.expandNowPlaying()
            }

            RowLayout {
                anchors.fill: parent
                spacing: Theme.spaceSm

                Rectangle {
                    width: Theme.touchTargetMin
                    height: Theme.touchTargetMin
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1
                    clip: true

                    Image {
                        id: miniArtImg
                        anchors.fill: parent
                        source: playerBar.coverUrl
                        fillMode: Image.PreserveAspectCrop
                        asynchronous: true
                        visible: status === Image.Ready
                    }

                    Icon {
                        anchors.centerIn: parent
                        visible: miniArtImg.status !== Image.Ready
                        name: "music_note"
                        size: Theme.iconMd
                        color: Theme.textMuted
                    }

                    // UI M90: the artwork opens the playing track's album.
                    MouseArea {
                        id: miniArtMouse
                        objectName: "playerBarArtworkCompact"
                        anchors.fill: parent
                        hoverEnabled: true
                        enabled: playerBar.hasTrack && !!(playerBar.currentTrack.album_mbid)
                        cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                        Accessible.role: Accessible.Button
                        Accessible.name: qsTr("Open the current album")
                        Accessible.description: enabled
                            ? qsTr("Opens the album of the track currently playing")
                            : qsTr("This track has no catalog album page; clicking opens Now Playing")
                        onClicked: playerBar.openAlbum(playerBar.currentTrack.album_mbid, { title: playerBar.currentTrack.album_title, artist_name: playerBar.currentTrack.artist_name, artist_mbid: playerBar.currentTrack.artist_mbid })

                        HoverToolTip {
                            text: miniArtMouse.enabled ? qsTr("Open the current album")
                                : qsTr("This track has no album page; clicking opens Now Playing")
                        }
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 2

                    Label {
                        Layout.fillWidth: true
                        text: playerBar.hasTrack && playerBar.currentTrack.title
                            ? playerBar.currentTrack.title
                            : qsTr("Nothing Playing")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                        elide: Text.ElideRight
                    }

                    Label {
                        objectName: "miniPlayerSubtitleLabel"
                        Layout.fillWidth: true
                        text: {
                            if (playerBar.hasCtrl && audioController.errorString.length > 0) {
                                return audioController.errorString
                            }
                            if (playerBar.hasTrack && playerBar.currentTrack.artist_name) {
                                return playerBar.currentTrack.artist_name
                            }
                            return qsTr("Tap to open Now Playing")
                        }
                        color: (playerBar.hasCtrl && audioController.errorString.length > 0)
                            ? Theme.statusError
                            : Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideRight

                        MouseArea {
                            id: miniErrHover
                            anchors.fill: parent
                            hoverEnabled: true
                            enabled: playerBar.hasCtrl && audioController.errorString.length > 0
                            cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                            onClicked: function(mouse) {
                                mouse.accepted = true
                                playerBar.openDebugTraceRequested()
                            }
                        }

                        HoverToolTip {
                            text: playerBar.hasCtrl ? (audioController.errorString + "\n\n" + qsTr("Click to open Resolver & Playback Trace")) : ""
                            tooltipEnabled: playerBar.hasCtrl && audioController.errorString.length > 0
                        }
                    }
                }
            }
        }

        // Touch-friendly Play / Pause (>= 44px)
        Button {
            id: miniPlayBtn
            objectName: "miniPlayerPlayButton"
            readonly property string accessibleName: playerBar.playActive ? qsTr("Pause") : qsTr("Play")
            Accessible.name: accessibleName
            enabled: playerBar.hasTrack && playerBar.canControlTransport
            implicitWidth: Theme.touchTargetMin
            implicitHeight: Theme.touchTargetMin
            onClicked: {
                if (playerBar.castActive) castController.togglePlayPause()
                else if (playerBar.isPartyMode) playerBar.partyTogglePlayPause()
                else if (playerBar.hasCtrl) audioController.togglePlayPause()
            }

            background: Rectangle {
                radius: Theme.radiusPill
                color: miniPlayBtn.enabled
                    ? (miniPlayBtn.hovered ? Theme.accentHover : Theme.textPrimary)
                    : Theme.bgHover
            }

            contentItem: Item {
                BusyIndicator {
                    anchors.centerIn: parent
                    implicitWidth: 20
                    implicitHeight: 20
                    visible: playerBar.hasCtrl && (audioController.resolving || audioController.isBuffering)
                    running: visible
                }

                Icon {
                    anchors.centerIn: parent
                    visible: !(playerBar.hasCtrl && (audioController.resolving || audioController.isBuffering))
                    name: playerBar.playActive ? "pause" : "play_arrow"
                    size: Theme.iconSm
                    color: miniPlayBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                }
            }

            HoverToolTip {
                text: miniPlayBtn.accessibleName
                shortcut: Shortcuts.label("playPause")
            }
        }

        // Touch-friendly Next (>= 44px)
        ToolButton {
            id: miniNextBtn
            objectName: "miniPlayerNextButton"
            readonly property string accessibleName: qsTr("Next track")
            Accessible.name: accessibleName
            enabled: playerBar.isPartyMode ? playerBar.isPartyHost : (playerBar.hasCtrl && audioController.canGoNext)
            implicitWidth: Theme.touchTargetMin
            implicitHeight: Theme.touchTargetMin
            onClicked: {
                if (playerBar.castActive) castController.next()
                else if (playerBar.isPartyMode) playerBar.partyNext()
                else if (playerBar.hasCtrl) audioController.next()
            }
            background: Rectangle {
                radius: Theme.radiusPill
                color: miniNextBtn.hovered && miniNextBtn.enabled ? Theme.bgHover : "transparent"
            }
            contentItem: Icon {
                name: "skip_next"
                size: Theme.iconSm
                color: miniNextBtn.enabled ? Theme.textPrimary : Theme.textMuted
            }

            HoverToolTip {
                text: miniNextBtn.accessibleName
                shortcut: Shortcuts.label("nextTrack")
            }
        }
    }

    // -----------------------------------------------------------------------
    // Full Desktop PlayerBar
    // -----------------------------------------------------------------------
    RowLayout {
        visible: !playerBar.compactLayout
        anchors.fill: parent
        anchors.leftMargin: Theme.spaceMd
        anchors.rightMargin: Theme.spaceMd
        spacing: Theme.spaceMd

        // Left: Artwork + Title/Artist + Like button
        RowLayout {
            Layout.preferredWidth: Math.min(260, Math.max(165, Math.round(playerBar.width * 0.21)))
            Layout.minimumWidth: 160
            Layout.maximumWidth: 270
            spacing: Theme.spaceSm
            clip: true

            Rectangle {
                width: playerBar.narrowDesktop ? 44 : 52
                height: playerBar.narrowDesktop ? 44 : 52
                radius: Theme.radiusSm
                color: Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1
                clip: true

                Image {
                    id: artImg
                    anchors.fill: parent
                    source: playerBar.coverUrl
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: true
                    visible: status === Image.Ready
                }

                Icon {
                    anchors.centerIn: parent
                    visible: artImg.status !== Image.Ready
                    name: "music_note"
                    size: Theme.iconLg
                    color: Theme.textMuted
                }

                // UI M90: the artwork opens the playing track's album.
                MouseArea {
                    id: artMouse
                    objectName: "playerBarArtworkWide"
                    anchors.fill: parent
                    hoverEnabled: true
                    enabled: playerBar.hasTrack && !!(playerBar.currentTrack.album_mbid)
                    cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                    Accessible.role: Accessible.Button
                    Accessible.name: qsTr("Open the current album")
                    Accessible.description: enabled
                        ? qsTr("Opens the album of the track currently playing")
                        : qsTr("This track has no catalog album page")
                    onClicked: playerBar.openAlbum(playerBar.currentTrack.album_mbid, { title: playerBar.currentTrack.album_title, artist_name: playerBar.currentTrack.artist_name, artist_mbid: playerBar.currentTrack.artist_mbid })

                    HoverToolTip {
                        text: artMouse.enabled ? qsTr("Open the current album")
                            : qsTr("This track has no album page")
                    }
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 60
                spacing: 2

                Label {
                    Layout.fillWidth: true
                    text: playerBar.hasTrack && playerBar.currentTrack.title
                        ? playerBar.currentTrack.title
                        : qsTr("Nothing Playing")
                    color: titleMouse.containsMouse && playerBar.hasTrack ? Theme.accentHover : Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    elide: Text.ElideRight

                    MouseArea {
                        id: titleMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        enabled: playerBar.hasTrack && !!(playerBar.currentTrack.album_mbid)
                        cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                        onClicked: playerBar.openAlbum(playerBar.currentTrack.album_mbid, { title: playerBar.currentTrack.album_title, artist_name: playerBar.currentTrack.artist_name, artist_mbid: playerBar.currentTrack.artist_mbid })
                    }
                }

                Label {
                    id: desktopSubLbl
                    objectName: "playerBarSubtitleLabel"
                    readonly property bool hasError: playerBar.hasCtrl && audioController.errorString.length > 0
                    Layout.fillWidth: true
                    text: {
                        if (hasError) {
                            return audioController.errorString
                        }
                        if (playerBar.hasTrack && playerBar.currentTrack.artist_name) {
                            return playerBar.currentTrack.artist_name
                        }
                        return qsTr("Select a track to start streaming")
                    }
                    color: hasError
                        ? Theme.statusError
                        : (artistMouse.containsMouse && playerBar.hasTrack ? Theme.textPrimary : Theme.textSecondary)
                    font.pixelSize: Theme.fontXs
                    font.underline: artistMouse.containsMouse && (hasError || (playerBar.hasTrack && !!(playerBar.currentTrack.artist_mbid)))
                    elide: Text.ElideRight

                    MouseArea {
                        id: artistMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        enabled: desktopSubLbl.hasError || (playerBar.hasTrack && !!(playerBar.currentTrack.artist_mbid))
                        cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                        onClicked: {
                            if (desktopSubLbl.hasError) {
                                playerBar.openDebugTraceRequested()
                            } else if (playerBar.hasTrack && playerBar.currentTrack.artist_mbid) {
                                playerBar.openArtist(playerBar.currentTrack.artist_mbid, { title: playerBar.currentTrack.artist_name })
                            }
                        }
                    }

                    HoverToolTip {
                        text: playerBar.hasCtrl ? (audioController.errorString + "\n\n" + qsTr("Click to open Resolver & Playback Trace")) : ""
                        tooltipEnabled: desktopSubLbl.hasError
                    }
                }
            }

            ToolButton {
                id: likeBtn
                objectName: "playerLikeButton"
                readonly property string accessibleName: playerBar.currentTrackLiked ? qsTr("Unlike current track") : qsTr("Like current track")
                Accessible.name: accessibleName
                visible: playerBar.hasTrack
                implicitWidth: 32
                implicitHeight: 32
                onClicked: playerBar.toggleLikeTrack(playerBar.currentTrack)
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: likeBtn.hovered ? Theme.bgHover : "transparent"
                }
                contentItem: Icon {
                    name: "favorite"
                    filled: playerBar.currentTrackLiked
                    size: Theme.iconMd
                    color: playerBar.currentTrackLiked ? Theme.accent : Theme.textSecondary
                }

                HoverToolTip {
                    text: likeBtn.accessibleName
                }
            }
        }

        // Center: Transport Controls + Scrubbable Seek Bar
        ColumnLayout {
            id: centerControls
            objectName: "centerControls"
            Layout.fillWidth: true
            Layout.minimumWidth: 215
            spacing: 4

            RowLayout {
                Layout.alignment: Qt.AlignHCenter
                spacing: Theme.spaceSm

                // Shuffle
                ToolButton {
                    id: shuffleBtn
                    objectName: "playerShuffleButton"
                    readonly property string accessibleName: qsTr("Shuffle queue")
                    Accessible.name: accessibleName
                    implicitWidth: 30
                    implicitHeight: 28
                    onClicked: if (playerBar.hasCtrl) audioController.toggleShuffle()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: shuffleBtn.hovered ? Theme.bgHover : "transparent"
                    }
                    contentItem: Icon {
                        name: "shuffle"
                        size: Theme.iconSm
                        color: (playerBar.hasCtrl && audioController.shuffle) ? Theme.accent : Theme.textSecondary
                    }
                    HoverToolTip { text: qsTr("Shuffle queue") }
                }

                // Previous
                ToolButton {
                    id: prevBtn
                    objectName: "playerPrevButton"
                    readonly property string accessibleName: qsTr("Previous track")
                    Accessible.name: accessibleName
                    enabled: !playerBar.isPartyMode && playerBar.hasCtrl && audioController.canGoPrevious
                    implicitWidth: 32
                    implicitHeight: 28
                    onClicked: {
                        if (playerBar.castActive) castController.previous()
                        else if (playerBar.hasCtrl) audioController.previous()
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: prevBtn.hovered && prevBtn.enabled ? Theme.bgHover : "transparent"
                    }
                    contentItem: Icon {
                        name: "skip_previous"
                        size: Theme.iconSm
                        color: prevBtn.enabled ? Theme.textPrimary : Theme.textMuted
                    }
                    HoverToolTip {
                        text: qsTr("Previous track")
                        shortcut: Shortcuts.label("prevTrack")
                    }
                }

                // Play / Pause primary pill
                Button {
                    id: playPauseBtn
                    objectName: "playerPlayPauseButton"
                    readonly property string accessibleName: playerBar.playActive ? qsTr("Pause") : qsTr("Play")
                    Accessible.name: accessibleName
                    enabled: playerBar.hasTrack && playerBar.canControlTransport
                    implicitWidth: 36
                    implicitHeight: 36
                    onClicked: {
                        if (playerBar.castActive) castController.togglePlayPause()
                        else if (playerBar.isPartyMode) playerBar.partyTogglePlayPause()
                        else if (playerBar.hasCtrl) audioController.togglePlayPause()
                    }

                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: playPauseBtn.enabled
                            ? (playPauseBtn.hovered ? Theme.accentHover : Theme.textPrimary)
                            : Theme.bgHover
                    }

                    contentItem: Item {
                        BusyIndicator {
                            anchors.centerIn: parent
                            implicitWidth: 20
                            implicitHeight: 20
                            visible: playerBar.hasCtrl && (audioController.resolving || audioController.isBuffering)
                            running: visible
                        }

                        Icon {
                            anchors.centerIn: parent
                            visible: !(playerBar.hasCtrl && (audioController.resolving || audioController.isBuffering))
                            name: playerBar.playActive ? "pause" : "play_arrow"
                            size: Theme.iconSm
                            color: playPauseBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                        }
                    }

                    HoverToolTip {
                        text: qsTr("Play or pause")
                        shortcut: Shortcuts.label("playPause")
                    }
                }

                // Next
                ToolButton {
                    id: nextBtn
                    objectName: "playerNextButton"
                    readonly property string accessibleName: qsTr("Next track")
                    Accessible.name: accessibleName
                    enabled: playerBar.isPartyMode ? playerBar.isPartyHost : (playerBar.hasCtrl && audioController.canGoNext)
                    implicitWidth: 32
                    implicitHeight: 28
                    onClicked: {
                        if (playerBar.castActive) castController.next()
                        else if (playerBar.isPartyMode) playerBar.partyNext()
                        else if (playerBar.hasCtrl) audioController.next()
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: nextBtn.hovered && nextBtn.enabled ? Theme.bgHover : "transparent"
                    }
                    contentItem: Icon {
                        name: "skip_next"
                        size: Theme.iconSm
                        color: nextBtn.enabled ? Theme.textPrimary : Theme.textMuted
                    }
                    HoverToolTip {
                        text: qsTr("Next track")
                        shortcut: Shortcuts.label("nextTrack")
                    }
                }

                // Repeat
                ToolButton {
                    id: repeatBtn
                    objectName: "playerRepeatButton"
                    readonly property string accessibleName: qsTr("Repeat mode: %1").arg(repeatBtn.repeatModeName)
                    Accessible.name: accessibleName
                    readonly property string repeatModeName: {
                        if (!playerBar.hasCtrl) return qsTr("Off")
                        if (audioController.repeatMode === "one") return qsTr("Track")
                        if (audioController.repeatMode === "all") return qsTr("All")
                        return qsTr("Off")
                    }
                    implicitWidth: 34
                    implicitHeight: 28
                    onClicked: if (playerBar.hasCtrl) audioController.cycleRepeatMode()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: repeatBtn.hovered ? Theme.bgHover : "transparent"
                    }
                    contentItem: Icon {
                        name: (playerBar.hasCtrl && audioController.repeatMode === "one") ? "repeat_one" : "repeat"
                        size: Theme.iconSm
                        color: (playerBar.hasCtrl && audioController.repeatMode !== "off") ? Theme.accent : Theme.textSecondary
                    }
                    HoverToolTip { text: qsTr("Repeat mode: %1").arg(repeatBtn.repeatModeName) }
                }
            }

            // UI Milestone 88: subtle read-only notice while an ephemeral YouTube
            // preview plays alongside an active album download. Non-interactive.
            Label {
                objectName: "playerTemporaryPreviewLabel"
                visible: playerBar.hasCtrl && audioController.temporaryPreview
                Layout.alignment: Qt.AlignHCenter
                Layout.maximumWidth: centerControls.width
                Layout.minimumWidth: 0
                text: qsTr("Temporary YouTube preview — album download continues")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                elide: Text.ElideRight
                Accessible.role: Accessible.StaticText
                Accessible.name: text
                Accessible.description: qsTr("Playback is using an ephemeral YouTube preview while the album download continues in the background.")
            }

            // Seek Slider Row
            RowLayout {
                Layout.fillWidth: true
                Layout.maximumWidth: 540
                Layout.alignment: Qt.AlignHCenter
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: playerBar.narrowDesktop ? 36 : 40
                    horizontalAlignment: Text.AlignRight
                    text: {
                        var pos = seekSlider.pressed ? seekSlider.value : playerBar.playPositionMs
                        return playerBar.hasBridge ? coreBridge.formatDurationMs(pos) : "0:00"
                    }
                    color: Theme.textSecondary
                    font.pixelSize: 11
                }

                Slider {
                    id: seekSlider
                    objectName: "seekSlider"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 90
                    enabled: playerBar.hasTrack && playerBar.canControlTransport && playerBar.playDurationMs > 0
                    from: 0
                    to: playerBar.playDurationMs > 0 ? playerBar.playDurationMs : 1
                    Accessible.name: playerBar.seekAccessibleName
                    Accessible.description: playerBar.seekAccessibleDescription
                    onPressedChanged: {
                        if (!pressed && playerBar.hasCtrl && enabled) {
                            if (playerBar.castActive) castController.seekToMs(Math.round(value))
                            else if (playerBar.isPartyMode) playerBar.partySeekToMs(Math.round(value))
                            else audioController.seekToMs(Math.round(value))
                        }
                    }

                    Binding on value {
                        when: !seekSlider.pressed
                        value: playerBar.hasCtrl ? Math.min(playerBar.playPositionMs, seekSlider.to) : 0
                    }

                    // UI Milestone 21: three layers (track / buffered ahead / played). Explicit
                    // geometry is required so QQuickControl does not stretch the background to the
                    // control height, and children bind to parent.width (never their own width).
                    background: Rectangle {
                        objectName: "seekTrack"
                        x: seekSlider.leftPadding
                        y: seekSlider.topPadding + seekSlider.availableHeight / 2 - height / 2
                        width: seekSlider.availableWidth
                        height: 4
                        radius: 2
                        color: seekSlider.enabled ? Theme.bgHover : Theme.borderSubtle

                        Rectangle {
                            id: seekPlayed
                            objectName: "seekPlayed"
                            x: 0
                            y: 0
                            height: parent.height
                            width: Math.max(0, Math.min(seekSlider.visualPosition * parent.width, parent.width))
                            radius: 2
                            color: seekSlider.enabled ? Theme.accent : Theme.textMuted
                        }

                        Rectangle {
                            objectName: "seekBuffered"
                            visible: playerBar.bufferVisible && seekSlider.enabled
                            x: Math.min(parent.width, seekPlayed.width + 1)
                            y: 0
                            height: parent.height
                            width: Math.max(0, Math.min(
                                (seekSlider.visualPosition + (playerBar.bufferFraction - playerBar.progressFraction)) * parent.width,
                                parent.width) - seekPlayed.width - 1)
                            radius: 2
                            color: Theme.bufferFill
                            Accessible.ignored: true
                        }

                        Accessible.ignored: true
                    }
                }

                Label {
                    Layout.preferredWidth: playerBar.narrowDesktop ? 36 : 40
                    text: {
                        var dur = playerBar.playDurationMs
                        return playerBar.hasBridge ? coreBridge.formatDurationMs(dur) : "--:--"
                    }
                    color: Theme.textSecondary
                    font.pixelSize: 11
                }
            }

        }

        // Right: Status & Telemetry Strip + Utility & Volume Controls
        ColumnLayout {
            id: rightZone
            Layout.alignment: Qt.AlignVCenter
            Layout.maximumWidth: Math.max(160, Math.round(playerBar.width * 0.44))
            spacing: 3

            RowLayout {
                id: statusStrip
                Layout.alignment: Qt.AlignRight
                Layout.maximumWidth: rightZone.Layout.maximumWidth
                spacing: 4
                clip: true
                visible: playerBar.hasStatusTelemetry

            // Live Listening Party Pill
            Button {
                id: partyPillBtn
                objectName: "playerPartyPill"
                visible: playerBar.isPartyMode
                implicitHeight: 22
                Accessible.name: playerBar.isPartyHost
                    ? qsTr("Listening Party — party host controls playback")
                    : qsTr("Listening Party — live synchronized playback")
                onClicked: playerBar.openPartyView()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: Theme.tintColor(Theme.accent, 0.22)
                    border.color: Theme.accent
                    border.width: 1
                }
                contentItem: RowLayout {
                    spacing: 4
                    Icon {
                        name: playerBar.isPartyHost ? "celebration" : "sync"
                        size: Theme.iconXs
                        color: Theme.accent
                    }
                    Label {
                        text: playerBar.isPartyHost ? qsTr("Party Host") : qsTr("Live Sync")
                        color: Theme.accent
                        font.pixelSize: 10
                        font.bold: true
                        leftPadding: 8
                        rightPadding: 8
                        verticalAlignment: Text.AlignVCenter
                    }
                }
                HoverToolTip {
                    text: {
                        var g = playerBar.partyGroupName.length > 0 ? playerBar.partyGroupName : qsTr("Listening Party")
                        var d = playerBar.hasCtrl ? Math.round(audioController.partyDriftMs) : 0
                        return qsTr("%1 • Drift: %2 ms — open the room").arg(g).arg(d)
                    }
                }
            }

            // Subtle Auto-Radio badge (with quick stop button)
            Rectangle {
                id: playerRadioBadge
                objectName: "playerRadioBadge"
                visible: playerBar.hasCtrl && audioController.radioActive
                implicitHeight: 22
                implicitWidth: radioBadgeRow.implicitWidth + 12
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.accent, 0.22)
                border.color: Theme.accent
                border.width: 1
                Accessible.role: Accessible.StaticText
                Accessible.name: qsTr("Auto-Radio: %1").arg(playerBar.hasCtrl && audioController.radioSeedLabel.length > 0 ? audioController.radioSeedLabel : qsTr("Radio"))
                Accessible.description: {
                    var parts = []
                    if (playerBar.hasCtrl) {
                        if (audioController.radioMode.length > 0) parts.push(qsTr("Mode: %1").arg(audioController.radioMode))
                        if (audioController.radioProvidersSummary.length > 0) parts.push(qsTr("via %1").arg(audioController.radioProvidersSummary))
                        if (audioController.radioDegraded) parts.push(qsTr("Degraded"))
                        if (audioController.radioWarning.length > 0) parts.push(audioController.radioWarning)
                    }
                    return parts.join(" • ")
                }
                HoverToolTip {
                    text: {
                        var parts = [qsTr("Auto-Radio")]
                        if (playerBar.hasCtrl) {
                            if (audioController.radioMode.length > 0) parts.push(qsTr("Mode: %1").arg(audioController.radioMode))
                            if (audioController.radioProvidersSummary.length > 0) parts.push(qsTr("via %1").arg(audioController.radioProvidersSummary))
                            if (audioController.radioDegraded) parts.push(qsTr("Degraded"))
                            if (audioController.radioWarning.length > 0) parts.push(audioController.radioWarning)
                        }
                        return parts.join(" • ")
                    }
                }

                RowLayout {
                    id: radioBadgeRow
                    anchors.centerIn: parent
                    spacing: 4

                    Icon {
                        name: "radio_button_checked"
                        size: Theme.iconXs
                        color: Theme.textPrimary
                    }

                    Label {
                        text: (playerBar.hasCtrl && audioController.radioSeedLabel.length > 0
                            ? audioController.radioSeedLabel
                            : qsTr("Radio"))
                        color: Theme.textPrimary
                        font.pixelSize: 10
                        font.bold: true
                        elide: Text.ElideRight
                        Layout.maximumWidth: 110
                    }

                    Icon {
                        name: "close"
                        size: Theme.iconXs
                        color: Theme.textSecondary

                        MouseArea {
                            objectName: "playerRadioStopButton"
                            anchors.fill: parent
                            cursorShape: Qt.PointingHandCursor
                            Accessible.name: qsTr("Stop radio")
                            Accessible.description: qsTr("Stops Auto-Radio and leaves the current queue untouched.")
                            onClicked: if (playerBar.hasCtrl) audioController.stopRadio()
                            HoverToolTip {
                                text: qsTr("Stop auto-radio")
                            }
                        }
                    }
                }
            }

            // UI Milestone 56: the restored session is visible but silent until Play.
            Rectangle {
                id: restoredSessionChip
                objectName: "playerRestoredSessionChip"
                readonly property bool restored: playerBar.hasCtrl && audioController.sessionRestored
                readonly property string notice: playerBar.hasCtrl ? audioController.sessionRestoreNotice : ""
                readonly property bool unavailable: restored && playerBar.hasCtrl && audioController.errorString.length > 0
                readonly property string noticeText: {
                    if (notice === "corrupt") return qsTr("Your previous session could not be restored")
                    if (notice === "unsupported_schema") return qsTr("Saved session is from a newer version and was not restored")
                    if (notice === "expired") return qsTr("Your previous session expired and was not restored")
                    return ""
                }
                readonly property string chipText: {
                    if (unavailable) return qsTr("Restored track is no longer available · Choose another track or a different source")
                    if (restored) {
                        var posMs = playerBar.hasCtrl ? audioController.restoredPositionMs : 0
                        var posText = playerBar.hasBridge ? coreBridge.formatDurationMs(posMs) : String(posMs)
                        return qsTr("Restored queue · Play continues at %1").arg(posText)
                    }
                    return noticeText
                }
                readonly property string accessibleDescription: {
                    if (unavailable) return qsTr("The saved queue was restored but this track has no playable source. Choose another track or pick a different source.")
                    if (restored) return qsTr("The queue, shuffle order and playhead were restored from this device. Playback is paused until you press Play.")
                    return qsTr("The saved playback session was not restored.")
                }
                visible: chipText.length > 0
                Layout.preferredWidth: Math.min(playerBar.wideDesktop ? 240 : 160, chipLabel.implicitWidth + Theme.spaceSm * 2)
                Layout.maximumWidth: playerBar.wideDesktop ? 240 : 160
                implicitHeight: 26
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.accent, 0.12)
                border.width: 1
                border.color: Theme.tintColor(Theme.accent, 0.35)
                Accessible.role: Accessible.StaticText
                Accessible.name: unavailable ? qsTr("Restored track unavailable")
                                             : (restored ? qsTr("Restored session") : qsTr("Session restore notice"))
                Accessible.description: accessibleDescription

                HoverToolTip {
                    text: restoredSessionChip.accessibleDescription
                }

                Label {
                    id: chipLabel
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceSm
                    anchors.rightMargin: Theme.spaceSm
                    text: restoredSessionChip.chipText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                    verticalAlignment: Text.AlignVCenter
                }
            }

            // UI Milestone 71: the continued session is visible but silent until Play.
            Rectangle {
                id: continuityChip
                objectName: "playerContinuityChip"
                readonly property bool continued: playerBar.hasCtrl && audioController.continuityRestored
                readonly property bool unavailable: continued && playerBar.hasCtrl && audioController.errorString.length > 0
                readonly property string sourceLabel: playerBar.hasCtrl ? audioController.continuitySourceLabel : ""
                readonly property int skippedCount: playerBar.hasCtrl ? audioController.continuitySkippedCount : 0
                readonly property string chipText: {
                    if (unavailable) return qsTr("Continued track is no longer available · Choose another track or a different source")
                    if (!continued) return ""
                    var posMs = playerBar.hasCtrl ? audioController.continuityPositionMs : 0
                    var posText = playerBar.hasBridge ? coreBridge.formatDurationMs(posMs) : String(posMs)
                    var source = sourceLabel.length > 0 ? sourceLabel : qsTr("your other device")
                    var base = qsTr("Continued from %1 · paused at %2").arg(source).arg(posText)
                    if (skippedCount > 0) base += " · " + qsTr("%1 tracks skipped").arg(skippedCount)
                    return base
                }
                readonly property string accessibleDescription: {
                    if (unavailable) return qsTr("The continued queue was loaded but this track has no playable source. Choose another track or pick a different source.")
                    if (continued) return qsTr("The queue and playhead were loaded from another of your devices. Playback is paused until you press Play, and that device is not controlled from here.")
                    return qsTr("No continued session.")
                }
                visible: chipText.length > 0 && !restoredSessionChip.visible
                Layout.preferredWidth: Math.min(playerBar.wideDesktop ? 240 : 160, contChipLabel.implicitWidth + Theme.spaceSm * 2)
                Layout.maximumWidth: playerBar.wideDesktop ? 240 : 160
                implicitHeight: 26
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.accent, 0.12)
                border.width: 1
                border.color: Theme.tintColor(Theme.accent, 0.35)
                Accessible.role: Accessible.StaticText
                Accessible.name: unavailable ? qsTr("Continued track unavailable") : qsTr("Continued session")
                Accessible.description: accessibleDescription

                HoverToolTip {
                    text: continuityChip.accessibleDescription
                }

                Label {
                    id: contChipLabel
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceSm
                    anchors.rightMargin: Theme.spaceSm
                    text: continuityChip.chipText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                    verticalAlignment: Text.AlignVCenter
                }
            }

            // Subtle Offline availability pill (distinct from original source provenance).
            Rectangle {
                id: offlinePill
                objectName: "playerOfflinePill"
                visible: playerBar.offlineModeActive
                    || (playerBar.hasCtrl && (audioController.streamIsLocal
                        || audioController.streamSourceLabel === "Offline Pinned"))
                implicitHeight: 22
                implicitWidth: offlinePillLbl.implicitWidth + 12
                radius: Theme.radiusPill
                color: Theme.tintColor(Theme.statusWarning, 0.20)
                border.color: Theme.statusWarning
                border.width: 1

                Label {
                    id: offlinePillLbl
                    objectName: "playerOfflineLabel"
                    anchors.centerIn: parent
                    text: qsTr("Offline")
                    color: Theme.textPrimary
                    font.pixelSize: 10
                    font.bold: true
                }
            }

            // Active Source / Codec Pill (opens Sources & Swarm Telemetry drawer)
            Button {
                id: sourceCodecPill
                objectName: "playerSourceChip"
                readonly property string qualityLabel: playerBar.hasCtrl
                    ? Theme.formatAudioQuality(
                          audioController.streamCodec,
                          audioController.streamBitrateKbps,
                          audioController.streamSampleRateHz,
                          audioController.streamBitDepth,
                          true)
                    : ""
                readonly property string originLabel: playerBar.hasCtrl
                    ? Theme.formatStreamOrigin(
                          audioController.streamTier,
                          audioController.streamProviderName,
                          audioController.streamSourceLabel,
                          audioController.streamDelivery,
                          audioController.streamProviderKind,
                          audioController.streamGroupName,
                          audioController.streamDebridProviderName,
                          true)
                    : ""
                readonly property string pillLabel: {
                    if (!playerBar.hasCtrl || audioController.currentStreamUrl.toString().length === 0) return ""
                    var parts = []
                    if (qualityLabel.length > 0) {
                        parts.push(qualityLabel)
                    }
                    if (originLabel.length > 0) {
                        parts.push(originLabel)
                    }
                    return parts.join(" • ")
                }
                visible: pillLabel.length > 0
                implicitHeight: 22
                Layout.maximumWidth: playerBar.wideDesktop ? 220 : (playerBar.mediumDesktop ? 160 : 120)
                Layout.minimumWidth: 0
                Accessible.name: pillLabel.length > 0
                    ? qsTr("Active stream: %1 — inspect source").arg(pillLabel)
                    : qsTr("Inspect the active stream source")
                onClicked: playerBar.toggleDrawerTab("Sources")
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: sourceCodecPill.hovered ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1
                }
                contentItem: Label {
                    text: sourceCodecPill.pillLabel
                    color: Theme.textPrimary
                    font.pixelSize: 10
                    font.bold: true
                    leftPadding: 8
                    rightPadding: 8
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    elide: Text.ElideRight
                    maximumLineCount: 1
                    clip: true
                }
                HoverToolTip {
                    text: {
                        var base = sourceCodecPill.pillLabel.length > 0
                            ? qsTr("%1 — inspect or switch active stream").arg(sourceCodecPill.pillLabel)
                            : qsTr("Active stream source — inspect or switch")
                        if (playerBar.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                                && audioController.streamIsLocal && audioController.streamSeedingActive
                                && playerBar.width < 1180) {
                            var seedingText = Theme.formatSeedingStatus(
                                audioController.streamSeedingActive,
                                audioController.streamUploadedBytes,
                                audioController.streamProviderKind,
                                audioController.streamDelivery,
                                true)
                            if (seedingText.length > 0) base += " • " + seedingText
                        }
                        return base
                    }
                }
            }

            // UI Milestone 89: reciprocal seeding status stays separate from the
            // Offline availability pill and the quality+origin chip.
            Label {
                id: seedingLabel
                objectName: "playerSeedingStatus"
                visible: playerBar.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                    && audioController.streamIsLocal
                    && audioController.streamSeedingActive
                    && playerBar.width >= 1180
                text: playerBar.hasCtrl && audioController.streamIsLocal && audioController.streamSeedingActive
                    ? Theme.formatSeedingStatus(audioController.streamSeedingActive,
                                                audioController.streamUploadedBytes,
                                                audioController.streamProviderKind,
                                                audioController.streamDelivery,
                                                true)
                    : ""
                color: Theme.textSecondary
                font.pixelSize: 9
                elide: Text.ElideRight
                Layout.maximumWidth: 140
            }

            VisibilityBadge {
                id: visBadge
                visibilityMode: playerBar.hasCtrl ? audioController.streamVisibility : ""
                seeders: playerBar.hasCtrl ? audioController.streamSeeders : -1
                compact: true
                visible: playerBar.width >= 1040 && playerBar.hasCtrl
                    && Theme.visibilityLabel(audioController.streamVisibility).length > 0
            }

            Rectangle {
                id: remoteChip
                objectName: "playerRemoteChip"
                visible: playerBar.remoteControlled
                implicitHeight: 24
                implicitWidth: remoteChipRow.implicitWidth + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.bgElevated
                border.color: Theme.accent
                border.width: 1
                Accessible.role: Accessible.StaticText
                Accessible.name: qsTr("Controlled by %1").arg(playerBar.remoteControllerLabel.length > 0
                                                               ? playerBar.remoteControllerLabel
                                                               : qsTr("another device"))
                Accessible.description: qsTr("Another device is controlling this player. Using this device's controls takes control back.")

                RowLayout {
                    id: remoteChipRow
                    anchors.centerIn: parent
                    spacing: Theme.spaceXs

                    Label {
                        objectName: "playerRemoteChipLabel"
                        text: qsTr("Controlled by %1").arg(playerBar.remoteControllerLabel.length > 0
                                                            ? playerBar.remoteControllerLabel
                                                            : qsTr("another device"))
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideRight
                        Layout.maximumWidth: playerBar.wideDesktop ? 140 : 90
                    }

                    ToolButton {
                        objectName: "playerRemoteTakeBack"
                        text: qsTr("Take back")
                        implicitHeight: 20
                        Accessible.name: qsTr("Take back control")
                        Accessible.description: qsTr("Stops remote commands and returns control to this device")
                        onClicked: {
                            if (playerBar.hasCtrl) audioController.takeBackRemoteControl()
                        }
                        HoverToolTip {
                            text: qsTr("Return control to this device")
                        }
                    }
                }

                HoverToolTip {
                    text: qsTr("Another device is controlling this player. Using this device's controls takes control back.")
                }
            }

            CastStatusChip {
                id: castChip
                visible: playerBar.castActive
                Layout.maximumWidth: playerBar.wideDesktop ? 180 : 120
            }
            }

            RowLayout {
                id: controlsStrip
                Layout.alignment: Qt.AlignRight
                spacing: playerBar.wideDesktop ? 3 : 2

            ToolButton {
                id: transfersBtn
                objectName: "transfersButton"
                visible: !playerBar.narrowDesktop
                readonly property string accessibleName: qsTr("Downloads and Transfers")
                Accessible.name: accessibleName
                Accessible.description: qsTr("Shows active downloads and transfers so you can follow or cancel them")
                implicitWidth: 34
                implicitHeight: 28
                onClicked: {
                    if (playerBar.hasBridge) {
                        transfersPopover.snapshot = coreBridge.transferTelemetry
                        transfersPopover.open()
                    }
                }
                HoverToolTip {
                    text: qsTr("Downloads & Transfers")
                    shortcut: ""
                }
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: transfersBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: RowLayout {
                    spacing: 2
                    Icon {
                        name: "swap_vert"
                        size: Theme.iconSm
                        color: playerBar.transferCount > 0 ? Theme.accent : Theme.textSecondary
                    }
                    Label {
                        visible: playerBar.transferCount > 0
                        text: playerBar.transferCount
                        color: Theme.accent
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }
                }
            }

            // UI Milestone 64: compact playback speed and sleep-timer controls.
            // UI Milestone 87: icon buttons with popup menus drive the exact
            // same audioController contract the selectors used.
            ToolButton {
                id: speedBtn
                objectName: "playerSpeedButton"
                visible: playerBar.wideDesktop
                implicitWidth: 32
                implicitHeight: 28
                Layout.alignment: Qt.AlignVCenter
                readonly property string accessibleName: qsTr("Playback speed")
                Accessible.name: accessibleName
                Accessible.description: qsTr("Current speed %1. Changing it applies immediately and is stored on this device.")
                    .arg(playerBar.hasCtrl ? audioController.playbackSpeed.toFixed(2) + "×" : "1.00×")
                onClicked: {
                    // UI M87.1: anchor above the button. This Qt build's popup
                    // positioner only slides the menu to fit the window (still
                    // overlapping the button), so the offset is explicit; the
                    // Instantiator builds items eagerly, keeping implicitHeight
                    // stable before the first open.
                    speedMenu.popup(speedBtn, 0, -speedMenu.implicitHeight)
                }
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: speedBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Icon {
                    name: "speed"
                    size: Theme.iconSm
                    color: playerBar.hasCtrl && audioController.playbackSpeed !== 1.0
                        ? Theme.accent
                        : (speedBtn.hovered ? Theme.textPrimary : Theme.textSecondary)
                }
                HoverToolTip {
                    text: playerBar.hasCtrl
                        ? qsTr("Current speed %1. Applies immediately and is stored on this device.")
                            .arg(audioController.playbackSpeed.toFixed(2) + "×")
                        : qsTr("Current speed 1.00. Applies immediately and is stored on this device.")
                }
                // UI Milestone 93: middle-click restores 1.00x without opening the menu.
                TapHandler {
                    acceptedButtons: Qt.MiddleButton
                    onTapped: {
                        if (playerBar.hasCtrl) audioController.resetPlaybackSpeedToDefault()
                    }
                }
                // UI Milestone 93: wheel nudges playback speed by 0.10x.
                // UI Milestone 93.1: a NoButton MouseArea receives every real
                // wheel event (including pixelDelta-only smooth/touchpad events
                // that WheelHandler drops on some platforms) without stealing
                // clicks or hover.
                MouseArea {
                    id: speedButtonWheelArea
                    property double lastWheelAdjustMs: 0
                    anchors.fill: parent
                    acceptedButtons: Qt.NoButton
                    onWheel: function(wheel) {
                        wheel.accepted = true
                        if (!playerBar.hasCtrl) return
                        var dir = playerBar.wheelDirection(wheel)
                        if (dir === 0 || !playerBar.wheelAdjustAllowed(speedButtonWheelArea)) return
                        if (dir > 0) audioController.nudgePlaybackSpeed(0.10)
                        else audioController.nudgePlaybackSpeed(-0.10)
                    }
                }
            }

            Menu {
                id: speedMenu
                objectName: "playerSpeedMenu"

                Instantiator {
                    model: 8
                    delegate: MenuItem {
                        id: speedItem
                        readonly property int slot: index
                        readonly property real value: playerBar.speedPresetAt(index)
                        readonly property string label: value.toFixed(2) + "×"
                        readonly property bool editable: index !== 3
                        objectName: "playerSpeedItem_" + index
                        text: label
                        checkable: true
                        checked: playerBar.speedIndex === index
                        onTriggered: {
                            if (playerBar.hasCtrl) {
                                audioController.userSetPlaybackSpeed(value)
                            }
                        }
                        // UI M87.1: right-edge check mark replaces the stock
                        // left indicator, which the overridden contentItem
                        // no longer reserves a lane for.
                        indicator: Icon {
                            objectName: speedItem.objectName + "_check"
                            visible: speedItem.checked
                            name: "check"
                            size: Theme.iconSm
                            color: Theme.accent
                            anchors.verticalCenter: speedItem.verticalCenter
                            anchors.right: speedItem.right
                            anchors.rightMargin: Theme.spaceMd
                        }
                        contentItem: RowLayout {
                            id: speedItemContent
                            property real rightPadding: Theme.iconSm + 2 * Theme.spaceMd
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                Layout.leftMargin: Theme.spaceMd
                                text: speedItem.text
                                font: speedItem.font
                                color: speedItem.checked ? Theme.accent : Theme.textPrimary
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                            }
                            ToolButton {
                                id: speedMinusBtn
                                objectName: speedItem.editable ? "playerSpeedItemMinus_" + index : ""
                                visible: speedItem.editable && (speedItem.hovered || speedItem.highlighted
                                    || speedMinusBtn.hovered || speedPlusBtn.hovered)
                                implicitWidth: 22
                                implicitHeight: 22
                                padding: 0
                                Accessible.name: qsTr("Decrease %1 by 0.05×").arg(speedItem.text)
                                Accessible.description: qsTr("Reduces this speed preset by 0.05×.")
                                contentItem: Icon {
                                    name: "remove"
                                    size: Theme.iconXs
                                    color: speedItem.checked ? Theme.accent : Theme.textPrimary
                                }
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: speedMinusBtn.hovered ? Theme.bgHover : "transparent"
                                }
                                onClicked: {
                                    if (playerBar.hasCtrl) audioController.adjustSpeedPreset(speedItem.slot, -0.05)
                                }
                                HoverToolTip { text: qsTr("Decrease %1 by 0.05×").arg(speedItem.text) }
                            }
                            ToolButton {
                                id: speedPlusBtn
                                objectName: speedItem.editable ? "playerSpeedItemPlus_" + index : ""
                                visible: speedItem.editable && (speedItem.hovered || speedItem.highlighted
                                    || speedMinusBtn.hovered || speedPlusBtn.hovered)
                                implicitWidth: 22
                                implicitHeight: 22
                                padding: 0
                                Accessible.name: qsTr("Increase %1 by 0.05×").arg(speedItem.text)
                                Accessible.description: qsTr("Adds 0.05× to this speed preset.")
                                contentItem: Icon {
                                    name: "add"
                                    size: Theme.iconXs
                                    color: speedItem.checked ? Theme.accent : Theme.textPrimary
                                }
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: speedPlusBtn.hovered ? Theme.bgHover : "transparent"
                                }
                                onClicked: {
                                    if (playerBar.hasCtrl) audioController.adjustSpeedPreset(speedItem.slot, 0.05)
                                }
                                HoverToolTip { text: qsTr("Increase %1 by 0.05×").arg(speedItem.text) }
                            }
                            Item {
                                Layout.preferredWidth: Theme.iconSm + 2 * Theme.spaceMd
                                Layout.preferredHeight: 1
                            }
                        }
                        // UI Milestone 93: middle-click resets an editable row
                        // to its slot default without activating or closing.
                        TapHandler {
                            acceptedButtons: Qt.MiddleButton
                            onTapped: {
                                if (speedItem.editable && playerBar.hasCtrl)
                                    audioController.resetSpeedPreset(speedItem.slot)
                            }
                        }
                        // UI Milestone 93: wheel adjusts the row by ±0.10x;
                        // slot 3 (1.00x) ignores the wheel.
                        MouseArea {
                            id: speedRowWheelArea
                            property double lastWheelAdjustMs: 0
                            anchors.fill: parent
                            acceptedButtons: Qt.NoButton
                            onWheel: function(wheel) {
                                wheel.accepted = true
                                if (!speedItem.editable || !playerBar.hasCtrl) return
                                var dir = playerBar.wheelDirection(wheel)
                                if (dir === 0 || !playerBar.wheelAdjustAllowed(speedRowWheelArea)) return
                                if (dir > 0) audioController.adjustSpeedPreset(speedItem.slot, 0.10)
                                else audioController.adjustSpeedPreset(speedItem.slot, -0.10)
                            }
                        }
                    }
                    onObjectAdded: function(index, object) { speedMenu.insertItem(index, object) }
                    onObjectRemoved: function(index, object) { speedMenu.removeItem(object) }
                }
            }

            ToolButton {
                id: sleepBtn
                objectName: "playerSleepTimerButton"
                visible: playerBar.wideDesktop
                implicitWidth: 32
                implicitHeight: 28
                Layout.alignment: Qt.AlignVCenter
                readonly property string accessibleName: qsTr("Sleep timer")
                Accessible.name: accessibleName
                Accessible.description: {
                    if (!playerBar.hasCtrl) return qsTr("Stop playback after a delay or at the end of the current track.")
                    if (audioController.sleepTimerMode === "deadline") {
                        var left = Math.max(0, Math.ceil(audioController.sleepTimerDeadlineUnix - playerBar.comfortNowMs / 1000))
                        return qsTr("Playback stops in %1 minutes. Choose Off to cancel.")
                            .arg(Math.max(1, Math.ceil(left / 60)))
                    }
                    if (audioController.sleepTimerMode === "end_of_track") {
                        return qsTr("Playback stops at the end of the current track. Choose Off to cancel.")
                    }
                    if (audioController.sleepTimerMode === "end_of_album") {
                        return qsTr("Playback stops at the end of the current album. Choose Off to cancel.")
                    }
                    return qsTr("Stop playback after a delay or at the end of the current track.")
                }
                onClicked: sleepMenu.popup(sleepBtn, 0, -sleepMenu.implicitHeight)
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: sleepBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Icon {
                    name: "bedtime"
                    size: Theme.iconSm
                    color: playerBar.hasCtrl && audioController.sleepTimerMode !== "off"
                        ? Theme.accent
                        : (sleepBtn.hovered ? Theme.textPrimary : Theme.textSecondary)
                }
                // Live state moved from the old selector's displayText.
                HoverToolTip {
                    text: {
                        if (playerBar.hasCtrl && audioController.sleepTimerMode === "deadline") {
                            var left = Math.max(0, Math.ceil(audioController.sleepTimerDeadlineUnix - playerBar.comfortNowMs / 1000))
                            return qsTr("Sleep %1m").arg(Math.max(1, Math.ceil(left / 60)))
                        }
                        if (playerBar.hasCtrl && audioController.sleepTimerMode === "end_of_track") {
                            return qsTr("Sleep @ end")
                        }
                        if (playerBar.hasCtrl && audioController.sleepTimerMode === "end_of_album") {
                            return qsTr("Sleep @ album end")
                        }
                        return qsTr("Sleep off")
                    }
                }
                // UI Milestone 93: middle-click disarms the timer without opening the menu.
                TapHandler {
                    acceptedButtons: Qt.MiddleButton
                    onTapped: {
                        if (playerBar.hasCtrl) audioController.cancelSleepTimer()
                    }
                }
            }

            Menu {
                id: sleepMenu
                objectName: "playerSleepTimerMenu"

                Instantiator {
                    model: 7
                    delegate: MenuItem {
                        id: sleepItem
                        readonly property int slot: index - 3
                        readonly property bool timed: index >= 3
                        readonly property int minutes: timed ? playerBar.sleepPresetAt(slot) : 0
                        objectName: "playerSleepTimerItem_" + index
                        text: index === 0 ? qsTr("Sleep off")
                            : (index === 1 ? qsTr("End of track")
                            : (index === 2 ? qsTr("End of album")
                            : qsTr("%1 min").arg(minutes)))
                        checkable: true
                        checked: playerBar.sleepTimerIndex === index
                        onTriggered: {
                            if (!playerBar.hasCtrl) return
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
                        // UI M87.1: right-edge check mark (see speed menu).
                        indicator: Icon {
                            objectName: sleepItem.objectName + "_check"
                            visible: sleepItem.checked
                            name: "check"
                            size: Theme.iconSm
                            color: Theme.accent
                            anchors.verticalCenter: sleepItem.verticalCenter
                            anchors.right: sleepItem.right
                            anchors.rightMargin: Theme.spaceMd
                        }
                        contentItem: RowLayout {
                            id: sleepItemContent
                            property real rightPadding: Theme.iconSm + 2 * Theme.spaceMd
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                Layout.leftMargin: Theme.spaceMd
                                text: sleepItem.text
                                font: sleepItem.font
                                color: sleepItem.checked ? Theme.accent : Theme.textPrimary
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                            }
                            ToolButton {
                                id: sleepMinusBtn
                                objectName: sleepItem.timed ? "playerSleepTimerItemMinus_" + index : ""
                                visible: sleepItem.timed && (sleepItem.hovered || sleepItem.highlighted
                                    || sleepMinusBtn.hovered || sleepPlusBtn.hovered)
                                implicitWidth: 22
                                implicitHeight: 22
                                padding: 0
                                Accessible.name: qsTr("Subtract 5 minutes from %1").arg(sleepItem.text)
                                Accessible.description: qsTr("Reduces this sleep timer preset by 5 minutes.")
                                contentItem: Icon {
                                    name: "remove"
                                    size: Theme.iconXs
                                    color: sleepItem.checked ? Theme.accent : Theme.textPrimary
                                }
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: sleepMinusBtn.hovered ? Theme.bgHover : "transparent"
                                }
                                onClicked: {
                                    if (playerBar.hasCtrl) audioController.adjustSleepPreset(sleepItem.slot, -5)
                                }
                                HoverToolTip { text: qsTr("Subtract 5 minutes from %1").arg(sleepItem.text) }
                            }
                            ToolButton {
                                id: sleepPlusBtn
                                objectName: sleepItem.timed ? "playerSleepTimerItemPlus_" + index : ""
                                visible: sleepItem.timed && (sleepItem.hovered || sleepItem.highlighted
                                    || sleepMinusBtn.hovered || sleepPlusBtn.hovered)
                                implicitWidth: 22
                                implicitHeight: 22
                                padding: 0
                                Accessible.name: qsTr("Add 5 minutes to %1").arg(sleepItem.text)
                                Accessible.description: qsTr("Adds 5 minutes to this sleep timer preset.")
                                contentItem: Icon {
                                    name: "add"
                                    size: Theme.iconXs
                                    color: sleepItem.checked ? Theme.accent : Theme.textPrimary
                                }
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: sleepPlusBtn.hovered ? Theme.bgHover : "transparent"
                                }
                                onClicked: {
                                    if (playerBar.hasCtrl) audioController.adjustSleepPreset(sleepItem.slot, 5)
                                }
                                HoverToolTip { text: qsTr("Add 5 minutes to %1").arg(sleepItem.text) }
                            }
                            Item {
                                Layout.preferredWidth: Theme.iconSm + 2 * Theme.spaceMd
                                Layout.preferredHeight: 1
                            }
                        }
                        // UI Milestone 93: middle-click resets a timed row to its
                        // slot default without activating or closing.
                        TapHandler {
                            acceptedButtons: Qt.MiddleButton
                            onTapped: {
                                if (sleepItem.timed && playerBar.hasCtrl)
                                    audioController.resetSleepPreset(sleepItem.slot)
                            }
                        }
                        // UI Milestone 93.1: wheel over a timed sleep row adjusts
                        // its preset by ±5 minutes; non-timed rows ignore it.
                        MouseArea {
                            id: sleepRowWheelArea
                            property double lastWheelAdjustMs: 0
                            anchors.fill: parent
                            acceptedButtons: Qt.NoButton
                            onWheel: function(wheel) {
                                wheel.accepted = true
                                if (!sleepItem.timed || !playerBar.hasCtrl) return
                                var dir = playerBar.wheelDirection(wheel)
                                if (dir === 0 || !playerBar.wheelAdjustAllowed(sleepRowWheelArea)) return
                                if (dir > 0) audioController.adjustSleepPreset(sleepItem.slot, 5)
                                else audioController.adjustSleepPreset(sleepItem.slot, -5)
                            }
                        }
                    }
                    onObjectAdded: function(index, object) { sleepMenu.insertItem(index, object) }
                    onObjectRemoved: function(index, object) { sleepMenu.removeItem(object) }
                }
            }

            ToolButton {
                id: eqBtn
                objectName: "playerEqButton"
                visible: playerBar.wideDesktop
                readonly property string accessibleName: qsTr("Open Equalizer")
                Accessible.name: accessibleName
                readonly property bool eqActive: playerBar.hasCtrl && audioController.eqEnabled && audioController.supportsEqualizer
                implicitWidth: 32
                implicitHeight: 28
                text: "EQ"
                onClicked: playerBar.openEqualizer()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: eqBtn.eqActive
                        ? Theme.tintColor(Theme.accent, 0.2)
                        : (eqBtn.hovered ? Theme.bgElevated : "transparent")
                    border.color: eqBtn.eqActive ? Theme.accent : "transparent"
                    border.width: eqBtn.eqActive ? 1 : 0
                }
                contentItem: Label {
                    text: eqBtn.text
                    color: eqBtn.eqActive ? Theme.accent : Theme.textSecondary
                    font.pixelSize: 10
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip {
                    text: {
                        if (!playerBar.hasCtrl) return qsTr("10-Band Equalizer")
                        var backendLabel = audioController.activeBackendName === "mpv" ? "libmpv" : "Qt Multimedia"
                        var rgText = audioController.replayGainMode === "off"
                            ? qsTr("ReplayGain: Off")
                            : (audioController.replayGainApplied
                                ? qsTr("ReplayGain: %1 dB (%2)").arg(audioController.activeReplayGainDb.toFixed(1)).arg(audioController.replayGainMode)
                                : qsTr("ReplayGain: %1 (no tags)").arg(audioController.replayGainMode))
                        return qsTr("10-Band Equalizer • Backend: %1 • %2").arg(backendLabel).arg(rgText)
                    }
                    shortcut: Shortcuts.label("openEqualizer")
                }
            }

            ToolButton {
                id: sourcesBtn
                objectName: "playerSourcesButton"
                visible: playerBar.wideDesktop
                readonly property string accessibleName: qsTr("Toggle Sources")
                Accessible.name: accessibleName
                implicitWidth: 28
                implicitHeight: 28
                text: "S"
                onClicked: playerBar.toggleDrawerTab("Sources")
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Sources")
                        ? Theme.bgHover
                        : (sourcesBtn.hovered ? Theme.bgElevated : "transparent")
                }
                contentItem: Label {
                    text: sourcesBtn.text
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Sources") ? Theme.accent : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip {
                    text: qsTr("Sources & Swarm Telemetry")
                    shortcut: Shortcuts.label("toggleSources")
                }
            }

            ToolButton {
                id: localFilesBtn
                objectName: "playerLocalFilesButton"
                visible: playerBar.wideDesktop
                readonly property string accessibleName: qsTr("Local files for the current track")
                Accessible.name: accessibleName
                implicitWidth: 28
                implicitHeight: 28
                enabled: playerBar.hasCtrl && audioController.hasCurrentTrack
                text: "F"
                onClicked: playerBar.openLocalFilesRequested(playerBar.hasCtrl ? audioController.currentTrack : ({}))
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: localFilesBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Label {
                    text: localFilesBtn.text
                    color: localFilesBtn.enabled ? Theme.textSecondary : Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip {
                    text: qsTr("Local files for the current track")
                }
            }

            ToolButton {
                id: lyricsBtn
                objectName: "playerLyricsButton"
                visible: playerBar.wideDesktop
                readonly property string accessibleName: qsTr("Toggle Synced Lyrics")
                Accessible.name: accessibleName
                implicitWidth: 28
                implicitHeight: 28
                text: "L"
                onClicked: playerBar.toggleDrawerTab("Lyrics")
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Lyrics")
                        ? Theme.bgHover
                        : (lyricsBtn.hovered ? Theme.bgElevated : "transparent")
                }
                contentItem: Label {
                    text: lyricsBtn.text
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Lyrics") ? Theme.accent : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip {
                    text: qsTr("Synced Lyrics")
                    shortcut: Shortcuts.label("toggleLyrics")
                }
            }

            ToolButton {
                id: fullscreenLyricsBtn
                objectName: "playerFullscreenLyricsButton"
                visible: playerBar.wideDesktop
                readonly property string accessibleName: qsTr("Open fullscreen lyrics")
                Accessible.name: accessibleName
                Accessible.description: qsTr("Opens the karaoke-style lyrics window on this screen. Escape closes it.")
                implicitWidth: 28
                implicitHeight: 28
                enabled: playerBar.hasCtrl
                onClicked: playerBar.openFullscreenLyricsRequested()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: fullscreenLyricsBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Icon {
                    name: "fullscreen"
                    size: Theme.iconSm
                    color: Theme.textSecondary
                }
                HoverToolTip {
                    text: qsTr("Fullscreen karaoke lyrics")
                    shortcut: Shortcuts.label("toggleFullscreenLyrics")
                }
            }



            ToolButton {
                id: devicesBtn
                objectName: "playerDevicesButton"
                readonly property string accessibleName: qsTr("Your devices")
                readonly property bool continuitySupported: {
                    if (!playerBar.hasBridge || !coreBridge.daemonCapabilities) return false
                    var caps = coreBridge.daemonCapabilities.continuity
                    return !!(caps && caps.supported === true)
                }
                readonly property bool continuityProbed: !!(playerBar.hasBridge
                    && coreBridge.daemonCapabilities && coreBridge.daemonCapabilities.probed === true)
                Accessible.name: accessibleName
                Accessible.description: qsTr("Shows what your other devices last reported playing, and lets you continue here, paused.")
                visible: playerBar.wideDesktop && playerBar.hasBridge && coreBridge.daemonConnected
                enabled: !continuityProbed || continuitySupported
                implicitWidth: 28
                implicitHeight: 28
                onClicked: playerBar.openContinuityRequested()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: devicesBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Icon {
                    name: "devices"
                    size: Theme.iconSm
                    color: devicesBtn.enabled ? Theme.textSecondary : Theme.textMuted
                }
                HoverToolTip {
                    text: !devicesBtn.enabled
                        ? qsTr("Update PeerPolis Core to use continuity.")
                        : qsTr("Your devices — continue from another device")
                }
            }

            ToolButton {
                id: castBtn
                objectName: "playerCastButton"
                readonly property string accessibleName: qsTr("Cast to a device")
                Accessible.name: accessibleName
                Accessible.description: qsTr("Play on a TV or speaker on your network, continuing from here.")
                visible: playerBar.hasCast
                enabled: !playerBar.isPartyMode && !playerBar.castBusy
                implicitWidth: 28
                implicitHeight: 28
                onClicked: playerBar.openCastRequested()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: playerBar.castActive
                        ? Theme.tintColor(Theme.accent, 0.18)
                        : (castBtn.hovered ? Theme.bgElevated : "transparent")
                    border.color: playerBar.castActive ? Theme.accent : "transparent"
                    border.width: playerBar.castActive ? 1 : 0
                }
                contentItem: Icon {
                    name: "cast"
                    size: Theme.iconSm
                    color: playerBar.castActive ? Theme.accent : Theme.textSecondary
                }
                HoverToolTip {
                    text: playerBar.isPartyMode
                        ? qsTr("Stop the party session before casting.")
                        : qsTr("Play on a TV or speaker on your network, continuing from here.")
                }
            }



            ToolButton {
                id: queueBtn
                objectName: "playerQueueButton"
                readonly property string accessibleName: qsTr("Toggle Play Queue")
                Accessible.name: accessibleName
                implicitWidth: 28
                implicitHeight: 28
                text: "Q"
                onClicked: playerBar.toggleDrawerTab("Queue")
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Queue")
                        ? Theme.bgHover
                        : (queueBtn.hovered ? Theme.bgElevated : "transparent")
                }
                contentItem: Label {
                    text: queueBtn.text
                    color: (playerBar.rightDrawerOpen && playerBar.activeDrawerTab === "Queue") ? Theme.accent : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip {
                    text: qsTr("Play Queue")
                    shortcut: Shortcuts.label("toggleQueue")
                }
            }

            ToolButton {
                id: moreControlsBtn
                objectName: "playerMoreControlsButton"
                visible: !playerBar.wideDesktop && !playerBar.compactLayout
                implicitWidth: 28
                implicitHeight: 28
                Accessible.name: qsTr("More playback controls")
                Accessible.description: qsTr("Opens speed, sleep timer, equalizer, lyrics, sources, local files, and device controls.")
                onClicked: moreControlsMenu.popup(moreControlsBtn, 0, -moreControlsMenu.implicitHeight)
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: moreControlsBtn.hovered ? Theme.bgElevated : "transparent"
                }
                contentItem: Icon {
                    name: "more_vert"
                    size: Theme.iconSm
                    color: moreControlsBtn.hovered ? Theme.textPrimary : Theme.textSecondary
                }
                HoverToolTip { text: qsTr("More playback controls") }
            }

            Menu {
                id: moreControlsMenu
                objectName: "playerMoreControlsMenu"

                MenuItem {
                    objectName: "playerMoreTransfersItem"
                    visible: playerBar.narrowDesktop
                    implicitHeight: playerBar.narrowDesktop ? 40 : 0
                    text: qsTr("Downloads & Transfers")
                    onClicked: {
                        if (playerBar.hasBridge) {
                            transfersPopover.snapshot = coreBridge.transferTelemetry
                            transfersPopover.open()
                        }
                    }
                }
                MenuItem {
                    objectName: "playerMoreSpeedItem"
                    text: qsTr("Playback speed (%1)…").arg(playerBar.hasCtrl
                        ? audioController.playbackSpeed.toFixed(2) + "×"
                        : "1.00×")
                    onClicked: speedMenu.popup(moreControlsBtn, 0, -speedMenu.implicitHeight)
                }
                MenuItem {
                    objectName: "playerMoreSleepItem"
                    text: qsTr("Sleep timer…")
                    onClicked: sleepMenu.popup(moreControlsBtn, 0, -sleepMenu.implicitHeight)
                }
                MenuItem {
                    objectName: "playerMoreEqItem"
                    text: qsTr("Equalizer")
                    onClicked: playerBar.openEqualizer()
                }
                MenuItem {
                    objectName: "playerMoreSourcesItem"
                    text: qsTr("Sources & Telemetry")
                    onClicked: playerBar.toggleDrawerTab("Sources")
                }
                MenuItem {
                    objectName: "playerMoreLocalFilesItem"
                    text: qsTr("Local Files")
                    enabled: playerBar.hasCtrl && audioController.hasCurrentTrack
                    onClicked: playerBar.openLocalFilesRequested(playerBar.hasCtrl ? audioController.currentTrack : ({}))
                }
                MenuItem {
                    objectName: "playerMoreLyricsItem"
                    text: qsTr("Synced Lyrics")
                    onClicked: playerBar.toggleDrawerTab("Lyrics")
                }
                MenuItem {
                    objectName: "playerMoreFullscreenLyricsItem"
                    text: qsTr("Fullscreen Lyrics")
                    enabled: playerBar.hasCtrl
                    onClicked: playerBar.openFullscreenLyricsRequested()
                }
                MenuItem {
                    objectName: "playerMoreDevicesItem"
                    visible: playerBar.hasBridge && coreBridge.daemonConnected
                    enabled: devicesBtn.enabled
                    text: qsTr("Your Devices")
                    onClicked: playerBar.openContinuityRequested()
                }
            }

            ToolButton {
                id: muteBtn
                objectName: "playerMuteButton"
                enabled: !playerBar.castActive
                readonly property string accessibleName: (playerBar.hasCtrl && audioController.muted) ? qsTr("Unmute") : qsTr("Mute")
                Accessible.name: accessibleName
                implicitWidth: 28
                implicitHeight: 28
                onClicked: if (playerBar.hasCtrl) audioController.toggleMute()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: muteBtn.hovered ? Theme.bgHover : "transparent"
                }
                contentItem: Icon {
                    name: (playerBar.hasCtrl && (audioController.muted || audioController.volume <= 0.01))
                        ? "volume_off"
                        : "volume_up"
                    size: Theme.iconSm
                    color: Theme.textSecondary
                }
                HoverToolTip {
                    text: playerBar.castActive
                        ? qsTr("Use the remote for %1.").arg(castController.deviceName)
                        : qsTr("Mute / Unmute")
                    shortcut: playerBar.castActive ? "" : Shortcuts.label("mute")
                }
            }

            Label {
                objectName: "playerMutedLabel"
                visible: playerBar.wideDesktop && playerBar.hasCtrl
                    && (audioController.muted || audioController.volume <= 0.01)
                text: qsTr("Muted")
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                font.bold: true
                Accessible.name: qsTr("Audio is muted")
            }

            Slider {
                id: volumeSlider
                objectName: "volumeSlider"
                visible: !playerBar.narrowDesktop
                enabled: !playerBar.castActive
                Layout.preferredWidth: playerBar.wideDesktop ? 82 : 64
                from: 0.0
                to: 1.0
                Accessible.name: qsTr("Volume")
                Accessible.description: qsTr("Current volume: %1%").arg(playerBar.hasCtrl
                    ? Math.round(audioController.volume * 100)
                    : Math.round(volumeSlider.value * 100))
                onMoved: {
                    if (playerBar.hasCtrl) {
                        audioController.setMuted(false)
                        audioController.setVolume(value)
                        playerBar.scheduleVolumeSave()
                    }
                }
                // UI Milestone 93: wheel over the player-bar volume adjusts by 0.05.
                MouseArea {
                    id: volumeWheelArea
                    property double lastWheelAdjustMs: 0
                    anchors.fill: parent
                    acceptedButtons: Qt.NoButton
                    enabled: !playerBar.castActive
                    onWheel: function(wheel) {
                        wheel.accepted = true
                        if (!playerBar.hasCtrl || playerBar.castActive) return
                        var dir = playerBar.wheelDirection(wheel)
                        if (dir === 0 || !playerBar.wheelAdjustAllowed(volumeWheelArea)) return
                        var next = Math.max(0, Math.min(1, audioController.volume + (dir > 0 ? 0.05 : -0.05)))
                        audioController.setMuted(false)
                        audioController.setVolume(next)
                        playerBar.scheduleVolumeSave()
                    }
                }

                Binding on value {
                    when: !volumeSlider.pressed
                    value: playerBar.hasCtrl ? audioController.volume : 0.8
                }
                HoverToolTip {
                    text: qsTr("Volume %1%").arg(playerBar.hasCtrl
                        ? Math.round(audioController.volume * 100)
                        : Math.round(volumeSlider.value * 100))
                }
            }
            }
        }
    }

    TransferStatusPopover {
        id: transfersPopover
        parent: playerBar
        snapshot: playerBar.hasBridge ? coreBridge.transferTelemetry : ({})
        onCancelOfflineRequested: function(scopeKey) {
            if (!playerBar.hasBridge) return
            var parts = scopeKey.split(":")
            var st = parts.length > 0 ? parts[0] : ""
            var sid = parts.length > 1 ? parts.slice(1).join(":") : ""
            coreBridge.callAsyncParams("offline.cancel", { scope_type: st, scope_id: sid })
        }
        onCancelAlbumCacheRequested: function(albumKey) {
            if (!playerBar.hasBridge) return
            coreBridge.callAsyncParams("cache.album.cancel", { album_key: albumKey })
        }
        onCancelCloudRequested: function(jobId) {
            if (!playerBar.hasBridge || !jobId) return
            coreBridge.callAsyncParams("debrid.cloud.cancel", { job_id: jobId })
        }
        onCancelTransferRequested: function(transferId) {
            if (!playerBar.hasBridge || !transferId) return
            coreBridge.callAsyncParams("transfers.close", { transfer_id: transferId })
        }
        onManageAllRequested: playerBar.openDownloadsRequested()
    }

    // UI Milestone 21: buffering / low-buffer text is an overlay, not a layout item. A reserved
    // row would not fit the 84 px desktop bar, and Layout children cannot be anchored. The chip is
    // non-interactive so drag/keyboard input continues to reach the seek slider.
    Rectangle {
        id: bufferStatusOverlay
        objectName: "bufferStatusOverlay"
        visible: playerBar.bufferText.length > 0 && !playerBar.compactLayout && !seekSlider.pressed
        z: 5
        height: 16
        width: Math.min(260, Math.max(72, playerBar.width - 16))
        radius: Theme.radiusPill
        color: Theme.bgElevated
        border.width: 1
        border.color: Theme.borderSubtle
        Accessible.ignored: true

        x: {
            var origin = seekSlider.mapToItem(playerBar, 0, 0)
            return Math.max(4, Math.min(playerBar.width - width - 4,
                                        origin.x + seekSlider.width / 2 - width / 2))
        }
        y: {
            var origin = seekSlider.mapToItem(playerBar, 0, 0)
            return Math.max(0, origin.y + seekSlider.height / 2 - height / 2)
        }

        Label {
            id: bufferStatusLabel
            objectName: "bufferStatusLabel"
            anchors.fill: parent
            anchors.leftMargin: 8
            anchors.rightMargin: 8
            text: playerBar.bufferText
            color: Theme.statusWarning
            font.pixelSize: 10
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            elide: Text.ElideRight
        }
    }
}
