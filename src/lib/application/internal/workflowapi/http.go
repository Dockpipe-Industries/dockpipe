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

const maxRequestBytes = 2 << 20

func Handler(service *Service, sdk *api.Client, address, callerToken, operatorToken string, capabilities Capabilities) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "dockpipe", Version: "1"}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.validate", Description: "Validate a self-contained Dockpipe workflow revision.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.ValidateRequest) (*mcp.CallToolResult, api.Validation, error) {
		result, err := sdk.Validate(ctx, input)
		return nil, result, toolError(err)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.run", Description: "Start an approved local workflow revision.",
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

	mux := http.NewServeMux()
	registerCapabilities(server, mux, sdk, callerToken, capabilities)
	mux.Handle("/mcp", authenticated(callerToken, mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)))
	mux.Handle("POST /api/v1/workflow-revisions", authenticated(callerToken, operation(
		http.StatusOK, func(input api.ValidateRequest) (api.Validation, *api.APIError) {
			return service.Validate(input), nil
		},
	)))
	mux.Handle("POST /api/v1/runs", authenticated(callerToken, operation(http.StatusAccepted, service.Start)))
	mux.Handle("POST /api/v1/approvals", authenticated(operatorToken, operation(http.StatusCreated, service.Approve)))
	mux.Handle("GET /api/v1/runs/{id}", authenticated(callerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result, failure := service.Get(r.PathValue("id"))
		writeResult(w, http.StatusOK, result, failure)
	})))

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

func authenticated(token string, next http.Handler) http.Handler {
	expected := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeResult(w, 0, nil, problem(http.StatusUnauthorized, "authorization required"))
			return
		}

		actual := sha256.Sum256([]byte(auth[0]))
		if subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeResult(w, 0, nil, problem(http.StatusUnauthorized, "authorization required"))
			return
		}

		next.ServeHTTP(w, r)
	})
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
	return errors.New("Dockpipe REST service is unavailable")
}
