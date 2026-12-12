// Package workflow holds workflow configuration, parsing and validation without I/O.
package workflow

import (
	"fmt"
	"regexp"
	"strings"

	"dockpipe/src/lib/domain/secretenv"
	modeldependency "dockpipe/src/lib/model/dependency"

	"gopkg.in/yaml.v3"
)

// Workflow type identifiers (optional YAML workflow_type). The engine does not branch on these;
// they classify workflows for tooling, docs, and future composition. Use lowercase + hyphens.
const (
	WorkflowTypeSecretstore = "secretstore"
	// DefaultOutputsEnvRel is the default step outputs path when outputs: is omitted (forward slashes for YAML).
	DefaultOutputsEnvRel = "outputs.env"
)

var workflowTypePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// RunSpec is a string or YAML list of strings (e.g. run: script.sh vs run: [a, b]).
type RunSpec []string

func (r *RunSpec) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var s string
		if err := n.Decode(&s); err != nil {
			return err
		}
		*r = []string{s}
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		var ss []string
		if err := n.Decode(&ss); err != nil {
			return err
		}
		*r = ss
		return nil
	}
	return fmt.Errorf("expected string or sequence for run")
}

// Workflow is config.yml from a selected project root, installed package, or explicit path.
type Workflow struct {
	Control     *WorkflowControl `yaml:"control,omitempty"`
	Name        string           `yaml:"name"`
	Title       string           `yaml:"title,omitempty"`
	CatalogType string           `yaml:"catalog_type,omitempty"`
	Categories  []string         `yaml:"categories,omitempty"`
	Description string           `yaml:"description,omitempty"`
	// Category: optional launcher/UI hint (e.g. "app" = show in Pipeon Basic mode as a launchable GUI/tool).
	Category string `yaml:"category,omitempty"`
	// Icon: optional package-owned artwork path for launcher/tooling surfaces. Relative paths resolve
	// next to this workflow config.yml.
	Icon string `yaml:"icon,omitempty"`
	// WorkflowType: optional classifier (e.g. secretstore). Engine ignores; scripts and UIs may use it.
	WorkflowType string `yaml:"workflow_type,omitempty"`
	// Namespace: optional author/org label for packages and tooling (see ValidateNamespace).
	Namespace string  `yaml:"namespace,omitempty"`
	Run       RunSpec `yaml:"run,omitempty"`
	// Platforms declares supported host platforms for host steps and dependency installers.
	Platforms []string `yaml:"platforms,omitempty"`
	Isolate   string   `yaml:"isolate,omitempty"`
	Act       string   `yaml:"act,omitempty"`
	Action    string   `yaml:"action,omitempty"`
	Resolver  string   `yaml:"resolver,omitempty"`
	// Runtime: default runtime selector (builtin defaults or explicit profiles).
	Runtime string `yaml:"runtime,omitempty"`
	// Strategy: default lifecycle strategy (workflow/project files or typed compatibility defaults).
	Strategy string `yaml:"strategy,omitempty"`
	// Strategies: optional allowlist of strategy names; if non-empty, --strategy / workflow.strategy must be listed.
	Strategies []string `yaml:"strategies,omitempty"`
	// Vault names which backend runs secret→env injection for this workflow (see docs/runtime/vault.md).
	// "op" = legacy template injection; "environment" = a named resolver-backed environment.
	// "none" / "off" = skip secret injection for this workflow.
	// Omit to use dockpipe.config.json secrets.vault when set, else best-effort inject when the template exists.
	Vault          string               `yaml:"vault,omitempty"`
	ForwardSecrets *secretenv.Selection `yaml:"forward_secrets,omitempty"`
	// DockerPreflight: when false, skip EnsureDockerReachable before steps when no step uses the container runner.
	// Use only for workflows where every step is kind: host and host run:/pre_script scripts do not invoke Docker.
	DockerPreflight *bool `yaml:"docker_preflight,omitempty"`
	// CompileHooks: shell commands run by `dockpipe package compile workflow` from the workflow source directory
	// after validation and before the package tarball is written (e.g. go build, code generation).
	CompileHooks []string `yaml:"compile_hooks,omitempty"`
	// Types: optional PipeLang type declarations used by tooling/materialization.
	Types []string `yaml:"types,omitempty"`
	// View: optional authored launcher form layout. When omitted, tools fall back to the typed/flat input tree.
	View WorkflowView `yaml:"view,omitempty"`
	// ModelPolicy: optional AI model attempt/validation/escalation policy for DorkPipe harnesses.
	ModelPolicy StepAgentModelPolicyConfig `yaml:"model_policy,omitempty"`
	// Image: optional workflow-level image customizations materialized during package compile.
	Image WorkflowImageConfig `yaml:"image,omitempty"`
	// Container: optional workflow-level container mount overrides/defaults for container execution.
	Container WorkflowContainerConfig `yaml:"container,omitempty"`
	// Workspace: optional runtime-owned workspace/session lifecycle intent.
	Workspace WorkflowWorkspaceConfig `yaml:"workspace,omitempty"`
	// Dependencies declares host tools required before this workflow can run.
	Dependencies modeldependency.DependencySpec `yaml:"dependencies,omitempty"`
	// Inject: explicit compile closure dependencies (workflow/package ids and resolver profile names).
	// Unlike imports:, this does not merge YAML — it only guides package compile for-workflow ordering.
	Inject   WorkflowInjectList      `yaml:"inject,omitempty"`
	Inputs   map[string]InputBinding `yaml:"inputs,omitempty"`
	Vars     map[string]string       `yaml:"vars,omitempty"`
	Compose  WorkflowComposeConfig   `yaml:"compose,omitempty"`
	Security WorkflowSecurityConfig  `yaml:"security,omitempty"`
	Steps    []Step                  `yaml:"steps,omitempty"`
	Finally  []Step                  `yaml:"finally,omitempty"`
}

