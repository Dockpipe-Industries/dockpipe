package remote

import (
	"errors"
	"fmt"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func (broker *Broker) hasUnresolvedJobs() bool {
	for _, job := range broker.state.Jobs {
		if !job.Resolved() {
			return true
		}
	}
	return false
}

// Only the broker's authenticated operator routes can access pendingRecovery.
// The broker lock serializes preview and consumption. Restart, a new preview
// or an attempted exact approval discards the prior request.
func (broker *Broker) tunnelRecovery(path string, raw []byte) (any, error) {
	supervisor := broker.edge
	if supervisor == nil {
		return nil, errors.New("edge supervision is unavailable")
	}

	if path == contract.TunnelPlanPath {
		if err := Decode(raw, &struct{}{}); err != nil {
			return nil, err
		}

		supervisor.pendingRecovery = nil
		if broker.hasUnresolvedJobs() {
			return nil, errors.New("active jobs block connector replacement")
		}
		return supervisor.planTunnelRecovery()
	}

	var approval contract.TunnelRecoveryApproval
	if err := Decode(raw, &approval); err != nil || !contract.ValidEdgeDigest(approval.ID) {
		return nil, errors.New("invalid tunnel recovery approval")
	}
	request := supervisor.pendingRecovery
	if request == nil || request.ID() != approval.ID {
		return nil, errors.New("preview tunnel recovery again before approval")
	}

	supervisor.pendingRecovery = nil
	if broker.hasUnresolvedJobs() {
		return nil, errors.New("active jobs block connector replacement")
	}
	return supervisor.accept(*request, false)
}

func (supervisor *EdgeSupervisor) planTunnelRecovery() (contract.TunnelRecoveryPlan, error) {
	var plan contract.TunnelRecoveryPlan
	supervisor.mutex.Lock()
	failed := supervisor.journal
	supervisor.mutex.Unlock()

	if !failed.CutoverStarted || failed.Result.Status != "failed" || !contract.ValidEdgeDigest(failed.Result.ID) {
		return plan, errors.New("manual recovery requires a failed cutover")
	}

	nonce, err := Secret()
	if err != nil {
		return plan, err
	}

	// Restart the previously approved candidate. A failed explicit attempt
	// already points at its original snapshot, even if interrupted at launch.
	request := failed.Request
	if request.ManualRecovery == nil {
		request.Candidate.Executable = supervisor.imagePath(failed.Result.ID, "candidate")
	}
	request.Recovery = request.Candidate
	request.RecoverySHA256 = request.CandidateSHA256
	request.ManualRecovery = &contract.EdgeManualRecovery{
		FailedActivationID: failed.Result.ID,
		Nonce:              nonce,
		ExpiresAt:          supervisor.now().UTC().Add(5 * time.Minute),
	}

	result, err := supervisor.accept(request, true)
	if err != nil {
		return plan, err
	}
	if result.Status != "ready" || result.ID != request.ID() {
		return plan, errors.New("unexpected tunnel recovery preview")
	}

	supervisor.pendingRecovery = &request
	plan.ID = result.ID
	plan.Summary = fmt.Sprintf("Start the approved connector once for %s and verify its image, local readiness and signed public broker identity. No automatic retries.\nFailed activation %s\nCandidate SHA-256 %s\nApproval expires %s",
		request.Candidate.Endpoint, failed.Result.ID, request.CandidateSHA256, request.ManualRecovery.ExpiresAt.Format(time.RFC3339))
	return plan, nil
}
