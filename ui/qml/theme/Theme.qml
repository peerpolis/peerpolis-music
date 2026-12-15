pragma Singleton
import QtQuick

QtObject {
    // Spotify-inspired dark palette (SPEC.md Section 6.1)
    readonly property color bgCanvas: "#121212"
    readonly property color bgSurface: "#181818"
    readonly property color bgElevated: "#202020"
    readonly property color bgHover: "#282828"
    readonly property color borderSubtle: "#2A2A2A"

    readonly property color textPrimary: "#FFFFFF"
    readonly property color textSecondary: "#B3B3B3"
    readonly property color textMuted: "#7A7A7A"

    readonly property color accent: "#1DB954"
    readonly property color accentHover: "#1ED760"
    readonly property color accentTint: "#221DB954"
    // UI Milestone 21: buffered-ahead layer. 3.09:1 against bgHover (track); a 1 px
    // track-coloured gap separates it from the accent played fill (supplementary state,
    // also exposed through the seek slider's accessible description).
    readonly property color bufferFill: "#5A7A63"
    readonly property color statusError: "#E5534B"
    readonly property color statusWarning: "#E3B341"

    // Focus rings & keyboard selection (UI Milestone 16)
    readonly property color focusRingLight: "#FFFFFF"
    readonly property color focusRingDark: "#121212"
    readonly property int focusRingWidth: 2
    readonly property int focusRingInnerWidth: 1
    readonly property color selectionOutline: "#3A3A3A"
    readonly property int selectionOutlineWidth: 1

    // Availability pill colors
    readonly property color tierLocal: "#1DB954"
    readonly property color tierPrivateGroup: "#58A6FF"
    readonly property color tierPublicGroup: "#A371F7"
    readonly property color tierExternal: "#E3B341"
    readonly property color tierUnknown: "#404040"

    // Swarm visibility badge colors (ISOLATED / HYBRID_RECIPROCAL / PUBLIC_OPEN)
    readonly property color visibilityIsolated: "#58A6FF"
    readonly property color visibilityHybrid: "#E3B341"
    readonly property color visibilityPublic: "#A371F7"

    // Spacing & radii
    readonly property int spaceXs: 4
    readonly property int spaceSm: 8
    readonly property int spaceMd: 16
    readonly property int spaceLg: 24

    readonly property int radiusSm: 6
    readonly property int radiusMd: 10
    readonly property int radiusPill: 999

    // Typography
    readonly property int fontXs: 11
    readonly property int fontSm: 13
    readonly property int fontMd: 15
    readonly property int fontLg: 20
    readonly property int fontXl: 28

    // Icon pictogram sizes (UI Milestone 87: Material Symbols Rounded)
    readonly property int iconXs: 16
    readonly property int iconSm: 18
    readonly property int iconMd: 20
    readonly property int iconLg: 24

    // Responsive layout dimensions
    readonly property int compactBreakpoint: 720
    readonly property int sidebarExpandedWidth: 232
    readonly property int sidebarCollapsedWidth: 72
    readonly property int drawerWidth: 300
    readonly property int topBarHeight: 60
    readonly property int playerBarHeight: 84
    readonly property int miniPlayerHeight: 64
    readonly property int bottomNavHeight: 60
    readonly property int touchTargetMin: 44
    readonly property int mediaCardWidth: 168
    readonly property int mediaCardHeight: 236

    function availabilityColor(tier) {
        switch (tier) {
        case "local": return tierLocal
        case "private_group": return tierPrivateGroup
        case "public_group": return tierPublicGroup
        case "external": return tierExternal
        default: return tierUnknown
        }
    }

    function availabilityLabel(tier) {
        switch (tier) {
        case "local": return qsTr("Local")
        case "private_group": return qsTr("Group")
        case "public_group": return qsTr("Public")
        case "external": return qsTr("Addon")
        default: return qsTr("Catalog")
        }
    }

    function visibilityColor(vis) {
        switch (vis) {
        case "ISOLATED":
        case "SWARM_VISIBILITY_ISOLATED":
            return visibilityIsolated
        case "HYBRID_RECIPROCAL":
        case "SWARM_VISIBILITY_HYBRID_RECIPROCAL":
            return visibilityHybrid
        case "PUBLIC_OPEN":
        case "SWARM_VISIBILITY_PUBLIC_OPEN":
            return visibilityPublic
        default:
            return tierUnknown
        }
    }

    function visibilityLabel(vis) {
        switch (vis) {
        case "ISOLATED":
        case "SWARM_VISIBILITY_ISOLATED":
            return "ISOLATED"
        case "HYBRID_RECIPROCAL":
        case "SWARM_VISIBILITY_HYBRID_RECIPROCAL":
            return "HYBRID_RECIPROCAL"
        case "PUBLIC_OPEN":
        case "SWARM_VISIBILITY_PUBLIC_OPEN":
            return "PUBLIC_OPEN"
        default:
            return ""
        }
    }

    function tintColor(colorVal, alphaValue) {
        var src = colorVal
        if (src === undefined || src === null || (typeof src === "string" && src.trim().length === 0)) {
            src = "#1DB954"
        }
        var c = Qt.color(src)
        return Qt.rgba(c.r, c.g, c.b, alphaValue)
    }

    // UI M43: unified audio quality formatter shared by PlayerBar, NowPlayingSheet,
    // SourcesPanel, AlbumSourcesDialog, and QueuePanel. Only non-zero fields appear.
    function formatSampleRate(sampleRateHz) {
        var sr = Number(sampleRateHz || 0)
        if (sr <= 0) return ""
        var khz = sr / 1000.0
        var rounded = Math.round(khz * 10) / 10
        return (Math.abs(rounded - Math.round(rounded)) < 0.05
            ? String(Math.round(rounded))
            : rounded.toFixed(1)) + " kHz"
    }

    // UI Milestone 89: compact shared-bytes and availability/origin/seeding
    // helpers shared by PlayerBar, NowPlayingSheet, SourcesPanel and the
    // Library Sources & Quality analytics section.
    function formatSharedBytes(bytes) {
        var value = Number(bytes || 0)
        if (value <= 0) return qsTr("0 B")
        var units = ["B", "KB", "MB", "GB", "TB"]
        var idx = 0
        while (value >= 1024 && idx < units.length - 1) {
            value = value / 1024
            ++idx
        }
        return (idx === 0 ? Math.round(value) : value.toFixed(1)) + " " + units[idx]
    }

    function isTorrentOrigin(providerKind, delivery) {
        var kind = providerKind ? String(providerKind).trim().toLowerCase() : ""
        var deliv = delivery ? String(delivery).trim().toLowerCase() : ""
        return kind === "torznab" || kind === "peerpolis" || kind === "debrid"
            || deliv === "swarm" || deliv === "peerpolis" || deliv === "debrid"
    }

    function formatSeedingStatus(seedingActive, uploadedBytes, providerKind, delivery, supported) {
        if (!isTorrentOrigin(providerKind, delivery)) {
            return qsTr("Not a torrent source")
        }
        if (supported === false) {
            return qsTr("Requires peerpolisd 0.66.0+")
        }
        if (seedingActive) {
            return qsTr("Seeding reciprocally • %1 shared").arg(formatSharedBytes(uploadedBytes))
        }
        return qsTr("Not currently seeding")
    }

    function formatAudioQuality(codec, bitrateKbps, sampleRateHz, bitDepth, compact) {
        var parts = []
        var c = codec ? String(codec).trim().toUpperCase() : ""
        var br = Number(bitrateKbps || 0)
        var srText = formatSampleRate(sampleRateHz)
        var bd = Number(bitDepth || 0)

        if (compact) {
            if (c.length > 0) parts.push(c)
            if (bd > 0 && srText.length > 0) {
                parts.push(String(bd) + "-bit/" + srText)
            } else if (bd > 0) {
                parts.push(String(bd) + "-bit")
            } else if (srText.length > 0 && br <= 0) {
                parts.push(srText)
            } else if (br > 0) {
                parts.push(String(br) + " kbps")
            }
            return parts.join(" • ")
        }

        if (c.length > 0) parts.push(c)
        if (br > 0) parts.push(String(br) + " kbps")
        if (srText.length > 0) parts.push(srText)
        if (bd > 0) parts.push(String(bd) + "-bit")
        return parts.join(" • ")
    }

    // UI M44: human-readable origin label for the active stream (YouTube Music, Archive.org,
    // BitTorrent / Torznab indexer, Debrid provider, named Addon, PeerPolis group/public, or Local)
    // instead of a generic "Addon" tag whenever origin telemetry is available.
    function formatStreamOrigin(tier, providerName, sourceLabel, delivery, providerKind, groupName, debridProviderName, compact) {
        var t = Number(tier || 0)
        var pname = providerName ? String(providerName).trim() : ""
        var slabel = sourceLabel ? String(sourceLabel).trim() : ""
        var deliv = delivery ? String(delivery).trim().toLowerCase() : ""
        var kind = providerKind ? String(providerKind).trim().toLowerCase() : ""
        var gname = groupName ? String(groupName).trim() : ""
        var debrid = debridProviderName ? String(debridProviderName).trim() : ""
        var isCompact = (compact === true)

        var isGenericName = function(v) {
            var low = v.toLowerCase()
            return low === "" || low === "addon" || low === "external addon" || low === "external" || low === "source"
        }
        var isGenericTorznab = function(v) {
            var low = v.toLowerCase()
            return isGenericName(v) || low === "torznab" || low === "torznab indexer"
        }
        var isGenericTier = function(v) {
            var low = v.toLowerCase()
            return isGenericName(v) || low === "local" || low === "local / pool"
                || low === "group" || low === "private group"
                || low === "public" || low === "public group" || low === "public swarm"
        }

        if (deliv === "debrid" || debrid.length > 0) {
            var debridLabel = debrid.length > 0 ? debrid : qsTr("Debrid")
            if (!isCompact && !isGenericTorznab(pname) && pname.toLowerCase() !== debridLabel.toLowerCase()) {
                return debridLabel + " (" + pname + ")"
            }
            return debridLabel
        }

        if (kind === "youtube_music" || deliv === "youtube_music") {
            if (!isCompact && slabel.toLowerCase().indexOf("library") >= 0) {
                return qsTr("YouTube Music (Library)")
            }
            return !isGenericName(pname) ? pname : qsTr("YouTube Music")
        }

        if (kind === "archive_org" || deliv === "archive") {
            if (isCompact && (pname.length === 0 || pname.toLowerCase() === "internet archive")) {
                return qsTr("Archive.org")
            }
            return !isGenericName(pname) ? pname : qsTr("Archive.org")
        }

        if (kind === "torznab" || deliv === "swarm") {
            if (!isGenericTorznab(pname)) {
                return isCompact
                    ? qsTr("BitTorrent (%1)").arg(pname)
                    : qsTr("BitTorrent • %1").arg(pname)
            }
            return qsTr("BitTorrent")
        }

        if (kind === "http_addon" || kind === "subprocess_plugin") {
            if (!isGenericName(pname)) return pname
            if (!isGenericName(slabel)) return slabel
            return qsTr("Addon")
        }

        // UI Milestone 89: local availability never erases the original source.
        // Unknown/legacy pins use the honest fallback instead of "Offline Pin".
        if (kind === "offline_pin" || kind === "daemon_library"
                || slabel.toLowerCase() === "offline pinned"
                || slabel.toLowerCase() === "offline pin"
                || slabel.toLowerCase() === "offline library"
                || slabel.toLowerCase() === "daemon library") {
            if (!isGenericName(pname) && pname.toLowerCase() !== "daemon library"
                    && pname.toLowerCase() !== "offline library") {
                return pname
            }
            if (!isGenericName(slabel) && slabel.toLowerCase() !== "offline pinned"
                    && slabel.toLowerCase() !== "offline pin"
                    && slabel.toLowerCase() !== "offline library"
                    && slabel.toLowerCase() !== "daemon library") {
                return slabel
            }
            return qsTr("Local Library (origin unknown)")
        }

        if (kind === "peerpolis" || deliv === "peerpolis" || (t >= 1 && t <= 3)) {
            if (t === 1) {
                if (slabel.length > 0 && slabel.toLowerCase() !== "local" && slabel.toLowerCase() !== "local / pool") {
                    return slabel
                }
                if (kind === "peerpolis" || deliv === "peerpolis") {
                    if (!isGenericTier(gname)) {
                        return isCompact ? qsTr("PeerPolis (%1)").arg(gname) : qsTr("PeerPolis Local • %1").arg(gname)
                    }
                    return isCompact ? qsTr("PeerPolis") : qsTr("PeerPolis Local")
                }
                if (!isGenericTier(pname)) return pname
                return qsTr("Local")
            }
            if (t === 2) {
                var grp = !isGenericTier(gname) ? gname : (!isGenericTier(pname) ? pname : "")
                if (grp.length > 0) {
                    return isCompact ? qsTr("PeerPolis (%1)").arg(grp) : qsTr("PeerPolis Group • %1").arg(grp)
                }
                return qsTr("PeerPolis Group")
            }
            if (t === 3) {
                var pubGrp = !isGenericTier(gname) ? gname : (!isGenericTier(pname) ? pname : "")
                if (pubGrp.length > 0) {
                    return isCompact ? qsTr("PeerPolis (%1)").arg(pubGrp) : qsTr("PeerPolis Public • %1").arg(pubGrp)
                }
                return qsTr("PeerPolis Public")
            }
        }

        if (!isGenericName(pname)) return pname
        if (!isGenericName(slabel)) return slabel
        if (t === 4) return qsTr("Addon")
        return ""
    }
}