type WorkflowComposeConfig struct {
	File             string            `yaml:"file,omitempty"`
	Project          string            `yaml:"project,omitempty"`
	ProjectDirectory string            `yaml:"project_directory,omitempty"`
	AutodownEnv      string            `yaml:"autodown_env,omitempty"`
	Exports          map[string]string `yaml:"exports,omitempty"`
	Services         []string          `yaml:"services,omitempty"`
}

type WorkflowImageConfig struct {
	Packages WorkflowImagePackagesConfig `yaml:"packages,omitempty"`
}

type WorkflowImagePackagesConfig struct {
	Apt []string `yaml:"apt,omitempty"`
}

type WorkflowContainerConfig struct {
	WorkdirHost string                   `yaml:"workdir_host,omitempty"`
	WorkPath    string                   `yaml:"work_path,omitempty"`
	Mounts      []WorkflowContainerMount `yaml:"mounts,omitempty"`
}

type WorkflowContainerMount struct {
	Host  string `yaml:"host,omitempty"`
	Guest string `yaml:"guest,omitempty"`
	Mode  string `yaml:"mode,omitempty"`
}

type WorkflowWorkspaceConfig struct {
	Repo      string                           `yaml:"repo,omitempty"`
	Mode      string                           `yaml:"mode,omitempty"`
	Base      string                           `yaml:"base,omitempty"`
	Storage   string                           `yaml:"storage,omitempty"`
	Lifecycle WorkflowWorkspaceLifecycleConfig `yaml:"lifecycle,omitempty"`
}

type WorkflowWorkspaceLifecycleConfig struct {
	BranchPrefix string `yaml:"branch_prefix,omitempty"`
	Branch       string `yaml:"branch,omitempty"`
	Checkpoint   string `yaml:"checkpoint,omitempty"`
	Publish      string `yaml:"publish,omitempty"`
}

func (c WorkflowWorkspaceConfig) IsEmpty() bool {
	return strings.TrimSpace(c.Repo) == "" &&
		strings.TrimSpace(c.Mode) == "" &&
		strings.TrimSpace(c.Base) == "" &&
		strings.TrimSpace(c.Storage) == "" &&
		strings.TrimSpace(c.Lifecycle.BranchPrefix) == "" &&
		strings.TrimSpace(c.Lifecycle.Branch) == "" &&
		strings.TrimSpace(c.Lifecycle.Checkpoint) == "" &&
		strings.TrimSpace(c.Lifecycle.Publish) == ""
}

func (c WorkflowContainerConfig) IsEmpty() bool {
	return strings.TrimSpace(c.WorkdirHost) == "" &&
		strings.TrimSpace(c.WorkPath) == "" &&
		len(c.Mounts) == 0
}

type WorkflowView struct {
	Entry *WorkflowViewEntry `yaml:"entry,omitempty"`
	Pages []WorkflowViewPage `yaml:"pages,omitempty"`
}

type WorkflowViewEntry struct {
	Type        string                    `yaml:"type,omitempty"`
	Field       string                    `yaml:"field,omitempty"`
	Title       string                    `yaml:"title,omitempty"`
	Description string                    `yaml:"description,omitempty"`
	Options     []WorkflowViewEntryOption `yaml:"options,omitempty"`
}

