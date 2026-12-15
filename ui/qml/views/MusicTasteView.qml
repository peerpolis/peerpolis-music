import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: musicTasteView
    objectName: "musicTasteView"

    Accessible.name: qsTr("Music Taste")

    signal openArtist(string mbid, var hint)
    signal openAlbum(string mbid, var hint)
    signal playTrack(var track)
    signal startRadioFromTrack(var track)

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null

    property string selectedPeriod: "30d"
    property bool loading: false
    property string errorText: ""
    property string pendingReqId: ""

    property int totalPlays: 0
    property double totalDurationMs: 0
    property int uniqueArtists: 0
    property int uniqueAlbums: 0
    property int uniqueTracks: 0
    property int peakHour: -1
    property var topArtists: []
    property var topAlbums: []
    property var topTracks: []
    property var topGenres: []
    property var timelineBuckets: []
    property var peakHours: []

    readonly property var periodOptions: [
        { id: "7d", label: qsTr("7 Days") },
        { id: "30d", label: qsTr("30 Days") },
        { id: "year", label: qsTr("This Year") },
        { id: "all", label: qsTr("All Time") }
    ]

    function formatHoursText(ms) {
        if (!ms || ms <= 0) return "0.0 h"
        var hours = ms / 3600000.0
        if (hours < 1.0) {
            return Math.max(1, Math.round(ms / 60000.0)) + " min"
        }
        return hours.toFixed(1) + " h"
    }

    function maxBucketPlays(list) {
        var m = 1
        if (!list) return m
        for (var i = 0; i < list.length; ++i) {
            var v = Number(list[i].play_count || 0)
            if (v > m) m = v
        }
        return m
    }

    function loadStats(period) {
        if (period && period.length > 0) {
            selectedPeriod = period
        }
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        loading = true
        errorText = ""
        pendingReqId = coreBridge.callAsyncParams("stats.summary", {
            period: selectedPeriod
        })
    }

    function applySummary(data) {
        if (!data) return
        totalPlays = Number(data.total_plays || 0)
        totalDurationMs = Number(data.total_duration_ms || 0)
        uniqueArtists = Number(data.unique_artists || 0)
        uniqueAlbums = Number(data.unique_albums || 0)
        uniqueTracks = Number(data.unique_tracks || 0)
        peakHour = (data.peak_hour !== undefined) ? Number(data.peak_hour) : -1
        topArtists = data.top_artists || []
        topAlbums = data.top_albums || []
        topTracks = data.top_tracks || []
        topGenres = data.top_genres || []
        timelineBuckets = data.timeline_buckets || []
        peakHours = data.peak_hours || []
    }

    Component.onCompleted: {
        if (hasBridge && coreBridge.coreConnected) {
            loadStats(selectedPeriod)
        }
    }

    Connections {
        target: musicTasteView.hasBridge ? coreBridge : null

        function onCoreConnectedChanged() {
            if (coreBridge.coreConnected) {
                musicTasteView.loadStats(musicTasteView.selectedPeriod)
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "stats.summary" && requestId === musicTasteView.pendingReqId) {
                musicTasteView.pendingReqId = ""
                musicTasteView.loading = false
                if (!ok) {
                    musicTasteView.errorText = error || qsTr("Could not compute your Music Taste.")
                    return
                }
                musicTasteView.applySummary(data)
            }
        }
    }

    ScrollView {
        anchors.fill: parent
        clip: true
        contentWidth: availableWidth

        ColumnLayout {
            width: parent.width
            spacing: Theme.spaceLg

            // Header + Period Selector Pills
            RowLayout {
                Layout.fillWidth: true
                Layout.topMargin: Theme.spaceMd
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 4

                    Label {
                        objectName: "tasteHeaderTitle"
                        text: qsTr("Music Taste")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXl
                        font.bold: true
                        Accessible.name: qsTr("Music Taste")
                    }

                    Label {
                        text: qsTr("Your listening history, analyzed on this device — it never leaves it.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        wrapMode: Text.WordWrap
                        Layout.fillWidth: true
                    }
                }

                RowLayout {
                    spacing: Theme.spaceXs

                    Repeater {
                        model: musicTasteView.periodOptions

                        delegate: Button {
                            id: periodBtn
                            objectName: "tastePeriod_" + (modelData && modelData.id ? modelData.id : "")
                            required property var modelData
                            readonly property bool isSelected: musicTasteView.selectedPeriod === modelData.id
                            text: modelData.label
                            implicitHeight: 34
                            Accessible.checkable: true
                            Accessible.checked: periodBtn.isSelected
                            onClicked: musicTasteView.loadStats(modelData.id)

                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: periodBtn.isSelected
                                    ? Theme.accent
                                    : (periodBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                                border.color: periodBtn.isSelected ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }

                            contentItem: Label {
                                text: periodBtn.text
                                color: periodBtn.isSelected ? Theme.bgCanvas : Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: 12
                                rightPadding: 12
                                horizontalAlignment: Text.AlignHCenter
                                verticalAlignment: Text.AlignVCenter
                            }
                        }
                    }

                    Button {
                        id: refreshBtn
                        objectName: "tasteRefreshButton"
                        text: qsTr("Refresh")
                        implicitHeight: 34
                        onClicked: musicTasteView.loadStats(musicTasteView.selectedPeriod)
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: refreshBtn.hovered ? Theme.bgHover : Theme.bgElevated
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: refreshBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: 10
                            rightPadding: 10
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }

            // Loading / Error Banner
            Label {
                visible: musicTasteView.errorText.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                text: musicTasteView.errorText
                color: Theme.statusError
                font.pixelSize: Theme.fontSm
                wrapMode: Text.WordWrap
            }

            // Empty State
            Rectangle {
                visible: !musicTasteView.loading && musicTasteView.totalPlays === 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                implicitHeight: 160
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    anchors.centerIn: parent
                    spacing: Theme.spaceSm

                    Label {
                        Layout.alignment: Qt.AlignHCenter
                        text: qsTr("No listening activity recorded in this period yet")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Label {
                        objectName: "tasteEmptyState"
                        Layout.alignment: Qt.AlignHCenter
                        text: qsTr("Play tracks across your library, PeerPolis groups, or channels to build your Music Taste.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }
                }
            }

            // KPI Summary Cards Row
            GridLayout {
                visible: musicTasteView.totalPlays > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                columns: musicTasteView.width > 900 ? 4 : 2
                columnSpacing: Theme.spaceMd
                rowSpacing: Theme.spaceMd

                Repeater {
                    model: [
                        { label: qsTr("Listening Time"), value: musicTasteView.formatHoursText(musicTasteView.totalDurationMs), accent: Theme.accent },
                        { label: qsTr("Total Plays"), value: String(musicTasteView.totalPlays), accent: Theme.tierPrivateGroup },
                        { label: qsTr("Unique Artists"), value: String(musicTasteView.uniqueArtists), accent: Theme.tierPublicGroup },
                        {
                            label: qsTr("Unique Tracks • Peak Hour"),
                            value: String(musicTasteView.uniqueTracks) + (musicTasteView.peakHour >= 0 ? (" • " + (musicTasteView.peakHour < 10 ? "0" : "") + musicTasteView.peakHour + ":00") : ""),
                            accent: Theme.statusWarning
                        }
                    ]

                    delegate: Rectangle {
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: 92
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: 6

                            Label {
                                text: modelData.label
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                                Layout.fillWidth: true
                            }

                            Label {
                                text: modelData.value
                                color: modelData.accent
                                font.pixelSize: Theme.fontLg
                                font.bold: true
                                elide: Text.ElideRight
                                Layout.fillWidth: true
                            }
                        }
                    }
                }
            }

            // Activity Timeline & Peak Listening Hours Charts
            RowLayout {
                visible: musicTasteView.totalPlays > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd

                // Daily / Monthly Listening Histogram
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredWidth: 1
                    implicitHeight: 200
                    radius: Theme.radiusMd
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            text: qsTr("Listening Timeline")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            spacing: 4

                            readonly property int maxVal: musicTasteView.maxBucketPlays(musicTasteView.timelineBuckets)

                            Repeater {
                                model: musicTasteView.timelineBuckets

                                delegate: ColumnLayout {
                                    required property var modelData
                                    required property int index
                                    Layout.fillWidth: true
                                    Layout.fillHeight: true
                                    spacing: 4

                                    Item {
                                        Layout.fillWidth: true
                                        Layout.fillHeight: true

                                        Rectangle {
                                            anchors.bottom: parent.bottom
                                            anchors.horizontalCenter: parent.horizontalCenter
                                            width: Math.max(4, Math.min(20, parent.width - 2))
                                            height: {
                                                var c = Number(modelData.play_count || 0)
                                                if (c <= 0) return 3
                                                return Math.max(8, Math.round(parent.height * (c / Math.max(1, musicTasteView.maxBucketPlays(musicTasteView.timelineBuckets)))))
                                            }
                                            radius: 3
                                            color: Number(modelData.play_count || 0) > 0 ? Theme.accent : Theme.bgHover
                                        }
                                    }

                                    Label {
                                        Layout.alignment: Qt.AlignHCenter
                                        visible: musicTasteView.timelineBuckets.length <= 14 || (index % 5 === 0)
                                        text: modelData.label || ""
                                        color: Theme.textMuted
                                        font.pixelSize: 9
                                    }
                                }
                            }
                        }
                    }
                }

                // 24-Hour Peak Listening Hours Histogram
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredWidth: 1
                    implicitHeight: 200
                    radius: Theme.radiusMd
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            text: qsTr("Peak Listening Hours (24h)")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            spacing: 2

                            Repeater {
                                model: musicTasteView.peakHours

                                delegate: ColumnLayout {
                                    required property var modelData
                                    required property int index
                                    Layout.fillWidth: true
                                    Layout.fillHeight: true
                                    spacing: 4

                                    Item {
                                        Layout.fillWidth: true
                                        Layout.fillHeight: true

                                        Rectangle {
                                            anchors.bottom: parent.bottom
                                            anchors.horizontalCenter: parent.horizontalCenter
                                            width: Math.max(3, Math.min(14, parent.width - 1))
                                            height: {
                                                var c = Number(modelData.play_count || 0)
                                                if (c <= 0) return 3
                                                return Math.max(8, Math.round(parent.height * (c / Math.max(1, musicTasteView.maxBucketPlays(musicTasteView.peakHours)))))
                                            }
                                            radius: 2
                                            color: Number(modelData.hour) === musicTasteView.peakHour && Number(modelData.play_count || 0) > 0
                                                ? Theme.statusWarning
                                                : (Number(modelData.play_count || 0) > 0 ? Theme.tierPrivateGroup : Theme.bgHover)
                                        }
                                    }

                                    Label {
                                        Layout.alignment: Qt.AlignHCenter
                                        visible: index % 4 === 0
                                        text: (index < 10 ? "0" : "") + index
                                        color: Theme.textMuted
                                        font.pixelSize: 9
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Top Genres Pills
            Rectangle {
                visible: musicTasteView.topGenres.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                implicitHeight: genresCol.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: genresCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Top Genres")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Flow {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Repeater {
                            model: musicTasteView.topGenres

                            delegate: Rectangle {
                                required property var modelData
                                implicitHeight: 28
                                implicitWidth: genreLbl.implicitWidth + 20
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.tierPublicGroup, 0.22)
                                border.color: Theme.tierPublicGroup
                                border.width: 1

                                Label {
                                    id: genreLbl
                                    anchors.centerIn: parent
                                    text: (modelData.genre || "") + " • " + Number(modelData.play_count || 0)
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                }
                            }
                        }
                    }
                }
            }

            // Top Artists & Top Albums Side-by-Side
            RowLayout {
                visible: musicTasteView.totalPlays > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd

                // Top Artists
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredWidth: 1
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: topArtistsCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: topArtistsCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            text: qsTr("Top Artists")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        Repeater {
                            model: musicTasteView.topArtists

                            delegate: Rectangle {
                                id: artistRow
                                objectName: "tasteArtistRow"
                                required property var modelData
                                required property int index
                                Layout.fillWidth: true
                                implicitHeight: 42
                                radius: Theme.radiusSm
                                color: artistMouse.containsMouse ? Theme.bgHover : "transparent"
                                Accessible.role: Accessible.ListItem
                                Accessible.name: qsTr("Artist: %1, %2 plays")
                                    .arg(modelData.artist_name || qsTr("Unknown Artist"))
                                    .arg(Number(modelData.play_count || 0))
                                Accessible.description: modelData.artist_mbid && modelData.artist_mbid.length > 0
                                    ? "" : qsTr("No linked artist profile for this entry")

                                MouseArea {
                                    id: artistMouse
                                    objectName: "tasteArtistRowClickArea"
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    enabled: !!(modelData.artist_mbid && modelData.artist_mbid.length > 0)
                                    cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                                    onClicked: musicTasteView.openArtist(modelData.artist_mbid, null)
                                }

                                RowLayout {
                                    anchors.fill: parent
                                    anchors.leftMargin: Theme.spaceSm
                                    anchors.rightMargin: Theme.spaceSm
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.preferredWidth: 22
                                        text: String(index + 1)
                                        color: index < 3 ? Theme.accent : Theme.textMuted
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: modelData.artist_name || qsTr("Unknown Artist")
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        text: qsTr("%1 plays").arg(Number(modelData.play_count || 0))
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                    }
                                }
                            }
                        }
                    }
                }

                // Top Albums
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredWidth: 1
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: topAlbumsCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: topAlbumsCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            text: qsTr("Top Albums")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        Repeater {
                            model: musicTasteView.topAlbums

                            delegate: Rectangle {
                                id: albumRow
                                objectName: "tasteAlbumRow"
                                required property var modelData
                                required property int index
                                Layout.fillWidth: true
                                implicitHeight: 46
                                radius: Theme.radiusSm
                                color: albumMouse.containsMouse ? Theme.bgHover : "transparent"
                                Accessible.role: Accessible.ListItem
                                Accessible.name: {
                                    var albumTitle = modelData.album_title || qsTr("Unknown Album")
                                    var albumArtist = modelData.artist_name || ""
                                    var albumPlays = Number(modelData.play_count || 0)
                                    return albumArtist.length > 0
                                        ? qsTr("Album: %1 by %2, %3 plays").arg(albumTitle).arg(albumArtist).arg(albumPlays)
                                        : qsTr("Album: %1, %2 plays").arg(albumTitle).arg(albumPlays)
                                }
                                Accessible.description: modelData.album_mbid && modelData.album_mbid.length > 0
                                    ? "" : qsTr("No linked album for this entry")

                                MouseArea {
                                    id: albumMouse
                                    objectName: "tasteAlbumRowClickArea"
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    enabled: !!(modelData.album_mbid && modelData.album_mbid.length > 0)
                                    cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                                    onClicked: musicTasteView.openAlbum(modelData.album_mbid, null)
                                }

                                RowLayout {
                                    anchors.fill: parent
                                    anchors.leftMargin: Theme.spaceSm
                                    anchors.rightMargin: Theme.spaceSm
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.preferredWidth: 22
                                        text: String(index + 1)
                                        color: index < 3 ? Theme.accent : Theme.textMuted
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                    }

                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 2

                                        Label {
                                            Layout.fillWidth: true
                                            text: modelData.album_title || qsTr("Unknown Album")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: modelData.artist_name || ""
                                            color: Theme.textSecondary
                                            font.pixelSize: Theme.fontXs
                                            elide: Text.ElideRight
                                        }
                                    }

                                    Label {
                                        text: qsTr("%1 plays").arg(Number(modelData.play_count || 0))
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Top Tracks Section
            Rectangle {
                visible: musicTasteView.topTracks.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                Layout.bottomMargin: Theme.spaceLg
                implicitHeight: topTracksCol.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: topTracksCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Top Tracks")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Repeater {
                        model: musicTasteView.topTracks

                        delegate: Rectangle {
                            id: trRow
                            objectName: "tasteTrackRow"
                            required property var modelData
                            required property int index
                            Layout.fillWidth: true
                            implicitHeight: 48
                            radius: Theme.radiusSm
                            color: trMouse.containsMouse ? Theme.bgHover : "transparent"
                            Accessible.role: Accessible.ListItem
                            Accessible.name: {
                                var trackTitle = modelData.title || qsTr("Unknown Track")
                                var trackArtist = modelData.artist_name || ""
                                var trackPlays = Number(modelData.play_count || 0)
                                return trackArtist.length > 0
                                    ? qsTr("Track: %1 by %2, %3 plays").arg(trackTitle).arg(trackArtist).arg(trackPlays)
                                    : qsTr("Track: %1, %2 plays").arg(trackTitle).arg(trackPlays)
                            }

                            MouseArea {
                                id: trMouse
                                objectName: "tasteTrackRowClickArea"
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: musicTasteView.playTrack({
                                    recording_mbid: modelData.recording_mbid || "",
                                    title: modelData.title || "",
                                    artist_mbid: modelData.artist_mbid || "",
                                    artist_name: modelData.artist_name || "",
                                    album_mbid: modelData.album_mbid || "",
                                    album_title: modelData.album_title || "",
                                    duration_ms: Number(modelData.duration_ms || 0),
                                    cover_path: modelData.cover_path || ""
                                })
                            }

                            RowLayout {
                                anchors.fill: parent
                                anchors.leftMargin: Theme.spaceSm
                                anchors.rightMargin: Theme.spaceSm
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.preferredWidth: 22
                                    visible: !trMouse.containsMouse
                                    text: String(index + 1)
                                    color: index < 3 ? Theme.accent : Theme.textMuted
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }

                                Icon {
                                    Layout.preferredWidth: 22
                                    visible: trMouse.containsMouse
                                    name: "play_arrow"
                                    size: Theme.iconSm
                                    color: Theme.accent
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2

                                    Label {
                                        Layout.fillWidth: true
                                        text: modelData.title || qsTr("Unknown Track")
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: (modelData.artist_name || "") + (modelData.album_title ? (" • " + modelData.album_title) : "")
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        elide: Text.ElideRight
                                    }
                                }

                                Label {
                                    text: qsTr("%1 plays").arg(Number(modelData.play_count || 0))
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }

                                Button {
                                    id: radioTrackBtn
                                    objectName: "tasteTrackRadioButton"
                                    text: qsTr("Radio")
                                    implicitHeight: 26
                                    Accessible.name: qsTr("Start radio from this track")
                                    HoverToolTip { text: qsTr("Start a radio station from this track") }
                                    onClicked: musicTasteView.startRadioFromTrack({
                                        recording_mbid: modelData.recording_mbid || "",
                                        title: modelData.title || "",
                                        artist_mbid: modelData.artist_mbid || "",
                                        artist_name: modelData.artist_name || "",
                                        album_mbid: modelData.album_mbid || "",
                                        album_title: modelData.album_title || "",
                                        duration_ms: Number(modelData.duration_ms || 0),
                                        cover_path: modelData.cover_path || ""
                                    })
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: radioTrackBtn.hovered ? Theme.bgElevated : "transparent"
                                        border.color: Theme.borderSubtle
                                        border.width: 1
                                    }
                                    contentItem: Label {
                                        text: radioTrackBtn.text
                                        color: Theme.textPrimary
                                        font.pixelSize: 10
                                        leftPadding: 8
                                        rightPadding: 8
                                        horizontalAlignment: Text.AlignHCenter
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
