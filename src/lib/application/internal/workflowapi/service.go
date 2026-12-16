package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const (
	MaxWorkflowBytes = 16 << 10
	MaxOutputBytes   = 8 << 10
	maxRecords       = 64
	retention        = time.Hour
	runDeadline      = 30 * time.Second
)

type Execute func(ctx context.Context, revision api.Revision, runID string) api.Run
type Reconcile func(ctx context.Context, revision api.Revision, runID string, cancelRequested bool) (api.Run, bool)

type runRecord struct {
	key                 string
	requestFingerprint  string
	run                 api.Run
	artifacts           []string
	command             bool
	kind                string
	profileBroker       string
	submissionAuthority string
	submissionTracked   bool
	artifactDigest      string
	monitor             *contract.Job
	expiresAt           time.Time
	cancelRequestedAt   time.Time
	cancelUncertain     bool
	cancelKnownUnsent   bool
	cancel              context.CancelFunc
	pendingTerminal     bool
	brokerOwned         bool
}

type runFileCleanup struct {
	artifacts bool
	monitor   bool
}

// ApprovalAuthenticator confirms one reviewed revision on the listener host.
// An error denies the request without issuing an approval.
type ApprovalAuthenticator func(ctx context.Context, digest string) error

type Service struct {
	authenticateApproval      ApprovalAuthenticator
	approvalPending           bool
	ctx                       context.Context
	fixedSource               string
	validate                  func(string) error
	execute                   Execute
	executeCommand            ExecuteCommand
	commandRevisionsEnabled   bool
	pairedProfilesEnabled     bool
	environmentAppliesEnabled bool
	commandHelp               api.CommandHelp
	commandWorker             api.WorkflowWorker
	worker                    api.WorkflowWorker
	newRunID                  func() (string, error)
	mu                        sync.Mutex
	revisions                 map[string]revisionRecord
	active                    bool
	stopping                  bool
	runs                      map[string]runRecord
	keys                      map[string]string
	workers                   sync.WaitGroup
	store                     *RunStore
	pendingCleanup            map[string]runFileCleanup
	cleanupErr                error
	publicationErr            error
	loadArtifacts             ArtifactLoader
	retainArtifactsFor        func(api.Revision) bool
	loadMonitor               MonitorLoader
	retainMonitorFor          func(api.Revision) bool
	brokerOwnsExecution       func(api.Revision) bool
	reconcile                 Reconcile
}

// UseWorkflowWorker binds subsequent workflow revisions to a fixed broker target.
// Configure it before restoring state or accepting requests.
func (service *Service) UseWorkflowWorker(worker api.WorkflowWorker) {
	service.worker = worker
}

// ReconcileBrokerRuns keeps admission fenced while an external run's outcome
// is uncertain. Configure it before restoring state or accepting requests.
func (service *Service) ReconcileBrokerRuns(owns func(api.Revision) bool, reconcile Reconcile) {
	service.brokerOwnsExecution = owns
	service.reconcile = reconcile
}

func NewService(ctx context.Context, fixedSource string, validate func(string) error, execute Execute, newRunID func() (string, error)) *Service {
	return &Service{
		ctx: ctx, fixedSource: fixedSource, validate: validate, execute: execute, newRunID: newRunID,
		revisions: make(map[string]revisionRecord), runs: make(map[string]runRecord), keys: make(map[string]string),
	}
}

func (service *Service) Start(input api.StartRequest) (api.Run, *api.APIError) {
	return service.start(input, "")
}

func (service *Service) StartEnvironmentApply(input api.StartRequest) (api.Run, *api.APIError) {
	return service.start(input, environmentApplyRevisionKind)
}

