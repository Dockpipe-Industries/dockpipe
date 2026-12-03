package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type PairedProfileRequest struct {
	Target    contract.FeatureTarget `json:"target"`
	Profile   string                 `json:"profile"`
	Arguments []string               `json:"arguments,omitempty" jsonschema:"Optional exact installed DockPipe argv to require from the paired worker"`
}

type PairedCLIRequest struct {
	Target    contract.FeatureTarget `json:"target"`
	Arguments []string               `json:"arguments"`
}

type PairedProfileReview struct {
	PairedProfileRequest
	BrokerFingerprint string `json:"broker_fingerprint"`
	ProfileArgvSHA256 string `json:"profile_argv_sha256,omitempty"`
	BundleDigest      string `json:"bundle_digest,omitempty"`
}

func (client *Client) PreparePairedProfile(ctx context.Context, input PairedProfileRequest) (Validation, error) {
	var validation Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.prepare", input, &validation)
	return validation, err
}

func (client *Client) PreparePairedCLI(ctx context.Context, input PairedCLIRequest) (Validation, error) {
	var validation Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.cli.prepare", input, &validation)
	return validation, err
}

type RemoteJobReference struct {
	ID string `json:"id"`
}

func (client *Client) RemoteTargetCatalog(ctx context.Context) ([]contract.FeatureCatalog, error) {
	var catalogs []contract.FeatureCatalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.catalog", struct{}{}, &catalogs)
	return catalogs, err
}

func (client *Client) RemoteWorkflowCatalog(ctx context.Context) ([]contract.FeatureCatalog, error) {
	var catalogs []contract.FeatureCatalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.catalog", struct{}{}, &catalogs)
	return catalogs, err
}

func (client *Client) RemoteWorkflowJobs(ctx context.Context) ([]contract.Job, error) {
	var jobs []contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.jobs", struct{}{}, &jobs)
	return jobs, err
}

func (client *Client) StartRemoteWorkflow(ctx context.Context, input contract.Submission) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.start", input, &job)
	return job, err
}

func (client *Client) RemoteWorkflowStatus(ctx context.Context, input RemoteJobReference) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.status", input, &job)
	return job, err
}

func (client *Client) RemoteWorkflowLog(ctx context.Context, input RemoteJobReference) (contract.LiveLogView, error) {
	var view contract.LiveLogView
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.log", input, &view)
	return view, err
}

func (client *Client) CancelRemoteWorkflow(ctx context.Context, input RemoteJobReference) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.cancel", input, &job)
	return job, err
}
