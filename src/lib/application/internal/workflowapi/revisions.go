package workflowapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const approvalLifetime = 5 * time.Minute

type revisionRecord struct {
	revision  api.Revision
	expiresAt time.Time
	approval  approvalRecord
}

type approvalRecord struct {
	revoked   bool
	id        string
	expiresAt time.Time
}

func (service *Service) Validate(input api.ValidateRequest) api.Validation {
	if len(input.YAML) > MaxWorkflowBytes {
		return api.Validation{Diagnostics: []string{"workflow exceeds the input limit"}}
	}
	if err := service.validate(input.YAML); err != nil {
		return api.Validation{Diagnostics: []string{err.Error()}}
	}
	if service.fixedSource != "" && input.YAML != service.fixedSource {
		return api.Validation{Diagnostics: []string{"workflow does not match the operator-configured fixture"}}
	}

	if !validWorkflowArtifacts(input.Artifacts) {
		return api.Validation{Diagnostics: []string{"artifacts must be unique relative output paths"}}
	}

	revision := api.Revision{YAML: input.YAML, Worker: service.worker, Artifacts: slices.Clone(input.Artifacts)}
	revision.ID = workflowFingerprint(revision)
	revision.Digest = revision.ID
	return service.retainRevision(revision)
}

func validWorkflowArtifacts(paths []string) bool {
	if len(paths) > 32 {
		return false
	}
	seen := map[string]bool{"config.yml": true, "events.jsonl": true, "events-index.json": true}
	for _, name := range paths {
		key := strings.ToLower(name)
		if !contract.SafeRelative(name) || len(name) > 512 || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func workflowFingerprint(revision api.Revision) string {
	if delivery := revision.WorkspaceDelivery; delivery != nil {
		identity := api.Revision{WorkspaceDelivery: &api.WorkspaceWorkflowDelivery{
			SourceDigest: delivery.SourceDigest, BundleDigest: delivery.BundleDigest,
		}, Worker: revision.Worker}
		if IsEmbeddedDelivery(revision) {
			identity.Kind = revision.Kind
		}
		data, _ := json.Marshal(identity)
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	data := []byte(revision.YAML)
	if revision.Worker != (api.WorkflowWorker{}) || len(revision.Artifacts) != 0 {
		data, _ = json.Marshal(api.Revision{YAML: revision.YAML, Worker: revision.Worker, Artifacts: revision.Artifacts})
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (service *Service) retainRevision(revision api.Revision) api.Validation {
	id := revision.ID
	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	if !service.stateAvailable() {
		return api.Validation{Diagnostics: []string{"workflow state is unavailable"}}
	}
	if _, found := service.revisions[id]; !found {
		if len(service.revisions) >= maxRecords {
			return api.Validation{Diagnostics: []string{"workflow revision store is at capacity"}}
		}
		service.revisions[id] = revisionRecord{
			revision:  revision,
			expiresAt: now.Add(retention),
		}
		if !service.saveState() {
			delete(service.revisions, id)
			return api.Validation{Diagnostics: []string{"workflow state could not record the revision"}}
		}
	}
	return api.Validation{RevisionID: id, Digest: id, Diagnostics: []string{}}
}

func (service *Service) Revision(id string) (api.Revision, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.revisions[id]
	if !found {
		return api.Revision{}, problem(http.StatusNotFound, "validated revision not found")
	}
	return copyRevision(record.revision), nil
}

// UseApprovalAuthenticator is configured once before serving requests.
// Operator credentials are still required by the HTTP route.
func (service *Service) UseApprovalAuthenticator(authenticate ApprovalAuthenticator) {
	service.authenticateApproval = authenticate
}

func (service *Service) approvalCandidate(input api.ApprovalRequest, now time.Time) (revisionRecord, *api.APIError) {
	service.prune(now)
	if !service.stateAvailable() {
		return revisionRecord{}, problem(http.StatusServiceUnavailable, "workflow state is unavailable")
	}
	record, found := service.revisions[input.RevisionID]
	if !found {
		return revisionRecord{}, problem(http.StatusNotFound, "validated revision not found")
	}
	if record.revision.Worker != service.approvalWorker(record.revision) {
		return revisionRecord{}, problem(http.StatusConflict, "the worker changed; validate and review the workflow again")
	}
	// Fixed-fixture operators already supplied the reviewed bytes. Review
	// submitted revisions by fetching their source and supplying its digest.
	fixedFixture := service.fixedSource != "" && record.revision.Command == nil &&
		record.revision.PairedProfile == nil && service.worker == (api.WorkflowWorker{})
	allowImplicitDigest := fixedFixture && service.authenticateApproval == nil && input.Digest == ""
	if !allowImplicitDigest && input.Digest != record.revision.Digest {
		return revisionRecord{}, problem(http.StatusBadRequest, "the reviewed workflow digest is required")
	}

	return record, nil
}

func (service *Service) Approve(input api.ApprovalRequest) (api.Approval, *api.APIError) {
	return service.approve(service.ctx, input)
}

func (service *Service) approve(ctx context.Context, input api.ApprovalRequest) (api.Approval, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	record, failure := service.approvalCandidate(input, time.Now())
	if failure != nil {
		return api.Approval{}, failure
	}

	if service.authenticateApproval != nil {
		if service.approvalPending {
			return api.Approval{}, problem(http.StatusConflict, "another approval prompt is pending")
		}
		if service.stopping || service.ctx.Err() != nil || ctx.Err() != nil {
			return api.Approval{}, problem(http.StatusForbidden, "approval cancelled")
		}

		err := service.confirmApproval(ctx, record.revision.Digest)
		if err != nil {
			return api.Approval{}, problem(http.StatusForbidden, "local approval authentication failed or was cancelled")
		}

		current, failure := service.approvalCandidate(input, time.Now())
		if failure != nil {
			return api.Approval{}, failure
		}
		if current.expiresAt != record.expiresAt || current.approval != record.approval {
			return api.Approval{}, problem(http.StatusConflict, "revision or approval changed during authentication")
		}
		record = current
	}

	if service.stopping || service.ctx.Err() != nil || ctx.Err() != nil {
		return api.Approval{}, problem(http.StatusForbidden, "approval cancelled")
	}
	now := time.Now()
	var id [32]byte
	if _, err := rand.Read(id[:]); err != nil {
		return api.Approval{}, problem(http.StatusInternalServerError, "could not allocate approval")
	}

	approval := approvalRecord{id: hex.EncodeToString(id[:]), expiresAt: now.Add(approvalLifetime)}
	record.approval = approval
	service.revisions[input.RevisionID] = record
	return api.Approval{ID: approval.id, ExpiresAt: approval.expiresAt}, nil
}

func (service *Service) RevokeApproval(approvalID string) (api.Approval, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	for id, record := range service.revisions {
		if approvalID != "" && record.approval.id == approvalID && now.Before(record.approval.expiresAt) {
			record.approval = approvalRecord{revoked: true}
			service.revisions[id] = record
			return api.Approval{ID: approvalID, Revoked: true}, nil
		}
	}
	return api.Approval{}, problem(http.StatusNotFound, "active approval not found")
}

const approvalPromptTimeout = 2 * time.Minute

func (service *Service) confirmApproval(parent context.Context, digest string) error {
	// The caller holds mu. Release it during interaction so status, revocation
	// and shutdown remain responsive. Restore the lock even on a prompt panic.
	service.approvalPending = true
	service.mu.Unlock()
	defer func() {
		service.mu.Lock()
		service.approvalPending = false
	}()

	ctx, cancel := context.WithTimeout(parent, approvalPromptTimeout)
	defer cancel()
	stop := context.AfterFunc(service.ctx, cancel)
	defer stop()

	if err := service.authenticateApproval(ctx, digest); err != nil {
		return err
	}
	return ctx.Err()
}
