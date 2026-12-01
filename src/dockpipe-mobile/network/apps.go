package network

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

type MobileApp struct {
	contract.RemoteApp
	Target contract.FeatureTarget `json:"target"`
}

type RunDetails struct {
	ID              string                 `json:"id"`
	Machine         string                 `json:"machine"`
	Target          contract.FeatureTarget `json:"target,omitzero"`
	Profile         string                 `json:"profile,omitempty"`
	Status          string                 `json:"status"`
	Log             string                 `json:"log"`
	Truncated       bool                   `json:"truncated"`
	LogObserved     bool                   `json:"logObserved"`
	CancelRequested bool                   `json:"cancelRequested"`
}

func (session *Session) Apps(ctx context.Context) ([]MobileApp, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	catalogs, err := session.client.FeatureCatalog(ctx)
	if err != nil {
		return nil, viewError(err)
	}

	apps := make([]MobileApp, 0)
	for _, catalog := range catalogs {
		for _, app := range catalog.Apps {
			apps = append(apps, MobileApp{RemoteApp: app, Target: catalog.Target})
		}
	}
	sort.SliceStable(apps, func(i, j int) bool {
		if apps[i].Title == apps[j].Title {
			return apps[i].Target.Node < apps[j].Target.Node
		}
		return apps[i].Title < apps[j].Title
	})

	return apps, nil
}

func (session *Session) LaunchApp(ctx context.Context, target contract.FeatureTarget, profile string) (RunDetails, error) {
	return session.launchApp(ctx, target, profile, "")
}

// RetryAppLaunch reuses the original submission ID after an unconfirmed launch.
func (session *Session) RetryAppLaunch(ctx context.Context, target contract.FeatureTarget, profile, id string) (RunDetails, error) {
	if !secret(id) {
		return RunDetails{}, errors.New("retry requires the original run ID")
	}
	if run, found, err := session.findReviewedProfileRun(ctx, target, profile, id); found || err != nil {
		return run, err
	}
	return session.launchApp(ctx, target, profile, id)
}

// RetryAppLaunchOnCurrentGeneration lets an explicit retry use the current
// worker generation for the same machine and profile, without allocating a
// second run ID. The broker atomically binds that ID to whichever intent wins.
func (session *Session) RetryAppLaunchOnCurrentGeneration(ctx context.Context, original, current contract.FeatureTarget, profile, id string) (RunDetails, error) {
	if !secret(id) || !contract.ValidID(profile) || original.Validate() != nil || current.Validate() != nil ||
		original.Node != current.Node || original.Fingerprint != current.Fingerprint || original.Generation == current.Generation {
		return RunDetails{}, errors.New("retry requires the original run and profile on the current generation of the same machine")
	}

	if run, found, err := session.findReviewedProfileRun(ctx, original, profile, id, current); found || err != nil {
		return run, err
	}

	run, err := session.launchApp(ctx, current, profile, id)
	if err != nil && run.ID == id {
		// A conflict or lost acknowledgement can mean either submission won.
		// Read the same ID again without sending either intent a second time.
		if confirmed, found, _ := session.findReviewedProfileRun(ctx, original, profile, id, current); found {
			return confirmed, nil
		}
	}

	return run, err
}

// findReviewedProfileRun reconciles reviewed intents without requiring a worker
// generation to remain live. Access denied leaves room for a retry with the
// same ID, which is safe even if the broker already has a different binding.
func (session *Session) findReviewedProfileRun(ctx context.Context, target contract.FeatureTarget, profile, id string, alternate ...contract.FeatureTarget) (RunDetails, bool, error) {
	if session.expired() {
		return RunDetails{}, false, ErrSessionExpired
	}
	if target.Validate() != nil || !contract.ValidID(profile) {
		return RunDetails{}, false, errors.New("retry requires the original profile and machine")
	}

	var job contract.Job
	request := map[string]string{"id": id}
	if err := session.client.Call(ctx, "/v1/job", request, &job); err != nil {
		if remote.IsAccessDenied(err) {
			return RunDetails{}, false, nil
		}
		return RunDetails{ID: id, Machine: target.Node}, false, viewError(err)
	}
	expected := contract.Submission{ID: id, Node: target.Node, Profile: profile, Target: target}
	if job.Submission == expected {
		return runDetails(job), true, nil
	}
	for _, reviewed := range alternate {
		expected.Target = reviewed
		if job.Submission == expected {
			return runDetails(job), true, nil
		}
	}

	return RunDetails{ID: id, Machine: target.Node}, false, errors.New("the broker returned a different submission for this run")
}