type WorkflowViewEntryOption struct {
	Value string   `yaml:"value,omitempty"`
	Label string   `yaml:"label,omitempty"`
	Next  string   `yaml:"next,omitempty"`
	Pages []string `yaml:"pages,omitempty"`
}

type WorkflowViewPage struct {
	ID          string                `yaml:"id,omitempty"`
	Title       string                `yaml:"title,omitempty"`
	Description string                `yaml:"description,omitempty"`
	Sections    []WorkflowViewSection `yaml:"sections,omitempty"`
}

type WorkflowViewSection struct {
	ID          string   `yaml:"id,omitempty"`
	Title       string   `yaml:"title,omitempty"`
	Description string   `yaml:"description,omitempty"`
	Fields      []string `yaml:"fields,omitempty"`
}

type WorkflowSecurityConfig struct {
	Profile    string                   `yaml:"profile,omitempty"`
	Network    WorkflowNetworkConfig    `yaml:"network,omitempty"`
	Filesystem WorkflowFilesystemConfig `yaml:"filesystem,omitempty"`
	Process    WorkflowProcessConfig    `yaml:"process,omitempty"`
}

// StepAgentConfig exposes agentic execution intent directly in workflow YAML.
// The engine keeps this as declarative data; DorkPipe-owned scripts and tooling can
// consume it using injected workflow and step context.
type StepAgentConfig struct {
	StartupPrompt   string                        `yaml:"startup_prompt,omitempty"`
	IncludeAgentsMD *bool                         `yaml:"include_agents_md,omitempty"`
	AccessiblePaths []string                      `yaml:"accessible_paths,omitempty"`
	Access          StepAgentAccessConfig         `yaml:"access,omitempty"`
	TaskID          string                        `yaml:"task_id,omitempty"`
	Model           StepAgentModelConfig          `yaml:"model,omitempty"`
	ModelPolicy     StepAgentModelPolicyConfig    `yaml:"model_policy,omitempty"`
	Orchestration   *StepAgentOrchestrationConfig `yaml:"orchestration,omitempty"`
}

type StepAgentAccessConfig struct {
	Read  []string `yaml:"read,omitempty"`
	Write []string `yaml:"write,omitempty"`
	Deny  []string `yaml:"deny,omitempty"`
}

type StepAgentModelPolicyConfig struct {
	Mode                string                         `yaml:"mode,omitempty"`
	ExecutionMode       string                         `yaml:"execution_mode,omitempty"`
	Role                string                         `yaml:"role,omitempty"`
	SessionScope        string                         `yaml:"session_scope,omitempty"`
	MaxActive           int                            `yaml:"max_active,omitempty"`
	QueueTimeoutSeconds int                            `yaml:"queue_timeout_seconds,omitempty"`
	Attempt             StepAgentModelAttemptPolicy    `yaml:"attempt,omitempty"`
	Validate            StepAgentModelValidatePolicy   `yaml:"validate,omitempty"`
	Escalation          StepAgentModelEscalationPolicy `yaml:"escalation,omitempty"`
}

type StepAgentModelAttemptPolicy struct {
	Preference  string `yaml:"preference,omitempty"`
	MaxAttempts int    `yaml:"max_attempts,omitempty"`
}

type StepAgentModelValidatePolicy struct {
	Preference  string   `yaml:"preference,omitempty"`
	RequiredFor []string `yaml:"required_for,omitempty"`
}

type StepAgentModelEscalationPolicy struct {
	Enabled                 *bool    `yaml:"enabled,omitempty"`
	On                      []string `yaml:"on,omitempty"`
	RequireApprovalOverCost *bool    `yaml:"require_approval_over_cost,omitempty"`
}

type StepAgentModelConfig struct {
	Provider           string   `yaml:"provider,omitempty"`
	Model              string   `yaml:"model,omitempty"`
	Temperature        *float64 `yaml:"temperature,omitempty"`
	TopP               *float64 `yaml:"top_p,omitempty"`
	NumPredict         int      `yaml:"num_predict,omitempty"`
	NumCtx             int      `yaml:"num_ctx,omitempty"`
	KeepAlive          string   `yaml:"keep_alive,omitempty"`
	EscalationProvider string   `yaml:"escalation_provider,omitempty"`
	EscalationModel    string   `yaml:"escalation_model,omitempty"`
}

