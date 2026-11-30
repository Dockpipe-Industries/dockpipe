import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: page

    required property var theme
    required property bool active
    required property bool signedIn

    property var apps: []
    property var selected: null
    property var run: null
    property var pendingRuns: ({})
    property string requestedApp
    property var requestedTarget: null
    property string requestedProfile
    property string pendingAction
    property bool catalogNeeded: false
    property string message
    property int missedStatus: 0
    readonly property int maxMissedStatus: 10

    readonly property bool running: run !== null && (run.status === "" || run.status === "queued" || run.status === "running")
    readonly property bool launching: transport.busy && pendingAction === "launch"
    readonly property bool refreshAvailable: signedIn && !transport.busy
    readonly property bool originalLaunchTargetCurrent: run !== null && Boolean(run.retryTarget) && selected !== null
        && selected.target.node === run.retryTarget.node
        && selected.target.fingerprint === run.retryTarget.fingerprint
        && selected.target.generation === run.retryTarget.generation
    readonly property bool originalPresentationCurrent: run !== null && Boolean(run.presentation) && selected !== null
        && selected.target.node === run.presentation.target.node
        && selected.target.fingerprint === run.presentation.target.fingerprint
        && selected.target.generation === run.presentation.target.generation
        && selected.kind === run.presentation.kind && selected.url === run.presentation.url

    Connections {
        target: page.theme
        function onMachineContextChanged() {
            if (page.selected && !page.run && !page.theme.matchesMachine(page.selected.target, page.theme.machineContext))
                page.showList()
        }
    }

    signal openBrowser(var target, string url)
    signal openDesktop(var target)

    function appKey(app) {
        return app ? JSON.stringify([app.target.node, app.target.fingerprint, app.profile]) : ""
    }

    function selectApp(app) {
        selected = app
        run = pendingRuns[appKey(app)] || null
        message = ""
        missedStatus = 0
        if (run)
            refreshStatus()
    }

    function rememberRun(key, details) {
        if (!key || !details || !details.id)
            return

        if (!details.status || details.status === "queued" || details.status === "running")
            pendingRuns[key] = details
        else
            delete pendingRuns[key]
    }

    function send(intent) {
        if (transport.busy || !signedIn)
            return

        requestedApp = appKey(selected)
        requestedTarget = intent.target || null
        requestedProfile = intent.profile || ""
        pendingAction = intent.action
        transport.requestApp(intent)
    }

    function requestCatalog() {
        if (!catalogNeeded || !active || !signedIn || selected !== null || transport.busy)
            return

        catalogNeeded = false
        send({ action: "list" })
    }

    function showList() {
        if (launching)
            return

        selected = null
        run = null
        message = ""
        missedStatus = 0
        transport.reset()
        catalogNeeded = true
        requestCatalog()
    }

    function refreshStatus() {
        if (run !== null)
            send({ action: "status", id: run.id, machine: run.machine })
    }

    function locationText(kind) {
        switch (kind) {
        case "desktop": return qsTr("Opens on the machine’s desktop")
        case "web": return qsTr("Opens a web service on the machine")
        default: return qsTr("Runs in the background")
        }
    }

    onActiveChanged: {
        if (!active || !signedIn)
            return

        if (selected === null) {
            catalogNeeded = true
            requestCatalog()
        } else if (running) {
            refreshStatus()
        }
    }

    onSignedInChanged: {
        if (!signedIn) {
            selected = null
            pendingRuns = ({})
            apps = []
            run = null
            message = ""
            missedStatus = 0
            catalogNeeded = false
            transport.reset()
        }
    }

    ResourceViewClient {
        id: transport

        onChanged: {
            if (!busy && page.catalogNeeded)
                Qt.callLater(page.requestCatalog)
        }

        onCompleted: {
            if (!page.signedIn)
                return

            const reply = transport.result
            page.message = reply.message || ""
            switch (page.pendingAction) {
            case "list":
                page.apps = reply.apps || []
                break
            case "launch":
            case "retry":
                if (reply.run && reply.run.id
                        && (page.pendingAction === "launch" || (page.run && reply.run.id === page.run.id))) {
                    if (page.pendingAction === "launch" && page.selected && page.requestedTarget) {
                        reply.run.presentation = {
                            target: page.requestedTarget,
                            kind: page.selected.kind,
                            url: page.selected.url
                        }
                    } else if (page.run && page.run.presentation) {
                        reply.run.presentation = page.run.presentation
                    }
                    if (!reply.run.status) {
                        reply.run.retryTarget = page.requestedTarget
                        reply.run.retryProfile = page.requestedProfile
                    }
                    page.rememberRun(page.requestedApp, reply.run)
                    page.run = reply.run
                    page.missedStatus = 0
                }
                break
            case "status":
                if (page.run && reply.run && reply.run.id === page.run.id) {
                    const update = reply.run.logObserved ? reply.run : Object.assign({}, reply.run, {
                        log: page.run.log,
                        truncated: page.run.truncated
                    })
                    update.presentation = page.run.presentation
                    page.rememberRun(page.requestedApp, update)
                    page.run = update
                    page.missedStatus = 0
                } else {
                    page.missedStatus += 1
                }
                break
            }
        }
    }

    Timer {
        interval: 2000
        repeat: true
        running: page.active && page.signedIn && page.running && page.missedStatus < page.maxMissedStatus
        onTriggered: page.refreshStatus()
    }

    ColumnLayout {
        width: Math.max(0, Math.min(720, parent.width - 2 * page.theme.gutter))
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: page.theme.gutter
        anchors.bottomMargin: page.theme.gutter
        spacing: page.theme.pageSpacing

        AppButton {
            visible: page.selected !== null
            enabled: !transport.busy
            text: qsTr("All apps")
            onClicked: page.showList()
        }

        Label {
            Layout.fillWidth: true
            visible: text.length > 0
            text: transport.busy && page.pendingAction === "list" ? qsTr("Loading apps…") : page.message
            textFormat: Text.PlainText
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        Label {
            Layout.fillWidth: true
            visible: page.selected === null && inventory.count === 0 && !transport.busy && page.message.length === 0
            text: page.theme.machineContext ? qsTr("No apps are available on this machine.")
                : qsTr("No available machines grant access to a published app.")
            wrapMode: Text.Wrap
            color: page.theme.mutedColor
        }

        ListView {
            id: inventory

            objectName: "remoteAppsList"
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.selected === null
            clip: true
            model: page.apps.filter(entry => page.theme.matchesMachine(entry.target, page.theme.machineContext))
            spacing: 0
            ScrollBar.vertical: ScrollBar {}

            delegate: ItemDelegate {
                id: appRow

                required property var modelData

                width: inventory.width
                enabled: !transport.busy
                implicitHeight: Math.max(page.theme.touchTarget, contentItem.implicitHeight + 2 * padding)
                padding: 12
                text: modelData.title
                Accessible.description: qsTr("Run on %1").arg(modelData.target.node)
                onClicked: page.selectApp(modelData)

                background: Rectangle {
                    color: appRow.down ? page.theme.selectionColor : "transparent"
                    border.width: appRow.visualFocus ? 1 : 0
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

                        AppText {
                            text: appRow.text
                            color: page.theme.textColor
                            font.weight: Font.Medium
                        }

                        AppText {
                            text: qsTr("Run on %1").arg(appRow.modelData.target.node)
                            font.pointSize: page.theme.supportingSize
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
            id: details

            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: page.selected !== null
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: details.availableWidth
                spacing: 12

                AppText {
                    text: page.selected ? page.selected.title : ""
                    color: page.theme.textColor
                    font.pointSize: 16
                    font.weight: Font.DemiBold
                    Accessible.role: Accessible.Heading
                }

                AppText {
                    text: page.selected ? qsTr("Run on %1").arg(page.selected.target.node) : ""
                }

                AppText {
                    text: page.selected ? page.locationText(page.selected.kind) : ""
                }

                AppButton {
                    objectName: "launchRemoteApp"
                    Layout.fillWidth: true
                    visible: page.run === null
                    enabled: page.selected !== null && !transport.busy
                    highlighted: true
                    text: transport.busy ? qsTr("Launching…") : qsTr("Launch")
                    onClicked: page.send({ action: "launch", target: page.selected.target, profile: page.selected.profile })
                }

                AppText {
                    visible: page.run !== null
                    text: {
                        if (!page.run)
                            return ""
                        if (!page.run.status)
                            return qsTr("Launch unconfirmed on %1").arg(page.run.machine)
                        return qsTr("%1 on %2").arg(page.theme.workflowStatus(page.run.status)).arg(page.run.machine)
                    }
                    color: page.theme.textColor
                    font.weight: Font.DemiBold
                }

                AppText {
                    visible: page.run !== null && !page.run.status
                    text: page.run ? qsTr("Run ID  %1").arg(page.run.id) : ""
                }

                AppButton {
                    visible: page.run !== null && page.running
                    enabled: !transport.busy
                    text: qsTr("Check status")
                    onClicked: {
                        page.missedStatus = 0
                        page.refreshStatus()
                    }
                }

                AppButton {
                    visible: page.run !== null && !page.run.status && Boolean(page.run.retryTarget)
                        && (!page.originalLaunchTargetCurrent || page.missedStatus >= page.maxMissedStatus)
                    enabled: !transport.busy
                    text: page.originalLaunchTargetCurrent ? qsTr("Retry original launch") : qsTr("Check original launch")
                    onClicked: {
                        if (page.originalLaunchTargetCurrent) {
                            page.send({ action: "retry", id: page.run.id,
                                        target: page.run.retryTarget, profile: page.run.retryProfile })
                        } else {
                            page.refreshStatus()
                        }
                    }
                }

                AppButton {
                    visible: page.originalPresentationCurrent && page.selected.kind !== "background"
                        && (page.run.status === "running" || page.run.status === "success")
                    text: page.selected && page.selected.kind === "desktop"
                        ? qsTr("Open Remote Desktop") : qsTr("Open in Browser")
                    onClicked: {
                        if (page.selected.kind === "desktop")
                            page.openDesktop(page.selected.target)
                        else
                            page.openBrowser(page.selected.target, page.selected.url)
                    }
                }

                AppText {
                    visible: page.run !== null && page.run.truncated
                    text: qsTr("Only part of the run log is shown.")
                }

                AppText {
                    visible: text.length > 0
                    text: page.run ? page.run.log : ""
                    font.family: "monospace"
                    color: page.theme.textColor
                    padding: 12
                    Accessible.name: qsTr("App run log")

                    background: Rectangle {
                        radius: 8
                        color: page.theme.surfaceColor
                        border.color: page.theme.borderColor
                    }
                }
            }
        }
    }

    component AppText: Label {
        Layout.fillWidth: true
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        color: page.theme.mutedColor
    }

    component AppButton: DockpipeActionButton {
        theme: page.theme
    }
}
