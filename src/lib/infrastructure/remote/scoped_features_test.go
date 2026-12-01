package remote

import (
	"context"
	"errors"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
)

func exerciseScopedProtocols(t *testing.T, broker *Broker, owner, client, worker *Client, features contract.FeatureCatalog) {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(broker.CloseNetworkRelays)
	t.Cleanup(broker.CloseDesktopRelays)

	network := contract.NetworkCatalog{Schema: contract.NetworkVersion, Target: features.Target, Enabled: true}
	if err := worker.Call(ctx, "/v1/network-worker", network, nil); err != nil {
		t.Fatal(err)
	}
	web := contract.NetworkConnect{Schema: contract.NetworkVersion, Target: features.Target, Address: "example.test:443"}
	var ticket contract.NetworkTicket
	if err := client.Call(ctx, "/v1/network-connect", web, &ticket); err != nil {
		t.Fatalf("approved browser endpoint denied: %v", err)
	}
	if connection, err := owner.attachNetwork(ctx, ticket); err == nil {
		_ = connection.CloseNow()
		t.Fatal("admin bearer attached to a scoped Browser ticket")
	}
	if connection, err := client.attachNetwork(ctx, ticket); err == nil {
		_ = connection.CloseNow()
		t.Fatal("scoped Browser ticket was replayable after a failed attach")
	}
	web.Address = "example.test:8443"
	if err := client.Call(ctx, "/v1/network-connect", web, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("ungranted browser port was not denied: %v", err)
	}

	desktop := contract.DesktopCatalog{
		Schema: contract.DesktopVersion, Target: features.Target, View: true, Input: true,
		Provider: contract.DesktopProvider{ID: "fixture", Version: "1.0.0", Artifact: Hash("fixture-desktop")},
	}
	var desktopExchange contract.DesktopExchangeResult
	if err := worker.Call(ctx, "/v1/desktop-worker", contract.DesktopExchange{
		Schema: contract.DesktopVersion, Catalog: desktop,
	}, &desktopExchange); err != nil {
		t.Fatalf("publishing desktop discovery: %v", err)
	}
	desktop.Epoch = desktopExchange.Epoch
	catalogUpdate := desktop
	catalogUpdate.Epoch = ""
	if _, err := worker.ExchangeDesktop(ctx, contract.DesktopExchange{
		Schema: contract.DesktopVersion, Epoch: desktop.Epoch, Catalog: catalogUpdate,
	}); err != nil {
		t.Fatalf("publishing desktop catalog in broker epoch: %v", err)
	}
	discovered, err := client.DesktopCatalog(ctx)
	if err != nil || len(discovered) != 1 || discovered[0].Input {
		t.Fatalf("view-only desktop discovery exposed control: %+v %v", discovered, err)
	}
	open := desktopIntent(t, desktop)
	if _, err := client.OpenDesktop(ctx, open); !errors.Is(err, errAccessDenied) {
		t.Fatalf("desktop control not denied for view-only client: %v", err)
	}
	open.Mode = "view"
	open.ID, _ = open.Digest()
	if view, err := client.OpenDesktop(ctx, open); err != nil || view.LeaseMillis <= 0 {
		t.Fatalf("permitted desktop view not admitted: %+v %v", view, err)
	}

	features.DockerRead, features.DockerExec = true, true
	if err := worker.Call(ctx, "/v1/features-next", features, nil); err != nil {
		t.Fatal(err)
	}
	var terminalExchange contract.TerminalExchangeResult
	if err := worker.Call(ctx, "/v1/terminal-worker", contract.TerminalExchange{
		Schema: contract.TerminalVersion, Catalog: features,
	}, &terminalExchange); err != nil {
		t.Fatalf("publishing terminal discovery: %v", err)
	}
	if err := worker.Call(ctx, "/v1/terminal-worker", contract.TerminalExchange{
		Schema: contract.TerminalVersion, Epoch: terminalExchange.Epoch, Catalog: features,
	}, nil); err != nil {
		t.Fatalf("publishing terminal catalog in broker epoch: %v", err)
	}
	features.TerminalEpoch = terminalExchange.Epoch
	terminal := contract.TerminalOpen{Schema: contract.TerminalVersion, Target: features.Target,
		Epoch: features.TerminalEpoch, Root: "project", Nonce: Hash("scoped-terminal"),
		Deadline: time.Now().Add(time.Minute), Columns: 80, Rows: 24}
	terminal.ID, _ = terminal.Digest()
	if _, err := client.OpenTerminal(ctx, terminal); !errors.Is(err, errAccessDenied) {
		t.Fatalf("host shell not denied for a container-only client: %v", err)
	}
	terminal.Root, terminal.Shell = "", "/bin/sh"
	terminal.Container = Hash("unapproved-container")
	terminal.ID, _ = terminal.Digest()
	if _, err := client.OpenTerminal(ctx, terminal); !errors.Is(err, errAccessDenied) {
		t.Fatalf("unapproved container shell not denied: %v", err)
	}
	terminal.Container = Hash("approved-container")
	terminal.ID, _ = terminal.Digest()
	if view, err := client.OpenTerminal(ctx, terminal); err != nil || view.State != "queued" {
		t.Fatalf("permitted container shell not admitted: %+v %v", view, err)
	}
	// Restore the original worker feature inventory for the workflow checks.
	features.DockerRead, features.DockerExec, features.TerminalEpoch = false, false, ""
	if err := worker.Call(ctx, "/v1/features-next", features, nil); err != nil {
		t.Fatal(err)
	}

	sample := MachineSnapshot{Schema: MonitoringSchema, Node: features.Target.Node, State: "live",
		Execution: &telemetry.Snapshot{Schema: telemetry.Schema}, Docker: &telemetry.DockerSnapshot{}}
	if err := worker.Call(ctx, "/v1/monitor-publish", sample, nil); err != nil {
		t.Fatal(err)
	}
	var visible MachineSnapshot
	if err := client.Call(ctx, "/v1/observe", map[string]string{"node": features.Target.Node}, &visible); err != nil ||
		visible.Execution == nil || visible.Docker != nil {
		t.Fatalf("monitoring scope not enforced: %+v %v", visible, err)
	}

	request := MonitoringRequest{Node: features.Target.Node, Fingerprint: features.Target.Fingerprint}
	visible = MachineSnapshot{}
	if err := client.Call(ctx, "/v1/observe", request, &visible); err != nil || visible.Execution == nil || visible.Docker != nil {
		t.Fatalf("pinned monitoring did not preserve scope: %+v %v", visible, err)
	}

	request.Fingerprint = Hash("a different worker")
	visible = MachineSnapshot{}
	if err := client.Call(ctx, "/v1/observe", request, &visible); !errors.Is(err, errAccessDenied) || visible.Execution != nil || visible.Docker != nil {
		t.Fatalf("pinned monitoring accepted another worker identity: %+v %v", visible, err)
	}
}
