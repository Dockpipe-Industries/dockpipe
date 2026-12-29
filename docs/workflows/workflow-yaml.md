# Workflow YAML (`config.yml`)

Save a project workflow at `workflows/<name>/config.yml`, then run it with
`dockpipe --workflow <name> --` from that project. Installed workflow packages are
also discoverable by name. Use `--workflow-file /path/to/config.yml` for an explicit
file instead of name lookup.

If you are new to authoring workflows, start with
[workflow-authoring.md](workflow-authoring.md). This page is the field reference;
examples are configuration patterns, not a list of preinstalled workflows.
See the [package model](../packages/package-model.md) for source/store precedence.

## Recommended mental model

For most users, the main concepts are:

- **workflow** — what should happen
- **step** — one host or container action inside that workflow
- **runtime** — where a step runs
- **resolver** — which tool/profile the step uses

Everything else is secondary:

- **`isolate`** is the low-level image/template override
- **`strategy`** is an advanced lifecycle wrapper

If you are writing a normal workflow, prefer thinking in terms of **steps + runtime + resolver** first.

## Defaults and overrides

Dockpipe uses a simple layering rule:

- top-level **`runtime`** and **`resolver`** set the **workflow default**
- step-level **`runtime`** and **`resolver`** **override** that default for one step
- **`isolate`** is the advanced low-level override when you need to pin the exact image/template

In practice, most workflows should:

1. set **`runtime`** and **`resolver`** once at the top
2. override them only on the few steps that genuinely differ
3. reach for **`isolate`** only when a step must pin a specific image/template rather than just a substrate/profile

**Profiles:** workflows select installed runtimes, resolvers and strategies by
name. They do not define new execution substrates. Keep tool integrations in
resolver packages; see the [architecture model](../concepts/architecture-model.md).

**Arbitrary-path workflow:** `--workflow-file <path>` accepts the same YAML shape.
Relative `run:` / `act:` paths resolve beside that file. Resolver definitions come
from the configured project/package lookup, not an arbitrary resolver folder beside
the file. Do not combine `--workflow` and `--workflow-file`.

**Validate:** use `dockpipe workflow validate workflows/hello/config.yml` from your
project. Validation checks YAML/schema structure; it does not install dependencies,
authenticate providers, execute commands or prove that a workflow will succeed.

**Terminology (same as the CLI):**

| Word | Meaning |
|------|---------|
| **run** | Host scripts *before* the container (paths under `run:`). |
| **isolate** | Low-level image or template override. Most workflows should start with **`runtime`** + **`resolver`** and only set **`isolate`** when they want to pin the exact image/template. |
| **image** | Optional image customization for Dockerfile-backed runs. Use **`image.packages.apt`** to declare Debian packages that Dockpipe installs into a derived image during package compile/build, instead of bloating every resolver image. Step-level **`image`** adds packages for that step only. |
| **act** | Follow-up after the main command (usually a **host** script; see **[../concepts/architecture.md](../concepts/architecture.md)** for in-container `DOCKPIPE_ACTION`). |
| **workflow** | This file: a named preset selected with **`--workflow <name>`**. |
| **strategy** | Optional **named lifecycle** wrapper: small **`KEY=value`** files beside the workflow under **`strategies/<name>`**, or under the project's **`strategies/<name>`**, define host scripts to run **before** and **after** the workflow body. See [Named strategies](#named-strategies) below. |
| **runtime** / **resolver** | **Runtime** selects where execution runs; **resolver** selects an installed tool integration. Built-in runtimes and configured project/package profiles supply these choices. See [Architecture model](../concepts/architecture-model.md) and [Isolation](../concepts/isolation-layer.md). |

**Learning path:** [../onboarding.md](../onboarding.md) · **[../concepts/architecture-model.md](../concepts/architecture-model.md)** · **[../concepts/isolation-layer.md](../concepts/isolation-layer.md)**.

---

## Single-command vs multi-step

| Mode | When | `config.yml` |
|------|------|----------------|
| **Single flow** | No `steps:` (or empty) | Top-level **`run`**, **`runtime`** / **`resolver`** (or advanced **`isolate`**), and **`act`** / **`action`** describe one run. This is the compact shorthand for simple workflows. |
| **Multi-step** | Non-empty **`steps:`** | Each list item is a **step**. A step is either a **container step** (default) or a **host step** (`kind: host`). The CLI argument after `--` can supply the **last** step’s command if that step has no `cmd`/`command`. Top-level **`run`** and **`act`** / **`action`** are not used in this mode. Optional **`finally:`** steps run after the main steps even when a step fails or the run is interrupted. |

Variable precedence for workflows is documented in **[CLI reference](../cli-reference.md)** (including explicit `--var` overrides and dotenv inputs).

### Image Packages

Workflow authors can declare extra Debian packages for container steps without changing the base
runtime or resolver image:

```yaml
resolver: codex
image:
  packages:
    apt:
      - golang-go
      - cargo

steps:
  - id: rust-check
    cmd: cargo test
    image:
      packages:
        apt:
          - rustc
```

Dockpipe materializes these declarations as a derived Docker image at package compile/build time.
Keep common inspection tools in resolver images; declare heavier project-specific toolchains here.

### Host Dependencies

Use `dependencies.host` when a workflow needs a host executable before it can run. Dockpipe checks
required dependencies before workspace/session mutation or step execution. If the command is missing
and the current host platform is supported, Dockpipe can run the package/workflow-authored install
command after explicit approval (`--yes`, `DOCKPIPE_APPROVE_PROMPTS=1`, or an interactive confirm).

These checks also apply to packaged child workflows and resolver workflow delegates.
A child selected before setup is admitted before the call site's setup scripts, and
that admitted configuration is used for execution. Ordinary resolver profiles may
still be created or updated by setup; a workflow delegate introduced this way is
checked after setup and before its child commands run. Optional dependencies retain
their normal nonblocking behavior.

Use `windows_feature` instead of `command` when a Windows tool requires an
optional Windows feature. Dockpipe checks the feature's enabled state and asks
before running a declared `install.windows` command. A missing required feature
blocks executable installers until it is enabled. Other platforms skip this
check. If Windows asks for a restart, complete it and rerun the workflow.

Use `windows_service` instead of either selector to require a registered
service. Dockpipe accepts a stopped service that starts on demand and offers
the declared installer if the service is absent. For example, a Docker setup
workflow can require `WslService` and offer the Microsoft WSL installer when
Windows only has a launcher. Use a separate run check to verify the Docker
engine responds after setup.

