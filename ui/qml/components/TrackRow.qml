import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: row
    objectName: "trackRow"

    property int rowIndex: -1
    property int trackNumber: 0
    property string title: ""
    property string artistName: ""
    property string albumTitle: ""
    property url coverUrl: ""
    property double durationMs: 0
    property string durationText: ""
    property string availabilityTier: "unknown"
    property bool showCover: false
    property bool showAlbum: true
    // UI Milestone 18: now-playing state is derived from the single reactive predicate
    // (NowPlayingScope) instead of being a per-view binding. `forcedCurrent`/`forcedPaused`
    // exist only so tests and design previews can pin the visual state without a controller.
    property bool forcedCurrent: false
    property bool forcedPaused: false
    readonly property bool isCurrent: forcedCurrent || nowPlaying.isCurrent
    readonly property bool isCurrentPaused: isCurrent && (forcedCurrent ? forcedPaused : nowPlaying.isPaused)
    readonly property bool isPlaying: isCurrent
    property bool isLiked: false
    property bool isPinned: false
    // UI Milestone 29: device-local truth projected by Go ("downloaded" | "cached" | "").
    property string localState: ""
    property string trackKey: ""
    property string recordingMbid: ""
    property string albumMbid: ""
    property string artistMbid: ""
    property string downloadStatus: ""
    property int downloadPercent: -1
    property string downloadText: ""
    property bool partyModeActive: false
    property bool partyIsHost: false
    property bool keyboardFocused: false
    property bool selected: false
    // UI Milestone 80: optional derived hashtag chips for this track.
    property var hashtags: []
    property bool showHashtags: false

    readonly property string accessibleName: {
        var parts = []
        if (row.title.length > 0) parts.push(row.title)
        if (row.artistName.length > 0) parts.push(row.artistName)
        if (row.effectiveDurationText.length > 0 && row.effectiveDurationText !== "--:--") {
            parts.push(row.effectiveDurationText)
        }
        if (row.isCurrent) parts.push(row.isCurrentPaused ? qsTr("Paused") : qsTr("Now playing"))
        if (row.localState === "downloaded") parts.push(qsTr("Downloaded to this device"))
        else if (row.localState === "cached") parts.push(qsTr("Available on this device, cached"))
        if (row.availabilityTier.length > 0) parts.push(row.availabilityAccessibleName)
        return parts.join(", ")
    }

    Accessible.role: Accessible.ListItem
    Accessible.name: row.accessibleName
    Accessible.selected: row.selected

    readonly property int effectiveTrackNumber: trackNumber > 0 ? trackNumber : (rowIndex >= 0 ? rowIndex + 1 : 0)
    readonly property string effectiveDurationText: {
        if (durationText && durationText.length > 0 && durationText !== "--:--") {
            return durationText
        }
        if (durationMs > 0) {
            var totalSec = Math.floor(durationMs / 1000)
            var hours = Math.floor(totalSec / 3600)
            var mins = Math.floor((totalSec % 3600) / 60)
            var secs = totalSec % 60
            var secStr = secs < 10 ? ("0" + secs) : String(secs)
            if (hours > 0) {
                var minStr = mins < 10 ? ("0" + mins) : String(mins)
                return hours + ":" + minStr + ":" + secStr
            }
            return mins + ":" + secStr
        }
        return "--:--"
    }
    readonly property bool showAlbumColumn: row.showAlbum && row.albumTitle.length > 0 && row.width > 560
    readonly property bool compactRow: row.width > 0 && row.width < 420
    readonly property string availabilityAccessibleName: {
        switch (row.availabilityTier) {
        case "local": return qsTr("Local source available")
        case "private_group": return qsTr("Private group source available")
        case "public_group": return qsTr("Public group source available")
        case "external": return qsTr("External addon source available")
        default: return qsTr("Catalog entry only")
        }
    }
    readonly property string effectiveSubtitle: {
        if (!row.showAlbumColumn && row.showAlbum && row.albumTitle.length > 0) {
            return row.artistName.length > 0 ? (row.artistName + " • " + row.albumTitle) : row.albumTitle
        }
        return row.artistName
    }

    // UI Milestone 18: the only consumer of the AudioController now-playing contract for
    // track rows. Reading currentTrackRevision/nowPlayingActive inside the scope registers
    // the NOTIFY dependency, so the row re-evaluates on every playback transition.
    NowPlayingScope {
        id: nowPlaying
        trackKey: row.trackKey
        recordingMbid: row.recordingMbid
        artistName: row.artistName
        title: row.title
    }

    signal clicked()
    signal playRequested()
    signal artistClicked()
    signal likeToggled()
    signal playNextRequested()
    signal addToQueueRequested()
    signal chooseStreamSourceRequested()
    signal addToPlaylistRequested()
    signal pinOfflineRequested()
    signal unpinOfflineRequested()
    signal startRadioRequested()
    signal addToPartyQueueRequested()
    signal playInPartyRequested()
    signal openAlbumRequested(string mbid, var hint)
    signal openArtistRequested(string mbid, var hint)
    signal hashtagSelected(string key)

    function trackKeyValue() {
        if (row.trackKey.length > 0) return row.trackKey
        return ""
    }

    function openTrackMenu(x, y) {
        trackMenu.openFor(row, buildActions(), x, y)
    }

    function buildActions() {
        var pinnedLabel = row.isPinned ? qsTr("Remove Offline Download") : qsTr("Download for Offline")
        var actions = [
            { id: "play_now", label: qsTr("Play Now") },
            { id: "play_next", label: qsTr("Play Next") },
            { id: "add_queue", label: qsTr("Add to Queue") },
            { id: "choose_source", label: qsTr("Choose Stream Source...") },
            { id: "rate", label: qsTr("Rate…") }
        ]
        if (row.partyModeActive) {
            actions.push({ id: "add_party", label: qsTr("Add to Party Queue") })
            actions.push({ id: "play_party", label: qsTr("Play in Party"), enabled: row.partyIsHost,
                           reason: qsTr("Only the party host can change the playing track.") })
        }
        actions.push({ separator: true })
        actions.push({ id: "offline", label: pinnedLabel, enabled: row.downloadStatus.length === 0,
                       reason: qsTr("Download is already running."), destructive: row.isPinned })
        actions.push({ id: "playlist", label: qsTr("Add to Playlist...") })
        actions.push({ id: "radio", label: qsTr("Start Radio") })
        actions.push({ separator: true })
        actions.push({ id: "go_album", label: qsTr("Go to Album"), enabled: row.albumMbid.length > 0,
                       reason: qsTr("No album for this track.") })
        actions.push({ id: "go_artist", label: qsTr("Go to Artist"), enabled: row.artistMbid.length > 0,
                       reason: qsTr("No artist for this track.") })
        if (row.hashtags && row.hashtags.length > 0) {
            actions.push({ separator: true })
            for (var tagIndex = 0; tagIndex < row.hashtags.length && tagIndex < 6; ++tagIndex) {
                var tag = row.hashtags[tagIndex]
                if (!tag || !tag.key) continue
                actions.push({
                    id: "tag:" + String(tag.key),
                    label: "#" + String(tag.label || tag.key)
                })
            }
        }
        actions.push({ separator: true })
        actions.push({ id: "copy_info", label: qsTr("Copy \"Artist - Title\""), enabled: row.title.length > 0 })
        actions.push({ id: "copy_mbid", label: qsTr("Copy MusicBrainz ID"), enabled: row.recordingMbid.length > 0 })
        return actions
    }


    implicitWidth: 240
    readonly property bool hasVisibleHashtags: row.showHashtags && row.hashtags.length > 0
    implicitHeight: row.hasVisibleHashtags ? 72 : 54
    clip: true
    radius: Theme.radiusSm
    color: (rowHover.containsMouse || row.keyboardFocused) ? Theme.bgHover : (row.isPlaying ? Theme.tintColor(Theme.accent, 0.08) : "transparent")

    FocusRing {
        focused: row.keyboardFocused
        selected: row.selected
        radius: row.radius
    }

    MouseArea {
        id: rowHover
        objectName: "trackRowClickArea"
        anchors.fill: parent
        hoverEnabled: true
        acceptedButtons: Qt.LeftButton | Qt.RightButton
        cursorShape: Qt.PointingHandCursor
        property bool longPressFired: false
        onClicked: function(mouse) {
            if (mouse.button === Qt.RightButton) {
                row.openTrackMenu(mouse.x, mouse.y)
                return
            }
            if (row.longPressFired) {
                row.longPressFired = false
                return
            }
            row.clicked()
        }
        onDoubleClicked: row.playRequested()
        onPressAndHold: function(mouse) {
            row.longPressFired = true
            row.openTrackMenu(mouse.x, mouse.y)
        }
    }

    ContextMenuHelper {
        id: trackMenu
        onActionTriggered: function(actionId) {
            if (actionId === "play_now") row.playRequested()
            else if (actionId === "play_next") row.playNextRequested()
            else if (actionId === "add_queue") row.addToQueueRequested()
            else if (actionId === "choose_source") row.chooseStreamSourceRequested()
            else if (actionId === "add_party") row.addToPartyQueueRequested()
            else if (actionId === "play_party") row.playInPartyRequested()
            else if (actionId === "offline") {
                if (row.isPinned) row.unpinOfflineRequested()
                else row.pinOfflineRequested()
            } else if (actionId === "playlist") row.addToPlaylistRequested()
            else if (actionId === "radio") row.startRadioRequested()
            else if (actionId === "go_album") row.openAlbumRequested(row.albumMbid, { title: row.albumTitle, artist_name: row.artistName })
            else if (actionId === "go_artist") row.openArtistRequested(row.artistMbid, { title: row.artistName })
            else if (actionId.indexOf("tag:") === 0) row.hashtagSelected(actionId.slice(4))
            else if (actionId === "copy_info") {
                trackMenu.copyViaCore("clipboard.track", {
                    track_key: row.trackKey, recording_mbid: row.recordingMbid,
                    title: row.title, artist_name: row.artistName, album_title: row.albumTitle,
                    field: "info"
                }, qsTr("Copied artist and title."))
            } else if (actionId === "copy_mbid") {
                trackMenu.copyViaCore("clipboard.track", {
                    recording_mbid: row.recordingMbid, field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "rate") {
                var payload = {
                    track_key: row.trackKey,
                    recording_mbid: row.recordingMbid,
                    title: row.title,
                    artist_name: row.artistName,
                    album_title: row.albumTitle,
                    album_mbid: row.albumMbid,
                    duration_ms: row.durationMs
                }
                if (row.Window.window && typeof row.Window.window.openRatingDialog === "function") {
                    row.Window.window.openRatingDialog(payload)
                }
            }
        }
    }

    RowLayout {
        anchors.fill: parent
        anchors.leftMargin: Theme.spaceSm
        anchors.rightMargin: Theme.spaceSm
        spacing: Theme.spaceSm

        // Track index / play indicator or small cover thumbnail
        Item {
            Layout.preferredWidth: row.showCover ? 38 : 28
            Layout.preferredHeight: row.showCover ? 38 : 24

            Rectangle {
                visible: row.showCover
                anchors.fill: parent
                radius: 4
                color: Theme.bgElevated
                clip: true

                Image {
                    id: thumbImg
                    anchors.fill: parent
                    source: row.coverUrl
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: true
                    visible: status === Image.Ready
                }

                Icon {
                    anchors.centerIn: parent
                    visible: thumbImg.status !== Image.Ready && !row.isCurrent
                    name: "music_note"
                    size: Theme.iconSm
                    color: Theme.textMuted
                }
            }

            NowPlayingIndicator {
                anchors.centerIn: parent
                visible: row.isCurrent
                active: row.isCurrent
                paused: row.isCurrentPaused
            }

            Label {
                objectName: "trackNumberLabel"
                visible: !row.showCover && !row.isCurrent
                    && !(rowHover.containsMouse || row.keyboardFocused)
                anchors.centerIn: parent
                text: row.effectiveTrackNumber > 0 ? String(row.effectiveTrackNumber) : "•"
                color: Theme.textMuted
                font.pixelSize: Theme.fontSm
            }

            Icon {
                visible: !row.showCover && !row.isCurrent
                    && (rowHover.containsMouse || row.keyboardFocused)
                anchors.centerIn: parent
                name: "play_arrow"
                size: Theme.iconSm
                color: Theme.accent
            }
        }

        // Title + clickable artist name
        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 48
            spacing: 2

            Label {
                objectName: "trackTitleLabel"
                Layout.fillWidth: true
                Layout.minimumWidth: 32
                text: row.title
                color: row.isPlaying ? Theme.accent : Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
                elide: Text.ElideRight
                maximumLineCount: 1
            }

            Label {
                objectName: "trackSubtitleLabel"
                Layout.fillWidth: true
                Layout.minimumWidth: 32
                visible: row.effectiveSubtitle.length > 0
                text: row.effectiveSubtitle
                color: artistArea.containsMouse ? Theme.textPrimary : Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.underline: artistArea.containsMouse && row.artistName.length > 0
                elide: Text.ElideRight
                maximumLineCount: 1
                Accessible.role: row.artistName.length > 0 ? Accessible.Link : Accessible.StaticText
                Accessible.name: row.artistName.length > 0
                    ? qsTr("Open artist %1").arg(row.artistName)
                    : row.effectiveSubtitle

                TextMetrics {
                    id: artistTextMetrics
                    font: parent && parent.font ? parent.font : Qt.application.font
                    text: row.artistName
                }

                MouseArea {
                    id: artistArea
                    objectName: "trackArtistLink"
                    // Only the artist name is a link; the rest of the subtitle row
                    // must fall through to the row click (play).
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(parent.width, Math.max(0, artistTextMetrics.width))
                    height: parent.height
                    hoverEnabled: true
                    cursorShape: row.artistName.length > 0 ? Qt.PointingHandCursor : Qt.ArrowCursor
                    onClicked: function(mouse) {
                        if (row.artistName.length > 0) {
                            mouse.accepted = true
                            row.artistClicked()
                        } else {
                            mouse.accepted = false
                        }
                    }
                }
            }

            HashtagChipRow {
                objectName: "trackHashtagRow"
                visible: row.hasVisibleHashtags
                Layout.fillWidth: true
                tags: row.hashtags
                maxVisible: 2
                compact: true
                onActivated: function(key) { row.hashtagSelected(key) }
            }
        }

        // Optional album title column
        Label {
            objectName: "trackAlbumLabel"
            visible: row.showAlbumColumn
            Layout.preferredWidth: Math.min(180, Math.max(100, row.width * 0.22))
            Layout.minimumWidth: 80
            text: row.albumTitle
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
            maximumLineCount: 1
        }

        // UI Milestone 29: truthful device-local availability badge.
        // Solid accent = deliberate download (permanent); hollow = evictable cache
        // (auto-cache/prefetch pin or a fully buffered stream), never labelled as a
        // permanent download.
        Rectangle {
            id: localBadge
            objectName: "trackLocalBadge"
            property bool hintStateBearing: true
            readonly property bool permanent: row.localState === "downloaded"
            readonly property string stateName: localBadge.permanent
                ? qsTr("Downloaded to this device")
                : qsTr("Cached on this device")
            readonly property string stateHint: localBadge.permanent
                ? qsTr("Available offline until you remove the download from the track menu.")
                : qsTr("Evictable cache for faster playback; download it from the track menu to keep it.")
            visible: localBadge.permanent || row.localState === "cached"
            Layout.preferredWidth: 20
            Layout.preferredHeight: 20
            radius: Theme.radiusPill
            color: localBadge.permanent ? Theme.tintColor(Theme.accent, 0.22) : "transparent"
            border.color: localBadge.permanent ? Theme.accent : Theme.textSecondary
            border.width: 1

            Accessible.role: Accessible.StaticText
            Accessible.name: localBadge.stateName
            Accessible.description: localBadge.stateHint

            Icon {
                anchors.centerIn: parent
                name: "download_done"
                size: Theme.iconXs
                color: localBadge.permanent ? Theme.accent : Theme.textSecondary
            }

            HoverToolTip {
                text: localBadge.stateHint
                tooltipEnabled: localBadge.visible
            }
        }

        // Per-track download badge (M12)
        Rectangle {
            id: downloadBadge
            objectName: "trackDownloadBadge"
            property bool hintStateBearing: true
            readonly property string stateName: {
                if (row.downloadStatus === "failed") return qsTr("Download failed")
                if (row.downloadStatus === "canceled") return qsTr("Download canceled")
                if (row.downloadPercent >= 0) return qsTr("Downloading, %1 percent").arg(row.downloadPercent)
                return qsTr("Download in progress")
            }
            readonly property string stateHint: (row.downloadStatus === "failed" || row.downloadStatus === "canceled")
                ? qsTr("The offline download stopped; start it again from the track menu to retry.")
                : qsTr("The offline copy is being written to this device; follow or cancel it in Downloads.")
            readonly property bool staleTerminalFailure: (row.localState === "downloaded" || row.isPinned)
                && (row.downloadStatus === "failed"
                    || row.downloadStatus === "error"
                    || row.downloadStatus === "canceled"
                    || row.downloadStatus === "queued")
            visible: row.downloadStatus.length > 0
                && row.downloadStatus !== "pinned"
                && row.downloadStatus !== "skipped_pinned"
                && !downloadBadge.staleTerminalFailure
            Layout.preferredHeight: 20
            Layout.preferredWidth: badgeTxt.implicitWidth + 10
            radius: Theme.radiusPill
            color: row.downloadStatus === "failed" || row.downloadStatus === "canceled"
                ? Theme.tintColor(Theme.statusWarning, 0.20)
                : Theme.tintColor(Theme.accent, 0.18)
            border.color: row.downloadStatus === "failed" || row.downloadStatus === "canceled"
                ? Theme.statusWarning : Theme.accent
            border.width: 1

            Accessible.role: Accessible.StaticText
            Accessible.name: downloadBadge.stateName
            Accessible.description: downloadBadge.stateHint

            Label {
                id: badgeTxt
                anchors.centerIn: parent
                text: row.downloadText.length > 0 ? row.downloadText
                    : (row.downloadPercent >= 0 ? ("↓ " + row.downloadPercent + "%") : "↓ …")
                color: row.downloadStatus === "failed" || row.downloadStatus === "canceled"
                    ? Theme.statusWarning : Theme.accent
                font.pixelSize: 9
                font.bold: true
            }

            HoverToolTip {
                text: downloadBadge.stateHint
                tooltipEnabled: downloadBadge.visible
            }
        }

        // Source availability pill
        Rectangle {
            id: availabilityBadge
            objectName: "trackAvailabilityBadge"
            property bool hintStateBearing: true
            readonly property string stateName: row.availabilityAccessibleName
            visible: !row.compactRow
            readonly property string stateHint: {
                switch (row.availabilityTier) {
                case "local":
                    return qsTr("Plays from this device or the local pool without peer downloads.")
                case "private_group":
                    return qsTr("Plays through a private group you joined while one of its peers is online.")
                case "public_group":
                    return qsTr("Plays from the public swarm while other peers are seeding it.")
                case "external":
                    return qsTr("Comes from an addon you configured and may use provider quota when streamed.")
                default:
                    return qsTr("No stream source is known yet; resolve sources to look for local, group, or addon peers.")
                }
            }
            Layout.preferredHeight: 20
            Layout.preferredWidth: tierLbl.implicitWidth + 10
            radius: Theme.radiusPill
            color: Theme.tintColor(Theme.availabilityColor(row.availabilityTier), 0.22)
            border.color: Theme.availabilityColor(row.availabilityTier)
            border.width: 1

            Accessible.role: Accessible.StaticText
            Accessible.name: availabilityBadge.stateName
            Accessible.description: availabilityBadge.stateHint

            Label {
                id: tierLbl
                objectName: "trackAvailabilityLabel"
                anchors.centerIn: parent
                text: Theme.availabilityLabel(row.availabilityTier)
                color: Theme.textPrimary
                font.pixelSize: 10
                font.bold: true
            }

            HoverToolTip {
                text: availabilityBadge.stateHint
                tooltipEnabled: availabilityBadge.visible
            }
        }

        // Heart / Like toggle
        ToolButton {
            id: heartBtn
            objectName: "trackLikeButton"
            Layout.preferredWidth: 28
            Layout.preferredHeight: 28
            Accessible.name: row.isLiked ? qsTr("Unlike") : qsTr("Like")
            onClicked: row.likeToggled()
            background: Rectangle {
                radius: Theme.radiusPill
                color: heartBtn.hovered ? Theme.bgElevated : "transparent"
            }
            contentItem: Icon {
                name: "favorite"
                filled: row.isLiked
                size: Theme.iconSm
                color: row.isLiked ? Theme.accent : (heartBtn.hovered ? Theme.textPrimary : Theme.textMuted)
            }
            HoverToolTip { text: row.isLiked ? qsTr("Unlike") : qsTr("Like") }
        }

        // Duration
        Label {
            objectName: "trackDurationLabel"
            Layout.preferredWidth: row.compactRow ? 34 : 42
            Layout.minimumWidth: 32
            horizontalAlignment: Text.AlignRight
            text: row.effectiveDurationText
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
        }

        // Overflow menu (Play Next / Add to Queue / Add to Playlist)
        ToolButton {
            id: moreBtn
            objectName: "trackMoreButton"
            Layout.preferredWidth: 26
            Layout.preferredHeight: 26
            Accessible.name: qsTr("More actions")
            onClicked: {
                var origin = moreBtn.mapToItem(row, 0, 0)
                row.openTrackMenu(origin.x, origin.y + moreBtn.height)
            }
            background: Rectangle {
                radius: Theme.radiusPill
                color: moreBtn.hovered ? Theme.bgElevated : "transparent"
            }
            contentItem: Icon {
                name: "more_horiz"
                size: Theme.iconSm
                color: moreBtn.hovered ? Theme.textPrimary : Theme.textMuted
            }
            HoverToolTip { text: qsTr("More actions") }
        }
    }
}
