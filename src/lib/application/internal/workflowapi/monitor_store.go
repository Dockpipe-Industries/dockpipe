package workflowapi

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type MonitorLoader func(context.Context, string) (contract.Job, error)

type monitorObservationKey struct{}

type monitorObservation struct {
	job                         *contract.Job
	bindSubmissionAuthority     func(authority string) bool
	submissionAuthority         string
	markCancellation            func(uncertain bool) bool
	cancellationMayHaveBeenSent func() bool
}

// BindBrokerSubmission persists the exact broker and caller authority before dispatch.
func BindBrokerSubmission(ctx context.Context, authority string) bool {
	observation, _ := ctx.Value(monitorObservationKey{}).(*monitorObservation)
	return observation == nil || observation.bindSubmissionAuthority == nil ||
		observation.bindSubmissionAuthority(authority)
}

// BrokerSubmissionAuthority identifies the durable authority of a recovering run.
func BrokerSubmissionAuthority(ctx context.Context) string {
	observation, _ := ctx.Value(monitorObservationKey{}).(*monitorObservation)
	if observation == nil {
		return ""
	}
	return observation.submissionAuthority
}

// MarkBrokerCancellation reserves a cancel dispatch before it reaches HTTP.
// The caller may clear the reservation only when it knows the write was never handed to HTTP.
func MarkBrokerCancellation(ctx context.Context, uncertain bool) bool {
	observation, _ := ctx.Value(monitorObservationKey{}).(*monitorObservation)
	return observation == nil || observation.markCancellation == nil || observation.markCancellation(uncertain)
}

// BrokerCancellationMayHaveBeenSent reports an unresolved dispatch reservation
// that cannot be reopened by the client without broker-side duplicate protection.
func BrokerCancellationMayHaveBeenSent(ctx context.Context) bool {
	observation, _ := ctx.Value(monitorObservationKey{}).(*monitorObservation)
	return observation != nil && observation.cancellationMayHaveBeenSent != nil && observation.cancellationMayHaveBeenSent()
}

// ObserveTerminalJob carries the authenticated terminal response to retention.
// The executor calls it synchronously before returning the corresponding run.
func ObserveTerminalJob(ctx context.Context, job contract.Job) {
	observation, ok := ctx.Value(monitorObservationKey{}).(*monitorObservation)
	if ok {
		summary := MonitorSummary(job)
		observation.job = &summary
	}
}

// RetainMonitorSummaries records authenticated terminal job metadata in the
// run store. The selector limits retention to the broker owned by this service.
func (service *Service) RetainMonitorSummaries(load MonitorLoader, retainFor func(api.Revision) bool) {
	if service.store != nil {
		service.loadMonitor = load
		service.retainMonitorFor = retainFor
	}
}

func (service *Service) retainMonitor(id string, revision api.Revision, observed *contract.Job) *contract.Job {
	if service.loadMonitor == nil || service.retainMonitorFor != nil && !service.retainMonitorFor(revision) || !filepath.IsLocal(id) {
		return nil
	}

	job := observed
	if job == nil || !validMonitorSummary(id, revision, job) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(service.ctx), 2*time.Second)
		loaded, err := service.loadMonitor(ctx, id)
		cancel()
		if err != nil {
			return nil
		}
		summary := MonitorSummary(loaded)
		job = &summary
		if !validMonitorSummary(id, revision, job) {
			return nil
		}
	}

	if err := infrastructure.WritePrivateJSONExclusive(service.store.monitorPath(id), job); err != nil {
		return nil
	}
	return job
}

func (store *RunStore) readMonitor(id string, revision api.Revision) (*contract.Job, error) {
	if !contract.ValidID(id) || !filepath.IsLocal(id) {
		return nil, nil
	}

	var job contract.Job
	if err := infrastructure.ReadPrivateJSON(store.monitorPath(id), 8<<10, &job); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !validMonitorSummary(id, revision, &job) {
		return nil, errors.New("invalid saved workflow monitor summary")
	}
	return &job, nil
}

func (store *RunStore) monitorDirectory() string {
	return filepath.Join(filepath.Dir(store.path), "workflow-monitors")
}

func (store *RunStore) monitorPath(id string) string {
	return filepath.Join(store.monitorDirectory(), id+".json")
}

// RetainedMonitorSummary returns a terminal record written before the
// service exposed the corresponding result.
func (service *Service) RetainedMonitorSummary(id string) (contract.Job, bool) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.runs[id]
	if !found || record.monitor == nil || record.pendingTerminal {
		return contract.Job{}, false
	}
	return MonitorSummary(*record.monitor), true
}

func MonitorSummary(job contract.Job) contract.Job {
	if job.Result != nil {
		result := *job.Result
		result.Log = ""
		result.Artifacts = nil
		job.Result = &result
	}
	return job
}

func validMonitorSummary(id string, revision api.Revision, job *contract.Job) bool {
	if job.ID != id || job.Submission.Validate() != nil || job.Target.Validate() != nil ||
		job.CreatedAt.IsZero() || remoteidentity.Fingerprint(job.RequestedBy) == "" {
		return false
	}
	if revision.Worker != (api.WorkflowWorker{}) &&
		job.Target != (contract.FeatureTarget{Node: revision.Worker.Node, Fingerprint: revision.Worker.Fingerprint, Generation: revision.Worker.Generation}) {
		return false
	}
	if delivery := revision.WorkspaceDelivery; delivery != nil && job.BundleHash != delivery.BundleDigest {
		return false
	}
	switch job.Status {
	case "success", "failure":
		if job.Result == nil {
			return false
		}
	case "cancelled":
		if job.Result == nil {
			return job.CancelRequested && job.ResultHash == ""
		}
	default:
		return false
	}

	digest, err := hex.DecodeString(job.ResultHash)
	return err == nil && len(digest) == 32 && job.ResultHash == strings.ToLower(job.ResultHash) &&
		job.Result.Status == job.Status && job.Result.Validate() == nil && job.Result.Log == "" && len(job.Result.Artifacts) == 0
}