type StepAgentOrchestrationConfig struct {
	Request     StepAgentRequestConfig     `yaml:"request,omitempty"`
	Plan        StepAgentPlanConfig        `yaml:"plan,omitempty"`
	Concurrency StepAgentConcurrencyConfig `yaml:"concurrency,omitempty"`
	Shared      []StepAgentSharedArtifact  `yaml:"shared,omitempty"`
	Tasks       []StepAgentTaskConfig      `yaml:"tasks,omitempty"`
	Merge       StepAgentMergeConfig       `yaml:"merge,omitempty"`
	Verify      StepAgentVerifyConfig      `yaml:"verify,omitempty"`
	Apply       StepAgentApplyConfig       `yaml:"apply,omitempty"`
}

type StepAgentRequestConfig struct {
	Text string `yaml:"text,omitempty"`
}

type StepAgentPlanConfig struct {
	Goal  string   `yaml:"goal,omitempty"`
	Steps []string `yaml:"steps,omitempty"`
}

type StepAgentConcurrencyConfig struct {
	MaxWorkers      int `yaml:"max_workers,omitempty"`
	MaxLocalWorkers int `yaml:"max_local_workers,omitempty"`
	MaxCloudWorkers int `yaml:"max_cloud_workers,omitempty"`
}

type StepAgentSharedArtifact struct {
	Path           string   `yaml:"path,omitempty"`
	Collector      string   `yaml:"collector,omitempty"`
	Text           string   `yaml:"text,omitempty"`
	Focus          string   `yaml:"focus,omitempty"`
	StartingPoints []string `yaml:"starting_points,omitempty"`
}

type StepAgentWorkerPolicyConfig struct {
	Mode string `yaml:"mode,omitempty"`
}

type StepAgentTaskConfig struct {
	ID                 string                       `yaml:"id,omitempty"`
	Agent              string                       `yaml:"agent,omitempty"`
	Goal               string                       `yaml:"goal,omitempty"`
	Brief              string                       `yaml:"brief,omitempty"`
	Context            StepAgentTaskContextConfig   `yaml:"context,omitempty"`
	ExpectedOutput     string                       `yaml:"expected_output,omitempty"`
	Prompt             string                       `yaml:"prompt,omitempty"`
	Constraints        []string                     `yaml:"constraints,omitempty"`
	DependsOn          []string                     `yaml:"depends_on,omitempty"`
	Claims             []string                     `yaml:"claims,omitempty"`
	Citations          []string                     `yaml:"citations,omitempty"`
	MaxCloudTokens     int                          `yaml:"max_cloud_tokens,omitempty"`
	MaterializeOutputs []StepAgentMaterializeOutput `yaml:"materialize_outputs,omitempty"`
}

type StepAgentTaskContextConfig struct {
	RequiredArtifacts []string `yaml:"required_artifacts,omitempty"`
	SeedPaths         []string `yaml:"seed_paths,omitempty"`
	SourceRoots       []string `yaml:"source_roots,omitempty"`
}

type StepAgentMaterializeOutput struct {
	ID   string `yaml:"id,omitempty"`
	Path string `yaml:"path,omitempty"`
}

type StepAgentMergeConfig struct {
	ID            string   `yaml:"id,omitempty"`
	Title         string   `yaml:"title,omitempty"`
	SummaryPoints []string `yaml:"summary_points,omitempty"`
}

type StepAgentVerifyConfig struct {
	ID                string `yaml:"id,omitempty"`
	NextActionDefault string `yaml:"next_action_default,omitempty"`
}

type StepAgentApplyConfig struct {
	RequireApproval *bool                  `yaml:"require_approval,omitempty"`
	Outputs         []StepAgentApplyOutput `yaml:"outputs,omitempty"`
}

type StepAgentApplyOutput struct {
	Source string `yaml:"source,omitempty"`
	Path   string `yaml:"path,omitempty"`
}

type WorkflowNetworkConfig struct {
	Mode  string   `yaml:"mode,omitempty"`
	Allow []string `yaml:"allow,omitempty"`
	Block []string `yaml:"block,omitempty"`
}

type WorkflowFilesystemConfig struct {
	Root          string   `yaml:"root,omitempty"`
	Writes        string   `yaml:"writes,omitempty"`
	WritablePaths []string `yaml:"writable_paths,omitempty"`
	TempPaths     []string `yaml:"temp_paths,omitempty"`
}

type WorkflowProcessConfig struct {
	User      string                 `yaml:"user,omitempty"`
	PIDLimit  int                    `yaml:"pid_limit,omitempty"`
	Resources WorkflowResourceLimits `yaml:"resources,omitempty"`
}

type WorkflowResourceLimits struct {
	CPU    string `yaml:"cpu,omitempty"`
	Memory string `yaml:"memory,omitempty"`
}

