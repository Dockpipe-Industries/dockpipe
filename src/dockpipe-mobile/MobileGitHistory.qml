import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ListView {
    id: history

    required property var theme
    required property string workspace
    required property string branch
    required property var commits
    required property string message
    required property bool busy
    required property bool hasMore
    signal commitRequested(var commit)
    signal moreRequested()
    signal workspaceRequested()

    model: commits
    clip: true
    reuseItems: true
    ScrollBar.vertical: ScrollBar {}

    header: ColumnLayout {
        width: history.width
        spacing: 8

        MobileWorkspaceHeading {
            Layout.fillWidth: true
            theme: history.theme
            text: history.workspace
            subtitle: history.branch
            subtitleIcon: "git"
            titleSize: 16
            titleWeight: Font.Medium
            onClicked: history.workspaceRequested()
        }

        HistoryLabel {
            Layout.fillWidth: true
            Layout.minimumHeight: history.theme.touchTarget
            text: qsTr("History")
            font.pixelSize: 23
            font.weight: Font.DemiBold
            font.letterSpacing: -0.35
            verticalAlignment: Text.AlignVCenter
            Accessible.role: Accessible.Heading
        }

        HistoryLabel {
            Layout.fillWidth: true
            visible: text.length > 0
            text: history.message || (!history.commits.length
                ? (history.busy ? qsTr("Loading history…") : qsTr("No commits on this branch.")) : "")
            color: history.theme.mutedColor
            wrapMode: Text.Wrap
        }
    }

    delegate: ItemDelegate {
        id: commitRow
        required property var modelData

        width: history.width
        implicitHeight: Math.max(history.theme.touchTarget, contentItem.implicitHeight + 22)
        text: modelData.subject || qsTr("Untitled commit")
        Accessible.description: modelData.author || ""
        onClicked: history.commitRequested(modelData)

        contentItem: RowLayout {
            spacing: 12

            MobileNavigationGlyph {
                glyph: "history"
                Layout.preferredWidth: 17
                Layout.preferredHeight: 17
                ink: history.theme.accentColor
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: 4

                HistoryLabel {
                    Layout.fillWidth: true
                    text: commitRow.text
                    font.pixelSize: 16
                    elide: Text.ElideRight
                }

                HistoryLabel {
                    Layout.fillWidth: true
                    text: {
                        const date = new Date(commitRow.modelData.date || "")
                        const formatted = Number.isFinite(date.getTime()) ? Qt.formatDate(date, "MMM d, yyyy") : ""
                        return [commitRow.modelData.author, formatted].filter(Boolean).join(" · ")
                    }
                    font.pixelSize: 12
                    color: history.theme.mutedColor
                    elide: Text.ElideRight
                }
            }

            HistoryLabel {
                text: (commitRow.modelData.id || "").slice(0, 8)
                font.pixelSize: 12
                color: history.theme.mutedColor
            }

            MobileNavigationGlyph {
                glyph: "chevron"
                Layout.preferredWidth: 13
                Layout.preferredHeight: 13
                ink: history.theme.mutedColor
            }
        }

        background: Rectangle {
            color: commitRow.down ? history.theme.selectionColor : "transparent"
            border.color: commitRow.visualFocus ? history.theme.accentColor : "transparent"

            Rectangle {
                anchors.bottom: parent.bottom
                width: parent.width
                height: 1
                color: history.theme.borderColor
            }
        }
    }

    footer: DockpipeActionButton {
        width: history.width
        height: visible ? implicitHeight : 0
        visible: history.hasMore
        enabled: !history.busy
        theme: history.theme
        flat: true
        font.family: history.theme.interfaceFontFamily
        text: history.busy ? qsTr("Loading commits…") : qsTr("Load more commits")
        onClicked: history.moreRequested()
    }

    component HistoryLabel: Label {
        font.family: history.theme.interfaceFontFamily
        color: history.theme.textColor
        textFormat: Text.PlainText
    }
}
