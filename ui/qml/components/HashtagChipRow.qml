import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 80: a bounded row of hashtag chips.
//
// `tags` is the payload returned by `library.hashtags.forEntities`
// ([{ key, label, total_count }]). The row never shows more than `maxVisible`
// chips; the remainder is summarized as a static "+N" label.
Flow {
    id: row

    property var tags: []
    property int maxVisible: 6
    property bool compact: false

    signal activated(string key)

    spacing: Theme.spaceXs
    visible: row.tags.length > 0

    Repeater {
        model: row.tags

        delegate: HashtagChip {
            required property int index
            required property var modelData

            visible: index < row.maxVisible
            compact: row.compact
            tagKey: modelData && modelData.key ? String(modelData.key) : ""
            tagLabel: modelData && modelData.label ? String(modelData.label) : tagKey
            itemCount: modelData && modelData.total_count !== undefined
                ? Number(modelData.total_count) : 0
            onActivated: function(key) { row.activated(key) }
        }
    }

    Label {
        visible: row.tags.length > row.maxVisible
        text: "+" + (row.tags.length - row.maxVisible)
        color: Theme.textMuted
        font.pixelSize: Theme.fontXs
        Accessible.role: Accessible.StaticText
        Accessible.name: qsTr("%1 more tags").arg(row.tags.length - row.maxVisible)
    }
}
