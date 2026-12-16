package remotecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// enableLocalWorker promotes an approved connection on the broker computer.
// It never enrolls a machine, installs a service or grants resource access.
func enableLocalWorker(ctx context.Context, root, node string) error {
	if !contract.ValidID(node) {
		return errors.New("enable-local-worker requires the paired --node name")
	}

	client, err := localOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	var nodes []contract.NodeStatus
	if err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil {
		return err
	}

	for _, enrolled := range nodes {
		if enrolled.Node == node && enrolled.Status == "paired" && enrolled.Fingerprint != "" {
			return enablePairedWorker(ctx, root, enrolled)
		}
	}
	return errors.New("approve this computer on the local broker first")
}

func enablePairedWorker(ctx context.Context, root string, enrolled contract.NodeStatus) error {
	unlock, err := remoteio.LockWorker(root)
	if err != nil {
		return err
	}
	defer unlock()

	release, err := remoteio.LockFeatureConfiguration(root)
	if err != nil {
		return err
	}
	defer release()

	path := filepath.Join(root, "worker.json")
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(path, &worker); err != nil {
		return err
	}

	var broker remoteio.BrokerState
	if err := remoteio.ReadPrivate(filepath.Join(root, "broker.json"), &broker); err != nil {
		return err
	}

	identity := remoteidentity.Identity{PublicKey: worker.MachineKey, PrivateKey: worker.MachinePrivateKey}
	enrollment := broker.Nodes[worker.Node]
	if worker.Schema != contract.Version || worker.Node != enrolled.Node || identity.Validate() != nil ||
		remoteidentity.Fingerprint(worker.MachineKey) != enrolled.Fingerprint || worker.GuestGrant != "" ||
		broker.Identity == nil || worker.BrokerKey == "" || worker.BrokerKey != broker.Identity.PublicKey ||
		enrollment.Revoked || enrollment.GuestGrant != "" || enrollment.MachineKey != worker.MachineKey ||
		enrollment.TokenHash != remoteio.Hash(worker.Token) {
		return errors.New("the saved worker does not match the approved local pairing")
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if worker.Features || worker.Delivery != nil || len(worker.Profiles) != 0 {
		return remoteio.ValidateWorkerAuthority(worker)
	}

	// Never reactivate leftover permissions from a previous installation.
	permissions, err := remoteio.LoadFeaturePermissions(root)
	if os.IsNotExist(err) {
		permissions = remoteio.FeaturePermissions{Schema: contract.FeatureVersion}
		if err := remoteio.SaveFeaturePermissions(root, permissions); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if len(permissions.Roots) != 0 || permissions.DockerRead || permissions.TerminalProfile != nil {
		return errors.New("review existing worker permissions before enabling this computer")
	}

	worker.Features = true
	return remoteio.WritePrivate(path, worker)
}
