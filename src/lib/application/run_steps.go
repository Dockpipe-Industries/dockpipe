package application

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mattn/go-shellwords"

	"dockpipe/src/lib/application/internal/runtimepolicy"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

var (
	dockerBuildFn             = infrastructure.DockerBuild
	dockerImageExistsFn       = infrastructure.DockerImageExists
	dockerPullFn              = infrastructure.DockerPull
	composeLifecycleFn        = infrastructure.RunComposeLifecycle
	runContainerFn            = infrastructure.RunContainer
	sourceHostScriptFn        = executeSourceHostScript
	runHostScriptFn           = infrastructure.RunHostScript
	runHostCommandFn          = infrastructure.RunHostCommand
	runHostScriptWithShellFn  = infrastructure.RunHostScriptWithShell
	runHostCommandWithShellFn = infrastructure.RunHostCommandWithShell
	osStatFn                  = os.Stat
	getwdFn                   = os.Getwd
)

type runStepsOpts struct {
	controlArtifactWorkdir string
	wf                     *domain.Workflow
	wfRoot                 string
	wfConfig               string
	repoRoot               string
	projectRoot            string // Dockpipe project dir (--workdir / cwd); script resolution for scripts/…
	cliArgs                []string
	envMap                 map[string]string
	services               *stepExecutionServices
	locked                 map[string]bool
	userIsolate            string
	userAct                string
	firstStepExtra         []string
	opts                   *CliOpts
	dataVol                string
	dataDir                string
	resolver               string // display/branch label (ProfileLabelForEnv)
	templateName           string
	// strategyHandlesCommit: parent workflow uses a named strategy whose after hook runs bundled commit.
	// Suppress per-step bundled commit so CommitOnHost runs once after all steps (strategy after).
	strategyHandlesCommit bool
	phase                 string
}

// runSteps executes workflow steps. Blocking steps run alone. Explicit async groups
// are flattened into one parallel batch:
//   - Inputs: each step sees env from the last blocking barrier only, plus its own vars
//     and pre-scripts (no sibling parallel mutations).
//   - Outputs: after all parallel steps finish, outputs files are merged in YAML order
//     into the shared env for the next blocking step.
func runSteps(o runStepsOpts) error {
	if err := domain.ValidateLoadedWorkflow(o.wf); err != nil {
		return err
	}
	o.services = o.executionServices()
	dockerEnv := domain.EnvSliceToMap(o.opts.ExtraEnvLines)
	if err := applyWorkflowContainerMountEnv(&o); err != nil {
		return err
	}

	if o.wf.Control != nil {
		return runWorkflowFinally(o, runWorkflowControl(&o, dockerEnv))
	}

	n := len(o.wf.Steps)
	i := 0
	var runErr error
	for i < n {
		step := o.wf.Steps[i]
		if step.IsBlocking() {
			if err := runBlockingStep(&o, i, n, dockerEnv); err != nil {
				runErr = err
				break
			}
			i++
			continue
		}
		j := i
		for j < n && !o.wf.Steps[j].IsBlocking() {
			j++
		}
		if err := runParallelBatch(&o, i, j, n, dockerEnv); err != nil {
			runErr = err
			break
		}
		i = j
	}
	return runWorkflowFinally(o, runErr)
}

func applyWorkflowContainerMountEnv(o *runStepsOpts) error {
	if o == nil || o.wf == nil || o.envMap == nil {
		return nil
	}
	hostBase := firstNonEmpty(o.envMap["DOCKPIPE_SOURCE_ROOT"], o.envMap["DOCKPIPE_WORKDIR"], runStepsWorkdir(o), o.projectRoot, o.repoRoot)
	mounts, err := workflowContainerMountSpecs(o.wf.Container.Mounts, hostBase)
	if err != nil {
		return err
	}
	if len(mounts) == 0 {
		delete(o.envMap, "DOCKPIPE_CONTAINER_MOUNTS")
		return nil
	}
	o.envMap["DOCKPIPE_CONTAINER_MOUNTS"] = strings.Join(mounts, "\n")
	return nil
}

type workflowExitCodeError struct {
	Code int
}

func (e *workflowExitCodeError) Error() string {
	return fmt.Sprintf("exit code %d", e.Code)
}

func exitCodeFromError(err error) (int, bool) {
	var exitErr *workflowExitCodeError
	if errors.As(err, &exitErr) {
		return exitErr.Code, true
	}
	return 0, false
}

func runWorkflowFinally(o runStepsOpts, runErr error) error {
	if o.wf == nil || len(o.wf.Finally) == 0 {
		return runErr
	}
	finallyWf := *o.wf
	finallyWf.Steps = append([]domain.Step(nil), o.wf.Finally...)
	finallyWf.Finally = nil
	finallyWf.Control = nil
	finallyOpts := o
	finallyOpts.wf = &finallyWf
	finallyOpts.phase = "Finally"
	finallyErr := runSteps(finallyOpts)
	if finallyErr == nil {
		return runErr
	}
	if runErr == nil {
		return finallyErr
	}
	if code, ok := exitCodeFromError(runErr); ok {
		fmt.Fprintf(os.Stderr, "[dockpipe] finally failed: %v\n", finallyErr)
		return &workflowExitCodeError{Code: code}
	}
	return errors.Join(runErr, fmt.Errorf("finally failed: %w", finallyErr))
}

