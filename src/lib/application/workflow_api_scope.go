package application

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerScope(registry workflowapi.Capabilities, workspace string) error {
	err := workflowapi.Register(registry, "dockpipe.scope.current", "Read the current workflow scope and paths for the serving workspace.",
		func(_ context.Context, _ noCapabilityArguments) (api.Scope, error) {
			return workflowScopeObject(workspace)
		})
	if err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.scope.path", "Resolve a relative path inside a workflow scope without creating it.",
		func(_ context.Context, request api.ScopePathRequest) (api.ScopePath, error) {
			return resolveScopePath(workspace, request)
		})
}

func resolveScopePath(workspace string, request api.ScopePathRequest) (api.ScopePath, error) {
	scope, workflow := strings.TrimSpace(request.Scope), strings.TrimSpace(request.Workflow)
	if (scope == "") == (workflow == "") {
		return api.ScopePath{}, &api.APIError{Status: http.StatusBadRequest, Message: "select exactly one scope or workflow"}
	}

	var root string
	var err error
	if workflow != "" {
		if !validScopeComponent(sanitizeWorkflowStateScope(workflow)) {
			return api.ScopePath{}, invalidScopePath()
		}
		root, err = workflowArtifactRoot(workspace, workflow)
	} else {
		kind := normalizeGetField(scope)
		if !validScopeComponent(sanitizeNamedScope(scope)) || kind == "resolver" || kind == "workflow" {
			return api.ScopePath{}, invalidScopePath()
		}
		root, err = resolveScopeRoot(scope, workspace)
	}
	if err != nil {
		return api.ScopePath{}, err
	}
	if request.Path == "" {
		return api.ScopePath{Path: root}, nil
	}
	path, err := infrastructure.JoinStatePath(root, request.Path)
	if err != nil {
		return api.ScopePath{}, invalidScopePath()
	}
	return api.ScopePath{Path: path}, nil
}

func validScopeComponent(name string) bool {
	return filepath.IsLocal(name) && !strings.HasSuffix(name, ".")
}

func invalidScopePath() error {
	return &api.APIError{Status: http.StatusBadRequest, Message: "path must stay within a supported workflow scope"}
}
