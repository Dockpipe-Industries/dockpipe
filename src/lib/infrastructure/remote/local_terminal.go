package remote

import (
	"context"
	"errors"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/terminalsession"
)

const localTerminalRootID = "workspace"

type LocalTerminal struct {
	Workspace         string
	RestrictedRuntime string
	RestrictedWrite   bool
	StateRoot         string
	Profile           *TerminalProfile
	Environment       []string
	Containers        []string
}

func (terminal LocalTerminal) validate(ctx context.Context) error {
	if terminal.Environment == nil {
		return errors.New("embedded terminal requires an explicit shell environment")
	}
	if terminal.RestrictedRuntime != "" {
		if terminal.Profile != nil {
			return errors.New("embedded workspace cannot grant both host and restricted terminals")
		}
		profile := terminalsession.RestrictedProfile{
			RuntimeRoot: terminal.RestrictedRuntime,
			Workspace:   terminal.Workspace,
			Writable:    terminal.RestrictedWrite,
		}
		if _, err := terminalsession.RestrictedProvider(ctx, profile); err != nil {
			return err
		}
	} else if terminal.RestrictedWrite {
		return errors.New("embedded restricted terminal write requires a runtime")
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
		Schema:                    contract.FeatureVersion,
		DockerRead:                len(terminal.Containers) != 0,
		DockerExec:                len(terminal.Containers) != 0,
		TerminalProfile:           terminal.Profile,
		RestrictedTerminalRuntime: terminal.RestrictedRuntime,
	}
	if terminal.Profile != nil || terminal.RestrictedRuntime != "" {
		permissions.Roots = []FeatureRootPermission{{
			FeatureRoot: contract.FeatureRoot{
				ID: localTerminalRootID, Name: "Serving workspace", Terminal: terminal.Profile != nil,
				RestrictedTerminal: terminal.RestrictedRuntime != "", RestrictedTerminalWrite: terminal.RestrictedWrite,
			},
			Path: terminal.Workspace,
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
		restrictedReady := terminal.RestrictedRuntime == "" || slices.ContainsFunc(catalog.Roots, func(root contract.FeatureRoot) bool {
			return root.ID == localTerminalRootID && root.RestrictedTerminal && root.RestrictedTerminalWrite == terminal.RestrictedWrite
		})
		containersReady := len(terminal.Containers) == 0 ||
			(catalog.DockerExec && slices.Equal(catalog.ScopedTerminalContainers, terminal.Containers))
		if catalog.TerminalEpoch != "" && hostReady && restrictedReady && containersReady {
			return true
		}
	}
	return false
}