// resolveStepIsolationNames returns per-step runtime and resolver profile names when set.
// Empty empty empty means keep parent workflow / CLI fallbacks.
func resolveStepIsolationNames(o *runStepsOpts, step domain.Step, stepIndex int) (rtName, rsName string, err error) {
	rtName = strings.TrimSpace(step.Runtime)
	if rtName == "" {
		rtName = infrastructure.NormalizeRuntimeProfileName(strings.TrimSpace(o.wf.Runtime))
	}
	rsName = strings.TrimSpace(step.Resolver)
	if rsName == "" {
		rsName = strings.TrimSpace(o.wf.Resolver)
	}
	if rtName == "" && rsName == "" {
		return "", "", nil
	}
	return rtName, rsName, nil
}

func loadStepResolver(o *runStepsOpts, step domain.Step, stepIndex int) (*domain.ResolverAssignments, string, string, error) {
	rtName, rsName, err := resolveStepIsolationNames(o, step, stepIndex)
	if err != nil {
		return nil, "", "", err
	}
	if rtName == "" && rsName == "" {
		return nil, "", "", nil
	}
	m, err := loadMergedIsolationProfile(o.repoRoot, o.projectRoot, rtName, rsName)
	if err != nil {
		return nil, "", "", fmt.Errorf("step %s: isolation profile: %w", step.DisplayName(stepIndex), err)
	}
	ra := domain.FromResolverMap(m)
	label := ProfileLabelForEnv(rtName, rsName)
	logStepResolverRuntimeKind(step, stepIndex, label, &ra)
	if strings.TrimSpace(ra.Workflow) != "" && strings.TrimSpace(ra.HostIsolate) != "" {
		return nil, "", "", fmt.Errorf("step %s: profile %q: set only one of DOCKPIPE_RUNTIME_WORKFLOW / DOCKPIPE_RESOLVER_WORKFLOW or DOCKPIPE_RUNTIME_HOST_SCRIPT / DOCKPIPE_RESOLVER_HOST_ISOLATE", step.DisplayName(stepIndex), label)
	}
	return &ra, rtName, rsName, nil
}

func loadStepResolverWithProfileEnv(o *runStepsOpts, step domain.Step, stepIndex int) (*domain.ResolverAssignments, string, string, map[string]string, error) {
	rtName, rsName, err := resolveStepIsolationNames(o, step, stepIndex)
	if err != nil {
		return nil, "", "", nil, err
	}
	if rtName == "" && rsName == "" {
		return nil, "", "", nil, nil
	}
	m, err := loadMergedIsolationProfile(o.repoRoot, o.projectRoot, rtName, rsName)
	if err != nil {
		return nil, "", "", nil, fmt.Errorf("step %s: isolation profile: %w", step.DisplayName(stepIndex), err)
	}
	ra := domain.FromResolverMap(m)
	label := ProfileLabelForEnv(rtName, rsName)
	logStepResolverRuntimeKind(step, stepIndex, label, &ra)
	if strings.TrimSpace(ra.Workflow) != "" && strings.TrimSpace(ra.HostIsolate) != "" {
		return nil, "", "", nil, fmt.Errorf("step %s: profile %q: set only one of DOCKPIPE_RUNTIME_WORKFLOW / DOCKPIPE_RESOLVER_WORKFLOW or DOCKPIPE_RUNTIME_HOST_SCRIPT / DOCKPIPE_RESOLVER_HOST_ISOLATE", step.DisplayName(stepIndex), label)
	}
	return &ra, rtName, rsName, m, nil
}

// discoverStepResolverWorkflow only identifies an existing delegate for early
// admission. Ordinary profiles and errors are resolved after setup as before;
// scripts may create a missing profile or change a nondelegate profile.
func discoverStepResolverWorkflow(o *runStepsOpts, step domain.Step, stepIndex int) (*domain.ResolverAssignments, string, string, map[string]string) {
	runtimeName, resolverName, err := resolveStepIsolationNames(o, step, stepIndex)
	if err != nil || (runtimeName == "" && resolverName == "") {
		return nil, "", "", nil
	}
	profile, err := loadMergedIsolationProfile(o.repoRoot, o.projectRoot, runtimeName, resolverName)
	if err != nil {
		return nil, "", "", nil
	}
	assignments := domain.FromResolverMap(profile)
	if !stepUsesResolverWorkflow(&assignments) || stepUsesHostIsolate(&assignments) {
		return nil, "", "", nil
	}
	return &assignments, runtimeName, resolverName, profile
}

func logStepResolverRuntimeKind(step domain.Step, stepIndex int, label string, assignments *domain.ResolverAssignments) {
	if kind := strings.TrimSpace(assignments.RuntimeKind); kind != "" {
		fmt.Fprintf(os.Stderr, "[dockpipe] Step %s: profile %q (runtime.type: %s)\n", step.DisplayName(stepIndex), label, kind)
	}
}

func hostDelegateRequiresDocker(profileEnv map[string]string) bool {
	if len(profileEnv) == 0 {
		return true
	}
	for _, key := range []string{"DOCKPIPE_RUNTIME_HOST_REQUIRES_DOCKER", "DOCKPIPE_RESOLVER_HOST_REQUIRES_DOCKER"} {
		if v := strings.TrimSpace(strings.ToLower(profileEnv[key])); v != "" {
			return !(v == "0" || v == "false" || v == "no")
		}
	}
	return true
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoinArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, shellSingleQuote(arg))
	}
	return strings.Join(quoted, " ")
}

