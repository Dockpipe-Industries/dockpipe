package workflowapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxRequestBytes       = 2 << 20
	toolDiscoveryPageSize = 24
)

func Handler(service *Service, sdk *api.Client, address, callerToken, operatorToken string, capabilities Capabilities) http.Handler {
	mux := restMux(service, callerToken, operatorToken, capabilities)
	registerMCP(mux, service, sdk, callerToken, capabilities)
	return protectListener(mux, address)
}

// RESTHandler exposes DockPipe's application routes without an MCP server.
func RESTHandler(service *Service, address, callerToken, operatorToken string, capabilities Capabilities) http.Handler {
	return protectListener(restMux(service, callerToken, operatorToken, capabilities), address)
}

func registerMCP(mux *http.ServeMux, service *Service, sdk *api.Client, callerToken string, capabilities Capabilities) {
	server := mcp.NewServer(&mcp.Implementation{Name: "dockpipe", Version: "1"}, &mcp.ServerOptions{PageSize: toolDiscoveryPageSize})

	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.validate", Description: "Validate a self-contained Dockpipe workflow revision.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.ValidateRequest) (*mcp.CallToolResult, api.Validation, error) {
		result, err := sdk.Validate(ctx, input)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.run", Description: "Start an approved workflow revision on its reviewed target.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.StartRequest) (*mcp.CallToolResult, api.Run, error) {
		result, err := sdk.Start(ctx, input)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.run.get", Description: "Read an existing Dockpipe workflow run by ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RunRequest) (*mcp.CallToolResult, api.Run, error) {
		result, err := sdk.Get(ctx, input.RunID)
		return nil, result, toolError(err)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.revision.get", Description: "Read the exact YAML or arguments of a retained revision.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RevisionRequest) (*mcp.CallToolResult, api.Revision, error) {
		result, err := sdk.Revision(ctx, input.RevisionID)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.approval.status", Description: "Read the operator review state for a validated revision. Approval credentials are separate.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RevisionRequest) (*mcp.CallToolResult, api.ApprovalStatus, error) {
		result, err := sdk.ApprovalStatus(ctx, input.RevisionID)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.run.list", Description: "List active and retained local workflow runs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, api.RunList, error) {
		result, err := sdk.List(ctx)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.run.events", Description: "Read retained workflow run lifecycle events after a run-local sequence.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RunEventsRequest) (*mcp.CallToolResult, api.RunEventsPage, error) {
		result, err := sdk.ReadRunEvents(ctx, input)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.run.cancel", Description: "Request cancellation of a local workflow run. Read the run to observe its terminal result.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RunRequest) (*mcp.CallToolResult, api.Run, error) {
		result, err := sdk.Cancel(ctx, input.RunID)
		return nil, result, toolError(err)
	})

	registerMCPWorkflowAuthoring(server, sdk)
	if service.commandTools {
		registerCommandTools(server, sdk)
	}
	if service.environmentApplyTools {
		mcp.AddTool(server, &mcp.Tool{
			Name: "dockpipe.environment.apply", Description: "Start an approved environment apply revision and return its monitored run ID.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.StartRequest) (*mcp.CallToolResult, api.Run, error) {
			result, err := sdk.ApplyEnvironment(ctx, input)
			return nil, result, toolError(err)
		})
	}
	registerMCPCapabilities(server, sdk, capabilities)
	mux.Handle("/mcp", authenticated(callerToken, mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)))
}

