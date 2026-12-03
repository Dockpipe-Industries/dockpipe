package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/remote"
)

type PackageWorkflowRunRequest struct {
	Archive       string                           `json:"archive" jsonschema:"Absolute installed workflow archive path from the user package inventory"`
	Entry         string                           `json:"entry" jsonschema:"Workflow config.yml member inside the installed archive"`
	ArchiveSHA256 string                           `json:"archive_sha256,omitempty" jsonschema:"Optional exact digest of the selected archive"`
	Target        string                           `json:"target,omitempty" jsonschema:"host or paired; defaults to host"`
	Artifacts     []string                         `json:"artifacts,omitempty" jsonschema:"Output paths to retain for a paired workflow"`
	Dependencies  []remote.PackageArchiveSelection `json:"dependencies,omitempty" jsonschema:"Exact user-store archives for the transitive declared dependencies of a paired workflow"`
}

func (client *Client) PreparePackageWorkflow(ctx context.Context, request PackageWorkflowRunRequest) (Validation, error) {
	var review Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.package.prepare_run", request, &review)
	return review, err
}
