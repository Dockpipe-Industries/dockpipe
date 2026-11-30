import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Controls.Basic as Basic

Item {
    id: page

    required property var theme
    required property bool active
    required property bool signedIn

    property var machines: []
    property var document: null
    property var backHistory: []
    property var forwardHistory: []
    property var pendingApp: null
    property var queuedNavigation: null
    property int frameRevision: 0
    property int geometryRevision: 0
    property bool renderSessionLost: false
    property bool renderFrameStale: false
    property bool completeCaptureAttempted: false
    property bool completeCaptureUnavailable: false
    property bool viewportAwaitingFrame: false
    property var requestedResize: null
    property var resizeRetry: null
    property var recoveryDraft: null
    property var submittedDraft: null
    property string currentAddress
    property string pendingAction
    property string message
    property bool catalogNeeded: true
    property string navigation
    property var render: null
    property var queuedRemoteInput: []
    property bool adaptive: false
    property int machineIndex: -1
    property string commandInFlight

    readonly property bool bottomControls: theme.useBottomTools
    readonly property bool canGoBack: selectedTarget !== null && !viewportAwaitingFrame
        && (render !== null || backHistory.length > 0)
    readonly property bool canGoForward: selectedTarget !== null && !viewportAwaitingFrame
        && (render !== null || forwardHistory.length > 0)
    readonly property bool loadingPage: transport.busy && (pendingAction === "open"
        || pendingAction === "interactive" || pendingAction === "renderer-open"
        || (pendingAction === "renderer-command" && ["navigate", "back", "forward", "reload"].includes(commandInFlight)))
    readonly property bool canReload: currentAddress.length > 0 && !loadingPage && !viewportAwaitingFrame

    readonly property int viewportWidth: Math.max(1, Math.min(1280, Math.round(browserBody.width)))
    readonly property int viewportHeight: Math.max(1, Math.min(800, Math.round(browserBody.height)))

    readonly property bool foreground: active && signedIn && Qt.application.state === Qt.ApplicationActive
    readonly property bool focusChangePending: loadingPage || ["tap", "key"].includes(commandInFlight)
        || queuedRemoteInput.some(entry => ["tap", "key"].includes(entry.command.kind))
    readonly property bool editorBlocked: focusChangePending || viewportAwaitingFrame || renderFrameStale
        || ["resize", "text", "view", "capture"].includes(commandInFlight)
    readonly property var selectedTarget: machineIndex >= 0 && machineIndex < machines.length
        ? machines[machineIndex] : null
    readonly property string machineName: selectedTarget ? selectedTarget.node : ""

    Connections {
        target: page.theme
        function onMachineContextChanged() {
            if (!page.active)
                return

            page.transportResetForContext()
        }
    }

    function transportResetForContext() {
        transport.cancel()
        queuedNavigation = null
        pendingApp = null
        clearDocument()
        refreshMachines()
    }

    function chooseMachine() {
        machineDialog.open()
    }

    function clearDocument() {
        transport.closeRendered()
        queuedNavigation = null
        ++frameRevision
        ++geometryRevision
        render = null
        renderSessionLost = false
        renderFrameStale = false
        completeCaptureAttempted = false
        completeCaptureUnavailable = false
        viewportAwaitingFrame = false
        requestedResize = null
        resizeRetry = null
        recoveryDraft = null
        submittedDraft = null
        queuedRemoteInput = []
        adaptive = false
        browserPane.hideEditor()
        document = null
        backHistory = []
        forwardHistory = []
        currentAddress = ""
        addressField.clear()
    }

    function refreshMachines() {
        catalogNeeded = true
        advance()
    }

    function advance() {
        if (!foreground || transport.busy)
            return

        if (catalogNeeded) {
            catalogNeeded = false
            pendingAction = "list"
            message = ""
            transport.request({ action: "list" })
        } else if (queuedNavigation !== null && !viewportAwaitingFrame) {
            const next = queuedNavigation
            queuedNavigation = null
            if (sameTarget(next.target, selectedTarget))
                navigate(next.address, next.intent)
        } else if (render !== null) {
            if (viewportAwaitingFrame) {
                dispatchCommand({ kind: "view" })
                return
            }
            while (queuedRemoteInput.length > 0) {
                const next = queuedRemoteInput[0]
                queuedRemoteInput = queuedRemoteInput.slice(1)
                if ((next.frame !== null && next.frame !== frameRevision)
                        || (next.geometry !== null && next.geometry !== geometryRevision)) {
                    if (next.command.kind === "tap")
                        message = qsTr("The browser view changed before the tap was sent. Tap again on the current page.")
                    continue
                }

                dispatchCommand(next.command, next.draft)
                return
            }
        }
    }

    function sameTarget(first, second) {
        return first && second && first.node === second.node && first.fingerprint === second.fingerprint
            && first.generation === second.generation
    }

    function openFromApp(target, address) {
        if (!signedIn || !target || !target.node || !target.fingerprint || !address)
            return

        transport.cancel()
        queuedNavigation = null
        clearDocument()
        pendingApp = { target: target, address: address }
        refreshMachines()
    }

    function applyCatalog(result) {
        const previous = selectedTarget
        const launch = pendingApp
        pendingApp = null
        const context = page.theme.machineContext
        machines = (result.machines || []).filter(machine => Boolean(launch) || page.theme.matchesMachine(machine, context))
        machineIndex = -1

        for (let index = 0; index < machines.length; index++) {
            const machine = machines[index]
            if (launch && sameTarget(machine, launch.target)) {
                machineIndex = index
                queuedNavigation = { target: machine, address: launch.address, intent: "" }
                return
            }
            if (!launch && previous && machine.node === previous.node && machine.fingerprint === previous.fingerprint
                    && machine.generation === previous.generation) {
                machineIndex = index
                return
            }
        }

        clearDocument()
        if (!launch && machines.length === 1)
            machineIndex = 0

        if (launch && message.length === 0)
            message = qsTr("The app's machine does not currently grant Browser access.")
        else if (context && machines.length === 0 && message.length === 0)
            message = qsTr("This machine does not grant Browser access.")
    }

    function navigate(address, intent) {
        if (!foreground || selectedTarget === null || address.trim().length === 0)
            return

        browserPane.hideEditor()
        queuedRemoteInput = []
        if (transport.busy || viewportAwaitingFrame) {
            queuedNavigation = { target: selectedTarget, address: address, intent: intent }
            return
        }

        const destination = address.trim()
        const url = /^[a-z][a-z0-9+.-]*:\/\//i.test(destination) ? destination : "https://" + destination
        if (recoveryDraft && (recoveryDraft.address !== url || !sameTarget(recoveryDraft.target, selectedTarget)))
            recoveryDraft = null

        navigation = intent
        browserPane.hideEditor()
        addressField.text = url
        addressField.focus = false
        Qt.inputMethod.hide()

        const target = { node: selectedTarget.node, fingerprint: selectedTarget.fingerprint,
                         generation: selectedTarget.generation }
        if (render !== null && !renderSessionLost) {
            remoteInput({ kind: "navigate", address: url })
            return
        }
        renderSessionLost = false
        render = null
        resizeRetry = null
        pendingAction = selectedTarget.interactive ? "renderer-open" : transport.interactiveAvailable ? "interactive" : "open"
        message = ""
        transport.request({ action: pendingAction, target: target, url: url,
                            width: viewportWidth, height: viewportHeight })
    }

    function remoteInput(command) {
        return enqueueCommands([command])
    }

    function refreshFrame() {
        if (transport.busy)
            return

        const complete = renderFrameStale && !viewportAwaitingFrame
            && !completeCaptureAttempted && !completeCaptureUnavailable
        remoteInput({ kind: complete ? "capture" : "view" })
    }

    function discardQueuedInput() {
        const discardedDraft = queuedRemoteInput.some(entry => entry.command.kind === "text")
        queuedRemoteInput = []
        if (discardedDraft)
            browserPane.finishDraft(false)

        return discardedDraft
    }

    function enqueueCommands(commands) {
        if (!foreground || render === null || renderSessionLost || loadingPage || queuedNavigation !== null)
            return false
        if (renderFrameStale && commands.some(command => command.kind === "tap" || command.kind === "scroll"))
            return false
        if (viewportAwaitingFrame && commands.some(command => command.kind !== "view"))
            return false
        if (editorBlocked && commands.some(command => command.kind === "text"))
            return false
        if (commands.length === 1 && ["view", "capture"].includes(commands[0].kind) && transport.busy)
            return false
        if (queuedRemoteInput.length + commands.length > 16) {
            message = qsTr("Browser input is busy. Try again.")
            return false
        }

        const entries = commands.map(command => ({
            command: command,
            frame: command.kind === "tap" ? frameRevision : null,
            geometry: command.kind === "scroll" ? geometryRevision : null,
            draft: command.kind === "text" ? draftForRecovery(command.text) : null
        }))
        queuedRemoteInput = queuedRemoteInput.concat(entries)
        advance()
        return true
    }

    function dispatchCommand(command, draft) {
        if (["navigate", "back", "forward", "reload"].includes(command.kind)) {
            browserPane.hideEditor()
            queuedRemoteInput = []
            ++frameRevision
            ++geometryRevision
        } else if (command.kind === "resize") {
            resizeTimer.stop()
            requestedResize = command
            resizeRetry = sameViewportSize(resizeRetry, command.width, command.height)
                ? { width: command.width, height: command.height, attempted: true } : null
            ++geometryRevision
        } else if (command.kind === "text") {
            submittedDraft = draft
        } else if (["view", "capture"].includes(command.kind)) {
            if (browserPane.editing) {
                if (browserPane.draftText.length > 0)
                    keepDraftForRecovery()
                browserPane.hideEditor()
            }
            if (command.kind === "capture")
                completeCaptureAttempted = true
        }

        commandInFlight = command.kind
        pendingAction = "renderer-command"
        transport.request({ action: pendingAction, command: command })
    }

    function stepHistory(direction) {
        if (loadingPage || (direction === "back" ? !canGoBack : !canGoForward))
            return

        if (render !== null && !renderSessionLost) {
            remoteInput({ kind: direction })
            return
        }

        const entries = direction === "back" ? backHistory : forwardHistory
        if (entries.length > 0)
            navigate(entries[entries.length - 1], direction)
    }

    function updateHistory(url) {
        if (navigation === "back") {
            backHistory = backHistory.slice(0, -1)
            forwardHistory = forwardHistory.slice(-19).concat([currentAddress])
        } else if (navigation === "forward") {
            forwardHistory = forwardHistory.slice(0, -1)
            backHistory = backHistory.slice(-19).concat([currentAddress])
        } else if (navigation !== "reload" && currentAddress.length > 0 && currentAddress !== url) {
            backHistory = backHistory.slice(-19).concat([currentAddress])
            forwardHistory = []
        }

        currentAddress = url
    }

    function restoreAddress() {
        addressField.text = currentAddress
        addressField.focus = false
        Qt.inputMethod.hide()
    }

    function reload() {
        if (!canReload)
            return

        browserPane.hideEditor()
        if (render !== null && !renderSessionLost)
            remoteInput({ kind: "reload" })
        else
            navigate(currentAddress, "reload")
    }

    function restoreCommittedAddress() {
        if (!addressField.activeFocus)
            addressField.text = currentAddress
    }

    function draftForRecovery(text) {
        return {
            target: selectedTarget,
            address: currentAddress,
            mode: browserPane.editorMode,
            text: text
        }
    }

    function keepDraftForRecovery() {
        recoveryDraft = draftForRecovery(browserPane.draftText)
    }

    function sameViewportSize(size, width, height) {
        return size !== null && size.width === width && size.height === height
    }

    onViewportWidthChanged: resizeTimer.restart()
    onViewportHeightChanged: resizeTimer.restart()

    Timer {
        id: resizeTimer

        interval: 180
        onTriggered: {
            if (!page.adaptive || page.render === null || page.viewportAwaitingFrame || page.renderSessionLost)
                return

            if (transport.busy || page.queuedRemoteInput.length > 0) {
                restart()
                return
            }

            if (page.sameViewportSize(page.render, page.viewportWidth, page.viewportHeight)) {
                page.resizeRetry = null
                return
            }

            if (!page.sameViewportSize(page.resizeRetry, page.viewportWidth, page.viewportHeight)
                    || !page.resizeRetry.attempted)
                page.remoteInput({ kind: "resize", width: page.viewportWidth, height: page.viewportHeight })
        }
    }

    onForegroundChanged: {
        if (foreground) {
            refreshMachines()
        } else {
            transport.cancel()
            pendingApp = null
            queuedNavigation = null
            pendingAction = ""
            machines = []
            machineIndex = -1
            message = ""
            clearDocument()
        }
    }

    Component.onCompleted: advance()

    MobileBrowserClient {
        id: transport

        onBusyChanged: page.advance()
        onRouteNotice: function(notice) {
            if (page.foreground)
                page.message = notice
        }

        onCompleted: function(result) {
            if (!page.foreground)
                return

            page.message = result.message || ""
            const action = page.pendingAction
            page.pendingAction = ""
            const command = page.commandInFlight
            page.commandInFlight = ""
            const dispatchedDraft = command === "text" ? page.submittedDraft : null
            if (command === "text")
                page.submittedDraft = null
            if (action === "list") {
                if (!result.message)
                    page.applyCatalog(result)
                else
                    page.pendingApp = null
            } else if (action === "renderer-open" || action === "renderer-command") {
                const frameConfirmed = result.render && result.render.ready && result.render.image
                    && result.render.width > 0 && result.render.height > 0
                const retainedFrameConfirmed = command === "view" && result.render && result.render.ready
                    && !result.render.image && page.render && result.render.width === page.render.width
                    && result.render.height === page.render.height
                if (command === "resize" && !frameConfirmed) {
                    if (page.discardQueuedInput())
                        page.keepDraftForRecovery()
                    page.viewportAwaitingFrame = true
                    page.message = qsTr("Checking the resized browser view…")
                    return
                }
                if (command === "view" && page.viewportAwaitingFrame) {
                    const completedResize = page.requestedResize
                    const unchanged = retainedFrameConfirmed && result.render.address
                        && result.render.address === page.render.address && result.render.address === page.currentAddress
                    page.viewportAwaitingFrame = false
                    page.requestedResize = null
                    if (!frameConfirmed && !unchanged) {
                        page.resizeRetry = null
                        transport.closeRendered()
                        page.renderSessionLost = true
                        page.message = qsTr("Could not confirm the resized browser view. Reload to reopen the page.")
                        return
                    }

                    if (frameConfirmed) {
                        page.resizeRetry = null
                    } else if (completedResize && !page.sameViewportSize(page.resizeRetry, completedResize.width,
                                                                         completedResize.height)) {
                        page.resizeRetry = { width: completedResize.width, height: completedResize.height, attempted: false }
                    }
                    resizeTimer.restart()
                } else if (command === "resize") {
                    page.requestedResize = null
                    page.resizeRetry = null
                    resizeTimer.restart()
                }
                if (result.render && result.render.ready) {
                    if (command === "text")
                        browserPane.finishDraft(true)
                    if (action === "renderer-open") {
                        page.adaptive = result.render.adaptive === true
                        page.completeCaptureUnavailable = false
                        resizeTimer.restart()
                    }
                    if (result.render.address && result.render.address !== page.currentAddress) {
                        if (page.recoveryDraft && result.render.address !== page.recoveryDraft.address)
                            page.recoveryDraft = null
                        if (page.queuedRemoteInput.some(entry => entry.command.kind === "tap"))
                            page.message = qsTr("The browser view changed before the tap was sent. Tap again on the current page.")
                        else if (page.queuedRemoteInput.some(entry => !["view", "resize"].includes(entry.command.kind)))
                            page.message = qsTr("The browser page changed before pending input could be sent.")
                        page.discardQueuedInput()
                        browserPane.hideEditor()
                        ++page.frameRevision
                        ++page.geometryRevision
                    }
                    if (frameConfirmed) {
                        if (page.render && (result.render.width !== page.render.width || result.render.height !== page.render.height))
                            ++page.geometryRevision
                        page.document = null
                        page.render = result.render
                        page.renderFrameStale = false
                        page.completeCaptureAttempted = false
                        ++page.frameRevision
                    } else if (retainedFrameConfirmed && result.render.address
                               && result.render.address !== page.render.address) {
                        page.render = Object.assign({}, page.render, { address: result.render.address })
                    }
                    if (page.renderFrameStale && page.completeCaptureAttempted)
                        page.message = qsTr("The browser view is out of date. Reload the page to use it again.")

                    if (command === "tap" || command === "key") {
                        const mode = result.render.editor || ""
                        if (mode === "none")
                            browserPane.hideEditor()
                        else if ((mode === "password" || mode === "text") && (command === "tap" || browserPane.editing))
                            browserPane.showEditor(mode)
                    }
                    if (result.render.address) {
                        page.currentAddress = result.render.address
                        if (!addressField.activeFocus)
                            addressField.text = page.currentAddress
                    }
                } else if (dispatchedDraft) {
                    page.queuedRemoteInput = []
                    browserPane.finishDraft(false)
                    if (!result.render) {
                        transport.closeRendered()
                        page.renderSessionLost = true
                    } else {
                        page.renderFrameStale = true
                    }

                    const detail = result.render ? result.render.message : result.message
                    let notice = qsTr("Text delivery is unconfirmed. Check the remote page before sending the draft again.")
                    if (detail)
                        notice += " " + detail
                    page.recoveryDraft = Object.assign({}, dispatchedDraft, { notice: notice })
                    page.message = ""
                } else if (result.render && result.render.message) {
                    if (command === "capture" && result.render.message === "Unsupported browser action.")
                        page.completeCaptureUnavailable = true

                    if (command === "scroll" || command === "tap" || command === "key")
                        page.renderFrameStale = true

                    const discardedDraft = page.discardQueuedInput()
                    if (!discardedDraft && ["navigate", "back", "forward", "reload", "tap", "key"].includes(command))
                        browserPane.hideEditor()
                    if (action === "renderer-open" || ["navigate", "back", "forward", "reload"].includes(command)) {
                        transport.closeRendered()
                        page.render = null
                        page.restoreCommittedAddress()
                    }
                    page.message = page.completeCaptureUnavailable && command === "capture"
                        ? qsTr("The browser view is out of date. Reload the page to use it again.")
                        : result.render.message
                } else {
                    transport.closeRendered()
                    page.restoreCommittedAddress()
                    if (page.discardQueuedInput()) {
                        page.keepDraftForRecovery()
                        page.renderSessionLost = true
                    } else {
                        page.render = null
                        browserPane.hideEditor()
                    }
                }
            } else if (action === "open" && result.page) {
                page.updateHistory(result.page.url)
                page.document = result.page
                if (!addressField.activeFocus)
                    addressField.text = page.currentAddress
            } else if ((action === "open" || action === "renderer-open")
                       && page.currentAddress.length > 0 && !addressField.activeFocus) {
                addressField.text = page.currentAddress
            }
        }
    }

    Timer {
        interval: 900
        repeat: true
        running: page.foreground && page.render !== null && !page.renderSessionLost
            && (!browserPane.editing || page.renderFrameStale || page.viewportAwaitingFrame)
        onTriggered: page.refreshFrame()
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Rectangle {
            Layout.fillWidth: true
            Layout.preferredHeight: page.theme.touchTarget + (page.theme.compactLandscape ? 4 : 12)
            color: page.theme.surfaceColor

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 6
                anchors.rightMargin: 6
                spacing: 4

                BrowserToolButton {
                    symbol: "back"
                    visible: !page.bottomControls
                    Accessible.name: qsTr("Back")
                    enabled: page.canGoBack && !page.loadingPage
                    onClicked: page.stepHistory("back")
                }

                Basic.TextField {
                    id: addressField

                    objectName: "browserAddress"
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    Layout.minimumHeight: page.theme.touchTarget
                    enabled: page.foreground && page.selectedTarget !== null
                    color: page.theme.textColor
                    placeholderTextColor: page.theme.mutedColor
                    leftPadding: 14
                    rightPadding: 12
                    selectByMouse: true
                    maximumLength: 2048
                    placeholderText: qsTr("Enter web address")
                    EnterKey.type: Qt.EnterKeyGo
                    Accessible.name: qsTr("Web address")
                    inputMethodHints: Qt.ImhUrlCharactersOnly | Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                    background: Rectangle {
                        radius: height / 2
                        color: page.theme.backgroundColor
                        border.color: addressField.activeFocus ? page.theme.accentColor : page.theme.borderColor
                    }
                    onActiveFocusChanged: {
                        if (activeFocus) {
                            browserPane.hideEditor()
                            selectAll()
                        } else {
                            cursorPosition = 0
                        }
                    }
                    onTextChanged: {
                        if (!activeFocus)
                            cursorPosition = 0
                    }
                    onAccepted: page.navigate(text, "open")
                    Keys.onEscapePressed: page.restoreAddress()
                }

                BrowserToolButton {
                    symbol: addressField.activeFocus ? "forward" : "reload"
                    visible: addressField.activeFocus || !page.bottomControls
                    focusPolicy: Qt.NoFocus
                    Accessible.name: addressField.activeFocus ? qsTr("Open address") : qsTr("Reload")
                    enabled: addressField.activeFocus ? addressField.text.trim().length > 0 : page.canReload
                    onClicked: {
                        if (addressField.activeFocus)
                            page.navigate(addressField.text, "open")
                        else
                            page.reload()
                    }
                }

                BrowserToolButton {
                    id: menuButton

                    visible: !page.bottomControls || addressField.activeFocus
                    focusPolicy: Qt.NoFocus
                    symbol: addressField.activeFocus ? "close" : "menu"
                    Accessible.name: addressField.activeFocus ? qsTr("Cancel address editing") : qsTr("Browser menu")
                    onClicked: {
                        if (addressField.activeFocus)
                            page.restoreAddress()
                        else
                            browserMenu.popup(menuButton, menuButton.width - browserMenu.width, menuButton.height)
                    }
                }
            }
        }

        ProgressBar {
            Layout.fillWidth: true
            Layout.preferredHeight: 3
            visible: page.loadingPage
            indeterminate: visible
            Accessible.name: qsTr("Loading web page")
        }

        Label {
            Layout.fillWidth: true
            Layout.leftMargin: page.theme.gutter
            Layout.rightMargin: page.theme.gutter
            Layout.topMargin: 4
            Layout.bottomMargin: 4
            visible: text.length > 0
            text: page.recoveryDraft && page.recoveryDraft.notice
                ? [page.message, page.recoveryDraft.notice].filter(Boolean).join("\n")
                : page.message
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        Item {
            id: browserBody

            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true

            RenderedBrowserPane {
                id: browserPane

                anchors.fill: parent
                visible: page.render !== null
                theme: page.theme
                frame: page.render
                focusChangePending: page.editorBlocked
                interactionBlocked: page.renderSessionLost || page.renderFrameStale
                    || page.loadingPage || page.queuedNavigation !== null
                    || page.commandInFlight === "resize" || page.viewportAwaitingFrame
                    || page.queuedRemoteInput.some(entry => ["navigate", "back", "forward", "reload"].includes(entry.command.kind))
                frameRevision: page.frameRevision
                geometryRevision: page.geometryRevision
                sendCommands: commands => page.enqueueCommands(commands)
            }

            DockpipeActionButton {
                anchors.top: parent.top
                anchors.right: parent.right
                anchors.margins: 8
                theme: page.theme
                visible: page.recoveryDraft !== null && page.currentAddress === page.recoveryDraft.address
                    && page.sameTarget(page.selectedTarget, page.recoveryDraft.target)
                enabled: visible && !page.renderSessionLost && !page.editorBlocked
                    && browserPane.editing && browserPane.editorMode === page.recoveryDraft.mode
                    && !browserPane.draftPending && browserPane.draftText.length === 0
                text: qsTr("Restore draft")
                Accessible.description: qsTr("Select the original field before restoring the draft.")
                onClicked: {
                    browserPane.restoreDraft(page.recoveryDraft.text)
                    page.recoveryDraft = null
                }
            }

            ColumnLayout {
                anchors.centerIn: parent
                width: Math.min(parent.width - 2 * page.theme.gutter, 370)
                visible: page.render === null && page.document === null
                spacing: 12

                Label {
                    Layout.fillWidth: true
                    horizontalAlignment: Text.AlignHCenter
                    text: {
                        if (transport.busy)
                            return page.pendingAction === "list" ? qsTr("Finding machines…") : qsTr("Opening page…")
                        return page.selectedTarget ? qsTr("Browse from %1").arg(page.selectedTarget.node) : qsTr("Remote Browser")
                    }
                    elide: Text.ElideRight
                    font.pixelSize: 20
                    font.weight: Font.DemiBold
                    color: page.theme.textColor
                }

                Label {
                    Layout.fillWidth: true
                    visible: !transport.busy
                    horizontalAlignment: Text.AlignHCenter
                    text: page.selectedTarget ? qsTr("Enter a web address to get started.")
                            : page.machines.length > 0 ? qsTr("Choose where the browser runs.")
                            : qsTr("No available machines grant Browser access.")
                    wrapMode: Text.Wrap
                    color: page.theme.mutedColor
                }

                DockpipeActionButton {
                    Layout.alignment: Qt.AlignHCenter
                    theme: page.theme
                    visible: !transport.busy
                    text: {
                        if (page.selectedTarget)
                            return qsTr("Switch machine")
                        return page.machines.length > 0 ? qsTr("Choose a machine") : qsTr("Refresh machines")
                    }
                    onClicked: {
                        if (page.machines.length > 0)
                            machineDialog.open()
                        else
                            page.refreshMachines()
                    }
                }
            }

            ScrollView {
                anchors.fill: parent
                visible: page.document !== null
                contentWidth: availableWidth
                ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

                ColumnLayout {
                    width: Math.max(0, parent.width - 2 * page.theme.gutter)
                    x: page.theme.gutter
                    spacing: 8

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Text and links")
                        color: page.theme.mutedColor
                    }

                    Label {
                        Layout.fillWidth: true
                        text: page.document ? (page.document.title || "") : ""
                        visible: text.length > 0
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: page.theme.textColor
                        font.pointSize: 16
                        font.weight: Font.DemiBold
                        Accessible.role: Accessible.Heading
                    }

                    Label {
                        Layout.fillWidth: true
                        text: page.document ? (page.document.text || qsTr("This document has no preview text.")) : ""
                        textFormat: Text.PlainText
                        wrapMode: Text.Wrap
                        color: page.theme.textColor
                    }

                    Repeater {
                        model: page.document && page.document.links ? page.document.links : []

                        DockpipeActionButton {
                            required property int index
                            required property var modelData

                            objectName: "browserLink-" + index
                            Layout.fillWidth: true
                            theme: page.theme
                            horizontalAlignment: Text.AlignLeft
                            text: modelData.label
                            enabled: !transport.busy
                            Accessible.description: modelData.url
                            onClicked: page.navigate(modelData.url, "open")
                        }
                    }
                }
            }
        }

        Rectangle {
            objectName: "browserBottomControls"
            Layout.fillWidth: true
            Layout.preferredHeight: page.theme.touchTarget + 4
            visible: page.bottomControls && !Qt.inputMethod.visible && !addressField.activeFocus
            color: page.theme.surfaceColor

            Rectangle {
                anchors.top: parent.top
                width: parent.width
                height: 1
                color: page.theme.borderColor
            }

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 6
                anchors.rightMargin: 6
                spacing: 0

                BrowserToolButton {
                    objectName: "browserBack"
                    Layout.fillWidth: true
                    symbol: "back"
                    Accessible.name: qsTr("Back")
                    enabled: page.canGoBack && !page.loadingPage
                    onClicked: page.stepHistory("back")
                }

                BrowserToolButton {
                    objectName: "browserForward"
                    Layout.fillWidth: true
                    symbol: "forward"
                    Accessible.name: qsTr("Forward")
                    enabled: page.canGoForward && !page.loadingPage
                    onClicked: page.stepHistory("forward")
                }

                BrowserToolButton {
                    Layout.fillWidth: true
                    symbol: "reload"
                    Accessible.name: qsTr("Reload")
                    enabled: page.canReload
                    onClicked: page.reload()
                }

                BrowserToolButton {
                    id: pageActions

                    objectName: "browserPageActions"
                    Layout.fillWidth: true
                    symbol: "menu"
                    Accessible.name: qsTr("Page actions")
                    onClicked: browserMenu.popup(pageActions, pageActions.width - browserMenu.width, -browserMenu.height)
                }
            }
        }
    }

    TextEdit {
        id: addressClipboard

        visible: false
        textFormat: TextEdit.PlainText
        text: page.currentAddress
    }

    Menu {
        id: browserMenu

        width: Math.min(page.width - 12, 280)
        palette.window: page.theme.surfaceColor
        palette.windowText: page.theme.textColor
        palette.text: page.theme.textColor

        MenuItem {
            implicitHeight: page.theme.touchTarget
            text: qsTr("Copy page link")
            enabled: page.currentAddress.length > 0
            onTriggered: {
                addressClipboard.selectAll()
                addressClipboard.copy()
                addressClipboard.deselect()
            }
        }

        MenuItem {
            implicitHeight: page.theme.touchTarget
            text: qsTr("Forward")
            visible: !page.bottomControls
            height: visible ? implicitHeight : 0
            enabled: page.canGoForward && !page.loadingPage
            onTriggered: page.stepHistory("forward")
        }

        MenuItem {
            implicitHeight: page.theme.touchTarget
            text: qsTr("Show page keyboard")
            enabled: page.render !== null && !browserPane.interactionBlocked && !transport.busy
            onTriggered: browserPane.showEditor("password")
        }

        MenuItem {
            implicitHeight: page.theme.touchTarget
            text: page.selectedTarget ? qsTr("Browse from %1…").arg(page.selectedTarget.node) : qsTr("Choose a machine…")
            onTriggered: page.chooseMachine()
        }

        MenuItem {
            implicitHeight: page.theme.touchTarget
            text: qsTr("Refresh machines")
            onTriggered: page.refreshMachines()
        }
    }

    component BrowserToolButton: Basic.ToolButton {
        id: browserTool

        required property string symbol

        Layout.preferredWidth: page.theme.touchTarget
        Layout.preferredHeight: page.theme.touchTarget
        onSymbolChanged: toolIcon.requestPaint()
        onEnabledChanged: toolIcon.requestPaint()

        background: Rectangle {
            radius: 8
            color: browserTool.down ? page.theme.selectionColor : "transparent"
            border.color: browserTool.activeFocus ? page.theme.accentColor : "transparent"
        }

        contentItem: Item {
            Canvas {
                id: toolIcon

                anchors.centerIn: parent
                width: 22
                height: 22
                onPaint: {
                    const drawing = getContext("2d")
                    drawing.clearRect(0, 0, width, height)
                    drawing.strokeStyle = browserTool.enabled ? page.theme.textColor : page.theme.disabledColor
                    drawing.fillStyle = drawing.strokeStyle
                    drawing.lineWidth = 2
                    drawing.lineCap = "round"
                    drawing.lineJoin = "round"

                    if (browserTool.symbol === "menu") {
                        for (const y of [5, 11, 17]) {
                            drawing.beginPath()
                            drawing.arc(11, y, 1.5, 0, 2 * Math.PI)
                            drawing.fill()
                        }
                        return
                    }

                    drawing.beginPath()
                    if (browserTool.symbol === "close") {
                        drawing.moveTo(6, 6)
                        drawing.lineTo(16, 16)
                        drawing.moveTo(16, 6)
                        drawing.lineTo(6, 16)
                    } else if (browserTool.symbol === "reload") {
                        drawing.arc(11, 11, 6, 0, 1.75 * Math.PI)
                        drawing.moveTo(17, 4)
                        drawing.lineTo(17, 8)
                        drawing.lineTo(13, 8)
                    } else {
                        const left = browserTool.symbol === "back"
                        const tip = left ? 4 : 18
                        const end = left ? 18 : 4
                        const tail = left ? 10 : 12
                        drawing.moveTo(end, 11)
                        drawing.lineTo(tip, 11)
                        drawing.moveTo(tail, 5)
                        drawing.lineTo(tip, 11)
                        drawing.lineTo(tail, 17)
                    }
                    drawing.stroke()
                }
            }
        }
    }

    Dialog {
        id: machineDialog

        anchors.centerIn: Overlay.overlay
        width: Math.min(page.width - 24, 420)
        height: Math.min(Math.max(120, page.height - 16), implicitHeight)
        title: qsTr("Browser machine")
        modal: true
        palette.window: page.theme.surfaceColor
        palette.windowText: page.theme.textColor

        background: Rectangle {
            radius: 12
            color: page.theme.surfaceColor
            border.color: page.theme.borderColor
        }

        footer: Item {
            implicitHeight: page.theme.touchTarget + 16

            DockpipeActionButton {
                anchors.right: parent.right
                anchors.rightMargin: 12
                anchors.verticalCenter: parent.verticalCenter
                theme: page.theme
                text: qsTr("Close")
                onClicked: machineDialog.close()
            }
        }

        contentItem: ListView {
            id: machineList

            implicitHeight: Math.max(page.theme.touchTarget, contentHeight)
            clip: true
            model: page.machines

            delegate: DockpipeActionButton {
                required property int index
                required property var modelData

                width: ListView.view.width
                theme: page.theme
                horizontalAlignment: Text.AlignLeft
                selected: index === page.machineIndex
                enabled: !transport.busy
                text: modelData.node
                onClicked: {
                    if (index !== page.machineIndex) {
                        page.machineIndex = index
                        page.clearDocument()
                        page.message = ""
                    }
                    machineDialog.close()
                }
            }
        }
    }
}