func stepEffectiveCommand(step domain.Step, cliArgs []string, stepIndex, totalSteps int) string {
	if cmd := strings.TrimSpace(step.CmdLine()); cmd != "" {
		return cmd
	}
	if stepIndex == totalSteps-1 && len(cliArgs) > 0 {
		return shellJoinArgs(cliArgs)
	}
	return ""
}

func appendProfileEnv(slice []string, profileEnv map[string]string) []string {
	if len(profileEnv) == 0 {
		return slice
	}
	keys := make([]string, 0, len(profileEnv))
	for k := range profileEnv {
		if strings.HasPrefix(k, "DOCKPIPE_RUNTIME_") || strings.HasPrefix(k, "DOCKPIPE_RESOLVER_") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		slice = appendUniqueEnv(slice, k+"="+profileEnv[k])
	}
	return slice
}

func hostDelegateEnvSlice(base []string, profileEnv map[string]string, cmdline, outputsPath string) []string {
	out := append([]string(nil), base...)
	out = appendProfileEnv(out, profileEnv)
	if strings.TrimSpace(cmdline) != "" {
		out = appendUniqueEnv(out, "DOCKPIPE_STEP_CMD="+cmdline)
	}
	if strings.TrimSpace(outputsPath) != "" {
		out = appendUniqueEnv(out, "DOCKPIPE_STEP_OUTPUTS_FILE="+outputsPath)
	}
	return out
}

func stepUsesHostIsolate(ra *domain.ResolverAssignments) bool {
	return ra != nil && strings.TrimSpace(ra.HostIsolate) != ""
}

func stepUsesResolverWorkflow(ra *domain.ResolverAssignments) bool {
	return ra != nil && strings.TrimSpace(ra.Workflow) != ""
}

// stepUsesResolverDelegate is true when the resolver runs a bundled workflow or a host isolate script instead of docker.
func stepUsesResolverDelegate(ra *domain.ResolverAssignments) bool {
	return stepUsesHostIsolate(ra) || stepUsesResolverWorkflow(ra)
}

func validateStepResolverKind(step domain.Step, assignments *domain.ResolverAssignments, profileLabel string, stepIndex int) error {
	if step.IsHostStep() && stepUsesResolverDelegate(assignments) {
		return fmt.Errorf("step %d: profile %q uses DOCKPIPE_RESOLVER_WORKFLOW or DOCKPIPE_RESOLVER_HOST_ISOLATE — remove kind: host", stepIndex+1, profileLabel)
	}
	return nil
}

func branchResolverName(o *runStepsOpts, step domain.Step, stepIndex int) string {
	if s := ProfileLabelForEnv(strings.TrimSpace(step.Runtime), strings.TrimSpace(step.Resolver)); s != "" {
		return s
	}
	rt, rs, err := resolveStepIsolationNames(o, step, stepIndex)
	if err != nil {
		return o.resolver
	}
	if s := ProfileLabelForEnv(rt, rs); s != "" {
		return s
	}
	return o.resolver
}

func effActPathForStep(o *runStepsOpts, step domain.Step, ra *domain.ResolverAssignments) string {
	if act := step.ActPath(); act != "" {
		return act
	}
	if ra != nil && ra.Action != "" {
		return ra.Action
	}
	if o.userAct != "" {
		return o.userAct
	}
	return ""
}

// runStepResolverWorkflow executes the admitted resolver child after setup.
func runStepResolverWorkflow(o *runStepsOpts, step domain.Step, dockerEnv map[string]string, ra *domain.ResolverAssignments, stepIndex int, prepared *preparedWorkflow) error {
	// Delegate execution inherits the current invocation's captured adapters.
	runChildSteps := func(child runStepsOpts) error {
		child.services = o.executionServices()
		return runSteps(child)
	}
	if err := runPreparedResolverWorkflow(prepared, runChildSteps, o.repoRoot, o.envMap, o.opts, o.cliArgs, o.locked, o.dataVol, o.dataDir, branchResolverName(o, step, stepIndex), o.templateName); err != nil {
		return err
	}

	return finalizeResolverStepAfterHost(o, step, dockerEnv, ra, stepIndex)
}

// runStepHostIsolate runs DOCKPIPE_RESOLVER_HOST_ISOLATE after pre-scripts (same idea as single-command run with host isolate).
func runStepHostIsolate(o *runStepsOpts, step domain.Step, dockerEnv map[string]string, ra *domain.ResolverAssignments, profileEnv map[string]string, stepIndex int) error {
	o = o.withExecutionServices()
	if hostDelegateRequiresDocker(profileEnv) {
		if err := infrastructure.EnsureDockerReachable(os.Stderr); err != nil {
			return err
		}
	}
	rel := strings.TrimSpace(ra.HostIsolate)
	scriptAbs := infrastructure.ResolveWorkflowScript(rel, o.wfRoot, o.repoRoot, o.projectRoot)
	if _, err := o.executionServices().stat(scriptAbs); err != nil {
		return fmt.Errorf("host isolate script not found: %s: %w", scriptAbs, err)
	}
	infrastructure.LogOperationResult(os.Stderr, infrastructure.OperationResult{
		Unit:       "run.host_isolate",
		Status:     infrastructure.OperationStatusDone,
		DurationMs: 0,
		IDs: map[string]string{
			"script": rel,
		},
	})
	if strings.TrimSpace(o.envMap["DOCKPIPE_WORKDIR"]) != "" {
		logRunMount(o.envMap["DOCKPIPE_WORKDIR"])
	}
	cmdline := stepEffectiveCommand(step, o.cliArgs, stepIndex, len(o.wf.Steps))
	hostEnv := hostDelegateEnvSlice(
		envSliceWithScriptContext(domain.EnvMapToSlice(o.envMap), scriptAbs),
		profileEnv,
		cmdline,
		stepOutputsAbsPath(o, step, o.envMap),
	)
	if err := o.executionServices().runHostScript(scriptAbs, hostEnv); err != nil {
		return err
	}
	return finalizeResolverStepAfterHost(o, step, dockerEnv, ra, stepIndex)
}

