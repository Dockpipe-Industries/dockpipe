package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/nativeinvocation"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpCapabilityConfig struct {
	Enable          []string                     `json:"enable"`
	ScopedState     string                       `json:"scoped_remote_state,omitempty"`
	CommandProfiles map[string]mcpCommandProfile `json:"command_profiles,omitempty"`
}

type mcpNoArguments struct{}

func configureMCPCapabilities(ctx context.Context, workspace, path string) (workflowapi.Capabilities, error) {
	registry := make(workflowapi.Capabilities)
	if path == "" {
		return registry, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("capability configuration path must be absolute")
	}

	source, err := readMCPWorkflowFile(path)
	if err != nil {
		return nil, err
	}
	var config mcpCapabilityConfig
	decoder := json.NewDecoder(strings.NewReader(source))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("expected one JSON capability configuration")
	}

	if config.ScopedState != "" {
		if !filepath.IsAbs(config.ScopedState) {
			return nil, errors.New("scoped remote state path must be absolute")
		}
		state, err := filepath.EvalSymlinks(config.ScopedState)
		if err != nil {
			return nil, err
		}
		relative, err := filepath.Rel(workspace, state)
		if err != nil {
			return nil, err
		}
		if relative != ".." && !strings.HasPrefix(relative, "../") {
			return nil, errors.New("scoped remote state must be outside the served workspace")
		}
		config.ScopedState = state
	}

	selected := make(map[string]bool)
	for _, name := range config.Enable {
		if selected[name] {
			return nil, fmt.Errorf("duplicate capability %q", name)
		}
		selected[name] = true
		err := registerMCPCapability(ctx, registry, workspace, name, config)
		if err != nil {
			return nil, fmt.Errorf("configure capability %q: %w", name, err)
		}
	}
	return registry, nil
}

func registerMCPCapability(ctx context.Context, registry workflowapi.Capabilities, workspace, name string, config mcpCapabilityConfig) error {
	switch name {
	case "files.read", "files.write":
		return registerMCPFiles(registry, workspace, name)
	case "git.read":
		return registerMCPGit(registry, workspace)
	case "catalog":
		return workflowapi.Register(registry, "dockpipe.catalog.list", "List workflows and runtime profiles in the configured workspace.",
			func(_ context.Context, _ mcpNoArguments) (catalogListOutput, error) {
				project, err := domain.FindProjectRootWithDockpipeConfig(workspace)
				if err != nil {
					return catalogListOutput{}, err
				}
				return buildCatalogListOutput(project, workspace)
			})
	case "environments":
		return workflowapi.Register(registry, "dockpipe.environment.list", "List saved environment definitions for the service account.",
			func(_ context.Context, _ mcpNoArguments) ([]environmentDefinitionEntry, error) {
				return collectEnvironmentDefinitions(nil)
			})
	case "system", "containers.read", "containers.control":
		return registerMCPObservability(registry, workspace, name)
	case "remote", "desktop", "terminal", "browser":
		return registerMCPRemote(ctx, registry, name, config.ScopedState)
	case "commands":
		return registerMCPCommandProfiles(registry, workspace, config.CommandProfiles)
	default:
		return errors.New("unknown capability")
	}
}

func deniedMCPAction() error {
	return &api.APIError{Status: http.StatusForbidden, Message: "action not granted by this capability"}
}

func registerMCPFiles(registry workflowapi.Capabilities, root, grant string) error {
	return workflowapi.Register(registry, "dockpipe."+grant, "Operate on revision-bound files under the configured workspace.",
		func(ctx context.Context, request workspacefiles.Request) (workspacefiles.Result, error) {
			read := request.Action == "read" || request.Action == "list"
			if read != (grant == "files.read") {
				return workspacefiles.Result{}, deniedMCPAction()
			}
			target, identity := nativeinvocation.Local()
			service, err := workspacefiles.New(root, target, identity, nil)
			if err != nil {
				return workspacefiles.Result{}, err
			}
			defer service.Close()

			request.Schema = workspacefiles.Schema
			return service.Run(ctx, request)
		})
}

func registerMCPGit(registry workflowapi.Capabilities, workspace string) error {
	return workflowapi.Register(registry, "dockpipe.git.read", "Read Git status, diffs, history or reviewed state in the configured repository.",
		func(ctx context.Context, request infrastructure.WorkspaceGitRequest) (*infrastructure.WorkspaceGitSnapshot, error) {
			switch request.Action {
			case "status", "review-status", "catalog", "history", "commit-review", "stash-list", "compare", "diff":
			default:
				return nil, deniedMCPAction()
			}

			root, err := infrastructure.GitTopLevel(workspace)
			if err != nil || root != workspace {
				return nil, &api.APIError{Status: http.StatusBadRequest, Message: "Git capability requires the configured workspace to be the repository root"}
			}
			request.Workdir = root
			return infrastructure.RunWorkspaceGit(ctx, request)
		})
}
