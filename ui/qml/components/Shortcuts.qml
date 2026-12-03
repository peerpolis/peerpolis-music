pragma Singleton

import QtQuick

// Single authoritative shortcut map (UI Milestone 13, D6).
//
// Main.qml binds every Shortcut sequence from here, KeyboardShortcutsDialog
// renders rows from here, and HoverToolTip.shortcut takes label(id). No other
// file may contain an ad-hoc "(Ctrl+L)" style string.
QtObject {
    id: shortcuts

    // Keep the order stable: the dialog renders sections in first-seen order.
    readonly property var bindings: [
        { id: "playPause",        section: "Playback",   sequence: "Space",      alternates: [],
          label: qsTr("Play / Pause") },
        { id: "prevTrack",        section: "Playback",   sequence: "Ctrl+Left",  alternates: [],
          label: qsTr("Previous track") },
        { id: "nextTrack",        section: "Playback",   sequence: "Ctrl+Right", alternates: [],
          label: qsTr("Next track") },
        { id: "seekBack",         section: "Playback",   sequence: "Shift+Left", alternates: [],
          label: qsTr("Seek backward 10 seconds") },
        { id: "seekForward",      section: "Playback",   sequence: "Shift+Right", alternates: [],
          label: qsTr("Seek forward 10 seconds") },
        { id: "volumeUp",         section: "Playback",   sequence: "Ctrl+Up",    alternates: [],
          label: qsTr("Volume +5%") },
        { id: "volumeDown",       section: "Playback",   sequence: "Ctrl+Down",  alternates: [],
          label: qsTr("Volume -5%") },
        { id: "mute",             section: "Playback",   sequence: "M",          alternates: [],
          label: qsTr("Toggle mute") },
        { id: "focusSearch",      section: "Navigation", sequence: "Ctrl+K",     alternates: [],
          label: qsTr("Focus the search bar") },
        { id: "focusSearchSlash", section: "Navigation", sequence: "/",          alternates: [],
          label: qsTr("Focus the search bar (when not typing)") },
        { id: "historyBack",      section: "Navigation", sequence: "Alt+Left",   alternates: [],
          label: qsTr("Navigate history back") },
        { id: "historyForward",   section: "Navigation", sequence: "Alt+Right",  alternates: [],
          label: qsTr("Navigate history forward") },
        { id: "toggleLyrics",     section: "Drawers",    sequence: "Ctrl+L",     alternates: [],
          label: qsTr("Toggle the Synced Lyrics drawer") },
        { id: "toggleQueue",      section: "Drawers",    sequence: "Ctrl+Q",     alternates: ["Ctrl+Shift+Q"],
          label: qsTr("Toggle the Play Queue drawer") },
        { id: "showShortcuts",    section: "Help",       sequence: "?",          alternates: ["Shift+/"],
          label: qsTr("Open this Keyboard Shortcuts reference") },
        { id: "escape",           section: "Help",       sequence: "Escape",     alternates: [],
          label: qsTr("Close the active dialog, sheet, drawer, or search focus") }
    ]

    function entry(id) {
        var key = String(id || "")
        for (var i = 0; i < bindings.length; ++i) {
            if (bindings[i].id === key) return bindings[i]
        }
        return null
    }

    function sequence(id) {
        var e = entry(id)
        return e ? String(e.sequence) : ""
    }

    function sequences(id) {
        var e = entry(id)
        if (!e) return []
        var out = [String(e.sequence)]
        for (var i = 0; i < e.alternates.length; ++i) out.push(String(e.alternates[i]))
        return out
    }

    // Human-readable key cap text, e.g. "Ctrl+Left" -> "Ctrl + Left".
    function label(id) {
        return pretty(sequence(id))
    }

    function pretty(seq) {
        var raw = String(seq || "")
        if (raw.length === 0) return ""
        return raw.split("+").join(" + ")
    }

    // Rows for KeyboardShortcutsDialog: [{title, rows: [{keys, label}]}].
    function sections() {
        var order = []
        var bySection = ({})
        for (var i = 0; i < bindings.length; ++i) {
            var b = bindings[i]
            var title = String(b.section)
            if (!bySection[title]) {
                bySection[title] = []
                order.push(title)
            }
            var keys = label(b.id)
            for (var a = 0; a < b.alternates.length; ++a) {
                keys += " / " + pretty(b.alternates[a])
            }
            bySection[title].push({ keys: keys, label: String(b.label) })
        }
        var out = []
        for (var s = 0; s < order.length; ++s) {
            out.push({ title: order[s], rows: bySection[order[s]] })
        }
        return out
    }
}