func finalizeResolverStepAfterHost(o *runStepsOpts, step domain.Step, dockerEnv map[string]string, ra *domain.ResolverAssignments, stepIndex int) error {
	workHost := firstNonEmpty(o.envMap["DOCKPIPE_WORKDIR"], o.opts.Workdir)
	effAct := effActPathForStep(o, step, ra)
	if effAct != "" {
		actAbs := infrastructure.ResolveWorkflowScript(effAct, o.wfRoot, o.repoRoot, o.projectRoot)
		if _, err := o.executionServices().stat(actAbs); err != nil {
			return fmt.Errorf("action script not found: %s", actAbs)
		}
		if infrastructure.IsBundledCommitWorktree(actAbs, o.repoRoot) {
			if o.strategyHandlesCommit {
				// Strategy after hook will commit once after the workflow completes.
			} else {
				mergeCommitEnvFromLines(o.envMap, o.opts.ExtraEnvLines)
				tmpl := ra.Template
				if tmpl == "" {
					tmpl = ProfileLabelForEnv(strings.TrimSpace(step.Runtime), strings.TrimSpace(step.Resolver))
				}
				applyBranchPrefix(o.envMap, branchResolverName(o, step, stepIndex), tmpl)
				if err := runHostCommit(workHost, o.envMap["DOCKPIPE_COMMIT_MESSAGE"], firstNonEmpty(o.envMap["DOCKPIPE_BUNDLE_OUT"], o.opts.BundleOut), strings.TrimSpace(o.envMap["DOCKPIPE_BUNDLE_ALL"]) == "1"); err != nil {
					return err
				}
			}
		}
	}
	applyOutputsFile(stepOutputsAbsPath(o, step, o.envMap), o.envMap, dockerEnv, o.locked, nil, "")
	return nil
}

// runStepPackageWorkflow runs a nested workflow selected by workflow: plus
// package: (namespace).
// See infrastructure.ResolvePackagedWorkflowConfigPath.
func runStepPackageWorkflow(o *runStepsOpts, i, n int, step domain.Step, dockerEnv map[string]string, prepared *preparedWorkflow) error {
	wfName := prepared.name
	subWf, wfPath, wfRoot := prepared.workflow, prepared.config, prepared.root
	workdir := prepared.workdir
	fmt.Fprintf(os.Stderr, "[dockpipe] Package workflow %q (namespace %s)\n", wfName, strings.TrimSpace(step.Package))
	subWf.Container = mergeWorkflowContainerConfig(o.wf.Container, subWf.Container)
	if err := buildWorkflowEnvInto(o.envMap, subWf, wfPath, wfRoot, o.repoRoot, o.opts); err != nil {
		return fmt.Errorf("step %s: %w", step.DisplayName(i), err)
	}
	packageInputsEnv, err := resolveWorkflowInputBindingsEnv(subWf, wfPath, o.projectRoot, step.Inputs, o.envMap)
	if err != nil {
		return fmt.Errorf("step %s: %w", step.DisplayName(i), err)
	}
	for k, v := range packageInputsEnv {
		if !o.locked[k] {
			o.envMap[k] = v
			dockerEnv[k] = v
		}
	}

	if WorkflowNeedsDockerReachableResolved(subWf, workdir, o.repoRoot) {
		if err := infrastructure.EnsureDockerReachable(os.Stderr); err != nil {
			return err
		}
	}
	// Call runSteps directly (not runStepsAppFn) to avoid init cycle with run.go.
	if err := runSteps(runStepsOpts{
		wf:                     subWf,
		wfRoot:                 wfRoot,
		wfConfig:               wfPath,
		repoRoot:               o.repoRoot,
		projectRoot:            o.projectRoot,
		controlArtifactWorkdir: o.controlArtifactRoot(),
		cliArgs:                o.cliArgs,
		envMap:                 o.envMap,
		services:               o.services,
		locked:                 o.locked,
		userIsolate:            "",
		userAct:                "",
		firstStepExtra:         nil,
		opts:                   o.opts,
		dataVol:                o.dataVol,
		dataDir:                o.dataDir,
		resolver:               wfName,
		templateName:           "",
		strategyHandlesCommit:  o.strategyHandlesCommit,
		phase:                  o.phase,
	}); err != nil {
		return err
	}
	applyOutputsFile(stepOutputsAbsPath(o, step, o.envMap), o.envMap, dockerEnv, o.locked, nil, "")
	return nil
}

