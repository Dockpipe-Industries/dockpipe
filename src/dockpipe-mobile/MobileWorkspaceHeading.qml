import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ItemDelegate {
    id: heading

    required property var theme
    property string subtitle
    property string subtitleIcon
    property int titleSize: 24
    property int titleWeight: Font.DemiBold

    implicitHeight: Math.max(theme.touchTarget, contentItem.implicitHeight + 16)
    leftPadding: 0
    rightPadding: 4
    Accessible.name: subtitle.length
        ? qsTr("Switch workspace. %1, %2").arg(text).arg(subtitle)
        : qsTr("Switch workspace. %1").arg(text)

    contentItem: RowLayout {
        spacing: 12

        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: 5

            Label {
                Layout.fillWidth: true
                text: heading.text
                textFormat: Text.PlainText
                elide: Text.ElideMiddle
                font.family: heading.theme.interfaceFontFamily
                font.pixelSize: heading.titleSize
                font.weight: heading.titleWeight
                font.letterSpacing: heading.titleSize >= 22 ? -0.35 : 0
                color: heading.theme.textColor
                Accessible.role: Accessible.Heading
            }

            RowLayout {
                Layout.fillWidth: true
                visible: heading.subtitle.length > 0
                spacing: 6

                MobileNavigationGlyph {
                    visible: heading.subtitleIcon.length > 0
                    glyph: heading.subtitleIcon
                    Layout.preferredWidth: 15
                    Layout.preferredHeight: 15
                    ink: heading.theme.mutedColor
                }

                Label {
                    Layout.fillWidth: true
                    text: heading.subtitle
                    textFormat: Text.PlainText
                    elide: Text.ElideMiddle
                    font.family: heading.theme.interfaceFontFamily
                    font.pixelSize: 13
                    color: heading.theme.mutedColor
                }
            }
        }

        MobileNavigationGlyph {
            glyph: "chevron"
            ink: heading.theme.mutedColor
            rotation: 90
        }
    }

    background: Rectangle {
        radius: 8
        color: heading.down ? heading.theme.selectionColor : "transparent"
        border.color: heading.visualFocus ? heading.theme.accentColor : "transparent"
    }
}
