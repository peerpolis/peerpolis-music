import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 80: one clickable hashtag chip.
//
// Presentation only. The key is already normalized by Go; QML never builds a tag
// from free text and never parses the page payload beyond reading plain fields.
Button {
    id: chip
    objectName: "hashtagChip_" + chip.tagKey

    property string tagKey: ""
    property string tagLabel: ""
    property int itemCount: 0
    property bool compact: false

    signal activated(string key)

    readonly property string displayLabel: tagLabel.length > 0 ? tagLabel : tagKey

    text: "#" + displayLabel
    implicitHeight: chip.compact ? 20 : 26
    padding: 0
    focusPolicy: Qt.TabFocus
    hoverEnabled: true
    Accessible.role: Accessible.Link
    Accessible.name: chip.itemCount > 0
        ? qsTr("Hashtag %1, %2 items").arg(chip.displayLabel).arg(chip.itemCount)
        : qsTr("Hashtag %1").arg(chip.displayLabel)
    Accessible.description: qsTr("Opens the tag page with everything tagged #%1.").arg(chip.displayLabel)
    HoverToolTip { text: qsTr("Show everything tagged #%1").arg(chip.displayLabel) }

    onClicked: chip.activated(chip.tagKey)

    background: Rectangle {
        radius: Theme.radiusPill
        color: (chip.hovered || chip.visualFocus) ? Theme.bgHover : Theme.bgSurface
        border.color: chip.visualFocus ? Theme.accent : Theme.borderSubtle
        border.width: chip.visualFocus ? 2 : 1
    }

    contentItem: Label {
        text: chip.text
        color: chip.hovered || chip.visualFocus ? Theme.textPrimary : Theme.textSecondary
        font.pixelSize: chip.compact ? 10 : Theme.fontXs
        leftPadding: chip.compact ? 6 : Theme.spaceSm
        rightPadding: chip.compact ? 6 : Theme.spaceSm
        verticalAlignment: Text.AlignVCenter
        elide: Text.ElideRight
        maximumLineCount: 1
    }
}
