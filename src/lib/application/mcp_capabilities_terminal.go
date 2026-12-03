package application

import (
	"context"
	"slices"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPTerminals(registry workflowapi.Capabilities, state string) error {
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.terminal.catalog", "List paired workers and the terminal grants available to this caller.", mcpTerminalCatalog); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.prepare", "Prepare a bounded open intent for a captured terminal target and epoch.", prepareMCPTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.open", "Open a terminal through an explicit remote worker grant.", (*remote.Client).OpenTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.read", "Read bounded remote terminal output from a cursor without renewing the lease.",
		func(client *remote.Client, ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
			return client.ReadTerminal(ctx, input.Reference, input.Cursor)
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.poll", "Renew a remote terminal lease and read output from a cursor.",
		func(client *remote.Client, ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
			return client.PollTerminal(ctx, input.Reference, input.Cursor)
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.input", "Send sequence-numbered input bytes to an admitted remote terminal.", (*remote.Client).InputTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.resize", "Resize the admitted terminal to the requested columns and rows.", (*remote.Client).ResizeTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.pulse", "Renew an admitted remote terminal lease.", (*remote.Client).PulseTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.close", "Close an admitted remote terminal.", (*remote.Client).CloseTerminal); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.release", "Release the broker reservation for a closed remote terminal.", (*remote.Client).ReleaseTerminal); err != nil {
		return err
	}
	return registerMCPRemoteCall(registry, state, "dockpipe.terminal.release_unconfirmed", "Reconcile release after an ambiguous open using the original intent.", (*remote.Client).ReleaseUnconfirmedTerminal)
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
