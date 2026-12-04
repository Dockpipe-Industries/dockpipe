// Package workflowapi is the client and wire contract for Dockpipe's workflow REST API.
package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ValidateRequest struct {
	YAML      string   `json:"yaml" jsonschema:"Self-contained workflow YAML"`
	Artifacts []string `json:"artifacts,omitempty" jsonschema:"Exact output paths to publish with the result"`
}

type Validation struct {
	RevisionID  string   `json:"revision_id,omitempty"`
	Digest      string   `json:"digest,omitempty"`
	Diagnostics []string `json:"diagnostics"`
}

type StartRequest struct {
	RevisionID     string `json:"revision_id" jsonschema:"Validated workflow revision"`
	Target         string `json:"target" jsonschema:"Use paired for a saved-workflow delivery, or local for other revisions"`
	ApprovalID     string `json:"approval_id" jsonschema:"Operator-issued approval reference"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Unique key for this start request"`
}

type RunRequest struct {
	RunID string `json:"run_id" jsonschema:"Dockpipe run ID"`
}

type Run struct {
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	CancelRequested bool       `json:"cancel_requested,omitempty"`
	ID              string     `json:"id"`
	RevisionID      string     `json:"revision_id"`
	Status          string     `json:"status"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	Output          string     `json:"output,omitempty"`
	Truncated       bool       `json:"truncated,omitempty"`
	FailureReason   string     `json:"failure_reason,omitempty"`
}

type RevisionRequest struct {
	RevisionID string `json:"revision_id" jsonschema:"Validated Dockpipe workflow digest"`
}

type CommandHelp struct {
	Sections []CommandHelpSection `json:"sections"`
}

type CommandHelpSection struct {
	Title   string             `json:"title,omitempty"`
	Intro   []string           `json:"intro,omitempty"`
	Entries []CommandHelpEntry `json:"entries,omitempty"`
}

type CommandHelpEntry struct {
	Usage       string `json:"usage"`
	Description string `json:"description,omitempty"`
}

type CommandRequest struct {
	Arguments []string `json:"arguments" jsonschema:"Exact Dockpipe argument vector for operator review"`
}

type WorkflowSourceReview struct {
	Locator string `json:"locator"`
	SHA256  string `json:"sha256"`
}

type Revision struct {
	Kind                 string                     `json:"kind,omitempty"`
	Command              *CommandRequest            `json:"command,omitempty"`
	ID                   string                     `json:"id"`
	Digest               string                     `json:"digest"`
	YAML                 string                     `json:"yaml,omitempty"`
	Worker               WorkflowWorker             `json:"worker,omitzero"`
	Artifacts            []string                   `json:"artifacts,omitempty"`
	ProvisioningWorkflow *WorkflowSourceReview      `json:"provisioning_workflow,omitempty"`
	WorkspaceDelivery    *WorkspaceWorkflowDelivery `json:"workspace_delivery,omitempty"`
	PairedProfile        *PairedProfileReview       `json:"paired_profile,omitempty"`
}

type WorkflowWorker struct {
	Node        string `json:"node"`
	Fingerprint string `json:"fingerprint"`
	Generation  string `json:"generation"`
	Root        string `json:"root"`
}

type RunList struct {
	Runs []Run `json:"runs"`
}

type ApprovalRequest struct {
	Digest     string `json:"digest,omitempty"`
	RevisionID string `json:"revision_id"`
}

type Approval struct {
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	Revoked   bool      `json:"revoked,omitempty"`
	ID        string    `json:"id"`
}

type APIError struct {
	Status  int    `json:"-"`
	Message string `json:"error"`
	RunID   string `json:"run_id,omitempty"`
}

func (err *APIError) Error() string {
	return err.Message
}

type Client struct {
	baseURL   string
	token     string
	transport *http.Client
}

// NewClient accepts HTTPS and plaintext HTTP on literal loopback addresses.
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

func (client *Client) CommandHelp(ctx context.Context) (CommandHelp, error) {
	var result CommandHelp
	err := client.call(ctx, http.MethodGet, "/cli/commands", nil, &result)
	return result, err
}

func (client *Client) PrepareCommand(ctx context.Context, request CommandRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/command-revisions", request, &result)
	return result, err
}

func (client *Client) Revision(ctx context.Context, id string) (Revision, error) {
	var result Revision
	err := client.call(ctx, http.MethodGet, "/workflow-revisions/"+url.PathEscape(id), nil, &result)
	return result, err
}

func (client *Client) RevokeApproval(ctx context.Context, id string) (Approval, error) {
	var result Approval
	err := client.call(ctx, http.MethodDelete, "/approvals/"+url.PathEscape(id), nil, &result)
	return result, err
}

func (client *Client) List(ctx context.Context) (RunList, error) {
	var result RunList
	err := client.call(ctx, http.MethodGet, "/runs", nil, &result)
	return result, err
}

func (client *Client) Cancel(ctx context.Context, id string) (Run, error) {
	var result Run
	err := client.call(ctx, http.MethodPost, "/runs/"+url.PathEscape(id)+"/cancel", nil, &result)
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
	hostname := req.URL.Hostname()
	if hostname == "" || req.URL.Scheme != "https" &&
		(req.URL.Scheme != "http" || !net.ParseIP(hostname).IsLoopback()) {
		return fmt.Errorf("Dockpipe workflow API requires HTTPS or an HTTP loopback address")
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

	decoder := json.NewDecoder(io.LimitReader(resp.Body, 10<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &APIError{Status: resp.StatusCode}
		if err := decoder.Decode(failure); err != nil || failure.Message == "" {
			failure.Message = fmt.Sprintf("Dockpipe API returned HTTP %d", resp.StatusCode)
		}
		return failure
	}

	return decoder.Decode(output)
}
