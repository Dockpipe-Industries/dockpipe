package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"dockpipe/src/lib/domain/workflowdocument"
)

func TestRESTWorkflowDocumentAllowsEscapedSourceWithinEditorLimit(t *testing.T) {
	const header = "name: fixture\n# "
	source := header + strings.Repeat("<", workflowdocument.WorkflowDocumentMaxBytes-len(header))
	data, err := json.Marshal(workflowdocument.WorkflowDocumentRequest{Source: source})
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= maxRequestBytes {
		t.Fatal("fixture does not exercise the document-specific wire budget")
	}

	handler := RESTHandler(NewService(t.Context(), "", nil, nil, nil), "127.0.0.1:8080", "caller", "operator", nil)
	response := postRESTFixture(handler, "/api/v1/workflow-documents", data)
	var document workflowdocument.WorkflowDocumentResult
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &document) != nil || document.Source != source {
		t.Fatalf("the editor did not preserve the bounded escaped source: HTTP %d", response.Code)
	}

	data, err = json.Marshal(workflowdocument.WorkflowDocumentRequest{Source: source + "x"})
	if err != nil {
		t.Fatal(err)
	}
	if response := postRESTFixture(handler, "/api/v1/workflow-documents", data); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("document route did not enforce the decoded source limit: HTTP %d", response.Code)
	}
	validDocument := []byte(`{"source":"name: bounded"}`)
	paddedDocument := append(validDocument, bytes.Repeat([]byte(" "), maxWorkflowDocumentRequestBytes-len(validDocument)+1)...)
	if response := postRESTFixture(handler, "/api/v1/workflow-documents", paddedDocument[:maxWorkflowDocumentRequestBytes]); response.Code != http.StatusOK {
		t.Fatalf("document route rejected valid JSON at the wire limit: HTTP %d", response.Code)
	}
	if response := postRESTFixture(handler, "/api/v1/workflow-documents", paddedDocument); response.Code != http.StatusBadRequest {
		t.Fatalf("document route did not enforce the wire limit: HTTP %d", response.Code)
	}
}

func TestRESTCapabilityRegistrationRequiresAnObjectSchema(t *testing.T) {
	registry := make(Capabilities)
	if err := Register(registry, "array", "", func(_ context.Context, input []string) ([]string, error) {
		return input, nil
	}); err == nil {
		t.Fatal("registered a capability with an input shape its route does not accept")
	}
	if _, found := registry["array"]; found {
		t.Fatal("published the rejected capability in discovery")
	}

	type input struct {
		Message string `json:"message"`
	}
	if err := Register(registry, "echo", "", func(_ context.Context, value input) (input, error) {
		return value, nil
	}); err != nil {
		t.Fatal(err)
	}
	handler := RESTHandler(NewService(t.Context(), "", nil, nil, nil), "127.0.0.1:8080", "caller", "operator", registry)
	path := "/api/v1/capabilities/echo"
	for _, data := range []string{`null`, `["one"]`, `{"message":"one"} {}`, `{"unrecognized":true}`} {
		if response := postRESTFixture(handler, path, []byte(data)); response.Code != http.StatusBadRequest {
			t.Fatalf("capability accepted invalid arguments %s: HTTP %d", data, response.Code)
		}
	}
	if response := postRESTFixture(handler, path, []byte(`{"message":"one"}`)); response.Code != http.StatusOK {
		t.Fatalf("registered capability rejected an object: HTTP %d", response.Code)
	}
}

var routeParameters = regexp.MustCompile(`\{[^/{}]+\}`)

type registeredRoutes map[string]bool

func (routes registeredRoutes) Handle(pattern string, _ http.Handler) {
	routes[routeParameters.ReplaceAllString(strings.Replace(pattern, " /api/v1/", " /", 1), "{}")] = true
}

func TestDirectRouteInventoryCoversRouter(t *testing.T) {
	service := NewService(t.Context(), "", nil, nil, nil)
	service.commandRevisionsEnabled = true
	service.environmentAppliesEnabled = true
	registered := registeredRoutes{}
	registerRESTRoutes(registered, service, "caller", "operator", nil)

	data, err := os.ReadFile("../../../../../docs/runtime/mcp-parity.md")
	if err != nil {
		t.Fatal(err)
	}

	markdown := strings.ReplaceAll(string(data), "\r\n", "\n")
	t.Run("LF", func(t *testing.T) {
		assertDirectRouteInventory(t, registered, markdown)
	})
	t.Run("CRLF", func(t *testing.T) {
		assertDirectRouteInventory(t, registered, strings.ReplaceAll(markdown, "\n", "\r\n"))
	})
}

func assertDirectRouteInventory(t *testing.T, registered registeredRoutes, markdown string) {
	t.Helper()

	markdown = strings.ReplaceAll(markdown, "\r\n", "\n")
	_, inventory, found := strings.Cut(markdown, "\n## Exposed routes\n")
	if !found {
		t.Fatal("missing exposed routes inventory")
	}
	inventory, _, _ = strings.Cut(inventory, "\n## ")
	documented := registeredRoutes{}
	directRow := regexp.MustCompile("(?m)^\\| [^|]+ \\| `([A-Z]+ /[^`]+)` \\|")
	for _, match := range directRow.FindAllStringSubmatch(inventory, -1) {
		documented[routeParameters.ReplaceAllString(match[1], "{}")] = true
	}

	for route := range registered {
		if !documented[route] {
			t.Errorf("router method/path missing from exposed routes inventory: %s", route)
		}
	}
	for route := range documented {
		if !registered[route] {
			t.Errorf("documented method/path missing from the router: %s", route)
		}
	}
}

func postRESTFixture(handler http.Handler, path string, data []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, bytes.NewReader(data))
	request.Header.Set("Authorization", "Bearer caller")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
