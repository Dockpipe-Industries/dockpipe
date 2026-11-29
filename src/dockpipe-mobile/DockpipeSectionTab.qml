import QtQuick
import QtQuick.Controls

TabButton {
    id: tab

    required property var theme
    property bool selected: checked

    implicitHeight: tab.theme.touchTarget
    Accessible.selected: selected

    contentItem: Label {
        text: tab.text
        textFormat: Text.PlainText
        horizontalAlignment: Text.AlignHCenter
        verticalAlignment: Text.AlignVCenter
        elide: Text.ElideRight
        font.weight: tab.selected ? Font.Medium : Font.Normal
        color: tab.selected ? tab.theme.textColor : tab.theme.mutedColor
    }

    background: Rectangle {
        color: tab.down ? tab.theme.selectionColor : "transparent"
        border.width: tab.visualFocus ? 1 : 0
        border.color: tab.theme.accentColor
        radius: 6

        Rectangle {
            anchors.bottom: parent.bottom
            width: parent.width
            height: tab.selected ? 2 : 1
            color: tab.selected ? tab.theme.accentColor : tab.theme.borderColor
        }
    }
}