func (service *Service) start(input api.StartRequest, requiredKind string) (api.Run, *api.APIError) {
	if (input.Target != "local" && input.Target != "paired") || len(input.IdempotencyKey) == 0 || len(input.IdempotencyKey) > 128 {
		return api.Run{}, problem(http.StatusBadRequest, "an execution target and bounded idempotency key are required")
	}

	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	if id, exists := service.keys[input.IdempotencyKey]; exists {
		record := service.runs[id]
		if startFingerprint(input) != record.requestFingerprint {
			return api.Run{}, problem(http.StatusConflict, "idempotency key already identifies a different request")
		}
		if requiredKind != "" && record.kind != requiredKind {
			return api.Run{}, problem(http.StatusBadRequest, "an environment apply revision is required")
		}
		return service.readRun(record)
	}

	if !service.stateAvailable() {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow state is unavailable")
	}
	if service.stopping || service.ctx.Err() != nil {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow service is stopping")
	}
	revision, found := service.revisions[input.RevisionID]
	if !found {
		return api.Run{}, problem(http.StatusNotFound, "validated revision not found")
	}
	profile := revision.revision.PairedProfile
	if profile != nil && !service.pairedProfilesEnabled {
		return api.Run{}, problem(http.StatusForbidden, "paired profile revisions are disabled")
	}
	paired := profile != nil || revision.revision.WorkspaceDelivery != nil && !IsEmbeddedDelivery(revision.revision)
	if (input.Target == "paired") != paired {
		return api.Run{}, problem(http.StatusBadRequest, "execution target differs from the reviewed revision")
	}
	if requiredKind != "" && revision.revision.Kind != requiredKind {
		return api.Run{}, problem(http.StatusBadRequest, "an environment apply revision is required")
	}
	if revision.revision.Command != nil && service.executeCommand == nil {
		return api.Run{}, problem(http.StatusForbidden, "command revisions are disabled")
	}
	if input.ApprovalID == "" || input.ApprovalID != revision.approval.id || !now.Before(revision.approval.expiresAt) {
		return api.Run{}, problem(http.StatusForbidden, "a current approval for this revision is required")
	}
	if service.active || len(service.runs) >= maxRecords {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow service is at capacity")
	}

	id, err := service.newRunID()
	if err != nil {
		return api.Run{}, problem(http.StatusInternalServerError, "could not allocate run ID")
	}

	if _, collision := service.runs[id]; collision {
		return api.Run{}, problem(http.StatusServiceUnavailable, "could not allocate a unique run ID")
	}

	ctx, cancel := context.WithTimeout(service.ctx, runDeadline)
	run := api.Run{ID: id, RevisionID: input.RevisionID, Status: "running", StartedAt: now}
	var profileBroker string
	if profile != nil {
		profileBroker = profile.BrokerFingerprint
	}
	brokerOwned := service.brokerOwnsExecution != nil && service.brokerOwnsExecution(revision.revision)
	service.runs[id] = runRecord{
		key: input.IdempotencyKey, requestFingerprint: startFingerprint(input), run: run, cancel: cancel,
		artifacts: revision.revision.Artifacts, command: revision.revision.Command != nil, kind: revision.revision.Kind, profileBroker: profileBroker,
		brokerOwned: brokerOwned, submissionTracked: brokerOwned,
	}
	service.keys[input.IdempotencyKey] = id
	if !service.saveState() {
		cancel()
		delete(service.runs, id)
		delete(service.keys, input.IdempotencyKey)
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow state could not record the start")
	}
	revision.approval = approvalRecord{}
	service.revisions[input.RevisionID] = revision
	service.active = true
	service.workers.Go(func() {
		defer cancel()
		service.run(ctx, id, revision.revision)
	})

	return run, nil
}

func (service *Service) run(ctx context.Context, id string, revision api.Revision) {
	observation := service.observeRun(id)
	ctx = context.WithValue(ctx, monitorObservationKey{}, &observation)
	var result api.Run
	if revision.Command == nil {
		result = service.execute(ctx, revision, id)
	} else {
		result = service.executeCommand(ctx, revision.Command.Arguments, id)
	}
	if result.Status == "unknown" && service.brokerOwnsExecution != nil && service.brokerOwnsExecution(revision) {
		service.reconcileRun(id, revision)
		return
	}
	service.finishRun(id, revision, result, observation.job, false)
}

func (service *Service) reconcileRun(id string, revision api.Revision) {
	service.mu.Lock()
	record := service.runs[id]
	record.cancel = nil
	service.runs[id] = record
	service.mu.Unlock()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for service.ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(service.ctx, 3*time.Second)
		observation := service.observeRun(id)
		observation.submissionAuthority = record.submissionAuthority
		attempt = context.WithValue(attempt, monitorObservationKey{}, &observation)
		result, confirmed := service.reconcile(attempt, revision, id, record.run.CancelRequested)
		cancel()
		if confirmed {
			service.finishRun(id, revision, result, observation.job, true)
			return
		}
		select {
		case <-service.ctx.Done():
			return
		case <-ticker.C:
		}
	}
	// Leave the original durable record available for reconciliation after restart.
}

