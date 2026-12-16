import QtQuick
import PeerPolis.Music

// UI Milestone 87: the single source of pictograms in the app.
// UI Milestone 87.3: `filled` selects the FILL=1 family for active-state
// icons whose outline and filled forms differ (favorite, star).
//
// Renders the Material Symbols Rounded glyph for `name` at `size` using the
// frozen codepoints in MaterialCodepoints (never ligature text). Callers set
// `color` like any Text; active-state convention is Theme.accent and, for
// the fillable names, `filled: true`.
//
// Failure mode (honest, no dead ends): font not ready or unknown name ->
// the readable name string renders and IconFont.warnOnce reports it once.
// A missing filled font falls back to the unfilled family. This component
// stays free of business logic; it is purely presentation.
Text {
    id: root

    // Material Symbols name, e.g. "play_arrow". Never translated.
    property string name: ""

    // Icon size from the Theme tokens (iconXs/iconSm/iconMd/iconLg).
    property int size: Theme.iconMd

    // UI Milestone 87.3: render the FILL=1 glyph for fillable active-state
    // names; non-fillable names and a missing filled font stay unfilled.
    property bool filled: false

    // Codepoint for `name` from the frozen map, "" when unmapped.
    readonly property string glyph: MaterialCodepoints.map[name] || ""

    readonly property bool usesFilled: filled
        && MaterialCodepoints.fillable[name] === true
        && IconFont.filledReady

    text: IconFont.ready && glyph.length > 0 ? glyph : name
    font.family: usesFilled ? IconFont.filledFamily : IconFont.family
    font.pixelSize: size
    font.bold: false

    // Pictograms are decorative: the owning control owns accessibility.
    Accessible.ignored: true

    horizontalAlignment: Text.AlignHCenter
    verticalAlignment: Text.AlignVCenter

    onGlyphChanged: notifyUnresolved()
    onFilledChanged: notifyUnresolved()
    Component.onCompleted: notifyUnresolved()

    function notifyUnresolved() {
        if (name.length === 0) return
        if (IconFont.ready && glyph.length > 0) {
            if (filled && MaterialCodepoints.fillable[name] === true && !IconFont.filledReady) {
                IconFont.warnOnce(name + " (filled variant)")
            }
            return
        }
        IconFont.warnOnce(name)
    }
}
