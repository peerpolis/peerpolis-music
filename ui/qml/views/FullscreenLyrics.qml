import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window
import PeerPolis.Music

// UI Milestone 81: fullscreen karaoke lyrics.
//
// This is a renderer, never a data owner. The Go core normalizes LRC timing,
// AudioController owns the active line (`activeLyricIndex`), and this window
// binds state only. Opening or closing it performs no network request: lyrics
// are fetched by the controller on track activation, and the explicit "Load
// lyrics"/"Try again" buttons call audioController.reloadLyrics().
Window {
    id: fullscreenLyrics
    objectName: "fullscreenLyricsWindow"

    // Only `visibility` drives this window: mixing it with `visible` triggers a
    // QML "Conflicting properties" warning and an undefined show order.
    visibility: Window.Hidden
    // Starting size; Window.FullScreen takes over when the window is shown.
    width: 1280
    height: 720
    color: fullscreenLyrics.highContrast ? "#000000" : Theme.bgCanvas
    flags: Qt.Window

    // UI M81: platform accessibility preferences (set by Main.qml from the
    // platformAccessibility adapter). Defaults keep the surface usable when the
    // adapter is absent (older Qt, offscreen harnesses).
    property bool reduceMotion: false
    property bool highContrast: false
    property bool offline: false
    property var targetScreen: null

    // Auto-hiding chrome/cursor. chromeIdleMs is overridable for tests.
    property bool chromeIdle: false
    property int chromeIdleMs: 2500
    property bool userScrolling: false
    property int announceMinIntervalMs: 2000
    property string lastAnnouncement: ""
    property int _fontStep: 0
    property real _lastAnnounceMs: 0
    property bool _syncingScroll: false
    property int previewIndex: -1

    readonly property real fontScale: Math.max(0.8, Math.min(2.0, 1.0 + _fontStep * 0.15))
    readonly property bool animationsEnabled: !reduceMotion
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCast: typeof castController !== "undefined" && castController !== null
    readonly property bool castActive: hasCast && castController.casting
    readonly property real playPositionMs: castActive
        ? castController.positionMs
        : (hasCtrl ? audioController.positionMs : 0)
    readonly property real playDurationMs: castActive
        ? (castController.durationMs > 0 ? castController.durationMs : (hasCtrl ? audioController.durationMs : 0))
        : (hasCtrl ? audioController.durationMs : 0)
    readonly property var track: hasCtrl ? audioController.currentTrack : ({})
    readonly property string trackTitle: track && track.title ? String(track.title) : ""
    readonly property string trackArtist: track && track.artist_name ? String(track.artist_name) : ""
    readonly property string coverPath: track && track.cover_path ? String(track.cover_path) : ""
    readonly property url coverUrl: (coverPath.length > 0 && hasBridge) ? coreBridge.toFileUrl(coverPath) : ""
    readonly property string lyricsStatus: hasCtrl ? String(audioController.lyricsStatus || "") : "idle"
    readonly property string lyricsErrorCode: hasCtrl ? String(audioController.lyricsErrorCode || "") : ""
    readonly property int activeIndex: hasCtrl ? audioController.activeLyricIndex : -1
    // While the seek slider is dragged the highlight previews the destination
    // through the same controller algorithm (never a second timestamp search).
    readonly property int displayIndex: seekSlider.pressed ? previewIndex : activeIndex
    readonly property int lineCount: hasCtrl ? audioController.syncedLines.length : 0
    readonly property bool synced: hasCtrl && audioController.hasSyncedLyrics
    readonly property bool plain: hasCtrl && !audioController.hasSyncedLyrics
        && !audioController.isInstrumental && String(audioController.plainLyrics || "").length > 0
    readonly property bool instrumental: hasCtrl && !audioController.hasSyncedLyrics && audioController.isInstrumental
    readonly property bool loading: hasCtrl && (audioController.lyricsLoading || lyricsStatus === "loading")
    readonly property bool playing: castActive
        ? (castController.transport === "PLAYING" || castController.transport === "BUFFERING")
        : (hasCtrl && audioController.playing)
    readonly property bool paused: castActive
        ? (castController.transport === "PAUSED" || castController.transport === "PAUSED_PLAYBACK")
        : (hasCtrl && audioController.paused)
    readonly property bool providerDisabled: lyricsErrorCode === "lyrics_provider_disabled"
    readonly property bool failed: lyricsStatus === "unavailable" || lyricsStatus === "not_found"
    readonly property bool notFound: lyricsStatus === "not_found"
    readonly property bool unavailable: lyricsStatus === "unavailable"
    readonly property bool idle: lyricsStatus === "idle" || lyricsStatus.length === 0
    readonly property bool noTrack: !hasCtrl || trackTitle.length === 0
    readonly property bool showStatePanel: noTrack || loading || (!synced && !plain)
    readonly property string statusLabel: {
        if (noTrack) return qsTr("Nothing playing")
        if (loading) return qsTr("Loading lyrics")
        if (synced) return qsTr("Synced lyrics")
        if (instrumental) return qsTr("Instrumental")
        if (plain) return qsTr("Plain lyrics")
        if (notFound) return qsTr("No lyrics")
        if (unavailable) return qsTr("Lyrics unavailable")
        return qsTr("Lyrics")
    }
    readonly property string statusHint: {
        if (noTrack) return qsTr("Play a track to follow its lyrics here.")
        if (loading) return qsTr("Lyrics are loading from LRCLIB; this window made no request itself.")
        if (synced) return qsTr("The highlighted line follows playback. Click a line to seek.")
        if (instrumental) return qsTr("LRCLIB marks this recording as instrumental, so there is nothing to follow.")
        if (plain) return qsTr("Plain lyrics are shown because no timed lyrics are available.")
        if (notFound) return qsTr("LRCLIB has no lyrics for this track. Nothing was retried in the background.")
        if (offline) return qsTr("Lyrics cannot be fetched while offline; try again when you are back online.")
        return qsTr("Lyrics could not be loaded. Try again when the lyrics service is reachable.")
    }
    readonly property string stateTitle: {
        if (noTrack) return qsTr("Nothing playing")
        if (loading) return qsTr("Loading lyrics…")
        if (instrumental) return qsTr("Instrumental track")
        if (idle) return qsTr("Lyrics not loaded")
        if (providerDisabled) return qsTr("Lyrics are turned off")
        if (offline && unavailable) return qsTr("Lyrics unavailable offline")
        if (notFound) return qsTr("No lyrics found")
        return qsTr("Couldn't load lyrics")
    }
    readonly property string stateBody: {
        if (noTrack) return qsTr("Play a track to read its lyrics in fullscreen.")
        if (loading) return qsTr("Fetching synced and plain lyrics from LRCLIB. Opening this window never starts a request.")
        if (instrumental) return qsTr("LRCLIB marks this recording as instrumental, so there is no line to follow.")
        if (idle) return qsTr("Lyrics are requested when a track starts playing. Load them now with one click if you skipped that step.")
        if (providerDisabled) return qsTr("LRCLIB lyrics are disabled in Settings → Metadata. Turn them on to read lyrics here.")
        if (offline && unavailable) return qsTr("LRCLIB lyrics need a network connection. Try again when you're back online.")
        if (notFound) return qsTr("LRCLIB has no synced or plain lyrics for this track.")
        return qsTr("The lyrics service couldn't be reached. Nothing is fetched in the background.")
    }

    signal closed()
    signal openSettingsRequested()

    function requestOpen() {
        if (targetScreen) {
            screen = targetScreen
        }
        visibility = Window.FullScreen
        userScrolling = false
        chromeIdle = false
        chromeIdleTimer.restart()
        requestActivate()
        if (synced) {
            lyricsList.forceActiveFocus()
            if (activeIndex >= 0) {
                lyricsList.currentIndex = activeIndex
            }
        }
    }

    function requestClose() {
        if (!visible) {
            return
        }
        visibility = Window.Hidden
        closed()
    }

    // UI Milestone 68.1: route the application-local quit shortcut through the
    // shared DesktopIntegration flow so Main.requestDesktopQuit() surfaces the
    // main window and owns the confirmation dialog.
    function requestAppQuit() {
        if (typeof desktopIntegration !== "undefined" && desktopIntegration !== null) {
            desktopIntegration.requestQuit()
        }
    }

    function wakeChrome() {
        chromeIdle = false
        chromeIdleTimer.restart()
    }

    function suspendFollow() {
        if (!synced) {
            return
        }
        userScrolling = true
        resumeFollowTimer.restart()
        wakeChrome()
    }

    function resumeFollow() {
        userScrolling = false
        resumeFollowTimer.stop()
        followActiveLine()
    }

    function followActiveLine() {
        if (!synced || userScrolling) {
            return
        }
        if (activeIndex < 0 || activeIndex >= lyricsList.count) {
            return
        }
        lyricsList.currentIndex = activeIndex
        _syncingScroll = true
        lyricsList.positionViewAtIndex(activeIndex, ListView.Center)
        Qt.callLater(function() { fullscreenLyrics._syncingScroll = false })
    }

    function lineTextAt(index) {
        if (!hasCtrl || index < 0 || index >= lineCount) {
            return ""
        }
        var data = audioController.syncedLines[index]
        return data && data.text !== undefined ? String(data.text) : ""
    }

    function selectableIndexAt(index, step) {
        var i = index
        while (i >= 0 && i < lineCount) {
            if (fullscreenLyrics.lineTextAt(i).trim().length > 0) {
                return i
            }
            i += step
        }
        return -1
    }

    function moveSelection(step) {
        var from = lyricsList.currentIndex >= 0 ? lyricsList.currentIndex : activeIndex
        var next = selectableIndexAt(from + step, step)
        if (next < 0) {
            next = selectableIndexAt(lyricsList.currentIndex, step)
        }
        if (next < 0 && step > 0) {
            next = selectableIndexAt(0, 1)
        }
        if (next < 0 && step < 0) {
            next = selectableIndexAt(lineCount - 1, -1)
        }
        if (next >= 0) {
            lyricsList.currentIndex = next
            lyricsList.positionViewAtIndex(next, ListView.Contain)
        }
        suspendFollow()
    }

    function seekToSelectedLine() {
        var index = lyricsList.currentIndex
        if (!hasCtrl || index < 0) {
            return
        }
        if (lineTextAt(index).trim().length === 0) {
            return
        }
        // Leave review mode without recentering on the old line: the seek below
        // is what moves the highlight to the selected line.
        userScrolling = false
        resumeFollowTimer.stop()
        if (castActive && index < audioController.syncedLines.length) {
            var line = audioController.syncedLines[index]
            if (line && line.time_ms !== undefined) {
                castController.seekToMs(Math.round(Number(line.time_ms)))
                return
            }
        }
        audioController.seekToLyric(index)
    }

    function announceActiveLine() {
        if (!visible || !active || userScrolling || noTrack) {
            return
        }
        var text = lineTextAt(activeIndex).trim()
        if (text.length === 0) {
            return
        }
        var now = Date.now()
        if (now - _lastAnnounceMs < announceMinIntervalMs) {
            return
        }
        _lastAnnounceMs = now
        lastAnnouncement = text
        if (typeof surface.Accessible.announce === "function") {
            surface.Accessible.announce(qsTr("%1, line %2 of %3").arg(text).arg(activeIndex + 1).arg(lineCount))
        }
    }

    onActiveIndexChanged: {
        followActiveLine()
        announceTimer.restart()
    }
    onSyncedChanged: if (synced) followActiveLine()
    onVisibleChanged: {
        if (visible) {
            wakeChrome()
        } else {
            chromeIdleTimer.stop()
            resumeFollowTimer.stop()
            userScrolling = false
        }
    }
    onClosing: function(close) {
        close.accepted = false
        fullscreenLyrics.requestClose()
    }

    Timer {
        id: chromeIdleTimer
        interval: fullscreenLyrics.chromeIdleMs
        repeat: false
        onTriggered: {
            if (fullscreenLyrics.visible && fullscreenLyrics.playing) {
                fullscreenLyrics.chromeIdle = true
            }
        }
    }

    Timer {
        id: resumeFollowTimer
        interval: 5000
        repeat: false
        onTriggered: fullscreenLyrics.resumeFollow()
    }

    Timer {
        id: announceTimer
        interval: 300
        repeat: false
        onTriggered: fullscreenLyrics.announceActiveLine()
    }

    // Play/pause and the fullscreen toggle reuse the shared registry bindings.
    // They live in this window, so Main's window shortcuts are unaffected.
    Shortcut {
        objectName: "shortcut_playPause"
        sequences: Shortcuts.sequences("playPause")
        onActivated: {
            fullscreenLyrics.wakeChrome()
            if (fullscreenLyrics.castActive) castController.togglePlayPause()
            else if (fullscreenLyrics.hasCtrl) audioController.togglePlayPause()
        }
    }

    Shortcut {
        objectName: "shortcut_toggleFullscreenLyrics"
        sequences: Shortcuts.sequences("toggleFullscreenLyrics")
        onActivated: fullscreenLyrics.requestClose()
    }

    Shortcut {
        objectName: "shortcut_quitApp"
        sequences: Shortcuts.sequences("quitApp")
        enabled: Shortcuts.isEnabled("quitApp", ({}))
        onActivated: fullscreenLyrics.requestAppQuit()
    }

    Item {
        id: surface
        anchors.fill: parent
        focus: true

        Accessible.role: Accessible.Pane
        Accessible.name: qsTr("Fullscreen lyrics")

        Keys.onEscapePressed: function(event) {
            fullscreenLyrics.requestClose()
            event.accepted = true
        }
        Keys.onPressed: function(event) {
            fullscreenLyrics.wakeChrome()
            if (event.key === Qt.Key_Space && !event.isAutoRepeat) {
                if (fullscreenLyrics.castActive) castController.togglePlayPause()
                else if (fullscreenLyrics.hasCtrl) audioController.togglePlayPause()
                event.accepted = true
            }
        }

        // Background artwork + scrim. High contrast removes both so the only
        // content is text on a solid black canvas.
        Image {
            id: artwork
            objectName: "fullscreenLyricsArtwork"
            anchors.fill: parent
            visible: !fullscreenLyrics.highContrast && source.toString().length > 0
            source: fullscreenLyrics.coverUrl
            fillMode: Image.PreserveAspectCrop
            asynchronous: true
            opacity: 0.22
            Accessible.ignored: true
        }

        Rectangle {
            id: scrim
            objectName: "fullscreenLyricsScrim"
            anchors.fill: parent
            visible: !fullscreenLyrics.highContrast
            gradient: Gradient {
                GradientStop { position: 0.0; color: Theme.tintColor(Theme.accent, 0.20) }
                GradientStop { position: 0.55; color: Theme.tintColor(Theme.bgCanvas, 0.72) }
                GradientStop { position: 1.0; color: Theme.bgCanvas }
            }
            Accessible.ignored: true
        }

        // Pointer activity restores the chrome (and the arrow cursor) after the
        // idle timeout. NoButton means clicks pass through to the controls.
        MouseArea {
            id: pointerActivity
            objectName: "fullscreenLyricsPointerArea"
            anchors.fill: parent
            acceptedButtons: Qt.NoButton
            hoverEnabled: true
            cursorShape: fullscreenLyrics.chromeIdle ? Qt.BlankCursor : Qt.ArrowCursor
            onEntered: fullscreenLyrics.wakeChrome()
            onPositionChanged: fullscreenLyrics.wakeChrome()
            onWheel: fullscreenLyrics.wakeChrome()
        }

        // ---- Synced lyrics list -------------------------------------------------
        ListView {
            id: lyricsList
            objectName: "fullscreenLyricsList"
            anchors.top: topBar.bottom
            anchors.bottom: bottomBar.top
            anchors.left: parent.left
            anchors.right: parent.right
            visible: fullscreenLyrics.synced && !fullscreenLyrics.loading && lyricsList.count > 0
            clip: true
            spacing: Theme.spaceSm
            model: fullscreenLyrics.hasCtrl ? audioController.syncedLines : []
            topMargin: Math.max(0, height * 0.30)
            bottomMargin: Math.max(0, height * 0.30)
            activeFocusOnTab: visible && count > 0
            Accessible.role: Accessible.List
            Accessible.name: qsTr("Synced lyrics")
            Accessible.description: qsTr("The highlighted line follows playback. Use Up and Down to review, Enter to seek to the selected line, and Escape to close fullscreen lyrics.")

            onActiveFocusChanged: {
                if (activeFocus && count > 0 && (currentIndex < 0 || currentIndex >= count)) {
                    currentIndex = fullscreenLyrics.activeIndex >= 0 ? fullscreenLyrics.activeIndex : 0
                }
            }
            onMovementStarted: fullscreenLyrics.suspendFollow()
            onDragStarted: fullscreenLyrics.suspendFollow()
            onContentYChanged: {
                if (fullscreenLyrics.visible && !fullscreenLyrics._syncingScroll
                        && !fullscreenLyrics.userScrolling && moving) {
                    fullscreenLyrics.suspendFollow()
                }
            }
            Keys.onUpPressed: function(event) {
                fullscreenLyrics.moveSelection(-1)
                event.accepted = true
            }
            Keys.onDownPressed: function(event) {
                fullscreenLyrics.moveSelection(1)
                event.accepted = true
            }
            Keys.onReturnPressed: function(event) {
                fullscreenLyrics.seekToSelectedLine()
                event.accepted = true
            }
            Keys.onEnterPressed: function(event) {
                fullscreenLyrics.seekToSelectedLine()
                event.accepted = true
            }

            delegate: Item {
                id: lineRow
                required property int index
                required property var modelData
                readonly property string lineText: lineRow.modelData && lineRow.modelData.text !== undefined
                    ? String(lineRow.modelData.text) : ""
                readonly property bool isEmptyLine: lineRow.lineText.trim().length === 0
                readonly property bool isActive: lineRow.index === fullscreenLyrics.displayIndex
                readonly property bool isFocused: lyricsList.activeFocus && lyricsList.currentIndex === lineRow.index

                width: lyricsList.width
                height: lineRow.isEmptyLine
                    ? Math.round(Theme.spaceLg * fullscreenLyrics.fontScale)
                    : lineLabel.implicitHeight + Theme.spaceSm * 2

                Rectangle {
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceLg
                    anchors.rightMargin: Theme.spaceLg
                    radius: Theme.radiusMd
                    color: lineRow.isActive
                        ? Theme.tintColor(Theme.accent, fullscreenLyrics.highContrast ? 0.0 : 0.18)
                        : ((lineHover.containsMouse || lineRow.isFocused) && !lineRow.isEmptyLine
                            ? Theme.tintColor(Theme.textPrimary, 0.06) : "transparent")
                    border.width: lineRow.isActive ? 3 : 0
                    border.color: fullscreenLyrics.highContrast ? Theme.textPrimary : Theme.accent
                    Accessible.ignored: true
                }

                FocusRing {
                    visible: lineRow.isFocused && !lineRow.isEmptyLine
                    focused: lineRow.isFocused
                    selected: false
                    radius: Theme.radiusMd
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceLg
                    anchors.rightMargin: Theme.spaceLg
                }

                Label {
                    id: lineLabel
                    objectName: "fullscreenLyricsLine"
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceLg
                    anchors.rightMargin: Theme.spaceLg
                    anchors.topMargin: Theme.spaceSm
                    anchors.bottomMargin: Theme.spaceSm
                    visible: !lineRow.isEmptyLine
                    text: lineRow.lineText
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                    color: lineRow.isActive
                        ? Theme.textPrimary
                        : (lineRow.index < fullscreenLyrics.displayIndex ? Theme.textMuted : Theme.textSecondary)
                    font.pixelSize: Math.round((lineRow.isActive ? Theme.fontXl : Theme.fontLg) * fullscreenLyrics.fontScale)
                    font.bold: lineRow.isActive
                    opacity: lineRow.isActive ? 1.0 : 0.82
                    Behavior on opacity {
                        enabled: fullscreenLyrics.animationsEnabled
                        NumberAnimation { duration: 180 }
                    }
                    Accessible.role: Accessible.ListItem
                    Accessible.name: lineRow.isActive
                        ? qsTr("%1 (current line)").arg(lineRow.lineText)
                        : lineRow.lineText
                    Accessible.selected: lineRow.isActive
                }

                MouseArea {
                    id: lineHover
                    anchors.fill: parent
                    hoverEnabled: true
                    enabled: !lineRow.isEmptyLine
                    cursorShape: lineRow.isEmptyLine ? Qt.ArrowCursor : Qt.PointingHandCursor
                    onClicked: {
                        if (lineRow.isEmptyLine) {
                            return
                        }
                        lyricsList.currentIndex = lineRow.index
                        lyricsList.forceActiveFocus()
                        fullscreenLyrics.resumeFollow()
                        if (fullscreenLyrics.castActive && fullscreenLyrics.hasCtrl
                                && lineRow.index >= 0 && lineRow.index < audioController.syncedLines.length) {
                            var line = audioController.syncedLines[lineRow.index]
                            if (line && line.time_ms !== undefined) {
                                castController.seekToMs(Math.round(Number(line.time_ms)))
                                return
                            }
                        }
                        if (fullscreenLyrics.hasCtrl) {
                            audioController.seekToLyric(lineRow.index)
                        }
                    }
                }
            }

            ScrollBar.vertical: ScrollBar {
                policy: ScrollBar.AlwaysOff
            }
        }

        // ---- Plain lyrics fallback ---------------------------------------------
        ScrollView {
            id: plainScroll
            objectName: "fullscreenLyricsPlainScroll"
            anchors.top: topBar.bottom
            anchors.bottom: bottomBar.top
            anchors.left: parent.left
            anchors.right: parent.right
            visible: fullscreenLyrics.plain && !fullscreenLyrics.synced && !fullscreenLyrics.loading
            clip: true
            contentWidth: availableWidth

            Label {
                width: plainScroll.availableWidth
                leftPadding: Theme.spaceLg
                rightPadding: Theme.spaceLg
                topPadding: Theme.spaceMd
                bottomPadding: Theme.spaceMd
                text: fullscreenLyrics.hasCtrl ? audioController.plainLyrics : ""
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
                color: Theme.textSecondary
                font.pixelSize: Math.round(Theme.fontLg * fullscreenLyrics.fontScale)
                lineHeight: 1.5
                Accessible.role: Accessible.StaticText
                Accessible.name: qsTr("Plain lyrics")
                Accessible.description: qsTr("Plain lyrics have no timing, so no line is highlighted.")
            }
        }

        // ---- Instrumental / idle / loading / failure states --------------------
        ColumnLayout {
            id: statePanel
            objectName: "fullscreenLyricsStatePanel"
            anchors.top: topBar.bottom
            anchors.bottom: bottomBar.top
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.leftMargin: Theme.spaceLg
            anchors.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd
            visible: fullscreenLyrics.showStatePanel

            Item { Layout.fillHeight: true }

            Label {
                Layout.alignment: Qt.AlignHCenter
                text: fullscreenLyrics.stateTitle
                color: Theme.textPrimary
                font.pixelSize: Math.round(Theme.fontXl * fullscreenLyrics.fontScale)
                font.bold: true
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
            }

            Label {
                Layout.alignment: Qt.AlignHCenter
                Layout.fillWidth: true
                Layout.maximumWidth: 720
                text: fullscreenLyrics.stateBody
                color: Theme.textSecondary
                font.pixelSize: Math.round(Theme.fontMd * fullscreenLyrics.fontScale)
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.alignment: Qt.AlignHCenter
                spacing: Theme.spaceSm

                Button {
                    id: loadButton
                    objectName: "fullscreenLyricsLoadButton"
                    visible: fullscreenLyrics.idle && !fullscreenLyrics.noTrack && !fullscreenLyrics.loading
                    text: qsTr("Load lyrics")
                    Accessible.name: qsTr("Load lyrics")
                    Accessible.description: qsTr("Fetches lyrics for the current track from LRCLIB. Nothing is fetched until you press this.")
                    onClicked: {
                        fullscreenLyrics.wakeChrome()
                        if (fullscreenLyrics.hasCtrl) audioController.reloadLyrics()
                    }
                }

                Button {
                    id: retryButton
                    objectName: "fullscreenLyricsRetryButton"
                    visible: fullscreenLyrics.failed && !fullscreenLyrics.providerDisabled
                    text: qsTr("Try again")
                    Accessible.name: qsTr("Try again")
                    Accessible.description: qsTr("Requests the lyrics for this track again from LRCLIB.")
                    onClicked: {
                        fullscreenLyrics.wakeChrome()
                        if (fullscreenLyrics.hasCtrl) audioController.reloadLyrics()
                    }
                }

                Button {
                    id: openSettingsButton
                    objectName: "fullscreenLyricsOpenSettingsButton"
                    visible: fullscreenLyrics.providerDisabled
                    text: qsTr("Open Settings")
                    Accessible.name: qsTr("Open Settings")
                    Accessible.description: qsTr("Closes fullscreen lyrics and opens the lyrics provider setting.")
                    onClicked: fullscreenLyrics.openSettingsRequested()
                }

                Button {
                    id: followButton
                    objectName: "fullscreenLyricsFollowButton"
                    visible: fullscreenLyrics.userScrolling && fullscreenLyrics.synced
                    text: qsTr("Follow playback")
                    Accessible.name: qsTr("Follow playback")
                    Accessible.description: qsTr("Re-centers the highlighted line and resumes automatic following.")
                    onClicked: fullscreenLyrics.resumeFollow()
                }
            }

            Item { Layout.fillHeight: true }
        }

        // ---- Top chrome --------------------------------------------------------
        Rectangle {
            id: topBar
            objectName: "fullscreenLyricsTopBar"
            anchors.top: parent.top
            anchors.left: parent.left
            anchors.right: parent.right
            height: Math.round(72 * fullscreenLyrics.fontScale)
            color: fullscreenLyrics.highContrast ? "#000000" : Theme.tintColor(Theme.bgCanvas, 0.35)
            opacity: fullscreenLyrics.chromeIdle ? 0.0 : 1.0
            enabled: !fullscreenLyrics.chromeIdle
            visible: opacity > 0
            Behavior on opacity {
                enabled: fullscreenLyrics.animationsEnabled
                NumberAnimation { duration: 160 }
            }

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: Theme.spaceLg
                anchors.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 0

                    Label {
                        Layout.fillWidth: true
                        text: fullscreenLyrics.trackTitle.length > 0 ? fullscreenLyrics.trackTitle : qsTr("Nothing playing")
                        color: Theme.textPrimary
                        font.pixelSize: Math.round(Theme.fontLg * fullscreenLyrics.fontScale)
                        font.bold: true
                        elide: Text.ElideRight
                        Accessible.role: Accessible.Heading
                        Accessible.name: text
                    }

                    RowLayout {
                        spacing: Theme.spaceSm
                        Layout.fillWidth: true

                        Label {
                            text: fullscreenLyrics.trackArtist
                            visible: fullscreenLyrics.trackArtist.length > 0
                            color: Theme.textSecondary
                            font.pixelSize: Math.round(Theme.fontSm * fullscreenLyrics.fontScale)
                            elide: Text.ElideRight
                            Accessible.role: Accessible.StaticText
                            Accessible.name: text
                        }

                        Rectangle {
                            id: statusBadge
                            objectName: "fullscreenLyricsStatusBadge"
                            Layout.preferredHeight: Math.round(Theme.spaceLg * fullscreenLyrics.fontScale)
                            implicitWidth: statusLabel.implicitWidth + Theme.spaceSm
                            radius: Theme.radiusPill
                            color: fullscreenLyrics.highContrast
                                ? Theme.bgCanvas
                                : Theme.tintColor(Theme.accent, 0.16)
                            border.color: fullscreenLyrics.highContrast ? Theme.textPrimary : Theme.accent
                            border.width: 1
                            property bool hintStateBearing: true
                            readonly property string stateName: "lyricsStatus"
                            readonly property string stateHint: fullscreenLyrics.statusHint

                            Accessible.role: Accessible.StaticText
                            Accessible.name: qsTr("Lyrics status: %1").arg(fullscreenLyrics.statusLabel)
                            Accessible.description: fullscreenLyrics.statusHint

                            Label {
                                id: statusLabel
                                anchors.centerIn: parent
                                text: fullscreenLyrics.statusLabel
                                color: fullscreenLyrics.highContrast ? Theme.textPrimary : Theme.accent
                                font.pixelSize: Math.round(Theme.fontSm * fullscreenLyrics.fontScale)
                                font.bold: true
                                leftPadding: Theme.spaceSm
                                rightPadding: Theme.spaceSm
                            }

                            HoverToolTip {
                                text: fullscreenLyrics.statusHint
                            }
                        }
                    }
                }

                ToolButton {
                    id: fontDecreaseButton
                    objectName: "fullscreenLyricsFontDecreaseButton"
                    text: "A−"
                    enabled: fullscreenLyrics._fontStep > -2
                    implicitWidth: Theme.touchTargetMin
                    implicitHeight: Theme.touchTargetMin
                    Accessible.name: qsTr("Smaller lyrics text")
                    Accessible.description: qsTr("Decreases the lyrics text size for this session.")
                    onClicked: {
                        fullscreenLyrics.wakeChrome()
                        if (fullscreenLyrics._fontStep > -2) --fullscreenLyrics._fontStep
                    }
                    HoverToolTip {
                        text: qsTr("Decrease lyrics text size for this session")
                    }
                }

                ToolButton {
                    id: fontIncreaseButton
                    objectName: "fullscreenLyricsFontIncreaseButton"
                    text: "A+"
                    enabled: fullscreenLyrics._fontStep < 6
                    implicitWidth: Theme.touchTargetMin
                    implicitHeight: Theme.touchTargetMin
                    Accessible.name: qsTr("Larger lyrics text")
                    Accessible.description: qsTr("Increases the lyrics text size for this session.")
                    onClicked: {
                        fullscreenLyrics.wakeChrome()
                        if (fullscreenLyrics._fontStep < 6) ++fullscreenLyrics._fontStep
                    }
                    HoverToolTip {
                        text: qsTr("Increase lyrics text size for this session")
                    }
                }

                ToolButton {
                    id: closeButton
                    objectName: "fullscreenLyricsCloseButton"
                    implicitWidth: Theme.touchTargetMin
                    implicitHeight: Theme.touchTargetMin
                    Accessible.name: qsTr("Close fullscreen lyrics")
                    Accessible.description: qsTr("Returns to the main window. Escape does the same.")
                    onClicked: fullscreenLyrics.requestClose()
                    contentItem: Icon {
                        name: "close"
                        size: Theme.iconMd
                        color: Theme.textSecondary
                    }
                    HoverToolTip {
                        text: qsTr("Close fullscreen lyrics")
                    }
                }
            }
        }

        // ---- Bottom chrome: transport + seek -----------------------------------
        Rectangle {
            id: bottomBar
            objectName: "fullscreenLyricsBottomBar"
            anchors.bottom: parent.bottom
            anchors.left: parent.left
            anchors.right: parent.right
            height: Math.round(96 * Math.min(1.4, fullscreenLyrics.fontScale))
            color: fullscreenLyrics.highContrast ? "#000000" : Theme.tintColor(Theme.bgCanvas, 0.35)
            opacity: fullscreenLyrics.chromeIdle ? 0.0 : 1.0
            enabled: !fullscreenLyrics.chromeIdle
            visible: opacity > 0
            Behavior on opacity {
                enabled: fullscreenLyrics.animationsEnabled
                NumberAnimation { duration: 160 }
            }

            ColumnLayout {
                anchors.fill: parent
                anchors.leftMargin: Theme.spaceLg
                anchors.rightMargin: Theme.spaceLg
                anchors.topMargin: Theme.spaceSm
                anchors.bottomMargin: Theme.spaceSm
                spacing: Theme.spaceXs

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.preferredWidth: 48
                        horizontalAlignment: Text.AlignRight
                        text: fullscreenLyrics.hasBridge
                            ? coreBridge.formatDurationMs(seekSlider.pressed ? seekSlider.value : fullscreenLyrics.playPositionMs)
                            : "0:00"
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }

                    Slider {
                        id: seekSlider
                        objectName: "fullscreenLyricsSeekSlider"
                        Layout.fillWidth: true
                        enabled: (fullscreenLyrics.hasCtrl || fullscreenLyrics.castActive) && fullscreenLyrics.playDurationMs > 0
                        from: 0
                        to: fullscreenLyrics.playDurationMs > 0 ? fullscreenLyrics.playDurationMs : 1
                        Accessible.name: qsTr("Playback position")
                        Accessible.description: qsTr("Seeks within the current track. Release to apply; the highlighted line previews the destination while dragging.")
                        onPressedChanged: {
                            if (pressed) {
                                // User took over: suspend follow until the seek lands.
                                fullscreenLyrics.userScrolling = true
                                fullscreenLyrics.previewIndex = fullscreenLyrics.activeIndex
                            } else if (enabled) {
                                fullscreenLyrics.userScrolling = false
                                resumeFollowTimer.stop()
                                if (fullscreenLyrics.castActive) {
                                    castController.seekToMs(Math.round(value))
                                } else if (fullscreenLyrics.hasCtrl) {
                                    audioController.seekToMs(Math.round(value))
                                }
                            }
                        }
                        onValueChanged: {
                            if (pressed && fullscreenLyrics.hasCtrl) {
                                fullscreenLyrics.previewIndex = audioController.lyricLineIndexAt(Math.round(value))
                            }
                        }
                        Binding on value {
                            when: !seekSlider.pressed
                            value: (fullscreenLyrics.hasCtrl || fullscreenLyrics.castActive)
                                ? Math.min(fullscreenLyrics.playPositionMs, seekSlider.to) : 0
                        }
                    }

                    Label {
                        Layout.preferredWidth: 48
                        text: fullscreenLyrics.hasBridge
                            ? coreBridge.formatDurationMs(fullscreenLyrics.playDurationMs)
                            : "--:--"
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignHCenter
                    spacing: Theme.spaceMd

                    ToolButton {
                        id: previousButton
                        objectName: "fullscreenLyricsPreviousButton"
                        implicitWidth: Theme.touchTargetMin
                        implicitHeight: Theme.touchTargetMin
                        enabled: fullscreenLyrics.hasCtrl && audioController.canGoPrevious
                        Accessible.name: qsTr("Previous track")
                        Accessible.description: qsTr("Plays the previous track in the queue.")
                        onClicked: {
                            fullscreenLyrics.wakeChrome()
                            if (fullscreenLyrics.castActive) castController.previous()
                            else if (fullscreenLyrics.hasCtrl) audioController.previous()
                        }
                        contentItem: Icon {
                            name: "skip_previous"
                            size: Theme.iconLg
                            color: previousButton.enabled ? Theme.textPrimary : Theme.textMuted
                        }
                        HoverToolTip {
                            text: qsTr("Play the previous track")
                        }
                    }

                    ToolButton {
                        id: playPauseButton
                        objectName: "fullscreenLyricsPlayPauseButton"
                        implicitWidth: Theme.touchTargetMin
                        implicitHeight: Theme.touchTargetMin
                        enabled: fullscreenLyrics.castActive || (fullscreenLyrics.hasCtrl && !fullscreenLyrics.noTrack)
                        Accessible.name: fullscreenLyrics.playing ? qsTr("Pause") : qsTr("Play")
                        Accessible.description: qsTr("Toggles playback without leaving fullscreen lyrics. Space does the same.")
                        onClicked: {
                            fullscreenLyrics.wakeChrome()
                            if (fullscreenLyrics.castActive) castController.togglePlayPause()
                            else if (fullscreenLyrics.hasCtrl) audioController.togglePlayPause()
                        }
                        contentItem: Icon {
                            name: fullscreenLyrics.playing ? "pause" : "play_arrow"
                            size: Theme.iconLg
                            color: playPauseButton.enabled ? Theme.accent : Theme.textMuted
                        }
                        HoverToolTip {
                            text: fullscreenLyrics.playing ? qsTr("Pause playback") : qsTr("Resume playback")
                        }
                    }

                    ToolButton {
                        id: nextButton
                        objectName: "fullscreenLyricsNextButton"
                        implicitWidth: Theme.touchTargetMin
                        implicitHeight: Theme.touchTargetMin
                        enabled: fullscreenLyrics.hasCtrl && audioController.canGoNext
                        Accessible.name: qsTr("Next track")
                        Accessible.description: qsTr("Plays the next track in the queue.")
                        onClicked: {
                            fullscreenLyrics.wakeChrome()
                            if (fullscreenLyrics.castActive) castController.next()
                            else if (fullscreenLyrics.hasCtrl) audioController.next()
                        }
                        contentItem: Icon {
                            name: "skip_next"
                            size: Theme.iconLg
                            color: nextButton.enabled ? Theme.textPrimary : Theme.textMuted
                        }
                        HoverToolTip {
                            text: qsTr("Play the next track")
                        }
                    }
                }
            }
        }
    }
}
