package application

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/model/managedenvironment"
)

const environmentUsage = `Usage:
  dockpipe environment generate --kind compose --name NAME --project PROJECT --compose-file ABSOLUTE_PATH... [--node NODE --fingerprint HASH] [--file PATH | --personal]
  dockpipe environment generate --name NAME --kind vm|container --workflow NAME [--package NAME] [--storage-profile NAME] [--file PATH | --personal]
  dockpipe environment create   --name NAME --kind vm|container --workflow NAME [--package NAME] [--storage-profile NAME] [--file PATH] [--workdir DIR] [-- WORKFLOW_ARGS...]
  dockpipe environment generate --name NAME --kind container (--image IMAGE | --preset PRESET) [CONTAINER_OPTIONS] [--file PATH | --personal]
  dockpipe environment create   --name NAME --kind container (--image IMAGE | --preset PRESET) [CONTAINER_OPTIONS] [--file PATH]
  dockpipe environment generate --name NAME --kind vm --preset PRESET [VM_OPTIONS] [--file PATH | --personal]
  dockpipe environment create   --name NAME --kind vm --preset PRESET --installer-iso PATH [VM_OPTIONS] [--file PATH]
  dockpipe environment presets [--kind vm|container]
  dockpipe environment apply    (--file PATH | --name NAME) [--workdir DIR] [-- WORKFLOW_ARGS...]
  dockpipe environment apply    (--file PATH | --name NAME) [--approve PREVIEW_DIGEST]
  dockpipe environment show     (--file PATH | --name NAME)
  dockpipe environment reconcile (--name NAME | --file PATH) --service SERVICE [--container-id ID] [--approve DIGEST] [--profile PROFILE --job-id ID]
  dockpipe environment start|stop|restart (--name NAME | --file PATH) --container-id FULL_ID
  dockpipe environment status   (--file PATH | --name NAME)
  dockpipe environment administrator-input --file PATH [--rule INDEX --expected-sha256 HASH --setting allow|deny]
` + environmentAccessMatrixUsage + `
  dockpipe environment definitions [--observe] [--file PATH]...

Container options:
  --startup image|keep-running  --network bridge|none  --security standard|restricted
  --restart no|unless-stopped   --user image|non-root  --read-only
  --host-port PORT --container-port PORT             --data-path /CONTAINER/PATH

VM options:
  --os OS                     Use the operating system’s defaults in place of --preset.
  --cpus COUNT --memory-gib GIB --disk-gib GIB
  --installer-iso PATH        Required for a new disk on apply.
  --vm-resolver NAME          Select an installed VM resolver if several are available.
`

