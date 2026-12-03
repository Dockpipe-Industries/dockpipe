package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type DesktopSetupRequest struct {
	Target   *contract.FeatureTarget   `json:"target,omitempty" jsonschema:"Optional exact paired worker to check"`
	Provider *contract.DesktopProvider `json:"provider,omitempty" jsonschema:"Exact provider identity from desktop discovery; requires target and epoch"`
	Epoch    string                    `json:"epoch,omitempty" jsonschema:"Exact provider epoch from desktop discovery; requires target and provider"`
	Mode     string                    `json:"mode,omitempty" jsonschema:"Check view or control readiness; defaults to view"`
}

type DesktopSetupReadiness struct {
	State          string                    `json:"state"`
	OperatorAction string                    `json:"operator_action,omitempty"`
	Broker         contract.SetupReadiness   `json:"broker"`
	Providers      []contract.DesktopCatalog `json:"providers"`
}

func (client *Client) DesktopSetupStatus(ctx context.Context, input DesktopSetupRequest) (DesktopSetupReadiness, error) {
	var status DesktopSetupReadiness
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.setup.status", input, &status)
	return status, err
}

func (client *Client) DesktopCatalog(ctx context.Context) ([]contract.DesktopCatalog, error) {
	var catalogs []contract.DesktopCatalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.catalog", struct{}{}, &catalogs)
	return catalogs, err
}

func (client *Client) OpenDesktop(ctx context.Context, input contract.DesktopOpen) (contract.DesktopView, error) {
	return client.desktopCapability(ctx, "open", input)
}

func (client *Client) DesktopStatus(ctx context.Context, input contract.DesktopRead) (contract.DesktopView, error) {
	return client.desktopCapability(ctx, "status", input)
}

func (client *Client) PulseDesktop(ctx context.Context, input contract.DesktopRead) (contract.DesktopView, error) {
	return client.desktopCapability(ctx, "pulse", input)
}

func (client *Client) CloseDesktop(ctx context.Context, input contract.DesktopReference) (contract.DesktopView, error) {
	return client.desktopCapability(ctx, "close", input)
}

func (client *Client) desktopCapability(ctx context.Context, operation string, input any) (contract.DesktopView, error) {
	var view contract.DesktopView
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop."+operation, input, &view)
	return view, err
}