func (session *Session) launchApp(ctx context.Context, target contract.FeatureTarget, profile, id string) (RunDetails, error) {
	if target.Validate() != nil || !contract.ValidID(profile) {
		return RunDetails{}, errors.New("choose an app and an available machine")
	}

	apps, err := session.Apps(ctx)
	if err != nil {
		return RunDetails{}, err
	}
	available := false
	for _, app := range apps {
		if app.Target == target && app.Profile == profile {
			available = true
			break
		}
	}
	if !available {
		return RunDetails{}, errors.New("this app or machine changed. Refresh Apps and try again")
	}

	if id != "" {
		return session.submitProfileWithID(ctx, target, profile, id)
	}
	return session.submitProfile(ctx, target, profile)
}

func (session *Session) submitProfile(ctx context.Context, target contract.FeatureTarget, profile string) (RunDetails, error) {
	id, err := remote.Secret()
	if err != nil {
		return RunDetails{}, err
	}
	return session.submitProfileWithID(ctx, target, profile, id)
}

func (session *Session) submitProfileWithID(ctx context.Context, target contract.FeatureTarget, profile, id string) (RunDetails, error) {
	request := contract.SubmitRequest{Submission: contract.Submission{
		ID: id, Node: target.Node, Profile: profile, Target: target,
	}}
	var job contract.Job
	if err := session.client.Call(ctx, "/v1/submit", request, &job); err != nil {
		var status *remote.HTTPError
		if remote.IsAccessDenied(err) ||
			(errors.As(err, &status) && (status.StatusCode == http.StatusForbidden || status.StatusCode == http.StatusUnauthorized)) {
			return RunDetails{}, viewError(err)
		}
		// Keep the submitted ID for status checks if the acknowledgement was lost.
		return RunDetails{ID: id, Machine: target.Node}, errors.New("could not confirm submission. Checking the original run")
	}
	if job.Submission != request.Submission {
		return RunDetails{ID: id, Machine: target.Node}, errors.New("the broker did not confirm the exact selected profile and machine")
	}

	return runDetails(job), nil
}

func (session *Session) RunStatus(ctx context.Context, id, machine string) (RunDetails, error) {
	job, err := session.lookupRun(ctx, id, machine)
	if err != nil {
		return RunDetails{}, err
	}

	view := runDetails(job)
	if job.Status == "running" {
		var log contract.LiveLogView
		request := map[string]string{"id": id}
		if err := session.client.Call(ctx, "/v1/job-log", request, &log); err == nil && log.ID == id && log.Status == "running" {
			view.Log, view.Truncated = boundedAppLog(string(log.Log.Data), log.Log.Truncated)
			view.LogObserved = true
		}
	}

	return view, nil
}

func (session *Session) lookupRun(ctx context.Context, id, machine string) (contract.Job, error) {
	if session.expired() {
		return contract.Job{}, ErrSessionExpired
	}
	if !contract.ValidID(id) || !contract.ValidID(machine) {
		return contract.Job{}, errors.New("invalid run identity")
	}

	var job contract.Job
	request := map[string]string{"id": id}
	if err := session.client.Call(ctx, "/v1/job", request, &job); err != nil {
		return contract.Job{}, viewError(err)
	}
	if job.ID != id || job.Node != machine {
		return contract.Job{}, errors.New("the broker returned a different run")
	}

	return job, nil
}

func runDetails(job contract.Job) RunDetails {
	run := RunDetails{
		ID: job.ID, Machine: job.Node, Target: job.Target, Profile: job.Profile,
		Status: job.Status, CancelRequested: job.CancelRequested,
	}
	if job.Result != nil {
		run.Log, run.Truncated = boundedAppLog(job.Result.Log, job.Result.LogTruncated)
		run.LogObserved = true
	}
	return run
}

func boundedAppLog(log string, truncated bool) (string, bool) {
	log = strings.ToValidUTF8(log, "�")
	if len(log) > contract.MaxLiveLog {
		start := len(log) - contract.MaxLiveLog
		for !utf8.RuneStart(log[start]) {
			start++
		}
		log = log[start:]
		truncated = true
	}
	return log, truncated
}