// AnyContainerStep reports whether any step runs inside Docker (kind defaults to container).
func (w *Workflow) AnyContainerStep() bool {
	for _, s := range w.Steps {
		if !s.IsHostStep() {
			return true
		}
		if s.EffectiveHostBuiltin().NeedsDocker() {
			return true
		}
	}
	return false
}

// NeedsDockerReachable reports whether we should run EnsureDockerReachable before executing steps.
// True when any step uses the container runner, or when any step has run:/pre_script (host scripts
// may invoke Docker directly even when declared as a host workflow).
// If docker_preflight: false is set on the workflow, this returns false when no step uses the container runner
// (opt-out for host-only workflows; scripts under run: must not require Docker).
func (w *Workflow) NeedsDockerReachable() bool {
	if w.AnyContainerStep() {
		return true
	}
	if w.DockerPreflight != nil && !*w.DockerPreflight {
		return false
	}
	for _, s := range w.Steps {
		if len(s.RunPaths()) > 0 {
			return true
		}
		if strings.TrimSpace(s.Resolver) != "" {
			// May be host-isolate (docker on host) or a template name via resolver file — run preflight.
			return true
		}
	}
	return false
}

// Step is one entry under steps:.
type Step struct {
	Control *StepControl `yaml:"control,omitempty"`
	// ID is optional; used in logs (e.g. [merge] lines). If empty, runner uses "step N".
	ID        string                  `yaml:"id,omitempty"`
	Kind      string                  `yaml:"kind,omitempty"`
	Shell     string                  `yaml:"shell,omitempty"`
	CWD       string                  `yaml:"cwd,omitempty"`
	Scopes    StepScopes              `yaml:"scopes,omitempty"`
	Run       RunSpec                 `yaml:"run,omitempty"`
	PreScript string                  `yaml:"pre_script,omitempty"`
	Isolate   string                  `yaml:"isolate,omitempty"`
	Act       string                  `yaml:"act,omitempty"`
	Action    string                  `yaml:"action,omitempty"`
	Cmd       string                  `yaml:"cmd,omitempty"`
	Command   string                  `yaml:"command,omitempty"`
	Outputs   string                  `yaml:"outputs,omitempty"`
	Inputs    map[string]InputBinding `yaml:"inputs,omitempty"`
	Vars      map[string]string       `yaml:"vars,omitempty"`
	VM        StepVMConfig            `yaml:"vm,omitempty"`
	Security  WorkflowSecurityConfig  `yaml:"security,omitempty"`
	Image     WorkflowImageConfig     `yaml:"image,omitempty"`
	Container WorkflowContainerConfig `yaml:"container,omitempty"`
	Agent     StepAgentConfig         `yaml:"agent,omitempty"`
	// Blocking is YAML is_blocking: when false, this step joins a parallel batch with adjacent
	// non-blocking steps. Inputs = env after last blocking step + this step’s vars/pre-scripts only;
	// outputs merge in order after the whole batch (see src/lib/README.md).
	Blocking *bool `yaml:"is_blocking,omitempty"`
	// CaptureStdout: host path (relative to DOCKPIPE_WORKDIR or cwd) to tee container stdout into.
	CaptureStdout string `yaml:"capture_stdout,omitempty"`
	// Manifest: host path to write a small JSON manifest after the step (exit_code, duration_ms, id).
	Manifest string `yaml:"manifest,omitempty"`
	// Runtime: optional runtime selector; preferred over resolver for pairing.
	Runtime string `yaml:"runtime,omitempty"`
	// Resolver: legacy alias for the same shared profile (not files next to this workflow).
	// Loads DOCKPIPE_RESOLVER_* / DOCKPIPE_RUNTIME_* when unset on the step.
	Resolver string `yaml:"resolver,omitempty"`
	// WorkflowName: packaged-workflow target name.
	WorkflowName string `yaml:"workflow,omitempty"`
	// Package: namespace for the packaged workflow — must match the nested workflow's namespace: (see ResolvePackagedWorkflowConfigPath).
	Package string `yaml:"package,omitempty"`
	// HostBuiltin: optional engine step for kind: host workflows — runs a built-in host action instead of run:/pre_script.
	// Allowed values: package_build_store (same as dockpipe package build store; uses PACKAGE_STORE_OUT, PACKAGE_STORE_ONLY, PACKAGE_STORE_VERSION from merged env).
	HostBuiltin string `yaml:"host_builtin,omitempty"`
}

// StepScopes binds source-facing and artifact-facing paths independently from
// the process cwd. This lets a step run in the repo while Dockpipe-managed
// outputs still land in generated state.
type StepScopes struct {
	Source    string `yaml:"source,omitempty"`
	Artifacts string `yaml:"artifacts,omitempty"`
}

