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

type mcpCapabilityConfig struct {
	Enable                  []string                     `json:"enable"`
	ScopedState             string                       `json:"scoped_remote_state,omitempty"`
	LocalTerminal           *remote.TerminalProfile      `json:"local_terminal,omitempty"`
	LocalRestrictedTerminal *mcpRestrictedTerminalConfig `json:"local_restricted_terminal,omitempty"`
	LocalTerminalState      string                       `json:"local_terminal_state,omitempty"`
	LocalContainerTerminals []string                     `json:"local_container_terminals,omitempty"`
	LocalBrowser            *mcpLocalBrowserConfig       `json:"local_browser,omitempty"`
	PackageSources          map[string]string            `json:"package_sources,omitempty"`
	CommandProfiles         map[string]mcpCommandProfile `json:"command_profiles,omitempty"`
}

type mcpRestrictedTerminalConfig struct {
	RuntimeRoot string `json:"runtime_root"`
	Writable    bool   `json:"writable,omitempty"`
}

func (config mcpCapabilityConfig) hasLocalTerminalGrants() bool {
	return config.LocalTerminal != nil || config.LocalRestrictedTerminal != nil || len(config.LocalContainerTerminals) != 0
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
	if restricted := config.LocalRestrictedTerminal; restricted != nil {
		if config.LocalTerminal != nil {
			return config, errors.New("local_restricted_terminal and local_terminal cannot grant the same workspace")
		}
		if _, err := mcpPathOutsideWorkspace(workspace, path); err != nil {
			return config, errors.New("local_restricted_terminal requires a capability configuration outside the served workspace")
		}
		runtimeRoot, err := mcpPathOutsideWorkspace(workspace, restricted.RuntimeRoot)
		if err != nil {
			return config, fmt.Errorf("local restricted terminal runtime: %w", err)
		}
		if _, err := mcpPathOutsideWorkspace(runtimeRoot, path); err != nil {
			return config, errors.New("capability configuration must be outside the restricted terminal runtime")
		}
		if config.ScopedState != "" && mcpPathContains(runtimeRoot, config.ScopedState) {
			return config, errors.New("scoped remote state must be outside the restricted terminal runtime")
		}
		restricted.RuntimeRoot = runtimeRoot
	}
	if len(config.LocalContainerTerminals) != 0 {
		if config.LocalTerminalState == "" {
			return config, errors.New("local_container_terminals requires local_terminal_state")
		}
		if _, err := mcpPathOutsideWorkspace(workspace, path); err != nil {
			return config, errors.New("local_container_terminals requires a capability configuration outside the served workspace")
		}
	}
	if config.LocalTerminalState != "" {
		if !config.hasLocalTerminalGrants() {
			return config, errors.New("local_terminal_state requires local terminal grants")
		}
		state, err := mcpPathOutsideWorkspace(workspace, config.LocalTerminalState)
		if err != nil {
			return config, fmt.Errorf("local terminal state: %w", err)
		}
		if mcpPathContains(state, workspace) {
			return config, errors.New("local terminal state must not contain the served workspace")
		}
		if restricted := config.LocalRestrictedTerminal; restricted != nil &&
			(mcpPathContains(restricted.RuntimeRoot, state) || mcpPathContains(state, restricted.RuntimeRoot)) {
			return config, errors.New("local terminal state and restricted terminal runtime must be disjoint")
		}
		config.LocalTerminalState = state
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

func mcpPathContains(parent, target string) bool {
	relative, err := filepath.Rel(parent, target)
	return err == nil && filepath.IsLocal(relative)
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
	case "mcp.admin.read":
		return registerMCPAdministration(registry, workspace, mcpregistry.NewClient())
	case "files.read", "files.write":
		return registerMCPFiles(registry, workspace, name)
	case "git.read", "git.write", "git.publish":
		return registerMCPGit(registry, workspace, name)
	case "packages.catalog", "packages.install", "packages.remove", "packages.clone":
		return nil // The workflow service registers the approval-backed operation.
	case "packages.read":
		return registerMCPPackageInventory(registry, workspace)
	case "dependencies.review":
		return registerMCPDependencyReview(registry, workspace)
	case "workflows.run":
		return nil // Listener composition supplies the approval-backed executor.
	case "workflows.read":
		if err := registerMCPWorkspaceWorkflowValidation(registry, workspace); err != nil {
			return err
		}
		return registerMCPWorkspaceWorkflowTests(registry, workspace)
	case "activity.read":
		return registerMCPActivity(registry, workspace)
	case "sessions.read":
		return registerMCPSessions(registry, workspace)
	case "scope.read":
		return registerMCPScope(registry, workspace)
	case "workspaces.read":
		return registerMCPWorkspaces(registry, workspace, config.ScopedState)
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
		return registerMCPEnvironmentReads(registry, workspace)
	case "environments.access.preview":
		return registerMCPEnvironmentAccessMatrix(registry, workspace)
	case "environments.write":
		return workflowapi.Register(registry, "dockpipe.environment.save", "Create or save a validated environment definition with revision checks.", mcpEnvironmentStore{workspace}.save)
	case "environments.apply":
		return nil // The workflow service registers the approval-backed operation.
	case "system", "containers.read", "containers.control":
		return registerMCPObservability(registry, workspace, name)
	case "browser", "terminal":
		return nil // Listener composition supplies local and paired targets.
	case "remote", "desktop":
		return registerMCPRemote(ctx, registry, name, config.ScopedState)
	default:
		return errors.New("unknown capability")
	}
}

func deniedMCPAction() error {
	return &api.APIError{Status: http.StatusForbidden, Message: "action not granted by this capability"}
}