func cmdEnvironment(args []string, baseEnviron []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(environmentUsage)
		return nil
	}

	command := args[0]
	if command == "definitions" {
		return cmdEnvironmentDefinitions(args[1:])
	}
	if command == "record-runtime" {
		return recordEnvironmentRuntime(args[1:], baseEnviron)
	}
	if command == "presets" {
		return printEnvironmentPresets(args[1:])
	}
	if command == "administrator-input" {
		return editEnvironmentAdministratorInput(args[1:], os.Stdout)
	}
	if command == "access-matrix" {
		return editEnvironmentAccessMatrix(args[1:], os.Stdout)
	}

	options, workflowArgs := args[1:], []string(nil)
	if separator := slices.Index(options, "--"); separator >= 0 {
		workflowArgs = options[separator+1:]
		options = options[:separator]
	}
	flags := flag.NewFlagSet("environment "+command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() { fmt.Print(environmentUsage) }
	file := flags.String("file", "", "Environment definition path")
	name := flags.String("name", "", "Environment name")
	var definition managedenvironment.Definition
	var kind string
	var project managedenvironment.ComposeProject
	var worker remote.ConnectionMember
	var personal bool
	var printPath bool
	var workdir string
	var approval string
	var containerID, service, profile, jobID string
	var definitionRoot string
	var expectedDefinition string
	var reviewedWorkflow string
	var expectedWorkflow string
	var storageProfile string
	var workflow managedenvironment.Workflow
	var container managedenvironment.Container
	var vm managedenvironment.VM
	var presetName string
	var hostPort, containerPort uint
	switch command {
	case "generate", "create":
		flags.StringVar(&project.Project, "project", "", "Existing Compose project")
		flags.StringVar(&worker.Node, "node", "", "Paired worker")
		flags.StringVar(&worker.Fingerprint, "fingerprint", "", "Paired fingerprint")
		flags.Func("compose-file", "Ordered Compose file", func(value string) error {
			project.Files = append(project.Files, value)
			return nil
		})
		flags.StringVar(&kind, "kind", "", "Environment kind")
		flags.StringVar(&workflow.Workflow, "workflow", "", "Provisioning workflow")
		flags.StringVar(&workflow.Package, "package", "", "Optional workflow package")
		flags.StringVar(&storageProfile, "storage-profile", "", "Private host storage profile name")
		flags.StringVar(&container.Image, "image", "", "Docker image")
		flags.StringVar(&presetName, "preset", "", "Environment preset name")
		flags.StringVar(&container.Startup, "startup", "", "Container startup")
		flags.StringVar(&container.Network, "network", "", "Container networking")
		flags.StringVar(&container.Security, "security", "", "Container security profile")
		flags.StringVar(&container.Restart, "restart", "", "Container restart policy")
		flags.StringVar(&container.User, "user", "", "Container user")
		flags.BoolVar(&container.ReadOnly, "read-only", false, "Read-only container filesystem")
		flags.UintVar(&hostPort, "host-port", 0, "Port bound to this computer")
		flags.UintVar(&containerPort, "container-port", 0, "Port inside the container")
		flags.StringVar(&container.DataPath, "data-path", "", "Container directory for persistent storage")
		flags.StringVar(&vm.OS, "os", "", "VM operating system")
		flags.UintVar(&vm.CPUs, "cpus", 0, "VM logical CPUs")
		flags.UintVar(&vm.MemoryGiB, "memory-gib", 0, "VM memory in GiB")
		flags.UintVar(&vm.DiskGiB, "disk-gib", 0, "New VM disk size in GiB")
		flags.StringVar(&vm.InstallerISO, "installer-iso", "", "VM installer ISO")
		flags.StringVar(&vm.Resolver, "vm-resolver", "", "Installed VM resolver")
	case "reconcile", "apply", "show", "status", "start", "stop", "restart":
	default:
		return fmt.Errorf("unknown environment command %q", command)
	}
	if command == "reconcile" || command == "start" || command == "stop" || command == "restart" {
		flags.StringVar(&containerID, "container-id", "", "Reviewed Compose container ID")
	}
	if command == "reconcile" {
		flags.StringVar(&service, "service", "", "One existing Compose service")
		flags.StringVar(&approval, "approve", "", "Reviewed Compose scope")
		flags.StringVar(&profile, "profile", "", "Installed worker CLI profile")
		flags.StringVar(&jobID, "job-id", "", "Unique remote job identity")
	}
	if command == "generate" {
		flags.BoolVar(&personal, "personal", false, "Save in the Dockpipe user scope")
		flags.BoolVar(&printPath, "print-path", false, "Print the absolute saved definition path")
	}
	if command == "apply" {
		flags.StringVar(&approval, "approve", "", "Apply the exact reviewed broker access policy")
		flags.StringVar(&definitionRoot, "definition-root", "", "Root of a reviewed environment definition")
		flags.StringVar(&expectedDefinition, "expected-definition-sha256", "", "Require the exact reviewed environment YAML bytes")
		flags.StringVar(&reviewedWorkflow, "reviewed-workflow", "", "Require the reviewed provisioning workflow locator")
		flags.StringVar(&expectedWorkflow, "expected-workflow-sha256", "", "Require the reviewed provisioning source digest")
	}
	if command == "create" || command == "apply" {
		flags.StringVar(&workdir, "workdir", "", "Provisioning workflow working directory")
	} else if len(workflowArgs) != 0 {
		return errors.New("workflow arguments require environment create or apply")
	}
	if err := flags.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected environment argument %q", flags.Arg(0))
	}

	path := *file
	switch command {
	case "generate", "create":
		input := managedenvironment.GenerateRequest{Name: *name, Kind: kind, Preset: presetName, StorageProfile: storageProfile}
		if workflow != (managedenvironment.Workflow{}) {
			input.Provision = &workflow
		}
		if hostPort > 65535 || containerPort > 65535 {
			return errors.New("container ports must be between 1 and 65535")
		}
		provided := make(map[string]bool)
		flags.Visit(func(current *flag.Flag) {
			provided[current.Name] = true
		})
		if kind == "compose" || provided["project"] || provided["compose-file"] || provided["node"] || provided["fingerprint"] {
			if command != "generate" || kind != "compose" {
				return errors.New("compose settings require environment generate --kind compose")
			}
			for option := range provided {
				switch option {
				case "kind", "name", "project", "compose-file", "node", "fingerprint", "file", "personal", "print-path":
				default:
					return errors.New("unexpected option for compose")
				}
			}
			if provided["node"] || provided["fingerprint"] {
				project.Worker = &worker
			}
			input.Compose = &project
		}
		if provided["host-port"] || provided["container-port"] {
			container.Publish = &managedenvironment.LocalPort{Host: uint16(hostPort), Container: uint16(containerPort)}
		}
		if container != (managedenvironment.Container{}) {
			input.Container = &container
		}
		if vm != (managedenvironment.VM{}) || kind == "vm" && presetName != "" {
			input.VM = &managedenvironment.VMOptions{OS: vm.OS, InstallerISO: vm.InstallerISO, Resolver: vm.Resolver}
			if provided["cpus"] {
				input.VM.CPUs = &vm.CPUs
			}
			if provided["memory-gib"] {
				input.VM.MemoryGiB = &vm.MemoryGiB
			}
			if provided["disk-gib"] {
				input.VM.DiskGiB = &vm.DiskGiB
			}
		}
		generated, err := managedenvironment.GenerateDefinition(input)
		if err != nil {
			return err
		}
		definition = generated
		if definition.Container != nil && len(workflowArgs) != 0 {
			return errors.New("container settings do not take workflow arguments")
		}
		if definition.VM != nil && len(workflowArgs) != 0 {
			return errors.New("VM settings do not take workflow arguments")
		}
		if personal && path != "" {
			return errors.New("choose either --personal or --file")
		}
		if path == "" && (personal || command == "create") {
			var err error
			path, err = personalEnvironmentPath(*name, true)
			if err != nil {
				return err
			}
		}
		if path == "" {
			if printPath {
				return errors.New("--print-path requires --personal or --file")
			}
			return writeEnvironment(os.Stdout, definition)
		}
		if err := saveNewEnvironment(path, definition); err != nil {
			return err
		}
		if command == "generate" {
			if printPath {
				absolute, err := filepath.Abs(path)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(os.Stdout, absolute)
				return err
			}
			return nil
		}
	case "reconcile", "apply", "show", "status", "start", "stop", "restart":
		if (path == "") == (*name == "") {
			return errors.New("choose exactly one of --file or --name")
		}
		if path == "" {
			var err error
			path, err = personalEnvironmentPath(*name, false)
			if err != nil {
				return err
			}
		}
		var err error
		if definitionRoot == "" && expectedDefinition == "" {
			definition, err = readEnvironment(path)
		} else {
			if *file == "" || definitionRoot == "" || expectedDefinition == "" {
				return errors.New("reviewed apply requires a definition root, file and digest")
			}
			definition, err = readReviewedEnvironment(path, definitionRoot, expectedDefinition)
		}
		if err != nil {
			return err
		}
		if *name != "" && *name != definition.Name {
			return errors.New("personal environment name differs from its saved definition")
		}
		if command == "start" || command == "stop" || command == "restart" {
			return controlComposeService(definition.Compose, command, containerID)
		}
		if command == "reconcile" {
			return reconcileCompose(definition, service, containerID, approval, profile, jobID)
		}
		if command == "show" {
			return writeEnvironment(os.Stdout, definition)
		}
		if command == "status" {
			return writeEnvironmentStatus(path, definition)
		}
	}

	if (reviewedWorkflow != "" || expectedWorkflow != "") && (expectedDefinition == "" || definition.Provision == nil) {
		return errors.New("reviewed workflow identity requires a reviewed workflow-backed definition")
	}
	if definition.Compose != nil {
		return errors.New("compose observation does not authorize lifecycle changes")
	}
	if definition.Kind == managedenvironment.AccessPolicy {
		if len(workflowArgs) != 0 {
			return errors.New("access policies do not take workflow arguments")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return remotecmd.EnvironmentAccessPolicy(ctx, definition.BrokerAccessPolicy(), approval, false)
	}
	if approval != "" {
		return errors.New("--approve requires an access-policy environment")
	}
	if definition.Kind == managedenvironment.BlueGreen {
		if len(workflowArgs) != 0 {
			return errors.New("blue/green environments do not take workflow arguments")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		saved, err := remotecmd.ApplyConnectionGroup(ctx, definition.ConnectionGroup())
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(saved)
	}
	if definition.Container != nil {
		if len(workflowArgs) != 0 {
			return errors.New("container settings do not take workflow arguments")
		}
		instance, _, err := environmentInstanceForDefinition(path)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		containerID, err := infrastructure.ApplyDockerEnvironment(ctx, definition.Name, instance.ID, *definition.Container)
		if err != nil {
			return err
		}
		fmt.Printf("Started container %s\n", containerID)
		return nil
	}
	if strings.TrimSpace(workdir) == "" && *file != "" {
		workdir = filepath.Dir(path)
	}
	if definition.VM != nil {
		if len(workflowArgs) != 0 {
			return errors.New("VM settings do not take workflow arguments")
		}
		return applyVMEnvironment(path, workdir, definition, baseEnviron)
	}

	services := snapshotRunExecutionServices()
	invocation := []string{"--workflow", definition.Provision.Workflow}
	if definition.Provision.Package != "" {
		invocation = append(invocation, "--package", definition.Provision.Package)
	}
	if workdir != "" {
		invocation = append(invocation, "--workdir", workdir)
	}
	if expectedDefinition != "" {
		verified, err := loadReviewedEnvironmentWorkflow(workdir, reviewedWorkflow, expectedWorkflow)
		if err != nil {
			return err
		}
		services.loadWorkflow = verified
		invocation = []string{"--workflow-file", reviewedWorkflow, "--workdir", workdir}
	}
	if len(workflowArgs) != 0 {
		invocation = append(append(invocation, "--"), workflowArgs...)
	}
	environ, err := prepareEnvironmentStorage(definition.Storage, baseEnviron)
	if err != nil {
		return err
	}
	instance, stateWorkdir, err := environmentInstanceForDefinition(path)
	if err != nil {
		return err
	}

	environ = append(environ, environmentInstanceKey+"="+instance.ID,
		environmentStateWorkdirKey+"="+stateWorkdir)
	return runWithExecutionServices(invocation, environ, services)
}
