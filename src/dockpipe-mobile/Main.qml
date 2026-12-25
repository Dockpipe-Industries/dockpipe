import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQml.Models
import Dockpipe.Mobile

ApplicationWindow {
    id: app

    width: 390
    height: 760
    visible: true
    title: qsTr("Dockpipe")
    color: backgroundColor

    readonly property int environmentsPage: 0
    readonly property int approvalsPage: 1
    readonly property int settingsPage: 2
    readonly property int environmentDetailsPage: 3
    readonly property int workflowsPage: 4
    readonly property int resourcesPage: 5
    readonly property int appsPage: 6
    readonly property int browserPage: 7
    readonly property int desktopPage: 8
    readonly property int containersPage: 9
    property string resourceSection: "files"
    readonly property bool compactLandscape: width >= 500 && width > height && height <= 600
    readonly property bool wideNavigation: width >= 840 && !compactLandscape
    readonly property bool desktopFullScreen: client.signedIn && remotePage === desktopPage && desktopPane.fullScreen
    readonly property bool desktopLandscape: client.signedIn && remotePage === desktopPage
                                            && compactLandscape && desktopPane.running
    readonly property bool showingWorkspace: client.signedIn && remotePage === resourcesPage && workspacePage.usesRoot
    readonly property bool showingSystem: client.signedIn && remotePage === resourcesPage && resourceSection === "system"
    readonly property bool showingFile: showingWorkspace && workspacePage.readingFile
    readonly property bool showingDiff: showingWorkspace && workspacePage.readingDiff
    readonly property bool showingWorkflows: client.signedIn && remotePage === workflowsPage
    readonly property bool showingWorkflowDetails: showingWorkflows && workflowPage.viewingDetails
    readonly property bool showingContainers: client.signedIn && remotePage === containersPage
    readonly property bool showingContainer: showingContainers && containerPage.showingDetail
    readonly property bool showingDetail: showingFile || showingDiff || showingWorkflowDetails || showingContainer
    readonly property string pageTitle: {
        if (!client.signedIn)
            return app.title
        switch (remotePage) {
        case environmentsPage:
        case environmentDetailsPage: return qsTr("Environments")
        case settingsPage:
        case approvalsPage: return qsTr("Settings")
        case appsPage: return qsTr("Apps")
        case workflowsPage: return qsTr("Workflows")
        case containersPage: return qsTr("Containers")
        case resourcesPage: return workspacePage.sectionTitle()
        case browserPage: return qsTr("Browser")
        case desktopPage: return desktopPane.running ? desktopPane.machineName : qsTr("Remote Desktop")
        default: return app.title
        }
    }
    property var machineContext: null
    readonly property bool canSignOut: !client.busy && !client.faceIdApprovalTestBusy
        && !workspacePage.savingFile && !workspacePage.savingGit && !workflowPage.submitting && !appsView.launching
    readonly property bool machineSwitchAvailable: !workspacePage.terminalLocked && !containerPage.locked
        && !desktopPane.sessionActive && !workspacePage.savingFile && !workspacePage.savingGit
        && !workflowPage.submitting && !appsView.launching
    readonly property var networkMachines: {
        const machines = new Map()
        for (const environment of client.environments) {
            if (environment.kind === "Machine" && environment.fingerprint)
                machines.set(environment.fingerprint, {node: environment.name, fingerprint: environment.fingerprint})
            for (const member of environment.members || []) {
                if (member.fingerprint)
                    machines.set(member.fingerprint, {node: member.name, fingerprint: member.fingerprint})
            }
        }
        return Array.from(machines.values()).sort((left, right) => left.node.localeCompare(right.node))
    }
    property int remotePage: environmentsPage
    property string selectedName
    property string selectedKind
    property string desktopHandoffNode
    property string desktopHandoffFingerprint

    readonly property var selectedEnvironment: {
        for (const environment of client.environments) {
            if (environment.name === selectedName && environment.kind === selectedKind)
                return environment
        }
        return null
    }

    readonly property int touchTarget: 48
    readonly property int gutter: width < 360 || compactLandscape ? 12 : width < 600 ? 16 : 24
    readonly property int pageSpacing: compactLandscape ? 8 : 12
    readonly property int headingSize: compactLandscape ? 16 : 18
    readonly property int bodySize: 12
    readonly property int controlSize: 11
    readonly property int supportingSize: 10
    readonly property bool showingGit: client.signedIn && remotePage === resourcesPage && resourceSection === "git"
    readonly property string interfaceFontFamily: interFont.status === FontLoader.Ready ? interFont.name : Qt.application.font.family
    readonly property bool useBottomTools: !wideNavigation && !compactLandscape

    FontLoader { id: interFont; source: "qrc:/dockpipe/resources/inter/Inter-Regular.otf" }
    FontLoader { source: "qrc:/dockpipe/resources/inter/Inter-Medium.otf" }
    FontLoader { source: "qrc:/dockpipe/resources/inter/Inter-SemiBold.otf" }
    readonly property color backgroundColor: "#141618"
    readonly property color surfaceColor: "#202326"
    readonly property color borderColor: "#363a3d"
    readonly property color textColor: "#ecf0f5"
    readonly property color mutedColor: "#9eabbc"
    readonly property color accentColor: "#9ce7ca"
    readonly property color accentTextColor: "#10251d"
    readonly property color selectionColor: "#2c3434"
    readonly property color onlineColor: accentColor
    readonly property color disabledColor: "#858e9c"

    palette.base: surfaceColor
    font.family: interfaceFontFamily
    font.pointSize: bodySize
    palette.text: textColor
    palette.window: backgroundColor
    palette.windowText: textColor
    palette.button: surfaceColor
    palette.buttonText: textColor
    palette.placeholderText: mutedColor
    palette.highlight: accentColor
    palette.highlightedText: accentTextColor

    ResourceViewClient {
        id: approvals

        property string pending: ""
        property string opening: ""
        property string action: ""
        property string feedback: ""
        property int registrationAttempts: 0
        property bool registered: false

        property string tapped: ""

        function receiveAlert() {
            if (client.busy || busy || approvalDialog.visible || enrollmentDialog.visible)
                return

            const hint = takeAlert()
            if (/^[0-9a-f]{64}$/.test(hint)) {
                tapped = hint
                if (!client.signedIn)
                    client.unlockForAlert()
            }
            if (!client.signedIn)
                return

            if (tapped) {
                feedback = ""
                opening = tapped
                tapped = ""
                request("binding-review", opening)
                return
            }

            if (registrationAttempts > 0) {
                action = "approval-push"
                if (registerAlerts()) {
                    registrationAttempts = 0
                } else if (--registrationAttempts === 0) {
                    feedback = qsTr("Push unavailable. Check notification permissions. In-app requests still work.")
                }
            }
        }

        function request(operation, digest) {
            if (!client.signedIn || busy)
                return

            action = operation
            requestWorkflow({ action: operation, id: digest || "" })
        }

        function check() {
            if (Qt.application.state === Qt.ApplicationActive && !enrollmentDialog.visible)
                request("approval-inbox", "")
        }

        onCompleted: {
            if (!client.signedIn)
                return

            if (action === "approval-push") {
                registered = !result.message
                feedback = result.message || qsTr("Approval notifications enabled for this session.")
                return
            }
            if (action === "approval-inbox") {
                if (result.digest && pending !== result.digest)
                    feedback = ""
                pending = result.digest || ""
                if (approvalDialog.visible && approvalDialog.digest !== pending)
                    approvalDialog.close()
                return
            }

            pending = ""
            if (action === "binding-review") {
                if (!result.review || result.digest !== opening) {
                    feedback = qsTr("This request changed or is no longer available.")
                    return
                }

                approvalDialog.review = result.review
                approvalDialog.device = result.device
                approvalDialog.signingKey = result.signingKey || ""
                approvalDialog.digest = result.digest
                approvalDialog.open()
                return
            }

            feedback = result.message || qsTr("Decision recorded. Execution is still subject to host checks.")
        }

        readonly property string sessionOrigin: client.signedIn ? client.networkOrigin : ""
        onSessionOriginChanged: {
            approvals.reset()
            approvals.pending = ""
            approvals.registrationAttempts = 0
            approvals.registered = false
            approvals.opening = ""
            approvals.feedback = ""
            if (approvalDialog)
                approvalDialog.close()
            if (client.signedIn)
                Qt.callLater(approvals.check)
        }
    }

    Timer {
        running: client.signedIn && Qt.application.state === Qt.ApplicationActive
        interval: 10000
        repeat: true
        triggeredOnStart: true
        onTriggered: approvals.check()
    }

    Timer {
        running: approvals.alertsSupported() && Qt.application.state === Qt.ApplicationActive
        interval: 1000
        repeat: true
        triggeredOnStart: true
        onTriggered: approvals.receiveAlert()
    }

    BindingReviewDialog {
        id: approvalDialog
        theme: app
        available: client.signedIn && !approvals.busy
        onEnrollRequested: enrollmentDialog.checkAvailability(true)
        onDecided: function(action, digest) {
            approvals.request(action, digest)
        }
    }

    BindingEnrollmentDialog {
        id: enrollmentDialog

        signedIn: client.signedIn
    }

    NetworkClient {
        id: client

        onDeviceSetupReceived: (origin, node, brokerKey) => {
            signInScroll.setupOrigin = ""
            signInScroll.addingSelfHosted = true
            phoneBrokerAddress.text = origin
            phoneNodeName.text = node
            phoneBrokerKey.text = brokerKey
        }

        onChanged: {
            if (!signedIn) {
                confirmSignOut.close()
                environmentSearch.clear()
                app.remotePage = app.environmentsPage
                app.selectedName = ""
                app.selectedKind = ""
                app.desktopHandoffNode = ""
                app.desktopHandoffFingerprint = ""
                app.machineContext = null
                machineDialog.close()
                navigationDrawer.close()
                if (faceIdTest.opened && faceIdTest.hostPlatform.length > 0)
                    faceIdTest.close()
            }
        }
    }

    onWideNavigationChanged: {
        if (wideNavigation)
            navigationDrawer.close()
    }

    function reviewPendingPairing(origin) {
        if (client.signedIn || client.pendingNetworks.indexOf(origin) === -1)
            return

        signInScroll.setupOrigin = origin
        signInScroll.addingSelfHosted = true
    }

    function matchesMachine(target, preferred) {
        return !preferred || Boolean(target && target.node === preferred.node && target.fingerprint === preferred.fingerprint)
    }

    function selectMachineContext(preferred) {
        machineDialog.close()
        if (!machineSwitchAvailable || (machineContext && preferred ? matchesMachine(machineContext, preferred)
                                                                     : machineContext === preferred))
            return

        const origin = client.networkOrigin
        const apply = () => {
            if (!client.signedIn || client.networkOrigin !== origin)
                return

            app.desktopHandoffNode = ""
            app.desktopHandoffFingerprint = ""
            app.machineContext = preferred
        }
        if (showingFile)
            workspacePage.leaveFile(apply)
        else
            apply()
    }

    Dialog {
        id: machineDialog
        readonly property real usableHeight: parent ? Math.min(parent.height,
            Qt.inputMethod.visible && Qt.inputMethod.keyboardRectangle.y > 0
                ? Qt.inputMethod.keyboardRectangle.y : parent.height) : 0

        parent: Overlay.overlay
        x: (parent.width - width) / 2
        y: app.wideNavigation ? (usableHeight - height) / 2 : usableHeight - height - 8
        width: Math.min(420, parent.width - 16)
        height: Math.min(Math.max(0, usableHeight - 16), 152 + Math.min(6, app.networkMachines.length + 1) * app.touchTarget)
        padding: 16
        modal: true
        onClosed: machineSearch.clear()

        Overlay.modal: Rectangle {
            color: "#8a000000"
        }

        background: Rectangle {
            color: app.backgroundColor
            border.color: app.borderColor
            radius: 20
        }

        contentItem: ColumnLayout {
            RowLayout {
                Layout.fillWidth: true

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Switch machine")
                    color: app.textColor
                    font.pointSize: 15
                    font.weight: Font.DemiBold
                }

                ActionButton {
                    text: qsTr("Cancel")
                    flat: true
                    onClicked: machineDialog.close()
                }
            }

            TextField {
                id: machineSearch
                Layout.fillWidth: true
                Layout.minimumHeight: app.touchTarget
                placeholderText: qsTr("Find a machine")
                Accessible.name: placeholderText
                leftPadding: 12
                rightPadding: 12
                font.pointSize: app.controlSize

                background: Rectangle {
                    radius: 10
                    color: app.surfaceColor
                    border.color: machineSearch.activeFocus ? app.accentColor : "transparent"
                }
            }

            MachineChoice {
                Layout.fillWidth: true
                text: qsTr("All machines")
                selected: app.machineContext === null
                onClicked: app.selectMachineContext(null)
            }

            ListView {
                id: machineList
                Layout.fillWidth: true
                Layout.fillHeight: true
                clip: true
                model: app.networkMachines.filter(machine =>
                    machine.node.toLowerCase().includes(machineSearch.text.trim().toLowerCase()))
                ScrollBar.vertical: ScrollBar {}

                delegate: MachineChoice {
                    required property var modelData
                    objectName: "machine-choice-" + modelData.node
                    width: machineList.width
                    text: modelData.node
                    selected: app.machineContext !== null && app.matchesMachine(modelData, app.machineContext)
                    onClicked: app.selectMachineContext(modelData)
                }
            }
        }
    }

    component MachineChoice: ItemDelegate {
        id: machineChoice
        property bool selected: false

        implicitHeight: app.touchTarget
        leftPadding: 10
        rightPadding: 10
        Accessible.selected: selected

        contentItem: RowLayout {
            Label {
                Layout.fillWidth: true
                text: machineChoice.text
                textFormat: Text.PlainText
                elide: Text.ElideRight
                color: app.textColor
            }

            MobileNavigationGlyph {
                visible: machineChoice.selected
                glyph: "check"
                ink: app.accentColor
            }
        }

        background: Rectangle {
            radius: 8
            color: machineChoice.down ? app.selectionColor : "transparent"
            border.color: machineChoice.visualFocus ? app.accentColor : "transparent"
        }
    }

    function workflowStatus(status) {
        switch (status) {
        case "queued": return qsTr("Queued")
        case "running": return qsTr("Running")
        case "success": return qsTr("Succeeded")
        case "failure": return qsTr("Failed")
        case "cancelled": return qsTr("Cancelled")
        default: return qsTr("Unknown")
        }
    }

    function openApprovalTest() {
        faceIdTest.hostPlatform = client.hostApprovalPlatform
        faceIdTest.open()
    }

    Drawer {
        id: navigationDrawer

        objectName: "navigationDrawer"
        parent: Overlay.overlay
        width: Math.min(300, Math.max(0, app.width - app.touchTarget))
        height: parent ? parent.height : 0
        interactive: client.signedIn && !app.wideNavigation
        focus: true

        background: Rectangle {
            color: app.surfaceColor
        }

        NavigationPanel {
            anchors.fill: parent
            drawerMode: true
        }

        onClosed: {
            if (navigationToggle.visible && navigationDrawer.activeFocus)
                navigationToggle.forceActiveFocus()
        }
    }

    Dialog {
        id: faceIdTest

        property string hostPlatform: ""

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(Math.max(0, parent.width - 2 * app.gutter), 420)
        height: Math.min(implicitHeight, Math.max(0, parent.height - 2 * app.gutter))
        title: hostPlatform === "darwin" ? qsTr("Review macOS approval") :
            hostPlatform === "linux" ? qsTr("Review Linux PAM approval") : qsTr("Review test approval")
        modal: true
        closePolicy: Popup.NoAutoClose

        contentItem: ScrollView {
            id: approvalScroll

            implicitHeight: approvalContent.implicitHeight
            clip: true
            contentWidth: availableWidth
            ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

            ColumnLayout {
                id: approvalContent

                width: approvalScroll.availableWidth
                spacing: 12

                BodyText {
                    text: faceIdTest.hostPlatform === "darwin"
                        ? qsTr("Write one verification receipt on the macOS test host. macOS Authorization Services will check your signed approval.")
                        : faceIdTest.hostPlatform === "linux"
                        ? qsTr("Write one verification receipt on the Linux test host. The host will check your signed approval through PAM.")
                        : qsTr("This signs a one-time test request on this iPhone. It makes no changes to any computer.")
                }

                BodyText {
                    visible: text.length > 0
                    text: client.faceIdApprovalTestMessage
                }

                ActionButton {
                    Layout.fillWidth: true
                    highlighted: true
                    enabled: !client.faceIdApprovalTestBusy && !client.busy
                    text: client.faceIdApprovalTestBusy ? qsTr("Waiting for Face ID…") : qsTr("Approve with Face ID")
                    onClicked: client.testFaceIdApproval()
                }

                ActionButton {
                    Layout.fillWidth: true
                    enabled: !client.faceIdApprovalTestBusy
                    text: qsTr("Close")
                    onClicked: faceIdTest.close()
                }
            }
        }
    }

    Dialog {
        id: confirmSignOut

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 2 * app.gutter, 420)
        title: client.currentNetworkSaved ? qsTr("Lock this network?") : qsTr("Sign out of this network?")
        modal: true
        standardButtons: Dialog.Cancel

        contentItem: ColumnLayout {
            spacing: app.pageSpacing

            BodyText {
                text: client.currentNetworkSaved ? qsTr("Unlock it from Saved networks to reconnect.")
                                                 : qsTr("You’ll need a pairing link or code to connect again.")
            }

            BodyText {
                visible: app.showingFile && workspacePage.fileDirty
                text: qsTr("Unsaved edits to this file will be discarded.")
            }

            ActionButton {
                Layout.fillWidth: true
                text: client.currentNetworkSaved ? qsTr("Lock network") : qsTr("Sign out")
                highlighted: true
                enabled: app.canSignOut
                onClicked: confirmSignOut.accept()
            }
        }

        onAccepted: {
            if (app.canSignOut)
                client.signOut()
        }
    }

    Dialog {
        id: confirmRemoveNetwork

        property string origin
        property bool pending: false

        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 2 * app.gutter, 420)
        title: pending ? qsTr("Discard pending network?") : qsTr("Remove saved network?")
        modal: true
        standardButtons: Dialog.Cancel

        contentItem: ColumnLayout {
            spacing: app.pageSpacing

            BodyText {
                Layout.fillWidth: true
                text: confirmRemoveNetwork.origin
                wrapMode: Text.WrapAnywhere
            }

            BodyText {
                Layout.fillWidth: true
                text: confirmRemoveNetwork.pending
                    ? qsTr("If activation was interrupted, use this pending network to resume setup and replace any session from that attempt. Discarding removes the enrollment from this iPhone. Broker access may remain until a network owner revokes it.")
                    : qsTr("This removes the saved enrollment from this iPhone. You’ll need to pair again to reconnect.")
            }

            ActionButton {
                objectName: "confirmRemoveSavedNetwork"
                Layout.fillWidth: true
                text: qsTr("Remove network")
                onClicked: confirmRemoveNetwork.accept()
            }
        }

        onAccepted: {
            if (pending)
                client.removePendingDevice(origin)
            else
                client.removeSavedNetwork(origin)
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        Button {
            objectName: "approvalNotification"
            visible: client.signedIn && (approvals.pending !== "" || approvals.feedback !== "")
            Layout.fillWidth: true
            enabled: !approvals.busy
            text: approvals.feedback || qsTr("Access request • Tap to review")
            onClicked: {
                if (approvals.feedback) {
                    approvals.feedback = ""
                    return
                }
                approvals.opening = approvals.pending
                approvals.request("binding-review", approvals.opening)
            }
        }

        ToolBar {
            visible: !app.desktopFullScreen
            padding: 0
            Layout.fillWidth: true
            Layout.preferredHeight: Math.max(app.touchTarget, contentItem.implicitHeight)

            background: Rectangle {
                color: app.backgroundColor
            }

            contentItem: RowLayout {
                ToolButton {
                    id: navigationToggle

                    objectName: "navigationToggle"
                    enabled: !workspacePage.savingGit
                    visible: client.signedIn && !app.wideNavigation
                    Layout.leftMargin: 4
                    Layout.minimumWidth: app.touchTarget
                    Layout.minimumHeight: app.touchTarget
                    text: qsTr("Open navigation")
                    Accessible.name: text
                    onClicked: navigationDrawer.open()

                    contentItem: Item {
                        Column {
                            anchors.centerIn: parent
                            spacing: 4

                            Repeater {
                                model: 3

                                Rectangle {
                                    width: 20
                                    height: 2
                                    radius: 1
                                    color: app.textColor
                                }
                            }
                        }
                    }

                    background: Rectangle {
                        radius: 8
                        color: navigationToggle.down ? app.selectionColor : "transparent"
                        border.color: navigationToggle.visualFocus ? app.accentColor : "transparent"
                    }
                }

                Image {
                    visible: !app.showingDetail && (!client.signedIn || app.wideNavigation)
                    Layout.leftMargin: navigationToggle.visible ? 0 : app.gutter
                    Layout.preferredWidth: 26
                    Layout.preferredHeight: 26
                    source: "qrc:/dockpipe/dockpipe-launcher.png"
                    fillMode: Image.PreserveAspectFit
                }

                Label {
                    visible: !app.showingDetail
                    Layout.rightMargin: browserMachine.visible || app.desktopLandscape ? 0 : app.gutter
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    text: app.pageTitle
                    textFormat: Text.PlainText
                    color: app.textColor
                    font.pixelSize: 17
                    font.weight: Font.DemiBold
                    elide: Text.ElideRight
                    verticalAlignment: Text.AlignVCenter
                    Accessible.role: Accessible.Heading
                }

                ToolButton {
                    id: pairingNotifications
                    objectName: "pairingNotifications"
                    visible: !client.signedIn && client.pendingNetworks.length > 0
                    Layout.minimumHeight: app.touchTarget
                    Layout.rightMargin: app.gutter
                    text: qsTr("Pairing · %1").arg(client.pendingNetworks.length)
                    Accessible.name: qsTr("Pairing notifications")
                    onClicked: pairingNotificationMenu.open()

                    Menu {
                        id: pairingNotificationMenu
                        y: pairingNotifications.height

                        Instantiator {
                            model: client.signedIn ? [] : client.pendingNetworks

                            delegate: MenuItem {
                                required property string modelData
                                text: qsTr("Review %1").arg(modelData.replace(/^https:\/\//, "").replace(/&/g, "&&"))
                                onTriggered: app.reviewPendingPairing(modelData)
                            }

                            onObjectAdded: (index, item) => pairingNotificationMenu.insertItem(index, item)
                            onObjectRemoved: (index, item) => pairingNotificationMenu.removeItem(item)
                        }
                    }
                }

                ToolButton {
                    visible: app.showingDetail
                    objectName: "backToRemoteFolder"
                    enabled: (!app.showingFile || !workspacePage.savingFile)
                        && !workspacePage.savingGit
                        && (!app.showingWorkflowDetails || workflowPage.refreshAvailable)
                        && (!app.showingContainer || !containerPage.controlBusy)
                    Layout.leftMargin: 4
                    Layout.minimumWidth: app.touchTarget
                    Layout.minimumHeight: app.touchTarget
                    Accessible.name: app.showingFile ? qsTr("Back to folder") : qsTr("Back")
                    onClicked: {
                        if (app.showingDiff)
                            workspacePage.closeGitDiff()
                        else if (app.showingWorkflowDetails)
                            workflowPage.showList(workflowPage.history, true)
                        else if (app.showingContainer)
                            containerPage.back()
                        else
                            workspacePage.leaveFile()
                    }

                    contentItem: Item {
                        Canvas {
                            anchors.centerIn: parent
                            width: 20
                            height: 20
                            onPaint: {
                                const drawing = getContext("2d")
                                drawing.clearRect(0, 0, width, height)
                                drawing.strokeStyle = app.textColor
                                drawing.lineWidth = 2
                                drawing.lineCap = "round"
                                drawing.lineJoin = "round"
                                drawing.beginPath()
                                drawing.moveTo(13, 4)
                                drawing.lineTo(7, 10)
                                drawing.lineTo(13, 16)
                                drawing.stroke()
                            }
                        }
                    }
                }

                Label {
                    visible: app.showingDetail
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    text: app.showingDiff ? workspacePage.diffTitle
                        : app.showingWorkflowDetails ? workflowPage.detailTitle
                        : app.showingContainer ? containerPage.selected.name : workspacePage.fileName
                    textFormat: Text.PlainText
                    elide: Text.ElideMiddle
                    font.pixelSize: 16
                    font.weight: Font.DemiBold
                    color: app.textColor
                    Accessible.role: Accessible.Heading
                }

                ActionButton {
                    id: saveFileButton

                    visible: app.showingFile && workspacePage.canEditFile
                    objectName: "saveRemoteFile"
                    enabled: workspacePage.canSaveFile
                    highlighted: enabled
                    Layout.rightMargin: 8
                    text: {
                        if (workspacePage.savingFile)
                            return qsTr("Saving…")
                        return workspacePage.fileSaved && !workspacePage.fileDirty ? qsTr("Saved") : qsTr("Save")
                    }
                    onClicked: workspacePage.saveFile()

                    background: Item {
                        Rectangle {
                            anchors.fill: parent
                            anchors.topMargin: 6
                            anchors.bottomMargin: 6
                            radius: 8
                            color: {
                                if (!saveFileButton.enabled)
                                    return "transparent"
                                return saveFileButton.down ? Qt.darker(app.accentColor, 1.2) : app.accentColor
                            }
                            border.width: saveFileButton.visualFocus ? 2 : 0
                            border.color: app.accentTextColor
                        }
                    }
                }

                ToolButton {
                    visible: app.showingWorkspace && workspacePage.canFilterFiles
                    objectName: "toggleWorkspaceFileFilter"
                    Layout.minimumWidth: app.touchTarget
                    Layout.minimumHeight: app.touchTarget
                    Accessible.name: workspacePage.filteringFiles ? qsTr("Close file filter") : qsTr("Find in folder")
                    onClicked: workspacePage.toggleFileFilter()

                    contentItem: Item {
                        Canvas {
                            anchors.centerIn: parent
                            width: 20
                            height: 20
                            onPaint: {
                                const drawing = getContext("2d")
                                drawing.clearRect(0, 0, width, height)
                                drawing.strokeStyle = app.textColor
                                drawing.lineWidth = 1.5
                                drawing.lineCap = "round"
                                drawing.beginPath()
                                drawing.arc(8.5, 8.5, 5, 0, Math.PI * 2)
                                drawing.moveTo(12, 12)
                                drawing.lineTo(17, 17)
                                drawing.stroke()
                            }
                        }
                    }
                }

                ToolButton {
                    visible: (app.showingWorkspace && !app.showingDetail) || app.showingWorkflows
                        || app.showingContainers || app.showingSystem
                        || (client.signedIn && (app.remotePage === app.environmentsPage
                            || (app.remotePage === app.appsPage && appsView.selected === null)))
                    objectName: app.remotePage === app.environmentsPage ? "refreshEnvironments"
                        : app.showingWorkflows ? "refreshWorkflowRuns" : "refreshWorkspaceView"
                    enabled: app.remotePage === app.environmentsPage ? !client.busy
                        : app.remotePage === app.appsPage ? appsView.refreshAvailable
                        : app.showingWorkflows ? workflowPage.refreshAvailable
                        : app.showingContainers ? containerPage.canRefresh : workspacePage.canRefresh
                    Layout.rightMargin: 8
                    Layout.minimumWidth: app.touchTarget
                    Layout.minimumHeight: app.touchTarget
                    Accessible.name: qsTr("Refresh %1").arg(app.pageTitle)
                    onClicked: {
                        if (app.remotePage === app.environmentsPage)
                            client.refresh()
                        else if (app.remotePage === app.appsPage)
                            appsView.send({ action: "list" })
                        else if (app.showingWorkflows)
                            workflowPage.refreshManually()
                        else if (app.showingContainers)
                            containerPage.refresh()
                        else
                            workspacePage.refresh()
                    }

                    contentItem: Item {
                        Canvas {
                            anchors.centerIn: parent
                            width: 20
                            height: 20
                            onPaint: {
                                const drawing = getContext("2d")
                                drawing.clearRect(0, 0, width, height)
                                drawing.strokeStyle = app.textColor
                                drawing.lineWidth = 1.5
                                drawing.lineCap = "round"
                                drawing.lineJoin = "round"
                                drawing.beginPath()
                                drawing.arc(10, 10, 5.5, -0.8, Math.PI * 1.52)
                                drawing.moveTo(10.2, 1.9)
                                drawing.lineTo(10.2, 4.7)
                                drawing.lineTo(13, 4.7)
                                drawing.stroke()
                            }
                        }
                    }
                }

                ToolButton {
                    objectName: "toolbarSwitchMachine"
                    visible: client.signedIn && !app.showingDetail
                        && app.remotePage !== app.browserPage && app.remotePage !== app.desktopPage
                        && app.remotePage !== app.settingsPage && app.remotePage !== app.approvalsPage
                    enabled: app.machineSwitchAvailable
                    Layout.minimumWidth: app.touchTarget
                    Layout.minimumHeight: app.touchTarget
                    Layout.rightMargin: 8
                    Accessible.name: app.machineContext
                        ? qsTr("Switch machine. Current machine: %1").arg(app.machineContext.node)
                        : qsTr("Switch machine")
                    onClicked: machineDialog.open()

                    contentItem: Item {
                        MobileNavigationGlyph {
                            anchors.centerIn: parent
                            glyph: "machine"
                            ink: app.machineContext ? app.accentColor : app.textColor
                        }
                    }

                    background: Rectangle {
                        radius: height / 2
                        color: parent.down ? app.selectionColor : app.surfaceColor
                        border.color: parent.visualFocus ? app.accentColor : "transparent"
                    }
                }

                ToolButton {
                    id: browserMachine

                    visible: client.signedIn && app.remotePage === app.browserPage && browser.machineName.length > 0
                    Layout.rightMargin: 6
                    Layout.minimumHeight: app.touchTarget
                    Layout.maximumWidth: app.width * 0.39
                    text: browser.machineName
                    Accessible.name: qsTr("Browser machine: %1. Switch machine").arg(text)
                    onClicked: browser.chooseMachine()

                    contentItem: RowLayout {
                        spacing: 3

                        Label {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            text: browserMachine.text
                            textFormat: Text.PlainText
                            color: app.mutedColor
                            elide: Text.ElideRight
                        }

                        Canvas {
                            Layout.preferredWidth: 10
                            Layout.preferredHeight: 6
                            Accessible.ignored: true

                            onPaint: {
                                const drawing = getContext("2d")
                                drawing.clearRect(0, 0, width, height)
                                drawing.strokeStyle = app.mutedColor
                                drawing.lineWidth = 1.5
                                drawing.beginPath()
                                drawing.moveTo(1, 1)
                                drawing.lineTo(width / 2, height - 1)
                                drawing.lineTo(width - 1, 1)
                                drawing.stroke()
                            }
                        }
                    }
                }

                Item {
                    id: landscapeDesktopActions

                    visible: app.desktopLandscape
                    Layout.rightMargin: app.gutter
                    Layout.preferredWidth: desktopPane.actionWidth
                    Layout.preferredHeight: app.touchTarget
                }
            }
        }

        StackLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            currentIndex: client.signedIn ? 1 : 0

            ScrollView {
                id: signInScroll

                property bool addingNetwork: false
                property bool addingSelfHosted: false
                property string setupOrigin
                readonly property bool showPairing: !addingSelfHosted && (client.savedNetworks.length === 0 || addingNetwork)
                readonly property var pairing: client.devicePairing.origin === setupOrigin ? client.devicePairing : ({})
                readonly property bool setupPending: client.pendingNetworks.indexOf(setupOrigin) !== -1

                onVisibleChanged: {
                    if (!visible) {
                        addingNetwork = false
                        addingSelfHosted = false
                        setupOrigin = ""
                        phoneBrokerAddress.clear()
                        phoneNodeName.clear()
                        phoneBrokerKey.clear()
                    }
                }

                clip: true
                contentWidth: availableWidth
                ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

                Item {
                    implicitWidth: signInScroll.availableWidth
                    implicitHeight: signInCard.height + 2 * app.gutter

                    Rectangle {
                        id: signInCard

                        y: app.gutter
                        width: Math.max(0, Math.min(480, parent.width - 2 * app.gutter))
                        height: signInContent.implicitHeight + 40
                        anchors.horizontalCenter: parent.horizontalCenter
                        radius: 14
                        color: app.surfaceColor
                        border.color: app.borderColor

                        ColumnLayout {
                            id: signInContent

                            anchors.fill: parent
                            anchors.margins: 20
                            spacing: app.pageSpacing

                            PageTitle {
                                text: signInScroll.addingSelfHosted ? qsTr("Set up this iPhone")
                                      : signInScroll.showPairing ? qsTr("Connect to a network") : qsTr("Saved networks")
                            }

                            Repeater {
                                model: signInScroll.showPairing || signInScroll.addingSelfHosted ? [] : client.savedNetworks

                                RowLayout {
                                    required property string modelData
                                    required property int index

                                    Layout.fillWidth: true
                                    spacing: 8

                                    ActionButton {
                                        objectName: "unlockNetwork-" + index
                                        Layout.fillWidth: true
                                        Layout.minimumWidth: 0
                                        enabled: !client.busy
                                        horizontalAlignment: Text.AlignLeft
                                        text: modelData.replace(/^https:\/\//, "")
                                        Accessible.name: qsTr("Unlock %1").arg(text)
                                        onClicked: client.unlockSavedNetwork(modelData)
                                    }

                                    ActionButton {
                                        objectName: "removeNetwork-" + index
                                        enabled: !client.busy
                                        text: "×"
                                        Accessible.name: qsTr("Remove %1").arg(modelData)
                                        onClicked: {
                                            confirmRemoveNetwork.origin = modelData
                                            confirmRemoveNetwork.pending = false
                                            confirmRemoveNetwork.open()
                                        }
                                    }
                                }
                            }

                            ActionButton {
                                objectName: "addSavedNetwork"
                                Layout.fillWidth: true
                                visible: !signInScroll.showPairing && !signInScroll.addingSelfHosted
                                enabled: !client.busy
                                text: qsTr("Add network")
                                onClicked: signInScroll.addingNetwork = true
                            }

                            SectionLabel {
                                visible: !signInScroll.addingSelfHosted && client.pendingNetworks.length > 0
                                text: qsTr("Pending networks")
                            }

                            Repeater {
                                model: signInScroll.addingSelfHosted ? [] : client.pendingNetworks

                                RowLayout {
                                    required property string modelData

                                    Layout.fillWidth: true
                                    spacing: 8

                                    ActionButton {
                                        Layout.fillWidth: true
                                        Layout.minimumWidth: 0
                                        enabled: !client.busy && !client.scanningPairingCode
                                        horizontalAlignment: Text.AlignLeft
                                        text: modelData.replace(/^https:\/\//, "")
                                        Accessible.name: qsTr("Continue pairing %1").arg(text)
                                        onClicked: app.reviewPendingPairing(modelData)
                                    }

                                    ActionButton {
                                        enabled: !client.busy && !client.scanningPairingCode
                                        text: "×"
                                        Accessible.name: qsTr("Discard %1").arg(modelData)
                                        onClicked: {
                                            confirmRemoveNetwork.origin = modelData
                                            confirmRemoveNetwork.pending = true
                                            confirmRemoveNetwork.open()
                                        }
                                    }
                                }
                            }

                            ActionButton {
                                objectName: "addSelfHostedNetwork"
                                visible: signInScroll.showPairing && client.savedNetworksSupported
                                Layout.fillWidth: true
                                enabled: !client.busy && !client.scanningPairingCode
                                text: qsTr("Set up a self-hosted network")
                                onClicked: {
                                    signInScroll.setupOrigin = ""
                                    signInScroll.addingSelfHosted = true
                                }
                            }

                            ColumnLayout {
                                visible: signInScroll.addingSelfHosted && !signInScroll.setupPending
                                Layout.fillWidth: true
                                spacing: 8

                                BodyText {
                                    Layout.fillWidth: true
                                    text: qsTr("Use the address and public broker key from your network owner.")
                                }

                                TextField {
                                    id: phoneBrokerAddress

                                    objectName: "phoneBrokerAddress"
                                    Layout.fillWidth: true
                                    Layout.minimumHeight: app.touchTarget
                                    placeholderText: qsTr("https://broker.example.com")
                                    Accessible.name: qsTr("Broker address")
                                    maximumLength: 250
                                    inputMethodHints: Qt.ImhUrlCharactersOnly | Qt.ImhNoPredictiveText
                                }

                                TextField {
                                    id: phoneNodeName

                                    objectName: "phoneNodeName"
                                    Layout.fillWidth: true
                                    Layout.minimumHeight: app.touchTarget
                                    placeholderText: qsTr("Phone name, e.g. my-iphone")
                                    Accessible.name: qsTr("Phone name")
                                    maximumLength: 64
                                    inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                                }

                                TextField {
                                    id: phoneBrokerKey

                                    objectName: "phoneBrokerKey"
                                    Layout.fillWidth: true
                                    Layout.minimumHeight: app.touchTarget
                                    placeholderText: qsTr("Public broker key")
                                    Accessible.name: placeholderText
                                    maximumLength: 128
                                    inputMethodHints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                                }

                                ActionButton {
                                    objectName: "requestPhonePairing"
                                    Layout.fillWidth: true
                                    highlighted: true
                                    enabled: !client.busy && phoneBrokerAddress.text.trim().length > 0
                                        && phoneNodeName.text.trim().length > 0 && phoneBrokerKey.text.trim().length > 0
                                    text: qsTr("Request pairing")
                                    onClicked: {
                                        signInScroll.setupOrigin = client.canonicalDeviceOrigin(phoneBrokerAddress.text)
                                        Qt.inputMethod.hide()
                                        client.startDevicePairing(signInScroll.setupOrigin, phoneNodeName.text, phoneBrokerKey.text)
                                    }
                                }
                            }

                            ColumnLayout {
                                visible: signInScroll.addingSelfHosted && signInScroll.setupPending
                                Layout.fillWidth: true
                                spacing: 8

                                BodyText {
                                    Layout.fillWidth: true
                                    text: signInScroll.setupOrigin
                                    textFormat: Text.PlainText
                                    wrapMode: Text.WrapAnywhere
                                }

                                BodyText {
                                    Layout.fillWidth: true
                                    text: {
                                        if (signInScroll.pairing.status === "approved")
                                            return qsTr("Pairing and access approved. Connect to this network.")
                                        if (signInScroll.pairing.status === "pending")
                                            return qsTr("Ask the owner to verify this code and choose this phone’s access on the broker.")
                                        if (signInScroll.pairing.status === "denied" || signInScroll.pairing.status === "revoked")
                                            return qsTr("The broker denied this phone’s pairing.")
                                        return qsTr("Check pairing to get an updated status from the broker.")
                                    }
                                }

                                PageTitle {
                                    visible: text.length > 0
                                    text: signInScroll.pairing.status === "pending" ? (signInScroll.pairing.code || "") : ""
                                    textFormat: Text.PlainText
                                }

                                ActionButton {
                                    objectName: "checkPhonePairing"
                                    Layout.fillWidth: true
                                    enabled: !client.busy
                                    text: qsTr("Check pairing")
                                    onClicked: client.checkDevicePairing(signInScroll.setupOrigin)
                                }

                                ActionButton {
                                    objectName: "connectPhoneNetwork"
                                    Layout.fillWidth: true
                                    visible: signInScroll.pairing.status === "approved"
                                    highlighted: true
                                    enabled: !client.busy
                                    text: qsTr("Connect")
                                    onClicked: client.connectPendingDevice(signInScroll.setupOrigin)
                                }
                            }

                            ActionButton {
                                Layout.fillWidth: true
                                visible: signInScroll.addingSelfHosted
                                enabled: !client.busy
                                text: qsTr("Back to networks")
                                onClicked: {
                                    signInScroll.addingSelfHosted = false
                                    signInScroll.setupOrigin = ""
                                }
                            }

                            BodyText {
                                visible: signInScroll.showPairing
                                text: client.pairingScannerAvailable
                                    ? qsTr("Scan the pairing code from your network admin.")
                                    : qsTr("Copy the pairing link from your network admin, then paste it here.")
                            }

                            ActionButton {
                                objectName: "scanPairingCode"
                                visible: signInScroll.showPairing && client.pairingScannerAvailable
                                Layout.fillWidth: true
                                enabled: !client.busy && !client.scanningPairingCode
                                highlighted: true
                                text: client.scanningPairingCode ? qsTr("Opening camera…") : qsTr("Scan pairing code")
                                onClicked: client.scanPairingCode()
                            }

                            ActionButton {
                                objectName: "pastePairingLink"
                                visible: signInScroll.showPairing
                                Layout.fillWidth: true
                                enabled: !client.busy && !client.scanningPairingCode
                                highlighted: !client.pairingScannerAvailable
                                text: client.busy ? qsTr("Connecting…") : qsTr("Paste pairing link")
                                onClicked: client.pastePairingLink()
                            }

                            ActionButton {
                                Layout.fillWidth: true
                                visible: !signInScroll.addingSelfHosted && signInScroll.addingNetwork && client.savedNetworks.length > 0
                                enabled: !client.busy && !client.scanningPairingCode
                                text: qsTr("Back to saved networks")
                                onClicked: signInScroll.addingNetwork = false
                            }

                            BodyText {
                                visible: text.length > 0
                                text: client.message
                            }
                            Repeater {
                                model: client.revocationWarnings
                                delegate: ColumnLayout {
                                    required property var modelData
                                    Layout.fillWidth: true

                                    BodyText {
                                        text: qsTr("Session revocation on %1 is unconfirmed. Ask the network owner to revoke the device’s access.").arg(modelData.origin)
                                    }

                                    ActionButton {
                                        visible: modelData.retryable
                                        enabled: !client.busy && !client.scanningPairingCode
                                        text: qsTr("Retry session revocation")
                                        onClicked: client.retryRevocation(modelData.id)
                                    }

                                    ActionButton {
                                        visible: modelData.removable
                                        enabled: !client.busy && !client.scanningPairingCode
                                        text: qsTr("Remove unreadable recovery from this device")
                                        onClicked: client.removeUnreadableRevocation(modelData.id)
                                    }

                                    ActionButton {
                                        visible: modelData.dismissible
                                        enabled: !client.busy
                                        text: qsTr("Dismiss warning")
                                        onClicked: client.acknowledgeRevocationWarning(modelData.id)
                                    }
                                }
                            }

                            BodyText {
                                visible: Qt.application.version.length > 0
                                text: qsTr("Dockpipe %1").arg(Qt.application.version)
                            }
                        }
                    }
                }
            }
            RowLayout {
                spacing: 0

                NavigationPanel {
                    objectName: "wideNavigation"
                    visible: app.wideNavigation && !app.desktopFullScreen
                    Layout.preferredWidth: 224
                    Layout.fillHeight: true
                }

                StackLayout {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    currentIndex: app.remotePage

                    Item {
                        objectName: "environmentsPage"

                        ColumnLayout {
                            width: Math.max(0, Math.min(680, parent.width - 2 * app.gutter))
                            anchors.horizontalCenter: parent.horizontalCenter
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            anchors.topMargin: app.gutter
                            anchors.bottomMargin: app.gutter
                            spacing: app.pageSpacing

                            TextField {
                                id: environmentSearch

                                objectName: "environmentSearch"
                                Layout.fillWidth: true
                                Layout.minimumHeight: app.touchTarget
                                placeholderText: qsTr("Filter environments")
                                Accessible.name: placeholderText
                                EnterKey.type: Qt.EnterKeyDone
                                onAccepted: {
                                    focus = false
                                    Qt.inputMethod.hide()
                                }
                                color: app.textColor
                                placeholderTextColor: app.mutedColor
                                padding: 12

                                background: Rectangle {
                                    radius: 8
                                    color: app.backgroundColor
                                    border.width: environmentSearch.activeFocus ? 2 : 1
                                    border.color: environmentSearch.activeFocus ? app.accentColor : app.borderColor
                                }
                            }

                            BodyText {
                                visible: text.length > 0
                                text: client.message
                            }

                            BodyText {
                                visible: !client.busy && inventory.count === 0 && client.message.length === 0
                                text: client.environments.length === 0
                                    ? qsTr("No environments are available to this client.")
                                    : qsTr("No environments match the filter.")
                            }

                            ListView {
                                id: inventory

                                objectName: "environmentInventory"
                                Layout.fillWidth: true
                                Layout.fillHeight: true
                                clip: true
                                spacing: 0
                                model: {
                                    const filter = environmentSearch.text.trim().toLowerCase()
                                    return filter.length === 0 ? client.environments
                                        : client.environments.filter(environment => environment.name.toLowerCase().includes(filter))
                                }
                                Accessible.role: Accessible.List
                                Accessible.name: qsTr("Shared environments")

                                ScrollBar.vertical: ScrollBar {}

                                delegate: ItemDelegate {
                                    id: environment

                                    required property var modelData
                                    readonly property bool group: modelData.kind === "Group"

                                    width: inventory.width
                                    implicitHeight: Math.max(app.touchTarget, contentItem.implicitHeight + 2 * padding)
                                    padding: 12
                                    text: modelData.name
                                    Accessible.name: [text, group ? qsTr("Connection group") : qsTr("Machine"),
                                                      modelData.status].join(", ")
                                    onClicked: {
                                        app.selectedName = modelData.name
                                        app.selectedKind = modelData.kind
                                        app.remotePage = app.environmentDetailsPage
                                        Qt.inputMethod.hide()
                                    }

                                    background: Rectangle {
                                        color: environment.down ? app.selectionColor : "transparent"
                                        border.width: environment.visualFocus ? 1 : 0
                                        border.color: app.accentColor

                                        Rectangle {
                                            anchors.bottom: parent.bottom
                                            width: parent.width
                                            height: 1
                                            color: app.borderColor
                                        }
                                    }

                                    contentItem: RowLayout {
                                        ColumnLayout {
                                            Layout.fillWidth: true
                                            spacing: 4

                                            BodyText {
                                                text: environment.text
                                                color: app.textColor
                                                font.weight: Font.Medium
                                                Accessible.ignored: true
                                            }

                                            BodyText {
                                                text: environment.group ? qsTr("Connection group") : qsTr("Machine")
                                                font.pointSize: app.supportingSize
                                                Accessible.ignored: true
                                            }
                                        }

                                        StatusLabel {
                                            text: environment.modelData.status
                                            online: environment.modelData.online
                                        }

                                        Label {
                                            text: "›"
                                            color: app.mutedColor
                                            font.pixelSize: 22
                                            Accessible.ignored: true
                                        }
                                    }
                                }
                            }
                        }
                    }

                    DetailPage {
                        objectName: "approvalsPage"
                        heading: qsTr("Approvals")

                        ActionButton {
                            text: qsTr("‹ Settings")
                            onClicked: app.remotePage = app.settingsPage
                        }

                        BodyText {
                            text: client.hostApprovalTestAvailable
                                ? qsTr("Review the test request before approving it.")
                                : qsTr("No host approval requests are available.")
                        }

                        ActionButton {
                            Layout.fillWidth: true
                            visible: client.faceIdApprovalTestAvailable
                            text: client.hostApprovalPlatform === "darwin"
                                ? qsTr("macOS approval test")
                                : client.hostApprovalTestAvailable ? qsTr("Linux PAM test") : qsTr("Face ID test")
                            onClicked: app.openApprovalTest()
                        }
                    }

                    DetailPage {
                        objectName: "settingsPage"

                        SectionLabel {
                            text: qsTr("Network")
                        }

                        BodyText {
                            visible: text.length > 0
                            text: client.networkOrigin
                            color: app.textColor
                            padding: 12
                            wrapMode: Text.WrapAnywhere

                            background: Rectangle {
                                radius: 8
                                color: app.surfaceColor
                                border.color: app.borderColor
                            }
                        }

                        ActionButton {
                            Layout.fillWidth: true
                            visible: client.faceIdApprovalTestAvailable
                            text: qsTr("Approval diagnostics")
                            onClicked: app.remotePage = app.approvalsPage
                        }

                        ActionButton {
                            objectName: "signOut"
                            Layout.fillWidth: true
                            enabled: app.canSignOut
                            text: client.currentNetworkSaved ? qsTr("Lock network") : qsTr("Sign out")
                            onClicked: confirmSignOut.open()
                        }

                        BodyText {
                            visible: Qt.application.version.length > 0
                            text: qsTr("Dockpipe %1").arg(Qt.application.version)
                        }
                    }

                    DetailPage {
                        objectName: "environmentDetailsPage"
                        heading: app.selectedEnvironment ? app.selectedEnvironment.name : app.selectedName

                        ActionButton {
                            objectName: "backToEnvironments"
                            text: qsTr("‹ Environments")
                            onClicked: app.remotePage = app.environmentsPage
                        }

                        BodyText {
                            visible: app.selectedEnvironment === null
                            text: client.busy ? qsTr("Refreshing…") : qsTr("This environment is no longer available.")
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            visible: app.selectedEnvironment !== null

                            BodyText {
                                text: app.selectedKind === "Group" ? qsTr("Connection group") : qsTr("Machine")
                            }

                            StatusLabel {
                                text: app.selectedEnvironment ? app.selectedEnvironment.status : ""
                                online: app.selectedEnvironment ? app.selectedEnvironment.online : false
                            }
                        }

                        SectionLabel {
                            text: qsTr("Members")
                            visible: app.selectedEnvironment !== null && app.selectedKind === "Group"
                        }

                        Repeater {
                            model: app.selectedEnvironment && app.selectedEnvironment.members
                                ? app.selectedEnvironment.members : []

                            RowLayout {
                                required property var modelData

                                Layout.fillWidth: true

                                BodyText {
                                    text: parent.modelData.name
                                    color: app.textColor
                                }

                                StatusLabel {
                                    text: parent.modelData.online ? qsTr("Online") : qsTr("Offline")
                                    online: parent.modelData.online
                                }
                            }
                        }

                        SectionLabel {
                            text: qsTr("Remote permissions")
                            visible: app.selectedEnvironment !== null && app.selectedKind === "Machine"
                        }

                        Repeater {
                            model: {
                                const access = app.selectedEnvironment ? app.selectedEnvironment.access : null
                                if (!access)
                                    return []
                                return [
                                    { label: qsTr("Remote Desktop"), allowed: access.desktop_view },
                                    { label: qsTr("Browser"), allowed: access.browser },
                                    { label: qsTr("System"), allowed: access.monitoring_system },
                                    { label: qsTr("Containers"), allowed: access.monitoring_containers }
                                ].filter(feature => feature.allowed)
                            }

                            BodyText {
                                required property var modelData
                                text: modelData.label
                                color: app.textColor
                            }
                        }
                    }

                    RemoteWorkflowsPage {
                        onEnrollRequested: enrollmentDialog.checkAvailability(true)
                        id: workflowPage

                        objectName: "workflowsPage"
                        theme: app
                        active: app.remotePage === app.workflowsPage
                        signedIn: client.signedIn
                    }

                    RemoteResourcesPage {
                        id: workspacePage

                        theme: app
                        section: app.resourceSection
                        signedIn: client.signedIn
                        active: app.remotePage === app.resourcesPage && client.signedIn
                    }

                    RemoteAppsPage {
                        id: appsView

                        theme: app
                        active: app.remotePage === app.appsPage
                        signedIn: client.signedIn
                        onOpenBrowser: (target, url) => {
                            browser.openFromApp(target, url)
                            app.remotePage = app.browserPage
                        }
                        onOpenDesktop: target => {
                            app.desktopHandoffNode = target.node
                            app.desktopHandoffFingerprint = target.fingerprint
                            app.remotePage = app.desktopPage
                        }
                    }

                    RemoteBrowserPage {
                        id: browser
                        objectName: "mobileBrowserPage"

                        theme: app
                        active: app.remotePage === app.browserPage
                        signedIn: client.signedIn
                    }

                    Item {
                        MobileDesktopPane {
                            id: desktopPane

                            anchors.fill: parent
                            anchors.margins: fullScreen || app.desktopLandscape ? 0 : app.gutter
                            theme: app
                            pageActive: client.signedIn && app.remotePage === app.desktopPage
                            landscapeActionsHost: app.desktopLandscape ? landscapeDesktopActions : null
                            preferredNode: app.desktopHandoffNode || (app.machineContext ? app.machineContext.node : "")
                            preferredFingerprint: app.desktopHandoffFingerprint || (app.machineContext ? app.machineContext.fingerprint : "")
                        }
                    }

                    RemoteContainersPage {
                        id: containerPage
                        theme: app
                        signedIn: client.signedIn
                        active: app.showingContainers
                        machineContext: app.machineContext
                    }
                }
            }
        }

        MobileSubnav {
            Layout.fillWidth: true
            visible: client.signedIn && app.useBottomTools && !app.showingDetail && !Qt.inputMethod.visible
                && (app.showingGit || app.showingWorkflows || app.showingContainers)
            theme: app
            currentKey: app.showingGit ? workspacePage.gitMode
                : app.showingWorkflows ? (workflowPage.history ? "activity" : "catalog") : containerPage.category
            items: {
                if (app.showingGit) {
                    return [
                        { key: "changes", title: qsTr("Changes"), glyph: "git" },
                        { key: "history", title: qsTr("History"), glyph: "history" }
                    ]
                }
                if (app.showingWorkflows) {
                    return [
                        { key: "catalog", title: qsTr("Catalog"), glyph: "apps" },
                        { key: "activity", title: qsTr("Activity"), glyph: "system" }
                    ]
                }
                return [
                    { key: "container", title: qsTr("Containers"), glyph: "containers" },
                    { key: "network", title: qsTr("Networks"), glyph: "environments" },
                    { key: "volume", title: qsTr("Volumes"), glyph: "storage" }
                ]
            }
            enabled: app.showingWorkflows ? workflowPage.refreshAvailable
                : app.showingContainers ? !containerPage.locked : !workspacePage.savingGit
            onSelected: key => {
                if (app.showingGit)
                    workspacePage.setGitMode(key)
                else if (app.showingWorkflows)
                    workflowPage.showList(key === "activity")
                else if (app.showingContainers)
                    containerPage.category = key
            }
        }
    }

    component NavigationPanel: ScrollView {
        id: navigation

        property bool drawerMode: false

        clip: true
        contentWidth: availableWidth
        ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

        background: Rectangle {
            color: app.surfaceColor
        }

        ColumnLayout {
            width: navigation.availableWidth
            spacing: 2

            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: 14
                Layout.rightMargin: 8
                Layout.topMargin: 6
                Layout.bottomMargin: 4

                Image {
                    Layout.preferredWidth: 24
                    Layout.preferredHeight: 24
                    source: "qrc:/dockpipe/dockpipe-launcher.png"
                    fillMode: Image.PreserveAspectFit
                }

                SectionLabel {
                    text: app.title
                }

                ActionButton {
                    visible: navigation.drawerMode
                    text: "×"
                    Accessible.name: qsTr("Close navigation")
                    onClicked: navigationDrawer.close()
                }
            }

            ItemDelegate {
                id: drawerMachine
                objectName: "switchMachineContext"
                enabled: app.machineSwitchAvailable
                Layout.fillWidth: true
                Layout.leftMargin: 8
                Layout.rightMargin: 8
                text: app.machineContext ? app.machineContext.node : qsTr("Switch machine")
                Accessible.name: qsTr("Switch machine")
                implicitHeight: Math.max(app.touchTarget, implicitContentHeight + 18)
                horizontalPadding: 12

                contentItem: RowLayout {
                    spacing: 12

                    MobileNavigationGlyph {
                        glyph: "machine"
                        ink: app.accentColor
                    }

                    Label {
                        Layout.fillWidth: true
                        text: drawerMachine.text
                        textFormat: Text.PlainText
                        elide: Text.ElideRight
                        color: app.textColor
                    }

                    Label {
                        text: "›"
                        color: app.mutedColor
                        Accessible.ignored: true
                    }
                }

                background: Rectangle {
                    radius: 10
                    color: app.selectionColor
                    border.color: parent.visualFocus ? app.accentColor : "transparent"
                }

                onClicked: {
                    navigationDrawer.close()
                    machineDialog.open()
                }
            }

            ActionButton {
                objectName: "enableApprovalAlerts"
                visible: approvals.alertsSupported() && client.signedIn
                enabled: !approvals.busy && !approvals.registered && approvals.registrationAttempts === 0
                Layout.fillWidth: true
                text: approvals.registered ? qsTr("Approval notifications enabled") : qsTr("Enable approval notifications")
                onClicked: {
                    navigationDrawer.close()
                    approvals.registrationAttempts = 45
                    approvals.enableAlerts()
                }
            }

            ActionButton {
                objectName: "switchSavedNetwork"
                visible: client.currentNetworkSaved
                enabled: app.canSignOut
                Layout.fillWidth: true
                Layout.leftMargin: 8
                Layout.rightMargin: 8
                horizontalAlignment: Text.AlignLeft
                text: qsTr("Switch network")
                onClicked: {
                    navigationDrawer.close()
                    confirmSignOut.open()
                }
            }

            ActionButton {
                visible: app.showingWorkspace && !app.showingDetail
                objectName: "switchWorkspace"
                enabled: workspacePage.canSwitchWorkspace
                Layout.fillWidth: true
                Layout.leftMargin: 8
                Layout.rightMargin: 8
                horizontalAlignment: Text.AlignLeft
                text: workspacePage.workspaceMachine.length > 0 && workspacePage.canLoad
                    ? workspacePage.workspaceName : qsTr("Switch workspace")
                Accessible.name: qsTr("Switch workspace")
                onClicked: {
                    navigationDrawer.close()
                    workspacePage.openWorkspacePicker()
                }
            }

            Rectangle {
                Layout.fillWidth: true
                Layout.leftMargin: 16
                Layout.rightMargin: 16
                Layout.topMargin: 7
                Layout.bottomMargin: 4
                implicitHeight: 1
                color: app.borderColor
            }

            Repeater {
                model: [
                    { key: "apps", page: app.appsPage, title: qsTr("Apps") },
                    { key: "workflows", page: app.workflowsPage, title: qsTr("Workflows") },
                    { key: "environments", page: app.environmentsPage, title: qsTr("Environments") },
                    { key: "containers", page: app.containersPage, title: qsTr("Containers") },
                    { key: "system", page: app.resourcesPage, title: qsTr("System") },
                    { key: "files", page: app.resourcesPage, title: qsTr("Files") },
                    { key: "git", page: app.resourcesPage, title: qsTr("Git") },
                    { key: "browser", page: app.browserPage, title: qsTr("Browser") },
                    { key: "terminal", page: app.resourcesPage, title: qsTr("Terminal") },
                    { key: "desktop", page: app.desktopPage, title: qsTr("Remote Desktop") },
                    { key: "packages", title: qsTr("Packages") },
                    { key: "settings", page: app.settingsPage, title: qsTr("Settings") }
                ]

                ActionButton {
                    id: navigationEntry

                    required property var modelData

                    objectName: "navigate-" + modelData.key
                    enabled: modelData.page !== undefined && !workspacePage.savingGit
                    Layout.fillWidth: true
                    Layout.leftMargin: 8
                    Layout.rightMargin: 8
                    horizontalAlignment: Text.AlignLeft
                    text: modelData.title
                    font.pointSize: app.bodySize
                    font.weight: selected ? Font.Medium : Font.Normal
                    selected: (app.remotePage === modelData.page
                            && (modelData.page !== app.resourcesPage || modelData.key === app.resourceSection))
                        || (modelData.page === app.environmentsPage && app.remotePage === app.environmentDetailsPage)
                        || (modelData.page === app.settingsPage && app.remotePage === app.approvalsPage)
                    Accessible.selected: selected
                    Accessible.description: enabled ? "" : qsTr("Unavailable in the mobile preview")

                    contentItem: RowLayout {
                        spacing: 12

                        MobileNavigationGlyph {
                            glyph: navigationEntry.modelData.key
                            ink: !navigationEntry.enabled ? app.disabledColor
                                : navigationEntry.selected ? app.accentColor : app.mutedColor
                        }

                        Label {
                            Layout.fillWidth: true
                            text: navigationEntry.text
                            font: navigationEntry.font
                            color: navigationEntry.enabled ? app.textColor : app.disabledColor
                            textFormat: Text.PlainText
                            elide: Text.ElideRight
                        }
                    }

                    background: Rectangle {
                        radius: 8
                        color: {
                            if (navigationEntry.selected)
                                return app.selectionColor
                            return navigationEntry.down ? app.backgroundColor : "transparent"
                        }
                        border.width: navigationEntry.visualFocus ? 2 : 0
                        border.color: app.accentColor

                    }

                    onClicked: {
                        const destination = modelData
                        const navigate = () => {
                            if (destination.page === app.resourcesPage)
                                app.resourceSection = destination.key
                            if (destination.page === app.desktopPage && app.remotePage !== app.desktopPage) {
                                app.desktopHandoffNode = ""
                                app.desktopHandoffFingerprint = ""
                            }
                            app.remotePage = destination.page
                            navigationDrawer.close()
                        }
                        navigationDrawer.close()
                        if (app.showingFile)
                            workspacePage.leaveFile(navigate)
                        else
                            navigate()
                    }
                }
            }

        }
    }

    component DetailPage: ScrollView {
        id: page

        property string heading
        default property alias actions: pageActions.data

        clip: true
        contentWidth: availableWidth
        ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

        Item {
            implicitWidth: page.availableWidth
            implicitHeight: pageContent.implicitHeight + 2 * app.gutter

            ColumnLayout {
                id: pageContent

                y: app.gutter
                width: Math.max(0, Math.min(640, parent.width - 2 * app.gutter))
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: app.pageSpacing

                PageTitle {
                    visible: page.heading.length > 0
                    text: page.heading
                }

                ColumnLayout {
                    id: pageActions

                    Layout.fillWidth: true
                    spacing: app.pageSpacing
                }
            }
        }
    }

    component SectionLabel: BodyText {
        color: app.textColor
        font.weight: Font.DemiBold
        Accessible.role: Accessible.Heading
    }

    component StatusLabel: Label {
        property bool online: false

        padding: 6
        font.pointSize: 10
        color: online ? app.onlineColor : app.mutedColor
        textFormat: Text.PlainText

        background: Rectangle {
            radius: 6
            color: online ? "#234331" : "#283341"
        }
    }

    component PageTitle: Label {
        Layout.fillWidth: true
        color: app.textColor
        font.pointSize: app.headingSize
        font.weight: Font.DemiBold
        wrapMode: Text.Wrap
        textFormat: Text.PlainText
        Accessible.role: Accessible.Heading
    }

    component BodyText: Label {
        Layout.fillWidth: true
        color: app.mutedColor
        font.pointSize: app.bodySize
        wrapMode: Text.Wrap
        textFormat: Text.PlainText
    }

    component ActionButton: DockpipeActionButton {
        theme: app
    }
}