func runBlockingStep(o *runStepsOpts, i, n int, dockerEnv map[string]string) error {
	o = o.withExecutionServices()
	step := o.wf.Steps[i]
	phaseLabel := strings.TrimSpace(o.phase)
	if phaseLabel == "" {
		phaseLabel = "Step"
	}
	fmt.Fprintf(os.Stderr, "[dockpipe] --- %s %d/%d ---\n", phaseLabel, i+1, n)
	fmt.Fprintf(os.Stderr, "[dockpipe] %s\n", stepPreparationLabel(step, i))

	state, err := prepareStepState(o, step, i, o.envMap, dockerEnv)
	if err != nil {
		return err
	}

	var prepared *preparedWorkflow
	var ra *domain.ResolverAssignments
	var effRt, effRs string
	var profileEnv map[string]string
	if step.UsesPackagedWorkflow() {
		prepared, err = preparePackageWorkflow(o, step, i)
	} else {
		ra, effRt, effRs, profileEnv = discoverStepResolverWorkflow(o, step, i)
		if ra != nil {
			if err := validateStepResolverKind(step, ra, ProfileLabelForEnv(effRt, effRs), i); err != nil {
				return err
			}
			prepared, err = prepareResolverWorkflow(o.services.loadWorkflow, ra.Workflow, o.repoRoot, o.opts, o.controlArtifactRoot())
		}
	}
	if err != nil {
		return err
	}
	if err := runStepPreScripts(o, i, step); err != nil {
		return err
	}
	if err := runStepHostBuiltin(o, step); err != nil {
		return err
	}
	state.refreshOutputsPath(o, step)
	if step.UsesPackagedWorkflow() {
		return runStepPackageWorkflow(o, i, n, step, dockerEnv, prepared)
	}

	if prepared == nil {
		ra, effRt, effRs, profileEnv, err = loadStepResolverWithProfileEnv(o, step, i)
		if err != nil {
			return err
		}
		if err := validateStepResolverKind(step, ra, ProfileLabelForEnv(effRt, effRs), i); err != nil {
			return err
		}
		// Setup can create or change a resolver profile. Newly introduced child
		// workflows are admitted now, before any of their execution begins.
		if stepUsesResolverWorkflow(ra) {
			prepared, err = prepareResolverWorkflow(o.services.loadWorkflow, ra.Workflow, o.repoRoot, o.opts, o.controlArtifactRoot())
			if err != nil {
				return err
			}
		}
	} else {
		logStepResolverRuntimeKind(step, i, ProfileLabelForEnv(effRt, effRs), ra)
	}

	if step.IsHostStep() {
		if cmd := strings.TrimSpace(step.CmdLine()); cmd != "" {
			fmt.Fprintf(os.Stderr, "[dockpipe] Host command\n")
			if err := o.services.runHostStepCommand(step.Shell, cmd, state.hostEnvironment()); err != nil {
				return err
			}
		}
		applyOutputsFile(state.outputsPath, state.env, state.dockerEnv, o.locked, nil, "")
		return nil
	}

	if stepUsesResolverWorkflow(ra) {
		return runStepResolverWorkflow(o, step, dockerEnv, ra, i, prepared)
	}
	if stepUsesHostIsolate(ra) {
		return runStepHostIsolate(o, step, dockerEnv, ra, profileEnv, i)
	}

	argv, runOpts, buildDir, buildCtx, rm, err := buildStepContainer(o, i, n, step, state.env, state.dockerEnv, ra)
	if err != nil {
		return err
	}
	imageDecision := ""
	policyFingerprint := ""
	if buildDir != "" && buildCtx != "" {
		if rm != nil {
			policyFingerprint = strings.TrimSpace(rm.PolicyFingerprint)
		}
		skipBuild, msg, err := o.executionServices().skipDockerBuild(o.projectRoot, o.repoRoot, o.wfConfig, o.wfRoot, stepRunPolicyID(step, i), policyFingerprint, runOpts.Image, buildDir, buildCtx)
		if err != nil {
			return err
		}
		if skipBuild {
			fmt.Fprintf(os.Stderr, "[dockpipe] %s\n", msg)
			imageDecision = msg
		} else {
			if strings.TrimSpace(msg) != "" {
				fmt.Fprintf(os.Stderr, "[dockpipe] %s\n", msg)
			}
			fmt.Fprintf(os.Stderr, "[dockpipe] image: materializing image artifact (docker)…\n")
			if err := o.executionServices().dockerBuild(runOpts.Image, buildDir, buildCtx); err != nil {
				return err
			}
			policyFingerprint = ""
			if rm != nil {
				policyFingerprint = strings.TrimSpace(rm.PolicyFingerprint)
			}
			if artifact, err := buildImageArtifactManifest(o.repoRoot, strings.TrimSpace(o.wf.Name), "", stepRunPolicyID(step, i), runOpts.Image, buildDir, buildCtx, policyFingerprint, runStepImageArtifactProvenance(o.repoRoot, step)); err == nil {
				persistMaterializedImageArtifactForRun(o.projectRoot, runOpts.Image, artifact)
			} else {
				logImageArtifactOperationResult("run.image_artifact.manifest", runOpts.Image, err)
			}
			imageDecision = "image: materialized image artifact for current run"
		}
	} else if rm != nil {
		msg, err := o.executionServices().ensureRegistryImage(rm)
		if err != nil {
			return err
		}
		if msg != "" {
			fmt.Fprintf(os.Stderr, "[dockpipe] %s\n", msg)
			imageDecision = msg
		}
	}
	workdir := firstNonEmpty(o.projectRoot, o.opts.Workdir, o.envMap["DOCKPIPE_WORKDIR"], o.repoRoot, o.executionServices().workingDirectory())
	if rm != nil && rm.PolicySources.StepOverride {
		for _, line := range runtimepolicy.CompiledRuntimePolicyLogLines(rm) {
			fmt.Fprintf(os.Stderr, "[dockpipe] %s\n", line)
		}
	}
	if err := writeRunPolicyRecord(workdir, strings.TrimSpace(o.wf.Name), o.wfConfig, stepRunPolicyID(step, i), runOpts.Image, imageDecision, rm); err != nil {
		return err
	}
	rc, err := o.executionServices().runContainer(runOpts, argv)
	if err != nil {
		return err
	}
	if rc != 0 {
		fmt.Fprintf(os.Stderr, "[dockpipe] Step %d failed with exit code %d\n", i+1, rc)
		return &workflowExitCodeError{Code: rc}
	}
	applyOutputsFile(state.outputsPath, state.env, state.dockerEnv, o.locked, nil, "")
	return nil
}

