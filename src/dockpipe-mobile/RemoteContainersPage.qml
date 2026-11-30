import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Basic as Basic
import QtQuick.Layouts

Item {
    id: page

    required property var theme
    required property bool active
    required property bool signedIn
    required property var machineContext

    property var machines: []
    property var machine: null
    property var inventory: null
    property var inventoryTarget: null
    property var snapshotTarget: null
    property var selected: null
    property var confirmedAction: null
    property string category: "container"
    property string detailTab: "inspect"
    property string selectedShell: "/bin/sh"
    property string stateFilter: ""
    property string message
    property string catalogNotice
    property string detailText
    property string detailError
    property var controlFailure: null
    property var submittedControlTarget: null
    property bool needsRefresh: false
    property bool needsDetail: false
    property bool snapshotPending: false
    property bool controlsAwaitingSnapshot: false
    property bool controlCompleted: false
    property bool snapshotAfterControl: false
    property bool leaveAfterShell: false
    property string terminalCleanupWarning

    readonly property bool showingDetail: selected !== null
    readonly property bool locked: mutation.busy || shellPane.locked
    readonly property bool controlBusy: mutation.busy
    readonly property bool canRefresh: active && !locked && !catalog.busy && !snapshot.busy
    readonly property bool featureReady: machine !== null && Boolean(machine.target.generation)
    onFeatureReadyChanged: {
        if (!featureReady) {
            details.reset()
            detailText = ""
            detailTab = "inspect"
        }
    }
    readonly property bool selectedContainer: showingDetail && selected.kind === "container"
    readonly property bool selectedContainerObserved: selectedContainer && inventory !== null && machine !== null
        && sameTarget(inventoryTarget, machine.target)
        && (inventory.containers || []).some(entry => entry.ID === selected.id)
    readonly property string controlError: machine && controlFailure && sameTarget(machine.target, controlFailure.target)
        ? controlFailure.message : ""
    readonly property bool canControl: featureReady && selectedContainer && Boolean(machine.docker_control)
        && (!machine.scoped_container_controls || machine.scoped_container_controls.includes(selected.id))
        && /^[a-f0-9]{64}$/.test(selected.id)
    readonly property bool canUseControls: canControl && selectedContainerObserved && !locked && !controlsAwaitingSnapshot
    readonly property bool canExec: selectedContainer && selected.state === "running" && featureReady
        && Boolean(machine.epoch) && (/^[a-f0-9]{64}$/.test(selected.id))
        && ((machine.scoped_terminal_containers || []).length > 0
            ? machine.scoped_terminal_containers.includes(selected.id) : machine.docker_exec)
    readonly property var resources: objectsFor(category, inventory).filter(resource => {
        const query = inventorySearch.text.trim().toLowerCase()
        const matchesQuery = !query || [resource.name, resource.description, resource.ports].some(
            value => value && value.toLowerCase().includes(query))
        const matchesState = category !== "container" || !stateFilter
            || (stateFilter === "stopped" ? ["created", "exited", "dead"].includes(resource.state)
                                         : resource.state === stateFilter)
        return matchesQuery && matchesState
    })
    readonly property var related: relatedResources()

    function sameTarget(first, second) {
        return first && second && first.node === second.node && first.fingerprint === second.fingerprint
            && first.generation === second.generation
    }

    function objectsFor(kind, data) {
        if (!data)
            return []
        if (kind === "network") {
            return (data.networks || []).map(entry => ({
                kind: kind, id: entry.ID, name: entry.Name || entry.ID,
                description: [entry.Driver, entry.Scope].filter(Boolean).join(" · ")
            }))
        }
        if (kind === "volume") {
            return (data.volumes || []).map(entry => ({
                kind: kind, id: entry.Name, name: entry.Name, description: entry.Driver
            }))
        }
        return (data.containers || []).map(entry => ({
            kind: kind, id: entry.ID, name: entry.Names || entry.ID,
            description: entry.Image, state: entry.State, status: entry.Status, ports: entry.Ports
        }))
    }

    function relatedResources() {
        if (!inventory || !selected)
            return []

        const topology = inventory.topology || []
        const networks = objectsFor("network", inventory)
        const volumes = objectsFor("volume", inventory)
        if (selected.kind === "container") {
            const container = topology.find(entry => entry.Id === selected.id)
            if (!container)
                return []
            const attachedNetworks = container.Networks || {}
            const attachedVolumes = container.Mounts || []
            return networks.filter(network => Object.prototype.hasOwnProperty.call(attachedNetworks, network.name))
                .concat(volumes.filter(volume => attachedVolumes.some(mount => mount.Type === "volume" && mount.Name === volume.name)))
        }

        const attachedContainers = topology.filter(entry => selected.kind === "network"
            ? Object.prototype.hasOwnProperty.call(entry.Networks || {}, selected.name)
            : (entry.Mounts || []).some(mount => mount.Type === "volume" && mount.Name === selected.name))
        return objectsFor("container", inventory).filter(container => attachedContainers.some(entry => entry.Id === container.id))
    }

    function resetInventory() {
        snapshotPending = false
        snapshot.reset()
        catalog.reset()
        clearDetail()
        machines = []
        machine = null
        inventory = null
        inventoryTarget = null
        snapshotTarget = null
        message = ""
        catalogNotice = ""
        controlFailure = null
        submittedControlTarget = null
        controlsAwaitingSnapshot = false
        controlCompleted = false
        snapshotAfterControl = false
        needsRefresh = signedIn && active
        requestCatalog()
    }

    function requestCatalog() {
        if (!needsRefresh || !active || !signedIn || catalog.busy || locked)
            return

        needsRefresh = false
        catalog.request({ view: "containers", catalog: true })
    }

    function refresh() {
        if (!canRefresh)
            return

        needsRefresh = true
        requestCatalog()
    }

    function loadSnapshot() {
        if (!active || !machine)
            return

        if (snapshot.busy) {
            snapshotPending = true
            snapshot.reset()
            return
        }

        snapshotPending = false
        snapshotAfterControl = controlsAwaitingSnapshot && controlCompleted
        snapshotTarget = machine.target
        snapshot.request({ view: "containers", target: snapshotTarget })
    }

    function openDetail(resource) {
        if (locked)
            return

        selected = resource
        showDetail("inspect")
    }

    function showDetail(tab) {
        if (locked || !selected)
            return

        detailTab = tab
        detailText = ""
        detailError = ""
        needsDetail = true
        details.reset()
        fetchDetail()
    }

    function fetchDetail() {
        if (!needsDetail || !active || !selected || !featureReady || details.busy || detailTab === "terminal")
            return

        needsDetail = false
        details.request({ view: "container-detail", action: detailTab,
                          kind: selected.kind, path: selected.id, target: machine.target })
    }

    function closeDetail() {
        if (!locked)
            clearDetail()
    }

    function clearDetail() {
        selected = null
        detailTab = "inspect"
        detailText = ""
        detailError = ""
        needsDetail = false
        details.reset()
    }

    function back() {
        if (shellPane.locked) {
            leaveAfterShell = true
            terminalCleanupWarning = ""
            shellPane.closeTerminal()
        } else {
            closeDetail()
        }
    }

    onLockedChanged: {
        if (!locked && leaveAfterShell) {
            leaveAfterShell = false
            closeDetail()
        }
        if (!locked)
            requestCatalog()
    }

    function confirmAction(action) {
        if (!controlActionAvailable(action))
            return

        confirmedAction = { action: action, target: machine.target, kind: selected.kind,
                            path: selected.id, name: selected.name, state: selected.state }
        if (controlFailure && sameTarget(controlFailure.target, machine.target))
            controlFailure = null
        confirmControl.open()
    }

    function controlActionAvailable(action) {
        if (!canUseControls)
            return false

        if (action === "start")
            return selected.state !== "running"
        return (action === "stop" || action === "restart") && selected.state === "running"
    }

    onActiveChanged: {
        if (active) {
            if (!locked || !machine)
                resetInventory()
        } else {
            confirmControl.close()
            confirmedAction = null
            details.reset()
        }
    }
    onSignedInChanged: {
        if (!signedIn) {
            mutation.reset()
            leaveAfterShell = false
            terminalCleanupWarning = ""
            confirmedAction = null
            confirmControl.close()
            resetInventory()
        }
    }
    onMachineContextChanged: {
        if (active && !locked)
            resetInventory()
    }

    ResourceViewClient {
        id: catalog
        onChanged: {
            if (!busy && page.needsRefresh)
                Qt.callLater(page.requestCatalog)
        }
        onCompleted: {
            if (!page.active)
                return

            const previous = page.machine ? page.machine.target : null
            page.machines = result.targets || []
            const preferred = page.machineContext || previous
            page.machine = preferred ? page.machines.find(entry => page.theme.matchesMachine(entry.target, preferred)) || null
                : page.machines.length === 1 ? page.machines[0] : null
            page.message = result.message || ""
            page.catalogNotice = result.notice || ""
            if (page.machine) {
                page.loadSnapshot()
                if (page.selected && page.featureReady)
                    page.showDetail(page.detailTab)
            } else {
                page.inventory = null
                page.clearDetail()
                if (!page.message && page.machineContext)
                    page.message = qsTr("This machine does not grant container access.")
            }
        }
    }

    ResourceViewClient {
        id: snapshot
        onChanged: {
            if (!busy && page.snapshotPending)
                Qt.callLater(page.loadSnapshot)
        }
        onCompleted: {
            if (!page.active || !page.machine || !page.sameTarget(page.machine.target, page.snapshotTarget))
                return

            page.inventory = result.docker || null
            page.inventoryTarget = page.inventory ? page.snapshotTarget : null
            const followsControl = page.snapshotAfterControl
            page.snapshotAfterControl = false
            page.message = result.message || result.text || ""
            if (!page.inventory)
                return

            const current = page.selected
                ? page.objectsFor(page.selected.kind, page.inventory).find(entry => entry.id === page.selected.id)
                : null
            if (current)
                page.selected = current
            else if (page.selected && !page.inventory.truncated)
                page.clearDetail()

            if (followsControl && (current || !page.inventory.truncated)) {
                page.controlsAwaitingSnapshot = false
                page.controlCompleted = false
            }
        }
    }

    ResourceViewClient {
        id: details
        onChanged: {
            if (!busy && page.needsDetail)
                Qt.callLater(page.fetchDetail)
        }
        onCompleted: {
            page.detailText = result.text || ""
            page.detailError = result.message || ""
        }
    }

    ResourceViewClient {
        id: mutation
        onCompleted: {
            if (!page.signedIn)
                return

            const target = page.submittedControlTarget
            page.submittedControlTarget = null
            if (target && result.message)
                page.controlFailure = { target: target, message: result.message }
            page.controlCompleted = true
            if (page.active) {
                page.loadSnapshot()
                if (!result.message)
                    page.showDetail("inspect")
            }
        }
    }

    Dialog {
        id: confirmControl
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(400, parent.width - 2 * page.theme.gutter)
        modal: true
        title: page.confirmedAction ? page.actionLabel(page.confirmedAction.action) : ""
        standardButtons: Dialog.Ok | Dialog.Cancel
        onAccepted: {
            const intent = page.confirmedAction
            page.confirmedAction = null
            if (intent && page.controlActionAvailable(intent.action)
                    && intent.path === page.selected.id && intent.state === page.selected.state
                    && page.sameTarget(intent.target, page.machine.target)) {
                page.controlsAwaitingSnapshot = true
                page.controlCompleted = false
                page.submittedControlTarget = intent.target
                mutation.request({ view: "container-control", action: intent.action, kind: intent.kind,
                                   path: intent.path, target: intent.target })
            } else if (intent) {
                page.controlFailure = { target: intent.target,
                    message: qsTr("The container changed. Review its current state before trying again.") }
            }
        }
        onRejected: page.confirmedAction = null

        Label {
            width: parent.width
            text: page.confirmedAction ? qsTr("%1 on %2").arg(page.confirmedAction.name).arg(page.confirmedAction.target.node) : ""
            textFormat: Text.PlainText
            wrapMode: Text.WrapAnywhere
        }
    }

    function actionLabel(action) {
        switch (action) {
        case "start": return qsTr("Start")
        case "stop": return qsTr("Stop")
        case "restart": return qsTr("Restart")
        default: return ""
        }
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: page.theme.gutter
        spacing: 8

        DockpipeTargetPicker {
            Layout.fillWidth: true
            visible: !page.machineContext && !page.showingDetail && (count > 1 || !page.machine)
            theme: page.theme
            contextLabel: qsTr("Machine")
            model: page.machines.map(entry => entry.target.node)
            currentIndex: page.machine ? page.machines.indexOf(page.machine) : -1
            displayText: currentIndex < 0 ? qsTr("Choose machine") : currentText
            enabled: page.canRefresh && count > 0
            onActivated: index => {
                page.closeDetail()
                page.inventory = null
                page.message = ""
                page.machine = page.machines[index]
                page.loadSnapshot()
            }
        }

        Label {
            Layout.fillWidth: true
            visible: text.length > 0
            text: mutation.busy ? qsTr("Waiting for the Docker operation…")
                : page.controlError || page.message || page.catalogNotice
                    || (!page.inventory && (catalog.busy || snapshot.busy) ? qsTr("Loading Docker inventory…") : "")
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        Label {
            Layout.fillWidth: true
            visible: !page.showingDetail && text.length > 0
            text: page.terminalCleanupWarning
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: 0
            visible: !page.showingDetail && !shellPane.locked && !page.theme.useBottomTools

            Repeater {
                model: [{key: "container", title: qsTr("Containers")}, {key: "network", title: qsTr("Networks")},
                        {key: "volume", title: qsTr("Volumes")}]

                ContainerTab {
                    required property var modelData
                    Layout.fillWidth: true
                    Layout.minimumWidth: 48
                    text: modelData.title
                    selected: page.category === modelData.key
                    onClicked: page.category = modelData.key
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            visible: !page.showingDetail && !shellPane.locked && page.inventory !== null

            TextField {
                id: inventorySearch
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.minimumHeight: page.theme.touchTarget
                placeholderText: qsTr("Filter by name")
                Accessible.name: placeholderText
                EnterKey.type: Qt.EnterKeyDone
                onAccepted: {
                    focus = false
                    Qt.inputMethod.hide()
                }
                inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
            }

            DockpipeTargetPicker {
                visible: page.category === "container"
                theme: page.theme
                contextLabel: qsTr("Status")
                model: [qsTr("All"), qsTr("Running"), qsTr("Stopped"), qsTr("Paused"), qsTr("Restarting")]
                onActivated: index => page.stateFilter = ["", "running", "stopped", "paused", "restarting"][index]
            }
        }

        Label {
            Layout.fillWidth: true
            visible: !page.showingDetail && !shellPane.locked && page.inventory !== null && page.resources.length === 0
            text: inventorySearch.text.trim() || (page.category === "container" && page.stateFilter)
                ? qsTr("No resources match your filters.") : qsTr("No resources in this view.")
            color: page.theme.mutedColor
        }

        ListView {
            id: inventoryList
            objectName: "dockerInventory"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: !page.showingDetail && !shellPane.locked
            clip: true
            model: page.resources
            ScrollBar.vertical: ScrollBar {}

            delegate: ItemDelegate {
                id: resourceRow
                required property var modelData
                width: inventoryList.width
                enabled: !page.locked
                implicitHeight: Math.max(page.theme.touchTarget, implicitContentHeight + 20)
                text: modelData.name
                Accessible.name: modelData.name
                Accessible.description: modelData.status || modelData.description || ""
                onClicked: page.openDetail(modelData)

                contentItem: RowLayout {
                    ColumnLayout {
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: 3

                        Label {
                            Layout.fillWidth: true
                            text: resourceRow.modelData.name
                            textFormat: Text.PlainText
                            elide: Text.ElideMiddle
                            font.weight: Font.Medium
                            color: page.theme.textColor
                        }

                        Label {
                            Layout.fillWidth: true
                            text: resourceRow.modelData.description || ""
                            textFormat: Text.PlainText
                            elide: Text.ElideMiddle
                            color: page.theme.mutedColor
                            font.pointSize: page.theme.supportingSize
                        }
                    }

                    Label {
                        visible: resourceRow.modelData.kind === "container"
                        text: resourceRow.modelData.state || ""
                        textFormat: Text.PlainText
                        color: text === "running" ? page.theme.onlineColor : page.theme.mutedColor
                        font.pixelSize: 12
                    }

                    Label {
                        text: "›"
                        color: page.theme.mutedColor
                        Accessible.ignored: true
                    }
                }

                background: Rectangle {
                    color: resourceRow.down ? page.theme.selectionColor : "transparent"
                    border.width: resourceRow.visualFocus ? 1 : 0
                    border.color: page.theme.accentColor

                    Rectangle {
                        anchors.bottom: parent.bottom
                        width: parent.width
                        height: 1
                        color: page.theme.borderColor
                    }
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: 0
            visible: page.showingDetail && page.featureReady

            ContainerTab {
                Layout.fillWidth: true
                text: qsTr("Inspect")
                selected: page.detailTab === "inspect"
                enabled: !page.locked
                onClicked: page.showDetail("inspect")
            }

            ContainerTab {
                Layout.fillWidth: true
                visible: page.selectedContainer
                text: qsTr("Logs")
                selected: page.detailTab === "logs"
                enabled: !page.locked
                onClicked: page.showDetail("logs")
            }

            ContainerTab {
                Layout.fillWidth: true
                visible: page.canExec || page.detailTab === "terminal"
                text: qsTr("Shell")
                selected: page.detailTab === "terminal"
                enabled: !page.locked && page.canExec
                onClicked: page.showDetail("terminal")
            }

            ContainerButton {
                visible: page.canControl
                enabled: page.canUseControls
                text: qsTr("Actions")
                onClicked: controlMenu.open()

                Menu {
                    id: controlMenu
                    y: parent.height

                    MenuItem {
                        text: qsTr("Start")
                        enabled: page.controlActionAvailable("start")
                        onTriggered: page.confirmAction("start")
                    }
                    MenuItem {
                        text: qsTr("Stop")
                        enabled: page.controlActionAvailable("stop")
                        onTriggered: page.confirmAction("stop")
                    }
                    MenuItem {
                        text: qsTr("Restart")
                        enabled: page.controlActionAvailable("restart")
                        onTriggered: page.confirmAction("restart")
                    }
                }
            }
        }

        ScrollView {
            id: detailScroll
            visible: page.showingDetail && page.detailTab !== "terminal"
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentWidth: availableWidth

            ColumnLayout {
                width: detailScroll.availableWidth
                spacing: 8

                Label {
                    Layout.fillWidth: true
                    visible: text.length > 0
                    text: page.selectedContainer ? [page.selected.status, page.selected.description, page.selected.ports]
                        .filter(Boolean).join("\n") : page.selected ? page.selected.description : ""
                    textFormat: Text.PlainText
                    wrapMode: Text.WrapAnywhere
                    color: page.theme.mutedColor
                }

                Repeater {
                    model: page.detailTab === "inspect" ? page.related : []
                    ContainerButton {
                        required property var modelData
                        Layout.fillWidth: true
                        horizontalAlignment: Text.AlignLeft
                        text: modelData.name
                        onClicked: page.openDetail(modelData)
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: text.length > 0
                    text: !page.featureReady ? qsTr("This machine publishes Docker inventory only.")
                        : details.busy ? qsTr("Loading…") : page.detailError || (!page.detailText && page.detailTab === "logs"
                            ? qsTr("This container has no recent logs.") : "")
                    textFormat: Text.PlainText
                    wrapMode: Text.Wrap
                    color: page.theme.mutedColor
                }

                Basic.TextArea {
                    objectName: "dockerDetailText"
                    Layout.fillWidth: true
                    visible: page.detailText.length > 0
                    text: page.detailText
                    textFormat: TextEdit.PlainText
                    readOnly: true
                    wrapMode: TextEdit.WrapAnywhere
                    font: typography.editorFont
                    color: page.theme.textColor
                }
            }
        }

        DockpipeTargetPicker {
            visible: page.showingDetail && page.detailTab === "terminal" && !shellPane.locked
            Layout.fillWidth: true
            theme: page.theme
            contextLabel: qsTr("Shell")
            model: ["/bin/sh", "/bin/bash"]
            currentIndex: page.selectedShell === "/bin/bash" ? 1 : 0
            onActivated: page.selectedShell = currentText
        }

        MobileTerminalPane {
            id: shellPane
            visible: shellPane.locked || (page.showingDetail && page.detailTab === "terminal")
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.bottomMargin: keyboardOverlap
            theme: page.theme
            target: page.canExec ? page.machine.target : null
            workspace: ""
            workspaceLabel: page.selected ? page.selected.name : ""
            containerId: page.canExec ? page.selected.id : ""
            shell: page.selectedShell
            epoch: page.canExec ? page.machine.epoch : ""
            pageActive: page.active && page.detailTab === "terminal" && page.canExec
            signedIn: page.signedIn
            onDetachedWithUnconfirmedCleanup: notice => {
                if (page.leaveAfterShell)
                    page.terminalCleanupWarning = notice
            }
        }
    }

    MobileCodeDocument { id: typography }

    component ContainerTab: DockpipeSectionTab {
        theme: page.theme
        checkable: false
    }

    component ContainerButton: DockpipeActionButton {
        theme: page.theme
    }
}
