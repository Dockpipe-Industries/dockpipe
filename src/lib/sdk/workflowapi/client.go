// Package workflowapi is the client and wire contract for Dockpipe's workflow REST API.
package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type ValidateRequest struct {
	YAML string `json:"yaml" jsonschema:"Self-contained workflow YAML"`
}

type Validation struct {
	RevisionID  string   `json:"revision_id,omitempty"`
	Digest      string   `json:"digest,omitempty"`
	Diagnostics []string `json:"diagnostics"`
}

type StartRequest struct {
	RevisionID     string `json:"revision_id" jsonschema:"Validated workflow revision"`
	Target         string `json:"target" jsonschema:"Execution target, local for this service"`
	ApprovalID     string `json:"approval_id" jsonschema:"Operator-issued approval reference"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Unique key for this start request"`
}

type RunRequest struct {
	RunID string `json:"run_id" jsonschema:"Dockpipe run ID"`
}

type Run struct {
	ID            string `json:"id"`
	RevisionID    string `json:"revision_id"`
	Status        string `json:"status"`
	ExitCode      *int   `json:"exit_code,omitempty"`
	Output        string `json:"output,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
}

type ApprovalRequest struct {
	RevisionID string `json:"revision_id"`
}

type Approval struct {
	ID string `json:"id"`
}

type APIError struct {
	Status  int    `json:"-"`
	Message string `json:"error"`
}

func (err *APIError) Error() string {
	return err.Message
}

type Client struct {
	baseURL   string
	token     string
	transport *http.Client
}

func NewClient(baseURL, token string, transport *http.Client) *Client {
	if transport == nil {
		transport = http.DefaultClient
	}

	client := *transport
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), token: token, transport: &client}
}

func (client *Client) Validate(ctx context.Context, request ValidateRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/workflow-revisions", request, &result)
	return result, err
}

func (client *Client) Start(ctx context.Context, request StartRequest) (Run, error) {
	var result Run
	err := client.call(ctx, http.MethodPost, "/runs", request, &result)
	return result, err
}

func (client *Client) Get(ctx context.Context, id string) (Run, error) {
	var result Run
	err := client.call(ctx, http.MethodGet, "/runs/"+url.PathEscape(id), nil, &result)
	return result, err
}

func (client *Client) Approve(ctx context.Context, request ApprovalRequest) (Approval, error) {
	var result Approval
	err := client.call(ctx, http.MethodPost, "/approvals", request, &result)
	return result, err
}

func (client *Client) call(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, client.baseURL+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+client.token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.transport.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	decoder := json.NewDecoder(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &APIError{Status: resp.StatusCode}
		if err := decoder.Decode(failure); err != nil || failure.Message == "" {
			failure.Message = fmt.Sprintf("Dockpipe API returned HTTP %d", resp.StatusCode)
		}
		return failure
	}

	return decoder.Decode(output)
}
