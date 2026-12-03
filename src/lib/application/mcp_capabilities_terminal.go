package application

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPTerminals(registry workflowapi.Capabilities, state string, local *remote.LocalWorkflowMonitor) error {
	targets := mcpTerminalTargets{state: state, local: local}
	if err := workflowapi.Register(registry, "dockpipe.terminal.catalog", "List granted host, restricted, and container terminal targets.", targets.catalog); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.prepare", "Prepare a bounded open intent for a captured terminal target and epoch.", func(input api.TerminalOpenInput) contract.FeatureTarget { return input.Target }, prepareMCPTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.open", "Open a terminal through an explicit worker grant.", func(input contract.TerminalOpen) contract.FeatureTarget { return input.Target }, (*remote.Client).OpenTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.read", "Read bounded terminal output from a cursor without renewing the lease.",
		func(input contract.TerminalRead) contract.FeatureTarget { return input.Reference.Target },
		func(client *remote.Client, ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
			return client.ReadTerminal(ctx, input.Reference, input.Cursor)
		}); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.poll", "Renew a terminal lease and read output from a cursor.",
		func(input contract.TerminalRead) contract.FeatureTarget { return input.Reference.Target },
		func(client *remote.Client, ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
			return client.PollTerminal(ctx, input.Reference, input.Cursor)
		}); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.input", "Send sequence-numbered input bytes to an admitted terminal.", func(input contract.TerminalInput) contract.FeatureTarget { return input.Reference.Target }, (*remote.Client).InputTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.resize", "Resize the admitted terminal to the requested columns and rows.", func(input contract.TerminalResize) contract.FeatureTarget { return input.Reference.Target }, (*remote.Client).ResizeTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.pulse", "Renew an admitted terminal lease.", func(input contract.TerminalReference) contract.FeatureTarget { return input.Target }, (*remote.Client).PulseTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.close", "Close an admitted terminal.", func(input contract.TerminalReference) contract.FeatureTarget { return input.Target }, (*remote.Client).CloseTerminal); err != nil {
		return err
	}
	if err := registerMCPTerminalCall(registry, targets, "dockpipe.terminal.release", "Release the broker reservation for a closed terminal.", func(input contract.TerminalReference) contract.FeatureTarget { return input.Target }, (*remote.Client).ReleaseTerminal); err != nil {
		return err
	}
	return registerMCPTerminalCall(registry, targets, "dockpipe.terminal.release_unconfirmed", "Reconcile release after an ambiguous open using the original intent.", func(input contract.TerminalOpen) contract.FeatureTarget { return input.Target }, (*remote.Client).ReleaseUnconfirmedTerminal)
}

type mcpTerminalTargets struct {
	state string
	local *remote.LocalWorkflowMonitor
}

func (targets mcpTerminalTargets) catalog(ctx context.Context, _ mcpNoArguments) ([]api.TerminalTarget, error) {
	catalog := make([]api.TerminalTarget, 0)
	if targets.local != nil {
		local, err := mcpTerminalCatalog(targets.local.Client, ctx)
		if err != nil {
			return nil, err
		}
		catalog = append(catalog, local...)
	}
	if targets.state != "" {
		client, err := remotecmd.OpenScopedClient(targets.state)
		if err != nil {
			return nil, err
		}
		defer client.HTTP.CloseIdleConnections()
		paired, err := mcpTerminalCatalog(client, ctx)
		if err != nil {
			return nil, err
		}
		catalog = append(catalog, paired...)
	}
	return catalog, nil
}

func registerMCPTerminalCall[Input, Output any](registry workflowapi.Capabilities, targets mcpTerminalTargets, name, description string,
	targetOf func(Input) contract.FeatureTarget, call func(*remote.Client, context.Context, Input) (Output, error)) error {
	return workflowapi.Register(registry, name, description, func(ctx context.Context, input Input) (Output, error) {
		target := targetOf(input)
		if targets.local != nil && targets.local.Target.Node == target.Node && targets.local.Target.Fingerprint == target.Fingerprint {
			return call(targets.local.Client, ctx, input)
		}
		var empty Output
		if targets.state == "" {
			return empty, deniedMCPAction()
		}
		client, err := remotecmd.OpenScopedClient(targets.state)
		if err != nil {
			return empty, err
		}
		defer client.HTTP.CloseIdleConnections()
		return call(client, ctx, input)
	})
}

