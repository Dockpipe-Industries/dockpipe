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
	"dockpipe/src/lib/infrastructure/mcpregistry"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type workflowCapabilityConfig struct {
	Enable                  []string                     `json:"enable"`
	ScopedState             string                       `json:"scoped_remote_state,omitempty"`
	LocalTerminal           *remote.TerminalProfile      `json:"local_terminal,omitempty"`
	LocalRestrictedTerminal *restrictedTerminalConfig `json:"local_restricted_terminal,omitempty"`
	LocalTerminalState      string                       `json:"local_terminal_state,omitempty"`
	LocalContainerTerminals []string                     `json:"local_container_terminals,omitempty"`
	LocalBrowser            *localBrowserConfig       `json:"local_browser,omitempty"`
	PackageSources          map[string]string            `json:"package_sources,omitempty"`
	CommandProfiles         map[string]commandProfile `json:"command_profiles,omitempty"`
}

type restrictedTerminalConfig struct {
	RuntimeRoot string `json:"runtime_root"`
	Writable    bool   `json:"writable,omitempty"`
}

func (config workflowCapabilityConfig) hasLocalTerminalGrants() bool {
	return config.LocalTerminal != nil || config.LocalRestrictedTerminal != nil || len(config.LocalContainerTerminals) != 0
}

type noCapabilityArguments struct{}

func loadWorkflowCapabilities(workspace, path string) (workflowCapabilityConfig, error) {
	var config workflowCapabilityConfig
	if path == "" {
		return config, nil
	}
	if !filepath.IsAbs(path) {
		return config, errors.New("capability configuration path must be absolute")
	}

	source, err := readWorkflowServiceFile(path)
	if err != nil {
		return config, err
	}
	decoder := json.NewDecoder(strings.NewReader(source))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return config, errors.New("expected one JSON capability configuration")
	}

	if config.ScopedState != "" {
		state, err := resolveStateOutsideWorkspace(workspace, config.ScopedState)
		if err != nil {
			return config, fmt.Errorf("scoped remote state: %w", err)
		}
		config.ScopedState = state
	}
	if restricted := config.LocalRestrictedTerminal; restricted != nil {
		if config.LocalTerminal != nil {
			return config, errors.New("local_restricted_terminal and local_terminal cannot grant the same workspace")
		}
		if _, err := resolveStateOutsideWorkspace(workspace, path); err != nil {
			return config, errors.New("local_restricted_terminal requires a capability configuration outside the served workspace")
		}
		runtimeRoot, err := resolveStateOutsideWorkspace(workspace, restricted.RuntimeRoot)
		if err != nil {
			return config, fmt.Errorf("local restricted terminal runtime: %w", err)
		}
		if _, err := resolveStateOutsideWorkspace(runtimeRoot, path); err != nil {
			return config, errors.New("capability configuration must be outside the restricted terminal runtime")
		}
		if config.ScopedState != "" && pathContains(runtimeRoot, config.ScopedState) {
			return config, errors.New("scoped remote state must be outside the restricted terminal runtime")
		}
		restricted.RuntimeRoot = runtimeRoot
	}
	if len(config.LocalContainerTerminals) != 0 {
		if config.LocalTerminalState == "" {
			return config, errors.New("local_container_terminals requires local_terminal_state")
		}
		if _, err := resolveStateOutsideWorkspace(workspace, path); err != nil {
			return config, errors.New("local_container_terminals requires a capability configuration outside the served workspace")
		}
	}
	if config.LocalTerminalState != "" {
		if !config.hasLocalTerminalGrants() {
			return config, errors.New("local_terminal_state requires local terminal grants")
		}
		state, err := resolveStateOutsideWorkspace(workspace, config.LocalTerminalState)
		if err != nil {
			return config, fmt.Errorf("local terminal state: %w", err)
		}
		if pathContains(state, workspace) {
			return config, errors.New("local terminal state must not contain the served workspace")
		}
		if restricted := config.LocalRestrictedTerminal; restricted != nil &&
			(pathContains(restricted.RuntimeRoot, state) || pathContains(state, restricted.RuntimeRoot)) {
			return config, errors.New("local terminal state and restricted terminal runtime must be disjoint")
		}
		config.LocalTerminalState = state
	}
	return config, nil
}

func configureWorkflowCapabilities(ctx context.Context, workspace string, config workflowCapabilityConfig) (workflowapi.Capabilities, error) {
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
		err := registerWorkflowCapability(ctx, registry, workspace, name, config)
		if err != nil {
			return nil, fmt.Errorf("configure capability %q: %w", name, err)
		}
	}
	return registry, nil
}

func pathContains(parent, target string) bool {
	relative, err := filepath.Rel(parent, target)
	return err == nil && filepath.IsLocal(relative)
}

func resolveStateOutsideWorkspace(workspace, path string) (string, error) {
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

func registerWorkflowCapability(ctx context.Context, registry workflowapi.Capabilities, workspace, name string, config workflowCapabilityConfig) error {
	switch name {
	case "mcp.admin.read":
		return registerMCPAdministration(registry, workspace, mcpregistry.NewClient())
	case "files.read", "files.write":
		return registerFiles(registry, workspace, name)
	case "git.read", "git.write", "git.publish":
		return registerGit(registry, workspace, name)
	case "packages.catalog", "packages.install", "packages.remove", "packages.clone":
		return nil // The workflow service registers the approval-backed operation.
	case "packages.read":
		return registerPackageInventory(registry, workspace)
	case "dependencies.review":
		return registerDependencyReview(registry, workspace)
	case "workflows.run":
		return nil // Listener composition supplies the approval-backed executor.
	case "workflows.read":
		if err := registerWorkspaceWorkflowValidation(registry, workspace); err != nil {
			return err
		}
		return registerWorkspaceWorkflowTests(registry, workspace)
	case "activity.read":
		return registerActivity(registry, workspace)
	case "sessions.read":
		return registerSessions(registry, workspace)
	case "scope.read":
		return registerScope(registry, workspace)
	case "workspaces.read":
		return registerWorkspaces(registry, workspace, config.ScopedState)
	case "catalog":
		return workflowapi.Register(registry, "dockpipe.catalog.list", "List workflows and runtime profiles in the configured workspace.",
			func(_ context.Context, _ noCapabilityArguments) (catalogListOutput, error) {
				project, err := domain.FindProjectRootWithDockpipeConfig(workspace)
				if err != nil {
					return catalogListOutput{}, err
				}
				return buildCatalogListOutput(project, workspace)
			})
	case "environments":
		return registerEnvironmentReads(registry, workspace)
	case "environments.access.preview":
		return registerEnvironmentAccessMatrix(registry, workspace)
	case "environments.write":
		return workflowapi.Register(registry, "dockpipe.environment.save", "Create or save a validated environment definition with revision checks.", environmentStore{workspace}.save)
	case "environments.apply":
		return nil // The workflow service registers the approval-backed operation.
	case "system", "containers.read", "containers.control":
		return registerObservability(registry, workspace, name)
	case "browser", "terminal":
		return nil // Listener composition supplies local and paired targets.
	case "remote", "desktop":
		return registerRemote(ctx, registry, name, config.ScopedState)
	default:
		return errors.New("unknown capability")
	}
}

func capabilityDenied() error {
	return &api.APIError{Status: http.StatusForbidden, Message: "action not granted by this capability"}
}
