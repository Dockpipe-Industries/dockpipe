package workflowapi

import (
	"context"
	"net/http"
)

type SessionListRequest struct {
	After string `json:"after,omitempty" jsonschema:"Return session IDs after this cursor"`
	Limit int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 20; defaults to 20"`
}

type SessionList struct {
	Sessions  []RuntimeSession `json:"sessions"`
	NextAfter string           `json:"next_after,omitempty"`
}

type SessionReference struct {
	ID string `json:"id" jsonschema:"Exact runtime session ID from session discovery"`
}

type RuntimeSession struct {
	ID         string `json:"id"`
	Workspace  string `json:"workspace"`
	Status     string `json:"status"`
	Branch     string `json:"branch"`
	BaseRef    string `json:"base_ref"`
	Mode       string `json:"mode"`
	Backend    string `json:"backend"`
	UpdatedAt  string `json:"updated_at"`
	Checkpoint string `json:"checkpoint"`
	Publish    string `json:"publish"`
}

func (client *Client) Sessions(ctx context.Context, input SessionListRequest) (SessionList, error) {
	var page SessionList
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.session.list", input, &page)
	return page, err
}

func (client *Client) InspectSession(ctx context.Context, input SessionReference) (RuntimeSession, error) {
	var session RuntimeSession
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.session.inspect", input, &session)
	return session, err
}