func stepPreparationLabel(step domain.Step, stepIndex int) string {
	display := step.DisplayName(stepIndex)
	if step.UsesPackagedWorkflow() {
		wf := strings.TrimSpace(step.WorkflowName)
		ns := strings.TrimSpace(step.Package)
		if ns != "" {
			return fmt.Sprintf("Preparing packaged workflow %q (namespace %s)", wf, ns)
		}
		if wf != "" {
			return fmt.Sprintf("Preparing packaged workflow %q", wf)
		}
		return "Preparing packaged workflow"
	}
	if step.IsHostStep() {
		if script := firstStepScriptDisplay(step); script != "" {
			return fmt.Sprintf("Preparing host step %q (%s)", display, script)
		}
		if strings.TrimSpace(step.CmdLine()) != "" {
			return fmt.Sprintf("Preparing host command %q", display)
		}
		return fmt.Sprintf("Preparing host step %q", display)
	}
	if script := firstStepScriptDisplay(step); script != "" {
		return fmt.Sprintf("Preparing container step %q (host setup: %s)", display, script)
	}
	return fmt.Sprintf("Preparing container step %q", display)
}

func firstStepScriptDisplay(step domain.Step) string {
	paths := step.RunPaths()
	if len(paths) == 0 {
		return ""
	}
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		names = append(names, filepath.Base(filepath.FromSlash(p)))
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return names[0]
	}
	return fmt.Sprintf("%s +%d", names[0], len(names)-1)
}

func applyStepRuntimeContext(step domain.Step, stepIndex int, envMap, dockerEnv map[string]string, locked map[string]bool) {
	ctx := map[string]string{
		"DOCKPIPE_STEP_ID":      strings.TrimSpace(step.ID),
		"DOCKPIPE_STEP_DISPLAY": step.DisplayName(stepIndex),
		"DOCKPIPE_STEP_INDEX":   fmt.Sprintf("%d", stepIndex+1),
		"DOCKPIPE_STEP_KIND":    step.KindName(),
	}
	for k, v := range ctx {
		if locked[k] {
			continue
		}
		envMap[k] = v
		dockerEnv[k] = v
	}
}

func applyStepEnvOverrides(o *runStepsOpts, step domain.Step, stepIndex int, envMap, dockerEnv map[string]string) error {
	applyStepRuntimeContext(step, stepIndex, envMap, dockerEnv, o.locked)
	if err := applyStepCWDEnv(o, step, envMap, dockerEnv); err != nil {
		return err
	}
	inputsConfigPath := strings.TrimSpace(o.wfConfig)
	if inputsConfigPath == "" && strings.TrimSpace(o.wfRoot) != "" {
		inputsConfigPath = filepath.Join(o.wfRoot, "config.yml")
	}
	workflowInputsEnv, err := resolveWorkflowInputsEnv(o.wf, inputsConfigPath, o.projectRoot, envMap)
	if err != nil {
		return err
	}
	for k, v := range workflowInputsEnv {
		if !o.locked[k] {
			envMap[k] = v
			dockerEnv[k] = v
		}
	}
	if !step.UsesPackagedWorkflow() {
		inputsEnv, err := resolveStepInputsEnv(o.wf, inputsConfigPath, o.projectRoot, step, envMap)
		if err != nil {
			return err
		}
		for k, v := range inputsEnv {
			if !o.locked[k] {
				envMap[k] = v
				dockerEnv[k] = v
			}
		}
	}
	for k, v := range step.Vars {
		if !o.locked[k] {
			envMap[k] = v
			dockerEnv[k] = v
		}
	}
	for k, v := range stepVMEnvOverrides(o, step) {
		if !o.locked[k] {
			envMap[k] = v
			dockerEnv[k] = v
		}
	}
	return nil
}

func applyStepCWDEnv(o *runStepsOpts, step domain.Step, envMap, dockerEnv map[string]string) error {
	sourceRoot := firstNonEmpty(envMap["DOCKPIPE_WORKDIR"], runStepsWorkdir(o), o.projectRoot, o.repoRoot, o.executionServices().workingDirectory())
	if strings.TrimSpace(sourceRoot) == "" {
		return nil
	}
	if err := applyWorkflowArtifactEnv(envMap, sourceRoot, firstNonEmpty(envMap["DOCKPIPE_WORKFLOW_NAME"], workflowStateScopeHint(o.opts, o.wfRoot, o.wf, "", ""))); err != nil {
		return err
	}
	// Host-run observation belongs to the admitted project even when the caller
	// omitted --workdir. Keep an explicit workdir unchanged, independently of
	// this step's selected source/artifact cwd.
	if strings.TrimSpace(envMap["DOCKPIPE_WORKDIR"]) == "" && !o.locked["DOCKPIPE_WORKDIR"] {
		envMap["DOCKPIPE_WORKDIR"] = sourceRoot
		dockerEnv["DOCKPIPE_WORKDIR"] = sourceRoot
	}
	defaultSourceRoot := envMap["DOCKPIPE_SOURCE_ROOT"]
	defaultArtifactRoot := envMap["DOCKPIPE_ARTIFACT_ROOT"]
	sourceScope := step.EffectiveSourceScope()
	artifactsScope := step.EffectiveArtifactsScope()
	cwdScope := step.EffectiveCWD()
	sourceRoot = stepScopeRoot(sourceScope, defaultSourceRoot, defaultArtifactRoot)
	artifactRoot := stepScopeRoot(artifactsScope, defaultSourceRoot, defaultArtifactRoot)
	stepCWD := stepScopeRoot(cwdScope, defaultSourceRoot, defaultArtifactRoot)
	if cwdScope == domain.StepPathScopeArtifacts {
		if err := os.MkdirAll(stepCWD, 0o755); err != nil {
			return err
		}
	}
	for k, v := range map[string]string{
		"DOCKPIPE_SOURCE_ROOT":   sourceRoot,
		"DOCKPIPE_ARTIFACT_ROOT": artifactRoot,
		"DOCKPIPE_OUTPUT_ROOT":   artifactRoot,
		"DOCKPIPE_STEP_CWD":      stepCWD,
	} {
		if !o.locked[k] {
			envMap[k] = v
			dockerEnv[k] = v
		}
	}
	return nil
}

