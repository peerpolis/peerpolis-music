import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Dedicated settings navigation rail. It replaces the in-app Sidebar submenu so
// Settings can show a KDE-style, independently scrollable category tree.
Rectangle {
    id: subSidebar

    property var sections: []
    property string activeSection: ""

    signal sectionSelected(string sectionId)

    readonly property var menuModel: {
        var out = []
        var lastCategory = ""
        for (var i = 0; i < sections.length; ++i) {
            var item = sections[i]
            var category = String(item.category || "")
            if (category.length > 0 && category !== lastCategory) {
                out.push({ header: true, id: "", label: category })
                lastCategory = category
            }
            out.push({ header: false, id: item.id, label: item.label })
        }
        return out
    }

    implicitWidth: 220
    radius: Theme.radiusMd
    color: Theme.bgSurface
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: Theme.spaceSm
        spacing: Theme.spaceXs

        Label {
            Layout.fillWidth: true
            text: qsTr("Settings")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontMd
            font.bold: true
            leftPadding: Theme.spaceSm
        }

        ScrollView {
            id: menuScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentWidth: availableWidth
            ScrollBar.vertical.policy: ScrollBar.AsNeeded

            ColumnLayout {
                width: menuScroll.availableWidth
                spacing: 0

                Repeater {
                    objectName: "settingsSubSidebarSections"
                    model: subSidebar.menuModel

                    delegate: ItemDelegate {
                        id: subItem
                        required property var modelData
                        readonly property bool isCurrent: !modelData.header
                            && subSidebar.activeSection === modelData.id
                        objectName: "settingsSubSidebarButton"
                        Layout.fillWidth: true
                        implicitHeight: modelData.header ? 26 : 32
                        enabled: !modelData.header
                        leftPadding: modelData.header
                            ? Theme.spaceSm
                            : Theme.spaceSm + Theme.spaceSm
                        text: modelData.header ? String(modelData.label).toUpperCase() : modelData.label
                        font.pixelSize: modelData.header ? Theme.fontXs : Theme.fontSm
                        font.bold: modelData.header
                        Accessible.name: modelData.header
                            ? modelData.label
                            : qsTr("Open %1 settings").arg(modelData.label)
                        Accessible.selected: subItem.isCurrent
                        onClicked: if (!modelData.header) subSidebar.sectionSelected(modelData.id)
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: modelData.header
                                ? "transparent"
                                : (subItem.isCurrent
                                    ? Theme.bgHover
                                    : (subItem.hovered ? Theme.bgElevated : "transparent"))
                        }
                    }
                }
            }
        }
    }
}
