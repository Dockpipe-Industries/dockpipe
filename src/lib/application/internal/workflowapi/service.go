package workflowapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

const (
	MaxWorkflowBytes = 16 << 10
	maxRecords       = 64
	retention        = time.Hour
	approvalLifetime = 5 * time.Minute
	runDeadline      = 30 * time.Second
)

type Execute func(ctx context.Context, source, runID string) api.Run

type runRecord struct {
	request   api.StartRequest
	run       api.Run
	expiresAt time.Time
}

type approvalRecord struct {
	id        string
	expiresAt time.Time
}

type Service struct {
	ctx       context.Context
	source    string
	revision  string
	validate  func(string) error
	execute   Execute
	newRunID  func() (string, error)
	mu        sync.Mutex
	validated bool
	approval  approvalRecord
	active    bool
	runs      map[string]runRecord
	keys      map[string]string
	workers   sync.WaitGroup
}

func NewService(ctx context.Context, source string, validate func(string) error, execute Execute, newRunID func() (string, error)) *Service {
	digest := sha256.Sum256([]byte(source))
	return &Service{
		ctx: ctx, source: source, revision: hex.EncodeToString(digest[:]),
		validate: validate, execute: execute, newRunID: newRunID,
		runs: make(map[string]runRecord), keys: make(map[string]string),
	}
}

func (service *Service) Validate(input api.ValidateRequest) api.Validation {
	if len(input.YAML) > MaxWorkflowBytes {
		return api.Validation{Diagnostics: []string{"workflow exceeds the input limit"}}
	}
	if err := service.validate(input.YAML); err != nil {
		return api.Validation{Diagnostics: []string{err.Error()}}
	}
	if input.YAML != service.source {
		return api.Validation{Diagnostics: []string{"workflow does not match the operator-configured fixture"}}
	}

	service.mu.Lock()
	service.validated = true
	service.mu.Unlock()

	return api.Validation{RevisionID: service.revision, Digest: service.revision, Diagnostics: []string{}}
}

func (service *Service) Approve(input api.ApprovalRequest) (api.Approval, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	if !service.validated || input.RevisionID != service.revision {
		return api.Approval{}, problem(http.StatusNotFound, "validated revision not found")
	}

	var id [32]byte
	if _, err := rand.Read(id[:]); err != nil {
		return api.Approval{}, problem(http.StatusInternalServerError, "could not allocate approval")
	}
	service.approval = approvalRecord{id: hex.EncodeToString(id[:]), expiresAt: time.Now().Add(approvalLifetime)}
	return api.Approval{ID: service.approval.id}, nil
}

func (service *Service) Start(input api.StartRequest) (api.Run, *api.APIError) {
	if input.Target != "local" || len(input.IdempotencyKey) == 0 || len(input.IdempotencyKey) > 128 {
		return api.Run{}, problem(http.StatusBadRequest, "a local target and bounded idempotency key are required")
	}

	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	if id, exists := service.keys[input.IdempotencyKey]; exists {
		record := service.runs[id]
		if input != record.request {
			return api.Run{}, problem(http.StatusConflict, "idempotency key already identifies a different request")
		}
		return record.run, nil
	}

	if service.ctx.Err() != nil {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow service is stopping")
	}
	if !service.validated || input.RevisionID != service.revision {
		return api.Run{}, problem(http.StatusNotFound, "validated revision not found")
	}
	if input.ApprovalID == "" || input.ApprovalID != service.approval.id || !now.Before(service.approval.expiresAt) {
		return api.Run{}, problem(http.StatusForbidden, "a current approval is required")
	}
	if service.active || len(service.runs) >= maxRecords {
		return api.Run{}, problem(http.StatusServiceUnavailable, "workflow service is at capacity")
	}

	id, err := service.newRunID()
	if err != nil {
		return api.Run{}, problem(http.StatusInternalServerError, "could not allocate run ID")
	}

	run := api.Run{ID: id, RevisionID: service.revision, Status: "running"}
	service.runs[id] = runRecord{request: input, run: run}
	service.keys[input.IdempotencyKey] = id
	service.approval = approvalRecord{}
	service.active = true
	service.workers.Go(func() { service.run(id) })

	return run, nil
}

func (service *Service) run(id string) {
	ctx, cancel := context.WithTimeout(service.ctx, runDeadline)
	defer cancel()
	result := service.execute(ctx, service.source, id)
	result.ID = id
	result.RevisionID = service.revision

	service.mu.Lock()
	defer service.mu.Unlock()

	record := service.runs[id]
	record.run = result
	record.expiresAt = time.Now().Add(retention)
	service.runs[id] = record
	service.active = false
}

func (service *Service) Get(id string) (api.Run, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, ok := service.runs[id]
	if !ok {
		return api.Run{}, problem(http.StatusNotFound, "run not found")
	}
	return record.run, nil
}

func (service *Service) Wait() {
	service.mu.Lock()
	service.mu.Unlock()
	service.workers.Wait()
}

func (service *Service) prune(now time.Time) {
	for id, record := range service.runs {
		if !record.expiresAt.IsZero() && !now.Before(record.expiresAt) {
			delete(service.keys, record.request.IdempotencyKey)
			delete(service.runs, id)
		}
	}
}

func problem(status int, message string) *api.APIError {
	return &api.APIError{Status: status, Message: message}
}
