import QtQuick
import QtTest
import ".." as Dockpipe

TestCase {
    id: fixture

    name: "MobileBindingReview"
    when: windowShown
    visible: true
    width: 360
    height: 540

    property string digest: "a".repeat(64)

    Dockpipe.BindingReviewDialog {
        id: dialog

        available: true
        theme: ({
            gutter: 12, pageSpacing: 10, touchTarget: 48, controlSize: 11,
            textColor: "black", accentTextColor: "white", disabledColor: "grey",
            backgroundColor: "white", surfaceColor: "white", accentColor: "blue", borderColor: "grey"
        })
    }

    SignalSpy {
        id: decisions

        target: dialog
        signalName: "decided"
    }

    function init() {
        decisions.clear()
        dialog.available = true
        dialog.review = {
            job: {
                node: "worker", id: "review", bundle_hash: digest,
                target: { fingerprint: digest, generation: digest }
            },
            sender_scope: digest,
            biometric_key: digest,
            selection: { environment: "development", bindings: ["TOKEN"] },
            expires_at: new Date(Date.now() + 60000).toISOString(),
            broker_fingerprint: digest,
            require_pam: true
        }
        dialog.digest = digest
        dialog.device = digest
        dialog.signingKey = digest
        dialog.open()
        tryVerify(function() { return dialog.opened })
    }

    function cleanup() {
        dialog.close()
        tryVerify(function() { return !dialog.visible })
    }

    function test_localPermissionNeverApproves() {
        dialog.review = Object.assign({}, dialog.review, {
            host_request: {
                host: { node: "office", fingerprint: digest },
                requester: "dockpipe", pid: 123, permission: "windows-uac", instructions: "Review on the PC.", local_only: true
            }
        })
        verify(!dialog.canApprove)
        dialog.decide("binding-approve")
        compare(decisions.count, 0)
        dialog.decide("binding-deny")
        compare(decisions.count, 1)
    }

    function test_verificationDetailsAreOptional() {
        verify(!dialog.detailsVisible)
        dialog.detailsVisible = true
        verify(dialog.canApprove)
        dialog.detailsVisible = false
        compare(decisions.count, 0)
    }

    function test_oneDecision() {
        dialog.decide("binding-approve")
        dialog.decide("binding-approve")
        compare(decisions.count, 1)
        compare(decisions.signalArguments[0][1], digest)
    }

    function test_mismatchedKey() {
        dialog.signingKey = "b".repeat(64)
        dialog.decide("binding-approve")
        compare(decisions.count, 0)
        dialog.signingKey = ""
        dialog.decide("binding-approve")
        compare(decisions.count, 0)
        dialog.decide("binding-deny")
        compare(decisions.count, 1)
    }

    function test_denial() {
        dialog.decide("binding-deny")
        compare(decisions.signalArguments[0][0], "binding-deny")
    }

    function test_dismissed() {
        dialog.close()
        compare(decisions.count, 0)
    }

    function test_expiredOrUnavailable() {
        dialog.available = false
        dialog.decide("binding-approve")
        dialog.available = true
        dialog.review = Object.assign({}, dialog.review, { expires_at: new Date(0).toISOString() })
        dialog.decide("binding-approve")
        compare(decisions.count, 0)
    }
}