```yaml
platforms: [windows]
dependencies:
  host:
    - id: virtual-machine-platform
      windows_feature: VirtualMachinePlatform
      description: Required by the Docker Desktop WSL 2 backend
      install:
        windows: >-
          $process = Start-Process dism.exe -Verb RunAs -Wait -PassThru
          -ArgumentList '/Online','/Enable-Feature','/FeatureName:VirtualMachinePlatform','/All','/NoRestart';
          if ($process.ExitCode -eq 3010) { Write-Error 'Restart Windows and rerun Docker setup.' };
          exit $process.ExitCode
```

```yaml
platforms: [windows, deb]
dependencies:
  host:
    - id: act
      command: act
      description: Runs GitHub Actions workflows locally.
      install:
        windows: winget install nektos.act
        deb: sudo apt-get update && sudo apt-get install -y act
```

`command` is the executable name searched on `PATH`. `required` defaults to `true`; set
`required: false` to document optional tooling without failing preflight. Top-level `platforms`
may contain `windows`, `macos`, `linux`, `deb`, or `flatpak`; when set, Dockpipe blocks the workflow/package on
unsupported hosts and only offers installers on supported platforms. Every required host dependency
and host script must work on each declared platform. `install.<platform>` is an
author-provided shell command and must be treated as code. Host dependencies are not package graph
dependencies; use package `depends` for other Dockpipe packages.

For an approved installation of a missing tool, Dockpipe probes the leading
package manager with `--version` in its own execution environment. This covers
WinGet, Homebrew, npm, APT, Snap, DNF, Yum, RPM, APK, Pacman and Zypper.
For a leading `sudo`, Dockpipe probes only `sudo --version`. The approved
install command handles authentication and resolves the manager on the elevated
search path. This keeps password entry outside the probe timeout and avoids
requiring permission for a separate privileged version command. The install can
still fail if permissions, package availability or versions are incompatible.
Custom scripts and explicit `||` alternatives own their prerequisite checks. No manager is installed
automatically. After installation the target must resolve for the running user.

Flatpak is a distinct execution platform and does not implicitly satisfy `linux` or `deb`.
Distribution install hints are never offered inside Flatpak. The selected package can provide
executables under `assets/tooling/bin`; dependency preflight checks that directory first,
and package host scripts receive it at the front of their process-local `PATH`. Shared
libraries must use package-owned loader paths rather than changing global library search paths.

