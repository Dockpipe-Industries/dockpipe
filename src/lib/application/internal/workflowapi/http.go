package workflowapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"dockpipe/src/lib/domain/workflowdocument"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxRequestBytes = 2 << 20

// Go's JSON encoder may use six bytes for one source byte. The ordinary
// request budget remains available for edit values, paths, and framing.
const maxWorkflowDocumentRequestBytes = 6*workflowdocument.WorkflowDocumentMaxBytes + maxRequestBytes

// RESTHandler exposes the versioned Dockpipe REST API.
func RESTHandler(service *Service, address, callerToken, operatorToken string, capabilities Capabilities) http.Handler {
	return protectListener(restMux(service, callerToken, operatorToken, capabilities), address)
}

func restMux(service *Service, callerToken, operatorToken string, capabilities Capabilities) *http.ServeMux {
	mux := http.NewServeMux()
	registerRESTRoutes(mux, service, callerToken, operatorToken, capabilities)
	return mux
}

type routeRegistrar interface {
	Handle(pattern string, handler http.Handler)
}

func registerRESTRoutes(mux routeRegistrar, service *Service, callerToken, operatorToken string, capabilities Capabilities) {
	registerWorkflowAuthoringRoutes(mux, service, callerToken, operatorToken)
	registerCapabilityRoutes(mux, callerToken, capabilities)
	if service.commandRevisionsEnabled {
		registerCommandRoutes(mux, service, callerToken)
	}
	if service.environmentAppliesEnabled {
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
	mux.Handle("POST /api/v1/approvals", authenticated(operatorToken, service.approvalHandler()))
	mux.Handle("DELETE /api/v1/approvals/{id}", authenticated(operatorToken, identifiedOperation(http.StatusOK, service.RevokeApproval)))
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
		limit := int64(maxRequestBytes)
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/workflow-documents" {
			limit = maxWorkflowDocumentRequestBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		mux.ServeHTTP(w, r)
	})
}

func registerCommandRoutes(mux routeRegistrar, service *Service, token string) {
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
	return requestOperation(status, func(r *http.Request, input Input) (Output, *api.APIError) {
		return call(input)
	})
}

func requestOperation[Input, Output any](status int, call func(*http.Request, Input) (Output, *api.APIError)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input Input
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "expected one bounded JSON request"))
			return
		}

		result, failure := call(r, input)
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

// Native interaction may outlast the normal HTTP write budget. Extend it
// only for the authenticated operator endpoint on protected listeners.
func (service *Service) approvalHandler() http.HandlerFunc {
	approve := requestOperation(http.StatusCreated, func(r *http.Request, input api.ApprovalRequest) (api.Approval, *api.APIError) {
		return service.approve(r.Context(), input)
	})

	return func(w http.ResponseWriter, r *http.Request) {
		if service.authenticateApproval != nil {
			controller := http.NewResponseController(w)
			if err := controller.SetWriteDeadline(time.Now().Add(approvalPromptTimeout + 28*time.Second)); err != nil {
				writeResult(w, 0, nil, problem(http.StatusServiceUnavailable, "approval transport does not support deadlines"))
				return
			}
		}
		approve(w, r)
	}
}
