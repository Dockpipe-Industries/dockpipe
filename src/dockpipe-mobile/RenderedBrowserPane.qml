import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Item {
    id: pane

    required property var theme
    required property var frame
    required property bool resizing
    property string editorMode
    readonly property bool editing: editorMode.length > 0

    signal input(var command)

    function showEditor(mode) {
        editorMode = mode || "text"
        pageText.forceActiveFocus()
        Qt.inputMethod.show()
    }

    function hideEditor() {
        if (!editing)
            return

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
            enabled: pane.frame !== null && !pane.resizing && screenshot.status === Image.Ready
            preventStealing: true

            property real startX
            property real startY
            property real lastY
            property double lastScrollTime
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
                const point = position(startX, startY)
                if (!point || y === lastY)
                    return

                const delta = (lastY - y) * pane.frame.height / screenshot.paintedHeight
                lastY = y
                lastScrollTime = Date.now()
                pane.input({ kind: "scroll", x: point.x, y: point.y,
                             delta_y: Math.max(-800, Math.min(800, delta)) })
            }

            onPressed: mouse => {
                startX = mouse.x
                startY = mouse.y
                lastY = mouse.y
                lastScrollTime = 0
                dragging = false
            }

            onPositionChanged: mouse => {
                if (!pressed || Math.abs(startY - mouse.y) < 10 && !dragging)
                    return

                dragging = true
                if (Date.now() - lastScrollTime >= 45)
                    scroll(mouse.y)
            }

            onReleased: mouse => {
                if (dragging) {
                    scroll(mouse.y)
                    return
                }

                if (Math.abs(startX - mouse.x) < 10) {
                    const point = position(startX, startY)
                    if (point) {
                        if (pane.editing)
                            pageText.flushText()

                        pane.input({ kind: "tap", x: point.x, y: point.y })
                    }
                }
            }

            onWheel: wheel => {
                const point = position(wheel.x, wheel.y)
                if (point) {
                    const delta = wheel.pixelDelta.y || wheel.angleDelta.y
                    pane.input({ kind: "scroll", x: point.x, y: point.y,
                                 delta_y: Math.max(-800, Math.min(800, -delta)) })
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
                echoMode: pane.editorMode === "password" ? TextInput.Password : TextInput.Normal
                inputMethodHints: pane.editorMode === "password"
                                  ? Qt.ImhHiddenText | Qt.ImhSensitiveData | Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase : Qt.ImhNone

                function flushText() {
                    if (text.length > 0) {
                        pane.input({ kind: "text", text: text })
                        clear()
                    }
                }

                function submit() {
                    if (inputMethodComposing)
                        return

                    flushText()
                    pane.input({ kind: "key", key: "Enter" })
                    pane.hideEditor()
                }

                onAccepted: submit()
                Keys.onPressed: event => {
                    if (event.key === Qt.Key_Backspace && length === 0 && !inputMethodComposing) {
                        pane.input({ kind: "key", key: "Backspace" })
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
                onClicked: {
                    if (!pageText.inputMethodComposing)
                        pageText.flushText()
                    pane.hideEditor()
                }
            }
        }
    }
}