DorkPipe worker image packages, provider login and orchestration logging are package-owned settings. See [DorkPipe harness configuration](https://github.com/Dockpipe-Industries/dorkpipe/blob/master/docs/workflows/harness-configuration.md).

If a workflow grows beyond one simple run, prefer moving to **`steps:`** instead of piling more meaning onto top-level **`run`** / **`act`**.
Once you switch to **`steps:`**, move those fields onto the specific step that needs them.

Use **`finally:`** for teardown that must happen on failure paths as well. This pattern assumes the workflow supplies the two scripts:

```yaml
steps:
  - id: stack_up
    kind: host
    run: assets/scripts/start.sh

finally:
  - id: stack_down
    kind: host
    run: assets/scripts/stop.sh
```

### Host steps (`kind: host`)

Most steps are **container steps**. A step becomes a **host step** when you set **`kind: host`**.

For host steps, **`run:`** scripts execute on the host. Use **`kind: host`** when the step genuinely needs host-side behavior, such as:

- starting or stopping a local helper stack
- calling a host-only CLI
- launching a local GUI tool
- preparing files before a later container step

Host inline **`cmd`** / **`command`** uses the native OS shell by default:
Windows PowerShell (**`powershell.exe`**) on Windows, and Bash on Linux/macOS.
Set **`shell: bash`**, **`shell: powershell`**, or **`shell: pwsh`** to choose the
shell explicitly. **`powershell`** selects Windows PowerShell (**`powershell.exe`**)
and is only supported on Windows; **`pwsh`** selects PowerShell 7 on any host OS.
Dockpipe fails if the selected executable is unavailable, without choosing another
shell.

For host **`run`** / **`pre_script`** files, the filename preserves script semantics:
**`.sh`** uses Bash, and **`.ps1`** uses Windows PowerShell on Windows or **`pwsh`**
on Linux/macOS. Other extensions use the native OS shell. An explicit shell
must agree with a recognized script extension: a PowerShell shell cannot run
**`.sh`**, and Bash cannot run **`.ps1`**. Use **`shell: pwsh`** for a PowerShell 7
script on Windows. The same rules apply in async groups and **`finally`** steps.

Host `run:` files ending in `.py` use Python 3 directly when `shell` is omitted.
Windows searches `python3`, then `python`; Unix searches `python3`.
`DOCKPIPE_HOST_PYTHON_BIN` selects an absolute executable path. A present empty,
relative or unusable override fails without fallback. Python runs through the
same host observation, signal and cleanup lifecycle, without Git Bash. An explicit
`shell` retains its existing interpreter semantics. This inference applies to
script files, not inline `cmd` text.

On Linux, a host job launched without a controlling terminal or attached standard
terminal descriptors receives its own process group. Dockpipe forwards `SIGINT`,
`SIGHUP`, `SIGTERM`, and `SIGQUIT` received while waiting to that group, including
foreground subprocesses such as a shell's active command. The leader remains
unreaped until forwarding has stopped, so a later job cannot receive a signal
intended for the completed one. Terminal-attached jobs, or launches where terminal
absence cannot be verified, retain the existing process topology and direct-child
forwarding. This preserves interactive input and shell stop/resume behavior.

This is graceful signaling of the inherited job group, not a guarantee that
uncooperative processes terminate or that descendants which create a new session
or process group remain attached. It does not add a forced deadline, scan other
processes, or replace resource-specific cleanup. Normal workflow `finally` steps
still run through the existing workflow lifecycle after the host step returns.
Docker attach retains direct-child forwarding; other Unix hosts retain their
existing host signal behavior.

Windows host scripts enter a private job while suspended. Interruption or an
explicit execution-context cancellation retires that active job, joins the root
and drains actual output EOF before core cleanup continues. Cancellation remains
active when the root has exited but a descendant still holds an output writer.
After ordinary completion and genuine EOF, redirected children are released so
a script can launch a GUI/helper and return early. This also preserves ordinary
nonzero launcher exits; registered container cleanup still follows its existing
run-scoped policy.

Inherited native Windows environment keys are case-insensitive. Dockpipe
canonicalizes them before merging its host context so `Path` and `PATH` cannot
randomly replace one another when the process environment is built. Ordered
inherited duplicates use the last value. Authored `--env` and `--var` names
retain their case for container steps. Native child environment updates compare
keys case-insensitively on Windows; Unix environment keys remain case-sensitive.

**`shell`** is only valid on ordinary **`kind: host`** steps. Packaged workflow
calls, host built-ins, and container steps cannot set it. Container setup scripts
that export environment variables still use Bash; **`shell`** does not change
that environment-sourcing contract. Shell-specific inline syntax needs an
explicit shell when the workflow must behave the same across operating systems:

```yaml
steps:
  - id: list-files
    kind: host
    shell: pwsh
    cmd: Get-ChildItem -LiteralPath .

  - id: prepare
    kind: host
    run: assets/scripts/prepare.sh
```

If a host step starts sidecars or helper containers, the runner can clean them up after the step. The exact marker files and cleanup internals are engine behavior; workflow authors usually only need to know that host steps may register cleanup state under the project’s **`bin/.dockpipe/`** runtime state and that cleanup can be disabled with **`DOCKPIPE_SKIP_HOST_CLEANUP=1`** when a workflow wants to keep the sidecar alive deliberately.

| Variable | Meaning |
|----------|---------|
| **`DOCKPIPE_LAUNCH_MODE`** | Optional hint for **`vars:`** / templates — e.g. **`gui`** means the step opens a **GUI** on the host (desktop app, not a detached “server” process). Scripts can print clearer messaging; dockpipe still **waits on the host script** until it exits unless the script itself returns early. |
| **`DOCKPIPE_SKIP_HOST_CLEANUP`** | If **`1`** or **`true`**, the runner **skips** **`ApplyHostCleanup`** after the host script exits (escape hatch: you stop containers yourself). |

### Step working directory and scopes

Steps run from the source workdir by default. Use **`cwd: repo`** or **`cwd: source`** when
the step should start in the checkout. When a step writes generated files with simple relative
paths, set **`cwd: artifacts`**. This example assumes the workflow supplies `assets/scripts/normalize.sh`:

```yaml
steps:
  - id: normalize
    kind: host
    cwd: artifacts
    run:
      - assets/scripts/normalize.sh
```

Dockpipe creates the workflow artifact root under
**`bin/.dockpipe/workflows/<workflow>/artifacts`** and starts the step there. Scripts can write
ordinary relative paths such as **`ci-analysis/findings.json`** without polluting source control.
Scripts should write ordinary relative paths whenever `cwd` already puts them in the right root.
When a script needs an explicit generated path, use **`dockpipe scope`**. If a path must point back
into the checkout, make that explicit with **`dockpipe scope source`**.

When a step needs both worlds, keep **`cwd: repo`** and bind source/artifact scopes explicitly:

```yaml
steps:
  - id: doctor
    kind: host
    cwd: repo
    scopes:
      source: repo
      artifacts: artifacts
    run: assets/scripts/doctor.sh
```

In that form the process starts in the checkout, while `dockpipe scope` returns the current workflow
scope object, including `source_root`, `output_root`, and `dockpipe_bin`. Use
`dockpipe scope artifacts <path>` to resolve under the workflow artifact root.
Relative **`outputs:`** files resolve under the output/artifact scope, not the process cwd.

Durable package state uses the same primitive. It is owner-only OS state keyed by stable project
identity and exact package owner ID, outside disposable `bin/.dockpipe/**`:

```bash
dockpipe scope --package dorkpipe
dockpipe scope --package acme.tool settings.json
dockpipe scope workflow docs.orchestrate orchestrate
```

The package scope object includes the same durable path in `root` and `state_root`, plus `workdir`
and `dockpipe_bin`. Package caches, build products, scratch, and run evidence use
`PackageRuntimeDir` or shell SDK `dockpipe_sdk path package-runtime <owner-id> ...`; workflow
artifacts remain under workflow scope.

Resolver packages can expose resolver-owned paths through their profile, then scripts can read them
without hardcoding provider-specific environment names:

```bash
dockpipe scope resolver codex auth-dir
dockpipe scope resolver codex container-auth-dir
dockpipe scope resolver codex auth-mount-mode
dockpipe scope resolver codex assets-dir
```

DorkPipe extends scope references into agent context and access declarations, collectors and reusable role definitions. Those rules are owned by the [DorkPipe harness configuration](https://github.com/Dockpipe-Industries/dorkpipe/blob/master/docs/workflows/harness-configuration.md), not the generic path resolver.

Dockpipe also injects these variables for every step:

| Variable | Meaning |
|----------|---------|
| **`DOCKPIPE_SOURCE_ROOT`** | Absolute source workdir/repo root. Use this when a script running from artifacts needs to read project files. |
| **`DOCKPIPE_ARTIFACT_ROOT`** | Absolute generated artifact root selected by **`scopes.artifacts`**. |
| **`DOCKPIPE_OUTPUT_ROOT`** | Alias for the output/artifact scope used by `dockpipe scope`. |
| **`DOCKPIPE_STEP_CWD`** | Absolute directory Dockpipe uses as the process working directory for the step. |

---

## Top-level keys

| Key | Purpose |
|-----|---------|
| `name` | Workflow name used by execution and as the display fallback (defaults to the workflow folder name, e.g. `run`). Keep published identifiers stable. |
| `title` | Optional readable name for app and package discovery, independent of the stable name. |
| `description` | Optional one-line task summary printed after `name` (e.g. what this workflow is for). |
| `catalog_type` | Optional discovery type: `app`, `workflow`, `integration`, or `core`. Does not change the compiled package kind or execution. Use `app` for launchable applications. |
| `categories` | Optional purpose tags, such as `[ai, development]`: at most 16 unique lowercase slugs of at most 64 characters, starting with a letter. See [package metadata](../packages/package-model.md#names-descriptions-and-discovery). |
| `category` | Legacy **UI metadata**: `app` marks a launchable GUI/container IDE-style workflow. An explicit `catalog_type` takes precedence in the app; existing tools may still consume this field. |
| `vars` | Map of default env vars (merged if not already set; `--var` overrides). |
| `compose` | Optional Docker Compose settings for host built-ins such as `compose_up`, `compose_down`, and `compose_ps`. Fields: `file`, `project`, `project_directory`, `autodown_env`, `exports`, `services`. Compose runs inherit Dockpipe’s resolved environment and vault-injected vars directly. |
| `container` | Optional container mount defaults. Use this to override the primary host path bound at `/work` (`workdir_host`), set a default container subdirectory under `/work` (`work_path`), and declare extra bind mounts (`mounts`). Relative host paths resolve from the active source/workdir, not the packaged workflow asset directory. |
| `workspace` | Optional runtime-owned Git workspace/session lifecycle. Use `mode: managed` for a Dockpipe-owned session workspace, or `mode: bind` only when a workflow intentionally operates on the current checkout. |
| `security` | Optional container security policy. Select a core-owned `profile`, then apply bounded `network`, `filesystem`, and `process` overrides. This applies to container execution only; `kind: host` steps remain outside Docker policy. |
| `run` | String or list of host pre-script paths (project paths or paths under the workflow directory). Single-flow shorthand only; do not combine with `steps:`. Logical resolver script ids like `scripts/dorkpipe/...` must also have an explicit resolver dependency (`requires_resolvers`, `inject.resolver`, or workflow/step resolver selection). |
| `isolate` | Advanced low-level image/template override. Prefer **`runtime`** + **`resolver`** for the normal authoring path; use **`isolate`** when you need to pin the exact image/template. |
| `act` / `action` | Action script after the container command (when not using per-step act). Single-flow shorthand only; do not combine with `steps:`. |
| `runtime` | Main **where does this run?** field. Selects a built-in runtime or a profile from the configured project/package roots. Also acts as the default for steps unless a step overrides it. |
| `resolver` | Main **which tool/profile does this use?** field. Selects a tool profile from the configured project/package roots. Also acts as the default for steps unless a step overrides it. |
| `steps` | List of **steps** (multi-step mode). |
| `imports` | List of paths (relative to this file) to merge **before** this file: each imported file’s **`vars`** are merged (later files override), then **`steps`** from imports run **before** **`steps`** here. Circular imports are rejected. Requires loading from disk (not raw bytes-only parse). Use this when you want to change the authored workflow itself. |
| `inject` | Compile-closure dependencies only. Use this when compile needs extra workflows/packages/resolvers included, but you do **not** want to merge their YAML into this workflow. `inject.resolver` also counts as an explicit dependency for logical resolver script ids like `scripts/dorkpipe/...`. |
| `strategy` | Default **strategy name** when the CLI does **not** pass **`--strategy <name>`**. |
| `strategies` | Optional allowlist: if non-empty, the effective strategy (CLI **`--strategy`** or **`strategy:`**) must be one of the listed names. |
| `docker_preflight` | Default **true**. When **false**, the runner skips the Docker reachability check before **`steps:`** if **no** step uses the container. Use for **host-only** workflows whose **`run:`** / **`pre_script`** scripts do **not** invoke Docker. If a script calls **`docker`**, keep the default or the workflow may fail later. |
| `types` | Optional PipeLang type entrypoints used by tooling, catalog and app surfaces. Execution still runs through normal workflow YAML and env resolution. |
| `model_policy` | Optional AI model attempt, validation, and escalation policy for DorkPipe harnesses. Use this to express cheap/local attempts, stronger validation, and approval-on-cost escalation intent. |
| `view` | Optional authored app presentation layer. Define pages, sections, and ordered field paths over the typed model while keeping the underlying env contract unchanged. |

#### Harness model policy

`model_policy` carries model-selection and escalation intent for a compatible harness. The engine parses the declaration; provider-pool leasing, role sessions and worker scheduling are DorkPipe behavior. See [DorkPipe harness configuration](https://github.com/Dockpipe-Industries/dorkpipe/blob/master/docs/workflows/harness-configuration.md) for supported settings.

### `imports` vs `inject`

These two fields solve different problems:

- **`imports`** changes the workflow you are authoring by merging in other YAML
- **`inject`** changes what compile must include, but does **not** merge YAML

If you want more vars or earlier steps to become part of this workflow, use **`imports`**.

If you want compile/package closure to include additional workflows, packages, or resolver profiles without changing this workflow’s authored structure, use **`inject`**.

### `types` and `view`

Use `types:` when you want a workflow to expose a **typed model** to tooling.

Use `view:` when you want to control **how clients present that model**.

The intended split is:

- **PipeLang (`types:`)** defines data shape, nested objects, lists, defaults, and docs
- **workflow YAML (`view:`)** defines pages, sections, ordering, and field-path layout
- **workflow YAML (`view:`)** may also define an authored entry choice that writes to a model field and routes the user into the relevant page set
- **`vars:` / env names** remain the runtime contract consumed by the workflow itself

Minimal example:

```yaml
types:
  - ../../resolvers/qemu/models/QemuVmResolverConfig.pipe

view:
  entry:
    type: choice
    field: General.BootSource
    title: Windows VM Source
    options:
      - value: image
        label: Boot existing disk image
        pages: [image]
      - value: installer-iso
        label: Install from ISO
        pages: [install]

  pages:
    - id: image
      title: Existing Image
      sections:
        - id: media
          title: Existing Image
          fields:
            - Storage.Disk
    - id: install
      title: Install Media
      sections:
        - id: media
          title: Images And Media
          fields:
            - Storage.Cdrom
```

Rules:

- `types:` is optional. Workflows without it remain plain YAML/env workflows.
- `view:` is optional. When omitted, clients may fall back to the older flat/tree rendering.
- `view.entry` is optional. Use it when the app should ask a high-level question first and route to the relevant settings pages.
- `view.entry.field` points at a typed model field path, and the chosen option writes that value back into the model/env contract.
- `view.entry.options[].pages[]` and `view.entry.options[].next` describe which page ids should be shown after that choice.
- `view.sections[].fields[]` contains **field paths** into the root typed model, such as `General.BootSource`.
- `view:` is a **presentation** layer only. It does not replace `vars:` or create a second runtime binding mechanism.
- Invalid field paths should be ignored/pruned by tooling rather than breaking workflow execution.

For PipeLang details, see **[../concepts/pipelang.md](https://github.com/Dockpipe-Industries/pipelang/blob/master/docs/concepts/pipelang.md)**.

### `security`

Use `security` to express container hardening intent without dropping to raw Docker flags.

Recommended shape:

```yaml
security:
  profile: secure-default
  network:
    mode: offline
  filesystem:
    root: readonly
    writes: workspace-only
  process:
    user: non-root
    pid_limit: 256
```

Public authoring fields:

- `profile`: `secure-default` | `internet-client` | `build-online` | `sidecar-client`
- `network.mode`: `offline` | `restricted` | `allowlist` | `internet`
- `network.allow`, `network.block`: destination patterns for allowlist/restricted intent
- `filesystem.root`: `readonly` | `writable`
- `filesystem.writes`: `workspace-only` | `declared`
- `filesystem.writable_paths`, `filesystem.temp_paths`
- `process.user`: `auto` | `non-root` | `root`
- `process.pid_limit`
- `process.resources.cpu`, `process.resources.memory`

Dockpipe compiles this into an effective runtime policy manifest and derives the actual enforcement mode there. Public workflow YAML does **not** set raw Docker security options or the low-level network enforcement mechanism directly. See **[../security/security-policy.md](../security/security-policy.md)** for the policy model.

### `workspace`

Use `workspace` when a workflow should run inside a runtime-owned Git session instead of letting
agents or package scripts own Git lifecycle commands.

```yaml
workspace:
  repo: /path/to/your/project
  mode: managed
  lifecycle:
    branch_prefix: ai
    branch: feature/reporting
    checkpoint: auto
    publish: review
```

Public fields:

- `repo`: an existing local source directory, or a logical identity for the current source directory. This field does not clone a remote URL.
- `mode`: `managed` or `bind`. `managed` is preferred and creates a Dockpipe-owned session
  workspace; `bind` opts into the current checkout.
- `base`: optional base ref for the session branch; defaults to `HEAD`.
- `storage`: optional advanced implementation hint: `worktree`, `volume`, or `clone`.
  `volume` creates a Docker named volume for container `/work` while keeping a managed Git
  worktree as the checkpointable source of truth. `clone` is reserved for future distributed
  workers.
- `lifecycle.branch_prefix`: branch prefix for the runtime-created session branch; defaults to `ai`.
- `lifecycle.branch`: exact session branch name. Use this when a repository has a required branch
  naming convention; it overrides the `branch_prefix` + session-id derived branch name. The session
  id remains a separate safe metadata key.
- `lifecycle.checkpoint`: `manual`, `auto`, or `step`.
- `lifecycle.publish`: `none`, `branch`, or `review`.

Current implementation:

- `mode: managed` creates a runtime-owned Git worktree under `bin/.dockpipe/sessions/<id>/workspace`
  and runs the workflow from that workspace.
- `mode: managed` plus `storage: volume` creates a runtime-owned Docker volume and mounts it at
  `/work` for container runs. The runner overlays the worktree into the volume before each
  container run and overlays volume changes back into the worktree after the run for checkpoints.
- `mode: bind` checks out a runtime-created session branch in the current source checkout.
- Dockpipe writes session metadata and event logs under `bin/.dockpipe/sessions/<id>/`.
- Runtime lifecycle operations now include `CreateSessionBranch`, `CheckpointSession`,
  `SyncSession`, `PublishSession`, `ArchiveSession`, `CreateWorkerLease`, and
  `ReleaseWorkerLease`.
- Agents should request lifecycle transitions through Dockpipe behavior; they should not run raw
  Git commands such as `git commit`, `git pull`, or `git push`.

The long-term architecture is documented in **[../runtime/git-runtime-sessions.md](../runtime/git-runtime-sessions.md)**.

---

## Named strategies

**Strategies** are reusable before/after wrappers for a workflow run. Use them when multiple workflows should share the same lifecycle behavior, such as worktree setup or commit-on-success.

Project definitions live under **`strategies/`**; a workflow can supply its own **`strategies/`** directory beside `config.yml`. Built-in `commit` and `worktree` fallbacks use library-owned Git hooks.

The CLI **`--strategy`** overrides YAML **`strategy:`**. For the selected value, an explicit file path is resolved first (relative to the project when not absolute). Named lookup checks the workflow’s **`strategies/<name>`**, then the project’s **`strategies/<name>`**, then the built-in `commit`/`worktree` fallback. See [strategy resolution](../../src/lib/application/strategy.go).

**File format** (`KEY=value`, `#` comments):

| Key | Meaning |
|-----|--------|
| `DOCKPIPE_STRATEGY_BEFORE` | Comma-separated repo-relative script paths (under **`scripts/…`** from repo root, or paths relative to the workflow template dir), run **in order** on the host before **`run:`** / the container / **`steps:`**. |
| `DOCKPIPE_STRATEGY_AFTER` | Same, run **after** the workflow body completes successfully (exit **0**). Bundled **`scripts/commit-worktree.sh`** is treated like today’s commit-on-host path (single commit, no duplicate with workflow **`act:`** when the strategy owns commit). |
| `DOCKPIPE_STRATEGY_KIND` | Optional tag (e.g. `git`) for documentation only. |

**Built-in fallback names** (no installed core package required):

| Name | Role |
|------|------|
| **`worktree`** | **`before`:** `scripts/clone-worktree.sh` · **`after`:** `scripts/commit-worktree.sh` — clone/worktree on the host, then resolver-driven isolate, then commit. There is **no** separate bundled workflow for this; add **`strategy: worktree`** to **your** `workflows/<name>/config.yml` (or **`--workflow-file`**). |
| **`commit`** | **`after`:** commit only — e.g. **`run`** workflow. |

**Example** (your repo, e.g. **`workflows/my-ai/config.yml`**):

```yaml
name: my-ai
strategy: worktree
strategies: [worktree, commit]
resolver: claude
```

Then: **`dockpipe --workflow my-ai --resolver claude --repo https://github.com/you/repo.git -- claude -p "…"`**

Do **not** list **`clone-worktree.sh`** in **`run:`** when **`worktree`** already provides clone (dockpipe will error). Do **not** duplicate bundled **`act:`** commit with the same strategy **`after`** hook.

---

## Step fields

Each **`-`** under `steps:` is one step (or a **`group`** wrapper — see [Async groups](#async-groups-parallelism) below).

| Key | Purpose |
|-----|---------|
| `id` | Optional. Used in stderr logs (e.g. `[merge]` lines). If omitted, logs use `step 1`, `step 2`, … |
| `cmd` / `command` | Shell command line for this step. In a **container** step it runs inside the container. In a **host** step it uses the native OS shell unless `shell` selects another shell. |
| `shell` | Host-step shell override: `bash`, `powershell` (Windows PowerShell), or `pwsh` (PowerShell 7). Script extensions `.sh` / `.ps1` retain their shell family; conflicting overrides are rejected. Not valid for container, packaged workflow, or host built-in steps. |
| `run` | String or YAML list: host scripts for a host step, or host pre-scripts before a container step. Logical resolver script ids like `scripts/dorkpipe/...` require an explicit resolver dependency instead of relying on workflow-package fallback. |
| `pre_script` | Single extra pre-script path (in addition to `run`). |
| `isolate` | Template/image for this step (falls back to workflow / CLI / **core** runtime profile). |
| `kind` | Step kind. Use **`container`** (default) for normal isolated execution, or **`host`** for host-side actions. |
| `cwd` | Step working directory. Omit or use **`source`** / **`repo`** for the checkout; use **`artifacts`** for this workflow's generated artifact root. |
| `scopes` | Optional `{ source, artifacts }` binding for path roots. Use `source: repo` plus `artifacts: artifacts` when the process should run in the checkout but generated output should stay in workflow state. |
| `runtime` | Optional built-in or configured runtime profile name (same as CLI **`--runtime`**). Overrides the workflow default for this step. Not meaningful on `kind: host` steps. |
| `resolver` | Optional **resolver** profile basename (same as CLI **`--resolver`**). Overrides the workflow default for this step. Not meaningful on `kind: host` steps. Do **not** use it for packaged workflow calls. |
| `workflow` | Marks this as a **packaged workflow step**. This is the **child workflow name** to run. |
| `package` | Required for a **packaged workflow step**. This is the **child workflow namespace** and must match the nested workflow’s **`namespace:`** in **`config.yml`** (resolution uses the configured project/package workflow sources). |
| `act` / `action` | Action script for this step. Do not combine this with packaged workflow steps. |
| `vars` | Per-step env map (merged for that step; `--var` keys can be “locked”). |
| `inputs` | Typed input bindings. On normal steps these resolve against the caller workflow model; on packaged workflow steps they resolve against the child packaged workflow model. |
| `agent` | Optional agentic step declaration consumed by DorkPipe-owned scripts/tooling. Use this to declare startup prompt, accessible paths, model knobs, seeded worker profiles, and orchestration fanout directly in `config.yml`. |
| `container` | Optional step-level container mount override. Use this on container steps to change the primary `/work` bind for one step, change its working subdirectory under `/work`, or add extra bind mounts without affecting the whole workflow. |
| `security` | Optional step-level container security override. Use this only on container steps when one step needs a different profile or tighter `network` / `filesystem` / `process` settings than the workflow default. |
| `outputs` | Path to a **dotenv-style** file (`KEY=value` lines) written by the step; merged into env for **later** steps. Relative paths resolve under `DOCKPIPE_OUTPUT_ROOT`, not the process cwd. This is the normal way one step passes values forward to later steps. |
| `capture_stdout` | Compatibility field accepted by the schema/model. The current runner does not tee stdout to this path. |
| `manifest` | Compatibility field accepted by the schema/model. The current runner does not write a step receipt to this path; use the runtime operation log for implemented lifecycle records. |
| `is_blocking` | Default **`true`**. Keep this at its default on normal steps. Async work should use an explicit **`group: { mode: async, tasks: [...] }`** entry instead. |
| `host_builtin` | Optional engine-owned host action for `kind: host` steps. Supported values: `package_build_store`, `compose_up`, `compose_down`, `compose_ps`. Compose built-ins require top-level `compose.file`. |

Step-level `security` follows the same shape as top-level `security`, but it applies only to that one container step. It is not meaningful on `kind: host` steps, and packaged workflow steps should keep their policy inside the child workflow instead of trying to override it from the parent.

Step-level `container` follows the same shape as top-level `container`:

- `workdir_host`: host path to bind at `/work`
- `work_path`: relative container cwd under `/work`
- `mounts`: additional `{ host, guest, mode }` bind mounts, where `mode` is `ro` or `rw`

Like `security`, this is only meaningful on container steps. Dockpipe rejects `container:` on `kind: host` steps and on packaged workflow-call steps.

### Agentic steps (`agent`)

`agent` is an optional declaration for a compatible package harness. It carries prompt text, context inclusion, accessible-path hints, read/write/deny declarations, model settings, model policy and orchestration data. The generic engine parses this data; it does not itself launch AI workers or enforce agent access declarations as an operating-system sandbox.

Use the selected harness's documented resolver/scripts to consume these fields. DorkPipe role discovery, tasks, concurrency, materialized outputs and approved artifact application are described in [DorkPipe harness configuration](https://github.com/Dockpipe-Industries/dorkpipe/blob/master/docs/workflows/harness-configuration.md). Container mounts and the runtime security policy still determine the process's actual filesystem access.

### Step state flow

For most step-based workflows, the normal pattern is:

1. a step runs
2. it writes values to **`outputs`**
3. later steps see those values in their environment

If you are trying to pass state from one step to another, start with **`outputs`** before inventing custom temp-file or wrapper conventions.

### Host step shape

For normal **`kind: host`** steps, keep the shape simple:

- use **`cmd`** when you want a host shell command
- use **`run`** / **`pre_script`** for host-side setup scripts
- use **`host_builtin`** for engine-owned host actions such as Compose lifecycle or package store build

Do **not** put **`runtime`**, **`resolver`**, or **`isolate`** on a host step. Those fields are for containerized execution.

All keys use **snake_case** in YAML (e.g. `is_blocking`, not `isBlocking`).

### Compose lifecycle example

```yaml
name: stack-demo
compose:
  file: assets/compose/docker-compose.yml
  project: dockpipe-dev
  project_directory: ../../..
  autodown_env: STACK_AUTODOWN
  exports:
    OLLAMA_HOST: http://host.docker.internal:11434
  services: [proxy]

steps:
  - id: stack_up
    kind: host
    host_builtin: compose_up

  - id: stack_status
    kind: host
    host_builtin: compose_ps

  - id: stack_down
    kind: host
    host_builtin: compose_down
```

If `compose.autodown_env` is set, `compose_down` is skipped when that env resolves to `0`, `false`, `no`, or `off`.

If `compose.exports` is set, those `KEY=value` pairs are merged into Dockpipe’s workflow environment after a successful `compose_up` or `compose_ps`. That makes them available to later steps without an extra env-file layer.

---

## Async groups (parallelism)

**Mental model:** several steps run **concurrently**, then **one merge**, then the **next blocking** step runs with the merged env.

Prefer the explicit **`group: { mode: async }`** form when authoring new workflows. It is easier to read and reason about than relying on adjacency alone.

| Concept | Meaning |
|---------|---------|
| **Async group** | Use a single list entry **`group: { mode: async, tasks: [...] }`**. This is the supported async authoring form. |
| **Join point** | The **next** step with **`is_blocking: true`** (or default). It waits until **every** async member has finished. |
| **Inputs** | Each async member sees env from the **last blocking barrier** only, plus its own `vars` / pre-scripts — not siblings’ live env. |
| **Outputs** | After **all** async members finish, each member’s **`outputs:`** file is merged in **declaration order**. Same key → **later** step wins (same as sequential steps). |
| **Merge logging** | On collision during that merge, stderr shows: `[dockpipe] [merge] variable "KEY" overwritten by … (previously set by …)`. |

**Rules:**

- Within one async group, each step needs a **distinct** `outputs` **path** (duplicate paths are rejected).
- Host **commit-worktree** action cannot be used **inside** an async group.
- `kind: host` steps in a group only contribute at **merge** time (their `outputs` file).

### Recommended async form (`group`)

The entry must contain **only** the key `group` (no `cmd` beside it).

```yaml
name: parallel-demo
runtime: dockerimage
isolate: alpine:3.22

steps:
  - id: setup
    cmd: echo ready
    is_blocking: true

  - group:
      mode: async
      tasks:
        - id: task_a
          cwd: artifacts
          cmd: sh -c 'echo BRANCH=a > out-a.env'
          outputs: out-a.env
        - id: task_b
          cwd: artifacts
          cmd: sh -c 'echo BRANCH=b > out-b.env'
          outputs: out-b.env

  - id: join
    cmd: sh -c 'echo $BRANCH'
    is_blocking: true
```

Inside `tasks:`, omitting `is_blocking` means **async** (forced non-blocking). **`is_blocking: true` inside `tasks`** is **invalid** and errors.

**Do not** nest another `group` inside `tasks`; nested groups are unsupported. Run `dockpipe workflow validate` to catch schema errors rather than relying on permissive YAML decoding.

Plain-step **`is_blocking: false`** is no longer accepted. If you want parallelism, wrap those tasks in an explicit **`group`** entry.
---

## Chaining without `steps:`

Multiple **`dockpipe`** runs with the same **`--workdir`** are valid (fresh container each time). Example:

```bash
dockpipe --workdir "$R" -- make lint && dockpipe --workdir "$R" -- make test
```

Pipe stdout between runs if needed. Prefer **`steps:`** in **`config.yml`** when one workflow should own order, **`outputs:`**, and optional parallelism.

---

## Try a complete example

Follow [Your first workflow](../onboarding.md) to create `hello` in your own project,
or [Workflow authoring](workflow-authoring.md) for container, host and output
examples. Run only workflows you have created or installed:

```sh
dockpipe workflow validate workflows/hello/config.yml
dockpipe --workflow hello --
```

Dockpipe's own CI and documentation workflows are contributor automation; they
are not prerequisites or guaranteed contents of an installed package catalog.

## See also

- [CLI reference](../cli-reference.md): flags and project selection.
- [Package quickstart](../packages/package-quickstart.md): discover and install packages.
- [Architecture model](../concepts/architecture-model.md): workflow, runtime, resolver and strategy.

### Packaged workflow step

Use a packaged workflow call directly on the step:

```yaml
steps:
  - id: child
    workflow: child-name
    package: acme-team
    inputs:
      General.Mode: fast
```

That is the explicit nesting form. Do not write `runtime: package`.

When the child workflow publishes `types:`, `inputs:` on the parent step uses the child model. This lets a
package expose stable field paths and editor help while still exporting the env names its scripts consume.

### Secret environment selection

Top-level `vault: environment` loads the named resolver-backed environment selected by `--secret-environment NAME` or `secrets.environment` in project configuration. `vault: op` retains template injection; `vault: none` disables both. Bindings explicitly select which variables enter the workflow. Configuration and provider examples are in [Secret environments](../runtime/vault.md).

#### Select remote bindings

Existing workflows forward nothing. To preview a selection, start with a workflow such as
`workflows/demo/config.yml` and a private project configuration that defines
`secrets.environments.development.bindings.TOKEN` in `dockpipe.config.json`.

```yaml
name: demo
vault: environment
docker_preflight: false
steps:
  - kind: host
    run: verify.sh
```

Place an executable `verify.sh` beside the workflow. Add one top-level field to
the entry workflow to select the binding.

```diff
 vault: environment
+forward_secrets: {environment: development, bindings: [TOKEN]}
```

From the project root, preview the edited workflow with
`dockpipe remote submit --node worker --id demo --workflow-file workflows/demo/config.yml --dry-run`.
For the original workflow, append `--secret-environment development --forward-binding TOKEN`
to the same command. Repeat `--forward-binding` for each additional name. Both forms require
`vault: environment`. Mixing them fails, even for identical selections. Use distinct variable
names ignoring case. Provider settings and references stay in the project configuration.

Selecting bindings never authorizes a provider read. A local run of a workflow declaring
`forward_secrets` fails instead of loading the full local environment. Use a paired worker
and [review both grants](../runtime/remote-nodes.md#forward-selected-development-bindings).
Ordinary workflows without a selection retain their existing vault behavior.

## Visual authoring and the document bridge

The Dockpipe app's **Workflows → Workflow studio** edits ordinary workflow YAML. Its
first canvas supports ordered commands, script commands, packaged workflow calls,
and explicit async groups. The YAML tab retains advanced settings; saving uses
`dockpipe workflow validate` and running uses the app's existing session path.
Canvas coordinates are local editor preferences and have no execution meaning.

`dockpipe workflow document` is a non-executing stdin/stdout tooling bridge. It reads
one JSON object containing `source` (the YAML string) and optional `edits`, returning
`source` and a JSON `document` projection. With no edits, source bytes are unchanged.
It never saves files, resolves imports, launches commands, or substitutes validation.

Each edit has `operation` and `path` (an array of mapping keys/decimal sequence indices).
`set` replaces an existing value or adds a mapping key; `append` adds to a sequence;
`remove` removes a key/item; `move` relocates an item to `destination` in the same
sequence. `set` and `append` supply a JSON `value`. Unedited YAML nodes and comments
are retained. Root replacement, duplicate/non-string keys, anchors/aliases, and
multiple YAML documents are rejected rather than silently transformed.

The interactive bridge accepts at most 1 MiB of source, 128 edits, 8192 YAML nodes,
and 64 nesting levels, within a 6 MiB JSON request. These are editor capacity limits,
not new workflow execution limits. Parsing or editing errors produce no successful
response and change no file. The app bounds responses to 8 MiB and cancels
CLI operations after 30 seconds or on explicit cancellation.

`dockpipe scope resolver <name> assets-dir` resolves package-owned assets from installed resolver directories/archives or configured authoring trees. A resolver may supply `config.yml` and assets without an execution `profile` when its `package.yml` explicitly declares `kind: resolver`; `config.yml` alone does not identify a resolver, even under `resolvers/`. Auth/config fields still require a profile. Package engine compatibility is checked before archive extraction or asset access. Unsafe resolver names, missing assets and legacy flat profiles fail. Callers should use this path instead of reconstructing extraction-cache locations.


## Inline PipeLang host control

A root `control` mapping opts a workflow into embedded PipeLang orchestration.
The source is compiled by the explicitly selected installed PipeLang SDK; Dockpipe
supplies typed `inputs` and named `steps`. This is trusted host workflow code,
with native host execution authority. It is separate from the deferred sandboxed
pure-expression/WASM proposal. Linux amd64 has native normal/sanitizer proof;
Windows VM compilation, default/skip/failure/interruption with independent
finally, and compiler-free package relocation also pass. The Windows proof uses
the original PowerShell 5 fixture. Physical Windows 11 and macOS qualification
remain separate. See the active [qualification status](../agents/tasks/inline-pipelang-workflows/host-control.md)
for current limits and continuation work.

```yaml
name: controlled-build
vars:
  BUILD_ALL: "false"
  BUILD_MODE: "OFF"
control:
  schema: 1
  kind: host
  source: |
    if (inputs.allProfiles) {
        foreach (string mode in inputs.profiles) {
            try steps.build.Run(mode);
        }
    } else {
        try steps.build.Run(inputs.selectedProfile);
    }
  inputs:
    allProfiles: {type: bool, env: BUILD_ALL}
    selectedProfile: {type: string, env: BUILD_MODE}
    profiles: {type: List<string>, value: ["OFF", "ON"]}
  limits:
    max_calls: 128
    compute_timeout_seconds: 5
steps:
  - id: build
    kind: host
    run: assets/scripts/build.sh
    control:
      parameters:
        - name: mode
          type: string
          env: BUILD_MODE
finally:
  - kind: host
    run: assets/scripts/cleanup.sh
```

`source` must be a literal YAML block (`|` or `|-`), at most 65536 UTF-8 bytes,
without NUL. Folded/quoted scalars, aliases, merges, explicit tags and unknown
fields in control mappings fail validation. `schema: 1` and `kind: host` are
required. PipeLang's compiler owns language semantics, including `if`, `foreach`
and `try`. Calls are synchronous: `try steps.build.Run(mode);` invokes the
ordinary step dispatcher and propagates failure or cancellation. The framework
supplies the enclosing `Result<void,string>` method and its final success return;
no `await` is needed.

Body steps retain ordinary runtime, resolver, package and host declarations.
Each needs a unique ASCII identifier (`[A-Za-z_][A-Za-z0-9_]*`, at most 64
characters); there must be 1–128 body steps. Async groups and nonblocking body
steps are unavailable in this profile. YAML imports cannot contain or accompany
root control. Core cleanup executes `finally` independently of the control body;
cleanup steps have no control parameters or callable `steps` entries. The
controller's cancellation context reaches each active host-script, inline-command
and sourced pre-script callback through call-local execution adapters. Core finally
retains the parent execution context. Sourced pre-scripts capture their environment
privately. Linux terminal-free cancellation, inherited output and independent
cleanup pass native tests; Windows Bash sourcing remains unqualified because the
retained test VM has no Bash. On Unix topologies without owned descendant custody,
cancellation aborts capture and reports unproven descendant closure. The inherited
sourced-output capture contract still has no byte limit.

### Inputs and step arguments

`control.inputs` declares at most 64 identifier-named fields. Each declares
`type: bool`, `int`, `string` or `List<string>` and exactly one explicit `value`
literal or nonempty `env` reference. False, empty strings and empty lists are
valid literals. The controller receives an immutable typed input snapshot; it
does not inherit the workflow environment. Environment references parse strict
`true`/`false` booleans, canonical signed 64-bit integers, UTF-8 strings, or JSON
arrays of strings. No implicit environment binding or string interpolation takes
place in source. Strings are at most 65536 UTF-8 bytes without NUL; string lists
have at most 256 elements. The runtime also bounds the complete input frame.

A step's ordered `control.parameters` list defines its generated `Run` arguments.
Each parameter has a unique identifier `name`, scalar `type` (`bool`, `int` or
`string`), and unique portable uppercase `env` key. There are at most 16
parameters per step. `DOCKPIPE_*`, `LD_*`, `DYLD_*`, `PATH`, `HOME`, `USERPROFILE`,
`SYSTEMROOT`, `COMSPEC`, `BASH_ENV` and `ENV` are reserved. Arguments cross this
explicit data-to-environment boundary; they are not shell source. A differing
value cannot override an explicitly locked caller binding.

Workflow `vars` supply defaults while inherited environment and explicit `--var`
values retain existing precedence. For the example, `--var BUILD_ALL=true`
selects both modes. Do not also lock `BUILD_MODE` to one value when requesting
both. Legacy `outputs: file.env` still merges string values for later steps;
this first profile has no typed step-output API and does not mutate the control
input snapshot.

### Build, admission and budgets

Build explicitly before running:

```sh
dockpipe workflow build-control ./config.yml \
  --sdk /absolute/installed/pipelang-sdk \
  --sdk-sha256 <verified-sdk-manifest-sha256> \
  --workdir /absolute/project
```

See [CLI build options](../cli-reference.md#workflow-control-build). The installed
SDK and CMake produce a native controller binary cached per workdir, definition
and platform. Run verifies the artifact before effects. Missing, stale or tampered
artifacts return `build_required`; run never invokes a compiler, downloads tools,
JIT-compiles source or silently repairs the cache. Rebuild explicitly after
changing source, declarations or build identities. Portable package artifact
bundling is planned and is not yet a qualified distribution path.

`limits.max_calls` defaults to 128 and allows at most 4096 callback attempts.
`limits.compute_timeout_seconds` defaults to 5 and allows at most 60 seconds of
controller computation; zero selects the default for either field. The compute
clock pauses while an ordinary step runs, and that step retains its existing
lifetime policy. The fixed SDK source execution budget is 65536 and is not a YAML
setting. All callback attempts count against the call budget; protocol violations
are fatal. These bounds govern orchestration and do not sandbox trusted host code.

### Pinned host executable

```yaml
steps:
  - id: verify
    kind: host
    cwd: repo
    host_builtin: trusted_executable
    executable:
      path_env: VERIFIER_BIN
      sha256_env: VERIFIER_SHA256
      args: ["verify", "runtime"]
```

Provision a standalone executable with an absolute path and an independently
reviewed lowercase SHA-256 in the DockPipe process environment. Workflow
variables and step outputs cannot supply or change those bindings. Use up to
128 literal arguments of at most 4096 bytes each. No shell expansion occurs.
The host uses its normal authorization, observation and cancellation path.
It checks a private copy of a regular executable up to 64 MiB and runs that
copy. Tools must support relocation and obtain data paths explicitly.
The digest authenticates the executable only. Host workflows still require
trusted authors, inputs, shared libraries and environment.

The OS loader receives a native program. Script files are rejected, including
executable files with a shebang. The host supplies `DOCKPIPE_STEP_OUTPUTS_FILE`
from the workflow's output scope. Package manifests may set `test.script`
to a YAML workflow. DockPipe runs that workflow with the current CLI and
package context. Existing script hooks retain their interpreter behavior.
