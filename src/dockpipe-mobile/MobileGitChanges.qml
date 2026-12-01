import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ListView {
    id: changes

    required property var theme
    required property string branch
    required property string workspace
    required property var files
    required property string notice
    required property bool ready
    signal changeRequested(var file, string comparison)
    signal workspaceRequested()

    property int activeGroup: -1
    onWorkspaceChanged: activeGroup = -1
    readonly property var overview: groupFiles(files)
    readonly property var groups: overview.groups

    clip: true
    reuseItems: true
    model: activeGroup < 0 ? overview.rows : overview.rows.filter(row => row.group === activeGroup && !row.heading)
    ScrollBar.vertical: ScrollBar {}

    function groupFiles(files) {
        const groups = [
            { title: qsTr("Conflicts"), ink: "#f0a4a7", rows: [] },
            { title: qsTr("Staged"), ink: changes.theme.accentColor, rows: [] },
            { title: qsTr("Working tree"), ink: "#ddb176", rows: [] },
            { title: qsTr("Untracked"), ink: "#9cb6ce", rows: [] }
        ]
        for (const file of files) {
            const status = file.status || ""
            const conflict = status.includes("U") || status === "AA" || status === "DD"
            if (conflict) {
                groups[0].rows.push({ file: file, comparison: "combined", state: "U" })
            } else if (status === "??" || status.length !== 2) {
                groups[3].rows.push({ file: file, comparison: "combined", state: status === "??" ? "A" : "?" })
            } else {
                if (status[0] !== " ")
                    groups[1].rows.push({ file: file, comparison: "staged", state: status[0] })
                if (status[1] !== " ")
                    groups[2].rows.push({ file: file, comparison: "unstaged", state: status[1] })
            }
        }

        const rows = []
        groups.forEach((group, index) => {
            if (group.rows.length) {
                rows.push({ heading: true, group: index })
                for (const row of group.rows)
                    rows.push({ file: row.file, comparison: row.comparison, state: row.state, heading: false, group: index })
            }
        })
        return { groups: groups, rows: rows }
    }

    function statusName(state) {
        switch (state) {
        case "A": return qsTr("Added")
        case "D": return qsTr("Deleted")
        case "R": return qsTr("Renamed")
        case "C": return qsTr("Copied")
        case "T": return qsTr("Type changed")
        case "U": return qsTr("Conflict")
        case "M": return qsTr("Modified")
        default: return qsTr("Changed")
        }
    }

    header: ColumnLayout {
        width: changes.width
        spacing: 8

        MobileWorkspaceHeading {
            objectName: "gitWorkspaceSummary"
            Layout.fillWidth: true
            theme: changes.theme
            text: changes.workspace
            subtitle: changes.branch
            subtitleIcon: "git"
            titleSize: 16
            titleWeight: Font.Medium
            onClicked: changes.workspaceRequested()
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: 10

            GitLabel {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                text: changes.activeGroup >= 0
                    ? changes.groups[changes.activeGroup].title
                    : qsTr("Changes")
                font.pixelSize: 23
                font.weight: Font.DemiBold
                font.letterSpacing: -0.35
                elide: Text.ElideRight
                Accessible.role: Accessible.Heading
            }

            DockpipeActionButton {
                id: filterButton
                objectName: "filterGitChanges"
                visible: changes.files.length > 0
                theme: changes.theme
                flat: true
                selected: changes.activeGroup >= 0
                text: changes.activeGroup >= 0
                    ? qsTr("%1 of %2").arg(changes.groups[changes.activeGroup].rows.length).arg(changes.files.length)
                    : changes.files.length === 1 ? qsTr("1 file") : qsTr("%n files", "", changes.files.length)
                Accessible.name: qsTr("Filter changes. %1").arg(text)
                font.family: changes.theme.interfaceFontFamily
                onClicked: filters.open()

                contentItem: RowLayout {
                    spacing: 7

                    GitLabel {
                        text: filterButton.text
                        font.pixelSize: 13
                        color: changes.theme.mutedColor
                    }

                    MobileNavigationGlyph {
                        glyph: "filter"
                        Layout.preferredWidth: 16
                        Layout.preferredHeight: 16
                        ink: filterButton.selected ? changes.theme.accentColor : changes.theme.mutedColor
                    }
                }

                Menu {
                    id: filters
                    x: filterButton.width - width
                    y: filterButton.height

                    MenuItem {
                        text: qsTr("All changes")
                        font.family: changes.theme.interfaceFontFamily
                        checkable: true
                        checked: changes.activeGroup === -1
                        onTriggered: changes.selectGroup(-1)
                    }

                    Repeater {
                        model: changes.groups

                        MenuItem {
                            required property var modelData
                            required property int index
                            visible: modelData.rows.length > 0 || checked
                            height: visible ? implicitHeight : 0
                            text: qsTr("%1 %2").arg(modelData.title).arg(modelData.rows.length)
                            font.family: changes.theme.interfaceFontFamily
                            checkable: true
                            checked: changes.activeGroup === index
                            onTriggered: changes.selectGroup(index)
                        }
                    }
                }
            }
        }

        GitLabel {
            Layout.fillWidth: true
            visible: text.length > 0
            text: !changes.ready ? "" : changes.activeGroup >= 0 && !changes.count
                ? qsTr("No files in this group")
                : changes.files.length === 0 ? qsTr("Working tree is clean") : changes.notice
            wrapMode: Text.Wrap
            color: changes.theme.mutedColor
        }
    }

    function selectGroup(index) {
        activeGroup = index
        positionViewAtBeginning()
    }

    delegate: ItemDelegate {
        id: entry
        required property var modelData
        readonly property var group: changes.groups[modelData.group]
        readonly property color ink: group.ink
        readonly property var file: modelData.file || null
        readonly property string parentPath: file && file.path.includes("/") ? file.path.slice(0, file.path.lastIndexOf("/")) : ""

        width: changes.width
        implicitHeight: modelData.heading ? 37 : Math.max(changes.theme.touchTarget, contentItem.implicitHeight + 20)
        enabled: changes.ready && !modelData.heading
        text: file ? file.title : group.title
        Accessible.role: modelData.heading ? Accessible.Heading : Accessible.Button
        Accessible.description: file ? changes.statusName(modelData.state) + ", " + group.title : ""
        leftPadding: 4
        rightPadding: 5
        onClicked: changes.changeRequested(file, modelData.comparison)

        contentItem: RowLayout {
            spacing: 9

            MobileNavigationGlyph {
                visible: !entry.modelData.heading
                glyph: "document"
                Layout.preferredWidth: 17
                Layout.preferredHeight: 17
                ink: changes.theme.mutedColor
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: 4

                GitLabel {
                    Layout.fillWidth: true
                    text: entry.text
                    font.pixelSize: entry.modelData.heading ? 13 : 15
                    font.weight: entry.modelData.heading ? Font.Medium : Font.Normal
                    elide: Text.ElideMiddle
                    color: entry.modelData.heading ? changes.theme.mutedColor : changes.theme.textColor
                }

                GitLabel {
                    Layout.fillWidth: true
                    visible: text.length > 0
                    text: entry.parentPath
                    elide: Text.ElideMiddle
                    font.pixelSize: 12
                    color: changes.theme.mutedColor
                }
            }

            GitLabel {
                visible: !entry.modelData.heading
                text: entry.modelData.state || ""
                font.pixelSize: 12
                font.weight: Font.Medium
                color: entry.ink
                Accessible.ignored: true
            }

            MobileNavigationGlyph {
                visible: !entry.modelData.heading
                glyph: "chevron"
                Layout.preferredWidth: 12
                Layout.preferredHeight: 12
                ink: changes.theme.mutedColor
            }
        }

        background: Rectangle {
            radius: 6
            color: entry.down ? changes.theme.selectionColor : "transparent"
            border.color: entry.visualFocus ? changes.theme.accentColor : "transparent"

            Rectangle {
                visible: entry.modelData.heading
                anchors.bottom: parent.bottom
                width: parent.width
                height: 1
                color: changes.theme.borderColor
            }
        }
    }

    component GitLabel: Label {
        font.family: changes.theme.interfaceFontFamily
        color: changes.theme.textColor
        textFormat: Text.PlainText
    }
}
