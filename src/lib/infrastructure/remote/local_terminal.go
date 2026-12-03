package remote

import (
	"context"
	"errors"

	contract "dockpipe/src/lib/domain/remote"
)

const localTerminalRootID = "workspace"

type LocalTerminal struct {
	Workspace   string
	StateRoot   string
	Profile     TerminalProfile
	Environment []string
}

func writeLocalTerminal(root string, terminal LocalTerminal) error {
	if terminal.Environment == nil {
		return errors.New("embedded terminal requires an explicit shell environment")
	}
	return SaveFeaturePermissions(root, FeaturePermissions{
		Schema: contract.FeatureVersion,
		Roots: []FeatureRootPermission{{
			FeatureRoot: contract.FeatureRoot{ID: localTerminalRootID, Name: "Serving workspace", Terminal: true},
			Path:        terminal.Workspace,
		}},
		TerminalProfile: &terminal.Profile,
	})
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
		if catalog.TerminalEpoch != "" && terminalRoot(catalog, localTerminalRootID) {
			return true
		}
	}
	return false
}
