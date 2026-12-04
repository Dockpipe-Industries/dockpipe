package remote

import (
	"os"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// fenceSubmission runs under the same broker lock as submission admission.
// The tombstone follows the ordinary terminal archive and permanently binds its ID.
func (b *Broker) fenceSubmission(raw []byte, client string) (contract.SubmissionFenceResult, error) {
	var submission contract.Submission
	if err := Decode(raw, &submission); err != nil {
		return contract.SubmissionFenceResult{}, err
	}
	if err := submission.Validate(); err != nil {
		return contract.SubmissionFenceResult{}, err
	}

	previous, _, err := b.lookupJob(submission.ID)
	if err == nil {
		if previous.Submission != submission || previous.RequestedBy != client ||
			client != "" && !b.clientAllowsWorkflow(client, submission, previous.RequestedWorkerFingerprint) {
			return contract.SubmissionFenceResult{}, errAccessDenied
		}
		return contract.SubmissionFenceResult{Fenced: previous.SubmissionFenced}, nil
	}
	if !os.IsNotExist(err) {
		return contract.SubmissionFenceResult{}, err
	}

	fingerprint := submission.Target.Fingerprint
	if fingerprint == "" && client != "" {
		fingerprint = remoteidentity.Fingerprint(b.state.Nodes[submission.Node].MachineKey)
	}
	if client != "" && !b.clientAllowsWorkflow(client, submission, fingerprint) {
		return contract.SubmissionFenceResult{}, errAccessDenied
	}

	jobs, retired, err := b.jobsForAdmission()
	if err != nil {
		return contract.SubmissionFenceResult{}, err
	}
	jobs[submission.ID] = contract.Job{
		Submission:                 submission,
		Status:                     "cancelled",
		SubmissionFenced:           true,
		RequestedBy:                client,
		RequestedWorkerFingerprint: fingerprint,
		CreatedAt:                  time.Now().UTC(),
	}
	priorJobs, priorArchive := b.state.Jobs, b.state.TerminalArchive
	b.state.Jobs = jobs
	b.state.TerminalArchive = priorArchive || retired
	if err := b.save(); err != nil {
		b.state.Jobs = priorJobs
		b.state.TerminalArchive = priorArchive
		return contract.SubmissionFenceResult{}, err
	}
	return contract.SubmissionFenceResult{Fenced: true}, nil
}
