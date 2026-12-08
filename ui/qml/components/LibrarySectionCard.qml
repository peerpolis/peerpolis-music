import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: card

    property string sectionKey: ""
    property string title: ""
    property int itemCount: 0
    property int previewLimit: 8
    property string emptyText: ""
    property bool filteredEmpty: false
    property string filteredEmptyText: qsTr("No items match the active offline filter.")
    property bool collapsed: false
    property bool collapsible: true
    property bool showViewAll: false

    default property alias contentData: bodyColumn.data

    signal toggleCollapsed()
    signal viewAllClicked()

    objectName: "libraryAllSection_" + card.sectionKey
    Accessible.role: Accessible.Grouping
    Accessible.name: card.title

    Layout.fillWidth: true
    implicitHeight: mainColumn.implicitHeight + Theme.spaceMd * 2
    radius: Theme.radiusMd
    color: Theme.tintColor(Theme.bgElevated, 0.55)
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        id: mainColumn
        anchors.fill: parent
        anchors.margins: Theme.spaceMd
        spacing: Theme.spaceMd

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                objectName: "librarySectionTitle_" + card.sectionKey
                text: card.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Rectangle {
                objectName: "librarySectionCount_" + card.sectionKey
                implicitHeight: 22
                implicitWidth: Math.max(24, countLbl.implicitWidth + 14)
                radius: Theme.radiusPill
                color: Theme.bgSurface
                border.color: Theme.borderSubtle

                Label {
                    id: countLbl
                    anchors.centerIn: parent
                    text: String(card.itemCount)
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            Item { Layout.fillWidth: true }

            Button {
                id: viewAllBtn
                objectName: "librarySectionViewAll_" + card.sectionKey
                visible: card.showViewAll
                text: (card.previewLimit > 0 && card.itemCount > card.previewLimit)
                    ? qsTr("Show all (%1)").arg(card.itemCount)
                    : qsTr("Show all")
                Accessible.name: qsTr("Show all %1").arg(card.title)
                HoverToolTip {
                    text: qsTr("Open the full %1 tab").arg(card.title)
                    tooltipEnabled: viewAllBtn.visible
                }
                onClicked: card.viewAllClicked()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: viewAllBtn.hovered ? Theme.bgHover : Theme.bgSurface
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: viewAllBtn.text
                    color: Theme.accent
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    leftPadding: Theme.spaceSm + 4
                    rightPadding: Theme.spaceSm + 4
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }

            ToolButton {
                id: collapseBtn
                objectName: "librarySectionCollapse_" + card.sectionKey
                visible: card.collapsible
                implicitWidth: 28
                implicitHeight: 28
                text: card.collapsed ? "▸" : "▾"
                Accessible.name: card.collapsed
                    ? qsTr("Expand %1").arg(card.title)
                    : qsTr("Collapse %1").arg(card.title)
                Accessible.checkable: true
                Accessible.checked: !card.collapsed
                HoverToolTip {
                    text: card.collapsed
                        ? qsTr("Show %1 items").arg(card.title)
                        : qsTr("Hide %1 items").arg(card.title)
                    tooltipEnabled: collapseBtn.visible
                }
                onClicked: card.toggleCollapsed()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: collapseBtn.hovered ? Theme.bgHover : Theme.bgSurface
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: collapseBtn.text
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }

        ColumnLayout {
            id: bodyWrap
            visible: !card.collapsed
            Layout.fillWidth: true
            spacing: Theme.spaceMd

            ColumnLayout {
                id: bodyColumn
                Layout.fillWidth: true
                spacing: Theme.spaceMd
            }

            Label {
                objectName: "librarySectionEmpty_" + card.sectionKey
                visible: card.itemCount === 0 && card.emptyText.length > 0
                Layout.fillWidth: true
                text: card.emptyText
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            Label {
                objectName: "librarySectionFilteredEmpty_" + card.sectionKey
                visible: card.itemCount > 0 && card.filteredEmpty && card.filteredEmptyText.length > 0
                Layout.fillWidth: true
                text: card.filteredEmptyText
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }
        }
    }
}
