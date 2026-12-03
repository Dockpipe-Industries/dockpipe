package application

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/infrastructure/desktopviewer"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxDesktopViewerPage = 16

func (service *mcpDesktopViewers) list(ctx context.Context, input api.DesktopViewerListRequest) (api.DesktopViewerPage, error) {
	if input.Limit < 0 || input.Limit > maxDesktopViewerPage ||
		input.After != "" && (len(input.After) != 64 || strings.ContainsFunc(input.After, func(character rune) bool {
			return !strings.ContainsRune("0123456789abcdef", character)
		})) {
		return api.DesktopViewerPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid desktop viewer page"}
	}

	service.mutex.Lock()
	candidates := make([]*mcpDesktopViewerSession, 0, len(service.viewers))
	for id, viewer := range service.viewers {
		if id > input.After {
			candidates = append(candidates, viewer)
		}
	}
	service.mutex.Unlock()
	candidates = slices.DeleteFunc(candidates, func(viewer *mcpDesktopViewerSession) bool {
		return !desktopViewerIsActive(viewer.Status().State)
	})

	page := api.DesktopViewerPage{Viewers: make([]api.DesktopViewerSession, 0)}
	if len(candidates) == 0 {
		return page, nil
	}
	client, err := remotecmd.OpenScopedClient(service.state)
	if err != nil {
		return api.DesktopViewerPage{}, err
	}
	defer client.HTTP.CloseIdleConnections()
	targets, err := desktopviewer.Targets(ctx, client)
	if err != nil {
		return api.DesktopViewerPage{}, err
	}

	slices.SortFunc(candidates, func(left, right *mcpDesktopViewerSession) int {
		return strings.Compare(left.Reference().ID, right.Reference().ID)
	})
	limit := input.Limit
	if limit == 0 {
		limit = maxDesktopViewerPage
	}
	for _, viewer := range candidates {
		status := mcpDesktopViewerStatus(viewer)
		if !desktopViewerIsActive(status.State) || viewer.checkScope != nil && viewer.checkScope() != nil {
			continue
		}
		ref := status.Reference
		granted := slices.ContainsFunc(targets, func(target desktopviewer.Target) bool {
			return target.Target == ref.Target && target.Epoch == ref.Epoch && target.Provider == viewer.provider &&
				(viewer.mode != "control" || target.Input)
		})
		if !granted {
			continue
		}
		if len(page.Viewers) == limit {
			page.NextAfter = page.Viewers[limit-1].Reference.ID
			break
		}
		page.Viewers = append(page.Viewers, api.DesktopViewerSession{DesktopViewerStatus: status, Provider: viewer.provider, Mode: viewer.mode})
	}
	return page, nil
}

func desktopViewerIsActive(state string) bool {
	return state == "opening" || state == "running"
}
