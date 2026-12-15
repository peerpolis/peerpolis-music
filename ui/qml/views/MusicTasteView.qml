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
    // UI Milestone 89: Library Sources & Quality analytics.
    property var librarySourcesStats: ({})
    property string librarySourcesSort: "tracks"
    property bool librarySourcesLoading: false
    property string librarySourcesError: ""
    property string reqLibrarySourcesId: ""

    readonly property var librarySourcesSortOptions: [
        { id: "tracks", label: qsTr("Most tracks"), icon: "view_list",
          description: qsTr("Ranks sources by how many downloaded tracks they contributed to the library."),
          hint: qsTr("Order the table by the number of tracks each source contributed") },
        { id: "success_rate", label: qsTr("Best success rate"), icon: "task_alt",
          description: qsTr("Ranks sources by download success rate from durable download history."),
          hint: qsTr("Order the table by download reliability from your own attempts") },
        { id: "quality", label: qsTr("Highest audio quality"), icon: "equalizer",
          description: qsTr("Ranks sources by lossless share and average bitrate."),
          hint: qsTr("Order the table by probed audio quality of downloaded tracks") },
        { id: "shared", label: qsTr("Most shared"), icon: "cloud_upload",
          description: qsTr("Ranks sources by reciprocal upload volume and active seeding tracks."),
          hint: qsTr("Order the table by reciprocal seeding contribution") }
    ]

    readonly property var sortedLibrarySources: {
        var stats = librarySourcesStats || ({})
        var rows = stats.sources && stats.sources.length ? stats.sources.slice() : []
        var sortBy = librarySourcesSort
        rows.sort(function(a, b) {
            if (!a) a = ({})
            if (!b) b = ({})
            if (sortBy === "success_rate") {
                var sr = Number(b.success_rate_pct || 0) - Number(a.success_rate_pct || 0)
                if (sr !== 0) return sr
                var att = Number(b.download_attempts || 0) - Number(a.download_attempts || 0)
                if (att !== 0) return att
            } else if (sortBy === "quality") {
                var ll = Number(b.lossless_pct || 0) - Number(a.lossless_pct || 0)
                if (ll !== 0) return ll
                var br = Number(b.avg_bitrate_kbps || 0) - Number(a.avg_bitrate_kbps || 0)
                if (br !== 0) return br
            } else if (sortBy === "shared") {
                var up = Number(b.uploaded_bytes || 0) - Number(a.uploaded_bytes || 0)
                if (up !== 0) return up
                var sd = Number(b.seeding_tracks || 0) - Number(a.seeding_tracks || 0)
                if (sd !== 0) return sd
            } else {
                var tk = Number(b.tracks_in_library || 0) - Number(a.tracks_in_library || 0)
                if (tk !== 0) return tk
            }
            return String(a.source_key || "").localeCompare(String(b.source_key || ""))
        })
        return rows
    }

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
        loadLibrarySourcesStats()
    }

    function loadLibrarySourcesStats() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        librarySourcesLoading = true
        librarySourcesError = ""
        reqLibrarySourcesId = coreBridge.callAsyncParams("library.sources.stats", {
            sort: librarySourcesSort
        })
    }

    function selectLibrarySourcesSort(sortId) {
        librarySourcesSort = String(sortId || "tracks")
        loadLibrarySourcesStats()
    }

    function formatPercent(value) {
        var n = Number(value || 0)
        var rounded = Math.round(n * 10) / 10
        var text = (Math.abs(rounded - Math.round(rounded)) < 0.05)
            ? String(Math.round(rounded))
            : rounded.toFixed(1)
        return text + "%"
    }

    function librarySourceSeedingText(row) {
        if (!row) return ""
        var stats = librarySourcesStats || ({})
        if (stats.daemon_seeding_supported === false) {
            return qsTr("Requires peerpolisd 0.66.0+")
        }
        var seeding = Number(row.seeding_tracks || 0)
        var uploaded = Number(row.uploaded_bytes || 0)
        if (seeding > 0 || uploaded > 0) {
            return qsTr("%1 seeding tracks • %2 uploaded")
                .arg(seeding).arg(Theme.formatSharedBytes(uploaded))
        }
        return qsTr("Not seeding yet")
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
                return
            }
            if (method === "library.sources.stats" && requestId === musicTasteView.reqLibrarySourcesId) {
                musicTasteView.reqLibrarySourcesId = ""
                musicTasteView.librarySourcesLoading = false
                if (!ok) {
                    musicTasteView.librarySourcesError = error || qsTr("Could not load library source quality.")
                    return
                }
                musicTasteView.librarySourcesError = ""
                musicTasteView.librarySourcesStats = data ? data : ({})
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

            // UI Milestone 89: Library Sources & Quality analytics.
            Rectangle {
                id: librarySourcesSection
                objectName: "librarySourcesQualitySection"
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                Layout.bottomMargin: Theme.spaceLg
                implicitHeight: librarySourcesCol.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: librarySourcesCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceSm

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Icon {
                            name: "library_music"
                            size: Theme.iconMd
                            color: Theme.accent
                        }

                        Label {
                            objectName: "librarySourcesTitle"
                            Layout.fillWidth: true
                            text: qsTr("Library Sources & Quality")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }
                    }

                    Label {
                        objectName: "librarySourcesSummary"
                        Layout.fillWidth: true
                        visible: Number((musicTasteView.librarySourcesStats || ({})).total_tracks || 0) > 0
                        text: {
                            var stats = musicTasteView.librarySourcesStats || ({})
                            var total = Number(stats.total_tracks || 0)
                            var known = Number(stats.known_provenance_tracks || 0)
                            var unknown = Number(stats.unknown_provenance_tracks || 0)
                            var seeding = Number(stats.total_seeding_tracks || 0)
                            var uploaded = Number(stats.total_uploaded_bytes || 0)
                            return qsTr("%1 downloaded tracks • %2 with known source • %3 unknown • %4 seeding • %5 shared")
                                .arg(total).arg(known).arg(unknown).arg(seeding)
                                .arg(Theme.formatSharedBytes(uploaded))
                        }
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.WordWrap
                    }

                    Label {
                        objectName: "librarySourcesDaemonDegraded"
                        Layout.fillWidth: true
                        visible: (musicTasteView.librarySourcesStats || ({})).daemon_seeding_supported === false
                        text: qsTr("Reciprocal seeding status requires peerpolisd 0.66.0+. Download history and audio quality remain available offline.")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.WordWrap
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs
                        visible: musicTasteView.sortedLibrarySources.length > 0

                        Repeater {
                            model: musicTasteView.librarySourcesSortOptions

                            delegate: Button {
                                id: librarySourcesSortButton
                                objectName: "librarySourcesSort_" + modelData.id
                                required property var modelData
                                readonly property bool selected: musicTasteView.librarySourcesSort === modelData.id
                                implicitHeight: 32
                                Accessible.name: qsTr("Sort library sources by %1").arg(modelData.label)
                                Accessible.description: modelData.description
                                Accessible.checkable: true
                                Accessible.checked: selected
                                onClicked: musicTasteView.selectLibrarySourcesSort(modelData.id)
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: librarySourcesSortButton.selected
                                        ? Theme.accent
                                        : (librarySourcesSortButton.hovered ? Theme.bgHover : Theme.bgElevated)
                                    border.color: librarySourcesSortButton.selected ? Theme.accent : Theme.borderSubtle
                                    border.width: 1
                                }
                                contentItem: RowLayout {
                                    spacing: 4
                                    Icon {
                                        name: modelData.icon
                                        size: Theme.iconXs
                                        color: librarySourcesSortButton.selected ? Theme.bgCanvas : Theme.textSecondary
                                    }
                                    Label {
                                        text: modelData.label
                                        color: librarySourcesSortButton.selected ? Theme.bgCanvas : Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                    }
                                }
                                HoverToolTip { text: modelData.hint }
                            }
                        }

                        Item { Layout.fillWidth: true }
                    }

                    Label {
                        objectName: "librarySourcesError"
                        Layout.fillWidth: true
                        visible: musicTasteView.librarySourcesError.length > 0
                        text: musicTasteView.librarySourcesError
                        color: Theme.statusError
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.WordWrap
                    }

                    Rectangle {
                        objectName: "librarySourcesEmpty"
                        Layout.fillWidth: true
                        visible: !musicTasteView.librarySourcesLoading
                            && musicTasteView.sortedLibrarySources.length === 0
                        implicitHeight: librarySourcesEmptyCol.implicitHeight + Theme.spaceLg * 2
                        radius: Theme.radiusSm
                        color: Theme.bgElevated

                        ColumnLayout {
                            id: librarySourcesEmptyCol
                            anchors.centerIn: parent
                            width: parent.width - Theme.spaceLg * 2
                            spacing: Theme.spaceXs

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("No downloaded sources yet")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Downloaded tracks will appear here grouped by their original source, audio quality, download reliability, and reciprocal seeding contribution.")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.WordWrap
                            }
                        }
                    }

                    Repeater {
                        model: musicTasteView.sortedLibrarySources

                        delegate: Rectangle {
                            id: librarySourceRow
                            objectName: "librarySourceStatsRow"
                            required property var modelData
                            Layout.fillWidth: true
                            implicitHeight: sourceRowCol.implicitHeight + Theme.spaceSm * 2
                            radius: Theme.radiusSm
                            color: Theme.bgElevated
                            Accessible.role: Accessible.ListItem
                            Accessible.name: {
                                var row = modelData
                                return qsTr("%1, %2 tracks, %3 success rate")
                                    .arg(String(row.display_label || qsTr("Unknown / Legacy Import")))
                                    .arg(Number(row.tracks_in_library || 0))
                                    .arg(musicTasteView.formatPercent(row.success_rate_pct || 0))
                            }
                            Accessible.description: qsTr("Library source quality and reciprocal seeding summary")

                            ColumnLayout {
                                id: sourceRowCol
                                anchors.fill: parent
                                anchors.margins: Theme.spaceSm
                                spacing: 4

                                RowLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceSm

                                    Label {
                                        objectName: "librarySourceDisplayLabel"
                                        Layout.fillWidth: true
                                        text: modelData.display_label || qsTr("Unknown / Legacy Import")
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        objectName: "librarySourceShareLabel"
                                        text: qsTr("%1 tracks • %2 of library")
                                            .arg(Number(modelData.tracks_in_library || 0))
                                            .arg(musicTasteView.formatPercent(modelData.library_share_pct || 0))
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                    }
                                }

                                Item {
                                    Layout.fillWidth: true
                                    implicitHeight: 6
                                    Rectangle {
                                        anchors.fill: parent
                                        radius: 3
                                        color: Theme.bgCanvas
                                    }
                                    Rectangle {
                                        anchors.left: parent.left
                                        anchors.top: parent.top
                                        anchors.bottom: parent.bottom
                                        width: parent.width * Math.min(1.0, Math.max(0.0, Number(modelData.library_share_pct || 0) / 100.0))
                                        radius: 3
                                        color: Theme.accent
                                    }
                                }

                                Label {
                                    objectName: "librarySourceSuccessLabel"
                                    Layout.fillWidth: true
                                    text: Number(modelData.download_attempts || 0) > 0
                                        ? qsTr("%1 / %2 succeeded • %3 success rate")
                                            .arg(Number(modelData.download_successes || 0))
                                            .arg(Number(modelData.download_attempts || 0))
                                            .arg(musicTasteView.formatPercent(modelData.success_rate_pct || 0))
                                        : qsTr("No download attempts recorded yet")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }

                                Label {
                                    objectName: "librarySourceQualityLabel"
                                    Layout.fillWidth: true
                                    text: qsTr("%1 lossless • %2 • avg %3 kbps")
                                        .arg(musicTasteView.formatPercent(modelData.lossless_pct || 0))
                                        .arg(String(modelData.dominant_codec || qsTr("Unknown codec")))
                                        .arg(Number(modelData.avg_bitrate_kbps || 0))
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }

                                Label {
                                    objectName: "librarySourceSeedingLabel"
                                    Layout.fillWidth: true
                                    text: musicTasteView.librarySourceSeedingText(modelData)
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
