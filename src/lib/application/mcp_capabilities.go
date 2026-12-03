package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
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

func loadMCPCapabilities(workspace, path string) (mcpCapabilityConfig, error) {
	var config mcpCapabilityConfig
	if path == "" {
		return config, nil
	}
	if !filepath.IsAbs(path) {
		return config, errors.New("capability configuration path must be absolute")
	}

	source, err := readMCPWorkflowFile(path)
	if err != nil {
		return config, err
	}
	decoder := json.NewDecoder(strings.NewReader(source))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return config, errors.New("expected one JSON capability configuration")
	}

	if config.ScopedState != "" {
		state, err := mcpPathOutsideWorkspace(workspace, config.ScopedState)
		if err != nil {
			return config, fmt.Errorf("scoped remote state: %w", err)
		}
		config.ScopedState = state
	}
	return config, nil
}

func configureMCPCapabilities(ctx context.Context, workspace string, config mcpCapabilityConfig) (workflowapi.Capabilities, error) {
	registry := make(workflowapi.Capabilities)
	selected := make(map[string]bool)
	for _, name := range config.Enable {
		if selected[name] {
			return nil, fmt.Errorf("duplicate capability %q", name)
		}
		selected[name] = true
		if name == "commands" {
			continue
		}
		err := registerMCPCapability(ctx, registry, workspace, name, config)
		if err != nil {
			return nil, fmt.Errorf("configure capability %q: %w", name, err)
		}
	}
	return registry, nil
}

func mcpPathOutsideWorkspace(workspace, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("state path must be absolute")
	}
	// Walk to an existing ancestor so new private directories can be
	// created without following a symlink into the served workspace.
	parent := filepath.Clean(path)
	for {
		real, err := filepath.EvalSymlinks(parent)
		if err == nil {
			suffix, err := filepath.Rel(parent, path)
			if err != nil {
				return "", err
			}
			candidate := filepath.Join(real, suffix)
			relative, err := filepath.Rel(workspace, candidate)
			if err != nil {
				return "", err
			}
			if relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return "", errors.New("state must be outside the served workspace")
			}
			return candidate, nil
		}
		if !os.IsNotExist(err) || parent == filepath.Dir(parent) {
			return "", err
		}
		parent = filepath.Dir(parent)
	}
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
