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
}
