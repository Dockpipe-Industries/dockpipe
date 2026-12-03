package application

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"dockpipe/src/lib/infrastructure/workspacefiles"
	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func (store mcpEnvironmentStore) list(ctx context.Context, input api.EnvironmentListRequest) ([]environmentDefinitionEntry, error) {
	if len(input.Paths) > 32 {
		return nil, &api.APIError{Status: http.StatusBadRequest, Message: "at most 32 workspace paths can be selected"}
	}
	entries, err := collectEnvironmentDefinitions(nil)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(entries)+len(input.Paths))
	for _, entry := range entries {
		seen[entry.Path] = true
	}

	for _, file := range input.Paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, relative, err := store.location(api.EnvironmentReference{Path: file}, false)
		if err != nil {
			return nil, err
		}
		absolute := filepath.Join(root, filepath.FromSlash(relative))
		if seen[absolute] {
			continue
		}
		entry, err := readMCPEnvironmentDefinitionEntry(ctx, root, relative, absolute)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		seen[absolute] = true
	}
	if input.Observe {
		// The CLI also runs package-owned VM status hooks. Use the fixed native
		// Docker inspector for bulk observations from the agent-facing API.
		observeSelectedEnvironmentDefinitions(ctx, entries, "container")
	}
	return entries, ctx.Err()
}

func readMCPEnvironmentDefinitionEntry(ctx context.Context, root, path, absolute string) (environmentDefinitionEntry, error) {
	result, err := runMCPWorkspaceFile(ctx, root, workspacefiles.Request{Action: "read", Path: path})
	if errors.Is(err, workspacefiles.ErrOutsideRoot) {
		return environmentDefinitionEntry{}, deniedMCPAction()
	}
	var definition managedenvironment.Definition
	if err == nil {
		definition, err = validateMCPEnvironment(string(result.Content))
	}
	entry := describeEnvironmentDefinition("explicit", absolute, "", definition, err)
	if definitionOwnsEnvironmentRuntime(entry) {
		recordPath, err := canonicalEnvironmentInstanceRecordPath(absolute)
		if err == nil {
			entry.InstanceID = observedEnvironmentRecordID(recordPath)
		}
	}
	return entry, nil
}
