package remote

import (
	"encoding/json"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
)

func containerFeatureAllowed(grants []contract.AccessGrant, request contract.FeatureRequest, access string) bool {
	if request.Action == "containers.terminal-recover" {
		return false
	}
	feature := "containers.read"
	if access == "write" {
		feature = "containers.control"
	}

	for _, grant := range grants {
		if grant.Feature != feature {
			continue
		}
		if grant.Scope != "limit" || request.Action == "containers.snapshot" {
			return true
		}

		var input featureContainerRequest
		if decodeFeature(request.Payload, &input) != nil {
			return false
		}
		if access == "read" {
			return input.Kind == "container" && grant.AllowsContainer(input.Object)
		}
		return grant.AllowsContainer(input.Container)
	}
	return false
}

// Filter a copy of the inventory at the operator boundary, including when a
// client checks an already-completed request after its scope has changed.
func (b *Broker) containerFeatureReply(value any, client string) (any, error) {
	operation, ok := value.(contract.FeatureOperation)
	if !ok || client == "" || operation.Request.Action != "containers.snapshot" || operation.Result == nil || operation.Result.Status != "success" {
		return value, nil
	}

	target := operation.Request.Target
	for _, grant := range b.accessGrants(client, target.Node, target.Fingerprint) {
		if grant.Feature != "containers.read" {
			continue
		}
		if grant.Scope != "limit" {
			return value, nil
		}

		var snapshot telemetry.DockerSnapshot
		if operation.Result.Validate() != nil || Decode(operation.Result.Payload, &snapshot) != nil {
			return nil, errAccessDenied
		}
		filtered := telemetry.DockerSnapshot{Available: snapshot.Available, Truncated: snapshot.Truncated}
		filtered.Containers = slices.DeleteFunc(snapshot.Containers, func(container telemetry.DockerContainer) bool {
			return !grant.AllowsContainer(container.ID)
		})
		result := *operation.Result
		var err error
		result.Payload, err = json.Marshal(filtered)
		if err != nil {
			return nil, err
		}
		operation.Result = &result
		return operation, nil
	}
	return nil, errAccessDenied
}