// InputBinding maps a typed workflow input field onto either a literal value or another env var.
// YAML shorthand:
//
//	inputs:
//	  Advanced.KeepAlive: true
//
// Expanded binding:
//
//	inputs:
//	  Advanced.KeepAlive:
//	    from: UH_VM_KEEPALIVE
//	    value: false
type InputBinding struct {
	Value string `yaml:"value,omitempty"`
	From  string `yaml:"from,omitempty"`
}

func (b *InputBinding) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var s string
		if err := n.Decode(&s); err != nil {
			return err
		}
		*b = InputBinding{Value: s}
		return nil
	}
	type alias InputBinding
	var v alias
	if err := n.Decode(&v); err != nil {
		return err
	}
	*b = InputBinding(v)
	return nil
}

// StepVMConfig is authored workflow sugar for common VM runtime settings.
// The runner lowers this into the existing DOCKPIPE_VM_* environment contract.
type StepVMConfig struct {
	Mounts           []StepVMMount `yaml:"mounts,omitempty"`
	HostContext      string        `yaml:"host_context,omitempty"`
	GuestPath        string        `yaml:"guest_path,omitempty"`
	InteractiveDebug *bool         `yaml:"interactive_debug,omitempty"`
	InteractiveSSH   *bool         `yaml:"interactive_ssh,omitempty"`
	KeepAlive        *bool         `yaml:"keepalive,omitempty"`
	KeepAliveSeconds string        `yaml:"keepalive_seconds,omitempty"`
	HostFwd          string        `yaml:"hostfwd,omitempty"`
}

type StepVMMount struct {
	Host  string `yaml:"host,omitempty"`
	Guest string `yaml:"guest,omitempty"`
}

func (c StepVMConfig) IsEmpty() bool {
	return len(c.Mounts) == 0 &&
		strings.TrimSpace(c.HostContext) == "" &&
		strings.TrimSpace(c.GuestPath) == "" &&
		c.InteractiveDebug == nil &&
		c.InteractiveSSH == nil &&
		c.KeepAlive == nil &&
		strings.TrimSpace(c.KeepAliveSeconds) == "" &&
		strings.TrimSpace(c.HostFwd) == ""
}

func (s *Step) UsesPackagedWorkflow() bool {
	return strings.TrimSpace(s.WorkflowName) != "" || strings.TrimSpace(s.Package) != ""
}

func (s *Step) KindName() string {
	return string(s.EffectiveKind())
}

// EffectiveKind returns the normalized Domain value used for step decisions.
func (s *Step) EffectiveKind() StepKind {
	return NormalizeStepKind(s.Kind)
}

func (s *Step) CWDMode() string {
	return string(s.EffectiveCWD())
}

// EffectiveCWD returns the effective root from which the step process starts.
func (s *Step) EffectiveCWD() StepPathScope {
	return normalizeStepPathScope(s.CWD, StepPathScopeSource)
}

func (s *Step) SourceScopeMode() string {
	return string(s.EffectiveSourceScope())
}

// EffectiveSourceScope returns the effective source-facing root for the step.
func (s *Step) EffectiveSourceScope() StepPathScope {
	return normalizeStepPathScope(s.Scopes.Source, StepPathScopeSource)
}

func (s *Step) ArtifactsScopeMode() string {
	return string(s.EffectiveArtifactsScope())
}

// EffectiveArtifactsScope returns the effective artifact-facing root for the step.
func (s *Step) EffectiveArtifactsScope() StepPathScope {
	return normalizeStepPathScope(s.Scopes.Artifacts, StepPathScopeArtifacts)
}

// EffectiveHostBuiltin returns the trimmed Domain value used for host action decisions.
func (s *Step) EffectiveHostBuiltin() StepHostBuiltin {
	return NormalizeStepHostBuiltin(s.HostBuiltin)
}

func (s *Step) IsHostStep() bool {
	return s.EffectiveKind() == StepKindHost
}

// RuntimeProfileName returns per-step isolation profile name (runtime: or resolver:).
func (s *Step) RuntimeProfileName() string {
	r := strings.TrimSpace(s.Runtime)
	if r != "" {
		return r
	}
	return strings.TrimSpace(s.Resolver)
}

// RuntimeProfileConflict is always false — both runtime: and resolver: may be set (merged profiles).
func (s *Step) RuntimeProfileConflict() bool {
	return false
}

// IsBlocking reports whether this step completes before the pipeline advances (default true).
func (s *Step) IsBlocking() bool {
	if s.Blocking == nil {
		return true
	}
	return *s.Blocking
}

