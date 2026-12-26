package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/model/managedenvironment"
)

// A worker approves one logical service and trusted project sources. Runtime
// container IDs and resolved values change during normal reconciliation.
func ComposeReview(ctx context.Context, definition managedenvironment.Definition, service, approval string) (string, map[string]string, error) {
	project := definition.Compose
	if project == nil || project.Worker != nil || !managedenvironment.ValidName(service) {
		return "", nil, errors.New("review requires a worker-local Compose service")
	}
	scope := struct {
		Definition managedenvironment.Definition
		Service    string
		Sources    []forwardingSource
		Provider   string
	}{Definition: definition, Service: service}

	for _, path := range project.Files {
		source, err := inspectForwardingSource(path)
		if err != nil || source.Path != path {
			return "", nil, errors.New("review requires canonical regular Compose files within the source limit")
		}
		scope.Sources = append(scope.Sources, source)
	}

	var plan *forwardingPlan
	if project.Secrets != nil {
		var err error
		plan, err = projectBindingPlan(filepath.Dir(project.Files[0]), project.Secrets)
		if err != nil {
			return "", nil, errors.New("cannot select Compose bindings")
		}
		scope.Provider, err = plan.scope(contract.Submission{})
		if err != nil {
			return "", nil, err
		}
	}

	encoded, err := json.Marshal(scope)
	if err != nil {
		return "", nil, err
	}
	digest := remoteio.Hash("dockpipe-compose-review/v1\x00" + string(encoded))
	if approval == "" {
		return digest, nil, nil
	}
	if digest != approval {
		return "", nil, errors.New("the Compose scope changed; review the service again")
	}
	if plan == nil {
		return digest, nil, nil
	}

	values, err := plan.resolve(ctx, contract.Submission{}, scope.Provider)
	if err != nil {
		return "", nil, errors.New("cannot resolve Compose bindings; check local provider approval")
	}
	return digest, values, nil
}

func SubmitComposeProfile(ctx context.Context, target contract.FeatureTarget, profile, jobID string, arguments []string) error {
	request := contract.Submission{
		Node: target.Node, Target: target, Profile: profile, ID: jobID,
		ProfileArgvSHA256: contract.InstalledCLIArgumentsDigest(arguments),
	}
	if err := request.Validate(); err != nil {
		return err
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

	var job contract.Job
	if err := client.Call(ctx, "/v1/submit", request, &job); err != nil || job.Submission != request {
		return errors.New("worker submission unconfirmed; inspect the job ID before retrying")
	}
	return nil
}
