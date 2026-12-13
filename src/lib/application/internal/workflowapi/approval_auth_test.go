package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (r *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadline = deadline
	return nil
}

func approvalFixture(t *testing.T) (*Service, api.ApprovalRequest) {
	t.Helper()
	service := NewService(t.Context(), "fixed", func(string) error { return nil }, nil, nil)
	revision := service.Validate(api.ValidateRequest{YAML: "fixed"})
	return service, api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest}
}

func TestProtectedApprovalHTTP(t *testing.T) {
	service, input := approvalFixture(t)
	calls := 0
	deny := true
	service.UseApprovalAuthenticator(func(ctx context.Context, digest string) error {
		calls++
		if _, ok := ctx.Deadline(); !ok || digest != input.Digest {
			t.Fatal("prompt missing deadline or exact digest")
		}
		if deny {
			return errors.New("private diagnostic")
		}
		return nil
	})

	const address = "127.0.0.1:8888"
	handler := RESTHandler(service, address, "caller", "operator", nil)
	post := func(token string, request any, status int) {
		t.Helper()
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://"+address+"/api/v1/approvals", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(w, r)
		if w.Code != status || bytes.Contains(w.Body.Bytes(), []byte("private diagnostic")) {
			t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
		}
		if status == http.StatusCreated && time.Until(w.deadline) < approvalPromptTimeout {
			t.Fatal("response deadline too short")
		}
	}

	post("caller", input, http.StatusUnauthorized)
	post("operator", api.ApprovalRequest{RevisionID: input.RevisionID}, http.StatusBadRequest)
	post("operator", map[string]string{"revision_id": input.RevisionID, "digest": input.Digest, "approval_auth": "operator"}, http.StatusBadRequest)
	if calls != 0 {
		t.Fatal("invalid request prompted")
	}

	post("operator", input, http.StatusForbidden)
	if status, _ := service.ApprovalStatus(input.RevisionID); status.Status != "pending" {
		t.Fatal("denial issued approval")
	}
	deny = false
	post("operator", input, http.StatusCreated)
	post("operator", input, http.StatusCreated)
	if calls != 3 {
		t.Fatal("expected fresh authentication for every valid request")
	}
}

func TestApprovalRechecksAfterInteraction(t *testing.T) {
	for _, scenario := range []string{"revoke", "expire", "cancel", "worker", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			service, input := approvalFixture(t)
			prior, failure := service.Approve(input)
			if failure != nil {
				t.Fatal(failure)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			service.UseApprovalAuthenticator(func(prompt context.Context, digest string) error {
				if _, failure := service.Approve(input); failure == nil || failure.Status != http.StatusConflict {
					t.Fatal("concurrent prompt allowed")
				}
				switch scenario {
				case "revoke":
					if _, failure := service.RevokeApproval(prior.ID); failure != nil {
						t.Fatal(failure)
					}
				case "expire":
					record := service.revisions[input.RevisionID]
					record.expiresAt = time.Now().Add(-time.Second)
					service.revisions[input.RevisionID] = record
				case "cancel":
					cancel()
				case "worker":
					service.worker.Node = "changed"
				case "shutdown":
					service.stopping = true
				}
				return nil
			})

			if result, failure := service.approve(ctx, input); failure == nil || result.ID != "" {
				t.Fatal("accepted a stale confirmation")
			}
			if service.approvalPending {
				t.Fatal("prompt slot leaked")
			}
		})
	}
}
