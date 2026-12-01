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
    readonly property color statusError: "#E5534B"
    readonly property color statusWarning: "#E3B341"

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
    readonly property int sidebarExpandedWidth: 232
    readonly property int sidebarCollapsedWidth: 72
    readonly property int drawerWidth: 300
    readonly property int topBarHeight: 60
    readonly property int playerBarHeight: 84
}
