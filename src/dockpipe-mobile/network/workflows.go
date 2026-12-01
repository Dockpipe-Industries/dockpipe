package network

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

type WorkflowRun struct {
	ID        string    `json:"id"`
	Machine   string    `json:"machine"`
	Profile   string    `json:"profile"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// RecentWorkflowRuns uses the broker's scoped history. A session can only
// receive runs requested by its enrollment and still allowed by its grants.
func (session *Session) RecentWorkflowRuns(ctx context.Context) ([]WorkflowRun, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	var jobs []contract.Job
	if err := session.client.Call(ctx, "/v1/jobs", struct{}{}, &jobs); err != nil {
		return nil, errors.New("could not load workflow activity. Check the network and try again")
	}

	const limit = 50
	runs := make([]WorkflowRun, 0, min(limit, len(jobs)))
	for index := len(jobs) - 1; index >= 0 && len(runs) < limit; index-- {
		job := jobs[index]
		runs = append(runs, WorkflowRun{
			ID: job.ID, Machine: job.Node, Profile: job.Profile, Status: job.Status, CreatedAt: job.CreatedAt,
		})
	}

	return runs, nil
}

type WorkflowChoice struct {
	Profile string                 `json:"profile"`
	Target  contract.FeatureTarget `json:"target"`
}

func (session *Session) InstalledWorkflows(ctx context.Context) ([]WorkflowChoice, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	catalogs, err := session.client.InstalledWorkflowCatalog(ctx)
	if err != nil {
		var status *remote.HTTPError
		if errors.As(err, &status) && status.StatusCode == http.StatusConflict {
			return nil, errors.New("update the network broker to list installed workflows")
		}
		return nil, viewError(err)
	}

	choices := make([]WorkflowChoice, 0)
	for _, catalog := range catalogs {
		for _, profile := range catalog.WorkflowProfiles {
			choices = append(choices, WorkflowChoice{Profile: profile, Target: catalog.Target})
		}
	}
	return choices, nil
}

func (session *Session) RunInstalledWorkflow(ctx context.Context, target contract.FeatureTarget, profile string) (RunDetails, error) {
	return session.runInstalledWorkflow(ctx, target, profile, "")
}

// RetryInstalledWorkflow reconciles or retransmits the exact reviewed submission.
func (session *Session) RetryInstalledWorkflow(ctx context.Context, target contract.FeatureTarget, profile, id string) (RunDetails, error) {
	if !secret(id) {
		return RunDetails{}, errors.New("retry requires the original run ID")
	}
	if run, found, err := session.findReviewedProfileRun(ctx, target, profile, id); found || err != nil {
		return run, err
	}
	return session.runInstalledWorkflow(ctx, target, profile, id)
}

func (session *Session) runInstalledWorkflow(ctx context.Context, target contract.FeatureTarget, profile, id string) (RunDetails, error) {
	if target.Validate() != nil || !contract.ValidID(profile) {
		return RunDetails{}, errors.New("choose a workflow and an available machine")
	}

	choices, err := session.InstalledWorkflows(ctx)
	if err != nil {
		return RunDetails{}, err
	}
	if !slices.Contains(choices, WorkflowChoice{Profile: profile, Target: target}) {
		return RunDetails{}, errors.New("this workflow or machine changed. Refresh Workflows and try again")
	}

	if id != "" {
		return session.submitProfileWithID(ctx, target, profile, id)
	}
	return session.submitProfile(ctx, target, profile)
}

func (session *Session) CancelWorkflowRun(ctx context.Context, id, machine string) (RunDetails, error) {
	current, err := session.lookupRun(ctx, id, machine)
	if err != nil {
		return RunDetails{}, err
	}
	if current.Status != "queued" && current.Status != "running" || current.CancelRequested {
		return runDetails(current), nil
	}

	var job contract.Job
	if err := session.client.Call(ctx, "/v1/cancel", map[string]string{"id": id}, &job); err != nil {
		return RunDetails{}, viewError(err)
	}
	if job.ID != id || job.Node != machine {
		return RunDetails{}, errors.New("the broker returned a different run")
	}
	return runDetails(job), nil
}
