package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type RemoteAppListRequest struct {
	Target contract.FeatureTarget `json:"target" jsonschema:"Exact installed worker identity from remote target discovery"`
	Offset int                    `json:"offset,omitempty" jsonschema:"Next offset from the previous page"`
	Limit  int                    `json:"limit,omitempty" jsonschema:"Maximum number of apps from 1 to 8, defaults to 8"`
}

type RemoteAppPage struct {
	Target     contract.FeatureTarget `json:"target"`
	Apps       []contract.RemoteApp   `json:"apps"`
	NextOffset int                    `json:"next_offset,omitempty"`
}

type RemoteAppStartRequest struct {
	ProfileArgvSHA256 string                 `json:"profile_argv_sha256,omitempty"`
	Target            contract.FeatureTarget `json:"target" jsonschema:"Exact installed worker identity from app discovery"`
	Profile           string                 `json:"profile" jsonschema:"Installed app profile from discovery"`
	JobID             string                 `json:"job_id" jsonschema:"Stable job identity to retain for retries and status"`
}

func (client *Client) RemoteApps(ctx context.Context, input RemoteAppListRequest) (RemoteAppPage, error) {
	var page RemoteAppPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.app.list", input, &page)
	return page, err
}

func (client *Client) StartRemoteApp(ctx context.Context, input RemoteAppStartRequest) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.app.start", input, &job)
	return job, err
}

type RemoteAppBrowserRequest struct {
	Target  contract.FeatureTarget `json:"target" jsonschema:"Exact installed app worker identity"`
	Profile string                 `json:"profile" jsonschema:"Installed web app profile"`
}

type RemoteAppBrowser struct {
	Target  contract.FeatureTarget `json:"target"`
	Address string                 `json:"address"`
}

func (client *Client) ResolveRemoteAppBrowser(ctx context.Context, input RemoteAppBrowserRequest) (RemoteAppBrowser, error) {
	var presentation RemoteAppBrowser
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.app.browser", input, &presentation)
	return presentation, err
}

type RemoteAppDesktopRequest struct {
	Target  contract.FeatureTarget `json:"target" jsonschema:"Exact installed app worker identity"`
	Profile string                 `json:"profile" jsonschema:"Installed desktop app profile"`
	Mode    string                 `json:"mode,omitempty" jsonschema:"Select view or control; defaults to view"`
}

func (client *Client) ResolveRemoteAppDesktop(ctx context.Context, input RemoteAppDesktopRequest) (DesktopViewerOpen, error) {
	var presentation DesktopViewerOpen
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.app.desktop", input, &presentation)
	return presentation, err
}
