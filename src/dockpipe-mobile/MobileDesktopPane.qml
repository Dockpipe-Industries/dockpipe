import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtCore

ColumnLayout {
    id: pane

    required property var theme
    required property bool pageActive
    property string preferredNode
    property string preferredFingerprint
    property bool keyboardVisible: false
    property bool scrollMode: false
    property string inputMessage
    property Item landscapeActionsHost
    property bool fullScreen: false

    readonly property bool running: desktop.state === "running"
    readonly property string machineName: selectedTarget ? selectedTarget.target.node : ""
    readonly property real actionWidth: sessionActions.implicitWidth

    readonly property var selectedTarget: machine.currentIndex >= 0 ? desktop.targets[machine.currentIndex] : null

    readonly property bool foreground: pageActive && Qt.application.state === Qt.ApplicationActive
    readonly property bool sessionActive: desktop.state === "opening" || desktop.state === "running"
                                           || desktop.state === "closing"

    function selectPreferredTarget() {
        if (sessionActive)
            return

        const targets = desktop.targets
        let selected = -1
        if (preferredNode.length > 0 || preferredFingerprint.length > 0) {
            selected = targets.findIndex(entry => entry.target.node === preferredNode
                                         && entry.target.fingerprint === preferredFingerprint)
        } else if (targets.length === 1) {
            selected = 0
        }

        machine.currentIndex = selected
    }

    onPreferredNodeChanged: Qt.callLater(selectPreferredTarget)
    onPreferredFingerprintChanged: Qt.callLater(selectPreferredTarget)

    function hideKeyboard() {
        if (!keyboardVisible)
            return

        touch.flushClick()
        keyboardVisible = false
        keyboardEntry.clear()
        keyboardEntry.focus = false
        Qt.inputMethod.hide()
    }

    function toggleKeyboard() {
        if (keyboardVisible) {
            hideKeyboard()
            return
        }

        touch.flushClick()
        keyboardVisible = true
        keyboardEntry.forceActiveFocus()
        Qt.inputMethod.show()
    }

    function enterFullScreen() {
        fullScreen = true
        if (!desktopPreferences.hideFullScreenHint)
            fullScreenHintTimer.restart()
    }

    function exitFullScreen() {
        touch.deferredClick.stop()
        fullScreenHintTimer.stop()
        fullScreen = false
    }

    onPageActiveChanged: {
        if (!pageActive)
            exitFullScreen()
    }

    Settings {
        id: desktopPreferences

        category: "RemoteDesktop"
        property bool hideFullScreenHint: false
    }

    Timer {
        id: fullScreenHintTimer

        interval: 6500
    }

    spacing: 6

    Label {
        Layout.fillWidth: true
        visible: pane.running && !pane.fullScreen && !pane.landscapeActionsHost
        text: desktop.control ? qsTr("Control") : qsTr("View only")
        color: pane.theme.mutedColor
    }

    GridLayout {
        Layout.fillWidth: true
        visible: desktop.state !== "running"
        columns: pane.width < 450 ? 2 : 3
        columnSpacing: 8
        rowSpacing: 6

        DockpipeTargetPicker {
            id: machine
            objectName: "desktopMachine"
            Layout.fillWidth: true
            Layout.columnSpan: pane.width < 450 ? 2 : 1
            Layout.minimumHeight: pane.theme.touchTarget
            enabled: !pane.sessionActive && !desktop.loadingTargets
            model: desktop.targets.map(entry => entry.target.node)
            theme: pane.theme
            contextLabel: qsTr("Machine")
            displayText: currentIndex < 0 ? qsTr("Select a machine") : currentText
            onCurrentIndexChanged: {
                if (controlMode)
                    controlMode.checked = false
            }
        }

        DockpipeActionButton {
            theme: pane.theme
            text: qsTr("Refresh")
            Layout.fillWidth: pane.width < 450
            enabled: pane.pageActive && !pane.sessionActive && !desktop.loadingTargets
            onClicked: desktop.loadTargets()
        }

        DockpipeActionButton {
            objectName: "desktopConnection"
            theme: pane.theme
            text: {
                if (pane.sessionActive)
                    return qsTr("Disconnect")
                if (controlMode.checked)
                    return qsTr("Connect with control")
                return qsTr("Connect to view")
            }
            Layout.fillWidth: pane.width < 450
            highlighted: true
            enabled: desktop.state !== "closing"
                     && (pane.sessionActive || (pane.foreground && machine.currentIndex >= 0
                                                && !desktop.loadingTargets))
            onClicked: {
                if (pane.sessionActive)
                    desktop.disconnectDesktop()
                else
                    desktop.openDesktop(pane.selectedTarget, controlMode.visible && controlMode.checked)
            }
        }
    }

    CheckBox {
        id: controlMode

        Layout.fillWidth: true
        visible: !!pane.selectedTarget && pane.selectedTarget.input === true && !pane.sessionActive
        text: qsTr("Control with touch and keyboard")
        Layout.minimumHeight: pane.theme.touchTarget
        palette.windowText: pane.theme.textColor
    }

    Item {
        id: portraitActions

        Layout.fillWidth: true
        Layout.preferredHeight: pane.theme.touchTarget
        visible: pane.running && !pane.fullScreen && !pane.landscapeActionsHost
    }

    RowLayout {
        id: sessionActions

        parent: pane.landscapeActionsHost || portraitActions
        anchors.fill: parent
        visible: pane.running && !pane.fullScreen
        spacing: 4

        SessionButton {
            theme: pane.theme
            visible: desktop.control
            text: qsTr("Keyboard")
            selected: pane.keyboardVisible
            onClicked: pane.toggleKeyboard()
        }

        SessionButton {
            objectName: "enterDesktopFullScreen"
            theme: pane.theme
            text: qsTr("Full screen")
            onClicked: pane.enterFullScreen()
        }

        SessionButton {
            id: desktopOptions

            theme: pane.theme
            text: "•••"
            Accessible.name: qsTr("Desktop options")
            onClicked: desktopMenu.open()

            Menu {
                id: desktopMenu

                y: desktopOptions.height

                MenuItem {
                    text: qsTr("Fit to screen")
                    onTriggered: desktop.resetView()
                }

                MenuItem {
                    visible: desktop.control
                    height: visible ? implicitHeight : 0
                    text: qsTr("Scroll mode")
                    checkable: true
                    checked: pane.scrollMode
                    onTriggered: pane.scrollMode = checked
                }
            }
        }

        Item {
            Layout.fillWidth: true
        }

        SessionButton {
            theme: pane.theme
            text: qsTr("End")
            Accessible.name: qsTr("Disconnect remote desktop")
            onClicked: desktop.disconnectDesktop()
        }
    }

    component SessionButton: DockpipeActionButton {
        horizontalPadding: pane.width < 360 ? 6 : 12
        font.pointSize: pane.width < 360 ? 10 : 11
    }

    Label {
        Layout.fillWidth: true
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
        textFormat: Text.PlainText
        text: {
            if (desktop.message.length > 0)
                return desktop.message
            if (desktop.loadingTargets)
                return qsTr("Finding available desktops…")
            if (desktop.state === "opening")
                return qsTr("Connecting to the host…")
            if (desktop.state === "closing")
                return qsTr("Disconnecting…")
            if (desktop.targets.length === 0)
                return qsTr("No available machines grant remote desktop access.")
            if (pane.preferredNode.length > 0 && machine.currentIndex < 0)
                return qsTr("The desktop for this app is unavailable. Choose an available machine.")
            return ""
        }
        visible: text.length > 0
    }

    MobileDesktopClient {
        id: desktop
        objectName: "desktopViewport"
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.minimumHeight: 64
        pageActive: pane.pageActive
        Accessible.name: qsTr("Remote desktop display")
        Keys.onEscapePressed: {
            if (pane.fullScreen)
                pane.exitFullScreen()
        }
        onCatalogChanged: Qt.callLater(pane.selectPreferredTarget)
        onSessionChanged: {
            if (!pane.running)
                pane.exitFullScreen()
            if (control)
                return

            pane.hideKeyboard()
            pane.scrollMode = false
            pane.inputMessage = ""
        }

        Rectangle {
            anchors.fill: parent
            visible: !pane.sessionActive
            color: pane.theme.backgroundColor
        }

        MouseArea {
            id: touch

            anchors.fill: parent
            enabled: (desktop.control || pane.fullScreen) && desktop.frameAvailable && !pinch.active
            acceptedButtons: Qt.LeftButton | Qt.RightButton

            property point start
            property point previous
            property double lastMotion
            property bool leftPress
            property bool dragging
            property bool handled
            property bool gestureScroll
            property alias deferredClick: singleTap

            Timer {
                id: singleTap

                property point position
                interval: Qt.styleHints.mouseDoubleClickInterval
                onTriggered: {
                    if (desktop.control && pane.fullScreen)
                        desktop.clickAt(position.x, position.y, 0)
                }
            }

            function flushClick() {
                if (!singleTap.running)
                    return

                singleTap.stop()
                if (desktop.control && pane.fullScreen)
                    desktop.clickAt(singleTap.position.x, singleTap.position.y, 0)
            }

            function motion(point) {
                if (gestureScroll) {
                    desktop.scrollAt(start.x, start.y, Math.round(point.x - previous.x),
                                     Math.round(point.y - previous.y))
                } else {
                    desktop.moveAt(point.x, point.y)
                }
                lastMotion = Date.now()
                previous = point
            }

            onPressed: mouse => {
                if (leftPress && mouse.button !== Qt.LeftButton)
                    return

                if (!pane.fullScreen && !desktop.containsFramePoint(mouse.x, mouse.y)) {
                    mouse.accepted = false
                    return
                }

                leftPress = mouse.button === Qt.LeftButton
                start = Qt.point(mouse.x, mouse.y)
                previous = start
                lastMotion = 0
                dragging = false
                handled = false
                gestureScroll = pane.scrollMode
            }

            onPositionChanged: mouse => {
                if (!desktop.control || !leftPress || !pressed || handled || !desktop.containsFramePoint(start.x, start.y))
                    return

                const point = Qt.point(mouse.x, mouse.y)
                if (!dragging) {
                    if (Math.hypot(point.x - start.x, point.y - start.y) < 8)
                        return

                    flushClick()
                    dragging = true
                    if (!gestureScroll)
                        desktop.buttonAt(start.x, start.y, true)
                }

                if (Date.now() - lastMotion >= 30)
                    motion(point)
            }

            onPressAndHold: mouse => {
                if (!desktop.control || dragging || gestureScroll || (leftPress && mouse.button !== Qt.LeftButton))
                    return

                flushClick()
                handled = true
                desktop.clickAt(mouse.x, mouse.y, 1)
            }

            onReleased: mouse => {
                if (leftPress && mouse.button !== Qt.LeftButton)
                    return

                leftPress = false
                if (handled || !desktop.control)
                    return

                if (dragging) {
                    motion(Qt.point(mouse.x, mouse.y))
                    if (!gestureScroll)
                        desktop.buttonAt(mouse.x, mouse.y, false)
                } else if (!gestureScroll && pane.fullScreen && mouse.button === Qt.LeftButton) {
                    flushClick()
                    singleTap.position = Qt.point(mouse.x, mouse.y)
                    singleTap.restart()
                } else if (!gestureScroll) {
                    flushClick()
                    desktop.clickAt(mouse.x, mouse.y, mouse.button === Qt.RightButton ? 1 : 0)
                }
            }

            onDoubleClicked: mouse => {
                mouse.accepted = pane.fullScreen && !dragging && mouse.button === Qt.LeftButton
                if (!mouse.accepted)
                    return

                handled = true
                pane.exitFullScreen()
            }

            onCanceled: {
                if (dragging && !gestureScroll)
                    desktop.releaseInput()
                dragging = false
                leftPress = false
            }

            onWheel: wheel => {
                if (!desktop.control || !desktop.containsFramePoint(wheel.x, wheel.y))
                    return

                const pixel = wheel.pixelDelta
                desktop.scrollAt(wheel.x, wheel.y, pixel.x || Math.round(wheel.angleDelta.x / 8),
                                 pixel.y || Math.round(wheel.angleDelta.y / 8))
            }
        }

        PinchHandler {
            id: pinch

            target: null
            enabled: desktop.frameAvailable
            minimumPointCount: 2
            maximumPointCount: 2
            grabPermissions: PointerHandler.CanTakeOverFromItems

            property real previousScale: 1
            property point previousTranslation

            function applyGesture() {
                if (!active)
                    return

                const delta = Qt.point(activeTranslation.x - previousTranslation.x,
                                       activeTranslation.y - previousTranslation.y)
                touch.flushClick()
                desktop.transformView(activeScale / previousScale,
                                      Qt.point(centroid.position.x - delta.x, centroid.position.y - delta.y), delta)
                previousScale = activeScale
                previousTranslation = activeTranslation
            }

            onActiveChanged: {
                previousScale = 1
                previousTranslation = Qt.point(0, 0)
            }
            onActiveScaleChanged: Qt.callLater(applyGesture)
            onActiveTranslationChanged: Qt.callLater(applyGesture)
        }

        RowLayout {
            anchors.top: parent.top
            anchors.right: parent.right
            anchors.margins: 8
            visible: pane.fullScreen

            DockpipeActionButton {
                theme: pane.theme
                visible: desktop.control
                text: qsTr("Keyboard")
                selected: pane.keyboardVisible
                onClicked: pane.toggleKeyboard()
            }

            DockpipeActionButton {
                objectName: "exitDesktopFullScreen"
                theme: pane.theme
                text: qsTr("Exit full screen")
                onClicked: pane.exitFullScreen()
            }
        }

        Rectangle {
            objectName: "desktopFullScreenHint"
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.bottom: parent.bottom
            anchors.bottomMargin: 12
            width: Math.min(parent.width - 24, 416)
            height: hintContent.implicitHeight + 16
            visible: pane.fullScreen && fullScreenHintTimer.running && !pane.keyboardVisible
            radius: 12
            color: pane.theme.surfaceColor
            border.color: pane.theme.borderColor

            ColumnLayout {
                id: hintContent

                anchors.fill: parent
                anchors.margins: 8
                spacing: 4

                Label {
                    Layout.fillWidth: true
                    Layout.leftMargin: 8
                    text: qsTr("Double-tap the desktop to exit full screen.")
                    color: pane.theme.textColor
                    wrapMode: Text.Wrap
                    Accessible.role: Accessible.AlertMessage
                }

                RowLayout {
                    Layout.fillWidth: true

                    DockpipeActionButton {
                        theme: pane.theme
                        text: qsTr("Don’t show again")
                        onClicked: {
                            desktopPreferences.hideFullScreenHint = true
                            fullScreenHintTimer.stop()
                        }
                    }

                    Item {
                        Layout.fillWidth: true
                    }

                    DockpipeActionButton {
                        theme: pane.theme
                        text: qsTr("Dismiss")
                        onClicked: fullScreenHintTimer.stop()
                    }
                }
            }
        }
    }

    Label {
        Layout.fillWidth: true
        visible: pane.keyboardVisible && pane.inputMessage.length > 0
        text: pane.inputMessage
        color: pane.theme.mutedColor
        wrapMode: Text.Wrap
    }

    RowLayout {
        Layout.fillWidth: true
        visible: pane.keyboardVisible && desktop.control

        TextField {
            id: keyboardEntry

            objectName: "desktopKeyboard"
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.minimumHeight: pane.theme.touchTarget
            placeholderText: qsTr("Type into desktop")
            inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase | Qt.ImhSensitiveData
            maximumLength: 256

            function sendCommittedText() {
                if (inputMethodComposing)
                    return false
                if (text.length === 0)
                    return true

                if (!desktop.typeText(text)) {
                    pane.inputMessage = qsTr("Could not send that text. Use short entries and a US keyboard layout.")
                    return false
                }

                clear()
                pane.inputMessage = ""
                return true
            }

            onTextEdited: Qt.callLater(sendCommittedText)
            onInputMethodComposingChanged: Qt.callLater(sendCommittedText)
            onAccepted: {
                if (sendCommittedText())
                    desktop.pressKey(Qt.Key_Return, Qt.NoModifier)
            }

            Keys.onPressed: event => {
                if (event.key === Qt.Key_Backspace && (text.length > 0 || inputMethodComposing))
                    return

                const shortcut = event.modifiers & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier)
                if (event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab || shortcut
                        || event.text.length === 0 && event.key !== Qt.Key_Return && event.key !== Qt.Key_Enter)
                    event.accepted = desktop.pressKey(event.key, event.modifiers)
            }
        }

        DockpipeActionButton {
            theme: pane.theme
            text: "⌫"
            Accessible.name: qsTr("Send Backspace")
            focusPolicy: Qt.NoFocus
            onClicked: desktop.pressKey(Qt.Key_Backspace, Qt.NoModifier)
        }

        DockpipeActionButton {
            theme: pane.theme
            text: "↵"
            Accessible.name: qsTr("Send Enter")
            focusPolicy: Qt.NoFocus
            onClicked: keyboardEntry.accepted()
        }
    }
}