func mcpLocalTerminal(workspace string, config mcpCapabilityConfig) (*remote.LocalTerminal, error) {
	profile := config.LocalTerminal
	if profile != nil {
		if err := profile.Validate(); err != nil {
			return nil, err
		}
		file, err := os.Stat(profile.Executable)
		if err != nil || !file.Mode().IsRegular() || (runtime.GOOS != "windows" && file.Mode().Perm()&0o111 == 0) {
			return nil, errors.New("local_terminal.executable is not an executable file")
		}
	}

	environment := []string{"TERM=xterm-256color"}
	keys := []string{"HOME", "LANG"}
	if runtime.GOOS == "windows" {
		keys = append(keys, "PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "USERPROFILE")
	} else {
		environment = append(environment, "PATH=/usr/local/bin:/usr/bin:/bin")
	}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok && !strings.ContainsRune(value, '\x00') {
			environment = append(environment, key+"="+value)
		}
	}
	terminal := &remote.LocalTerminal{
		Workspace: workspace, StateRoot: config.LocalTerminalState,
		Profile: profile, Environment: environment, Containers: config.LocalContainerTerminals,
	}
	if restricted := config.LocalRestrictedTerminal; restricted != nil {
		terminal.RestrictedRuntime = restricted.RuntimeRoot
		terminal.RestrictedWrite = restricted.Writable
	}
	return terminal, nil
}

func mcpTerminalCatalog(client *remote.Client, ctx context.Context) ([]api.TerminalTarget, error) {
	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]api.TerminalTarget, 0, len(catalogs))
	for _, catalog := range catalogs {
		if catalog.TerminalEpoch == "" {
			continue
		}
		target := api.TerminalTarget{Target: catalog.Target, Epoch: catalog.TerminalEpoch, Roots: make([]api.TerminalRoot, 0),
			DockerExec: catalog.DockerExec, Containers: catalog.ScopedTerminalContainers}
		for _, root := range catalog.Roots {
			if root.Terminal || root.RestrictedTerminal {
				target.Roots = append(target.Roots, api.TerminalRoot{ID: root.ID, Name: root.Name,
					Restricted: root.RestrictedTerminal, Write: root.RestrictedTerminalWrite})
			}
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func prepareMCPTerminal(client *remote.Client, ctx context.Context, input api.TerminalOpenInput) (contract.TerminalOpen, error) {
	targets, err := mcpTerminalCatalog(client, ctx)
	if err != nil {
		return contract.TerminalOpen{}, err
	}
	allowed := slices.ContainsFunc(targets, func(target api.TerminalTarget) bool {
		if target.Target != input.Target || target.Epoch != input.Epoch {
			return false
		}
		if input.Container != "" {
			return target.DockerExec && (len(target.Containers) == 0 || slices.Contains(target.Containers, input.Container))
		}
		return slices.ContainsFunc(target.Roots, func(root api.TerminalRoot) bool {
			return root.ID == input.Root && root.Restricted == input.Restricted
		})
	})
	if !allowed {
		return contract.TerminalOpen{}, deniedMCPAction()
	}
	nonce, err := remote.Secret()
	if err != nil {
		return contract.TerminalOpen{}, err
	}
	request := contract.TerminalOpen{Schema: contract.TerminalVersion, Target: input.Target, Epoch: input.Epoch,
		Root: input.Root, Restricted: input.Restricted, Container: input.Container, Shell: input.Shell,
		Nonce: nonce, Deadline: time.Now().UTC().Add(time.Minute), Columns: input.Columns, Rows: input.Rows}
	request.ID, err = request.Digest()
	if err != nil {
		return contract.TerminalOpen{}, err
	}
	return request, request.Validate()
}
