pragma Singleton

import QtQuick

// UI Milestone 87: loader for the bundled Material Symbols Rounded font.
//
// The TTF sits next to this file under fonts/ and is registered through the
// module qrc (qt_add_qml_module RESOURCES), so both the app
// (engine.loadFromModule in ui/cpp/main.cpp) and the offscreen test harness
// resolve it identically. The font is never fetched at runtime.
//
// Failure mode: if the font cannot be loaded, `ready` stays false and every
// Icon renders its readable icon name instead (see components/Icon.qml);
// the m87 offscreen suite fails CI in that case.
QtObject {
    id: root

    readonly property FontLoader loader: FontLoader {
        source: Qt.resolvedUrl("fonts/MaterialSymbolsRounded.ttf")
    }

    readonly property bool ready: loader.status === FontLoader.Ready

    // Empty until the font is registered with the platform font database.
    readonly property string family: ready ? loader.name : ""

    // One-time console.warn per missing name, so a broken or unknown icon
    // is reported without flooding the log. Reaching this path also fails
    // the offscreen suites that assert on QML warnings.
    property var warnedNames: ({})

    function warnOnce(name) {
        if (!name || name.length === 0) return
        if (warnedNames[name]) return
        warnedNames[name] = true
        console.warn("Material Symbols glyph unavailable: " + name)
    }
}
