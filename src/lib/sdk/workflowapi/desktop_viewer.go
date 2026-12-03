package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type DesktopViewerOpen struct {
	Target   contract.FeatureTarget   `json:"target"`
	Provider contract.DesktopProvider `json:"provider"`
	Epoch    string                   `json:"epoch"`
	Mode     string                   `json:"mode,omitempty"`
}

type DesktopViewerStatus struct {
	Reference contract.DesktopReference `json:"reference"`
	State     string                    `json:"state"`
	Message   string                    `json:"message,omitempty"`
	Control   bool                      `json:"control"`
}

type DesktopViewerListRequest struct {
	After string `json:"after,omitempty" jsonschema:"Resume after next_after from the previous page"`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum viewers up to 16; defaults to 16"`
}

type DesktopViewerSession struct {
	DesktopViewerStatus
	Provider contract.DesktopProvider `json:"provider"`
	Mode     string                   `json:"mode"`
}

type DesktopViewerPage struct {
	Viewers   []DesktopViewerSession `json:"viewers"`
	NextAfter string                 `json:"next_after,omitempty"`
}

type DesktopViewerRead struct {
	Reference contract.DesktopReference `json:"reference"`
	After     uint64                    `json:"after,omitempty"`
	WaitMS    int                       `json:"wait_ms,omitempty" jsonschema:"Wait up to this many milliseconds for a newer frame (0 to 5000)"`
}

type DesktopViewerFrame struct {
	DesktopViewerStatus
	Sequence uint64 `json:"sequence,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	PNG      []byte `json:"png,omitempty"`
}

type DesktopViewerInput struct {
	Reference contract.DesktopReference    `json:"reference"`
	Events    []contract.DesktopInputEvent `json:"events"`
}

func (client *Client) OpenDesktopViewer(ctx context.Context, input DesktopViewerOpen) (DesktopViewerStatus, error) {
	return client.desktopViewerCapability(ctx, "open", input)
}

func (client *Client) ListDesktopViewers(ctx context.Context, input DesktopViewerListRequest) (DesktopViewerPage, error) {
	var page DesktopViewerPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.viewer.list", input, &page)
	return page, err
}

func (client *Client) DesktopViewerStatus(ctx context.Context, input contract.DesktopReference) (DesktopViewerStatus, error) {
	return client.desktopViewerCapability(ctx, "status", input)
}

func (client *Client) DesktopViewerSnapshot(ctx context.Context, input DesktopViewerRead) (DesktopViewerFrame, error) {
	var frame DesktopViewerFrame
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.viewer.snapshot", input, &frame)
	return frame, err
}

func (client *Client) SendDesktopViewerInput(ctx context.Context, input DesktopViewerInput) (DesktopViewerStatus, error) {
	return client.desktopViewerCapability(ctx, "input", input)
}

func (client *Client) ReleaseDesktopViewerInput(ctx context.Context, input contract.DesktopReference) (DesktopViewerStatus, error) {
	return client.desktopViewerCapability(ctx, "release_input", input)
}

func (client *Client) CloseDesktopViewer(ctx context.Context, input contract.DesktopReference) (DesktopViewerStatus, error) {
	return client.desktopViewerCapability(ctx, "close", input)
}

func (client *Client) desktopViewerCapability(ctx context.Context, operation string, input any) (DesktopViewerStatus, error) {
	var status DesktopViewerStatus
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.viewer."+operation, input, &status)
	return status, err
}
