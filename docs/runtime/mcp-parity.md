# DockPipe MCP and REST SDK parity inventory

Tracks [dockpipe-packages #34](https://github.com/Dockpipe-Industries/dockpipe-packages/issues/34)
and qualifies the Go service contract for [TASK-060](../agents/tasks/dockpipe-pipelang-migration/overview.md).
The [workflow REST API reference](workflow-api.md) documents setup, authorization,
request payloads, and limits. The [CLI reference](../cli-reference.md) and
[desktop application inventory](../../src/dockpipe-app/README.md) define the
operator surfaces. An exposed route is evidence of a callable contract.
Runtime proof and remaining gaps are recorded below.

## Exposed routes

REST paths are relative to `/api/v1`. **Capability** means
`POST /capabilities/{name}`, using the operation identifier as the path member.
The service advertises enabled operations through `GET /capabilities`. Inspect a single schema and its optional output image field through `GET /capabilities/{name}`.
**Operator** means the REST operation requires the separate operator
credential. The MCP listener uses the caller credential.

| MCP tool | REST | REST SDK method | Operation |
| --- | --- | --- | --- |
| `dockpipe.workflow.package.prepare_run` | Capability | `PreparePackageWorkflow` | Prepare a user-store archive member with an exact archive digest for approved, monitored local or signed paired execution. |
| `dockpipe.workflow.workspace.prepare_run` | Capability | `PrepareWorkspaceWorkflow` | Prepare exact saved workflow sources for operator-approved, monitored local or configured paired execution. |
| `dockpipe.workflow.workspace.validate` | Capability | `ValidateWorkspaceWorkflow` | Validate saved workspace source and imports and return the source digest and steps. |
| `dockpipe.workflow.workspace.tests` | Capability | `ListWorkspaceWorkflowTests` | Page through workflow-local test entrypoints in configured workspace roots. |
| `dockpipe.workflow.workspace.prepare_test` | Capability | `PrepareWorkspaceWorkflowTest` | Capture the test, saved workflow, and selected supporting files for the chosen local or paired worker and operator review. |
| `dockpipe.workflow.document.edit` | `POST /workflow-documents` | `EditWorkflowDocument` | Transform Workflow Studio YAML in memory. |
| `dockpipe.workflow.validate` | `POST /workflow-revisions` | `Validate` | Check submitted inline YAML and retain the exact revision. |
| `dockpipe.workflow.revision.get` | `GET /workflow-revisions/{id}` | `Revision` | Read reviewed source, target and artifact selection. |
| `dockpipe.workflow.plan` | `GET /workflow-plans/{id}` | `WorkflowPlan` | Preview ordered inline steps and exact worker. |
| `dockpipe.workflow.run` | `POST /runs` | `Start` | Admit an approved immutable revision and return a stable run ID. |
| `dockpipe.run.get` | `GET /runs/{id}` | `Get` | Read active status or retained final result. |
| `dockpipe.run.list` | `GET /runs` | `List` | List run summaries. |
| `dockpipe.run.events` | `GET /runs/{id}/events` | `ReadRunEvents` | Resume retained service lifecycle events after a run-local sequence. |
| `dockpipe.run.cancel` | `POST /runs/{id}/cancel` | `Cancel` | Request cancellation through the workflow service. |
| `dockpipe.approval.status` | `GET /approval-requests/{id}` | `ApprovalStatus` | Read the review state, digest and worker for an exact revision. |
| — | `POST /approvals` | `Approve` | Operator issues approval for the reviewed digest. |
| — | `DELETE /approvals/{id}` | `RevokeApproval` | Operator revokes an unused approval. |
| — | `GET /capabilities` | `Capabilities` | List the enabled capability schemas. MCP exposes its corresponding tools through tools/list. |
| — | `GET /capabilities/{name}` | `Capability` | Read one enabled capability schema and its optional output image field when present. |
| — | `POST /capabilities/{name}` | `Invoke` | Invoke an enabled operation using its published JSON input schema. |
| `dockpipe.activity.list` | Capability | `Activity` | Page through the serving workspace's retained desktop execution activity. |
| `dockpipe.activity.inspect` | Capability | `InspectActivity` | Inspect an exact execution and its sanitized operation summaries. |
| `dockpipe.session.list` | Capability | `Sessions` | Page through scoped runtime Git session records and operator policies. |
| `dockpipe.session.inspect` | Capability | `InspectSession` | Inspect the session branch and policy by exact ID. |
| `dockpipe.run.monitor` | Capability | `MonitorRun`, `MonitorRunSummary` | Read the job and worker identity from its owning broker, with an option to omit logs and artifact bytes. |
| `dockpipe.run.monitor.log` | Capability | `MonitorRunLog` | Poll bounded live output from that broker. |
| `dockpipe.run.monitor.cancel` | Capability | `CancelMonitoredRun` | Request cancellation at the owning broker. |
| `dockpipe.run.artifacts.list` | Capability | `RunArtifacts` | List approved output paths, byte counts and digests by run ID. |
| `dockpipe.run.artifacts.read` | Capability | `ReadRunArtifact` | Read a bounded chunk of retained artifact bytes. |
| `dockpipe.cli.commands` | `GET /cli/commands` | `CommandHelp` | Read the public verb and option guide from the running binary. |
| `dockpipe.cli.prepare` | `POST /command-revisions` | `PrepareCommand` | Bind the exact argument vector to the workspace and worker for approval. |
| `dockpipe.cli.run` | `POST /runs` | `Start` | Start an approved CLI revision. |
| `dockpipe.cli.list` | Capability | `CommandProfiles` | List administrator-configured host program and CLI profiles. |
| `dockpipe.cli.invoke` | Capability | `InvokeCommandProfile` | Run an exact installed profile and return bounded output. |
| `dockpipe.cli.profile.start` | Capability | `StartCommandProfile` | Queue an exact profile with a retry key. |
| `dockpipe.package.catalog` | Capability | `BrowsePackageCatalog` | Page through the remote catalog selected for the serving host's platform. |
| `dockpipe.package.sources` | Capability | `PackageSources` | List configured source names for browsing and approved install. |
| `dockpipe.package.prepare_install` | Capability | `PreparePackageInstall` | Prepare an exact package version, archive, and dependency catalog for approval. |
| `dockpipe.package.prepare_remove` | Capability | `PreparePackageRemoval` | Prepare exact user-store archive bytes for operator-approved and monitored removal. |
| `dockpipe.package.prepare_clone` | Capability | `PreparePackageClone` | Bind a cloneable archive digest and new workflow directory for an approved local run. |
| `dockpipe.package.list` | Capability | `ListInstalledPackages` | Page through installed package metadata and inventory warnings. |
| `dockpipe.dependency.provider.inspect` | Capability | `InspectDependencyProvider` | Resolve the exact versioned local inventory provider and check its declared workflow. |
| `dockpipe.dependency.assess` | Capability | `AssessDependencies` | Assess supplied inventory evidence with the CLI review rules. |
| `dockpipe.dependency.plan` | Capability | `PlanDependencyChanges` | Return a dry-run review plan for supplied evidence, policy and optional pin. |
| `dockpipe.scope.current` | Capability | `CurrentScope` | Read the native current workflow scope for the serving process. |
| `dockpipe.scope.path` | Capability | `ResolveScopePath` | Resolve a bounded path in a built-in, custom or named workflow artifact scope. |
| `dockpipe.workspace.current` | Capability | `LocalWorkspace` | Identify the canonical serving workspace without a broker. |
| `dockpipe.workspace.paired` | Capability | `PairedWorkspaces` | List granted paired workspace roots with exact worker identity and per-root permissions. |
| `dockpipe.catalog.list` | Capability | `Catalog` | Read the workflow and runtime profile catalog at the configured scope. |
| `dockpipe.remote.setup.status` | Capability | `RemoteSetupStatus` | Check the scoped sign-in and return the required operator handoff. |
| `dockpipe.remote.nodes` | Capability | `RemoteNodes` | List scoped enrolled workers. |
| `dockpipe.remote.groups.list` | Capability | `RemoteConnectionGroups` | List authorized workflow connection groups and online members. |
| `dockpipe.remote.groups.preview` | Capability | `PreviewRemoteConnectionGroup` | Resolve the exact worker generation for a granted group. |
| `dockpipe.remote.catalog` | Capability | `RemoteTargetCatalog` | Discover scoped paired workers and visible targets. |
| `dockpipe.remote.submit` | Capability | `SubmitRemoteFeature` | Admit a prepared operation with the broker. |
| `dockpipe.remote.status` | Capability | `RemoteFeatureStatus` | Read the prepared operation's status or result. |
| `dockpipe.remote.cancel` | Capability | `CancelRemoteFeature` | Request cancellation of that prepared operation. |
| `dockpipe.remote.app.list` | Capability | `RemoteApps` | Page through granted apps and their presentation details for a captured worker. |
| `dockpipe.remote.app.start` | Capability | `StartRemoteApp` | Start a granted installed app and return the shared remote workflow job ID. |
| `dockpipe.remote.app.browser` | Capability | `ResolveRemoteAppBrowser` | Resolve a granted web app to its address and the current authorized browser target on the same paired machine. |
| `dockpipe.remote.app.desktop` | Capability | `ResolveRemoteAppDesktop` | Resolve a granted desktop app to its current provider target, epoch and authorized viewer mode. |
| `dockpipe.remote.workflow.catalog` | Capability | `RemoteWorkflowCatalog` | List granted installed workflows and CLI jobs. |
| `dockpipe.remote.cli.prepare` | Capability | `PreparePairedCLI` | Prepare exact CLI arguments for an operator-approved delivery to a paired worker. |
| `dockpipe.remote.workflow.prepare` | Capability | `PreparePairedProfile` | Retain an installed profile review bound to the signed broker and exact worker generation, with required exact argv verification for an installed CLI profile. |
| `dockpipe.remote.workflow.start` | Capability | `StartRemoteWorkflow` | Start the installed profile on the captured worker. CLI profiles require an exact `profile_argv_sha256`. |
| `dockpipe.remote.workflow.jobs` | Capability | `RemoteWorkflowJobs` | List jobs visible to the scoped caller. |
| `dockpipe.remote.workflow.status` | Capability | `RemoteWorkflowStatus` | Read a retained broker job. |
| `dockpipe.remote.workflow.log` | Capability | `RemoteWorkflowLog` | Poll its live output. |
| `dockpipe.remote.workflow.cancel` | Capability | `CancelRemoteWorkflow` | Request its cancellation. |
| `dockpipe.remote.workflow.artifacts.list` | Capability | `RemoteWorkflowArtifacts` | List published files and digests for the paired job. |
| `dockpipe.remote.workflow.artifacts.read` | Capability | `ReadRemoteWorkflowArtifact` | Read a bounded chunk of a published paired artifact. |
| `dockpipe.environment.access.inspect` | Capability | `InspectEnvironmentAccess` | Inspect the exact saved Access Matrix and its public rule identities and grants. |
| `dockpipe.environment.access.preview` | Capability | `PreviewEnvironmentAccess` | Preview grant edits with the desktop's YAML renderer and return the proposed digest. |
| `dockpipe.environment.list` | Capability | `EnvironmentList`, `EnvironmentDefinitions` | List personal and selected workspace definitions, optionally with associated container observations. |
| `dockpipe.environment.presets` | Capability | `EnvironmentPresets` | Read container image and VM hardware presets. |
| `dockpipe.environment.generate` | Capability | `GenerateEnvironment` | Generate a validated VM or container draft with its YAML digest. |
| `dockpipe.environment.validate` | Capability | `ValidateEnvironment` | Validate definition YAML. |
| `dockpipe.environment.show` | Capability | `EnvironmentShow` | Read exact saved YAML and revision. |
| `dockpipe.environment.save` | Capability | `SaveEnvironment` | Save with revision checks. |
| `dockpipe.environment.status` | Capability | `EnvironmentStatus` | Read a saved environment instance's runtime status. |
| `dockpipe.environment.apply` | `POST /environment-applies` | `ApplyEnvironment` | Start an approved environment revision as a monitored run. |
| `dockpipe.environment.prepare_apply` | Capability | `PrepareEnvironmentApply` | Prepare a saved definition as an exact approval-backed operation. |
| `dockpipe.files.read` | Capability | `FilesRead`, `StatWorkspaceFile`, `ReadWorkspaceFileChunk`, `DownloadWorkspaceFile`, `FindWorkspaceFile` | List, inspect, read or find literal text in revision-bound files in the configured workspace. |
| `dockpipe.files.write` | Capability | `FilesWrite`, `PatchWorkspaceFile` | Apply revision-checked edits or supported path mutations. |
| `dockpipe.files.remote.prepare` | Capability | `PrepareRemoteFile`, `PrepareRemoteFilePatch`, `FindRemoteWorkspaceFile` | Bind a file operation to a granted worker root. The search helper also submits and reads its status. |
| `dockpipe.git.read` | Capability | `GitRead` | Read status, refs, diffs and other supported read operations. |
| `dockpipe.git.write` | Capability | `GitWrite` | Run supported local Git mutations through the configured workspace. |
| `dockpipe.git.publish` | Capability | `GitPublish` | Run a granted runtime-owned publish operation. |
| `dockpipe.git.remote.prepare` | Capability | `PrepareRemoteGit` | Bind a Git operation to a granted worker repository. |
| `dockpipe.system.snapshot` | Capability | `SystemSnapshot` | Read serving-host telemetry and process snapshot. |
| `dockpipe.system.processes.list` | Capability | `SystemProcesses` | Page through the serving host's process inventory. |
| `dockpipe.system.processes.inspect` | Capability | `InspectSystemProcess` | Inspect a local process by exact PID and start token. |
| `dockpipe.system.remote.processes.list` | Capability | `RemoteSystemProcesses` | Page through an authorized paired process sample. |
| `dockpipe.system.remote.processes.inspect` | Capability | `InspectRemoteSystemProcess` | Inspect an exact process identity in the paired sample. |
| `dockpipe.system.remote.catalog` | Capability | `RemoteSystemCatalog` | Discover workers with system monitoring grants. |
| `dockpipe.system.remote.snapshot` | Capability | `RemoteSystemSnapshot` | Read the latest broker sample for a captured worker. |
| `dockpipe.containers.list` | Capability | `ContainerInventory` | Read local Docker inventory. |
| `dockpipe.containers.read` | Capability | `ContainerRead` | Inspect a selected resource or read bounded logs. |
| `dockpipe.containers.control` | Capability | `ContainerControl` | Start, stop or restart a selected local container. |
| `dockpipe.containers.remote.catalog` | Capability | `RemoteContainerCatalog` | List workers with Docker feature grants. |
| `dockpipe.containers.remote.prepare` | Capability | `PrepareRemoteContainer` | Bind a read or control to the granted worker and resource. |
| `dockpipe.terminal.catalog` | Capability | `TerminalCatalog` | Discover embedded and paired host, restricted, or container terminal grants. |
| `dockpipe.terminal.prepare` | Capability | `PrepareTerminal` | Bind an open intent to the target, epoch and resource. |
| `dockpipe.terminal.open` | Capability | `OpenTerminal` | Admit the prepared session. |
| `dockpipe.terminal.read` | Capability | `ReadTerminal` | Read buffered output from a cursor. |
| `dockpipe.terminal.poll` | Capability | `PollTerminal` | Read output and renew the execute lease. |
| `dockpipe.terminal.pulse` | Capability | `PulseTerminal` | Renew the execute lease. |
| `dockpipe.terminal.input` | Capability | `InputTerminal` | Send bounded sequenced input. |
| `dockpipe.terminal.resize` | Capability | `ResizeTerminal` | Change terminal dimensions. |
| `dockpipe.terminal.close` | Capability | `CloseTerminal` | Request terminal closure. |
| `dockpipe.terminal.release` | Capability | `ReleaseTerminal` | Release the closed session. |
| `dockpipe.terminal.release_unconfirmed` | Capability | `ReleaseUnconfirmedTerminal` | Reconcile release using the original open intent. |
| `dockpipe.desktop.setup.status` | Capability | `DesktopSetupStatus` | Check scoped pairing and provider readiness for view or control, and return the operator handoff. |
| `dockpipe.desktop.catalog` | Capability | `DesktopCatalog` | Discover native desktop providers and readiness. |
| `dockpipe.desktop.open` | Capability | `OpenDesktop` | Open the captured broker session. |
| `dockpipe.desktop.status` | Capability | `DesktopStatus` | Read session status. |
| `dockpipe.desktop.pulse` | Capability | `PulseDesktop` | Renew the session lease. |
| `dockpipe.desktop.close` | Capability | `CloseDesktop` | Request broker session closure. |
| `dockpipe.desktop.viewer.open` | Capability | `OpenDesktopViewer` | Open the agent-viewer session for an authorized provider. |
| `dockpipe.desktop.viewer.list` | Capability | `ListDesktopViewers` | Page through active viewer references under the current provider grants. |
| `dockpipe.desktop.viewer.status` | Capability | `DesktopViewerStatus` | Read the exact viewer state. |
| `dockpipe.desktop.viewer.snapshot.export` | Capability | `ExportDesktopViewerFrame` | Retain a PNG frame by viewer reference, frame sequence and digest. |
| `dockpipe.desktop.viewer.snapshot.read` | Capability | `ReadDesktopViewerFrame`, `DownloadDesktopViewerFrame` | Read bounded PNG chunks under the current viewer lease. |
| `dockpipe.desktop.viewer.snapshot` | Capability | `DesktopViewerSnapshot` | Read or wait up to five seconds for a newer verified PNG frame. |
| `dockpipe.desktop.viewer.input` | Capability | `SendDesktopViewerInput` | Send an ordered input batch with control authority. |
| `dockpipe.desktop.viewer.release_input` | Capability | `ReleaseDesktopViewerInput` | Release held buttons and keys. |
| `dockpipe.desktop.viewer.close` | Capability | `CloseDesktopViewer` | Close the viewer and reconcile the broker session. |
| `dockpipe.browser.catalog` | Capability | `BrowserCatalog` | Discover granted worker renderer targets. |
| `dockpipe.browser.open` | Capability | `OpenBrowser` | Open an isolated renderer session on that network. |
| `dockpipe.browser.sessions` | Capability | `ListBrowserSessions` | Discover active browser session IDs, exact workers and expiry times. |
| `dockpipe.browser.action` | Capability | `BrowserAction`, `BrowserSnapshot`, `ListBrowserTabs`, `OpenBrowserTab`, `SelectBrowserTab`, `CloseBrowserTab`, `BrowserNavigation`, `BrowserHistory`, `BrowserHistoryPage`, `NavigateBrowser`, `BrowserBack`, `BrowserForward`, `ReloadBrowser`, `StopBrowserLoading`, `BrowserViewport`, `ResizeBrowserViewport`, `FindBrowserText`, `ExportBrowserScreenshot`, `ReadBrowserScreenshot`, `DownloadBrowserScreenshot`, `PrintBrowser`, `ReadBrowserPDF` | Navigate, capture, manage renderer tabs, use viewport input, or act on semantic elements. |
| `dockpipe.browser.close` | Capability | `CloseBrowser` | Close the exact renderer session. |
| `dockpipe.mcp.registry.search` | Capability | `SearchMCPRegistry` | Search a bounded page of official registry entries. |
| `dockpipe.mcp.registry.versions` | Capability | `MCPRegistryVersions` | Read the versions for a server. |
| `dockpipe.mcp.registry.show` | Capability | `MCPRegistryVersion` | Read metadata for an exact or latest server version. |
| `dockpipe.mcp.config.validate` | Capability | `ValidateMCPConfig` | Validate the workspace config and return a credential-free summary. |
| `dockpipe.mcp.bundle.inspect` | Capability | `InspectMCPBundle` | Inspect a workspace archive against the supplied digest and target. |

## CLI and desktop crosswalk

The table names the existing user surfaces and the operations available through
MCP and the SDK. Desktop and CLI entries reflect the source and documented
behavior. Qualification identifies where an end-to-end fixture exercises the
new interface. The Linux tests use fixtures or same-machine paired workers.

| Operation | Desktop or CLI | Agent entry and target | Qualification or remaining work |
| --- | --- | --- | --- |
| Discover actions and target identity | Environment/workspace target picker and `dockpipe remote nodes` | MCP tools/list, SDK `Capabilities`, `RemoteTargetCatalog`, `Catalog`, and per-feature catalogs | Linux fixture confirms equivalent workflow and resolver catalog output through CLI, REST and MCP. The workspace discovery tools return the serving root and, when paired, exact worker and root identities with scoped permissions. Workspace selection, topology and dashboards still need typed contracts. |
| Inspect remote setup, pair, enroll, revoke and manage workers | Remote setup and [remote CLI](remote-nodes.md#pair-and-run) | Use setup readiness, enrolled nodes and group list/preview, then the operator handoffs below for changes. | A signed Linux fixture exercises scoped readiness, sign-out and exact blue/green target selection. Pairing status, worker service lifecycle, and group mutations remain open. |
| Inspect a saved access policy and preview grant edits | Environments Access Matrix and `dockpipe environment access-matrix` | Inspect public rule identities, read workspace-policy digest and preview exact indexed grant replacements through MCP or the REST SDK. | Linux fixture matches the native CLI's proposed digest, rejects stale edits and preserves the original file. Rule and group membership changes and broker policy application use the native operator flow. |
| Edit workflow source and review a plan | Workflow Studio, `dockpipe workflow document` and `workflow validate` | Document edit, validation, revision lookup and plan for submitted inline host steps | Linux workflow lifecycle fixture covers document edits, exact revision and approval. Saved YAML and workspace-local imports use the CLI parser and schema, with typed diagnostics and a source digest. Saved workflow preparation pins the source closure for a monitored local run or captures it with explicitly selected supporting files for signed delivery to a configured paired worker. Linux coverage exercises `workflow test --only` through the approved CLI route, including failure and reconnect. Typed test discovery uses the CLI discovery rules within the workspace boundary. Embedded and paired loopback fixtures verify reviewed test bytes and supporting files, exact worker approval, shared monitoring, and artifact retrieval. Embedded tests also retain selected artifacts across listener restart with the run store enabled. Physical second-host tests, resolver readiness, and package execution remain open. |
| Run an installed package workflow | Package workflow CLI and package inventory | Select a user-store archive from `ListInstalledPackages` and prepare its member and SHA-256 digest with `PreparePackageWorkflow`. | Linux fixture rejects changed archive bytes, bypasses a modified shared extraction cache, executes imports and assets from private extraction, and retrieves the result after reconnect. The signed Linux paired fixture retains package files, executable modes and selected output artifacts across reconnect. The compiled package fixture also proves the paired worker loads the reviewed runtime policy. The signed Linux fixture proves a two-level declared workflow dependency closure and rejects a stale dependency selection. The embedded fixture proves dependency pinning and artifact recovery after restart, with and without a configured broker. Linux tests exercise a resolver script from the reviewed archive on embedded and paired workers after replacing that archive. The opt-in Docker case runs a compiled step on the paired Linux worker with a cached, digest-pinned image and offline policy. Physical second-host execution remains open. |
| Approve and start a workflow | Workflow Studio run and `dockpipe --workflow` or `--workflow-file` | Operator approval through REST, started through MCP or SDK. Embedded broker works without setup. Configured broker uses exact scoped worker identity. | Two-client fixture covers idempotent admission, reconnect, denial and exact output. Full workflow execution modes remain open. |
| Observe, cancel and recover a run | Workflow Studio logs, Remote jobs and `remote result`, `remote cancel` | Run read/list/cancel and broker monitor. Paired jobs have a scoped catalog and read, log and cancellation tools. | Linux mixed-broker fixture covers log and cancellation routing. Run events resume by sequence across client reconnects. Terminal embedded broker summaries retain the exact job and worker identity across listener restart with the run store enabled. Local Activity records and sanitized operation summaries match the desktop observation command in the Linux fixture. Detached recovery, process and resource detail parity remain open. |
| Get run artifacts | Remote jobs result download and `remote result --out` | Manifest and chunk reads by exact run or paired job ID. `--run-store` preserves embedded artifact bytes across restarts. | Paired chunk read, embedded reconnect/restart, digest verification and expired cleanup pass locally. |
| Execute an exact DockPipe command | Public CLI including `host`, `remote`, package, dependency, release, PipeLang and SDK verbs | Discover, prepare and approve exact local argv. Installed paired CLI jobs execute their configured argv. | Exact-argument and installed-profile tests pass on Linux. See the [CLI dispatcher crosswalk](mcp-cli-parity.md) for each command family's entry point and qualification. Governed invocation retains the command's own authority and interactive requirements. |
| Execute a configured local or paired program | Host commands and installed remote job profiles | Local profile listing, start, invoke and run monitoring. Paired profiles use the broker workflow routes. | Both routes proved with harmless Linux fixtures. The job profile fixes the executable and arguments. |
| Open and use a terminal | Desktop Terminal and remote terminal CLI | Embedded and paired host, restricted, and container grants, admission, cursor reads, input, resize and closure. | Linux fixtures cover signed embedded and paired host lifecycle and embedded and loopback-paired Docker exec, including resize, cursor resume, and release without stopping the container. Persistent embedded state retains worker identity and recovery receipts across restart while rotating the request generation and epoch. The offline operator CLI reconciles proven closure and preserves uncertain starts. The Linux BusyBox and Bubblewrap fixture qualifies embedded read-only and writable restricted PTYs and a loopback-paired read-only restricted PTY through REST and two MCP sessions, including denial of a host shell and an ungranted root. Physical second-host terminal qualification, recovery of an unconfirmed Docker start, and additional native platforms remain open. |
| Discover, validate, save and apply environment definitions | Environments and `environment generate/create/apply/show/status/presets` | Draft generation, personal definitions, presets and status. Saving requires a write capability and an exact revision. Applying requires an approved local command revision. | Linux tests compare VM, container and workflow-backed drafts across CLI, REST and MCP. A built Linux CLI proves workflow-backed apply under broker supervision, stale-definition and changed workflow-import rejection, and reconnect. Native VM/container provision, immutable scripts and transitive package dependencies, guest enrollment, blue/green, networking, remote lifecycle and console proof remain open. |
| Inspect and modify workspace files | Desktop Files and [workspace file CLI](invocation-validation.md#workspace-file-cli) | Local workspace and exact paired roots. Read and write grants govern file operations independently. | Local and signed paired file lifecycle fixtures pass. The SDK reconstructs digest-verified paired files from broker-routed chunks, checks stale revisions, and prepares exact scoped patches. Find in File for saved text returns the same literal byte ranges through CLI, REST, MCP and the signed paired read grant. Desktop metadata, unsaved editor buffers, language tooling and external drag/drop still need qualification. |
| Resume an ordered cherry-pick after a conflict | Desktop Conflict Editor and `git --request` | Read the Git operation and unmerged path, edit the file with the scoped Files grant, refresh Git status, stage the reviewed resolution, and continue. | Signed paired Linux fixture verifies the stopped queue across reconnect, file revision, stale snapshot rejection and commit order. Live PipeServe mTLS verifies local conflict review, stale rejection and abort. |
| Review and mutate Git | Desktop Git and `git --request` | Local read, write and publish grants. Paired Git uses prepare, submit, status and cancellation. | Local review and mutation and scoped paired tests pass. Installed cross-platform and full branch/session/publish workflow proof remain open. |
| Inspect the host and Docker inventory | System resources and Containers, plus machine inspection CLI | Local process/resource snapshot and paired broker samples. Both support paged process lists and start-token-verified inspection. Local and paired Docker inventory, inspect, bounded logs, start, stop and restart with separate grants. | A Linux Docker daemon fixture covers local start and inspection, signed paired inventory, restart, logs and stop, and denial outside the exact grant. Both paths use the same daemon in the fixture. Second-host lifecycle and remaining GUI telemetry and process actions need qualification. |
| Discover and control native desktop | Remote desktop provider picker and [native provider contract](../architecture/native-remote-desktop.md) | Authorized paired provider discovery, view/control admission, reconnect discovery under current grants, exact session status, PNG snapshot or bounded frame export, ordered input, release and close. | The encrypted provider fixture verifies viewer discovery and PNG readback after reconnect across the PipeServe mTLS adapter. It also covers cursor-based waits, input release and close. Typed setup readiness checks the exact target, provider and epoch and reports scoped sign-in or grant handoffs. Physical installed-provider, native setup, clipboard and VM console parity remain open. |
| Navigate, capture and interact with an isolated browser | Desktop Browser and remote network context | Local and paired browser catalog, open, close and action. Literal text search and semantic snapshot, click, type, clear, select, check, uncheck and scroll are supported. | Linux Chromium fixtures discover two independent live sessions after reconnect and verify isolated tabs and navigation history on paired and embedded broker paths. They also submit a form through each route. Renderer tab operations preserve the scoped session and invalidate references from the previous tab. Active-tab navigation reports back/forward availability and supports back, forward and reload through both routes. The tab history includes HTTP(S) entries in bounded pages. Cursors are scoped to the tab and become stale after navigation. Agents can read and resize the viewport, and the fixtures verify the new dimensions against a native PNG capture. Both routes also export the active tab to a digest-addressed PDF and read it back in bounded chunks. Browser profiles, history persisted across sessions, and second-host native qualification remain open. |
| Manage packages, releases, dependencies and SDK | Package tools, Packages and public `package`, `dependency`, `sdk`, `pipelang`, build and release CLI | Typed installed-package inventory and approval-backed local install, removal and clone. Governed local command revision for supported CLI verbs. | The Linux fixture compares package metadata and warnings with the CLI used by desktop Packages. Typed catalogs match the desktop CLI and reject stale cursors. The installed CLI fixture verifies stale version and checksum rejection, approved newer-version installation and reconnect. The Linux clone fixture compares the native CLI output, rejects a changed archive and preserves an existing destination. Paired package operations, dependency updates, remaining install errors, recovery and release qualifications remain open. |
| Manage DockPipe and MCP administration | Settings, Services, registry and local bundling CLI | Official registry reads, credential-free workspace config validation and inert bundle inspection. Governed local argv for supported headless commands. | Linux fixtures compare local inspection with CLI and verify registry request translation. Live registry interoperability, typed settings/services, bundle installation and imported-server runtime qualification remain open. |

## Operator handoffs

Use the returned run revision, operation ID, worker identity, or provider
reference to keep the operator review tied to the exact request.

| Operator-only action | Handoff |
| --- | --- |
| Approve or revoke a workflow, exact CLI argv or environment apply | Use `ApprovalStatus` or `dockpipe.approval.status` to check whether the revision awaits approval. Have the operator read the immutable revision through `GET /api/v1/workflow-revisions/{id}` and compare the digest and worker. The trusted operator client can call `POST /api/v1/approvals` or revoke the approval by ID. |
| Register pairing keys, pair, change grants or replace a worker | Send the requested broker/worker identity and required capability to the operator. They complete the native ceremony in [remote setup](remote-nodes.md#pair-and-run) or configure the [access policy](environments.md#broker-access-policies). Refresh discovery to obtain the resulting worker identity. |
| Unlock a scoped broker session | The operator completes native authentication through the [existing remote unlock flow](remote-nodes.md#os-authentication-and-global-remote-auto-lock). Retry discovery before sending a new operation. Preserve the original ID when reconciling an uncertain result. |
| Reconcile an embedded Docker terminal receipt | Stop the listener and use `dockpipe terminal recovery list` and `reconcile` with the reviewed receipt digest. DockPipe preserves unconfirmed receipts. |
| Grant native desktop permissions or administrator input | The operator enables the required provider permissions and completes the native consent flow described by the [desktop provider contract](../architecture/native-remote-desktop.md). Read the resulting provider readiness and identity before requesting a session. |
| Resolve an interrupted remote job | Give the operator the original job ID, worker identity and observed result. Use [remote job recovery](remote-nodes.md#recovery-and-bounds) before attempting replacement work. |

The Go registration fixture verifies the exposed route inventory, including
the documented typed SDK method names. The same route inventory and behavior
fixtures are acceptance inputs for the [TASK-060 port](../agents/tasks/dockpipe-pipelang-migration/overview.md).
The [wire fixture](mcp-pipeserve-contract.md) measures baseline payloads for the
PipeServe cutover. Its Linux mTLS browser test covers viewport parity, a PNG
capture within the preview bound, and a semantic action in a browser session
opened by another client. The full-size PNG mode remains failing against the
current PipeServe release. Full transport and installed GUI/CLI/SDK/MCP
equivalence still require qualification.
