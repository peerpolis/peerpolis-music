import QtQuick
import PeerPolis.Music

// Static loading placeholder shared by the M15 album/artist skeletons.
// No shimmer: there is no motion to disable, and no text that could be
// mistaken for real metadata. Decorative blocks are ignored by accessibility;
// the host exposes one named "loading" container.
Rectangle {
    id: skeleton

    property string variant: "block" // block | text | circle
    property color baseColor: Theme.bgElevated
    property color edgeColor: Theme.borderSubtle

    implicitWidth: variant === "text" ? 160 : 120
    implicitHeight: variant === "text" ? 12 : 48
    radius: variant === "circle" ? width / 2 : (variant === "text" ? Theme.radiusSm / 2 : Theme.radiusSm)
    color: baseColor
    border.color: edgeColor
    border.width: 1
    opacity: 0.65

    Accessible.ignored: true
}
