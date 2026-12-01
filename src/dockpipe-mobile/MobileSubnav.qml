import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Pane {
    id: subnav

    required property var theme
    required property var items
    required property string currentKey
    signal selected(string key)

    padding: 0
    topPadding: 2
    bottomPadding: 5

    background: Rectangle {
        color: subnav.theme.surfaceColor

        Rectangle {
            width: parent.width
            height: 1
            color: subnav.theme.borderColor
        }
    }

    contentItem: RowLayout {
        spacing: 0

        Repeater {
            model: subnav.items

            ToolButton {
                id: tab
                required property var modelData

                objectName: "subnav-" + modelData.key
                readonly property bool current: subnav.currentKey === modelData.key
                Layout.fillWidth: true
                Layout.minimumWidth: subnav.theme.touchTarget
                Layout.minimumHeight: 54
                text: modelData.title
                Accessible.role: Accessible.PageTab
                Accessible.selected: current
                Accessible.name: text
                onClicked: {
                    if (!current)
                        subnav.selected(modelData.key)
                }

                contentItem: ColumnLayout {
                    spacing: 4

                    Item {
                        Layout.alignment: Qt.AlignHCenter
                        Layout.preferredWidth: 36
                        Layout.preferredHeight: 24

                        Rectangle {
                            anchors.fill: parent
                            radius: height / 2
                            color: tab.current ? subnav.theme.selectionColor : "transparent"
                        }

                        MobileNavigationGlyph {
                            anchors.centerIn: parent
                            width: 18
                            height: 18
                            glyph: tab.modelData.glyph
                            ink: tab.current ? subnav.theme.accentColor : subnav.theme.mutedColor
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: tab.text
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        horizontalAlignment: Text.AlignHCenter
                        font.family: subnav.theme.interfaceFontFamily
                        font.pixelSize: 12
                        font.weight: tab.current ? Font.Medium : Font.Normal
                        color: tab.current ? subnav.theme.textColor : subnav.theme.mutedColor
                    }
                }

                background: Rectangle {
                    color: tab.down ? subnav.theme.backgroundColor : "transparent"
                    border.color: tab.visualFocus ? subnav.theme.accentColor : "transparent"
                    radius: 8
                }
            }
        }
    }
}
