import QtQuick
import PeerPolis.Music

// UI Milestone 87: the single source of pictograms in the app.
//
// Renders the Material Symbols Rounded glyph for `name` at `size` using the
// frozen codepoints in MaterialCodepoints (never ligature text). Callers set
// `color` like any Text; active-state convention is Theme.accent.
//
// Failure mode (honest, no dead ends): font not ready or unknown name ->
// the readable name string renders and IconFont.warnOnce reports it once.
// This component stays free of business logic; it is purely presentation.
Text {
    id: root

    // Material Symbols name, e.g. "play_arrow". Never translated.
    property string name: ""

    // Icon size from the Theme tokens (iconXs/iconSm/iconMd/iconLg).
    property int size: Theme.iconMd

    // Codepoint for `name` from the frozen map, "" when unmapped.
    readonly property string glyph: MaterialCodepoints.map[name] || ""

    text: IconFont.ready && glyph.length > 0 ? glyph : name
    font.family: IconFont.family
    font.pixelSize: size
    font.bold: false

    // Pictograms are decorative: the owning control owns accessibility.
    Accessible.ignored: true

    horizontalAlignment: Text.AlignHCenter
    verticalAlignment: Text.AlignVCenter

    onGlyphChanged: notifyUnresolved()
    Component.onCompleted: notifyUnresolved()

    function notifyUnresolved() {
        if (name.length === 0) return
        if (IconFont.ready && glyph.length > 0) return
        IconFont.warnOnce(name)
    }
}
