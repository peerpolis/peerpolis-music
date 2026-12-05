import QtQuick
import QtQuick.Controls
import QtQuick.Window
import PeerPolis.Music

// Compact, always-visible help caption for one settings control (M13, D7).
//
// Not a tooltip: touch users must be able to read the description without
// hovering. The description is one elided line on wide layouts and up to two
// wrapped lines on narrow ones; a consequence note is a second, warning-tinted
// line shown only when the catalog defines one.
Column {
    id: help

    property string helpKey: ""
    property bool showNote: true

    readonly property var entry: SettingsHelp.entry(helpKey)
    readonly property bool narrowLayout: help.Window.window ? help.Window.window.width < 600 : false
    readonly property bool missing: helpKey.length > 0 && entry === null
    readonly property string description: entry
        ? String(entry.text || "")
        : (help.missing ? String(SettingsHelp.missing.text) : "")
    readonly property string note: entry ? String(entry.note || "") : ""
    readonly property bool hasNote: showNote && note.length > 0

    readonly property bool available: !help.missing && description.length > 0

    objectName: help.missing ? "settingsHelpMissing" : "settingsHelpText"
    spacing: 2
    visible: helpKey.length > 0

    Label {
        objectName: "settingsHelpDescription"
        width: parent.width
        text: help.description
        color: help.missing ? Theme.statusWarning : Theme.textMuted
        font.pixelSize: Theme.fontXs
        wrapMode: Text.Wrap
        maximumLineCount: help.narrowLayout ? 4 : 1
        elide: Text.ElideRight
    }

    Label {
        objectName: "settingsHelpNote"
        width: parent.width
        visible: help.hasNote
        text: help.note
        color: Theme.statusWarning
        font.pixelSize: Theme.fontXs
        wrapMode: Text.Wrap
        maximumLineCount: help.narrowLayout ? 6 : 3
        elide: Text.ElideRight
    }
}