func (service *Service) bindSubmissionAuthority(id, authority string) bool {
	service.mu.Lock()
	defer service.mu.Unlock()

	record, found := service.runs[id]
	if !found || record.run.Status != "running" {
		return false
	}
	if !record.brokerOwned {
		return true
	}
	if !validSubmissionAuthority(authority) {
		return false
	}
	if record.submissionAuthority != "" {
		return record.submissionAuthority == authority
	}

	updated := record
	updated.submissionAuthority = authority
	updated.submissionTracked = true
	service.runs[id] = updated
	if !service.saveState() {
		service.runs[id] = record
		return false
	}

	return true
}

func (service *Service) observeRun(id string) monitorObservation {
	return monitorObservation{
		bindSubmissionAuthority: func(authority string) bool {
			return service.bindSubmissionAuthority(id, authority)
		},
		markCancellation: func(uncertain bool) bool {
			return service.markBrokerCancellation(id, uncertain)
		},
		cancellationMayHaveBeenSent: func() bool {
			service.mu.Lock()
			defer service.mu.Unlock()

			record := service.runs[id]
			return record.cancelUncertain && !record.cancelKnownUnsent
		},
	}
}

func (service *Service) markBrokerCancellation(id string, uncertain bool) bool {
	service.mu.Lock()
	defer service.mu.Unlock()

	record, found := service.runs[id]
	if !found || record.run.Status != "running" {
		return false
	}
	if !record.brokerOwned {
		return true
	}
	if !uncertain && record.cancelUncertain {
		// Keep the proof in memory if a transient store error prevents the
		// clear. The saved uncertainty still fences a restart before recovery.
		record.cancelKnownUnsent = true
		service.runs[id] = record
	}
	if record.cancelKnownUnsent {
		cleared := record
		cleared.cancelUncertain = false
		cleared.cancelKnownUnsent = false
		if !service.saveBrokerCancellation(id, record, cleared) {
			return false
		}
		record = cleared
	}
	if record.cancelUncertain == uncertain {
		return !uncertain
	}

	updated := record
	updated.cancelUncertain = uncertain
	return service.saveBrokerCancellation(id, record, updated)
}

func (service *Service) saveBrokerCancellation(id string, previous, updated runRecord) bool {
	service.runs[id] = updated
	if !service.saveState() {
		service.runs[id] = previous
		return false
	}
	return true
}

func (service *Service) finishRun(id string, revision api.Revision, result api.Run, job *contract.Job, recovering bool) {
	monitor := service.retainMonitor(id, revision, job)
	var artifactDigest string
	if result.Status == "succeeded" && service.loadArtifacts != nil && len(revision.Artifacts) != 0 &&
		(service.retainArtifactsFor == nil || service.retainArtifactsFor(revision)) {
		var err error
		artifactDigest, err = service.retainArtifacts(id, revision.Artifacts, recovering)
		if err != nil {
			result.Status = "failed"
			exitCode := -1
			result.ExitCode = &exitCode
			result.FailureReason = "workflow completed but artifact retention failed"
		}
	}
	service.mu.Lock()
	defer service.mu.Unlock()

	finishedAt := time.Now()
	record := service.runs[id]
	result.ID = id
	result.RevisionID = record.run.RevisionID
	result.StartedAt = record.run.StartedAt
	result.FinishedAt = &finishedAt
	result.CancelRequested = result.CancelRequested || record.run.CancelRequested
	record.run = result
	record.artifactDigest = artifactDigest
	record.monitor = monitor
	record.expiresAt = finishedAt.Add(retention)
	record.cancel = nil
	service.runs[id] = record
	service.active = false
	if !service.saveState() {
		record.pendingTerminal = true
		service.runs[id] = record
	}
}

func (service *Service) readRun(record runRecord) (api.Run, *api.APIError) {
	if record.pendingTerminal && !service.saveState() {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow result could not be recorded")
	}
	return record.run, nil
}

func (service *Service) Get(id string) (api.Run, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, ok := service.runs[id]
	if !ok {
		return api.Run{}, problem(http.StatusNotFound, "run not found")
	}
	return service.readRun(record)
}

