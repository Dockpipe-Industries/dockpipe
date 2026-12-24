package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"dockpipe/src/lib/infrastructure/osauth"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func bindingReviewCommand(ctx context.Context, root, command, digest string) error {
	client, err := scopedOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	if command == "forward-identity" && client.Identity != nil {
		return json.NewEncoder(os.Stdout).Encode(remoteidentity.Fingerprint(client.Identity.PublicKey))
	}

	if command == "approval-inbox" {
		hint, err := client.ApprovalInbox(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(hint)
	}

	review, err := client.ReadBindingReview(ctx)
	if err != nil {
		return err
	}

	if command == "forward-review" {
		return json.NewEncoder(os.Stdout).Encode(struct {
			remoteio.BindingReview
			Digest string `json:"review_digest"`
		}{review, review.Digest()})
	}
	if digest != review.Digest() {
		return errors.New("forwarding request changed, review again")
	}

	decision := remoteio.BindingDecision{Digest: digest, Decision: "deny"}
	if command == "forward-approve" {
		if review.Host != nil && review.Host.LocalOnly {
			return errors.New("this permission must be completed on the host")
		}
		if review.BiometricKey != "" {
			return errors.New("approve this request on the enrolled biometric device")
		}
		platform, err := osauth.New()
		if err != nil {
			return err
		}
		if err := platform.Authenticate(ctx, os.Getpid()); err != nil {
			return err
		}
		decision.Decision = "approve"
	}
	return client.Call(ctx, remoteio.BindingDecisionPath, decision, nil)
}
