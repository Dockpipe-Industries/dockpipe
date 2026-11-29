import QtQuick
import QtQuick.Controls

Button {
    id: action

    required property var theme

    property int horizontalAlignment: Text.AlignHCenter
    property bool selected: false

    implicitHeight: Math.max(action.theme.touchTarget, implicitContentHeight + topPadding + bottomPadding)
    implicitWidth: Math.max(action.theme.touchTarget, implicitContentWidth + leftPadding + rightPadding)
    horizontalPadding: 12
    verticalPadding: 8
    font.pointSize: action.theme.controlSize
    font.weight: Font.Medium

    contentItem: Text {
        text: action.text
        font: action.font
        color: {
            if (!action.enabled)
                return action.theme.disabledColor
            return action.highlighted ? action.theme.accentTextColor : action.theme.textColor
        }
        horizontalAlignment: action.horizontalAlignment
        verticalAlignment: Text.AlignVCenter
        wrapMode: Text.Wrap
        textFormat: Text.PlainText
    }

    background: Rectangle {
        radius: 12
        color: {
            if (action.highlighted && action.enabled)
                return action.down ? Qt.darker(action.theme.accentColor, 1.2) : action.theme.accentColor
            if (action.flat && !action.down && !action.selected)
                return "transparent"
            if (action.selected)
                return action.theme.selectionColor
            return action.down ? action.theme.backgroundColor : action.theme.surfaceColor
        }
        border.width: action.visualFocus ? 2 : 0
        border.color: {
            if (action.visualFocus)
                return action.theme.textColor
            return action.highlighted && action.enabled ? action.theme.accentColor : action.theme.borderColor
        }
    }
}
