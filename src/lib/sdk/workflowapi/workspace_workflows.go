package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type WorkspaceWorkflowRequest struct {
	Path string `json:"path" jsonschema:"Workflow YAML path relative to the configured workspace"`
}

type WorkspaceWorkflowValidation struct {
	Path        string             `json:"path"`
	Digest      string             `json:"digest,omitempty"`
	Name        string             `json:"name,omitempty"`
	Steps       []WorkflowPlanStep `json:"steps,omitempty"`
	Diagnostics []string           `json:"diagnostics"`
}

// ValidateWorkspaceWorkflow reads the saved source and its scoped imports
// without issuing an approval or creating a runnable revision.
func (client *Client) ValidateWorkspaceWorkflow(ctx context.Context, request WorkspaceWorkflowRequest) (WorkspaceWorkflowValidation, error) {
	var result WorkspaceWorkflowValidation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.workspace.validate", request, &result)
	return result, err
}

type WorkspaceWorkflowRunRequest struct {
	Path      string                         `json:"path" jsonschema:"Workflow YAML path relative to the serving workspace"`
	Digest    string                         `json:"digest" jsonschema:"Source digest returned by workspace workflow validation"`
	Target    string                         `json:"target,omitempty" jsonschema:"host or paired; defaults to host"`
	Files     []contract.BundleFileSelection `json:"files,omitempty" jsonschema:"Additional reviewed files to stage with a paired workflow"`
	Artifacts []string                       `json:"artifacts,omitempty" jsonschema:"Output paths to retain for a paired workflow"`
}

type WorkspaceWorkflowDelivery struct {
	SourceDigest string          `json:"source_digest"`
	BundleDigest string          `json:"bundle_digest"`
	Bundle       contract.Bundle `json:"bundle"`
}

// PrepareWorkspaceWorkflow binds saved source and its imports to a revision.
// The operator must approve that revision before Start can admit it.
func (client *Client) PrepareWorkspaceWorkflow(ctx context.Context, request WorkspaceWorkflowRunRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.workspace.prepare_run", request, &result)
	return result, err
}

type WorkspaceWorkflowTestsRequest struct {
	Only  string `json:"only,omitempty" jsonschema:"Filter by exact workflow directory name"`
	After string `json:"after,omitempty" jsonschema:"Continue after a returned name cursor"`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum tests in a page, up to 32"`
}

type WorkspaceWorkflowTest struct {
	Name     string `json:"name"`
	Workflow string `json:"workflow"`
	Script   string `json:"script"`
}

type WorkspaceWorkflowTests struct {
	Tests []WorkspaceWorkflowTest `json:"tests"`
	After string                  `json:"after,omitempty"`
}

func (client *Client) ListWorkspaceWorkflowTests(ctx context.Context, request WorkspaceWorkflowTestsRequest) (WorkspaceWorkflowTests, error) {
	var result WorkspaceWorkflowTests
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.workspace.tests", request, &result)
	return result, err
}

type WorkspaceWorkflowTestRunRequest struct {
	Target    string                         `json:"target,omitempty" jsonschema:"Use local or paired. Defaults to the configured worker route"`
	Name      string                         `json:"name" jsonschema:"Exact workflow name returned by test discovery"`
	Digest    string                         `json:"digest" jsonschema:"Current source digest returned by workspace workflow validation"`
	Files     []contract.BundleFileSelection `json:"files,omitempty" jsonschema:"Additional reviewed files to stage with the test"`
	Artifacts []string                       `json:"artifacts,omitempty" jsonschema:"Output paths to retain from the test"`
}

func (client *Client) PrepareWorkspaceWorkflowTest(ctx context.Context, request WorkspaceWorkflowTestRunRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.workspace.prepare_test", request, &result)
	return result, err
}
