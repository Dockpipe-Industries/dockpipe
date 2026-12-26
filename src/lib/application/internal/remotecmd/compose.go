package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func composeTarget(catalogs []contract.FeatureCatalog, worker contract.ConnectionMember) (contract.FeatureTarget, error) {
	var target contract.FeatureTarget
	for _, catalog := range catalogs {
		if catalog.Target.Node != worker.Node {
			continue
		}
		if target.Node != "" || catalog.Target.Fingerprint != worker.Fingerprint || !catalog.DockerRead || catalog.Target.Validate() != nil {
			return contract.FeatureTarget{}, errors.New("unverified Compose worker or insufficient inventory grant")
		}
		target = catalog.Target
	}
	return target, target.Validate()
}

// Only the normal container feature channel can authorize inspection and
// control. A paired definition supplies no authority or executable arguments.
func ComposeSnapshot(ctx context.Context, worker contract.ConnectionMember) (telemetry.DockerSnapshot, contract.FeatureTarget, error) {
	var snapshot telemetry.DockerSnapshot
	var target contract.FeatureTarget
	root, err := stateRoot("")
	if err != nil {
		return snapshot, target, err
	}
	client, err := operatorClient(root)
	if err != nil {
		return snapshot, target, err
	}
	defer client.HTTP.CloseIdleConnections()

	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return snapshot, target, err
	}
	target, err = composeTarget(catalogs, worker)
	if err != nil {
		return snapshot, target, err
	}

	request, err := remoteio.NewFeatureRequest(target, "", "containers.snapshot", map[string]string{}, time.Now().Add(featureCommandTimeout))
	if err != nil {
		return snapshot, target, err
	}
	operation, err := awaitFeature(ctx, client, request)
	if err != nil || operation.Status != "success" || operation.Result == nil || json.Unmarshal(operation.Result.Payload, &snapshot) != nil {
		return telemetry.DockerSnapshot{}, target, errors.New("cannot load the Compose worker inventory")
	}
	return snapshot, target, nil
}

func ControlComposeContainer(ctx context.Context, target contract.FeatureTarget, action, id string) error {
	switch action {
	case "start", "stop", "restart":
	default:
		return errors.New("unsupported Compose service action")
	}

	root, err := stateRoot("")
	if err != nil {
		return err
	}
	client, err := operatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	request, err := remoteio.NewFeatureRequest(target, "", "containers."+action, map[string]string{"container": id}, time.Now().Add(featureCommandTimeout))
	if err != nil {
		return err
	}
	operation, err := awaitFeature(ctx, client, request)
	if err != nil || operation.Status != "success" {
		return errors.New("worker did not confirm Compose operation; refresh before retrying")
	}
	return nil
}