func restMux(service *Service, callerToken, operatorToken string, capabilities Capabilities) *http.ServeMux {
	mux := http.NewServeMux()
	registerWorkflowAuthoringRoutes(mux, service, callerToken, operatorToken)
	registerCapabilityRoutes(mux, callerToken, capabilities)
	if service.commandTools {
		registerCommandRoutes(mux, service, callerToken)
	}
	if service.environmentApplyTools {
		mux.Handle("POST /api/v1/environment-applies", authenticated(callerToken, operation(http.StatusAccepted, service.StartEnvironmentApply)))
	}
	mux.Handle("POST /api/v1/workflow-revisions", authenticated(callerToken, operation(
		http.StatusOK, func(input api.ValidateRequest) (api.Validation, *api.APIError) {
			return service.Validate(input), nil
		},
	)))
	mux.Handle("GET /api/v1/workflow-revisions/{id}", authenticatedTokens(
		identifiedOperation(http.StatusOK, service.Revision), callerToken, operatorToken,
	))
	mux.Handle("POST /api/v1/runs", authenticated(callerToken, operation(http.StatusAccepted, service.Start)))
	mux.Handle("GET /api/v1/runs", authenticated(callerToken, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeResult(w, http.StatusOK, api.RunList{Runs: service.List()}, nil)
	})))
	mux.Handle("GET /api/v1/runs/{id}/events", authenticated(callerToken, runEventsHandler(service)))
	mux.Handle("GET /api/v1/runs/{id}", authenticated(callerToken, identifiedOperation(http.StatusOK, service.Get)))
	mux.Handle("POST /api/v1/runs/{id}/cancel", authenticated(callerToken, identifiedOperation(http.StatusAccepted, service.Cancel)))
	mux.Handle("GET /api/v1/approval-requests/{id}", authenticatedTokens(
		identifiedOperation(http.StatusOK, service.ApprovalStatus), callerToken, operatorToken,
	))
	mux.Handle("POST /api/v1/approvals", authenticated(operatorToken, operation(http.StatusCreated, service.Approve)))
	mux.Handle("DELETE /api/v1/approvals/{id}", authenticated(operatorToken, identifiedOperation(http.StatusOK, service.RevokeApproval)))

	return mux
}

func protectListener(mux *http.ServeMux, address string) http.Handler {
	_, port, _ := net.SplitHostPort(address)
	localhost := net.JoinHostPort("localhost", port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address && r.Host != localhost {
			http.Error(w, "invalid Host", http.StatusForbidden)
			return
		}
		origins := r.Header.Values("Origin")
		if len(origins) > 0 && (len(origins) != 1 || origins[0] != "http://"+r.Host) {
			http.Error(w, "invalid Origin", http.StatusForbidden)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		mux.ServeHTTP(w, r)
	})
}

func registerCommandTools(server *mcp.Server, sdk *api.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.cli.prepare", Description: "Create an immutable Dockpipe argument revision for operator approval.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.CommandRequest) (*mcp.CallToolResult, api.Validation, error) {
		result, err := sdk.PrepareCommand(ctx, input)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.cli.run", Description: "Start an approved Dockpipe command revision. Poll the shared run ID for output and exit status.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.StartRequest) (*mcp.CallToolResult, api.Run, error) {
		result, err := sdk.Start(ctx, input)
		return nil, result, toolError(err)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.cli.commands", Description: "Read the running Dockpipe binary's public command and option guide.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, api.CommandHelp, error) {
		result, err := sdk.CommandHelp(ctx)
		return nil, result, toolError(err)
	})
}

func registerCommandRoutes(mux *http.ServeMux, service *Service, token string) {
	mux.Handle("GET /api/v1/cli/commands", authenticated(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeResult(w, http.StatusOK, service.commandHelp, nil)
	})))

	mux.Handle("POST /api/v1/command-revisions", authenticated(token, operation(
		http.StatusOK, func(input api.CommandRequest) (api.Validation, *api.APIError) {
			return service.PrepareCommand(input), nil
		},
	)))
}

func authenticated(token string, next http.Handler) http.Handler {
	return authenticatedTokens(next, token)
}

func authenticatedTokens(next http.Handler, tokens ...string) http.Handler {
	expected := make([][sha256.Size]byte, 0, len(tokens))
	for _, token := range tokens {
		expected = append(expected, sha256.Sum256([]byte("Bearer "+token)))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeResult(w, 0, nil, problem(http.StatusUnauthorized, "authorization required"))
			return
		}

		actual := sha256.Sum256([]byte(auth[0]))
		var matched int
		for _, digest := range expected {
			matched |= subtle.ConstantTimeCompare(actual[:], digest[:])
		}
		if matched != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeResult(w, 0, nil, problem(http.StatusUnauthorized, "authorization required"))
			return
		}

		next.ServeHTTP(w, r)
	})
}

func identifiedOperation[Output any](status int, call func(string) (Output, *api.APIError)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, failure := call(r.PathValue("id"))
		writeResult(w, status, result, failure)
	}
}

func operation[Input, Output any](status int, call func(Input) (Output, *api.APIError)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input Input
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "expected one bounded JSON request"))
			return
		}

		result, failure := call(input)
		writeResult(w, status, result, failure)
	}
}

func writeResult(w http.ResponseWriter, status int, result any, failure *api.APIError) {
	if failure != nil {
		status = failure.Status
		result = failure
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func toolError(err error) error {
	if err == nil {
		return nil
	}
	var failure *api.APIError
	if errors.As(err, &failure) {
		return failure
	}
	return errors.New("workflow REST service is unavailable")
}
