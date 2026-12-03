package application

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const mcpSessionPageSize = 20

func registerMCPSessions(registry workflowapi.Capabilities, workspace string) error {
	err := workflowapi.Register(registry, "dockpipe.session.list", "Page through runtime sessions in the serving workspace.",
		func(ctx context.Context, input api.SessionListRequest) (api.SessionList, error) {
			return listMCPSessions(ctx, workspace, input)
		})
	if err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.session.inspect", "Read one exact runtime session and its operator policy.",
		func(ctx context.Context, input api.SessionReference) (api.RuntimeSession, error) {
			if !infrastructure.ValidScopedSessionID(input.ID) {
				return api.RuntimeSession{}, &api.APIError{Status: http.StatusBadRequest, Message: "an exact runtime session ID is required"}
			}

			sessions, err := infrastructure.ScopedGitSessions(ctx, workspace, input.ID)
			if err != nil {
				return api.RuntimeSession{}, err
			}
			if len(sessions) == 1 {
				if session, visible := projectMCPSession(workspace, sessions[0]); visible {
					return session, nil
				}
			}

			return api.RuntimeSession{}, &api.APIError{Status: http.StatusNotFound, Message: "runtime session not found"}
		})
}

func listMCPSessions(ctx context.Context, workspace string, input api.SessionListRequest) (api.SessionList, error) {
	if input.Limit < 0 || input.Limit > mcpSessionPageSize || input.After != "" && !infrastructure.ValidScopedSessionID(input.After) {
		return api.SessionList{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid runtime session page"}
	}
	if input.Limit == 0 {
		input.Limit = mcpSessionPageSize
	}

	sessions, err := infrastructure.ScopedGitSessions(ctx, workspace, "")
	if err != nil {
		return api.SessionList{}, err
	}

	page := api.SessionList{Sessions: []api.RuntimeSession{}}
	for _, raw := range sessions {
		if raw.SessionID <= input.After {
			continue
		}
		session, visible := projectMCPSession(workspace, raw)
		if !visible {
			continue
		}
		if len(page.Sessions) == input.Limit {
			page.NextAfter = page.Sessions[len(page.Sessions)-1].ID
			break
		}

		page.Sessions = append(page.Sessions, session)
	}

	return page, nil
}

func projectMCPSession(workspace string, session *infrastructure.GitSession) (api.RuntimeSession, bool) {
	path, err := filepath.Rel(workspace, session.Storage.Workspace)
	if err != nil || !filepath.IsLocal(path) {
		return api.RuntimeSession{}, false
	}

	result := api.RuntimeSession{
		ID: session.SessionID, Workspace: filepath.ToSlash(path), Status: session.Status, Branch: session.Repo.SessionRef,
		BaseRef: session.Repo.BaseRef, Mode: session.Storage.Mode, Backend: session.Storage.Backend,
		UpdatedAt: session.UpdatedAt, Checkpoint: session.Policy.Checkpoint, Publish: session.Policy.Publish,
	}
	encoded, err := json.Marshal(result)
	return result, err == nil && len(encoded) <= 1024
}
