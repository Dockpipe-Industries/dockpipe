package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

type stringList []string

func (values *stringList) String() string { return strings.Join(*values, ", ") }
func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

func submitDelivery(ctx context.Context, root, node, id, workdir, workflow string, includes, dependencies, artifacts []string, dryRun bool, expectedDigest string) error {
	return submitCapturedDelivery(ctx, root, node, id, workdir, workflow, nil, includes, dependencies, artifacts,
		dryRun, expectedDigest, contract.FeatureTarget{}, "", contract.GroupSelection{}, forwardingOptions{}, "")
}

func submitCapturedDelivery(ctx context.Context,
	root string,
	node string,
	id string,
	workdir string,
	workflow string,
	terminalArgv []string,
	includes []string,
	dependencies []string,
	artifacts []string,
	dryRun bool,
	expectedDigest string,
	target contract.FeatureTarget,
	grant string,
	group contract.GroupSelection,
	forwarding forwardingOptions,
	batchID string) error {
	bundle := &contract.Bundle{TerminalArgv: terminalArgv}
	if len(terminalArgv) == 0 {
		var err error
		bundle, err = remoteio.BuildBundle(workdir, workflow, includes, dependencies, artifacts)
		if err != nil {
			return err
		}
	}
	digest, err := bundle.Digest()
	if err != nil {
		return err
	}
	if expectedDigest != "" && expectedDigest != digest {
		return errors.New("delivery snapshot changed since preview; preview again before submitting")
	}

	plan, err := forwarding.deliveryPlan(bundle, workdir)
	if err != nil {
		return err
	}
	if batchID != "" && plan != nil {
		return errors.New("batch jobs cannot forward secrets")
	}
	if plan != nil {
		if forwardingDisabled(forwarding.skipVault) {
			return errors.New("remote secret forwarding conflicts with secret injection opt-out")
		}
		if group != (contract.GroupSelection{}) || len(artifacts)+len(dependencies) != 0 || grant != "" && len(terminalArgv) == 0 {
			return errors.New("secret forwarding requires a specific worker and cannot include groups, artifacts, package dependencies or workflow root grants")
		}
		if !dryRun {
			if target.Validate() != nil {
				return errors.New("secret forwarding requires --expected-fingerprint and --expected-generation")
			}
			if forwarding.approval == "" && forwarding.brokerScope == "" && !forwarding.reuse {
				return errors.New("secret forwarding requires --approve-forward with the reviewed sender_scope, --broker-forward or --reuse-forward")
			}
		}
	} else if forwarding.hasAuthorization() || forwarding.previewFingerprint != "" {
		return errors.New("forwarding review flags require an explicit secret binding selection")
	}

	if group.Group != "" && (dryRun || target == (contract.FeatureTarget{})) {
		target, err = previewGroup(ctx, root, contract.GroupPreview{WorkflowDelivery: true, GroupSelection: group, Target: target, Root: grant})
		if err != nil {
			return err
		}
		node = target.Node
	}

	request := contract.SubmitRequest{GroupSelection: group, Submission: contract.Submission{ID: id, Node: node, BundleHash: digest, Target: target, Root: grant}, Bundle: bundle}
	if dryRun {
		return previewDelivery(request, plan, forwarding.previewFingerprint)
	}
	var scope string
	if plan != nil {
		request.BindingGrant = remoteio.BindingGrant(request.Submission, plan.selection)
		if request.BindingGrant == "" {
			return errors.New("forwarding selection includes unsupported worker environment names")
		}
		scope = forwarding.brokerScope
		if scope == "" {
			scope, err = plan.scope(request.Submission)
			if err != nil {
				return err
			}
			if !forwarding.reuse && forwarding.approval != scope {
				return errors.New("sender forwarding scope changed since preview; review the operation again")
			}
		}
	}
	if err := request.Validate(); err != nil {
		return err
	}

	openClient := operatorClient
	if plan != nil {
		openClient = forwardingOperatorClient
	}
	client, err := openClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	if plan != nil {
		// Losing the local authorization between handoff and submit invalidates the
		// operation. An HTTP proof must not trigger an unlock and retry.
		client.ReauthenticateOperator = nil

		// Reconcile an accepted submission before requesting a new handoff.
		// A missing job returns conflict. IPC checks absence again before resolution.
		var previous contract.Job
		err := client.Call(ctx, "/v1/job", map[string]string{"id": id}, &previous)
		if err == nil {
			if previous.RequestedBy != "" || previous.SubmissionFenced || previous.Submission != request.Submission {
				return errors.New("job ID already binds different work")
			}
			previous.Result = nil
			return json.NewEncoder(os.Stdout).Encode(previous)
		}
		var status *remoteio.HTTPError
		if !remoteio.IsAuthenticatedRejection(err) || !errors.As(err, &status) || status.StatusCode != http.StatusConflict {
			return err
		}

		if err := plan.authorize(ctx, client, request.Submission, scope, forwarding); err != nil {
			return err
		}
	}

	var job contract.Job
	if batchID != "" {
		return submitBatchWorkflow(ctx, client, batchID, request)
	}
	if err := client.Call(ctx, "/v1/submit", request, &job); err != nil {
		return err
	}
	job.Result = nil
	if plan != nil {
		fmt.Fprintf(os.Stderr, "Forwarding job queued for %s. Inspect with dockpipe remote result --id %s --state %q.\n", node, id, root)
	} else {
		fmt.Fprintf(os.Stderr, "Workflow queued for %s. Inspect with dockpipe remote result --id %s --state %q; download with --out <new-directory>.\n", node, id, root)
	}
	return json.NewEncoder(os.Stdout).Encode(job)
}

func previewDelivery(request contract.SubmitRequest, plan *forwardingPlan, fingerprint string) error {
	submission := request.Submission
	if fingerprint != "" {
		// A worker chooses its configured binding grants before a generation
		// exists. This partial preview is never a valid submission.
		request.Root = ""
		submission.Target = contract.FeatureTarget{Node: request.Node, Fingerprint: fingerprint}
	}
	if err := request.Validate(); err != nil {
		return err
	}

	paths := make([]string, 0, len(request.Bundle.Files))
	total := 0
	for _, file := range request.Bundle.Files {
		paths = append(paths, file.Path)
		total += len(file.Data)
	}
	preview := map[string]any{"submission": submission, "files": paths, "bytes": total, "artifacts": request.Bundle.Artifacts}
	if len(request.Bundle.TerminalArgv) != 0 {
		preview["terminal_argv"] = request.Bundle.TerminalArgv
	}
	if plan != nil {
		preview["forward_secrets"] = plan.selection
		if plan.requestedLeaseSeconds != 0 {
			preview["requested_lease_seconds"] = plan.requestedLeaseSeconds
		}
		submission.BindingGrant = remoteio.BindingGrant(submission, plan.selection)
		if submission.BindingGrant == "" {
			return errors.New("forwarding selection includes unsupported worker environment names")
		}
		if submission.Target.Fingerprint != "" {
			preview["binding_grant"] = submission.BindingGrant
		}
		if submission.Target.Validate() == nil {
			if scope, err := plan.scope(submission); err == nil {
				preview["sender_scope"] = scope
			} else {
				preview["sender_scope_error"] = err.Error()
			}
		}
	}
	if request.Group != "" {
		preview["group"] = request.Group
		if request.GroupMember != "" {
			preview["group_member"] = request.GroupMember
		}
	}
	return json.NewEncoder(os.Stdout).Encode(preview)
}
