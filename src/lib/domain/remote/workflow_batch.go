package remote

import (
	"errors"
	"time"

	"dockpipe/src/lib/domain/workflow"
)

const (
	BatchFeature     = "workflows.batch"
	BatchApprovePath = "/v1/batch-approve"
	BatchRevokePath  = "/v1/batch-revoke"
	BatchSubmitPath  = "/v1/batch-submit"
	MaxBatchBytes    = 64 << 10
)

// WorkflowBatch is reviewed as a whole. The bundle digest commits to all
// selected files and their modes. There are no late-bound run parameters.
type WorkflowBatch struct {
	ClientKey string       `json:"client_key"`
	ExpiresAt time.Time    `json:"expires_at"`
	PerWorker int          `json:"per_worker"`
	Jobs      []Submission `json:"jobs"`
}

func (batch WorkflowBatch) Validate(now time.Time) error {
	if !validClientPublicKey(batch.ClientKey) || batch.PerWorker != 1 || len(batch.Jobs) == 0 || len(batch.Jobs) > 32 {
		return errors.New("select a scoped client, 1–32 jobs and one active job per worker")
	}

	if !batch.ExpiresAt.After(now) || batch.ExpiresAt.After(now.Add(12*time.Hour)) {
		return errors.New("batch deadline must be in the next 12 hours")
	}

	seen := make(map[string]bool)
	for _, job := range batch.Jobs {
		if job.Validate() != nil || job.Target.Validate() != nil || !featureDigest(job.BundleHash) ||
			job.BindingGrant != "" || job.Profile != "" || seen[job.ID] {
			return errors.New("each batch job requires a unique ID, pinned target and plain workflow bundle digest")
		}

		seen[job.ID] = true
	}
	return nil
}

type BatchSubmission struct {
	BatchID string        `json:"batch_id"`
	Request SubmitRequest `json:"request"`
}

func (submission BatchSubmission) Validate() error {
	request := submission.Request
	bundle := request.Bundle
	if !featureDigest(submission.BatchID) || request.GroupSelection != (GroupSelection{}) ||
		request.BindingGrant != "" || request.Target.Validate() != nil || request.Validate() != nil ||
		bundle == nil || bundle.WorkflowFile == "" || bundle.TestScript != "" ||
		len(bundle.CLIArguments)+len(bundle.TerminalArgv)+len(bundle.Artifacts)+len(bundle.PackageDependencyDigests) != 0 ||
		bundle.PackageRuntimeArtifacts {
		return errors.New("batch submission requires one pinned plain workflow with no additional capabilities")
	}

	digest, err := bundle.Digest()
	if err != nil || digest != request.BundleHash {
		return errors.New("batch payload does not match the reviewed digest")
	}
	for _, file := range bundle.Files {
		if file.Path == bundle.WorkflowFile {
			return validateBatchWorkflow(file.Data)
		}
	}
	return errors.New("missing batch workflow entry")
}

// A reviewed host command remains trusted code. This restricts Dockpipe
// features and late-bound options, not what that command does on the host.
func validateBatchWorkflow(data []byte) error {
	entry, err := workflow.ParseWorkflowFromDisk(data, "", nil)
	if err != nil {
		return errors.New("batch jobs require a standalone workflow without imports")
	}

	if entry.Vault != "none" || entry.ForwardSecrets != nil || entry.Control != nil ||
		len(entry.Inputs)+len(entry.Dependencies.Host)+len(entry.Inject)+len(entry.Run) != 0 ||
		!entry.Workspace.IsEmpty() || !entry.Container.IsEmpty() || entry.Compose.File != "" ||
		entry.Runtime != "" || entry.Resolver != "" || entry.Strategy != "" || entry.Isolate != "" ||
		len(entry.Steps) == 0 {
		return errors.New("batch jobs require fixed host steps, vault: none and no dynamic inputs or dependencies")
	}

	for _, steps := range [][]workflow.Step{entry.Steps, entry.Finally} {
		for _, step := range steps {
			if step.Kind != "host" || step.CmdLine() == "" || step.Control != nil || step.Executable != nil ||
				len(step.Inputs)+len(step.Run) != 0 || step.Package != "" || step.WorkflowName != "" ||
				step.Runtime != "" || step.Resolver != "" || step.HostBuiltin != "" ||
				step.Isolate != "" || !step.VM.IsEmpty() || !step.Container.IsEmpty() ||
				(step.Blocking != nil && !*step.Blocking) {
				return errors.New("batch steps must be blocking host commands")
			}
		}
	}
	return nil
}
