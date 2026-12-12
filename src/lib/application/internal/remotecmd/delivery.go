package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

type stringList []string

func (values *stringList) String() string { return strings.Join(*values, ", ") }
func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

func submitDelivery(ctx context.Context, root, node, id, workdir, workflow string, includes, dependencies, artifacts []string, dryRun bool, expectedDigest string) error {
	return submitCapturedDelivery(ctx, root, node, id, workdir, workflow, includes, dependencies, artifacts, dryRun, expectedDigest, contract.FeatureTarget{}, "", contract.GroupSelection{}, nil)
}

func submitCapturedDelivery(ctx context.Context,
	root string,
	node string,
	id string,
	workdir string,
	workflow string,
	includes []string,
	dependencies []string,
	artifacts []string,
	dryRun bool,
	expectedDigest string,
	target contract.FeatureTarget,
	grant string,
	group contract.GroupSelection,
	cli *secretenv.Selection) error {
	bundle, err := remoteio.BuildBundle(workdir, workflow, includes, dependencies, artifacts)
	if err != nil {
		return err
	}
	digest, err := bundle.Digest()
	if err != nil {
		return err
	}
	if expectedDigest != "" && expectedDigest != digest {
		return errors.New("workflow snapshot changed since preview; preview again before submitting")
	}

	selection, err := previewForwarding(bundle, workdir, cli)
	if err != nil {
		return err
	}
	if selection != nil && !dryRun {
		return errors.New("forward_secrets is preview-only: worker-encrypted delivery is unavailable")
	}

	if group.Group != "" && (dryRun || target == (contract.FeatureTarget{})) {
		target, err = previewGroup(ctx, root, contract.GroupPreview{WorkflowDelivery: true, GroupSelection: group, Target: target, Root: grant})
		if err != nil {
			return err
		}
		node = target.Node
	}

	request := contract.SubmitRequest{GroupSelection: group, Submission: contract.Submission{ID: id, Node: node, BundleHash: digest, Target: target, Root: grant}, Bundle: bundle}
	if err := request.Validate(); err != nil {
		return err
	}
	if dryRun {
		paths := make([]string, 0, len(bundle.Files))
		total := 0
		for _, file := range bundle.Files {
			paths = append(paths, file.Path)
			total += len(file.Data)
		}
		preview := map[string]any{"submission": request.Submission, "files": paths, "bytes": total, "artifacts": bundle.Artifacts}
		if selection != nil {
			preview["forward_secrets"] = selection
			preview["forwarding_supported"] = false
		}
		if group.Group != "" {
			preview["group"] = group.Group
			if group.GroupMember != "" {
				preview["group_member"] = group.GroupMember
			}
		}
		return json.NewEncoder(os.Stdout).Encode(preview)
	}
	client, err := operatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	var job contract.Job
	if err := client.Call(ctx, "/v1/submit", request, &job); err != nil {
		return err
	}
	job.Result = nil
	fmt.Fprintf(os.Stderr, "Workflow queued for %s. Inspect with dockpipe remote result --id %s --state %q; download with --out <new-directory>.\n", node, id, root)
	return json.NewEncoder(os.Stdout).Encode(job)
}
