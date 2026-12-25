import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Dialog {
    id: bindingDialog

    required property var theme
    required property bool available
    signal enrollRequested()
    signal decided(string action, string digest)

    property var review: null
    property bool detailsVisible: false
    property string digest
    property string device
    property string signingKey
    readonly property var hostRequest: review && review.host_request ? review.host_request : null
    readonly property bool localOnly: Boolean(hostRequest && hostRequest.local_only)
    readonly property bool canApprove: current && !localOnly && signingKey.length === 64
        && review.biometric_key === signingKey
    readonly property string keyDescription: signingKey
        ? qsTr("Biometric key fingerprint") + "\n" + signingKey
        : qsTr("A hardware biometric signing key is unavailable on this device.")
    property double now: Date.now()
    readonly property bool current: Boolean(review) && digest.length === 64
        && now < Date.parse(review.expires_at) && available && visible

    function decide(action) {
        if (!current || Date.now() >= Date.parse(review.expires_at))
            return

        if (action === "binding-approve" && !canApprove)
            return

        const reviewedDigest = digest
        digest = ""
        decided(action, reviewedDigest)
        close()
    }

    anchors.centerIn: parent
    width: Math.min(480, parent.width - 2 * bindingDialog.theme.gutter)
    height: Math.min(650, parent.height - 2 * bindingDialog.theme.gutter)
    modal: true
    title: hostRequest ? qsTr("Host permission") : qsTr("Workflow secret access")

    onOpened: {
        now = Date.now()
        detailsVisible = false
        reviewScroll.contentItem.contentY = 0
    }
    onClosed: {
        review = null
        digest = ""
        device = ""
        signingKey = ""
    }

    Timer {
        running: bindingDialog.visible
        interval: 1000
        repeat: true
        onTriggered: bindingDialog.now = Date.now()
    }

    contentItem: ScrollView {
        id: reviewScroll

        clip: true
        ScrollBar.horizontal.policy: ScrollBar.AlwaysOff
        ColumnLayout {
            width: reviewScroll.availableWidth
            spacing: bindingDialog.theme.pageSpacing

            Button {
                visible: !bindingDialog.review && bindingDialog.available
                text: qsTr("Set up biometric approvals")
                onClicked: {
                    bindingDialog.close()
                    bindingDialog.enrollRequested()
                }
            }

            Label {
                Layout.fillWidth: true
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: bindingDialog.theme.textColor
                text: {
                    const entry = bindingDialog.review
                    if (!entry)
                        return qsTr("No pending request. Open this screen again when a workflow needs approval.")

                    if (bindingDialog.hostRequest) {
                        const request = bindingDialog.hostRequest
                        return [
                            qsTr("%1 (PID %2) on %3").arg(request.requester).arg(request.pid).arg(request.host.node),
                            request.permission,
                            request.instructions,
                            qsTr("Expires %1").arg(new Date(entry.expires_at).toLocaleString())
                        ].join("\n\n")
                    }

                    return [
                        qsTr("Run job %1 on %2 once?").arg(entry.job.id).arg(entry.job.node),
                        entry.local ? qsTr("Local isolated worker") : qsTr("Paired worker"),
                        qsTr("The workflow and worker can read %1 from %2.").arg(entry.selection.bindings.join(", ")).arg(entry.selection.environment),
                        qsTr("Expires %1").arg(new Date(entry.expires_at).toLocaleString()),
                        entry.require_pam ? qsTr("The host also requires PAM approval.") : "",
                        bindingDialog.signingKey ? "" : bindingDialog.keyDescription,
                        bindingDialog.signingKey && entry.biometric_key !== bindingDialog.signingKey
                            ? qsTr("The desktop must enroll this signing key before approval.") : ""
                    ].filter(Boolean).join("\n\n")
                }
            }

            DockpipeActionButton {
                theme: bindingDialog.theme
                Layout.fillWidth: true
                visible: Boolean(bindingDialog.review) && !bindingDialog.localOnly
                enabled: bindingDialog.canApprove
                text: qsTr("Approve once with biometrics")
                onClicked: bindingDialog.decide("binding-approve")
            }

            DockpipeActionButton {
                theme: bindingDialog.theme
                Layout.fillWidth: true
                visible: Boolean(bindingDialog.review)
                enabled: bindingDialog.current
                text: bindingDialog.localOnly ? qsTr("Dismiss instructions") : qsTr("Deny")
                onClicked: bindingDialog.decide("binding-deny")
            }

            Button {
                Layout.fillWidth: true
                text: bindingDialog.detailsVisible ? qsTr("Hide verification details") : qsTr("Show verification details")
                onClicked: bindingDialog.detailsVisible = !bindingDialog.detailsVisible
            }

            Label {
                visible: bindingDialog.detailsVisible
                Layout.fillWidth: true
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: bindingDialog.theme.textColor
                text: {
                    const entry = bindingDialog.review
                    const details = [
                        qsTr("This device") + "\n" + bindingDialog.device,
                        bindingDialog.keyDescription
                    ]
                    if (bindingDialog.hostRequest) {
                        details.push(bindingDialog.hostRequest.host.fingerprint, entry.broker_fingerprint)
                    } else if (entry) {
                        details.push(qsTr("Worker fingerprint") + "\n" + entry.job.target.fingerprint,
                                     qsTr("Generation") + "\n" + entry.job.target.generation,
                                     qsTr("Workflow digest") + "\n" + entry.job.bundle_hash,
                                     qsTr("Reviewed scope") + "\n" + entry.sender_scope,
                                     qsTr("Broker") + "\n" + entry.broker_fingerprint)
                    }
                    return details.join("\n\n")
                }
            }

            DockpipeActionButton {
                theme: bindingDialog.theme
                Layout.fillWidth: true
                text: qsTr("Close without deciding")
                onClicked: bindingDialog.close()
            }
        }
    }
}
