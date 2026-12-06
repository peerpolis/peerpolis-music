import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: partyView

    property bool partyActive: false
    property var partyState: null
    property var partyReactions: []
    property string partyNotice: ""
    property string partyError: ""
    property var joinedGroups: []
    property bool compactLayout: false

    signal joinGroupPartyRequested(string groupId)
    signal leavePartyRequested()
    signal playRequested()
    signal pauseRequested()
    signal seekRequested(double positionMs)
    signal nextRequested()
    signal setTrackRequested(var track)
    signal addTrackToQueueRequested(var track)
    signal removeQueueItemRequested(int index)
    signal reorderQueueItemRequested(int fromIndex, int toIndex)
    signal sendReactionRequested(string emoji, string text)
    signal transferHostRequested(string targetPeerId)
    signal openGroupsRequested()
    signal clearNoticeRequested()

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.daemonConnected
    readonly property bool narrowLayout: compactLayout || width < 860

    readonly property bool isLocalHost: partyState && !!partyState.is_local_host
    readonly property string groupName: partyState && partyState.group_name ? partyState.group_name : qsTr("Listening Party")
    readonly property string hostDisplayName: partyState && partyState.host_display_name ? partyState.host_display_name : qsTr("Host")
    readonly property var activeTrack: partyState && partyState.active_track ? partyState.active_track : null
    readonly property var partyQueue: partyState && partyState.queue ? partyState.queue : []
    readonly property var participants: partyState && partyState.participants ? partyState.participants : []
    readonly property int listenerCount: participants.length > 0 ? participants.length : (partyState && partyState.participant_count ? Number(partyState.participant_count) : 0)
    readonly property bool isRoomPlaying: partyState && !!partyState.is_playing
    readonly property double currentDriftMs: hasCtrl ? audioController.partyDriftMs : 0
    readonly property bool isResyncing: (hasCtrl && audioController.resolving) || (activeTrack && !!activeTrack.stream_resolving) || currentDriftMs >= 400

    readonly property var transferCandidates: {
        var out = []
        for (var i = 0; i < participants.length; ++i) {
            var p = participants[i]
            if (p && !p.is_host && p.peer_id && p.peer_id.length > 0) {
                out.push(p)
            }
        }
        return out
    }

    readonly property var eligibleGroups: {
        var out = []
        var list = joinedGroups || []
        for (var i = 0; i < list.length; ++i) {
            var g = list[i]
            if (g && g.tier !== "GROUP_TIER_SELF") {
                out.push(g)
            }
        }
        return out
    }

    property string narrowTab: "Queue"
    property string searchQuery: ""
    property bool searchLoading: false
    property var searchResults: []
    property string reqSearchId: ""

    readonly property var quickEmojis: ["🔥", "❤️", "👏", "🎧", "🎵"]

    function runTrackSearch() {
        var q = searchQuery.trim()
        if (!hasBridge || !coreBridge.coreConnected || q.length === 0) return
        searchLoading = true
        reqSearchId = coreBridge.callAsyncParams("catalog.search", {
            query: q,
            filter: "tracks",
            limit: 15
        })
    }

    Connections {
        target: partyView.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === partyView.reqSearchId && method === "catalog.search") {
                partyView.searchLoading = false
                if (ok && data && data.tracks) {
                    partyView.searchResults = data.tracks
                } else {
                    partyView.searchResults = []
                }
            }
        }
    }

    // Inline Search Track Dialog for Collaborative Queue / Host Set Track
    Dialog {
        id: searchTrackDialog
        title: qsTr("Add Track to Listening Party")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(partyView.width - 32, 540)
        height: Math.min(partyView.height - 48, 460)
        standardButtons: Dialog.Close

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    id: partySearchInput
                    objectName: "partySearchField"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Search tracks")
                    placeholderText: qsTr("Search tracks by artist or title...")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    text: partyView.searchQuery
                    onTextEdited: partyView.searchQuery = text
                    onAccepted: partyView.runTrackSearch()
                    background: Rectangle {
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                }

                Button {
                    objectName: "partySearchSubmitButton"
                    text: partyView.searchLoading ? qsTr("Searching...") : qsTr("Search")
                    enabled: !partyView.searchLoading && partyView.searchQuery.trim().length > 0
                    onClicked: partyView.runTrackSearch()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: parent.enabled ? Theme.accent : Theme.bgSurface
                    }
                    contentItem: Label {
                        text: parent.text
                        color: parent.enabled ? Theme.bgCanvas : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: 14
                        rightPadding: 14
                    }
                }
            }

            ScrollView {
                Layout.fillWidth: true
                Layout.fillHeight: true
                contentWidth: availableWidth
                clip: true

                ColumnLayout {
                    width: parent.width
                    spacing: 4

                    Label {
                        visible: !partyView.searchLoading && partyView.searchResults.length === 0
                        Layout.fillWidth: true
                        Layout.topMargin: Theme.spaceMd
                        horizontalAlignment: Text.AlignHCenter
                        text: qsTr("Search for any track to enqueue in the collaborative party queue.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Repeater {
                        model: partyView.searchResults

                        delegate: Rectangle {
                            id: srCard
                            required property var modelData
                            Layout.fillWidth: true
                            implicitHeight: 50
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle

                            RowLayout {
                                anchors.fill: parent
                                anchors.leftMargin: Theme.spaceSm
                                anchors.rightMargin: Theme.spaceSm
                                spacing: Theme.spaceSm

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 1

                                    Label {
                                        Layout.fillWidth: true
                                        text: srCard.modelData.title || qsTr("Untitled")
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: (srCard.modelData.artist_name || "") + (srCard.modelData.album_title ? " • " + srCard.modelData.album_title : "")
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        elide: Text.ElideRight
                                    }
                                }

                                Button {
                                    objectName: "partySearchPlayNow_" + String(srCard.modelData.track_key || srCard.modelData.recording_mbid || "")
                                    visible: partyView.isLocalHost
                                    implicitHeight: 28
                                    text: qsTr("Play Now")
                                    onClicked: {
                                        partyView.setTrackRequested(srCard.modelData)
                                        searchTrackDialog.close()
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                                    contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: 10; font.bold: true; leftPadding: 10; rightPadding: 10; verticalAlignment: Text.AlignVCenter }
                                }

                                Button {
                                    objectName: "partySearchQueue_" + String(srCard.modelData.track_key || srCard.modelData.recording_mbid || "")
                                    implicitHeight: 28
                                    text: qsTr("+ Queue")
                                    onClicked: partyView.addTrackToQueueRequested(srCard.modelData)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; font.bold: true; leftPadding: 10; rightPadding: 10; verticalAlignment: Text.AlignVCenter }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // =========================================================================
    // Empty / Not-Joined State
    // =========================================================================
    ScrollView {
        visible: !partyView.partyActive
        anchors.fill: parent
        contentWidth: availableWidth
        clip: true

        ColumnLayout {
            width: parent.width
            spacing: Theme.spaceMd

            ColumnLayout {
                Layout.fillWidth: true
                Layout.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Group Listening Parties")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Listen together in real time with any PeerPolis group—zero central servers, drift-corrected sync, collaborative queue, and ephemeral reactions.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                // Error banner (e.g. failed join)
                Rectangle {
                    visible: partyView.partyError.length > 0
                    Layout.fillWidth: true
                    implicitHeight: emptyErrLbl.implicitHeight + Theme.spaceSm * 2
                    radius: Theme.radiusSm
                    color: Theme.tintColor(Theme.statusError, 0.18)
                    border.color: Theme.statusError

                    Label {
                        id: emptyErrLbl
                        anchors.fill: parent
                        anchors.margins: Theme.spaceSm
                        text: partyView.partyError
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }

                // Daemon offline card
                Rectangle {
                    visible: !partyView.daemonOnline
                    Layout.fillWidth: true
                    implicitHeight: offlineCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.statusWarning

                    ColumnLayout {
                        id: offlineCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("peerpolisd is currently offline. Connect peerpolisd to start or join a Listening Party.")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                    }
                }

                // Eligible groups quick-join list
                Rectangle {
                    visible: partyView.daemonOnline
                    Layout.fillWidth: true
                    implicitHeight: grpPickerCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        id: grpPickerCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        RowLayout {
                            Layout.fillWidth: true

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Start or Join a Room")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Button {
                                objectName: "partyManageGroupsButton"
                                text: qsTr("Manage Groups")
                                onClicked: partyView.openGroupsRequested()
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                            }
                        }

                        Label {
                            visible: partyView.eligibleGroups.length === 0
                            Layout.fillWidth: true
                            text: qsTr("No eligible multi-user groups joined yet (Tier 0 Self-Groups are personal sync only). Join or create a Private, Dyadic, or Public group to host a Listening Party.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }

                        Repeater {
                            model: partyView.eligibleGroups

                            delegate: Rectangle {
                                id: eligCard
                                required property var modelData
                                Layout.fillWidth: true
                                implicitHeight: 56
                                radius: Theme.radiusSm
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                RowLayout {
                                    anchors.fill: parent
                                    anchors.leftMargin: Theme.spaceMd
                                    anchors.rightMargin: Theme.spaceMd
                                    spacing: Theme.spaceSm

                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 2

                                        Label {
                                            Layout.fillWidth: true
                                            text: eligCard.modelData.name || eligCard.modelData.group_id
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: qsTr("%1 • %2 members • %3 active peers")
                                                .arg(eligCard.modelData.tier_label || eligCard.modelData.tier || "")
                                                .arg(eligCard.modelData.member_count || 0)
                                                .arg(eligCard.modelData.active_peer_count || 0)
                                            color: Theme.textMuted
                                            font.pixelSize: 11
                                            elide: Text.ElideRight
                                        }
                                    }

                                    Button {
                                        id: joinRoomBtn
                                        objectName: "partyJoinGroupButton_" + String(eligCard.modelData.group_id || "")
                                        implicitHeight: 32
                                        text: qsTr("Start / Join Party")
                                        onClicked: partyView.joinGroupPartyRequested(eligCard.modelData.group_id)
                                        background: Rectangle {
                                            radius: Theme.radiusPill
                                            color: joinRoomBtn.hovered ? Theme.accentHover : Theme.accent
                                        }
                                        contentItem: Label {
                                            text: joinRoomBtn.text
                                            color: Theme.bgCanvas
                                            font.pixelSize: Theme.fontXs
                                            font.bold: true
                                            leftPadding: 14
                                            rightPadding: 14
                                            verticalAlignment: Text.AlignVCenter
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // =========================================================================
    // Active Listening Party Room
    // =========================================================================
    ColumnLayout {
        visible: partyView.partyActive
        anchors.fill: parent
        spacing: 0

        // Room Header
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: headerCol.implicitHeight + Theme.spaceMd * 2
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: headerCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    // Live dot + Group Name
                    Rectangle {
                        width: 10
                        height: 10
                        radius: 5
                        color: partyView.isResyncing ? Theme.statusWarning : Theme.accent
                    }

                    Label {
                        Layout.fillWidth: true
                        text: partyView.groupName
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                        elide: Text.ElideRight
                    }

                    // Listener count pill
                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: hdrListenLbl.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        Label {
                            id: hdrListenLbl
                            anchors.centerIn: parent
                            text: qsTr("%1 listening").arg(Math.max(1, partyView.listenerCount))
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }

                    // Sync status pill
                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: hdrSyncLbl.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: partyView.isResyncing ? Theme.tintColor(Theme.statusWarning, 0.22) : Theme.tintColor(Theme.accent, 0.20)
                        border.color: partyView.isResyncing ? Theme.statusWarning : Theme.accent

                        Label {
                            id: hdrSyncLbl
                            anchors.centerIn: parent
                            text: partyView.isResyncing
                                ? qsTr("Resyncing...")
                                : qsTr("Synced (±%1ms)").arg(Math.round(partyView.currentDriftMs))
                            color: partyView.isResyncing ? Theme.statusWarning : Theme.accent
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }

                    // Host badge
                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: hdrHostLbl.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: partyView.isLocalHost ? Theme.tintColor(Theme.accent, 0.22) : Theme.tintColor(Theme.tierPrivateGroup, 0.20)
                        border.color: partyView.isLocalHost ? Theme.accent : Theme.tierPrivateGroup

                        Label {
                            id: hdrHostLbl
                            anchors.centerIn: parent
                            text: partyView.isLocalHost
                                ? qsTr("👑 You are Host")
                                : qsTr("🎧 Synced with %1").arg(partyView.hostDisplayName)
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }

                    // Leave Party button
                    Button {
                        id: hdrLeaveBtn
                        objectName: "partyLeaveButton"
                        implicitHeight: 30
                        text: qsTr("Leave Party")
                        Accessible.name: qsTr("Leave party")
                        Accessible.description: qsTr("Stops following the host; the room and its queue continue without you")
                        onClicked: partyView.leavePartyRequested()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: hdrLeaveBtn.hovered ? Theme.tintColor(Theme.statusError, 0.25) : Theme.bgSurface
                            border.color: Theme.statusError
                        }
                        contentItem: Label {
                            text: hdrLeaveBtn.text
                            color: Theme.statusError
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 12
                            rightPadding: 12
                            verticalAlignment: Text.AlignVCenter
                        }
                        HoverToolTip { text: qsTr("Leave the party and stop following the host") }
                    }
                }

                // Optional Host Transfer Row (visible only to Host when other listeners exist)
                RowLayout {
                    visible: partyView.isLocalHost && partyView.transferCandidates.length > 0
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Transfer Host:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }

                    ComboBox {
                        id: transferHostCombo
                        objectName: "partyTransferHostCombo"
                        Layout.preferredWidth: 200
                        Accessible.name: qsTr("Transfer host to")
                        Accessible.description: qsTr("Playback control moves to the selected listener for everyone")
                        model: partyView.transferCandidates
                        textRole: "display_name"
                        implicitHeight: 28
                    }

                    Button {
                        objectName: "partyHandOffButton"
                        implicitHeight: 28
                        enabled: transferHostCombo.currentIndex >= 0 && transferHostCombo.currentIndex < partyView.transferCandidates.length
                        text: qsTr("Hand Off")
                        Accessible.name: qsTr("Hand off host")
                        onClicked: {
                            var target = partyView.transferCandidates[transferHostCombo.currentIndex]
                            if (target && target.peer_id) {
                                partyView.transferHostRequested(target.peer_id)
                            }
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 10
                            rightPadding: 10
                            verticalAlignment: Text.AlignVCenter
                        }
                        HoverToolTip { text: qsTr("Give host control to the selected listener") }
                    }

                    Item { Layout.fillWidth: true }
                }

                // Ephemeral notice / error strip
                Rectangle {
                    id: partyNoticePill
                    objectName: "partyNoticePill"
                    property bool hintStateBearing: true
                    readonly property bool isErrorNotice: partyView.partyError.length > 0
                    readonly property string stateName: isErrorNotice ? qsTr("Party error") : qsTr("Party notice")
                    readonly property string stateHint: isErrorNotice
                        ? qsTr("An error was reported for this party; dismiss it to keep listening")
                        : qsTr("A temporary party message; dismiss it or leave the room to clear it")
                    visible: partyView.partyNotice.length > 0 || partyView.partyError.length > 0
                    Layout.fillWidth: true
                    implicitHeight: noticeRow.implicitHeight + 10
                    radius: Theme.radiusSm
                    color: partyView.partyError.length > 0 ? Theme.tintColor(Theme.statusError, 0.18) : Theme.tintColor(Theme.accent, 0.16)
                    border.color: partyView.partyError.length > 0 ? Theme.statusError : Theme.accent

                    HoverToolTip {
                        text: partyNoticePill.stateHint
                        tooltipEnabled: partyNoticePill.visible
                    }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: partyNoticePill.stateName
                    Accessible.description: partyNoticePill.stateHint

                    RowLayout {
                        id: noticeRow
                        anchors.fill: parent
                        anchors.margins: 6
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: partyView.partyError.length > 0 ? partyView.partyError : partyView.partyNotice
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }

                        ToolButton {
                            objectName: "partyNoticeDismiss"
                            text: "×"
                            Accessible.name: qsTr("Dismiss notice")
                            implicitWidth: 22
                            implicitHeight: 22
                            onClicked: partyView.clearNoticeRequested()
                            background: Rectangle { color: "transparent" }
                            contentItem: Label { text: parent.text; color: Theme.textSecondary; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                            HoverToolTip { text: qsTr("Dismiss this message") }
                        }
                    }
                }
            }
        }

        // Main Room Split Content (Left: Now Playing + Queue, Right: Participants + Ephemeral Reactions)
        GridLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.margins: Theme.spaceMd
            columns: partyView.narrowLayout ? 1 : 2
            columnSpacing: Theme.spaceMd
            rowSpacing: Theme.spaceMd

            // Narrow viewport tab switcher
            RowLayout {
                visible: partyView.narrowLayout
                Layout.fillWidth: true
                spacing: Theme.spaceXs

                Repeater {
                    model: ["Queue", "People & Reactions"]
                    delegate: Button {
                        id: nTabBtn
                        required property string modelData
                        objectName: "partyNarrowTab_" + (modelData === "Queue" ? "queue" : "people")
                        readonly property bool sel: partyView.narrowTab === modelData
                        Layout.fillWidth: true
                        implicitHeight: 32
                        text: modelData
                        Accessible.role: Accessible.PageTab
                        Accessible.name: modelData
                        Accessible.selected: nTabBtn.sel
                        onClicked: partyView.narrowTab = modelData
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: nTabBtn.sel ? Theme.bgHover : Theme.bgElevated
                            border.color: nTabBtn.sel ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: nTabBtn.text
                            color: nTabBtn.sel ? Theme.textPrimary : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: nTabBtn.sel
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }

            // LEFT PANE: Now Playing Sync Card + Collaborative Queue
            ColumnLayout {
                visible: !partyView.narrowLayout || partyView.narrowTab === "Queue"
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: Theme.spaceMd

                // Now Playing Sync Card
                Rectangle {
                    Layout.fillWidth: true
                    implicitHeight: npCardCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        id: npCardCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceMd

                            // Cover Art Box
                            Rectangle {
                                width: 84
                                height: 84
                                radius: Theme.radiusSm
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle
                                clip: true

                                Image {
                                    id: npCoverImg
                                    anchors.fill: parent
                                    source: (partyView.activeTrack && partyView.activeTrack.cover_path && partyView.hasBridge)
                                        ? coreBridge.toFileUrl(partyView.activeTrack.cover_path)
                                        : ""
                                    fillMode: Image.PreserveAspectCrop
                                    asynchronous: true
                                    visible: status === Image.Ready
                                }

                                Label {
                                    anchors.centerIn: parent
                                    visible: npCoverImg.status !== Image.Ready
                                    text: partyView.activeTrack ? "♫" : "♪"
                                    color: partyView.activeTrack ? Theme.accent : Theme.textMuted
                                    font.pixelSize: 32
                                }
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 4

                                Label {
                                    text: partyView.isLocalHost
                                        ? qsTr("NOW PLAYING • HOST CONTROLS")
                                        : qsTr("NOW PLAYING • FOLLOWER MODE (SYNCED WITH %1)").arg(partyView.hostDisplayName.toUpperCase())
                                    color: partyView.isLocalHost ? Theme.accent : Theme.tierPrivateGroup
                                    font.pixelSize: 10
                                    font.bold: true
                                    elide: Text.ElideRight
                                    Layout.fillWidth: true
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: partyView.activeTrack && partyView.activeTrack.title
                                        ? partyView.activeTrack.title
                                        : qsTr("No track playing yet")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontLg
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: {
                                        if (!partyView.activeTrack) {
                                            return partyView.isLocalHost
                                                ? qsTr("Pick a track from any Album or click Search Track below to start.")
                                                : qsTr("Waiting for the host to start playback, or add tracks to the collaborative queue.")
                                        }
                                        var parts = []
                                        if (partyView.activeTrack.artist) parts.push(partyView.activeTrack.artist)
                                        if (partyView.activeTrack.album) parts.push(partyView.activeTrack.album)
                                        return parts.join(" • ")
                                    }
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                    elide: Text.ElideRight
                                }

                                RowLayout {
                                    visible: partyView.activeTrack !== null
                                    spacing: Theme.spaceXs

                                    VisibilityBadge {
                                        visibilityMode: partyView.activeTrack && partyView.activeTrack.visibility ? partyView.activeTrack.visibility : ""
                                        seeders: partyView.activeTrack && partyView.activeTrack.seeders !== undefined ? Number(partyView.activeTrack.seeders) : -1
                                        compact: true
                                    }

                                    Label {
                                        visible: partyView.activeTrack && !!partyView.activeTrack.stream_resolving
                                        text: qsTr("Resolving stream...")
                                        color: Theme.statusWarning
                                        font.pixelSize: Theme.fontXs
                                    }

                                    Label {
                                        visible: partyView.activeTrack && partyView.activeTrack.stream_error && partyView.activeTrack.stream_error.length > 0
                                        text: partyView.activeTrack && partyView.activeTrack.stream_error ? partyView.activeTrack.stream_error : ""
                                        color: Theme.statusError
                                        font.pixelSize: Theme.fontXs
                                        elide: Text.ElideRight
                                        Layout.fillWidth: true
                                    }
                                }
                            }
                        }

                        // Synced Seek Bar + Transport Controls
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Button {
                                id: partyPlayPauseBtn
                                objectName: "partyPlayPauseButton"
                                enabled: partyView.isLocalHost && partyView.activeTrack !== null
                                implicitWidth: 38
                                implicitHeight: 38
                                Accessible.name: qsTr("Play/Pause party playback")
                                Accessible.description: partyView.isLocalHost ? "" : qsTr("Host controls playback")
                                onClicked: {
                                    if (partyView.isRoomPlaying) partyView.pauseRequested()
                                    else partyView.playRequested()
                                }
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: partyPlayPauseBtn.enabled
                                        ? (partyPlayPauseBtn.hovered ? Theme.accentHover : Theme.accent)
                                        : Theme.bgSurface
                                    border.color: partyPlayPauseBtn.enabled ? Theme.accent : Theme.borderSubtle
                                }
                                contentItem: Label {
                                    text: partyView.isRoomPlaying ? "||" : "▶"
                                    color: partyPlayPauseBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                                HoverToolTip {
                                    text: qsTr("Play/Pause party playback")
                                    shortcut: Shortcuts.label("playPause")
                                }
                            }

                            ToolButton {
                                id: partyNextBtn
                                objectName: "partyNextButton"
                                enabled: partyView.isLocalHost && (partyView.partyQueue.length > 0 || partyView.activeTrack !== null)
                                implicitWidth: 34
                                implicitHeight: 34
                                text: ">|"
                                Accessible.name: qsTr("Next party track")
                                Accessible.description: partyView.isLocalHost ? "" : qsTr("Host controls playback")
                                onClicked: partyView.nextRequested()
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: partyNextBtn.hovered && partyNextBtn.enabled ? Theme.bgHover : Theme.bgSurface
                                }
                                contentItem: Label {
                                    text: partyNextBtn.text
                                    color: partyNextBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                                HoverToolTip {
                                    text: partyView.isLocalHost
                                        ? qsTr("Next party track")
                                        : qsTr("Host controls playback")
                                    shortcut: partyView.isLocalHost ? Shortcuts.label("nextTrack") : ""
                                }
                            }

                            Label {
                                Layout.preferredWidth: 42
                                horizontalAlignment: Text.AlignRight
                                text: {
                                    var pos = partySeekSlider.pressed ? partySeekSlider.value : (partyView.hasCtrl ? audioController.positionMs : 0)
                                    return partyView.hasBridge ? coreBridge.formatDurationMs(pos) : "0:00"
                                }
                                color: Theme.textSecondary
                                font.pixelSize: 11
                            }

                            Slider {
                                id: partySeekSlider
                                objectName: "partySeekSlider"
                                Layout.fillWidth: true
                                Accessible.name: qsTr("Party playback position")
                                enabled: partyView.isLocalHost && partyView.activeTrack !== null && (partyView.hasCtrl ? audioController.durationMs > 0 : false)
                                from: 0
                                to: (partyView.hasCtrl && audioController.durationMs > 0) ? audioController.durationMs : 1
                                onPressedChanged: {
                                    if (!pressed && enabled) {
                                        partyView.seekRequested(Math.round(value))
                                    }
                                }
                                Binding on value {
                                    when: !partySeekSlider.pressed
                                    value: partyView.hasCtrl ? Math.min(audioController.positionMs, partySeekSlider.to) : 0
                                }
                            }

                            Label {
                                Layout.preferredWidth: 42
                                text: {
                                    var dur = partyView.hasCtrl && audioController.durationMs > 0
                                        ? audioController.durationMs
                                        : (partyView.activeTrack && partyView.activeTrack.duration_ms ? Number(partyView.activeTrack.duration_ms) : 0)
                                    return partyView.hasBridge ? coreBridge.formatDurationMs(dur) : "--:--"
                                }
                                color: Theme.textSecondary
                                font.pixelSize: 11
                            }
                        }
                    }
                }

                // Collaborative Party Queue Card
                Rectangle {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Collaborative Queue (%1)").arg(partyView.partyQueue.length)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Button {
                                objectName: "partyAddCurrentButton"
                                visible: partyView.hasCtrl && audioController.hasCurrentTrack
                                implicitHeight: 28
                                text: qsTr("+ Add Current")
                                onClicked: {
                                    if (partyView.hasCtrl && audioController.hasCurrentTrack) {
                                        partyView.addTrackToQueueRequested(audioController.currentTrack)
                                    }
                                }
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 11; leftPadding: 10; rightPadding: 10; verticalAlignment: Text.AlignVCenter }
                            }

                            Button {
                                objectName: "partySearchTrackButton"
                                implicitHeight: 28
                                text: qsTr("Search Track")
                                onClicked: searchTrackDialog.open()
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                                contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: 11; font.bold: true; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                            }
                        }

                        ScrollView {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            contentWidth: availableWidth
                            clip: true

                            ColumnLayout {
                                width: parent.width
                                spacing: 4

                                Label {
                                    visible: partyView.partyQueue.length === 0
                                    Layout.fillWidth: true
                                    Layout.topMargin: Theme.spaceMd
                                    horizontalAlignment: Text.AlignHCenter
                                    text: qsTr("Party queue is empty. Any listener in the group can add tracks.")
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }

                                Repeater {
                                    model: partyView.partyQueue

                                    delegate: Rectangle {
                                        id: qItemCard
                                        required property int index
                                        required property var modelData
                                        objectName: "partyQueueRow_" + String(modelData.track_key || modelData.recording_mbid || index)
                                        Accessible.role: Accessible.ListItem
                                        Accessible.name: qsTr("Queue item %1: %2")
                                            .arg(index + 1)
                                            .arg(String(modelData.title || qsTr("Untitled")))
                                        Accessible.description: qsTr("Reorder with the arrow buttons or remove this track from the party queue")

                                        // UI Milestone 18: the collaborative queue row consumes the
                                        // same reactive identity predicate as every other surface.
                                        NowPlayingScope {
                                            id: qNowPlaying
                                            trackKey: qItemCard.modelData.track_key ? String(qItemCard.modelData.track_key) : ""
                                            recordingMbid: qItemCard.modelData.recording_mbid ? String(qItemCard.modelData.recording_mbid) : ""
                                            artistName: qItemCard.modelData.artist_name
                                                ? String(qItemCard.modelData.artist_name)
                                                : (qItemCard.modelData.artist ? String(qItemCard.modelData.artist) : "")
                                            title: qItemCard.modelData.title ? String(qItemCard.modelData.title) : ""
                                        }

                                        readonly property bool isCurrent: qNowPlaying.isCurrent

                                        Layout.fillWidth: true
                                        implicitHeight: 52
                                        radius: Theme.radiusSm
                                        color: qItemCard.isCurrent ? Theme.tintColor(Theme.accent, 0.10) : Theme.bgSurface
                                        border.color: qItemCard.isCurrent ? Theme.accent : Theme.borderSubtle

                                        RowLayout {
                                            anchors.fill: parent
                                            anchors.leftMargin: Theme.spaceSm
                                            anchors.rightMargin: Theme.spaceSm
                                            spacing: Theme.spaceSm

                                            Item {
                                                Layout.preferredWidth: 22
                                                Layout.preferredHeight: 22

                                                Label {
                                                    anchors.centerIn: parent
                                                    visible: !qItemCard.isCurrent
                                                    text: String(qItemCard.index + 1)
                                                    color: Theme.textMuted
                                                    font.pixelSize: Theme.fontXs
                                                    font.bold: true
                                                }

                                                NowPlayingIndicator {
                                                    anchors.centerIn: parent
                                                    visible: qItemCard.isCurrent
                                                    active: qItemCard.isCurrent
                                                    paused: qNowPlaying.isPaused
                                                }
                                            }

                                            ColumnLayout {
                                                Layout.fillWidth: true
                                                Layout.minimumWidth: 60
                                                spacing: 1

                                                Label {
                                                    Layout.fillWidth: true
                                                    Layout.minimumWidth: 40
                                                    text: qItemCard.modelData.title || qsTr("Untitled")
                                                    color: qItemCard.isCurrent ? Theme.accent : Theme.textPrimary
                                                    font.pixelSize: Theme.fontSm
                                                    font.bold: true
                                                    elide: Text.ElideRight
                                                    maximumLineCount: 1
                                                }

                                                Label {
                                                    Layout.fillWidth: true
                                                    Layout.minimumWidth: 40
                                                    text: {
                                                        var artist = qItemCard.modelData.artist || qItemCard.modelData.artist_name || ""
                                                        var addedBy = qItemCard.modelData.added_by_name || qItemCard.modelData.added_by_user_id || ""
                                                        if (artist.length > 0 && addedBy.length > 0) {
                                                            return qsTr("%1 • added by %2").arg(artist).arg(addedBy)
                                                        }
                                                        if (addedBy.length > 0) return qsTr("added by %1").arg(addedBy)
                                                        return artist
                                                    }
                                                    color: Theme.textSecondary
                                                    font.pixelSize: 11
                                                    elide: Text.ElideRight
                                                    maximumLineCount: 1
                                                }
                                            }

                                            Label {
                                                Layout.minimumWidth: 36
                                                horizontalAlignment: Text.AlignRight
                                                text: (qItemCard.modelData.duration_ms > 0 && partyView.hasBridge)
                                                    ? coreBridge.formatDurationMs(qItemCard.modelData.duration_ms)
                                                    : "--:--"
                                                color: Theme.textMuted
                                                font.pixelSize: 11
                                            }

                                            ToolButton {
                                                objectName: "partyQueueMoveUp"
                                                enabled: qItemCard.index > 0
                                                implicitWidth: 26
                                                implicitHeight: 26
                                                text: "↑"
                                                Accessible.name: qsTr("Move track up")
                                                onClicked: partyView.reorderQueueItemRequested(qItemCard.index, qItemCard.index - 1)
                                                background: Rectangle { radius: Theme.radiusSm; color: parent.hovered && parent.enabled ? Theme.bgHover : "transparent" }
                                                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                                HoverToolTip { text: qsTr("Move this track up") }
                                            }

                                            ToolButton {
                                                objectName: "partyQueueMoveDown"
                                                enabled: qItemCard.index + 1 < partyView.partyQueue.length
                                                implicitWidth: 26
                                                implicitHeight: 26
                                                text: "↓"
                                                Accessible.name: qsTr("Move track down")
                                                onClicked: partyView.reorderQueueItemRequested(qItemCard.index, qItemCard.index + 1)
                                                background: Rectangle { radius: Theme.radiusSm; color: parent.hovered && parent.enabled ? Theme.bgHover : "transparent" }
                                                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                                HoverToolTip { text: qsTr("Move this track down") }
                                            }

                                            ToolButton {
                                                objectName: "partyQueueRemove"
                                                implicitWidth: 26
                                                implicitHeight: 26
                                                text: "×"
                                                Accessible.name: qsTr("Remove track from queue")
                                                Accessible.description: qsTr("Removes this track for every listener in the party")
                                                onClicked: partyView.removeQueueItemRequested(qItemCard.index)
                                                background: Rectangle { radius: Theme.radiusSm; color: parent.hovered ? Theme.tintColor(Theme.statusError, 0.20) : "transparent" }
                                                contentItem: Label { text: parent.text; color: parent.hovered ? Theme.statusError : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                                HoverToolTip { text: qsTr("Remove this track from the group queue") }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // RIGHT PANE: Participants & Ephemeral Reactions Feed
            ColumnLayout {
                visible: !partyView.narrowLayout || partyView.narrowTab === "People & Reactions"
                Layout.preferredWidth: partyView.narrowLayout ? -1 : 310
                Layout.fillWidth: partyView.narrowLayout
                Layout.fillHeight: true
                spacing: Theme.spaceMd

                // Participants Card
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 190
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceXs

                        Label {
                            text: qsTr("Listeners (%1)").arg(partyView.participants.length)
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }

                        ScrollView {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            contentWidth: availableWidth
                            clip: true

                            ColumnLayout {
                                width: parent.width
                                spacing: 4

                                Repeater {
                                    model: partyView.participants

                                    delegate: Rectangle {
                                        id: partRow
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: 34
                                        radius: Theme.radiusSm
                                        color: Theme.bgSurface

                                        RowLayout {
                                            anchors.fill: parent
                                            anchors.leftMargin: Theme.spaceSm
                                            anchors.rightMargin: Theme.spaceSm
                                            spacing: 6

                                            Label {
                                                visible: !!partRow.modelData.is_host
                                                text: "👑"
                                                font.pixelSize: 12
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                text: (partRow.modelData.display_name || qsTr("Listener")) + (partRow.modelData.is_local ? qsTr(" (You)") : "")
                                                color: partRow.modelData.is_host ? Theme.accent : Theme.textPrimary
                                                font.pixelSize: Theme.fontXs
                                                font.bold: !!partRow.modelData.is_host || !!partRow.modelData.is_local
                                                elide: Text.ElideRight
                                            }

                                            Button {
                                                objectName: "partyMakeHostButton"
                                                visible: partyView.isLocalHost && !partRow.modelData.is_host && !partRow.modelData.is_local
                                                implicitHeight: 22
                                                text: qsTr("Make Host")
                                                Accessible.name: qsTr("Make this listener the host")
                                                Accessible.description: qsTr("Transfers playback control to this listener for everyone in the room")
                                                HoverToolTip { text: qsTr("Make this listener the host") }
                                                onClicked: partyView.transferHostRequested(partRow.modelData.peer_id)
                                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                                contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: 9; leftPadding: 6; rightPadding: 6; verticalAlignment: Text.AlignVCenter }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                // Ephemeral Reactions & Short Room Chat Card (in-memory only, max 50 items)
                Rectangle {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        RowLayout {
                            Layout.fillWidth: true
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Room Reactions")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }
                            Label {
                                text: qsTr("Ephemeral")
                                color: Theme.textMuted
                                font.pixelSize: 10
                            }
                        }

                        // Quick one-tap emoji pills
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceXs

                            Repeater {
                                model: partyView.quickEmojis
                                delegate: Button {
                                    id: emojiBtn
                                    required property string modelData
                                    objectName: "partyReactionPill"
                                    Layout.fillWidth: true
                                    implicitHeight: 30
                                    text: modelData
                                    Accessible.name: qsTr("React with %1").arg(modelData)
                                    onClicked: partyView.sendReactionRequested(modelData, "")
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: emojiBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                        border.color: Theme.borderSubtle
                                    }
                                    contentItem: Label {
                                        text: emojiBtn.text
                                        font.pixelSize: Theme.fontMd
                                        horizontalAlignment: Text.AlignHCenter
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                    HoverToolTip { text: qsTr("Send this reaction to the room") }
                                }
                            }
                        }

                        // Ephemeral feed
                        ScrollView {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            contentWidth: availableWidth
                            clip: true

                            ColumnLayout {
                                width: parent.width
                                spacing: 4

                                Label {
                                    visible: !partyView.partyReactions || partyView.partyReactions.length === 0
                                    Layout.fillWidth: true
                                    Layout.topMargin: Theme.spaceSm
                                    horizontalAlignment: Text.AlignHCenter
                                    text: qsTr("Tap an emoji or send a short note. Messages are ephemeral and never saved to disk.")
                                    color: Theme.textMuted
                                    font.pixelSize: 11
                                    wrapMode: Text.Wrap
                                }

                                Repeater {
                                    model: partyView.partyReactions

                                    delegate: Rectangle {
                                        id: reactCard
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: reactCol.implicitHeight + 10
                                        radius: Theme.radiusSm
                                        color: Theme.bgSurface

                                        ColumnLayout {
                                            id: reactCol
                                            anchors.fill: parent
                                            anchors.margins: 5
                                            spacing: 1

                                            Label {
                                                Layout.fillWidth: true
                                                text: reactCard.modelData.sender_name || qsTr("Listener")
                                                color: Theme.accent
                                                font.pixelSize: 10
                                                font.bold: true
                                                elide: Text.ElideRight
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                text: reactCard.modelData.emoji_or_text || reactCard.modelData.emoji || reactCard.modelData.text || ""
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontXs
                                                wrapMode: Text.Wrap
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        // Ephemeral short message input
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceXs

                            TextField {
                                id: reactionInput
                                objectName: "partyReactionField"
                                Layout.fillWidth: true
                                maximumLength: 160
                                Accessible.name: qsTr("Ephemeral room message")
                                placeholderText: qsTr("Say something ephemeral...")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                onAccepted: {
                                    var t = text.trim()
                                    if (t.length > 0) {
                                        partyView.sendReactionRequested("", t)
                                        text = ""
                                    }
                                }
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: Theme.borderSubtle
                                }
                            }

                            Button {
                                objectName: "partySendMessageButton"
                                implicitHeight: 32
                                enabled: reactionInput.text.trim().length > 0
                                text: qsTr("Send")
                                onClicked: {
                                    var t = reactionInput.text.trim()
                                    if (t.length > 0) {
                                        partyView.sendReactionRequested("", t)
                                        reactionInput.text = ""
                                    }
                                }
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: parent.enabled ? Theme.accent : Theme.bgSurface
                                }
                                contentItem: Label {
                                    text: parent.text
                                    color: parent.enabled ? Theme.bgCanvas : Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                    leftPadding: 10
                                    rightPadding: 10
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
