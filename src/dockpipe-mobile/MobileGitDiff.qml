import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

FocusScope {
    id: diff

    required property var theme
    required property var change
    required property var commit
    required property var result
    required property bool busy
    required property string comparison
    required property bool hasHead
    required property bool writing
    required property bool writeAllowed
    required property string writeError
    signal comparisonRequested(string mode)
    signal indexActionRequested(string action)
    signal backRequested()
    signal refreshRequested()

    readonly property var review: result.git_review || null
    readonly property var parsed: parsePatch(result.text || "", commit !== null)
    property bool changesOnly: false
    property int hunkIndex: 0
    readonly property var coloredRows: codeFont.highlightDiffRows(parsed.rows,
        change ? change.original_path || path : "", path)
    readonly property var visibleRows: changesOnly ? coloredRows.filter(row => row.kind !== "context") : coloredRows
    readonly property var hunks: {
        const indices = []
        visibleRows.forEach((row, index) => {
            if (row.kind === "hunk")
                indices.push(index)
        })
        return indices
    }
    readonly property real lineNumberWidth: Math.max(29, Math.ceil(codeMetrics.averageCharacterWidth * parsed.lineDigits) + 5)
    readonly property string path: change ? change.path : ""
    readonly property string directory: path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : ""
    readonly property string status: change ? change.status : ""
    readonly property bool bothVersions: status.length === 2 && status !== "??" && status[0] !== " " && status[1] !== " "
        && !status.includes("U") && status !== "AA" && status !== "DD"
    readonly property bool conflicted: status.includes("U") || status === "AA" || status === "DD"
    readonly property string indexAction: {
        if (!writeAllowed || !review || conflicted || status.length !== 2)
            return ""
        if (comparison === "staged" && status[0] !== " " && status !== "??")
            return "unstage"
        if (status === "??" || status[1] !== " ")
            return "stage"
        return status[0] !== " " ? "unstage" : ""
    }

    Keys.onBackPressed: backRequested()
    Keys.onEscapePressed: backRequested()
    onResultChanged: {
        hunkIndex = 0
        patch.positionViewAtBeginning()
    }
    onChangesOnlyChanged: Qt.callLater(() => diff.jumpHunk(diff.hunkIndex))

    function jumpHunk(index) {
        if (index < 0 || index >= hunks.length)
            return

        hunkIndex = index
        patch.positionViewAtIndex(hunks[index], ListView.Beginning)
    }

    function decodeGitPath(field) {
        if (!field.startsWith('"') || !field.endsWith('"'))
            return field

        const escapes = { a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13, '"': 34, '\\': 92 }
        const contents = field.slice(1, -1)
        try {
            return contents.replace(/(?:\\(?:[0-3][0-7]{2}|[abtnvfr"\\]))+/g, sequence => {
                const bytes = sequence.replace(/\\([0-3][0-7]{2}|[abtnvfr"\\])/g, (_, escape) => {
                    const value = escape.length === 3 ? parseInt(escape, 8) : escapes[escape]
                    return "%" + value.toString(16).padStart(2, "0")
                })
                return decodeURIComponent(bytes)
            })
        } catch (error) {
            // Git paths need not be UTF-8. Preserve the quoted display in that case.
            return field
        }
    }

    function headerPath(field) {
        const name = decodeGitPath(field.split("\t")[0])
        return name === "/dev/null" ? "" : name.replace(/^[ab]\//, "")
    }

    function gitHeaderPaths(header) {
        const quoted = /^("(?:\\.|[^"\\])*") (.+)$/.exec(header)
        if (quoted)
            return [headerPath(quoted[1]), headerPath(quoted[2])]

        // An unquoted filename may itself contain " b/". Git repeats the
        // path on mode-only changes, which disambiguates the separator.
        const middle = (header.length - 1) / 2
        if (Number.isInteger(middle) && header[middle] === " "
                && header.slice(0, 2) === "a/" && header.slice(middle + 1, middle + 3) === "b/"
                && header.slice(2, middle) === header.slice(middle + 3)) {
            const path = header.slice(2, middle)
            return [path, path]
        }

        let separator = header.indexOf(' "b/')
        if (separator < 0)
            separator = header.indexOf(" b/")
        if (separator < 0)
            return ["", ""]

        return [headerPath(header.slice(0, separator)), headerPath(header.slice(separator + 1))]
    }

    function parsePatch(text, showFiles) {
        const rows = []
        let additions = 0
        let deletions = 0
        let before = 0
        let after = 0
        let inHunk = false
        let fileHeading = null
        let largestLine = 0
        const lines = text.split("\n")
        const limit = 5000
        let index = 0
        for (; index < lines.length && rows.length < limit; ++index) {
            const line = lines[index].replace(/\r$/, "")
            const header = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$/.exec(line)
            if (header) {
                before = Number(header[1])
                after = Number(header[3])
                const previousSize = header[2] === undefined ? 1 : Number(header[2])
                const currentSize = header[4] === undefined ? 1 : Number(header[4])
                const first = currentSize > 0 ? after : before
                const last = first + Math.max(1, currentSize || previousSize) - 1
                const range = last === first ? qsTr("Line %1").arg(first) : qsTr("Lines %1–%2").arg(first).arg(last)
                const scope = header[5].trim()
                inHunk = true
                rows.push({ kind: "hunk", text: scope ? qsTr("%1 · %2").arg(range).arg(scope) : range,
                            before: "", after: "", mark: "" })
                continue
            }
            if (line.startsWith("diff --git ")) {
                inHunk = false
                if (showFiles) {
                    const paths = gitHeaderPaths(line.slice(11))
                    fileHeading = { kind: "file", text: paths[1] || paths[0] || line.slice(11),
                                    before: "", after: "", mark: "", before_path: paths[0], after_path: paths[1] }
                    rows.push(fileHeading)
                }
                continue
            }
            if (!inHunk && fileHeading) {
                if (line.startsWith("+++ "))
                    fileHeading.after_path = headerPath(line.slice(4))
                else if (line.startsWith("--- "))
                    fileHeading.before_path = headerPath(line.slice(4))
                else if (line.startsWith("new file mode "))
                    fileHeading.before_path = ""
                else if (line.startsWith("deleted file mode "))
                    fileHeading.after_path = ""
                else if (line.startsWith("rename from ") || line.startsWith("copy from "))
                    fileHeading.before_path = decodeGitPath(line.slice(line.indexOf(" from ") + 6))
                else if (line.startsWith("rename to ") || line.startsWith("copy to "))
                    fileHeading.after_path = decodeGitPath(line.slice(line.indexOf(" to ") + 4))

                fileHeading.text = fileHeading.after_path || fileHeading.before_path || fileHeading.text
            }
            if (!inHunk || !line.length)
                continue

            switch (line[0]) {
            case "+":
                ++additions
                rows.push({ kind: "add", text: line.slice(1), before: "", after: String(after++), mark: "+" })
                break
            case "-":
                ++deletions
                rows.push({ kind: "remove", text: line.slice(1), before: String(before++), after: "", mark: "−" })
                break
            case " ":
                rows.push({ kind: "context", text: line.slice(1), before: String(before++), after: String(after++), mark: "" })
                break
            case "\\":
                rows.push({ kind: "notice", text: line.slice(2), before: "", after: "", mark: "" })
                break
            }
            largestLine = Math.max(largestLine, before - 1, after - 1)
        }
        return { rows: rows, additions: additions, deletions: deletions,
                 lineDigits: String(largestLine).length, limited: index < lines.length }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: diff.theme.gutter
            spacing: 10

            GitLabel {
                Layout.fillWidth: true
                visible: diff.commit !== null
                text: diff.result.commit_body || (diff.commit ? diff.commit.subject : "") || ""
                maximumLineCount: 4
                wrapMode: Text.Wrap
                elide: Text.ElideRight
                font.pixelSize: 17
                font.weight: Font.Medium
                color: diff.theme.textColor
            }

            GitLabel {
                Layout.fillWidth: true
                visible: text.length > 0
                text: diff.directory
                textFormat: Text.PlainText
                elide: Text.ElideMiddle
                color: diff.theme.mutedColor
            }

            GitLabel {
                Layout.fillWidth: true
                visible: text.length > 0
                text: diff.change && diff.change.original_path ? qsTr("Renamed from %1").arg(diff.change.original_path) : ""
                textFormat: Text.PlainText
                wrapMode: Text.Wrap
                color: diff.theme.mutedColor
            }

            RowLayout {
                Layout.fillWidth: true
                visible: diff.review !== null

                GitLabel {
                    Layout.fillWidth: true
                    text: diff.review ? qsTr("%1 → %2").arg(diff.review.before).arg(diff.review.after) : ""
                    textFormat: Text.PlainText
                    font.pointSize: diff.theme.supportingSize
                    wrapMode: Text.Wrap
                    color: diff.theme.mutedColor
                }

                Rectangle {
                    visible: diff.parsed.additions + diff.parsed.deletions > 0
                    Layout.preferredWidth: 32
                    Layout.preferredHeight: 5
                    radius: 2.5
                    color: "#d58b8e"
                    clip: true

                    Rectangle {
                        anchors.left: parent.left
                        width: parent.width * diff.parsed.additions / Math.max(1, diff.parsed.additions + diff.parsed.deletions)
                        height: parent.height
                        color: diff.theme.accentColor
                    }
                }

                GitLabel {
                    visible: diff.parsed.additions > 0
                    text: qsTr("+%1").arg(diff.parsed.additions)
                    Accessible.name: qsTr("%1 added lines").arg(diff.parsed.additions)
                    color: diff.theme.accentColor
                }

                GitLabel {
                    visible: diff.parsed.deletions > 0
                    text: qsTr("−%1").arg(diff.parsed.deletions)
                    Accessible.name: qsTr("%1 removed lines").arg(diff.parsed.deletions)
                    color: "#f0a4a7"
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: 0
                visible: diff.bothVersions

                Repeater {
                    model: [
                        { id: "staged", label: qsTr("Staged") },
                        { id: "unstaged", label: qsTr("Unstaged") },
                        { id: "combined", label: qsTr("Combined") }
                    ].filter(mode => diff.hasHead || mode.id !== "combined")
                    DockpipeSectionTab {
                        required property var modelData
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        theme: diff.theme
                        font.family: diff.theme.interfaceFontFamily
                        checkable: false
                        selected: diff.comparison === modelData.id
                        enabled: !diff.busy && !diff.writing
                        text: modelData.label
                        onClicked: diff.comparisonRequested(modelData.id)
                    }
                }
            }

            GitLabel {
                Layout.fillWidth: true
                text: {
                    if (diff.writeError.length)
                        return diff.writeError
                    if (diff.busy)
                        return qsTr("Loading comparison…")
                    if (diff.result.message)
                        return diff.result.message
                    return diff.review && !diff.result.notice && !diff.parsed.rows.length
                        ? qsTr("No text changes in this comparison.") : ""
                }
                visible: text.length > 0
                textFormat: Text.PlainText
                color: diff.theme.mutedColor
                wrapMode: Text.Wrap
            }

            GitLabel {
                objectName: "gitDiffServerNotice"
                Layout.fillWidth: true
                visible: !diff.busy && text.length > 0
                text: diff.result.notice || ""
                textFormat: Text.PlainText
                color: diff.theme.mutedColor
                wrapMode: Text.Wrap
            }

            GitLabel {
                objectName: "gitDiffPreviewLimit"
                Layout.fillWidth: true
                visible: !diff.busy && diff.parsed.limited
                text: qsTr("Showing the first 5,000 diff rows. Line totals reflect this preview.")
                color: diff.theme.mutedColor
                wrapMode: Text.Wrap
            }

            DockpipeActionButton {
                visible: Boolean(diff.result.message || diff.writeError) && !diff.busy && !diff.writing
                theme: diff.theme
                text: qsTr("Refresh changes")
                onClicked: diff.refreshRequested()
            }
        }

        ListView {
            id: patch
            objectName: "gitPatch"
            Layout.fillWidth: true
            Layout.fillHeight: true
            model: diff.busy ? [] : diff.visibleRows
            reuseItems: true
            clip: true
            ScrollBar.vertical: ScrollBar {}
            onMovementEnded: {
                const first = indexAt(width / 2, contentY + 1)
                if (first < 0)
                    return

                const index = diff.hunks.findIndex(row => row > first)
                diff.hunkIndex = index < 0 ? Math.max(0, diff.hunks.length - 1) : Math.max(0, index - 1)
            }

            delegate: Rectangle {
                id: line
                required property var modelData
                required property int index
                readonly property bool activeHunk: modelData.kind === "hunk" && index === diff.hunks[diff.hunkIndex]
                width: patch.width
                height: gutter.implicitHeight + 8
                color: modelData.kind === "add" ? "#1d3029"
                    : modelData.kind === "remove" ? "#332529"
                    : activeHunk ? diff.theme.selectionColor
                    : modelData.kind === "hunk" ? diff.theme.surfaceColor : diff.theme.backgroundColor

                Rectangle {
                    visible: line.activeHunk || line.modelData.kind === "add" || line.modelData.kind === "remove"
                    width: 2
                    height: parent.height
                    color: line.modelData.kind === "remove" ? "#b96c72"
                        : line.modelData.kind === "add" ? "#609981" : diff.theme.accentColor
                }

                RowLayout {
                    id: gutter
                    width: parent.width
                    y: 4
                    spacing: 0

                    Label {
                        Layout.preferredWidth: diff.lineNumberWidth
                        Layout.alignment: Qt.AlignTop
                        visible: line.modelData.kind !== "hunk" && line.modelData.kind !== "notice" && line.modelData.kind !== "file"
                        text: line.modelData.before
                        font: codeFont.editorFont
                        horizontalAlignment: Text.AlignRight
                        color: diff.theme.mutedColor
                    }

                    Label {
                        Layout.preferredWidth: diff.lineNumberWidth
                        Layout.alignment: Qt.AlignTop
                        visible: line.modelData.kind !== "hunk" && line.modelData.kind !== "notice" && line.modelData.kind !== "file"
                        text: line.modelData.after
                        font: codeFont.editorFont
                        horizontalAlignment: Text.AlignRight
                        color: diff.theme.mutedColor
                    }

                    Label {
                        Layout.preferredWidth: 19
                        Layout.alignment: Qt.AlignTop
                        visible: line.modelData.kind !== "hunk" && line.modelData.kind !== "notice" && line.modelData.kind !== "file"
                        text: line.modelData.mark
                        font: codeFont.editorFont
                        horizontalAlignment: Text.AlignHCenter
                        color: line.modelData.kind === "add" ? diff.theme.accentColor : "#f0a4a7"
                    }

                    Text {
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        leftPadding: line.modelData.kind === "hunk" || line.modelData.kind === "notice" || line.modelData.kind === "file"
                            ? diff.theme.gutter : 0
                        rightPadding: diff.theme.gutter
                        text: line.modelData.styled || line.modelData.text || " "
                        textFormat: line.modelData.styled ? Text.StyledText : Text.PlainText
                        Accessible.name: line.modelData.text || ""
                        font: codeFont.editorFont
                        wrapMode: Text.Wrap
                        color: line.activeHunk ? diff.theme.accentColor
                            : line.modelData.kind === "hunk" || line.modelData.kind === "notice"
                            ? diff.theme.mutedColor : diff.theme.textColor
                    }
                }
            }
        }

        Pane {
            Layout.fillWidth: true
            visible: !diff.busy && (diff.hunks.length > 0 || diff.indexAction.length > 0)
            padding: 8
            leftPadding: diff.theme.gutter
            rightPadding: diff.theme.gutter

            background: Rectangle {
                color: diff.theme.backgroundColor

                Rectangle {
                    width: parent.width
                    height: 1
                    color: diff.theme.borderColor
                }
            }

            contentItem: RowLayout {
                spacing: 2

                ReviewControl {
                    objectName: "previousGitHunk"
                    visible: diff.hunks.length > 1
                    glyph: "chevron"
                    angle: -90
                    text: qsTr("Previous change")
                    enabled: diff.hunkIndex > 0
                    onClicked: diff.jumpHunk(diff.hunkIndex - 1)
                }

                GitLabel {
                    visible: diff.hunks.length > 1
                    text: qsTr("%1/%2").arg(diff.hunkIndex + 1).arg(diff.hunks.length)
                    font.pixelSize: 12
                    color: diff.theme.mutedColor
                    Accessible.name: qsTr("Change %1 of %2").arg(diff.hunkIndex + 1).arg(diff.hunks.length)
                }

                ReviewControl {
                    objectName: "nextGitHunk"
                    visible: diff.hunks.length > 1
                    glyph: "chevron"
                    angle: 90
                    text: qsTr("Next change")
                    enabled: diff.hunkIndex + 1 < diff.hunks.length
                    onClicked: diff.jumpHunk(diff.hunkIndex + 1)
                }

                Item { Layout.fillWidth: true }

                ReviewControl {
                    objectName: "toggleGitContext"
                    visible: diff.hunks.length > 0
                    glyph: "filter"
                    text: diff.changesOnly ? qsTr("Show context") : qsTr("Changed lines")
                    selected: diff.changesOnly
                    onClicked: diff.changesOnly = !diff.changesOnly
                }

                DockpipeActionButton {
                    objectName: "gitIndexAction"
                    Layout.maximumWidth: diff.width < 340 ? 125 : 168
                    visible: diff.indexAction.length > 0
                    theme: diff.theme
                    font.family: diff.theme.interfaceFontFamily
                    font.pointSize: 10
                    highlighted: diff.indexAction === "stage"
                    text: diff.writing ? qsTr("Updating index…")
                        : diff.indexAction === "unstage" ? qsTr("Unstage file") : qsTr("Stage file")
                    enabled: !diff.writing && diff.writeError.length === 0
                    onClicked: diff.indexActionRequested(diff.indexAction)
                }
            }
        }
    }

    MobileCodeDocument {
        id: codeFont
        objectName: "gitDiffSyntax"
    }
    FontMetrics { id: codeMetrics; font: codeFont.editorFont }

    component ReviewControl: ToolButton {
        id: control

        required property string glyph
        property real angle: 0
        property bool selected: false

        Layout.minimumWidth: diff.theme.touchTarget
        Layout.minimumHeight: diff.theme.touchTarget
        Accessible.name: text
        Accessible.selected: selected
        ToolTip.text: text
        ToolTip.visible: hovered || down
        ToolTip.delay: 450

        contentItem: Item {
            MobileNavigationGlyph {
                anchors.centerIn: parent
                width: 17
                height: 17
                glyph: control.glyph
                rotation: control.angle
                ink: !control.enabled ? diff.theme.disabledColor
                    : control.selected ? diff.theme.accentColor : diff.theme.textColor
            }
        }

        background: Rectangle {
            radius: 10
            color: control.selected || control.down ? diff.theme.selectionColor : "transparent"
            border.color: control.visualFocus ? diff.theme.accentColor : "transparent"
        }
    }

    component GitLabel: Label {
        font.family: diff.theme.interfaceFontFamily
        textFormat: Text.PlainText
    }
}
