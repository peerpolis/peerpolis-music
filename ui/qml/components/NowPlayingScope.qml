import QtQuick

// UI Milestone 18: the single reactive consumer of AudioController's now-playing contract.
//
// QML cannot observe member reads performed inside a C++ Q_INVOKABLE, so a view binding that
// only calls the C++ identity predicate has no NOTIFY dependency and is never re-evaluated when playback
// advances. This scope reads the two purpose-built NOTIFY properties that form the playback
// dependency token (currentTrackRevision, bumped on every currentTrackChanged, and
// nowPlayingActive, the stop gate) before delegating the identity decision to the single C++
// predicate. Every row surface consumes this object instead of calling the invokable directly.
//
// Grep gate (plan section 4.4): only this file may reference the C++ predicate from QML.
QtObject {
    id: scope

    property string trackKey: ""
    property string recordingMbid: ""
    property string artistName: ""
    property string title: ""

    readonly property bool hasController: typeof audioController !== "undefined" && audioController !== null

    readonly property bool isCurrent: {
        if (!scope.hasController) {
            return false
        }
        // Explicit dependencies: both reads are NOTIFY-backed. `revision` is the dependency
        // token rather than an argument (isCurrentTrack keeps its 4-argument API); the token
        // read is what forces this binding to re-evaluate after a track transition.
        var revision = audioController.currentTrackRevision
        var active = audioController.nowPlayingActive
        if (!active) {
            return false
        }
        return revision >= 0
            && audioController.isCurrentTrack(scope.trackKey, scope.recordingMbid, scope.artistName, scope.title)
    }

    // Pause is never derived from "not playing": stop() leaves the backend stopped for a
    // handoff while the row is still selected. `paused` is the authoritative backend state.
    readonly property bool isPaused: scope.isCurrent && scope.hasController && audioController.paused
}
