import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: page

    signal enrollRequested()

    required property var theme
    required property bool active
    required property bool signedIn

    property bool history: false
    property var choices: []
    property var runs: []
    property var selected: null
    property var run: null
    property var unconfirmedRuns: ({})
    property string action: ""
    property var requestedRunTarget: null
    property string requestedRunProfile
    property var cancelIntent: null
    property string message: ""
    property int missedUpdates: 0
    property bool refreshPending: false

    readonly property bool refreshAvailable: !transport.busy
    readonly property bool submitting: transport.busy && (action === "run" || action === "retry")
    readonly property string detailTitle: selected ? selected.profile || selected.id : ""
    readonly property bool viewingDetails: selected !== null || run !== null
    readonly property bool runPending: run !== null
        && (run.status === "" || run.status === "queued" || run.status === "running")
    readonly property bool originalRunTargetCurrent: run !== null && Boolean(run.retryTarget) && selected !== null
        && Boolean(selected.target) && selected.target.node === run.retryTarget.node
        && selected.target.fingerprint === run.retryTarget.fingerprint
        && selected.target.generation === run.retryTarget.generation

    Connections {
        target: page.theme
        function onMachineContextChanged() {
            if (page.selected && !page.run && !page.theme.matchesMachine(page.selected.target, page.theme.machineContext))
                page.showList(false)
        }
    }

    function request(intent) {
        if (!signedIn || transport.busy)
            return

        action = intent.action
        if (action === "run" || action === "retry") {
            requestedRunTarget = intent.target
            requestedRunProfile = intent.profile
        }
        transport.requestWorkflow(intent)
    }

    function refresh() {
        if (run !== null)
            request({ action: "status", id: run.id, machine: run.machine })
        else
            request({ action: history ? "history" : "catalog" })
    }

    function refreshManually() {
        missedUpdates = 0
        refresh()
    }

    function sendConfirmedCancel() {
        if (!signedIn || !cancelIntent || transport.busy)
            return

        const intent = cancelIntent
        cancelIntent = null
        if (run && run.id === intent.id && run.machine === intent.machine && (!runPending || run.cancelRequested))
            return

        request(intent)
    }

    function workflowKey(choice) {
        const target = choice.target
        return JSON.stringify([target.node, target.fingerprint, choice.profile])
    }

    function restoreListPosition(entry, showHistory, requestFocus) {
        if (!active || history !== showHistory || !workflowList.visible || (!requestFocus && !workflowList.activeFocus))
            return

        if (entry) {
            const index = workflowList.model.findIndex(function(candidate) {
                return showHistory ? candidate.id === entry.id && candidate.machine === entry.machine
                                   : page.workflowKey(candidate) === page.workflowKey(entry)
            })
            if (index >= 0) {
                workflowList.currentIndex = index
                workflowList.positionViewAtIndex(index, ListView.Contain)
            }
        }

        if (requestFocus)
            workflowList.forceActiveFocus(Qt.BacktabFocusReason)
    }

    function replaceListEntries(entries, showHistory) {
        const entry = history === showHistory && workflowList.activeFocus && workflowList.currentItem
            ? workflowList.currentItem.modelData : null
        if (showHistory)
            runs = entries
        else
            choices = entries

        if (entry)
            Qt.callLater(page.restoreListPosition, entry, showHistory, false)
    }

    function showList(showHistory, restoreFocus) {
        const openedChoice = selected
        selected = null
        run = null
        history = showHistory
        message = ""
        missedUpdates = 0
        refresh()

        if (restoreFocus)
            Qt.callLater(page.restoreListPosition, openedChoice, showHistory, true)
    }

    function refreshWhenReady() {
        if (!refreshPending || !active || !signedIn || transport.busy)
            return

        refreshPending = false
        refresh()
    }

    onActiveChanged: {
        if (!active)
            bindingDialog.close()
        refreshPending = active
        refreshWhenReady()
    }

    onSignedInChanged: {
        if (!signedIn) {
            cancelIntent = null
            confirmCancel.close()
            bindingDialog.close()
            choices = []
            runs = []
            unconfirmedRuns = ({})
            selected = null
            run = null
            history = false
            message = ""
            missedUpdates = 0
            transport.reset()
        } else if (active) {
            refreshPending = true
            refreshWhenReady()
        }
    }

    ResourceViewClient {
        id: transport

        onChanged: {
            if (!transport.busy && page.refreshPending)
                Qt.callLater(page.refreshWhenReady)
        }

        onCompleted: {
            if (!page.signedIn)
                return

            const reply = transport.result
            page.message = reply.message || ""
            switch (page.action) {
            case "binding-review":
                if (page.active && reply.device) {
                    bindingDialog.review = reply.review || null
                    bindingDialog.device = reply.device
                    bindingDialog.signingKey = reply.signingKey || ""
                    bindingDialog.digest = reply.digest || ""
                    bindingDialog.open()
                }
                break
            case "binding-approve":
            case "binding-deny":
                if (!reply.message)
                    page.message = qsTr("Decision recorded. Check the desktop for the execution result.")
                break
            case "catalog":
                page.replaceListEntries(reply.choices || [], false)
                if (page.selected && !page.run && !reply.message) {
                    const previous = page.selected
                    page.selected = page.choices.find(choice => choice.profile === previous.profile
                        && choice.target.node === previous.target.node
                        && choice.target.fingerprint === previous.target.fingerprint) || null
                    if (!page.selected)
                        page.message = qsTr("This workflow is no longer available.")
                }
                break
            case "history":
                page.replaceListEntries(reply.history || [], true)
                break
            case "run":
            case "retry":
                if (reply.run && reply.run.id) {
                    page.run = reply.run
                    if (page.selected && page.selected.target) {
                        const key = page.workflowKey(page.selected)
                        if (!reply.run.status) {
                            reply.run.retryTarget = page.requestedRunTarget
                            reply.run.retryProfile = page.requestedRunProfile
                            page.unconfirmedRuns[key] = reply.run
                        } else {
                            delete page.unconfirmedRuns[key]
                            page.missedUpdates = 0
                        }
                    }
                }
                break
            case "status":
            case "cancel":
                if (page.run && reply.run && reply.run.id === page.run.id && reply.run.machine === page.run.machine) {
                    const update = reply.run.logObserved ? reply.run : Object.assign({}, reply.run, {
                        log: page.run.log || "",
                        truncated: Boolean(page.run.truncated)
                    })
                    page.run = update
                    if (update.status && page.selected && page.selected.target) {
                        const key = page.workflowKey(page.selected)
                        const pending = page.unconfirmedRuns[key]
                        if (pending && pending.id === update.id)
                            delete page.unconfirmedRuns[key]
                    }
                    page.missedUpdates = 0
                } else {
                    page.missedUpdates += 1
                }
                break
            }
            page.sendConfirmedCancel()
        }
    }

    Timer {
        interval: 2000
        repeat: true
        running: page.active && page.signedIn && page.runPending && page.missedUpdates < 10
        onTriggered: page.refresh()
    }

    ColumnLayout {
        width: Math.max(0, Math.min(720, parent.width - 2 * page.theme.gutter))
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: page.theme.gutter
        anchors.bottomMargin: page.theme.gutter
        spacing: page.theme.pageSpacing

        WorkflowButton {
            objectName: "reviewWorkflowBindings"
            Layout.fillWidth: true
            visible: !page.viewingDetails && page.signedIn
            enabled: page.refreshAvailable
            text: qsTr("Review secret access…")
            onClicked: page.request({ action: "binding-review" })
        }

        TabBar {
            id: workflowTabs

            Layout.fillWidth: true
            visible: !page.viewingDetails && !page.theme.useBottomTools
            currentIndex: page.history ? 1 : 0

            background: Rectangle {
                color: page.theme.backgroundColor

                Rectangle {
                    anchors.bottom: parent.bottom
                    width: parent.width
                    height: 1
                    color: page.theme.borderColor
                }
            }

            WorkflowTab {
                text: qsTr("Catalog")
                onClicked: page.showList(false)
            }

            WorkflowTab {
                objectName: "workflowHistory"
                text: qsTr("Activity")
                onClicked: page.showList(true)
            }
        }

        WorkflowText {
            visible: text.length > 0
            text: page.message || (transport.busy && !page.viewingDetails ? qsTr("Loading…") : "")
            onTextChanged: {
                if (page.active && page.message && typeof Accessible.announce === "function")
                    Accessible.announce(text)
            }
        }

        WorkflowText {
            visible: !page.viewingDetails && !transport.busy && !page.message
                && workflowList.count === 0
            text: page.history ? qsTr("No recent workflow runs from this device.")
                : page.theme.machineContext ? qsTr("No workflows are available on this machine.")
                : qsTr("No available machines offer a workflow you can run.")
        }

        ListView {
            id: workflowList

            objectName: "workflowList"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: !page.viewingDetails
            clip: true
            spacing: 0
            keyNavigationEnabled: true
            model: page.history ? page.runs : page.choices.filter(entry => page.theme.matchesMachine(entry.target, page.theme.machineContext))
            ScrollBar.vertical: ScrollBar {}

            delegate: ItemDelegate {
                id: row

                required property var modelData

                width: workflowList.width
                enabled: !transport.busy
                implicitHeight: Math.max(page.theme.touchTarget, contentItem.implicitHeight + 2 * padding)
                padding: 12
                text: modelData.profile || modelData.id
                Accessible.selected: ListView.isCurrentItem
                Accessible.description: page.history
                    ? qsTr("%1 on %2").arg(page.theme.workflowStatus(modelData.status)).arg(modelData.machine)
                    : qsTr("Run on %1").arg(modelData.target.node)
                onClicked: {
                    page.selected = modelData
                    page.message = ""
                    page.missedUpdates = 0
                    page.run = page.history ? modelData : page.unconfirmedRuns[page.workflowKey(modelData)] || null
                    if (page.run)
                        page.refresh()

                    Qt.callLater(function() {
                        if (page.active && detail.visible)
                            detail.forceActiveFocus(Qt.TabFocusReason)
                    })
                }

                background: Rectangle {
                    color: row.down ? page.theme.selectionColor : "transparent"
                    border.width: row.visualFocus ? 1 : 0
                    border.color: page.theme.accentColor

                    Rectangle {
                        anchors.bottom: parent.bottom
                        width: parent.width
                        height: 1
                        color: page.theme.borderColor
                    }
                }

                contentItem: RowLayout {
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 3

                        WorkflowText {
                            text: row.text
                            color: page.theme.textColor
                            font.weight: Font.Medium
                        }

                        WorkflowText {
                            text: page.history ? row.modelData.machine : row.Accessible.description
                            font.pointSize: page.theme.supportingSize
                        }
                    }

                    Label {
                        Layout.maximumWidth: workflowList.width * 0.35
                        visible: page.history
                        text: page.history ? page.theme.workflowStatus(row.modelData.status) : ""
                        elide: Text.ElideRight
                        color: row.modelData.status === "success" ? page.theme.onlineColor : page.theme.textColor
                        padding: 6
                        Accessible.ignored: true

                        background: Rectangle {
                            radius: 5
                            color: page.theme.backgroundColor
                        }
                    }

                    Label {
                        text: "›"
                        color: page.theme.mutedColor
                        Accessible.ignored: true
                    }
                }
            }
        }

        ScrollView {
            id: detail

            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.viewingDetails
            contentWidth: availableWidth
            clip: true
            Accessible.role: Accessible.Pane
            Accessible.name: page.detailTitle

            ColumnLayout {
                width: detail.availableWidth
                spacing: 12

                WorkflowText {
                    visible: page.selected !== null && page.run === null
                    text: page.selected && page.selected.target ? qsTr("Run on %1").arg(page.selected.target.node) : ""
                    color: page.theme.textColor
                    font.weight: Font.DemiBold
                }

                WorkflowText {
                    visible: page.run !== null
                    text: page.run ? page.run.status ? page.theme.workflowStatus(page.run.status)
                        : qsTr("Submission unconfirmed") : ""
                    color: page.run && page.run.status === "success" ? page.theme.onlineColor : page.theme.textColor
                    font.pixelSize: 21
                    font.weight: Font.DemiBold
                }

                WorkflowText {
                    visible: page.run !== null
                    text: page.run ? page.run.machine : ""
                }

                WorkflowText {
                    visible: page.run !== null && Boolean(page.run.log)
                    text: qsTr("Output")
                    font.weight: Font.DemiBold
                    Accessible.role: Accessible.Heading
                }

                WorkflowText {
                    visible: page.run !== null && (!page.run.status || (page.runPending && Boolean(page.run.cancelRequested)))
                    text: page.run && page.run.cancelRequested ? qsTr("Cancellation requested")
                        : page.run ? qsTr("Run ID %1").arg(page.run.id) : ""
                }

                WorkflowText {
                    visible: page.run !== null && Boolean(page.run.truncated)
                    text: qsTr("Only part of the run log is shown.")
                }

                WorkflowText {
                    visible: text.length > 0
                    text: page.run && page.run.log ? page.run.log : ""
                    font: logTypography.editorFont
                    color: page.theme.textColor
                    padding: 12
                    Accessible.name: qsTr("Workflow log")

                    MobileCodeDocument { id: logTypography }

                    background: Rectangle {
                        radius: 8
                        color: page.theme.surfaceColor
                        border.color: page.theme.borderColor
                    }
                }
            }
        }

        WorkflowButton {
            objectName: "runInstalledWorkflow"
            Layout.fillWidth: true
            visible: page.selected !== null && page.run === null
            enabled: page.refreshAvailable
            highlighted: true
            text: transport.busy ? qsTr("Submitting…") : qsTr("Run workflow")
            onClicked: page.request({ action: "run", profile: page.selected.profile, target: page.selected.target })
        }

        WorkflowButton {
            Layout.fillWidth: true
            visible: page.run !== null && !page.run.status && Boolean(page.run.retryTarget)
            enabled: page.refreshAvailable
            text: page.originalRunTargetCurrent ? qsTr("Retry original workflow") : qsTr("Check original workflow")
            onClicked: page.request({ action: "retry", id: page.run.id, target: page.run.retryTarget,
                                     profile: page.run.retryProfile })
        }

        WorkflowButton {
            Layout.fillWidth: true
            visible: page.runPending && page.run.status !== "" && !page.run.cancelRequested
            enabled: !page.cancelIntent && (!transport.busy || page.action === "status")
            text: qsTr("Cancel run…")
            onClicked: {
                confirmCancel.intent = { action: "cancel", id: page.run.id, machine: page.run.machine }
                confirmCancel.open()
            }
        }
    }

    BindingReviewDialog {
        id: bindingDialog

        onEnrollRequested: page.enrollRequested()

        theme: page.theme
        available: page.active && page.signedIn && page.refreshAvailable
        onDecided: function(action, digest) {
            page.request({ action: action, id: digest })
        }
    }

    Dialog {
        id: confirmCancel

        anchors.centerIn: parent
        modal: true
        width: Math.min(360, parent.width - 2 * page.theme.gutter)
        title: qsTr("Cancel this workflow run?")
        standardButtons: Dialog.Yes | Dialog.No
        property var intent: null
        onAccepted: {
            if (page.signedIn && page.runPending && intent
                    && intent.id === page.run.id && intent.machine === page.run.machine) {
                page.cancelIntent = intent
                page.sendConfirmedCancel()
            }
        }
        onClosed: intent = null
    }

    component WorkflowTab: DockpipeSectionTab {
        theme: page.theme
        enabled: page.refreshAvailable
    }

    component WorkflowText: Label {
        Layout.fillWidth: true
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        color: page.theme.mutedColor
    }

    component WorkflowButton: DockpipeActionButton {
        theme: page.theme
    }
}
