//go:build linux

package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTEnvironmentAccessPreviewMatchesCLI(t *testing.T) {
	const token = "fixture-environment-access-0000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-access-operator-00000000000000")
	workspace := t.TempDir()
	ref := api.EnvironmentReference{Path: "fleet.yaml"}
	path := filepath.Join(workspace, ref.Path)
	clientKey := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	tokenHash := strings.Repeat("c", 64)
	policy := fmt.Appendf(nil, `# Operator policy
schema: dockpipe.environment/v1
kind: access-policy
name: fleet # reviewed name
access:
  - source: {node: workstation, fingerprint: %s}
    destination: {node: windows, fingerprint: %s}
    client_key: %s
    client_token_hash: %s
    grants:
      - feature: files.read
        roots: [documents]
`, strings.Repeat("a", 64), strings.Repeat("b", 64), clientKey, tokenHash)
	writeAccessMatrixTestFile(t, path, policy)

	config := filepath.Join(t.TempDir(), "capabilities.json")
	writeAccessMatrixTestFile(t, config, []byte(`{"enable":["environments.access.preview"]}`))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	client := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)

	raw := callWorkflowCapability[json.RawMessage](t, ctx, session, "dockpipe.environment.access.inspect", ref)
	for _, private := range []string{"client_key", "client_token_hash", clientKey, tokenHash} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatalf("Access Matrix inspection leaked %q", private)
		}
	}
	var matrix api.EnvironmentAccessMatrix
	if err := json.Unmarshal(raw, &matrix); err != nil {
		t.Fatal(err)
	}
	restMatrix, err := client.InspectEnvironmentAccess(ctx, ref)
	if err != nil || !reflect.DeepEqual(restMatrix, matrix) || matrix.Name != "fleet" || len(matrix.Rules) != 1 {
		t.Fatalf("unexpected Access Matrix across raw and typed REST: %+v / %+v, %v", matrix, restMatrix, err)
	}

	grants := []remote.AccessGrant{{Feature: "files.read", Roots: []string{"new-root"}}}
	legacy := inspectAccessMatrixForTest(t, path)
	if matrix.SHA256 != legacy.Digest {
		t.Fatalf("inspection disagreed with the CLI digest: %s / %s", matrix.SHA256, legacy.Digest)
	}
	legacy.Rules[0].Grants = grants
	legacyEdit, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	editPath := filepath.Join(t.TempDir(), "edit.json")
	writeAccessMatrixTestFile(t, editPath, legacyEdit)
	var rendered bytes.Buffer
	args := []string{"--file", path, "--expected-sha256", legacy.Digest, "--edit-file", editPath}
	if err := editEnvironmentAccessMatrix(args, &rendered); err != nil {
		t.Fatal(err)
	}

	input := api.EnvironmentAccessPreviewRequest{
		Reference: ref,
		SHA256:    matrix.SHA256,
		Edits:     []api.EnvironmentAccessGrantEdit{{Index: 0, Grants: grants}},
	}
	capabilityPreview := callWorkflowCapability[api.EnvironmentAccessPreview](t, ctx, session, "dockpipe.environment.access.preview", input)
	restPreview, err := client.PreviewEnvironmentAccess(ctx, input)
	if err != nil || !reflect.DeepEqual(restPreview, capabilityPreview) || capabilityPreview.OriginalSHA256 != matrix.SHA256 ||
		capabilityPreview.Proposed.SHA256 != fmt.Sprintf("%x", sha256.Sum256(rendered.Bytes())) ||
		len(capabilityPreview.Proposed.Rules) != 1 || !reflect.DeepEqual(capabilityPreview.Proposed.Rules[0].Grants, grants) {
		t.Fatalf("preview disagreed across CLI, raw and typed REST: %+v / %+v, %v", capabilityPreview, restPreview, err)
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, policy) {
		t.Fatalf("preview changed the saved access policy: %v", err)
	}

	for _, edit := range []map[string]any{{"grants": grants}, {"index": nil, "grants": grants}} {
		data, err := json.Marshal(map[string]any{"reference": ref, "sha256": matrix.SHA256, "edits": []map[string]any{edit}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.Invoke(ctx, "dockpipe.environment.access.preview", data)
		requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	}

	duplicate := input
	duplicate.Edits = []api.EnvironmentAccessGrantEdit{input.Edits[0], input.Edits[0]}
	_, err = client.PreviewEnvironmentAccess(ctx, duplicate)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	writeAccessMatrixTestFile(t, path, append(policy, '\n'))
	_, err = client.PreviewEnvironmentAccess(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
}
