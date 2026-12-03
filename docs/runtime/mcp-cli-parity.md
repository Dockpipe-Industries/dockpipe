# DockPipe CLI and desktop coverage through MCP and REST

[The route inventory](mcp-parity.md) maps each exposed tool to its versioned
REST route and SDK method. This crosswalk starts at the CLI dispatcher and
records the agent entry point and remaining qualification per command family.
Command families with several native operations identify the available
operations individually. **Reviewed argv** means the caller can prepare exact
arguments through `dockpipe.cli.prepare`, get operator approval, and dispatch
through `dockpipe.cli.run`. It identifies the invocation path. Platform or
operation-specific evidence appears in the last column.

## Dispatcher crosswalk

| CLI family | Agent entry and authority | Qualification and gaps |
| --- | --- | --- |
| `init` | Reviewed argv for project or workflow creation, with the serving workspace selected by the operator | Exact argv plumbing is covered. Initializing and migrating project state through MCP still needs a fixture. |
| `action` | Reviewed argv for the native script scaffold | Native scaffold output and overwrite semantics need qualification. |
| `pre` | Reviewed argv for the native pre-script scaffold | Native scaffold output and overwrite semantics need qualification. |
| `template` | Reviewed argv for the native template scaffold | Native scaffold output and overwrite semantics need qualification. |
| `windows` | The operator activates the native WSL bridge and runs its diagnostics under the installed Windows service identity | An authorized agent can receive the result after the operator completes native setup. Windows qualification remains open. |
| `workflow` | `dockpipe.workflow.workspace.validate` for saved YAML and imports, `dockpipe.workflow.document.edit` for buffer edits, `dockpipe.catalog.list` for discovery, and `dockpipe.workflow.workspace.prepare_run` for reviewed local and paired execution. Clone, test, and control build currently use reviewed argv. | Validation, editing, planning, and saved runs have Linux fixtures. The Linux installed-CLI fixture verifies approved workflow tests, success and failure, and reconnect to the shared monitor. Typed workflow test source review, paired workflow tests, package-backed execution, clone, and control build remain open. |
| `environment` | `dockpipe.environment.generate`, `dockpipe.environment.validate`, `dockpipe.environment.show`, `dockpipe.environment.presets`, `dockpipe.environment.status`, and `dockpipe.environment.save` for definitions. `dockpipe.environment.prepare_apply` and `dockpipe.environment.apply` bind saved source to an approved run. | Linux draft and workflow-backed apply fixtures pass. Native VM/container lifecycle, guest enrollment, blue/green mutations, and networking remain open. |
| `mcp` | `dockpipe.mcp.registry.search`, `dockpipe.mcp.registry.versions`, and `dockpipe.mcp.registry.show` for registry reads. `dockpipe.mcp.config.validate` and `dockpipe.mcp.bundle.inspect` for local inspection. The operator hosts the listener using `mcp serve`. | Registry transport and local inspection fixtures pass. Configuration mutation, bundle installation, imported-server execution, and live registry qualification remain open. |
| `catalog` | `dockpipe.catalog.list` for workflow and runtime metadata within the serving workspace | Linux fixture compares CLI, REST SDK, and MCP results. Per-platform catalog qualification remains open. |
| `pipelang` | Reviewed argv for check, compile, invoke, and materialize | Typed PipeLang operations and installed SDK qualification remain open. |
| `doctor` | Reviewed argv for native diagnostics. `dockpipe.remote.setup.status` provides the scoped pairing handoff and `dockpipe.system.snapshot` provides local telemetry. | Those typed reads have fixtures. A full native doctor run through all transports needs qualification. |
| `test` | Reviewed argv for the aggregate, package-only, and workflow-only test modes | Test result parity across the CLI, SDK, and MCP needs qualification. |
| `runs` | `dockpipe.run.list`, `dockpipe.run.get`, `dockpipe.run.events`, and `dockpipe.run.monitor` for service-owned records | Reconnect and restart are covered for retained service records. The desktop Activity view, arbitrary native run directories, and detailed operation event logs remain open. |
| `result` | Reviewed argv for emitting an explicit operation result. `dockpipe.run.get` and `dockpipe.run.events` expose service results and lifecycle. | Agent reads are qualified. Emission to native event sinks through this route needs qualification. |
| `session` | Use DockPipe's managed session controls. Give the operator the session ID, branch, reviewed commit or checkpoint request, and intended destination for lifecycle actions. `dockpipe.git.publish` applies to reviewed project publication. | Session and project Git contracts are distinct. Typed session list, inspect, switch, checkpoint, and publication parity remain open. |
| `git` | `dockpipe.git.read`, `dockpipe.git.write`, and `dockpipe.git.publish` for scoped local capabilities. `dockpipe.git.remote.prepare` followed by `dockpipe.remote.submit` for paired repositories. | Local and paired fixture coverage exists. Each branch, conflict, tag, and hosting review operation still needs installed cross-platform qualification. |
| `files` | `dockpipe.files.read` and `dockpipe.files.write` for local workspace operations. `dockpipe.files.remote.prepare` and `dockpipe.remote.submit` for exact paired roots. | Read and mutation fixtures pass on Linux. Native platform metadata and full desktop file operation coverage remain open. |
| `containers` | `dockpipe.containers.list`, `dockpipe.containers.read`, and `dockpipe.containers.control` for local inventory, detail, logs, and controls. `dockpipe.containers.remote.catalog` and `dockpipe.containers.remote.prepare` for paired operations. `dockpipe.terminal.catalog` and `dockpipe.terminal.open` for granted paired container exec. | Scoped control and inventory fixtures pass. Live container lifecycle, local container exec, and installed paired container exec still need qualification. |
| `remote` | `dockpipe.remote.setup.status` for readiness, `dockpipe.remote.nodes` and `dockpipe.remote.catalog` for discovery, `dockpipe.remote.groups.list` and `dockpipe.remote.groups.preview` for target selection. `dockpipe.remote.workflow.start`, `dockpipe.remote.workflow.status`, `dockpipe.remote.workflow.log`, and `dockpipe.remote.workflow.cancel` for installed jobs. Feature prepare, submit, status and cancellation preserve broker scope. | Signed Linux fixtures cover discovery, jobs, broker cancellation and paired CLI profiles. Pairing, service activation, group changes and recovery follow the operator handoffs. Native second-host qualification remains open. |
| `terminal` | `dockpipe.terminal.prepare`, `dockpipe.terminal.open`, and the read, input, resize, lease and release routes for embedded or paired sessions. The direct stdio stream remains the native provider interface. | Embedded and paired host PTYs passed reconnect and lifecycle fixtures. Restricted and container terminals and additional native platforms remain open. |
| `machine` | `dockpipe.system.snapshot` for local system/process telemetry, `dockpipe.system.remote.snapshot` for paired telemetry and `dockpipe.containers.list` for local Docker inventory | Typed telemetry fixtures pass. Native platform metadata and full desktop display qualification remain open. |
| `host` | `dockpipe.system.snapshot` and `dockpipe.containers.read` for typed local reads, terminal tools for approved embedded and paired PTYs, reviewed argv for supported headless native host operations. The operator installs and activates the native host worker. | Embedded and paired Linux paths are qualified with fixtures. Native helper install, Windows ConPTY, alternate-user identity, and full host worker qualification remain open. |
| `dependency` | Reviewed argv for inventory, assessment, plan, update, recovery, activation and activation status. Operator grants and the native dependency policy still apply. | Typed dependency operations and update, rollback and recovery fixtures remain open. |
| `install` | Retired core-tree installer. Use supported package or native installation channels. | The CLI documents retirement. |
| `package` | `dockpipe.package.list` for installed inventory, `dockpipe.package.sources` and `dockpipe.package.catalog` for remote catalog browse, `dockpipe.package.prepare_install` and `dockpipe.package.prepare_remove` for approved local changes. Images, manifest, build, test, and compile use reviewed argv. | Linux inventory, catalog, install, and removal fixtures pass. Paired package operations, typed update and remaining argv modes need qualification. |
| `build` | Reviewed argv under the selected workspace and native build policy | Build outputs and error parity need qualification. |
| `clean` | Reviewed argv for preview. The operator reviews the exact cleanup before authorizing mutation. | Cleanup and preservation of durable state need end-to-end qualification. |
| `rebuild` | Reviewed argv with the same operator review for disposable state removal and native build execution | End-to-end qualification remains open. |
| `compile` | Reviewed argv or the equivalent `package compile` alias | Package compilation and output parity need qualification. |
| `clone` | Reviewed argv or the equivalent workflow clone surface | Package clone permissions and output paths need qualification. |
| `release` | Operator runs release upload with the approved artifact, destination, and release credential; surface the resulting URL or receipt | Governed argv can represent the command. External publication and provider qualification remain operator-controlled. |
| `core` | Reviewed argv for the native package asset path lookup | Legacy asset lookup needs installed qualification. |
| `terraform` | Reviewed argv for a reviewed command and workspace under native runtime authority. Deployment credentials and approvals remain operator-controlled. | Provider execution, MFA, and DEV-137 are outside the initial qualification. |
| `sdk` | Reviewed argv for local bootstrap output or a supported SDK action | SDK build, installation and publication parity remain open. |
| `get` | Reviewed argv for exact local context fields | Linux command fixture executes fixed local argv and reads its result by ID. Field-specific parity remains open. |
| `scope` | `dockpipe.scope.current` reads the serving process workflow scope and `dockpipe.scope.path` resolves built-in, custom and named workflow paths with a bounded relative suffix. | Linux fixtures compare scope objects and valid paths against the CLI. Package scope preparation and resolver auth/config paths retain their local CLI boundary. |
| `__state` | Private runtime protocol. Direct MCP command preparation rejects it. | Private admission is exercised by its owning runtime tests. |

