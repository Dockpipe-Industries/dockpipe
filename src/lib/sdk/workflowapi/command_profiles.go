package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type CommandProfileRequest struct {
	Profile string `json:"profile"`
}

type StartCommandProfileRequest struct {
	Profile        string `json:"profile"`
	IdempotencyKey string `json:"idempotency_key"`
}

type CommandProfileResult struct {
	RunID     string `json:"run_id,omitempty"`
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func (client *Client) CommandProfiles(ctx context.Context) ([]string, error) {
	var profiles []string
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.cli.list", struct{}{}, &profiles)
	return profiles, err
}

func (client *Client) StartCommandProfile(ctx context.Context, input StartCommandProfileRequest) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.cli.profile.start", input, &job)
	return job, err
}

func (client *Client) InvokeCommandProfile(ctx context.Context, input CommandProfileRequest) (CommandProfileResult, error) {
	var result CommandProfileResult
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.cli.invoke", input, &result)
	return result, err
}