func stepScopeRoot(mode domain.StepPathScope, sourceRoot, artifactRoot string) string {
	switch mode {
	case domain.StepPathScopeArtifacts:
		return artifactRoot
	default:
		return sourceRoot
	}
}

func stepOutputsAbsPath(o *runStepsOpts, step domain.Step, envMap map[string]string) string {
	outputsPath := step.OutputsPath()
	if filepath.IsAbs(outputsPath) {
		return filepath.Clean(outputsPath)
	}
	base := firstNonEmpty(envMap["DOCKPIPE_OUTPUT_ROOT"], envMap["DOCKPIPE_ARTIFACT_ROOT"], envMap["DOCKPIPE_STEP_CWD"], envMap["DOCKPIPE_WORKDIR"], runStepsWorkdir(o))
	if base == "" {
		base = o.executionServices().workingDirectory()
	}
	return filepath.Join(base, outputsPath)
}

func runStepsWorkdir(o *runStepsOpts) string {
	if o == nil || o.opts == nil {
		return ""
	}
	return o.opts.Workdir
}

func runStepsWorkPath(o *runStepsOpts) string {
	if o == nil || o.opts == nil {
		return ""
	}
	return o.opts.WorkPath
}

func stepVMEnvOverrides(o *runStepsOpts, step domain.Step) map[string]string {
	if step.VM.IsEmpty() {
		return nil
	}
	out := map[string]string{}
	var mounts []string
	if guestPath := strings.TrimSpace(step.VM.GuestPath); guestPath != "" {
		out["DOCKPIPE_VM_SYNC_GUEST_PATH"] = guestPath
		hostContext := strings.TrimSpace(step.VM.HostContext)
		if hostContext == "" {
			hostContext = firstNonEmpty(
				strings.TrimSpace(o.envMap["DOCKPIPE_WORKDIR"]),
				strings.TrimSpace(o.opts.Workdir),
				strings.TrimSpace(o.projectRoot),
				strings.TrimSpace(o.repoRoot),
				o.executionServices().workingDirectory(),
			)
		}
		if hostContext != "" {
			out["DOCKPIPE_VM_SYNC_HOST_PATH"] = hostContext
			mounts = append(mounts, hostContext+"\t"+guestPath)
		}
	}
	for _, mount := range step.VM.Mounts {
		hostPath := strings.TrimSpace(mount.Host)
		guestPath := strings.TrimSpace(mount.Guest)
		if hostPath == "" || guestPath == "" {
			continue
		}
		mounts = append(mounts, hostPath+"\t"+guestPath)
	}
	if len(mounts) > 0 {
		out["DOCKPIPE_VM_MOUNTS"] = strings.Join(mounts, "\n")
	}
	if step.VM.InteractiveDebug != nil {
		if *step.VM.InteractiveDebug {
			out["DOCKPIPE_VM_INTERACTIVE"] = "true"
		} else {
			delete(out, "DOCKPIPE_VM_INTERACTIVE")
		}
	}
	if step.VM.InteractiveSSH != nil {
		if *step.VM.InteractiveSSH {
			out["DOCKPIPE_VM_INTERACTIVE_SSH"] = "true"
		} else {
			out["DOCKPIPE_VM_INTERACTIVE_SSH"] = "false"
		}
	}
	if step.VM.KeepAlive != nil {
		if *step.VM.KeepAlive {
			out["DOCKPIPE_VM_KEEPALIVE"] = "true"
		} else {
			out["DOCKPIPE_VM_KEEPALIVE"] = "false"
		}
	}
	if keepAliveSeconds := strings.TrimSpace(step.VM.KeepAliveSeconds); keepAliveSeconds != "" {
		out["DOCKPIPE_VM_KEEPALIVE_SECONDS"] = keepAliveSeconds
	}
	if hostFwd := strings.TrimSpace(step.VM.HostFwd); hostFwd != "" {
		out["DOCKPIPE_VM_HOSTFWD"] = hostFwd
	}
	return out
}

