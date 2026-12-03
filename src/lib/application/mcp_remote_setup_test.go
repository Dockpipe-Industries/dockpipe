//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const mcpRemoteSetupToken = "fixture-remote-setup-token-00000000000"

func TestMCPRemoteSetupAndConnectionGroupsRespectScope(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{remote.Hash("fixture bundle")}}}
	workerRoot := filepath.Join(t.TempDir(), "worker")
	state := startMCPPairedFixture(t, ctx, worker, grants, func(ctx context.Context, config contract.WorkerConfig) error {
		return remote.RunWorkflowWorker(ctx, workerRoot, "", config)
	}, func(broker *remote.BrokerState) {
		enrolled := broker.AccessPolicy.Rules[0].Destination
		fallback := addMCPRemoteSetupNode(t, broker, "private-fallback")
		other := addMCPRemoteSetupNode(t, broker, "private-other")
		broker.Groups = map[string]contract.ConnectionGroup{
			"release": {Name: "release", Members: []contract.ConnectionMember{enrolled, fallback}},
			"private": {Name: "private", Members: []contract.ConnectionMember{fallback, other}},
		}
	})
	base := startMCPRemoteSetupFixture(t, ctx, state)
	sdk := api.NewClient(base, mcpRemoteSetupToken, nil)
	session := connectWorkflowMCP(t, ctx, base, mcpRemoteSetupToken)
	defer session.Close()

	readiness, err := sdk.RemoteSetupStatus(ctx)
	if err != nil || readiness.State != contract.ScopedAccessReady || readiness.OperatorAction != "" {
		t.Fatalf("scoped broker readiness: %+v, %v", readiness, err)
	}
	fromMCP := callWorkflowMCP[struct{ Result contract.SetupReadiness }](t, ctx, session, "dockpipe.remote.setup.status", struct{}{}).Result
	if fromMCP != readiness {
		t.Fatalf("MCP and REST reported different readiness: %+v, %+v", fromMCP, readiness)
	}
	desktop, err := sdk.DesktopSetupStatus(ctx, api.DesktopSetupRequest{Mode: "view"})
	if err != nil || desktop.Broker != readiness || desktop.State != "provider_unavailable" ||
		desktop.OperatorAction != "check_desktop_provider_and_view_grant" || len(desktop.Providers) != 0 {
		t.Fatalf("scoped workflow-only worker appeared as a desktop provider: %+v, %v", desktop, err)
	}
	_, err = sdk.DesktopSetupStatus(ctx, api.DesktopSetupRequest{Mode: "administrator"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	nodes, err := sdk.RemoteNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Node != "fixture-worker" {
		t.Fatalf("unexpected scoped enrolled workers: %+v, %v", nodes, err)
	}
	var groups []contract.ConnectionGroupView
	for {
		groups = callWorkflowMCP[struct {
			Result []contract.ConnectionGroupView
		}](t, ctx, session, "dockpipe.remote.groups.list", struct{}{}).Result
		if len(groups) != 1 || groups[0].Name != "release" ||
			len(groups[0].Members) != 1 || groups[0].Members[0].Node != nodes[0].Node {
			t.Fatalf("group listing exposed an ungranted group or member: %+v", groups)
		}
		if len(groups[0].Online) != 0 {
			break
		}
		waitForMCPFixture(t, ctx)
	}
	restGroups, err := sdk.RemoteConnectionGroups(ctx)
	if err != nil || !reflect.DeepEqual(restGroups, groups) {
		t.Fatalf("MCP and REST returned different groups: %+v, %v", restGroups, err)
	}
	exact, err := sdk.PreviewRemoteConnectionGroup(ctx, contract.GroupPreview{
		GroupSelection: contract.GroupSelection{Group: "release"}, WorkflowDelivery: true,
	})
	if err != nil || exact != groups[0].Online[0] || exact.Fingerprint != nodes[0].Fingerprint {
		t.Fatalf("preview did not resolve the exact granted worker: %+v, %v", exact, err)
	}
	_, err = sdk.PreviewRemoteConnectionGroup(ctx, contract.GroupPreview{
		GroupSelection: contract.GroupSelection{Group: "private"}, WorkflowDelivery: true,
	})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = sdk.PreviewRemoteConnectionGroup(ctx, contract.GroupPreview{})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	broker, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.HTTP.CloseIdleConnections()
	if err := broker.Call(ctx, remote.ScopedSignOutPath, struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	readiness, err = sdk.RemoteSetupStatus(ctx)
	if err != nil || readiness.State != contract.ScopedSessionUnconfirmed || readiness.OperatorAction != "check_broker_and_sign_in" {
		t.Fatalf("remote sign-out was not detected: %+v, %v", readiness, err)
	}
	if err := os.Remove(filepath.Join(state, "scoped-session.json")); err != nil {
		t.Fatal(err)
	}
	readiness, err = sdk.RemoteSetupStatus(ctx)
	if err != nil || readiness.State != contract.ScopedSignInRequired || readiness.OperatorAction != "sign_in" {
		t.Fatalf("missing scoped session was not detected: %+v, %v", readiness, err)
	}
	_, err = sdk.RemoteNodes(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func TestMCPRemoteSetupWithoutRegistrationIsReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	state := t.TempDir()
	base := startMCPRemoteSetupFixture(t, ctx, state)
	unauthorized := api.NewClient(base, "", nil)
	_, err := unauthorized.RemoteSetupStatus(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	sdk := api.NewClient(base, mcpRemoteSetupToken, nil)
	status, err := sdk.RemoteSetupStatus(ctx)
	if err != nil || status.State != contract.ScopedSetupRequired || status.OperatorAction != "configure_scoped_client" {
		t.Fatalf("missing remote setup should return a scoped setup handoff: %+v, %v", status, err)
	}
	_, err = unauthorized.DesktopSetupStatus(ctx, api.DesktopSetupRequest{})
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	desktop, err := sdk.DesktopSetupStatus(ctx, api.DesktopSetupRequest{})
	if err != nil || desktop.State != "scoped_access_required" || desktop.Broker != status ||
		desktop.OperatorAction != status.OperatorAction || len(desktop.Providers) != 0 {
		t.Fatalf("unconfigured desktop should use the scoped setup handoff: %+v, %v", desktop, err)
	}

	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatalf("readiness created files in unconfigured remote state: %v, %v", entries, err)
	}
}

func TestMCPDesktopSetupDoesNotRequirePairedState(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	t.Setenv("DOCKPIPE_MCP_TOKEN", mcpRemoteSetupToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-setup-operator-00000000000000")
	workspace := t.TempDir()
	config := filepath.Join(workspace, "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["desktop"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, mcpRemoteSetupToken, nil)
	status, err := sdk.DesktopSetupStatus(ctx, api.DesktopSetupRequest{})
	if err != nil || status.State != "scoped_access_required" || status.OperatorAction != "configure_scoped_client" {
		t.Fatalf("desktop setup did not report the missing paired configuration: %+v, %v", status, err)
	}
	_, err = sdk.DesktopCatalog(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	local, err := sdk.Validate(ctx, api.ValidateRequest{YAML: "name: local-only\nsteps: [{kind: host, cmd: 'printf ready'}]\n"})
	if err != nil || local.RevisionID == "" {
		t.Fatalf("optional desktop setup prevented standalone workflow validation: %+v, %v", local, err)
	}
}

func startMCPRemoteSetupFixture(t *testing.T, ctx context.Context, state string) string {
	t.Helper()
	t.Setenv("DOCKPIPE_MCP_TOKEN", mcpRemoteSetupToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-setup-operator-00000000000000")
	workspace := t.TempDir()
	config := filepath.Join(workspace, "capabilities.json")
	scopedStateJSON, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"enable":["remote","desktop"],"scoped_remote_state":`+string(scopedStateJSON)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	return base
}

func addMCPRemoteSetupNode(t *testing.T, broker *remote.BrokerState, node string) contract.ConnectionMember {
	t.Helper()
	identity := newMCPWorkerIdentity(t)
	broker.Nodes[node] = remote.Enrollment{MachineKey: identity.PublicKey, TokenHash: remote.Hash(node)}
	return contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)}
}
