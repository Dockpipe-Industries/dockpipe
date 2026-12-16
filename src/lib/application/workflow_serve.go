package application

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"

	"gopkg.in/yaml.v3"
)

func serveWorkflowAPI(ctx context.Context, args []string, output io.Writer) error {
	const callerKey = "DOCKPIPE_API_TOKEN"
	const operatorKey = "DOCKPIPE_API_OPERATOR_TOKEN"

	flags := flag.NewFlagSet("dockpipe workflow serve", flag.ContinueOnError)
	flags.SetOutput(output)
	port := flags.Uint("port", 0, "loopback port (0 selects an available port)")
	workspace := flags.String("workdir", "", "absolute execution workspace")
	statePath := flags.String("run-store", "", "optional owner-only run state directory outside the served workspace")
	capabilitiesFile := flags.String("capabilities-file", "", "absolute operator capability configuration path")
	fixture := flags.String("workflow-file", "", "absolute path to the operator-selected workflow")
	approvalMode := flags.String("approval-auth", "operator", "approval authentication: operator, os, or security-key")
	allowCommands := flags.Bool("allow-cli-invocations", false, "allow operator-approved Dockpipe argument revisions")
	allowSubmitted := flags.Bool("allow-submitted-workflows", false, "allow explicitly approved submitted inline host workflows")
	workerState := flags.String("workflow-broker-state", "", "absolute scoped broker session state for monitored workflows")
	var worker api.WorkflowWorker
	flags.StringVar(&worker.Node, "workflow-worker", "", "exact enrolled worker node for monitored workflows")
	flags.StringVar(&worker.Fingerprint, "workflow-worker-fingerprint", "", "exact enrolled worker fingerprint")
	flags.StringVar(&worker.Generation, "workflow-worker-generation", "", "exact enrolled worker generation")
	flags.StringVar(&worker.Root, "workflow-worker-root", "", "optional worker root identifier granted for bundle delivery")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return errors.New("local workflow API hosting is unavailable on this platform")
	}
	if flags.NArg() != 0 || *port > 65535 || !filepath.IsAbs(*workspace) {
		return errors.New("workflow serve requires an absolute --workdir path and a valid port")
	}
	if *allowSubmitted == (*fixture != "") || *fixture != "" && !filepath.IsAbs(*fixture) {
		return errors.New("choose one of an absolute --workflow-file or --allow-submitted-workflows")
	}

	authenticate, err := workflowApprovalAuthenticator(*approvalMode)
	if err != nil {
		return err
	}

	callerToken, operatorToken := os.Getenv(callerKey), os.Getenv(operatorKey)
	if !validWorkflowToken(callerToken) || !validWorkflowToken(operatorToken) || callerToken == operatorToken {
		return fmt.Errorf("supply distinct 32-to-128 character bearer credentials in %s and %s", callerKey, operatorKey)
	}

	root, err := filepath.EvalSymlinks(*workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return errors.New("workflow workspace is not a directory")
	}

	var source string
	if *fixture != "" {
		source, err = readWorkflowServiceFile(*fixture)
		if err != nil {
			return err
		}
		if _, err := validateSubmittedWorkflow(source); err != nil {
			return fmt.Errorf("configured workflow: %w", err)
		}
	}

	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer listener.Close()

	address := listener.Addr().String()
	baseURL := "http://" + address

	runContext, stopRuns := context.WithCancel(ctx)
	defer stopRuns()
	config, err := loadWorkflowCapabilities(root, *capabilitiesFile)
	if err != nil {
		return err
	}
	capabilities, err := configureWorkflowCapabilities(runContext, root, config)
	if err != nil {
		return err
	}
	var commandProfiles map[string]commandProfile
	if slices.Contains(config.Enable, "commands") {
		commandProfiles, err = resolveCommandProfiles(config.CommandProfiles)
		if err != nil {
			return err
		}
	}
	browserEnabled := slices.Contains(config.Enable, "browser")
	var localFeatures remote.LocalWorkerFeatures
	var localBrowserCredential string
	if browserEnabled {
		if config.LocalBrowser != nil {
			var err error
			localFeatures.Browser, localBrowserCredential, err = startLocalBrowser(runContext, *config.LocalBrowser)
			if err != nil {
				return err
			}
		} else if config.ScopedState == "" {
			return errors.New("browser requires local_browser or scoped_remote_state")
		}
	}
	terminalEnabled := slices.Contains(config.Enable, "terminal")
	if terminalEnabled {
		if config.hasLocalTerminalGrants() {
			localFeatures.Terminal, err = configureLocalTerminal(root, config)
			if err != nil {
				return err
			}
		} else if config.ScopedState == "" {
			return errors.New("terminal requires a local terminal grant or scoped_remote_state")
		}
	}
	var executeConfigured workflowapi.Execute
	var configuredState string
	var monitor *remote.LocalWorkflowMonitor
	var commandWorker api.WorkflowWorker
	packageInstall := slices.Contains(config.Enable, "packages.install")
	packageRemoval := slices.Contains(config.Enable, "packages.remove")
	packageClone := slices.Contains(config.Enable, "packages.clone")
	environmentApply := slices.Contains(config.Enable, "environments.apply")
	workspaceWorkflowRun := slices.Contains(config.Enable, "workflows.run")
	configuredBroker := *workerState != "" || worker != (api.WorkflowWorker{})
	localCommandExecutor := *allowCommands || environmentApply || packageInstall || packageRemoval || packageClone || workspaceWorkflowRun
	if !configuredBroker || localCommandExecutor || localFeatures.Browser != nil || localFeatures.Terminal != nil || len(commandProfiles) != 0 {
		var executable string
		if localCommandExecutor {
			executable, err = os.Executable()
			if err != nil {
				return err
			}
		}
		monitor, err = startEmbeddedWorkflowWorker(runContext, root, executable, commandProfiles, localFeatures)
		if err != nil {
			return err
		}
		defer monitor.Close()
		commandWorker = api.WorkflowWorker{Node: monitor.Target.Node, Fingerprint: monitor.Target.Fingerprint, Generation: monitor.Target.Generation}
	}
	if browserEnabled {
		var localClient *remote.Client
		if localFeatures.Browser != nil {
			localClient = monitor.Client
		}
		if err := registerBrowser(runContext, capabilities, config.ScopedState, localClient, localBrowserCredential); err != nil {
			return err
		}
	}
	if terminalEnabled {
		var local *remote.LocalWorkflowMonitor
		if localFeatures.Terminal != nil {
			local = monitor
		}
		if err := registerTerminals(capabilities, config.ScopedState, local); err != nil {
			return err
		}
	}
	if len(commandProfiles) != 0 {
		if err := registerCommandProfiles(capabilities, monitor, commandProfiles); err != nil {
			return err
		}
	}
	if configuredBroker {
		executeConfigured, configuredState, err = monitoredWorkflow(root, *workerState, worker)
		if err != nil {
			return err
		}
	} else {
		worker = commandWorker
	}
	var profileState string
	if slices.Contains(config.Enable, "remote") {
		profileState = config.ScopedState
	}
	executeWorkflow := func(ctx context.Context, revision api.Revision, id string) api.Run {
		if revision.PairedProfile != nil {
			return runPairedProfile(ctx, profileState, *revision.PairedProfile, id)
		}
		if workflowapi.IsEmbeddedDelivery(revision) {
			if monitor == nil {
				return api.Run{Status: "failed", FailureReason: "the embedded workflow worker is unavailable"}
			}
			return runEmbeddedWorkspaceBundle(ctx, monitor, revision.WorkspaceDelivery.Bundle, id)
		}
		if executeConfigured != nil {
			return executeConfigured(ctx, revision, id)
		}
		return runEmbeddedBundle(ctx, monitor, inlineWorkflowBundle(revision), id)
	}
	workflowService := workflowapi.NewService(runContext, source, func(input string) error {
		_, err := validateSubmittedWorkflow(input)
		return err
	}, executeWorkflow, infrastructure.NewWorkflowRunID)
	workflowService.UseApprovalAuthenticator(authenticate)
	workflowService.UseWorkflowWorker(worker)
	workflowService.ReconcileBrokerRuns(func(revision api.Revision) bool {
		return revision.PairedProfile != nil ||
			configuredBroker && revision.Command == nil && !workflowapi.IsEmbeddedDelivery(revision)
	}, func(ctx context.Context, revision api.Revision, id string, cancelRequested bool) (api.Run, bool) {
		return reconcileBrokerRun(ctx, configuredState, profileState, revision, id, cancelRequested)
	})
	if profileState != "" {
		workflowService.EnablePairedProfiles()
		if err := registerPairedProfileReview(capabilities, profileState, workflowService); err != nil {
			return err
		}
	}
	configuredArtifacts := scopedArtifactReader(configuredState)
	embeddedArtifacts := func(ctx context.Context, input api.RemoteJobReference) (map[string][]byte, error) {
		if monitor == nil {
			return nil, errors.New("the embedded workflow worker is unavailable")
		}
		return monitoredWorkflowArtifacts(ctx, monitor.Client, input)
	}
	artifactReader := artifactReader{load: func(ctx context.Context, input api.RemoteJobReference) (map[string][]byte, error) {
		if configuredBroker && workflowService.UsesConfiguredWorker(input.ID) {
			return configuredArtifacts.load(ctx, input)
		}
		return embeddedArtifacts(ctx, input)
	}}
	if err := registerRunMonitor(capabilities, workflowService, monitor, configuredState, profileState); err != nil {
		return err
	}
	if err := registerRunArtifacts(capabilities, artifactReader, workflowService); err != nil {
		return err
	}
	executeCommand := func(ctx context.Context, arguments []string, id string) api.Run {
		return runEmbeddedCommand(ctx, monitor, arguments, id)
	}
	if *allowCommands {
		workflowService.EnableCommands(executeCommand, workflowCommandHelp(), commandWorker)
	} else if localCommandExecutor {
		workflowService.UseCommandExecutor(executeCommand, commandWorker)
	}
	packageCatalog := slices.Contains(config.Enable, "packages.catalog")
	if packageCatalog || packageInstall {
		if err := registerPackageSources(capabilities, workflowService, config.PackageSources, packageCatalog, packageInstall); err != nil {
			return err
		}
	}
	if workspaceWorkflowRun {
		if err := registerPackageWorkflow(capabilities, root, workflowService, configuredBroker); err != nil {
			return err
		}
		if err := registerWorkspaceWorkflowRun(capabilities, root, workflowService, configuredBroker); err != nil {
			return err
		}
		if err := registerWorkspaceWorkflowTestRun(capabilities, root, workflowService, configuredBroker); err != nil {
			return err
		}
	}
	if packageRemoval {
		if err := registerPackageRemoval(capabilities, workflowService); err != nil {
			return err
		}
	}
	if packageClone {
		if err := registerPackageClone(capabilities, root, workflowService); err != nil {
			return err
		}
	}
	if environmentApply {
		workflowService.EnableEnvironmentApply()
		if err := registerEnvironmentApply(capabilities, root, workflowService); err != nil {
			return err
		}
	}
	if *statePath != "" {
		stateRoot, err := resolveStateOutsideWorkspace(root, *statePath)
		if err != nil {
			return fmt.Errorf("run store: %w", err)
		}
		if restricted := config.LocalRestrictedTerminal; restricted != nil && pathContains(restricted.RuntimeRoot, stateRoot) {
			return errors.New("run store must be outside the restricted terminal runtime")
		}
		store, err := workflowapi.OpenRunStore(stateRoot, root, source)
		if err != nil {
			return fmt.Errorf("run store: %w", err)
		}
		defer store.Close()
		if err := workflowService.RestoreState(store); err != nil {
			return fmt.Errorf("restore run store: %w", err)
		}
		if monitor != nil {
			var retainFor func(api.Revision) bool
			if configuredBroker {
				retainFor = workflowapi.IsEmbeddedDelivery
			}
			workflowService.RetainMonitorSummaries(func(ctx context.Context, id string) (contract.Job, error) {
				return readRemoteJob(ctx, monitor.Client, "/v1/job", remoteJobRef{ID: id})
			}, func(revision api.Revision) bool {
				return revision.PairedProfile == nil &&
					(!configuredBroker || revision.Command != nil || workflowapi.IsEmbeddedDelivery(revision))
			})
			workflowService.RetainArtifacts(func(ctx context.Context, id string) (map[string][]byte, error) {
				return embeddedArtifacts(ctx, api.RemoteJobReference{ID: id})
			}, retainFor)
		}
		workflowService.ResumeBrokerRuns()
		defer func() {
			stopRuns()
			workflowService.Wait()
		}()
	}
	server := &http.Server{
		Handler:           workflowapi.RESTHandler(workflowService, address, callerToken, operatorToken, capabilities),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 28 * time.Second, IdleTimeout: 20 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}

	if _, err := fmt.Fprintln(output, baseURL); err != nil {
		return fmt.Errorf("announce workflow listener: %w", err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()

	select {
	case err := <-serverDone:
		stopRuns()
		workflowService.Wait()
		return err
	case <-ctx.Done():
		stopRuns()
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		_ = server.Close()
	}
	serveErr := <-serverDone
	workflowService.Wait()

	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(shutdownErr, serveErr)
}

func validWorkflowToken(token string) bool {
	return len(token) >= 32 && len(token) <= 128 && strings.IndexFunc(token, func(char rune) bool {
		return char <= ' ' || char > '~'
	}) == -1
}

func readWorkflowServiceFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("workflow fixture must be a regular file")
	}

	file, err := infrastructure.OpenUnlinkedReadFile(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return "", errors.New("workflow fixture changed while opening")
	}

	data, err := io.ReadAll(io.LimitReader(file, workflowapi.MaxWorkflowBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > workflowapi.MaxWorkflowBytes {
		return "", errors.New("workflow fixture exceeds the input limit")
	}
	return string(data), nil
}

func validateSubmittedWorkflow(source string) (*domain.Workflow, error) {
	var preview struct {
		Name        string
		Description string
		Steps       []struct {
			ID   string
			Name string
			Kind string
			Cmd  string
		}
	}

	decoder := yaml.NewDecoder(strings.NewReader(source))
	decoder.KnownFields(true)
	if err := decoder.Decode(&preview); err != nil {
		return nil, fmt.Errorf("expected a self-contained inline host workflow: %w", err)
	}
	if err := decoder.Decode(new(yaml.Node)); err != io.EOF {
		return nil, errors.New("exactly one YAML document is required")
	}
	if len(preview.Steps) == 0 || len(preview.Steps) > 32 {
		return nil, errors.New("the local service requires between one and 32 inline steps")
	}
	for index, step := range preview.Steps {
		if step.Kind != "host" || strings.TrimSpace(step.Cmd) == "" {
			return nil, fmt.Errorf("step %d requires kind host and an inline cmd", index+1)
		}
	}

	return infrastructure.ValidateInlineWorkflow([]byte(source))
}

func executeSubmittedWorkflow(ctx context.Context, workspace, source, id, artifactRoot string, output io.Writer) api.Run {
	workflow, err := validateSubmittedWorkflow(source)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "workflow validation failed"}
	}

	services := snapshotStepExecutionServices()
	services.runHostCommandContext = func(ctx context.Context, cmd string, env []string, shell string) error {
		return infrastructure.RunHostCommandWithOutput(ctx, cmd, env, shell, output)
	}
	environment, err := workflowHostEnvironment()
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not resolve the native host environment"}
	}
	environment["DOCKPIPE_WORKDIR"] = workspace
	environment["DOCKPIPE_SOURCE_ROOT"] = workspace
	environment["DOCKPIPE_WORKFLOW_RUN_ID"] = id
	environment["DOCKPIPE_WORKFLOW_NAME"] = workflow.Name

	if artifactRoot != "" {
		environment["DOCKPIPE_ARTIFACT_ROOT"] = artifactRoot
	}

	err = runSteps(runStepsOpts{
		wf: workflow, wfRoot: workspace, projectRoot: workspace, repoRoot: workspace,
		opts: &CliOpts{Workdir: workspace}, envMap: environment,
		services: services.withHostExecutionContext(ctx),
	})
	result := api.Run{Status: "succeeded"}
	if err == nil {
		code := 0
		result.ExitCode = &code
		return result
	}

	result.Status = "failed"
	result.FailureReason = "host workflow failed"
	var exitError *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		result.FailureReason = "run deadline exceeded"
	case errors.Is(ctx.Err(), context.Canceled):
		result.Status = "cancelled"
		result.FailureReason = "run context cancelled"
	case errors.As(err, &exitError):
		code := exitError.ExitCode()
		result.ExitCode = &code
	}
	return result
}

type workflowOutput struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

// text converts arbitrary process bytes into bounded JSON text after all writes
// finish, so a rune split between writes is preserved.
func (output *workflowOutput) text() (string, bool) {
	output.mu.Lock()
	defer output.mu.Unlock()

	data := output.data
	if output.truncated {
		for end := len(data) - 1; end >= 0 && end >= len(data)-utf8.UTFMax; end-- {
			if utf8.RuneStart(data[end]) {
				if !utf8.FullRune(data[end:]) {
					data = data[:end]
				}
				break
			}
		}
	}

	return boundedRunResultLog(strings.ToValidUTF8(string(data), "\uFFFD"), output.truncated)
}

func (output *workflowOutput) Write(data []byte) (int, error) {
	const maximum = workflowapi.MaxOutputBytes
	output.mu.Lock()
	defer output.mu.Unlock()

	written := min(len(data), maximum-len(output.data))
	output.data = append(output.data, data[:written]...)
	output.truncated = output.truncated || written < len(data)
	return len(data), nil
}
