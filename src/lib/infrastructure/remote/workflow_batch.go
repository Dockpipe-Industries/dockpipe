package remote

import (
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

// The broker mutex serializes approval, revocation, submission and claim.
// Only the consumed job IDs survive restart, never authority to start work.
type workflowBatch struct {
	id       string
	plan     contract.WorkflowBatch
	issued   time.Time
	deadline time.Time
}

func (batch workflowBatch) current(now time.Time) bool {
	return !now.Before(batch.issued) && !now.UTC().Before(batch.issued.UTC()) &&
		securityBefore(now, batch.deadline)
}

// Treat values from requests and recovered job metadata alike. Keep each
// field a bounded single token even with a plain-text service log handler.
func batchAuditToken(value string) string {
	if value == "" {
		return ""
	}

	value = strings.ReplaceAll(value, "\r", "_")
	value = strings.ReplaceAll(value, "\n", "_")
	if !contract.ValidID(value) {
		return "invalid"
	}

	return value
}

func auditBatch(event, client, batchID, jobID string) {
	actor := "scheduler"
	switch event {
	case "approved", "revoked", "owner-cancel", "policy-replaced", "receipt-recovered":
		actor = "owner"
	case "claimed", "success", "failure", "cancelled":
		actor = "worker"
	case "expired", "restart-cancelled", "assignment-denied", "pending-cancelled":
		actor = "broker"
	}
	slog.Info("remote.workflow.batch", "event", batchAuditToken(event), "actor", actor,
		"client", Hash(client), "batch", batchAuditToken(batchID), "job", batchAuditToken(jobID))
}

func (b *Broker) batchClient(key string) bool {
	if b.state.AccessPolicy == nil {
		return false
	}

	for _, rule := range b.state.AccessPolicy.Rules {
		if rule.ClientKey == key {
			return len(rule.Grants) == 1 && rule.Grants[0].Feature == contract.BatchFeature
		}
	}
	return false
}

func (b *Broker) batchGrantAllows(key string, job contract.Submission) bool {
	grants := b.accessGrants(key, job.Node, job.Target.Fingerprint)
	return len(grants) == 1 && grants[0].Feature == contract.BatchFeature &&
		grants[0].AllowsRoot(job.Root) && slices.Contains(grants[0].Bundles, job.BundleHash)
}

func (b *Broker) endBatch(key, reason string) bool {
	batch := b.batches[key]
	delete(b.batches, key)
	auditBatch(reason, key, batch.id, "")

	changed := false
	for _, entry := range batch.plan.Jobs {
		job, ok := b.state.Jobs[entry.ID]
		if ok && job.BatchID == batch.id && job.Status == "queued" {
			b.state.Jobs[entry.ID], _ = job.Cancel()
			auditBatch("pending-cancelled", key, batch.id, entry.ID)
			changed = true
		}
	}
	return changed
}

func (b *Broker) expireBatches(now time.Time) error {
	changed := false
	for key, batch := range b.batches {
		if !batch.current(now) && b.endBatch(key, "expired") {
			changed = true
		}
	}
	if changed {
		return b.save()
	}
	return nil
}

func (b *Broker) approveBatch(raw []byte) (any, error) {
	var plan contract.WorkflowBatch
	now := time.Now()
	if Decode(raw, &plan) != nil || plan.Validate(now) != nil {
		return nil, errAccessDenied
	}
	if err := b.expireBatches(now); err != nil {
		return nil, err
	}
	if active, exists := b.batches[plan.ClientKey]; exists {
		// A lost approval reply must not strand an owner without a revoke ID.
		if active.plan.ExpiresAt.Equal(plan.ExpiresAt) && slices.Equal(active.plan.Jobs, plan.Jobs) {
			auditBatch("receipt-recovered", plan.ClientKey, active.id, "")
			return map[string]string{"batch_id": active.id}, nil
		}
		return nil, errors.New("revoke the current batch before approving another")
	}

	for _, entry := range plan.Jobs {
		if !b.batchGrantAllows(plan.ClientKey, entry) || !b.workerAllowsWorkflow(entry) {
			return nil, errAccessDenied
		}
		if _, _, err := b.lookupJob(entry.ID); !os.IsNotExist(err) {
			return nil, errAccessDenied
		}
		for _, active := range b.batches {
			for _, reserved := range active.plan.Jobs {
				if reserved.ID == entry.ID {
					return nil, errAccessDenied
				}
			}
		}
	}

	id, err := Secret()
	if err != nil {
		return nil, err
	}
	if b.batches == nil {
		b.batches = make(map[string]workflowBatch)
	}

	// Preserve both elapsed and wall-clock limits across sleep or clock changes.
	b.batches[plan.ClientKey] = workflowBatch{
		id: id, plan: plan, issued: now, deadline: now.Add(plan.ExpiresAt.Sub(now)),
	}
	for _, entry := range plan.Jobs {
		auditBatch("approved", plan.ClientKey, id, entry.ID)
	}
	return map[string]string{"batch_id": id}, nil
}

func (b *Broker) revokeBatch(raw []byte) (any, error) {
	var request struct {
		ID string `json:"id"`
	}
	if Decode(raw, &request) != nil {
		return nil, errAccessDenied
	}

	for key, batch := range b.batches {
		if batch.id == request.ID {
			if b.endBatch(key, "revoked") {
				if err := b.save(); err != nil {
					return nil, err
				}
			}
			return map[string]string{"revoked": request.ID}, nil
		}
	}
	return nil, errAccessDenied
}

func (b *Broker) batchAllows(key, id string, entry contract.Submission) bool {
	batch, ok := b.batches[key]
	return ok && batch.id == id && batch.current(time.Now()) &&
		slices.Contains(batch.plan.Jobs, entry) && b.batchGrantAllows(key, entry)
}

func (b *Broker) submitBatch(key string, raw []byte) (any, error) {
	var submission contract.BatchSubmission
	if Decode(raw, &submission) != nil || !contract.ValidID(submission.Request.ID) || !contract.ValidID(submission.BatchID) {
		auditBatch("invalid", key, "", "")
		return nil, errAccessDenied
	}
	if err := b.expireBatches(time.Now()); err != nil {
		return nil, err
	}

	request := submission.Request
	if !b.batchAllows(key, submission.BatchID, request.Submission) {
		auditBatch("denied", key, submission.BatchID, request.ID)
		return nil, errAccessDenied
	}

	// Only parse workflow content after matching a current, reviewed entry.
	if submission.Validate() != nil {
		auditBatch("invalid-payload", key, submission.BatchID, request.ID)
		return nil, errAccessDenied
	}

	job, err := b.submitWorkflow(request, key, submission.BatchID)
	if err != nil {
		auditBatch("refused", key, submission.BatchID, request.ID)
		return nil, errAccessDenied
	}

	auditBatch("accepted", key, submission.BatchID, job.ID)
	// The scheduler only needs a receipt, never worker sessions or results.
	return contract.Job{Submission: job.Submission, BatchID: job.BatchID, Status: job.Status}, nil
}
