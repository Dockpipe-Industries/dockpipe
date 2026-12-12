package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/process"
)

// Keep the handoff inside the assignment's heartbeat and worker timeout. Never
// pass this execution through the embedded callback, log or artifact collector.
func executeBindingDelivery(ctx context.Context,
	client *Client,
	root string,
	executable string,
	config contract.WorkerConfig,
	instance string,
	job contract.Job) (result contract.Result) {
	result = contract.Result{
		Status: "failure", ExitCode: -1, StartedAt: time.Now().UTC(),
		OS: runtime.GOOS, Architecture: runtime.GOARCH,
	}
	defer func() {
		result.FinishedAt = time.Now().UTC()
		if errors.Is(context.Cause(ctx), context.Canceled) {
			result.Status = "cancelled"
		}
	}()

	if !bindingWorkerAuthorized(client, config, job) ||
		validateWorkerDeliveryTarget(root, config, instance, job.Submission, job.RequestedBy) != nil {
		result.Log = "Worker has not approved this binding delivery."
		return result
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(config.Delivery.TimeoutSeconds)*time.Second)
	defer cancel()

	bundle, err := fetchDeliveryBundle(runCtx, client, job, config.Delivery)
	if err != nil {
		return result
	}

	command, err := bindingCommand(runCtx, root, executable, instance, job.Submission, bundle, config.Delivery.TimeoutSeconds)
	if err != nil || validateWorkerDeliveryTarget(root, config, instance, job.Submission, job.RequestedBy) != nil {
		result.Log = "Unsupported binding delivery or worker permissions changed."
		return result
	}

	values, err := receiveBindings(runCtx, client, job)
	if err != nil || len(values) == 0 {
		return result
	}
	defer clear(values)

	if validateWorkerDeliveryTarget(root, config, instance, job.Submission, job.RequestedBy) != nil {
		return result
	}
	err = runBindingCommand(command, len(bundle.TerminalArgv) != 0, values)
	if command.ProcessState != nil {
		result.ExitCode = command.ProcessState.ExitCode()
	}
	if err == nil && runCtx.Err() == nil {
		result.Status = "success"
	}
	return result
}

func bindingWorkerAuthorized(client *Client, config contract.WorkerConfig, job contract.Job) bool {
	return job.Validate() == nil && job.BindingGrant != "" && job.Node == config.Node &&
		job.Status == "running" && job.Session != "" && !job.CancelRequested &&
		job.RequestedBy == "" && config.GuestGrant == "" && config.Delivery != nil &&
		client.Identity != nil && client.Identity.PublicKey == config.MachineKey &&
		client.BrokerKey != "" && client.BrokerKey == config.BrokerKey &&
		slices.Contains(config.BindingGrants, job.BindingGrant)
}

// A terminal grant opens exactly one argv in the approved directory, without
// starting a shell session. Workflow authority never substitutes for that grant.
func bindingCommand(ctx context.Context,
	root string,
	executable string,
	instance string,
	submission contract.Submission,
	bundle contract.Bundle,
	timeout int) (*exec.Cmd, error) {
	denied := errors.New("unsupported binding delivery")
	if len(bundle.CLIArguments) != 0 || bundle.TestScript != "" || len(bundle.Artifacts) != 0 ||
		bundle.PackageRuntimeArtifacts || len(bundle.PackageDependencyDigests) != 0 {
		return nil, denied
	}

	if argv := bundle.TerminalArgv; len(argv) != 0 {
		digest, err := bundle.Digest()
		if err != nil || digest != submission.BundleHash || !filepath.IsAbs(argv[0]) || !terminalSupported() {
			return nil, denied
		}

		permissions, err := loadFeaturePermissions(root)
		if err != nil || submission.Target.Generation != Hash(instance+permissionFingerprint(permissions)) {
			return nil, denied
		}
		for _, grant := range permissions.Roots {
			if grant.ID != submission.Root || !grant.Terminal || grant.RestrictedTerminal {
				continue
			}
			if infrastructure.ValidateUnlinkedPath(grant.Path) != nil {
				return nil, denied
			}
			info, err := os.Stat(grant.Path)
			if err != nil || !info.IsDir() {
				return nil, denied
			}

			return workerCommand(ctx, argv[0], argv[1:], contract.Profile{Workdir: grant.Path}), nil
		}
		return nil, denied
	}

	if submission.Root != "" {
		return nil, denied
	}
	profile, err := StageBundle(ctx, root, submission, bundle, timeout)
	if err != nil || profile.StagedPackage {
		return nil, denied
	}

	workflow, err := infrastructure.LoadWorkflow(profile.WorkflowFile)
	if err != nil || !bindingHostWorkflow(workflow) {
		return nil, denied
	}
	if workflow.ForwardSecrets != nil && BindingGrant(submission, *workflow.ForwardSecrets) != submission.BindingGrant {
		return nil, denied
	}

	return workerCommand(ctx, executable, workflowArguments(profile), profile), nil
}

// Only plain host steps can run under this supervisor. Containers and other
// execution delegates have independent environment, logging and lifetime rules.
func bindingHostWorkflow(workflow *domain.Workflow) bool {
	if workflow.Vault != "environment" || len(workflow.Steps) == 0 || workflow.Resolver != "" ||
		workflow.Runtime != "" || workflow.Strategy != "" || !workflow.Workspace.IsEmpty() ||
		len(workflow.Dependencies.Host) != 0 || workflow.Control != nil || workflow.Isolate != "" {
		return false
	}

	for _, steps := range [][]domain.Step{workflow.Steps, workflow.Finally} {
		for _, step := range steps {
			if !step.IsHostStep() || step.UsesPackagedWorkflow() || step.HostBuiltin != "" ||
				step.RuntimeProfileName() != "" || step.CaptureStdout != "" || step.Control != nil {
				return false
			}
		}
	}
	return true
}

// Leave stdout and stderr nil so exec connects both directly to the null device.
// Only a terminal receives environment values directly. The workflow CLI reads
// the existing bounded resolver response on a private pipe at vault merge time.
func runBindingCommand(command *exec.Cmd, terminal bool, values map[string]string) error {
	command.Env = append(command.Env, "DOCKPIPE_OBSERVABILITY=off", "DOCKPIPE_VAULT_INJECT=0")
	if terminal {
		for name, value := range values {
			command.Env = append(command.Env, name+"="+value)
		}
	} else {
		data, err := json.Marshal(secretenv.Response{Schema: secretenv.Schema, Values: values})
		if err != nil || len(data) > secretenv.MaxBytes {
			return errors.New("invalid binding handoff")
		}
		defer clear(data)

		command.Env = append(command.Env, "DOCKPIPE_REMOTE_BINDINGS=stdin")
		command.Stdin = bytes.NewReader(data)
	}
	err := process.Run(command)
	clear(command.Env)
	return err
}
