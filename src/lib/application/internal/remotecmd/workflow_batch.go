package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func readBatchPlan(path string) (contract.WorkflowBatch, string, error) {
	var plan contract.WorkflowBatch
	file, err := os.Open(path)
	if err != nil {
		return plan, "", err
	}
	defer file.Close()

	raw, err := io.ReadAll(io.LimitReader(file, contract.MaxBatchBytes+1))
	if err != nil {
		return plan, "", err
	}
	if len(raw) > contract.MaxBatchBytes || remoteio.Decode(raw, &plan) != nil {
		return plan, "", errors.New("expected a workflow batch JSON file of at most 64 KiB")
	}
	if err := plan.Validate(time.Now()); err != nil {
		return plan, "", err
	}

	// #nosec G117 -- ClientKey is the validated public registration key. The plan contains no signing credential.
	canonical, err := json.Marshal(plan)
	if err != nil {
		return plan, "", err
	}
	return plan, remoteio.Hash(string(canonical)), nil
}

func workflowBatchCommand(ctx context.Context, root, command, path, approval, id string) error {
	endpoint := contract.BatchRevokePath
	var request any = map[string]string{"id": id}
	if command == "batch-revoke" {
		if !validForwardingDigest(id) {
			return errors.New("provide the exact batch ID")
		}
	} else {
		plan, digest, err := readBatchPlan(path)
		if err != nil {
			return err
		}
		if command == "batch-preview" {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"plan": plan, "digest": digest})
		}
		if approval != digest {
			return errors.New("preview this exact batch and supply its digest with --approve")
		}

		endpoint = contract.BatchApprovePath
		request = plan
	}

	client, err := localOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	// An approval must not implicitly reopen a locked session.
	if command == "batch-approve" {
		client.ReauthenticateOperator = nil
	}

	var receipt map[string]string
	if err := client.Call(ctx, endpoint, request, &receipt); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}

func submitBatchWorkflow(ctx context.Context, client *remoteio.Client, id string, request contract.SubmitRequest) error {
	submission := contract.BatchSubmission{BatchID: id, Request: request}
	if err := submission.Validate(); err != nil {
		return err
	}
	if client.Identity == nil || client.CheckScopedSession == nil {
		return errors.New("batch submission requires a signed scoped client")
	}

	var receipt contract.Job
	if err := client.Call(ctx, contract.BatchSubmitPath, submission, &receipt); err != nil {
		return err
	}
	if receipt.BatchID != id || receipt.Submission != request.Submission {
		return errors.New("batch submission receipt does not match the reviewed work")
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}
