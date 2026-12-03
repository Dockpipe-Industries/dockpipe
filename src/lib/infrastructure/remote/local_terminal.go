package remote

import (
	"context"
	"errors"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

const localTerminalRootID = "workspace"

type LocalTerminal struct {
	Workspace   string
	StateRoot   string
	Profile     *TerminalProfile
	Environment []string
	Containers  []string
}

func (terminal LocalTerminal) validate() error {
	if terminal.Environment == nil {
		return errors.New("embedded terminal requires an explicit shell environment")
	}
	if len(terminal.Containers) == 0 {
		return nil
	}
	if !containerTerminalSupported() || terminal.StateRoot == "" || len(terminal.Containers) > 32 {
		return errors.New("embedded container terminals require a supported host, durable state, and at most 32 exact container grants")
	}
	seen := make(map[string]bool, len(terminal.Containers))
	for _, id := range terminal.Containers {
		if seen[id] || infrastructure.ValidateContainerExecRequest(infrastructure.ContainerExecRequest{Container: id, Shell: "/bin/sh"}) != nil {
			return errors.New("embedded container terminals require distinct full Docker container IDs")
		}
		seen[id] = true
	}
	return nil
}

func writeLocalTerminal(root string, terminal LocalTerminal) error {
	permissions := FeaturePermissions{
		Schema:          contract.FeatureVersion,
		DockerRead:      len(terminal.Containers) != 0,
		DockerExec:      len(terminal.Containers) != 0,
		TerminalProfile: terminal.Profile,
	}
	if terminal.Profile != nil {
		permissions.Roots = []FeatureRootPermission{{
			FeatureRoot: contract.FeatureRoot{ID: localTerminalRootID, Name: "Serving workspace", Terminal: true},
			Path:        terminal.Workspace,
		}}
	}
	return SaveFeaturePermissions(root, permissions)
}

func localTerminalDockerEnvironment() []string {
	return []string{"PATH=/usr/local/bin:/usr/bin:/bin", "DOCKER_HOST=unix:///var/run/docker.sock"}
}

func localTerminalReady(ctx context.Context, client *Client, terminal *LocalTerminal) bool {
	if terminal == nil {
		return true
	}
	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return false
	}
	for _, catalog := range catalogs {
		hostReady := terminal.Profile == nil || terminalRoot(catalog, localTerminalRootID)
		containersReady := len(terminal.Containers) == 0 ||
			(catalog.DockerExec && slices.Equal(catalog.ScopedTerminalContainers, terminal.Containers))
		if catalog.TerminalEpoch != "" && hostReady && containersReady {
			return true
		}
	}
	return false
}
