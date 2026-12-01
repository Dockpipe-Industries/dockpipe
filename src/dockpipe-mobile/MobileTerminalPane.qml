import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Controls.Basic as Basic

ColumnLayout {
    id: pane

    required property var theme
    required property var target
    required property string workspace
    required property string workspaceLabel
    required property string epoch
    required property bool pageActive
    required property bool signedIn
    property bool restricted: false
    property string containerId
    property string shell: "/bin/sh"

    property bool live: false
    property bool opening: false
    property bool pendingInput: false
    property bool inputUnconfirmed: false
    property bool closePending: false
    property bool draining: false
    property bool moreOutput: false
    property bool cleanupOnly: false
    property bool incompleteOutput: false
    property int closeAttempts: 0
    property string openedContext
    property var requestedSize: null
    property bool pollAfterResize: false
    readonly property string context: foreground && target ? JSON.stringify([
        target.node, target.fingerprint, target.generation, workspace, epoch, containerId, shell, restricted
    ]) : ""
    property string state
    property string message
    property string output
    property string queuedLine
    property string submittedInput
    property var unsentCommands: []
    property bool unsentInterrupt: false
    property int columns: 80
    property int rows: 24
    property var commandHistory: []
    property int historyIndex: 0
    property string commandDraft
    property bool followOutput: true

    readonly property bool keyboardShown: input.activeFocus && Qt.inputMethod.visible

    readonly property bool foreground: signedIn && pageActive && Qt.application.state === Qt.ApplicationActive
    readonly property bool ready: live && state === "running" && !pendingInput && foreground && !closePending && !cleanupOnly
    readonly property bool locked: live || opening || closePending || transport.busy
    readonly property bool showingSession: foreground && openedContext.length > 0
        && openedContext === context && !closePending && !cleanupOnly
    readonly property bool showingCleanup: closePending || cleanupOnly
    readonly property int unsentCommandLimit: 20
    readonly property bool canQueueCommand: unsentCommands.length
        + (submittedInput.endsWith("\n") ? 1 : 0) < unsentCommandLimit
    readonly property bool canOpen: !locked && foreground && target !== null && epoch.length > 0
        && (workspace.length > 0 || containerId.length > 0)
    readonly property rect keyboardArea: Qt.inputMethod.keyboardRectangle
    readonly property real keyboardOverlap: parent && keyboardShown && keyboardArea.y > 0
        ? Math.max(0, parent.mapToItem(null, 0, parent.height).y - keyboardArea.y) : 0

    signal detachedWithUnconfirmedCleanup(string notice)

    spacing: 6

    function dimensions() {
        const viewportWidth = consoleView.visible ? consoleView.width : width - 2
        const viewportHeight = consoleView.visible ? consoleView.height
                                                   : height - 2 * (theme.touchTarget + spacing)
        const horizontalPadding = consoleText.leftPadding + consoleText.rightPadding
        const verticalPadding = consoleText.topPadding + consoleText.bottomPadding

        return {
            columns: Math.max(10, Math.min(200, Math.floor((viewportWidth - horizontalPadding)
                                                        / Math.max(1, metrics.averageCharacterWidth)))),
            rows: Math.max(4, Math.min(100, Math.floor((viewportHeight - verticalPadding)
                                                     / Math.max(1, metrics.height))))
        }
    }

    function clearContents() {
        message = ""
        state = ""
        draining = false
        moreOutput = false
        cleanupOnly = false
        incompleteOutput = false
        inputUnconfirmed = false
        output = ""
        queuedLine = ""
        submittedInput = ""
        unsentCommands = []
        unsentInterrupt = false
        followOutput = true
        commandHistory = []
        historyIndex = 0
        commandDraft = ""
        input.clear()
        input.focus = false
        terminalMenu.close()
        unsentCommandsDialog.close()
    }

    function openTerminal() {
        if (!canOpen)
            return

        clearContents()
        openedContext = context
        closePending = false
        closeAttempts = 0
        requestedSize = null
        pollAfterResize = false
        const size = dimensions()
        columns = size.columns
        rows = size.rows
        const intent = {
            action: "open", target: target, root: workspace, epoch: epoch,
            columns: columns, rows: rows
        }
        if (containerId.length > 0) {
            intent.container = containerId
            intent.shell = shell
        } else if (restricted) {
            intent.restricted = true
        }
        opening = true
        transport.requestTerminal(intent)
    }

    function closeTerminal() {
        closePending = locked
        closeAttempts = 0
        closeRetry.stop()
        openedContext = ""
        requestedSize = null
        pendingInput = false
        clearContents()
        requestClose()
    }

    function requestClose() {
        if (transport.busy || !live || !closePending)
            return

        ++closeAttempts
        transport.requestTerminal({ action: "close" })
    }

    function sendInput(text) {
        const isCommand = text.endsWith("\n")
        if (!ready || queuedLine.length > 0 || text.length === 0 || (isCommand && !canQueueCommand))
            return

        if (isCommand) {
            const command = text.slice(0, -1)
            if (command.length > 0 && commandHistory[commandHistory.length - 1] !== command)
                commandHistory = commandHistory.slice(-19).concat([command])
            historyIndex = commandHistory.length
            commandDraft = ""
            input.clear()
        } else {
            unsentInterrupt = false
        }
        queuedLine = text
        sendQueuedLine()
    }

    function browseHistory(offset) {
        if (historyIndex === commandHistory.length)
            commandDraft = input.text

        historyIndex = Math.min(commandHistory.length, Math.max(0, historyIndex + offset))
        input.text = historyIndex === commandHistory.length ? commandDraft : commandHistory[historyIndex]
        input.cursorPosition = input.length
    }

    function copyUnsentCommand(command) {
        if (!showingSession || !unsentCommands.includes(command))
            return

        unsentCommand.text = command.slice(0, -1)
        unsentCommand.selectAll()
        unsentCommand.copy()
        unsentCommand.clear()
    }

    function removeUnsentCommand(index) {
        if (!showingSession || index < 0 || index >= unsentCommands.length)
            return

        unsentCommands = unsentCommands.slice(0, index).concat(unsentCommands.slice(index + 1))
        if (unsentCommands.length === 0)
            unsentCommandsDialog.close()
    }

    function sendQueuedLine() {
        if (!ready || transport.busy || queuedLine.length === 0)
            return

        const text = queuedLine
        queuedLine = ""
        submittedInput = text
        transport.requestTerminal({ action: "input", input: text })
    }

    function scrollToLatest() {
        if (!consoleView.moving && consoleText.selectedText.length === 0)
            consoleView.contentY = Math.max(0, consoleView.contentHeight - consoleView.height)
    }

    function interrupt() {
        sendInput("\u0003")
    }

    onContextChanged: {
        if (openedContext.length > 0 && openedContext !== context)
            closeTerminal()
    }

    onSignedInChanged: {
        if (signedIn)
            return

        transport.reset()
        openedContext = ""
        live = false
        opening = false
        closePending = false
        pendingInput = false
        requestedSize = null
        closeAttempts = 0
        closeRetry.stop()
        clearContents()
    }

    FontMetrics {
        id: metrics
        font: consoleText.font
    }

    MobileCodeDocument {
        id: terminalTypography
    }

    ResourceViewClient {
        id: transport

        onCompleted: {
            const result = transport.result
            const epochReleaseNotice = !result.active && result.reason === "broker-epoch-changed"
                ? qsTr("Terminal disconnected on this device after the broker changed. Remote shell cleanup is unconfirmed.")
                : ""
            pane.live = Boolean(result.active)
            pane.opening = false
            if (pane.closePending || pane.openedContext !== pane.context) {
                pane.clearContents()
                pane.openedContext = ""
                if (pane.live) {
                    pane.closePending = true
                    if (pane.closeAttempts === 0)
                        pane.requestClose()
                    else if (pane.closeAttempts < 3)
                        closeRetry.restart()
                    else
                        pane.message = qsTr("Terminal closure is unconfirmed. Retry disconnect.")
                } else {
                    closeRetry.stop()
                    pane.incompleteOutput = result.state === "closed" && Boolean(result.incompleteOutput)
                    pane.inputUnconfirmed = result.reason === "input-uncertain"
                    if (epochReleaseNotice)
                        pane.message = epochReleaseNotice
                    else if (result.reason === "cleanup-unverified")
                        pane.message = qsTr("The worker could not confirm the remote shell stopped.")
                    if (pane.message)
                        pane.detachedWithUnconfirmedCleanup(pane.message)
                    pane.closePending = false
                }
                return
            }

            if (pane.requestedSize !== null) {
                if (!result.message) {
                    pane.columns = pane.requestedSize.columns
                    pane.rows = pane.requestedSize.rows
                }
                pane.requestedSize = null
                pane.pollAfterResize = true
            }
            pane.pendingInput = pane.live && Boolean(result.waiting)

            const notSent = []
            if (result.inputNotSent && pane.submittedInput.length > 0)
                notSent.push(pane.submittedInput)
            pane.submittedInput = ""
            pane.draining = pane.live && Boolean(result.draining)
            pane.moreOutput = pane.live && Boolean(result.moreOutput)
            pane.cleanupOnly = pane.live && Boolean(result.cleanupOnly)
            if (result.incompleteOutput)
                pane.incompleteOutput = true
            if (result.state) {
                pane.state = result.state
                pane.inputUnconfirmed = result.reason === "input-uncertain"
            }
            if (result.truncated)
                pane.output += "\n" + qsTr("Some earlier terminal output is unavailable.") + "\n"
            if (result.terminalText)
                pane.output = (pane.output + result.terminalText).slice(-65536)
            if (epochReleaseNotice)
                pane.message = epochReleaseNotice
            else if (result.message)
                pane.message = result.message
            else if (result.reason === "authority-lost")
                pane.message = qsTr("The broker ended terminal access.")
            else if (result.reason === "cleanup-unverified")
                pane.message = qsTr("The worker could not confirm the remote shell stopped.")
            else if (!pane.pendingInput || pane.inputUnconfirmed)
                pane.message = ""

            if (pane.queuedLine.length > 0
                    && (!pane.live || pane.state === "closed" || pane.state === "unknown" || pane.cleanupOnly)) {
                notSent.push(pane.queuedLine)
                pane.queuedLine = ""
            }
            if (notSent.length > 0) {
                const commands = notSent.filter(text => text.endsWith("\n"))
                pane.unsentCommands = pane.unsentCommands.concat(commands)
                if (commands.length < notSent.length)
                    pane.unsentInterrupt = true
            }

            if (pane.live) {
                pane.sendQueuedLine()
            } else {
                pane.queuedLine = ""
                input.focus = false
            }
        }
    }

    Timer {
        id: closeRetry
        interval: pane.closeAttempts * 1000
        onTriggered: pane.requestClose()
    }

    Timer {
        interval: 400
        repeat: true
        running: pane.live && pane.foreground && !pane.closePending && !pane.cleanupOnly
            && (pane.draining || (pane.state === "unknown" ? pane.moreOutput : pane.state !== "closed"))
        onTriggered: {
            if (transport.busy)
                return

            const size = pane.dimensions()
            if (!pane.pollAfterResize && pane.state === "running" && !pane.pendingInput
                    && (size.columns !== pane.columns || size.rows !== pane.rows)) {
                pane.requestedSize = size
                transport.requestTerminal({ action: "resize", columns: size.columns, rows: size.rows })
            } else {
                pane.pollAfterResize = false
                transport.requestTerminal({ action: "poll" })
            }
        }
    }

    RowLayout {
        Layout.fillWidth: true

        Rectangle {
            visible: pane.showingSession && pane.live
            width: 7
            height: 7
            radius: 4
            color: pane.state === "running" ? pane.theme.onlineColor : pane.theme.mutedColor
            Accessible.ignored: true
        }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: 2

            Label {
                Layout.fillWidth: true
                text: pane.workspaceLabel
                textFormat: Text.PlainText
                elide: Text.ElideRight
                font.weight: Font.DemiBold
                color: pane.theme.textColor
            }

            Label {
                visible: pane.showingSession && (pane.opening || (pane.live && pane.state === "running"))
                Layout.fillWidth: true
                color: pane.theme.mutedColor
                elide: Text.ElideRight
                text: {
                    if (pane.pendingInput)
                        return qsTr("Sending…")
                    return pane.opening ? qsTr("Connecting…") : qsTr("Connected")
                }
            }
        }

        TerminalButton {
            Layout.minimumHeight: pane.theme.touchTarget
            text: transport.busy && !pane.live ? qsTr("Opening…") : (pane.restricted ? qsTr("Open restricted terminal") : qsTr("Open terminal"))
            enabled: pane.canOpen
            visible: pane.foreground && !pane.live && !pane.closePending
            highlighted: true
            onClicked: pane.openTerminal()
        }

        TerminalButton {
            Layout.minimumHeight: pane.theme.touchTarget
            objectName: "openTerminalKeyboard"
            visible: pane.showingSession && pane.live
            enabled: input.enabled
            focusPolicy: Qt.NoFocus
            selected: pane.keyboardShown
            flat: true
            text: qsTr("Keyboard")
            Accessible.name: pane.keyboardShown ? qsTr("Hide keyboard") : qsTr("Show keyboard")
            onClicked: {
                if (pane.keyboardShown) {
                    Qt.inputMethod.hide()
                    input.focus = false
                } else {
                    input.forceActiveFocus()
                    Qt.inputMethod.show()
                }
            }
        }

        TerminalButton {
            id: sessionActions

            objectName: "terminalActions"
            visible: pane.showingSession && (pane.live || pane.output.length > 0 || pane.unsentCommands.length > 0)
            Layout.minimumHeight: pane.theme.touchTarget
            Layout.minimumWidth: pane.theme.touchTarget
            focusPolicy: Qt.NoFocus
            flat: true
            text: "⋯"
            Accessible.name: qsTr("Terminal actions")
            onClicked: terminalMenu.popup(sessionActions, sessionActions.width - terminalMenu.width, sessionActions.height)
        }
    }

    Menu {
        id: terminalMenu

        width: Math.min(pane.width, 240)
        palette.window: pane.theme.surfaceColor
        palette.windowText: pane.theme.textColor
        palette.text: pane.theme.textColor

        MenuItem {
            implicitHeight: pane.theme.touchTarget
            text: qsTr("Copy output")
            enabled: pane.output.length > 0
            onTriggered: {
                if (consoleText.selectedText.length > 0) {
                    consoleText.copy()
                } else {
                    consoleText.selectAll()
                    consoleText.copy()
                    consoleText.deselect()
                }
            }
        }

        MenuItem {
            implicitHeight: pane.theme.touchTarget
            text: qsTr("Unsent commands…")
            visible: pane.unsentCommands.length > 0
            onTriggered: unsentCommandsDialog.open()
        }

        MenuItem {
            implicitHeight: pane.theme.touchTarget
            text: qsTr("Interrupt command")
            enabled: pane.ready && pane.queuedLine.length === 0
            onTriggered: pane.interrupt()
        }

        MenuItem {
            implicitHeight: pane.theme.touchTarget
            text: qsTr("Retry unconfirmed input")
            enabled: pane.live && pane.state === "running" && pane.pendingInput
                && !pane.closePending && !pane.cleanupOnly && !transport.busy
            onTriggered: transport.requestTerminal({ action: "retry-input" })
        }

        MenuItem {
            implicitHeight: pane.theme.touchTarget
            text: qsTr("Disconnect")
            enabled: pane.live
            onTriggered: pane.closeTerminal()
        }
    }

    Dialog {
        id: unsentCommandsDialog

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 2 * pane.theme.gutter, 480)
        title: qsTr("Unsent commands")
        modal: true
        standardButtons: Dialog.Close

        contentItem: ListView {
            implicitHeight: Math.min(contentHeight, unsentCommandsDialog.parent.height / 2)
            clip: true
            spacing: 8
            model: pane.unsentCommands

            ScrollBar.vertical: ScrollBar {}

            delegate: ColumnLayout {
                required property int index
                required property string modelData

                width: ListView.view.width
                spacing: 4

                Label {
                    Layout.fillWidth: true
                    text: modelData.slice(0, -1)
                    textFormat: Text.PlainText
                    font: terminalTypography.editorFont
                    wrapMode: Text.WrapAnywhere
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }

                RowLayout {
                    Layout.alignment: Qt.AlignRight

                    TerminalButton {
                        Layout.minimumHeight: pane.theme.touchTarget
                        text: qsTr("Copy")
                        onClicked: pane.copyUnsentCommand(modelData)
                    }

                    TerminalButton {
                        Layout.minimumHeight: pane.theme.touchTarget
                        text: qsTr("Remove")
                        onClicked: pane.removeUnsentCommand(index)
                    }
                }
            }
        }
    }

    TerminalButton {
        Layout.minimumHeight: pane.theme.touchTarget
        visible: pane.showingCleanup && pane.live
        enabled: !transport.busy && (!pane.closePending || pane.closeAttempts >= 3)
        text: pane.closeAttempts >= 3 ? qsTr("Retry disconnect") : qsTr("Disconnect")
        onClicked: pane.closeTerminal()
    }

    Label {
        Layout.fillWidth: true
        visible: text.length > 0
        text: {
            let status = pane.message
            if (!status && pane.closePending)
                status = qsTr("Disconnecting…")
            if (!status && pane.showingSession) {
                if (pane.draining)
                    status = qsTr("Reading final terminal output…")
                else if (pane.state === "closed")
                    status = qsTr("The terminal exited.")
            }
            const notices = []
            if (status)
                notices.push(status)
            if (pane.inputUnconfirmed)
                notices.push(qsTr("The last terminal input was not acknowledged. It may not have run."))
            if (pane.incompleteOutput)
                notices.push(qsTr("Some final terminal output may be missing."))
            return notices.join("\n")
        }
        textFormat: Text.PlainText
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
    }

    Label {
        Layout.fillWidth: true
        visible: pane.showingSession && pane.unsentCommands.length > 0
        text: pane.unsentCommands.length >= pane.unsentCommandLimit
            ? qsTr("Remove an unsent command before sending another.")
            : qsTr("Some terminal commands were not sent.")
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
    }

    Label {
        Layout.fillWidth: true
        visible: pane.showingSession && pane.unsentInterrupt
        text: qsTr("The terminal interrupt was not sent.")
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
    }

    TextEdit {
        id: unsentCommand
        visible: false
        readOnly: true
        textFormat: TextEdit.PlainText
    }

    Item {
        Layout.fillWidth: true
        Layout.fillHeight: true
        visible: pane.showingSession && (pane.live || pane.output.length > 0)

        Rectangle {
            anchors.fill: parent
            radius: 12
            color: Qt.darker(pane.theme.backgroundColor, 1.13)
            border.color: pane.theme.borderColor
        }

        Flickable {
            id: consoleView

            objectName: "terminalScrollback"
            anchors.fill: parent
            anchors.margins: 1
            contentWidth: width
            contentHeight: consoleText.height
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            flickableDirection: Flickable.VerticalFlick

            onMovementEnded: pane.followOutput = contentHeight - height - contentY < 24
            onContentHeightChanged: {
                if (pane.followOutput)
                    Qt.callLater(pane.scrollToLatest)
            }
            onHeightChanged: {
                if (pane.followOutput)
                    Qt.callLater(pane.scrollToLatest)
            }

            ScrollBar.vertical: ScrollBar {
                policy: ScrollBar.AsNeeded
            }

            Basic.TextArea {
                id: consoleText

                objectName: "terminalOutput"
                width: consoleView.width
                height: contentHeight + topPadding + bottomPadding
                readOnly: true
                selectByMouse: true
                text: pane.output
                textFormat: TextEdit.PlainText
                color: pane.theme.textColor
                font: terminalTypography.editorFont
                wrapMode: TextEdit.WrapAnywhere
                padding: 12
                Accessible.name: qsTr("Remote terminal output")
                background: Item {}
            }
        }

        TerminalButton {
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: 10
            visible: !pane.followOutput
            text: qsTr("Latest")
            onClicked: {
                consoleText.deselect()
                pane.followOutput = true
                pane.scrollToLatest()
            }
        }
    }

    Label {
        Layout.fillWidth: true
        Layout.fillHeight: true
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
        visible: pane.foreground && !pane.showingCleanup && !consoleView.visible && pane.message.length === 0
        text: pane.containerId.length > 0 ? qsTr("Open a shell inside this container.")
              : pane.target && pane.workspace.length > 0 ? qsTr("Open a terminal to run commands in this workspace.")
              : qsTr("Choose a machine and workspace to open a terminal.")
    }

    Pane {
        Layout.fillWidth: true
        visible: pane.showingSession && pane.live
        padding: 4

        background: Rectangle {
            radius: 16
            color: pane.theme.surfaceColor
            border.width: input.activeFocus ? 1 : 0
            border.color: pane.theme.accentColor
        }

        contentItem: RowLayout {
            spacing: 4

            Basic.TextField {
                id: input

                objectName: "terminalInput"
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.minimumHeight: pane.theme.touchTarget
                placeholderText: qsTr("Enter a command")
                EnterKey.type: Qt.EnterKeySend
                Accessible.name: placeholderText
                inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText | Qt.ImhSensitiveData
                maximumLength: 1024
                enabled: pane.live && pane.state === "running" && pane.foreground && !pane.closePending && !pane.cleanupOnly
                font: terminalTypography.editorFont
                onAccepted: pane.sendInput(text + "\n")
                Keys.onUpPressed: pane.browseHistory(-1)
                Keys.onDownPressed: pane.browseHistory(1)
                Keys.onPressed: event => {
                    if (event.key === Qt.Key_C && event.modifiers === Qt.ControlModifier
                            && selectedText.length === 0) {
                        event.accepted = true
                        pane.interrupt()
                    }
                }
                leftPadding: 10
                color: pane.theme.textColor
                placeholderTextColor: pane.theme.mutedColor
                background: Item {}
            }

            ToolButton {
                id: sendButton

                Layout.minimumWidth: pane.theme.touchTarget
                Layout.minimumHeight: pane.theme.touchTarget
                enabled: pane.ready && pane.canQueueCommand && pane.queuedLine.length === 0 && input.length > 0
                focusPolicy: Qt.NoFocus
                Accessible.name: qsTr("Send command")
                onClicked: pane.sendInput(input.text + "\n")

                contentItem: Canvas {
                    property color ink: sendButton.enabled ? pane.theme.accentTextColor : pane.theme.disabledColor
                    onInkChanged: requestPaint()
                    onPaint: {
                        const pen = getContext("2d")
                        pen.clearRect(0, 0, width, height)
                        pen.strokeStyle = ink
                        pen.lineWidth = 1.6
                        pen.lineCap = "round"
                        pen.lineJoin = "round"
                        const x = width / 2
                        const y = height / 2
                        pen.beginPath()
                        pen.moveTo(x - 8, y)
                        pen.lineTo(x + 7, y)
                        pen.moveTo(x + 1, y - 6)
                        pen.lineTo(x + 7, y)
                        pen.lineTo(x + 1, y + 6)
                        pen.stroke()
                    }
                }

                background: Rectangle {
                    radius: 12
                    color: sendButton.enabled ? pane.theme.accentColor : pane.theme.selectionColor
                }
            }
        }
    }

    RowLayout {
        Layout.fillWidth: true
        visible: pane.showingSession && pane.live && pane.keyboardShown
        spacing: 4

        Repeater {
            model: ["-", "/", "|"]

            TerminalButton {
                required property string modelData

                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.minimumHeight: pane.theme.touchTarget
                focusPolicy: Qt.NoFocus
                text: modelData
                enabled: input.length - input.selectedText.length < input.maximumLength
                onClicked: {
                    if (input.selectedText.length > 0)
                        input.remove(input.selectionStart, input.selectionEnd)
                    input.insert(input.cursorPosition, modelData)
                }
            }
        }

        TerminalButton {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.minimumHeight: pane.theme.touchTarget
            enabled: pane.historyIndex > 0
            focusPolicy: Qt.NoFocus
            text: "↑"
            Accessible.name: qsTr("Previous command")
            onClicked: pane.browseHistory(-1)
        }

        TerminalButton {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.minimumHeight: pane.theme.touchTarget
            enabled: pane.historyIndex < pane.commandHistory.length
            focusPolicy: Qt.NoFocus
            text: "↓"
            Accessible.name: qsTr("Next command")
            onClicked: pane.browseHistory(1)
        }

        TerminalButton {
            Layout.minimumHeight: pane.theme.touchTarget
            enabled: pane.ready && pane.queuedLine.length === 0
            focusPolicy: Qt.NoFocus
            text: qsTr("Ctrl+C")
            Accessible.name: qsTr("Interrupt command")
            onClicked: pane.interrupt()
        }
    }

    component TerminalButton: DockpipeActionButton {
        theme: pane.theme
    }

}