// DisplayName returns id if set, otherwise "step <1-based index>".
func (s *Step) DisplayName(index int) string {
	if strings.TrimSpace(s.ID) != "" {
		return strings.TrimSpace(s.ID)
	}
	return fmt.Sprintf("step %d", index+1)
}

func (s *Step) RunPaths() []string {
	var out []string
	out = append(out, s.Run...)
	if s.PreScript != "" {
		out = append(out, s.PreScript)
	}
	return out
}

func (s *Step) ActPath() string {
	if s.Act != "" {
		return s.Act
	}
	return s.Action
}

func (s *Step) CmdLine() string {
	if s.Cmd != "" {
		return s.Cmd
	}
	return s.Command
}

func (s *Step) OutputsPath() string {
	if s.Outputs != "" {
		return s.Outputs
	}
	return DefaultOutputsEnvRel
}

// VaultFields lets delivery inspect the same entrypoint fields without loading
// imports or resolving any workflow dependencies on the sender.
type VaultFields struct {
	Vault          string    `yaml:"vault,omitempty"`
	ForwardSecrets yaml.Node `yaml:"forward_secrets,omitempty"`
}

// ForwardSelection distinguishes omitted forwarding from a malformed or null request.
func (fields VaultFields) ForwardSelection() (*secretenv.Selection, error) {
	if fields.ForwardSecrets.IsZero() {
		return nil, nil
	}
	if fields.ForwardSecrets.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("forward_secrets requires a mapping")
	}

	node := fields.ForwardSecrets
	for index := 0; index < len(node.Content); index += 2 {
		value := node.Content[index+1]
		switch node.Content[index].Value {
		case "environment":
			if value.ShortTag() != "!!str" {
				return nil, fmt.Errorf("forward_secrets environment must be a string")
			}
		case "bindings":
			if value.Kind != yaml.SequenceNode {
				return nil, fmt.Errorf("forward_secrets bindings must be a list")
			}
			for _, name := range value.Content {
				if name.ShortTag() != "!!str" {
					return nil, fmt.Errorf("forward_secrets binding names must be strings")
				}
			}
		default:
			return nil, fmt.Errorf("forward_secrets accepts only environment and bindings")
		}
	}

	var selection secretenv.Selection
	if err := fields.ForwardSecrets.Decode(&selection); err != nil {
		return nil, err
	}
	return &selection, nil
}

// workflowFile is the on-disk shape: steps may mix plain steps and group wrappers.
type workflowFile struct {
	VaultFields     `yaml:",inline"`
	Control         *WorkflowControl               `yaml:"control,omitempty"`
	Title           string                         `yaml:"title,omitempty"`
	CatalogType     string                         `yaml:"catalog_type,omitempty"`
	Categories      []string                       `yaml:"categories,omitempty"`
	Name            string                         `yaml:"name"`
	Description     string                         `yaml:"description,omitempty"`
	Category        string                         `yaml:"category,omitempty"`
	Icon            string                         `yaml:"icon,omitempty"`
	WorkflowType    string                         `yaml:"workflow_type,omitempty"`
	Namespace       string                         `yaml:"namespace,omitempty"`
	Platforms       []string                       `yaml:"platforms,omitempty"`
	Run             RunSpec                        `yaml:"run"`
	Isolate         string                         `yaml:"isolate"`
	Act             string                         `yaml:"act"`
	Action          string                         `yaml:"action"`
	Resolver        string                         `yaml:"resolver"`
	Runtime         string                         `yaml:"runtime,omitempty"`
	Strategy        string                         `yaml:"strategy,omitempty"`
	Strategies      []string                       `yaml:"strategies,omitempty"`
	DockerPreflight *bool                          `yaml:"docker_preflight,omitempty"`
	CompileHooks    []string                       `yaml:"compile_hooks,omitempty"`
	Types           []string                       `yaml:"types,omitempty"`
	View            WorkflowView                   `yaml:"view,omitempty"`
	ModelPolicy     StepAgentModelPolicyConfig     `yaml:"model_policy,omitempty"`
	Image           WorkflowImageConfig            `yaml:"image,omitempty"`
	Container       WorkflowContainerConfig        `yaml:"container,omitempty"`
	Workspace       WorkflowWorkspaceConfig        `yaml:"workspace,omitempty"`
	Dependencies    modeldependency.DependencySpec `yaml:"dependencies,omitempty"`
	Inputs          map[string]InputBinding        `yaml:"inputs,omitempty"`
	Vars            map[string]string              `yaml:"vars"`
	Compose         WorkflowComposeConfig          `yaml:"compose,omitempty"`
	Security        WorkflowSecurityConfig         `yaml:"security,omitempty"`
	Agent           StepAgentConfig                `yaml:"agent,omitempty"`
	Imports         []string                       `yaml:"imports,omitempty"`
	Inject          WorkflowInjectList             `yaml:"inject,omitempty"`
	Steps           []stepOrGroupYAML              `yaml:"steps"`
	Finally         []stepOrGroupYAML              `yaml:"finally,omitempty"`
}

