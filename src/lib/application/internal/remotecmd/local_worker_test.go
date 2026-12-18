package remotecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestEnablePairedWorker(t *testing.T) {
	for _, scenario := range []string{"approved", "cancelled", "revoked", "other broker", "other worker", "previous grants"} {
		t.Run(scenario, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "private")
			if err := remoteio.PrivateDirectory(root); err != nil {
				t.Fatal(err)
			}
			broker, err := remoteidentity.New()
			if err != nil {
				t.Fatal(err)
			}
			machine, err := remoteidentity.New()
			if err != nil {
				t.Fatal(err)
			}
			token, err := remoteio.Secret()
			if err != nil {
				t.Fatal(err)
			}

			worker := contract.WorkerConfig{
				Schema: contract.Version, Endpoint: "https://example.invalid", Node: "local",
				Token: token, MachineKey: machine.PublicKey, MachinePrivateKey: machine.PrivateKey,
				BrokerKey: broker.PublicKey,
			}
			state := remoteio.BrokerState{Identity: &broker, Nodes: map[string]remoteio.Enrollment{
				worker.Node: {MachineKey: worker.MachineKey, TokenHash: remoteio.Hash(token), Revoked: scenario == "revoked"},
			}}
			enrolled := contract.NodeStatus{Node: worker.Node, Status: "paired", Fingerprint: remoteidentity.Fingerprint(worker.MachineKey)}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			switch scenario {
			case "cancelled":
				cancel()
			case "other broker":
				worker.BrokerKey = machine.PublicKey
			case "other worker":
				enrolled.Fingerprint = remoteidentity.Fingerprint(broker.PublicKey)
			case "previous grants":
				if err := remoteio.SaveFeaturePermissions(root, remoteio.FeaturePermissions{Schema: contract.FeatureVersion, DockerRead: true}); err != nil {
					t.Fatal(err)
				}
			}

			path := filepath.Join(root, "worker.json")
			if err := remoteio.WritePrivate(path, worker); err != nil {
				t.Fatal(err)
			}
			if err := remoteio.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
				t.Fatal(err)
			}

			err = enablePairedWorker(ctx, root, enrolled)
			approved := scenario == "approved"
			if (err == nil) != approved || (scenario == "cancelled" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("unexpected result: %v", err)
			}
			var saved contract.WorkerConfig
			if err := remoteio.ReadPrivate(path, &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Features != approved || saved.Token != token || saved.Delivery != nil || saved.MachineKey != machine.PublicKey {
				t.Fatal("unexpected change to worker authority or identity")
			}

			permissions, err := remoteio.LoadFeaturePermissions(root)
			if !approved && scenario != "previous grants" {
				if !os.IsNotExist(err) {
					t.Fatal("unexpected permission file")
				}
				return
			}
			if err != nil || len(permissions.Roots) != 0 || permissions.DockerRead != (scenario == "previous grants") {
				t.Fatalf("unexpected permissions: %v", err)
			}
		})
	}
}
