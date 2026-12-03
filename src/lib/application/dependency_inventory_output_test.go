//go:build linux

package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/dependency"
	"dockpipe/src/lib/infrastructure"
	lifecycleio "dockpipe/src/lib/infrastructure/dependencylifecycle"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestDependencyInventoryWritesFullPrivateReport(t *testing.T) {
	cli := os.Getenv("DOCKPIPE_TEST_CLI")
	if cli == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to the built DockPipe executable")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", filepath.Join(root, "global"))
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", filepath.Join(root, "system"))
	writeMCPPackageWorkflowFile(t, root, "dockpipe.config.json", `{"schema":1,"compile":{"workflows":["authoring"]}}`)
	writeMCPPackageWorkflowFile(t, root, "authoring/fixture.provider/package.yml",
		"schema: 1\nkind: resolver\nname: fixture.provider\nversion: 1.0.0\n")
	writeMCPPackageWorkflowFile(t, root, "authoring/fixture.provider/profile",
		"DOCKPIPE_DEPENDENCY_LIFECYCLE_PROTOCOL="+dependency.InventorySchema+"\nDOCKPIPE_DEPENDENCY_LIFECYCLE_WORKFLOW=inspect.yml\n")
	writeMCPPackageWorkflowFile(t, root, "authoring/fixture.provider/inspect.yml", `name: inventory-fixture
steps:
  - kind: host
    cmd: |
      cp "$DOCKPIPE_WORKDIR/fixture-inventory.json" "$DOCKPIPE_DEPENDENCY_OUTPUT"
      chmod 600 "$DOCKPIPE_DEPENDENCY_OUTPUT"
      touch "$DOCKPIPE_WORKDIR/provider-executed"
`)

	inventory := dependency.Inventory{
		Schema: dependency.InventorySchema, Provider: dependency.ProviderIdentity{ID: "fixture.provider", Version: "1.0.0"},
		Machine: "local", ObservedAt: time.Now().UTC().Truncate(time.Second),
		Observations: []dependency.Observation{},
	}
	for range 10 {
		inventory.Gaps = append(inventory.Gaps, strings.Repeat("fixture data ", 100))
	}
	encoded, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	writeMCPPackageWorkflowFile(t, root, "fixture-inventory.json", string(encoded))

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	path := filepath.Join(root, "reports", "inventory.json")
	arguments := []string{"dependency", "inventory", "--resolver", "fixture.provider", "--workdir", root}
	writeReport := append(append([]string(nil), arguments...), "--report-output", path)
	command := exec.CommandContext(ctx, cli, writeReport...)
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	output, err := command.Output()
	if err != nil {
		t.Fatalf("publish native inventory: %v, %s", err, diagnostics.String())
	}
	var published lifecycleio.PublishedInventory
	if err := json.Unmarshal(output, &published); err != nil {
		t.Fatalf("invalid report receipt: %s, %v", output, err)
	}
	if err := infrastructure.ValidatePrivatePath(path, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	if len(output) >= 1024 || len(raw) <= 8<<10 || published.Path != path ||
		published.Bytes != len(raw) || published.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("report publication did not retain the complete report: %+v, file length %d", published, len(raw))
	}
	report, err := lifecycleio.ReadInventory(path)
	if err != nil || !reflect.DeepEqual(inventory, report) {
		t.Fatalf("private report differs from provider evidence: %v", err)
	}

	marker := filepath.Join(root, "provider-executed")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(ctx, cli, writeReport...).CombinedOutput(); err == nil {
		t.Fatalf("native CLI replaced an existing report: %s", output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("provider ran despite an occupied report path: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, raw) {
		t.Fatalf("publication conflict changed the existing report: %v", err)
	}

	stdout, err := exec.CommandContext(ctx, cli, arguments...).Output()
	var legacy dependency.Inventory
	if err != nil || json.Unmarshal(stdout, &legacy) != nil || !reflect.DeepEqual(inventory, legacy) {
		t.Fatalf("default inventory stdout changed: %v", err)
	}

	verifyApprovedInventoryReport(t, ctx, cli, root, arguments[1:], raw)
}

func verifyApprovedInventoryReport(t *testing.T, ctx context.Context, cli, root string, arguments []string, expected []byte) {
	t.Helper()
	const callerToken = "fixture-inventory-caller-0000000000"
	const operatorToken = "fixture-inventory-operator-00000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	writeMCPPackageWorkflowFile(t, root, "capabilities.json", `{"enable":["files.read"]}`)
	address, _ := runMCPFixtureCLI(t, ctx, cli, root, filepath.Join(t.TempDir(), "run-state"), "--allow-cli-invocations")
	first := connectWorkflowMCP(t, ctx, address, callerToken)
	defer first.Close()

	const relative = "reports/approved.json"
	destination := filepath.Join(root, filepath.FromSlash(relative))
	argv := append([]string{"dependency"}, arguments...)
	argv = append(argv, "--report-output", destination)
	review := callWorkflowMCP[api.Validation](t, ctx, first, "dockpipe.cli.prepare", api.CommandRequest{Arguments: argv})
	if review.RevisionID == "" {
		t.Fatalf("did not prepare approved inventory: %+v", review)
	}

	caller := api.NewClient(address, callerToken, nil)
	request := api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "inventory-report"}
	_, err := caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	operator := api.NewClient(address, operatorToken, nil)
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID
	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.cli.run", request)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := api.NewClient(address, callerToken, nil)
	completed := waitMCPRun(t, ctx, second, run.ID)
	if completed.Status != "succeeded" || completed.Truncated {
		t.Fatalf("approved inventory did not return its bounded receipt: %+v", completed)
	}
	var receipt lifecycleio.PublishedInventory
	for _, line := range strings.Split(completed.Output, "\n") {
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &receipt) == nil && receipt.Path == destination {
			break
		}
	}
	restored, err := second.DownloadWorkspaceFile(ctx, relative)
	if err != nil || !bytes.Equal(restored, expected) {
		t.Fatalf("second client could not retrieve the full approved report: bytes %d, %v", len(restored), err)
	}
	digest := sha256.Sum256(restored)
	if receipt.Path != destination || receipt.Bytes != len(restored) || receipt.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("approved inventory receipt did not identify the downloaded bytes: %+v", receipt)
	}
	job, err := second.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.ID != run.ID || job.Target.Fingerprint == "" {
		t.Fatalf("approved inventory was missing from the task monitor: %+v, %v", job, err)
	}
}
