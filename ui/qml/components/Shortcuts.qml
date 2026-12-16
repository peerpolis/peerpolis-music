pragma Singleton

import QtQuick

// Single authoritative shortcut registry (UI Milestone 13, extended in UI Milestone 16).
//
// Main.qml binds every global Shortcut from here, KeyboardList binds list-local
// Shortcuts from here, KeyboardShortcutsDialog renders sections/notes from here,
// SettingsView derives its summary from here, and HoverToolTip.shortcut takes
// label(id). No other QML file may contain an ad-hoc sequence literal.
QtObject {
    id: shortcuts

    // Keep the order stable: the dialog renders sections in first-seen order:
    // Playback (11), Navigation (16), Drawers (4), Library & Downloads (3), Help (3).
    readonly property var bindings: [
        // --- Playback (9) ---
        { id: "playPause",        section: "Playback", sequence: "Space",       alternates: [],
          label: qsTr("Play / Pause"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: false,
          requires: "none", note: "" },
        { id: "prevTrack",        section: "Playback", sequence: "Ctrl+Left",   alternates: [],
          label: qsTr("Previous track"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "nextTrack",        section: "Playback", sequence: "Ctrl+Right",  alternates: [],
          label: qsTr("Next track"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "seekBack",         section: "Playback", sequence: "Shift+Left",  alternates: [],
          label: qsTr("Seek backward 10 seconds"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "seekForward",      section: "Playback", sequence: "Shift+Right", alternates: [],
          label: qsTr("Seek forward 10 seconds"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "volumeUp",         section: "Playback", sequence: "Ctrl+Up",     alternates: [],
          label: qsTr("Volume +5%"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "volumeDown",       section: "Playback", sequence: "Ctrl+Down",   alternates: [],
          label: qsTr("Volume -5%"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "queueMoveUp",      section: "Playback", sequence: "Alt+Up",      alternates: [],
          label: qsTr("Move the focused queue track up"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "queue", note: "" },
        { id: "queueMoveDown",    section: "Playback", sequence: "Alt+Down",    alternates: [],
          label: qsTr("Move the focused queue track down"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "queue", note: "" },
        { id: "mute",             section: "Playback", sequence: "M",           alternates: [],
          label: qsTr("Toggle mute"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: false,
          requires: "none", note: "" },
        { id: "openEqualizer",    section: "Playback", sequence: "Ctrl+E",      alternates: [],
          label: qsTr("Open 10-Band Equalizer"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },

        // --- Navigation (16: 8 global + 8 list-local) ---
        { id: "focusSearch",      section: "Navigation", sequence: "Ctrl+K",       alternates: [],
          label: qsTr("Focus the search bar"),
          scope: "global", allowWhileTyping: true, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "focusSearchSlash", section: "Navigation", sequence: "/",            alternates: [],
          label: qsTr("Focus the search bar (when not typing)"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: false,
          requires: "none", note: "" },
        { id: "historyBack",      section: "Navigation", sequence: "Alt+Left",     alternates: [],
          label: qsTr("Navigate history back"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "historyForward",   section: "Navigation", sequence: "Alt+Right",    alternates: [],
          label: qsTr("Navigate history forward"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "openSettings",     section: "Navigation", sequence: "Ctrl+,",       alternates: [],
          label: qsTr("Open Settings"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "openPartyView",    section: "Navigation", sequence: "Ctrl+Shift+P", alternates: [],
          label: qsTr("Open Listening Party"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "cycleFocusNext",   section: "Navigation", sequence: "F6",           alternates: [],
          label: qsTr("Move focus to next region"),
          scope: "global", allowWhileTyping: true, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "cycleFocusPrev",   section: "Navigation", sequence: "Shift+F6",     alternates: [],
          label: qsTr("Move focus to previous region"),
          scope: "global", allowWhileTyping: true, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listUp",           section: "Navigation", sequence: "Up",           alternates: [],
          label: qsTr("Move selection up"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listDown",         section: "Navigation", sequence: "Down",         alternates: [],
          label: qsTr("Move selection down"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listFirst",        section: "Navigation", sequence: "Home",         alternates: [],
          label: qsTr("Jump to first item"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listLast",         section: "Navigation", sequence: "End",          alternates: [],
          label: qsTr("Jump to last item"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listPageUp",       section: "Navigation", sequence: "PgUp",         alternates: [],
          label: qsTr("Scroll list one page up"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listPageDown",     section: "Navigation", sequence: "PgDown",       alternates: [],
          label: qsTr("Scroll list one page down"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "listActivate",     section: "Navigation", sequence: "Return",       alternates: ["Enter"],
          label: qsTr("Activate focused item"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: qsTr("When a list or card has focus") },
        { id: "listMenu",         section: "Navigation", sequence: "Shift+Return", alternates: ["Shift+Enter"],
          label: qsTr("Open actions menu for focused item"),
          scope: "list", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: qsTr("When a list or card has focus") },

        // --- Drawers (4) ---
        { id: "toggleLyrics",     section: "Drawers", sequence: "Ctrl+L",       alternates: [],
          label: qsTr("Toggle the Synced Lyrics drawer"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        // UI Milestone 81: fullscreen karaoke lyrics. Ctrl+L keeps owning the
        // compact drawer; F11 opens the separate fullscreen window.
        { id: "toggleFullscreenLyrics", section: "Drawers", sequence: "F11", alternates: [],
          macSequence: "Ctrl+Meta+F", macAlternates: [],
          label: qsTr("Toggle fullscreen karaoke lyrics"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: qsTr("Opens on the screen with the main window") },
        // UI Milestone 68.1: Ctrl+Shift+Q now quits the application; the queue
        // drawer keeps Ctrl+Q (and Cmd+Option+Q on macOS, since Cmd+Q is the OS
        // quit and Cmd+Shift+Q is the new in-app quit shortcut there).
        { id: "toggleQueue",      section: "Drawers", sequence: "Ctrl+Q",       alternates: [],
          macSequence: "Ctrl+Alt+Q", macAlternates: [],
          label: qsTr("Toggle the Play Queue drawer"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },
        { id: "toggleSources",    section: "Drawers", sequence: "Ctrl+Shift+S", alternates: [],
          label: qsTr("Toggle the Sources drawer"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },

        // --- Library & Downloads (2) ---
        { id: "downloadAlbum",    section: "Library & Downloads", sequence: "Ctrl+Shift+D", alternates: [],
          label: qsTr("Download displayed album for offline"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "albumRoute", note: qsTr("Needs an open album") },
        { id: "downloadTrack",    section: "Library & Downloads", sequence: "Ctrl+D",       alternates: [],
          label: qsTr("Download focused track for offline"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "focusedTrack", note: qsTr("Needs a focused track") },
        { id: "openTransfers",    section: "Library & Downloads", sequence: "Ctrl+J",       alternates: [],
          label: qsTr("Open Transfers"),
          scope: "global", allowWhileTyping: false, allowInDialog: false, allowOnControl: true,
          requires: "none", note: "" },

        // --- Help (3) ---
        { id: "showShortcuts",    section: "Help", sequence: "?",      alternates: ["Shift+/"],
          label: qsTr("Open this Keyboard Shortcuts reference"),
          scope: "global", allowWhileTyping: false, allowInDialog: true, allowOnControl: true,
          requires: "none", note: "" },
        { id: "escape",           section: "Help", sequence: "Escape", alternates: [],
          label: qsTr("Close fullscreen lyrics, the active popup, list focus, text focus, or drawer"),
          scope: "global", allowWhileTyping: true, allowInDialog: true, allowOnControl: true,
          requires: "none", note: "" },
        { id: "quitApp",          section: "Help", sequence: "Ctrl+Shift+Q", alternates: [],
          label: qsTr("Quit PeerPolis Music"),
          scope: "global", allowWhileTyping: true, allowInDialog: true, allowOnControl: true,
          requires: "none", note: qsTr("Asks before stopping playback or active downloads; never hides to the tray") }
    ]

    function entry(id) {
        var key = String(id || "")
        for (var i = 0; i < bindings.length; ++i) {
            if (bindings[i].id === key) return bindings[i]
        }
        return null
    }

    function platformSequence(id, osName) {
        var e = entry(id)
        if (!e) return ""
        if (String(osName || "") === "osx" && e.macSequence && String(e.macSequence).length > 0) {
            return String(e.macSequence)
        }
        return String(e.sequence || "")
    }

    function platformAlternates(id, osName) {
        var e = entry(id)
        if (!e) return []
        if (String(osName || "") === "osx" && e.macSequence && String(e.macSequence).length > 0) {
            if (e.macAlternates !== undefined) return e.macAlternates
        }
        return e.alternates || []
    }

    function sequence(id) {
        return platformSequence(id, Qt.platform.os)
    }

    function sequences(id) {
        var e = entry(id)
        if (!e) return []
        var osName = Qt.platform.os
        var primary = platformSequence(id, osName)
        var out = primary.length > 0 ? [primary] : []
        var alts = platformAlternates(id, osName)
        for (var i = 0; i < alts.length; ++i) {
            var alt = String(alts[i])
            if (alt.length > 0 && out.indexOf(alt) < 0) out.push(alt)
        }
        return out
    }

    // Legacy human-readable key cap text, e.g. "Ctrl+Left" -> "Ctrl + Left".
    function pretty(seq) {
        var raw = String(seq || "")
        if (raw.length === 0) return ""
        return raw.split("+").join(" + ")
    }

    // Platform-aware human-readable key cap text.
    // On macOS: Meta->⌃, Alt->⌥, Shift->⇧, Ctrl->⌘ in canonical order ⌃⌥⇧⌘.
    function prettyPlatform(seq, osName) {
        var raw = String(seq || "")
        if (raw.length === 0) return ""
        if (String(osName || "") !== "osx") {
            return pretty(raw)
        }
        var parts = raw.split("+")
        var hasMeta = false
        var hasAlt = false
        var hasShift = false
        var hasCtrl = false
        var keys = []
        for (var i = 0; i < parts.length; ++i) {
            var p = parts[i]
            if (p === "Meta") hasMeta = true
            else if (p === "Alt") hasAlt = true
            else if (p === "Shift") hasShift = true
            else if (p === "Ctrl") hasCtrl = true
            else keys.push(p)
        }
        var prefix = ""
        if (hasMeta) prefix += "⌃"
        if (hasAlt) prefix += "⌥"
        if (hasShift) prefix += "⇧"
        if (hasCtrl) prefix += "⌘"
        return prefix + keys.join("+")
    }

    function label(id) {
        return prettyPlatform(sequence(id), Qt.platform.os)
    }

    function isSingleKey(id) {
        var seq = sequence(id)
        return seq.length > 0 && seq.indexOf("+") < 0
    }

    // Central enablement policy evaluated by Main.qml for every global Shortcut.
    function isEnabled(id, ctx) {
        var e = entry(id)
        if (!e) return false
        var c = ctx || ({})
        if (c.composing) return false
        if (c.modal && !e.allowInDialog) return false
        if (c.typing && !e.allowWhileTyping) return false
        var req = e.requires || "none"
        if (req === "albumRoute" && !c.hasAlbum) return false
        if (req === "focusedTrack" && !c.hasFocusedTrack) return false
        if (e.allowOnControl === false && c.controlFocused) return false
        return true
    }

    // Concise summary string derived from the registry for Settings / inline hints.
    function summary(ids, separator) {
        var list = ids || []
        var sep = separator !== undefined ? String(separator) : " • "
        var out = []
        for (var i = 0; i < list.length; ++i) {
            var e = entry(list[i])
            if (!e) continue
            out.push(label(e.id) + " " + String(e.label))
        }
        return out.join(sep)
    }

    // Rows for KeyboardShortcutsDialog: [{title, rows: [{id, keys, label, note}]}].
    function sections() {
        var order = []
        var bySection = ({})
        var osName = Qt.platform.os
        for (var i = 0; i < bindings.length; ++i) {
            var b = bindings[i]
            var title = String(b.section)
            if (!bySection[title]) {
                bySection[title] = []
                order.push(title)
            }
            var keys = prettyPlatform(platformSequence(b.id, osName), osName)
            var alts = platformAlternates(b.id, osName)
            for (var a = 0; a < alts.length; ++a) {
                var altPretty = prettyPlatform(alts[a], osName)
                if (altPretty.length > 0 && altPretty !== keys) {
                    keys += " / " + altPretty
                }
            }
            var note = b.note && String(b.note).length > 0
                ? String(b.note)
                : (b.scope === "list" ? qsTr("When a list has focus") : "")
            bySection[title].push({
                id: String(b.id),
                keys: keys,
                label: String(b.label),
                note: note
            })
        }
        var out = []
        for (var s = 0; s < order.length; ++s) {
            out.push({ title: order[s], rows: bySection[order[s]] })
        }
        return out
    }
}
