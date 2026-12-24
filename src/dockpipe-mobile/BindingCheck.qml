import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Basic as Basic
import QtQuick.Layouts
import Dockpipe.Mobile

ApplicationWindow {
    id: check

    readonly property color backgroundColor: "#101c2b"
    property int attempts: 0
    property int verified: 0

    visible: true
    width: 390
    height: 760
    color: backgroundColor
    title: qsTr("Dockpipe Check")

    ResourceViewClient {
        id: transport

        onCompleted: {
            check.attempts += 1
            if (result.verified)
                check.verified += 1
        }
    }

    ColumnLayout {
        anchors.centerIn: parent
        width: Math.min(420, parent.width - 48)
        spacing: 20

        Label {
            text: qsTr("DOCKPIPE   /   OFFLINE TEST")
            color: "#76e1cc"
            font.bold: true
            font.letterSpacing: 1
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("Biometric signing")
            color: "white"
            wrapMode: Text.Wrap
            font.pixelSize: 30
            font.bold: true
        }

        Label {
            Layout.fillWidth: true
            color: "#d7e3f1"
            wrapMode: Text.Wrap
            text: qsTr("Approve two separate prompts, then cancel the third. Each check signs a new test request on this phone. No workflow or vault is involved.")
        }

        Basic.Button {
            id: runCheck

            Layout.fillWidth: true
            Layout.minimumHeight: 56

            background: Rectangle {
                color: runCheck.down ? "#24454e" : "#183140"
                border.color: "#76e1cc"
                radius: 8
            }

            contentItem: Text {
                text: runCheck.text
                color: "#76e1cc"
                font.bold: true
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }

            enabled: !transport.busy
            text: transport.busy ? qsTr("Waiting for biometrics…") : qsTr("Run one check")
            onClicked: transport.requestWorkflow({ action: "binding-check" })
        }

        Label {
            Layout.fillWidth: true
            color: "white"
            wrapMode: Text.Wrap
            text: qsTr("%1 of %2 checks verified").arg(check.verified).arg(check.attempts)
        }

        Label {
            Layout.fillWidth: true
            color: "#76e1cc"
            wrapMode: Text.Wrap
            text: transport.result.message || ""
        }
    }
}
