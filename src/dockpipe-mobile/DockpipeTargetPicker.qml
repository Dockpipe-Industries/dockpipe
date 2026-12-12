pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ComboBox {
    id: picker

    required property var theme
    property string contextLabel

    leftPadding: mirrored ? 36 : 12
    rightPadding: mirrored ? 12 : 36
    topPadding: 7
    bottomPadding: 7
    Accessible.name: qsTr("%1: %2").arg(contextLabel).arg(displayText)

    contentItem: ColumnLayout {
        spacing: 1

        Label {
            text: picker.contextLabel
            font.pointSize: picker.theme.supportingSize
            color: picker.theme.mutedColor
        }

        Label {
            Layout.fillWidth: true
            text: picker.displayText
            textFormat: Text.PlainText
            elide: Text.ElideRight
            font.weight: Font.Medium
            color: picker.enabled ? picker.theme.textColor : picker.theme.mutedColor
        }
    }

    indicator: Canvas {
        x: picker.mirrored ? 12 : picker.width - width - 12
        y: (picker.height - height) / 2
        width: 12
        height: 8

        onPaint: {
            const canvas = getContext("2d")
            canvas.clearRect(0, 0, width, height)
            canvas.strokeStyle = picker.theme.mutedColor
            canvas.lineWidth = 1.5
            canvas.beginPath()
            canvas.moveTo(1, 2)
            canvas.lineTo(width / 2, height - 2)
            canvas.lineTo(width - 1, 2)
            canvas.stroke()
        }
    }

    background: Rectangle {
        color: picker.theme.surfaceColor
        radius: 12
        border.width: picker.visualFocus ? 2 : 0
        border.color: picker.activeFocus ? picker.theme.accentColor : picker.theme.borderColor
    }

    popup: Popup {
        y: picker.height + 2
        width: picker.width
        implicitHeight: Math.min(288, picker.count * picker.theme.touchTarget + 6)
        padding: 3

        background: Rectangle {
            color: picker.theme.surfaceColor
            border.color: picker.theme.borderColor
            radius: 8
        }

        contentItem: ListView {
            clip: true
            model: picker.delegateModel
            currentIndex: picker.highlightedIndex
            ScrollIndicator.vertical: ScrollIndicator {}
        }
    }

    delegate: ItemDelegate {
        id: choice

        required property int index

        width: picker.popup.availableWidth
        implicitHeight: Math.max(picker.theme.touchTarget, implicitContentHeight + 16)
        text: picker.textAt(index)
        highlighted: picker.highlightedIndex === index
        Accessible.selected: picker.currentIndex === index

        background: Rectangle {
            color: choice.highlighted || choice.Accessible.selected ? picker.theme.selectionColor : picker.theme.surfaceColor
            border.width: choice.visualFocus ? 1 : 0
            border.color: picker.theme.accentColor
        }

        contentItem: Text {
            text: choice.text
            textFormat: Text.PlainText
            verticalAlignment: Text.AlignVCenter
            wrapMode: Text.Wrap
            maximumLineCount: 3
            elide: Text.ElideRight
            color: picker.theme.textColor
        }
    }
}
