package workflowapi

import (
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
	if service.cleanupErr != nil || service.publicationErr != nil {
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

func (service *Service) Approve(input api.ApprovalRequest) (api.Approval, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	if service.cleanupErr != nil || service.publicationErr != nil {
		return api.Approval{}, problem(http.StatusServiceUnavailable, "workflow state is unavailable")
	}
	record, found := service.revisions[input.RevisionID]
	if !found {
		return api.Approval{}, problem(http.StatusNotFound, "validated revision not found")
	}
	if record.revision.Worker != service.approvalWorker(record.revision) {
		return api.Approval{}, problem(http.StatusConflict, "the worker changed; validate and review the workflow again")
	}
	// Fixed-fixture operators already supplied the reviewed bytes. Review
	// submitted revisions by fetching their source and supplying its digest.
	if (record.revision.Command != nil || record.revision.PairedProfile != nil || service.worker != (api.WorkflowWorker{}) || service.fixedSource == "" || input.Digest != "") && input.Digest != record.revision.Digest {
		return api.Approval{}, problem(http.StatusBadRequest, "the reviewed workflow digest is required")
	}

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