type stepOrGroupYAML struct {
	group *asyncGroupYAML
	step  *Step
}

type asyncGroupYAML struct {
	Mode  string `yaml:"mode"`
	Tasks []Step `yaml:"tasks"`
}

var bannedWorkflowTopLevelKeys = map[string]string{
	"capability":       "top-level capability is no longer supported; choose resolver: explicitly and keep capability in package metadata only",
	"primitive":        "top-level primitive is no longer supported; choose resolver: explicitly",
	"default_runtime":  "default_runtime is no longer supported; use runtime:",
	"default_resolver": "default_resolver is no longer supported; use resolver:",
	"runtimes":         "runtimes: is no longer supported; use runtime:",
}

func rejectBannedWorkflowKeys(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind != yaml.MappingNode || len(n.Content)%2 != 0 {
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		k := strings.TrimSpace(n.Content[i].Value)
		if msg, ok := bannedWorkflowTopLevelKeys[k]; ok {
			return fmt.Errorf("%s", msg)
		}
	}
	return nil
}

func (s *stepOrGroupYAML) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode || len(n.Content)%2 != 0 {
		return fmt.Errorf("steps: each entry must be a mapping")
	}
	var keys []string
	for i := 0; i < len(n.Content); i += 2 {
		var k string
		if err := n.Content[i].Decode(&k); err != nil {
			return fmt.Errorf("steps: %w", err)
		}
		keys = append(keys, k)
	}
	hasGroup := false
	for _, k := range keys {
		if k == "group" {
			hasGroup = true
			break
		}
	}
	if hasGroup {
		if len(keys) != 1 {
			return fmt.Errorf("steps: entry with `group` must contain only the `group` key (got %v)", keys)
		}
		var aux struct {
			Group asyncGroupYAML `yaml:"group"`
		}
		if err := n.Decode(&aux); err != nil {
			return fmt.Errorf("steps: group: %w", err)
		}
		if aux.Group.Mode != "async" {
			return fmt.Errorf("steps: group.mode must be \"async\", got %q", aux.Group.Mode)
		}
		if len(aux.Group.Tasks) == 0 {
			return fmt.Errorf("steps: group.tasks must contain at least one task")
		}
		s.group = &aux.Group
		return nil
	}
	for _, k := range keys {
		if k == "skip_container" {
			return fmt.Errorf("steps: skip_container is no longer supported; use kind: host")
		}
	}
	st := new(Step)
	if err := n.Decode(st); err != nil {
		return fmt.Errorf("steps: %w", err)
	}
	if st.Blocking != nil && !*st.Blocking {
		return fmt.Errorf("steps: is_blocking: false is no longer supported on plain steps; use group: { mode: async, tasks: [...] }")
	}
	s.step = st
	return nil
}

func flattenSteps(items []stepOrGroupYAML) ([]Step, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]Step, 0, len(items))
	bFalse := false
	for _, it := range items {
		if it.group != nil {
			for _, t := range it.group.Tasks {
				// Default blocking is true when omitted; inside async group, omission means async.
				if t.Blocking != nil && *t.Blocking {
					id := strings.TrimSpace(t.ID)
					if id == "" {
						return nil, fmt.Errorf("steps: task inside group.mode: async cannot set is_blocking: true")
					}
					return nil, fmt.Errorf("steps: task %q inside group.mode: async cannot set is_blocking: true", id)
				}
				tt := t
				tt.Blocking = &bFalse
				out = append(out, tt)
			}
			continue
		}
		if it.step != nil {
			out = append(out, *it.step)
			continue
		}
		return nil, fmt.Errorf("steps: internal parse error (empty entry)")
	}
	return out, nil
}

// ParseWorkflowYAML unmarshals workflow config from YAML bytes (no imports).
// If the document contains imports:, use ParseWorkflowFromDisk with a readFile callback (see LoadWorkflow in infrastructure).
func ParseWorkflowYAML(data []byte) (*Workflow, error) {
	return ParseWorkflowFromDisk(data, ".", nil)
}
