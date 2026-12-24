import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import Dockpipe.Mobile

Dialog {
    id: dialog

    required property bool signedIn
    property bool explicitRequest: false
    property bool signing: false
    property string comparison: ""
    property string problem: ""

    anchors.centerIn: parent
    modal: true
    width: Math.min(390, parent.width - 32)
    title: qsTr("Workflow approvals")
    closePolicy: transport.busy ? Popup.NoAutoClose : Popup.CloseOnEscape

    function checkAvailability(explicit) {
        if (!signedIn || transport.busy)
            return

        explicitRequest = explicit
        signing = false
        comparison = ""
        problem = ""
        transport.requestWorkflow({ action: "enrollment-available" })
    }

    onSignedInChanged: {
        if (signedIn) {
            Qt.callLater(checkAvailability, false)
        } else {
            transport.reset()
            comparison = ""
            close()
        }
    }

    ResourceViewClient {
        id: transport

        onCompleted: {
            if (!dialog.signedIn)
                return

            if (dialog.signing) {
                dialog.comparison = result.comparisonCode || ""
                if (!dialog.comparison)
                    dialog.problem = result.message || qsTr("Setup did not complete. Try again from Workflows.")
                return
            }

            if (!result.enrollmentAvailable) {
                if (!dialog.explicitRequest)
                    return
                dialog.problem = qsTr("Start approval setup on the unlocked desktop first.")
            }
            dialog.open()
        }
    }

    contentItem: ColumnLayout {
        spacing: 16

        Label {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            text: {
                if (dialog.problem)
                    return dialog.problem
                if (dialog.comparison)
                    return qsTr("Confirm on the desktop only if both codes match. This does not approve a workflow.")
                return qsTr("Use biometrics to register this phone with the paired desktop? Each workflow will still ask for approval.")
            }
        }

        Label {
            visible: dialog.comparison.length > 0
            Layout.alignment: Qt.AlignHCenter
            font.pixelSize: 34
            font.bold: true
            text: dialog.comparison
        }

        Button {
            Layout.fillWidth: true
            visible: !dialog.comparison && !dialog.problem
            enabled: !transport.busy
            text: qsTr("Set up with biometrics")
            onClicked: {
                dialog.signing = true
                transport.requestWorkflow({ action: "enroll-approver" })
            }
        }

        Button {
            Layout.fillWidth: true
            enabled: !transport.busy
            text: dialog.comparison || dialog.problem ? qsTr("Close") : qsTr("Not now")
            onClicked: dialog.close()
        }
    }
}
