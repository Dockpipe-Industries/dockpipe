import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: pane

    required property var theme
    required property var frame
    required property bool interactionBlocked
    required property bool focusChangePending
    required property int frameRevision
    required property int geometryRevision
    required property var sendCommands
    property string editorMode
    readonly property bool editing: editorMode.length > 0
    readonly property string draftText: pageText.text
    property bool draftPending: false
    property bool hideAfterDraft: false

    function finishDraft(accepted) {
        if (!draftPending)
            return

        draftPending = false
        const shouldHide = hideAfterDraft
        hideAfterDraft = false
        if (!accepted)
            return

        pageText.clear()
        if (shouldHide)
            hideEditor()
    }

    function showEditor(mode) {
        editorMode = mode || "text"
        pageText.forceActiveFocus()
        Qt.inputMethod.show()
    }

    function restoreDraft(text) {
        pageText.text = text
        pageText.cursorPosition = pageText.length
    }

    function hideEditor() {
        if (!editing)
            return

        finishDraft(false)
        editorMode = ""
        pageText.clear()
        pageText.focus = false
        Qt.inputMethod.hide()
    }

    Image {
        id: screenshot

        objectName: "remoteBrowserFrame"
        anchors.fill: parent
        source: pane.frame ? "data:image/png;base64," + pane.frame.image : ""
        fillMode: Image.PreserveAspectFit
        cache: false
        Accessible.name: qsTr("Remote web page")

        MouseArea {
            anchors.fill: parent
            enabled: pane.frame !== null && !pane.interactionBlocked
                && (pressed || screenshot.status === Image.Ready)
            preventStealing: true

            property real startX
            property real startY
            property real lastY
            property double lastScrollTime
            property int pressedFrame
            property int pressedGeometry
            property var pressedPoint: null
            property real pressedScale
            property bool dragging

            function position(x, y) {
                const paintedX = x - (width - screenshot.paintedWidth) / 2
                const paintedY = y - (height - screenshot.paintedHeight) / 2
                if (paintedX < 0 || paintedX >= screenshot.paintedWidth
                        || paintedY < 0 || paintedY >= screenshot.paintedHeight)
                    return null

                return {
                    x: paintedX * pane.frame.width / screenshot.paintedWidth,
                    y: paintedY * pane.frame.height / screenshot.paintedHeight
                }
            }

            function scroll(y) {
                const point = pressedPoint
                if (!point || y === lastY)
                    return

                const delta = (lastY - y) * pressedScale
                if (pane.sendCommands([{ kind: "scroll", x: point.x, y: point.y,
                                        delta_y: Math.max(-800, Math.min(800, delta)) }])) {
                    lastY = y
                    lastScrollTime = Date.now()
                }
            }

            onPressed: mouse => {
                pressedFrame = pane.frameRevision
                pressedGeometry = pane.geometryRevision
                startX = mouse.x
                startY = mouse.y
                pressedPoint = position(startX, startY)
                pressedScale = pressedPoint ? pane.frame.height / screenshot.paintedHeight : 0
                lastY = mouse.y
                lastScrollTime = 0
                dragging = false
            }

            onPositionChanged: mouse => {
                if (!pressed || pressedGeometry !== pane.geometryRevision
                        || (!dragging && (pressedFrame !== pane.frameRevision || Math.abs(startY - mouse.y) < 10)))
                    return

                dragging = true
                if (Date.now() - lastScrollTime >= 45)
                    scroll(mouse.y)
            }

            onReleased: mouse => {
                if (pressedGeometry !== pane.geometryRevision)
                    return

                if (dragging) {
                    scroll(mouse.y)
                    return
                }

                const point = pressedPoint
                pressedPoint = null
                if (point && pressedFrame === pane.frameRevision && Math.abs(startX - mouse.x) < 10) {
                    const tap = { kind: "tap", x: point.x, y: point.y }
                    pageText.sendWithDraft(tap, false)
                }
            }

            onWheel: wheel => {
                const point = position(wheel.x, wheel.y)
                if (point) {
                    const delta = wheel.pixelDelta.y || wheel.angleDelta.y
                    pane.sendCommands([{ kind: "scroll", x: point.x, y: point.y,
                                 delta_y: Math.max(-800, Math.min(800, -delta)) }])
                }
            }
        }
    }

    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: pane.theme.touchTarget + 8
        visible: pane.editing
        color: pane.theme.surfaceColor

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 8
            anchors.rightMargin: 4
            spacing: 4

            TextField {
                id: pageText

                objectName: "remoteBrowserInput"
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.minimumHeight: pane.theme.touchTarget
                placeholderText: qsTr("Type into page")
                EnterKey.type: Qt.EnterKeyGo
                Accessible.name: placeholderText
                placeholderTextColor: pane.theme.mutedColor
                color: pane.theme.textColor
                maximumLength: 512
                readOnly: pane.draftPending || pane.focusChangePending
                echoMode: pane.editorMode === "password" ? TextInput.Password : TextInput.Normal
                inputMethodHints: pane.editorMode === "password"
                                  ? Qt.ImhHiddenText | Qt.ImhSensitiveData | Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase : Qt.ImhNone

                function sendWithDraft(command, hideOnSuccess) {
                    if (inputMethodComposing || pane.draftPending || pane.focusChangePending)
                        return

                    const batch = []
                    if (text.length > 0) {
                        pane.draftPending = true
                        pane.hideAfterDraft = hideOnSuccess
                        batch.push({ kind: "text", text: text })
                    }
                    if (command)
                        batch.push(command)
                    if (batch.length > 0 && !pane.sendCommands(batch)) {
                        pane.finishDraft(false)
                        return
                    }

                    if (!pane.draftPending && hideOnSuccess)
                        pane.hideEditor()
                }

                function submit() {
                    sendWithDraft({ kind: "key", key: "Enter" }, true)
                }

                onAccepted: submit()
                Keys.onPressed: event => {
                    if (event.key === Qt.Key_Backspace && length === 0 && !inputMethodComposing && !readOnly) {
                        pane.sendCommands([{ kind: "key", key: "Backspace" }])
                        event.accepted = true
                    }
                }
            }

            ToolButton {
                Layout.preferredWidth: pane.theme.touchTarget
                Layout.preferredHeight: pane.theme.touchTarget
                text: "↵"
                font.pixelSize: 22
                palette.buttonText: pane.theme.textColor
                Accessible.name: qsTr("Send and press Enter")
                focusPolicy: Qt.NoFocus
                onClicked: pageText.submit()
            }

            ToolButton {
                Layout.preferredWidth: pane.theme.touchTarget
                Layout.preferredHeight: pane.theme.touchTarget
                text: "×"
                font.pixelSize: 22
                palette.buttonText: pane.theme.textColor
                Accessible.name: qsTr("Hide keyboard")
                onClicked: pageText.sendWithDraft(null, true)
            }
        }
    }
}