The flag-based workflow entry points `--workflow` and `--workflow-file` use
the native workflow runner. The typed workflow path covers source validation,
review and monitored execution. Direct host and container argv can be
reviewed through the CLI adapter or enrolled as an exact paired profile.
Each runtime, resolver, environment and storage option still needs an
operation-level qualification where it affects behavior.

## Desktop actions

The [desktop shell](../../src/dockpipe-app/README.md) and
[PipeLang desktop module plan](../agents/tasks/dockpipe-pipelang-migration/module-plan.md)
define the owning product surfaces. The table tracks agent equivalents for
the operations behind those surfaces. Presentation-only controls remain
owned by the desktop.

| Desktop surface | Actions with an agent entry point | Actions still needing qualification or an operator |
| --- | --- | --- |
| Apps | List workflow apps and source metadata with `dockpipe.catalog.list`. Start a reviewed local launch or a granted paired profile. Read state and stop an admitted run with the run or remote job tools. | App-specific launch setup, attached or detached recovery, restart, stop-all, and opening a desktop viewer or file browser need action-specific qualification. |
| Workflow Studio | Validate a buffer or saved workflow, inspect source or plan, apply typed document edits, approve and start, list history, request cancellation, retrieve result and selected files. | Resolve variables and imported packages, run tests, select editor sessions and configurations, recover interrupted external work, and verify each supported runtime mode. |
| Environments | List definitions, read a definition, choose presets, generate a draft, validate and save with revision checking, apply an approved definition, and read runtime status. | Discover and select a guest identity, use its console, enroll or replace it, manage access policy and networking, and qualify VM and container lifecycle on installed providers. Remote identity and privileged policy changes use the native operator flow. |
| Containers | Discover and inspect containers, networks and volumes, read bounded container logs, start, stop or restart a granted container, and prepare paired controls on an exact target. | Qualify real local and second-host provider behavior. Local container shell, network and volume mutation, and management of advanced container settings need operation-level dispositions. |
| System | Read serving-host metrics, process inventory, scoped paired samples, and available container telemetry. | OS process actions, historical Activity views, dashboard selection, and native counter parity need qualification. |
| Files | List and read workspace files, save revision-checked changes, create files and directories, rename or delete supported paths, and prepare scoped paired operations. | Package tool actions, external drag/drop, saved editor sessions, language intelligence, native reveal actions, and platform-specific metadata need a typed path or a desktop handoff. Editor splitting and pane focus stay in the desktop. |
| Git | Review status, diff, refs, history and commit details, stage and unstage, apply selected mutations, publish through reviewed runtime operations, and prepare paired repository actions. | Qualify each installed platform's merge, conflict, cherry-pick, revert, stash, tag and hosting-review flow. Hardware consent and unapproved branch, tag or credential changes go to the operator. |
| Browser | Open and close an isolated local or paired session, navigate, capture, inspect accessibility snapshots and interact with captured form controls. | Renderers support listing, opening, selecting and closing their own tabs. History, print, zoom, downloads, annotation, extension lifecycle, and settings still need qualified agent equivalents. Origin permission prompts remain with the operator. |
| Cockpit | Its underlying workflow, environment and run operations use the explicit resources above when enabled. | Cockpit-specific package setup, experimental controls, saved state and access grants need their own inventory and fixtures. |
| Terminal | Open an approved host or paired session, read or poll by cursor, send ordered input, resize, renew, close, release and reconcile an uncertain open. | Installed restricted and container terminal qualification and native platform parity remain open. Tab arrangement, terminal theme and scrollback preferences stay in the desktop. |
| Remote Desktop | List granted providers, open a session, read status, capture PNG frames, send granted ordered input, release input and close. | Native provider install and consent, administrator input approval, clipboard, VM console routing, and installed second-host session qualification remain open. |
| Dashboards and workspace navigation | Discover granted worker roots and catalogs for the configured workspace. An agent can pass an exact resource identity to operations that support it. | Repository and workspace selection, topology, dashboard and widget CRUD, per-widget scope, saved layouts, and current operator context need owning service contracts. Layout and fullscreen remain desktop actions. |
| Packages and Settings | Browse catalogs and installed packages, prepare local install and removal, inspect scoped setup status, and validate MCP configuration or inspect a bundle. | Service install and update, registry changes, full settings and notifications, and broker or worker grant mutations need typed contracts and native operator handoffs. Desktop window controls and application quit remain local UI actions. |
