package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

// CatalogRequest selects the local or paired worker catalog. An empty source
// returns entries from the configured sources that can answer.
type CatalogRequest struct {
	Source string `json:"source,omitempty" jsonschema:"Select local or paired. Omit to list available sources."`
}

type TerminalTarget struct {
	Target     contract.FeatureTarget `json:"target"`
	Epoch      string                 `json:"epoch"`
	Roots      []TerminalRoot         `json:"roots"`
	DockerExec bool                   `json:"docker_exec"`
	Containers []string               `json:"containers,omitempty"`
}

type TerminalRoot struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Restricted bool   `json:"restricted,omitempty"`
	Write      bool   `json:"write,omitempty"`
}

type TerminalOpenInput struct {
	Target     contract.FeatureTarget `json:"target"`
	Epoch      string                 `json:"epoch"`
	Root       string                 `json:"root,omitempty"`
	Restricted bool                   `json:"restricted,omitempty"`
	Container  string                 `json:"container,omitempty"`
	Shell      string                 `json:"shell,omitempty"`
	Columns    int                    `json:"columns"`
	Rows       int                    `json:"rows"`
}

func (client *Client) TerminalCatalog(ctx context.Context) ([]TerminalTarget, error) {
	return client.TerminalCatalogFrom(ctx, CatalogRequest{})
}

func (client *Client) TerminalCatalogFrom(ctx context.Context, request CatalogRequest) ([]TerminalTarget, error) {
	var targets []TerminalTarget
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.terminal.catalog", request, &targets)
	return targets, err
}

func (client *Client) PrepareTerminal(ctx context.Context, input TerminalOpenInput) (contract.TerminalOpen, error) {
	var prepared contract.TerminalOpen
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.terminal.prepare", input, &prepared)
	return prepared, err
}

func (client *Client) OpenTerminal(ctx context.Context, input contract.TerminalOpen) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "open", input)
}

func (client *Client) ReadTerminal(ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "read", input)
}

func (client *Client) PollTerminal(ctx context.Context, input contract.TerminalRead) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "poll", input)
}

func (client *Client) InputTerminal(ctx context.Context, input contract.TerminalInput) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "input", input)
}

func (client *Client) ResizeTerminal(ctx context.Context, input contract.TerminalResize) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "resize", input)
}

func (client *Client) PulseTerminal(ctx context.Context, input contract.TerminalReference) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "pulse", input)
}

func (client *Client) CloseTerminal(ctx context.Context, input contract.TerminalReference) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "close", input)
}

func (client *Client) ReleaseTerminal(ctx context.Context, input contract.TerminalReference) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "release", input)
}

func (client *Client) ReleaseUnconfirmedTerminal(ctx context.Context, input contract.TerminalOpen) (contract.TerminalView, error) {
	return client.terminalCapability(ctx, "release_unconfirmed", input)
}

func (client *Client) terminalCapability(ctx context.Context, operation string, input any) (contract.TerminalView, error) {
	var view contract.TerminalView
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.terminal."+operation, input, &view)
	return view, err
}