// UsesConfiguredWorker identifies runs routed to configured broker state when present.
func (service *Service) UsesConfiguredWorker(id string) bool {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.runs[id]
	return found && !record.command && !isEmbeddedDeliveryKind(record.kind) && record.kind != pairedProfileRevisionKind
}

func (service *Service) EnablePairedProfiles() {
	service.pairedProfilesEnabled = true
}

func (service *Service) PairedProfileBroker(id string) (string, bool) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.runs[id]
	return record.profileBroker, found && record.kind == pairedProfileRevisionKind
}

func (service *Service) List() []api.Run {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	result := make([]api.Run, 0, len(service.runs))
	for _, record := range service.runs {
		summary := record.run
		summary.Output = ""
		if record.pendingTerminal {
			summary.Status = "unknown"
			summary.ExitCode = nil
			summary.FinishedAt = nil
			summary.FailureReason = "workflow result could not be recorded"
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].StartedAt.Equal(result[j].StartedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].StartedAt.After(result[j].StartedAt)
	})
	return result
}

func (service *Service) Cancel(id string) (api.Run, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	record, found := service.runs[id]
	if !found {
		return api.Run{}, problem(http.StatusNotFound, "run not found")
	}
	if record.brokerOwned && record.cancel == nil && record.run.Status == "running" {
		return api.Run{}, problem(http.StatusConflict, "use the run monitor to cancel a recovering broker job")
	}
	if record.cancel != nil && !record.run.CancelRequested {
		requested := record
		requested.run.CancelRequested = true
		requested.cancelRequestedAt = now
		service.runs[id] = requested
		if !service.saveState() {
			service.runs[id] = record
			return api.Run{}, problem(http.StatusServiceUnavailable, "workflow state could not record the cancellation request")
		}
		requested.cancel()
		record = requested
	}
	return service.readRun(record)
}

func (service *Service) Wait() {
	service.mu.Lock()
	service.stopping = true
	service.mu.Unlock()
	service.workers.Wait()
}

func (service *Service) prune(now time.Time) {
	for id, record := range service.runs {
		if !record.pendingTerminal && !record.expiresAt.IsZero() && !now.Before(record.expiresAt) {
			if service.store != nil {
				cleanup := runFileCleanup{
					artifacts: record.artifactDigest != "",
					monitor:   record.monitor != nil,
				}
				// A broker payload can exist before its digest is recorded.
				// Older run IDs that cannot name a payload have nothing to remove.
				if !cleanup.artifacts && record.brokerOwned && len(record.artifacts) != 0 {
					_, err := service.store.artifactPath(id)
					cleanup.artifacts = err == nil
				}
				if cleanup.artifacts || cleanup.monitor {
					if service.pendingCleanup == nil {
						service.pendingCleanup = make(map[string]runFileCleanup)
					}
					service.pendingCleanup[id] = cleanup
				}
			}
			delete(service.keys, record.key)
			delete(service.runs, id)
		}
	}
	service.retryRunFileCleanup()

	for id, revision := range service.revisions {
		if now.Before(revision.expiresAt) || now.Before(revision.approval.expiresAt) {
			continue
		}
		inUse := false
		for _, record := range service.runs {
			if record.run.RevisionID == id && record.run.Status == "running" {
				inUse = true
				break
			}
		}
		if !inUse {
			delete(service.revisions, id)
		}
	}
}

func (service *Service) retryRunFileCleanup() {
	service.cleanupErr = nil
	for id, cleanup := range service.pendingCleanup {
		if cleanup.artifacts {
			if err := service.store.removeArtifacts(id); err != nil {
				service.cleanupErr = err
			} else {
				cleanup.artifacts = false
			}
		}
		if cleanup.monitor {
			if err := removeRunFile(service.store.monitorPath(id)); err != nil {
				service.cleanupErr = err
			} else {
				cleanup.monitor = false
			}
		}
		if cleanup.artifacts || cleanup.monitor {
			service.pendingCleanup[id] = cleanup
		} else {
			delete(service.pendingCleanup, id)
		}
	}
}

func problem(status int, message string) *api.APIError {
	return &api.APIError{Status: status, Message: message}
}

func startFingerprint(input api.StartRequest) string {
	data, _ := json.Marshal(input)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