func runStepHostBuiltin(o *runStepsOpts, step domain.Step) error {
	o = o.withExecutionServices()
	b := step.EffectiveHostBuiltin()
	if b == "" {
		return nil
	}
	if !step.IsHostStep() {
		return fmt.Errorf("internal: host_builtin without kind: host")
	}
	fmt.Fprintf(os.Stderr, "[dockpipe] Host builtin: %s\n", b)
	switch b {
	case domain.StepHostBuiltinTrustedExecutable:
		if err := domain.ValidateStepHostBuiltin(0, step); err != nil {
			return err
		}
		bindings := make(map[string]string, len(o.envMap)+1)
		maps.Copy(bindings, o.envMap)
		bindings["DOCKPIPE_STEP_OUTPUTS_FILE"] = stepOutputsAbsPath(o, step, bindings)
		return infrastructure.RunTrustedExecutable(o.services.admission, *step.Executable, domain.EnvMapToSlice(bindings))
	case domain.StepHostBuiltinPackageBuildStore:
		wd := firstNonEmpty(o.envMap["DOCKPIPE_WORKDIR"], o.opts.Workdir)
		if wd == "" {
			wd = o.executionServices().workingDirectory()
		}
		wdAbs, err := filepath.Abs(filepath.Clean(wd))
		if err != nil {
			return err
		}
		return RunPackageBuildStoreFromEnv(wdAbs, o.envMap)
	case domain.StepHostBuiltinComposeUp, domain.StepHostBuiltinComposeDown, domain.StepHostBuiltinComposePS:
		return runWorkflowComposeHostBuiltin(o, b)
	default:
		return fmt.Errorf("unknown host_builtin %q", string(b))
	}
}

func runWorkflowComposeHostBuiltin(o *runStepsOpts, builtin domain.StepHostBuiltin) error {
	if o == nil || o.wf == nil {
		return fmt.Errorf("compose builtin requires a workflow")
	}
	o = o.withExecutionServices()
	cfg := o.wf.Compose
	file := resolveWorkflowRelativePath(cfg.File, o.wfRoot)
	projectDir := resolveWorkflowRelativePath(cfg.ProjectDirectory, o.wfRoot)
	action := builtin.ComposeAction()
	if builtin == domain.StepHostBuiltinComposeDown && !composeAutodownEnabled(cfg, o.envMap) {
		fmt.Fprintf(os.Stderr, "[dockpipe] Compose autodown disabled; leaving services running\n")
		return nil
	}
	if err := o.executionServices().composeLifecycle(infrastructure.ComposeLifecycleOpts{
		Action:           action,
		File:             file,
		Project:          strings.TrimSpace(cfg.Project),
		ProjectDirectory: projectDir,
		Services:         append([]string(nil), cfg.Services...),
		Env:              domain.EnvMapToSlice(o.envMap),
	}); err != nil {
		return err
	}
	if action != "down" {
		applyComposeExports(o.envMap, cfg.Exports)
	}
	return nil
}

func composeAutodownEnabled(cfg domain.WorkflowComposeConfig, env map[string]string) bool {
	name := strings.TrimSpace(cfg.AutodownEnv)
	if name == "" {
		return true
	}
	value := strings.TrimSpace(env[name])
	if value == "" {
		value = strings.TrimSpace(os.Getenv(name))
	}
	switch strings.ToLower(value) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func applyComposeExports(env map[string]string, exports map[string]string) {
	if env == nil || len(exports) == 0 {
		return
	}
	for key, value := range exports {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		env[key] = strings.TrimSpace(value)
	}
}

func resolveWorkflowRelativePath(path, wfRoot string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(wfRoot, path))
}

func runStepPreScripts(o *runStepsOpts, i int, step domain.Step) error {
	o = o.withExecutionServices()
	var pre []string
	for _, r := range step.RunPaths() {
		pre = append(pre, infrastructure.ResolveWorkflowScript(r, o.wfRoot, o.repoRoot, o.projectRoot))
	}
	stepScriptCount := len(pre)
	if i == 0 {
		pre = append(pre, o.firstStepExtra...)
	}
	for scriptIndex, p := range pre {
		if p == "" {
			continue
		}
		if _, err := o.executionServices().stat(p); err != nil {
			return fmt.Errorf("pre-script not found: %s", p)
		}
		ids := map[string]string{
			"script": filepath.Base(p),
		}
		if step.IsHostStep() {
			shell := step.Shell
			if scriptIndex >= stepScriptCount {
				// CLI/strategy setup is not authored as part of this step.
				shell = ""
			}
			// host-step run: must exec with inherited stdio — SourceHostScript sources and
			// captures CombinedOutput(), so users would see nothing (e.g. cursor-dev step 2, vscode).
			_, err := infrastructure.RunOperationWithResultOptions(os.Stderr, "host.setup", hostSpinnerLabel(p), ids, hostSetupOperationOptions(), func() error {
				return o.executionServices().runHostStepScript(shell, p, appendUniqueEnv(envSliceWithScriptContext(domain.EnvMapToSlice(o.envMap), p), "DOCKPIPE_HOST_SCRIPT_SPINNER=false"))
			})
			if err != nil {
				return err
			}
			continue
		}
		var em map[string]string
		_, err := infrastructure.RunOperationWithResultOptions(os.Stderr, "host.setup", hostSpinnerLabel(p), ids, hostSetupOperationOptions(), func() error {
			var opErr error
			em, opErr = o.executionServices().sourceHostScript(p, envSliceWithScriptContext(domain.EnvMapToSlice(o.envMap), p))
			return opErr
		})
		if err != nil {
			return err
		}
		for k, v := range em {
			o.envMap[k] = v
		}
	}
	return nil
}

func parseStepArgv(cmd string) ([]string, error) {
	if strings.TrimSpace(cmd) == "" {
		return nil, nil
	}
	return shellwords.Parse(cmd)
}
