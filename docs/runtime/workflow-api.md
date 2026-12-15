# Dockpipe workflow REST API

`dockpipe workflow serve` listens on loopback under `/api/v1` on Linux,
macOS, and Windows. Capabilities may have their own platform requirements.
The Go client is in `src/lib/sdk/workflowapi`. Use a literal loopback address
such as `http://127.0.0.1:47845` for the local listener. The client requires
HTTPS for non-loopback requests. The separately installed
[dockpipe-mcp package](https://github.com/Dockpipe-Industries/dockpipe-mcp)
uses these REST routes when serving MCP clients.

Dockpipe keeps the run ID, approval, and result independently of any client
connection. For approved same-host workflows and CLI operations, Dockpipe
starts a private broker and worker. Paired work uses the operator's scoped
broker session. Both use signed job submission, the job queue, the worker
journal, cancellation, and task monitoring. Approval covers the exact
operation and worker identity.

Choose a workspace and an exact workflow file, or explicitly enable
`--allow-submitted-workflows`. The service supports self-contained workflows
with up to 32 inline host `cmd` steps. In fixed-file mode DockPipe captures
the configured bytes at startup. Treat every approved revision as trusted code
running with the service account's OS access. Use the host's native shell syntax
in inline commands. POSIX example:

```yaml
name: workflow-api-example
steps:
  - kind: host
    cmd: |
      sleep 2
      printf 'dockpipe-api-marker\n'
```

Supply distinct bearer credentials as `DOCKPIPE_API_TOKEN` and
`DOCKPIPE_API_OPERATOR_TOKEN`. Give callers the first credential and keep the
operator credential with the trusted approval client. Set a fixed loopback port
for reusable client configuration:

```sh
dockpipe workflow serve --port 47845 \
  --workdir /absolute/workspace \
  --workflow-file /absolute/workspace/config.yml
```

To use an existing broker, enroll the chosen Dockpipe worker with it. Configure
the service with the worker's current catalog identity and a scoped broker
sign-in stored outside the served workspace:

```sh
dockpipe workflow serve --port 47845 \
  --workdir /absolute/preview-workspace \
  --workflow-file /absolute/preview-workspace/config.yml \
  --workflow-broker-state /absolute/scoped-client-state \
  --workflow-worker "$WORKER_NODE" \
  --workflow-worker-fingerprint "$WORKER_FINGERPRINT" \
  --workflow-worker-generation "$WORKER_GENERATION" \
  --workflow-worker-root "$WORKER_ROOT"
```

The approval digest covers the exact workflow bytes and worker identity,
including any root grant. For a workflow-only worker, omit
`--workflow-worker-root` and grant the exact delivery bundle digest without a
root. The scoped broker client and worker must both be granted the delivery.
The worker stages the delivered YAML and supervises the job. Use
`dockpipe.run.monitor` to read the broker job in either mode. The same run ID
also works in Dockpipe Activity and `dockpipe remote result --id <run-id>`
when using an existing broker. The run monitor routes submitted workflows
to their configured broker and local command jobs to the embedded broker.
Use the SDK's `MonitorRun`, `MonitorRunLog` and `CancelMonitoredRun`
methods to read job status, stream bounded output by polling, and request
cancellation. Each route uses the owning broker's scoped grant. Set
`summary: true` on `dockpipe.run.monitor` or use the SDK's `MonitorRunSummary`
to read job and result metadata with an empty log and no artifact bytes.
Use the log and artifact routes when you need the payload.

The optional `--run-store` retains run results and embedded terminal monitor
summaries across service restarts. The summary retains the exact worker,
submitter, bundle digest and terminal state recorded by the signed broker.
Live broker logs are available during the embedded broker's lifetime. Read
the retained run for its final output after restart.

| Operation | REST route | Authority |
| --- | --- | --- |
| `dockpipe.workflow.document.edit` | `POST /api/v1/workflow-documents` with `source` and optional `edits` | Caller |
| `dockpipe.workflow.validate` | `POST /api/v1/workflow-revisions` with `yaml` and optional `artifacts` | Caller |
| `dockpipe.workflow.revision.get` | `GET /api/v1/workflow-revisions/{id}` | Caller or operator |
| `dockpipe.workflow.plan` | `GET /api/v1/workflow-plans/{id}` | Caller or operator |
| `dockpipe.approval.status` | `GET /api/v1/approval-requests/{id}` with the revision ID | Caller or operator |
| Approve reviewed bytes | `POST /api/v1/approvals` with `revision_id` and `digest` | Operator |
| Revoke an outstanding approval | `DELETE /api/v1/approvals/{id}` | Operator |
| `dockpipe.workflow.run` | `POST /api/v1/runs` with `revision_id`, `target` (`local`, or `paired` for a saved-workflow delivery), `approval_id`, and `idempotency_key` | Caller and unspent approval |
| `dockpipe.run.get` | `GET /api/v1/runs/{id}` | Caller |
| `dockpipe.run.list` | `GET /api/v1/runs` | Caller |
| `dockpipe.run.events` | `GET /api/v1/runs/{id}/events?after={sequence}` | Caller |
| `dockpipe.run.cancel` | `POST /api/v1/runs/{id}/cancel` | Caller |
| `dockpipe.run.monitor` | `POST /api/v1/capabilities/dockpipe.run.monitor` with `run_id` and optional `summary` | Caller and the owning broker's scoped grant, or caller with an embedded summary retained from that grant |
| `dockpipe.run.monitor.cancel` | `POST /api/v1/capabilities/dockpipe.run.monitor.cancel` with `run_id` | Caller and the owning broker's scoped grant |
| `dockpipe.run.monitor.log` | `POST /api/v1/capabilities/dockpipe.run.monitor.log` with `run_id` | Caller and the owning broker's scoped grant |
| `dockpipe.run.artifacts.list` | `POST /api/v1/capabilities/dockpipe.run.artifacts.list` with run `id` | Caller and the broker's scoped grant |
| `dockpipe.run.artifacts.read` | `POST /api/v1/capabilities/dockpipe.run.artifacts.read` with run `id`, `path` and optional `offset` and `limit` | Caller and the broker's scoped grant |

Poll `dockpipe.run.events` or the SDK's `ReadRunEvents` with the run ID
and the last `next_after` cursor. Each response is bounded to the service
lifecycle for that run. It includes acceptance, a cancellation requested
through the run service when present, and the terminal outcome. Broker
cancellation is reflected in the terminal event when reported by the worker.
With `--run-store`, cursors for retained runs stay valid after restart.
Use the broker log and artifact operations for execution output.

Use the opt-in `dockpipe.workflow.workspace.validate` capability or the
SDK's `ValidateWorkspaceWorkflow` with a path relative to the serving
workspace. It validates the saved YAML using DockPipe's parser and schema.
It checks imports inside the workspace and returns the digest of the source
closure with the top-level steps. Resolver readiness remains part of native
execution. With `workflows.run`, pass the path and source digest to
`dockpipe.workflow.workspace.prepare_run` or `PrepareWorkspaceWorkflow`.
Review the returned revision, get operator approval, and use the usual
start and monitor operations. DockPipe rechecks the source and imports
before passing the parsed workflow to the native runtime. The digest
covers the workflow YAML, imports, and the adjacent package manifest when
present. Runtime dependencies, external scripts, and resources retain their
native authority and lifecycle.

To deliver a saved workflow to the configured paired worker, set
`target: paired` when preparing it and starting its approved revision.
Preparation captures the YAML, workspace imports and adjacent package
manifest in a sealed bundle of up to 128 KiB and 128 files. Add explicit
workspace-relative scripts, data, or package files through `files`. Each
file has a `path` and an optional `executable` flag. The bundle digest
covers the selected files and their staging permissions. The retained
revision shows the bundle bytes and digest for operator review. DockPipe
delivers those exact bytes even if the workspace changes later. The worker
and broker must grant that exact bundle and target before execution. The
delivery can select output artifacts. Runtime dependencies beyond the
selected files continue to use the worker's native package resolution.

Share the validated revision ID to hand work off for operator review. The
review status supplies the digest, exact worker, and current state. An
approved state includes the expiration time. A consumed state points to
the latest retained run for that revision. Review reads omit the approval
credential. The operator issues it through the separate approval route and
hands it to the authorized caller. Outstanding approvals and revocations
expire with the service process. With `--run-store`, consumption can be
recovered from retained runs after a restart.

Use the SDK's `EditWorkflowDocument` to inspect or edit a YAML buffer with
the same operation as Workflow Studio and `dockpipe workflow document`.
Edits support `set`, `append`, `remove`, and `move` with a path of YAML
mapping keys and sequence indices. The response contains the source and
its structured document. The caller owns the buffer and can submit it
for validation.

The SDK's `WorkflowPlan` reads a retained validation revision and returns
its digest, exact worker, and ordered inline host steps. Planning does
not save a document, issue an approval, or create a run. Use the revision
route to review the exact commands. Full resolver and container plans
remain part of workflow parity.

Declare up to 32 exact relative output paths in the validation request's
`artifacts` array. The revision, plan and approval digest include that
selection. On the embedded worker, a workflow that declares artifacts
writes them under `DOCKPIPE_ARTIFACT_ROOT` in its private staged directory.
Configured workers collect paths relative to their delivered workdir,
using their existing CLI execution environment. Both workers collect the
selected regular files on success and publish them with the broker job.

Use `RunArtifacts` and `ReadRunArtifact` with the original run ID from
another client. They use the same manifest and chunk format as paired job
artifacts. With `--run-store`, DockPipe retains a private, digest-checked
copy of embedded broker artifacts before marking the run complete. The
same run ID can retrieve those bytes after the service restarts, until
the run's retention period expires. Without a run store, artifact
retention lasts for the service process lifetime. Configured broker
artifacts continue to use the broker's scoped job access and retention.

The operator reads the exact immutable YAML, worker identity and digest before
approving a run. Fixed-file mode takes the candidate bytes from the operator's
configured file at startup. Approval binds one revision and is consumed when
the run is accepted. An unspent approval expires after five minutes and can
be revoked independently of any running workflow.
Use the same idempotency key and arguments to recover a lost start response.
The preview permits one active run with a 30-second execution deadline and retains
up to 64 revisions and 64 run records, with completed results expiring after
one hour. Without a run store, starting a new process starts with an empty
store. The private broker grants each approved delivery to its exact run ID and
bundle digest. Pass `--run-store /absolute/private/run-state` to retain workflow
revisions, run results, and start deduplication across restarts. Keep the
owner-only state directory outside the served workspace. A single process
owns the store at a time, and it is bound to the configured workspace and
workflow mode. Restarting expires unspent approvals. Dockpipe records the
broker and caller identities before sending an external submission. If
admission is uncertain, recovery checks the exact submission with the same
broker. When the broker durably fences the submission before admission, the
listener records a terminal result and accepts new starts. The fence prevents
the original submission from starting if it arrives later. If the broker
already admitted the submission, recovery continues observing that job.
Recovery never resubmits the workflow.

Recovery delivers an accepted cancellation again only when the broker can
verify the exact submission and apply the cancellation once. Older brokers,
and older saved runs without recorded submission authority, can still be
observed for a terminal broker result.
Use `dockpipe.run.monitor.cancel` to request a new cancellation for a
recovering broker run. A local run interrupted by a service restart reports
`interrupted`. Listing
returns status and timing summaries. DockPipe records a cancellation request
before signalling an active executor. Poll the run until the executor reports
its terminal status and bounded combined process output.


### Require local confirmation for each approval

The listener owner selects `--approval-auth` when starting `dockpipe workflow serve`.
The operator bearer credential remains mandatory for every mode. Clients cannot
select the mode in a request.

| Mode | Additional check on the listener host |
| --- | --- |
| `operator` (default) | None. Existing operator clients keep their current behavior. |
| `os` | Linux polkit checks the active local user for each approval using the dedicated `org.dockpipe.workflow.approve` action. The packaged policy uses `auth_self` without retaining authorization. |
| `security-key` | Linux or macOS requires a fresh verified assertion from the enrolled physical FIDO2 key. |

For either interactive mode, start the listener in a trusted local terminal.
Review the immutable revision and worker through the usual operator client.
Supply its exact digest, even for a fixed workflow. Compare the digest on the
listener terminal with the one you reviewed **before** responding to the OS
prompt or entering a key PIN. Decline unexpected requests. Never send a PIN
or password in API requests. OS authentication uses the configured system
factors and does not itself require a hardware key.

For security-key mode, first enroll one key locally using verified manufacturer
attestation certificates. The command refuses to replace an existing owner.

```sh
dockpipe workflow register-approval-key --attestation-roots /absolute/path/to/roots.pem
dockpipe workflow serve --approval-auth security-key --workdir /absolute/workspace \
  --workflow-file /absolute/workspace/config.yml
```

The registry lives under `workflow-approval` in the OS account's canonical
Dockpipe security directory. Machine pairing and workflow approvals have
separate enrollment. Protect the listener, terminal and owner state from
untrusted callers. This feature does not isolate processes running as the same
OS account or protect publishing credentials available to those processes.

Allow two minutes for a prompt plus transport time. Only one prompt can be
pending per listener. An unavailable factor or cancelled prompt fails closed.
Before issuing an approval the listener rechecks the revision, worker and any
previous approval. A concurrent revocation or consumption invalidates the
pending confirmation. Existing five-minute expiry, revocation and single-use
run admission still apply. A lost reply does not establish failure. Check
approval status before requesting another prompt.

This policy covers `POST /api/v1/approvals`. It does not grant permissions to
external services or validate mutable targets referenced by a workflow.
The operation owner must bind those targets to the reviewed revision and
recheck them at execution.

### Review exact Dockpipe command arguments

Enable `--allow-cli-invocations` on an operator-owned listener to expose
`dockpipe.cli.commands`, `dockpipe.cli.prepare`, and `dockpipe.cli.run`. Read the
public command and option guide at `GET /api/v1/cli/commands`. Submit an argument array such
as `["get", "workdir"]` with `POST /api/v1/command-revisions`. The operator
fetches the exact argument vector and local worker identity and approves their
digest through the existing approval endpoint. Start it with `POST /api/v1/runs`,
then use the same list, get, job monitor, cancellation, and optional persistent
result store as workflow runs.

Arguments are passed to the running Dockpipe binary as an argument vector.
A quoted value or metacharacter stays part of its argument. Dockpipe CLI
commands retain their own authority and workspace behavior, including commands
that deliberately invoke a host or remote runtime. An argv approval binds the
request and working directory. Use workflow approvals for reviewed workflow
bytes and the underlying CLI's own controls for mutable files or targets.
Command revisions and outcomes may be retained in the private run store, so
pass references for credentials and other private material. Interactive OS
prompts still require their native operator.

### Opt-in capabilities

Add `--capabilities-file /absolute/capabilities.json` to publish selected
Dockpipe operations through both MCP tool discovery and the REST SDK. The
configuration defines the authority delegated to the caller credential.
Use an absolute path with no symlink components in an operator-controlled
directory outside the served workspace when it enables writes, command
profiles, host-wide inspection, or paired resources. A workspace-local
file may enable only workspace-scoped read operations.

```json
{
  "enable": ["files.read", "git.read", "catalog", "system", "commands"],
  "command_profiles": {
    "check": {"arguments": ["doctor"]},
    "host-version": {"executable": "/usr/bin/uname", "arguments": ["-s"]}
  }
}
```

| Enable entry | Operations |
| --- | --- |
| `files.read`, `files.write` | List and read files, or create, write, rename, delete, and create folders under the configured workspace. |
| `git.read`, `git.write`, `git.publish` | Independently grant Git inspection, reviewed mutations, and branch or tag publication in the configured repository. |
| `packages.catalog` | Browse operator-configured HTTPS package sources without granting installation. |
| `packages.install` | Discover configured source names and prepare an operator-approved installation. |
| `packages.remove` | Prepare an exact optional user-store archive for supervised removal after operator approval. |
| `packages.clone` | Prepare an installed user-store archive for approved cloning into a new workflow directory. |
| `packages.read` | Read the serving host's project, configured, user, and system package inventories and warnings. |
| `dependencies.review` | Use `dockpipe.dependency.provider.inspect` or `InspectDependencyProvider` to resolve a versioned local inventory provider. Assess supplied dependency inventory and prepare a dry-run review plan. Use `dockpipe.dependency.assess` or `AssessDependencies`, and `dockpipe.dependency.plan` or `PlanDependencyChanges`. Plans grant no execution authority. |
| `workflows.run` | Prepare a saved workspace workflow or installed user package archive for monitored execution after operator approval. |
| `workflows.read` | Validate saved workflow YAML and workspace-local imports and preview the ordered top-level steps. |
| `scope.read` | Inspect the serving process workflow scope and resolve relative paths within a built-in, custom or named workflow artifact scope. Package scope preparation and resolver auth/config paths require the local CLI. |
| `activity.read` | Read retained desktop execution activity and sanitized operation event summaries for the serving workspace. |
| `sessions.read` | Read repository session records with `dockpipe.session.list` and `dockpipe.session.inspect`. |
| `workspaces.read` | Read the canonical serving workspace root through `dockpipe.workspace.current`. When `scoped_remote_state` is configured, `dockpipe.workspace.paired` lists granted roots by exact worker identity. Local discovery works with the embedded broker and when a configured paired broker is unavailable. |
| `catalog` | Workflow, resolver and runtime discovery for the configured workspace. `dockpipe.catalog.list` and the SDK's `Catalog` method return the same public document as `dockpipe catalog list --format json`. |
| `environments`, `environments.write`, `environments.apply` | Generate, inspect and validate environment definitions, save reviewed edits, or prepare an operator-approved runtime apply. |
| `environments.access.preview` | Inspect Access Matrix grants and preview edits against a reviewed policy revision. |
| `system`, `containers.read`, `containers.control` | Local host snapshots, container inventory, bounded inspection/logs, and explicit container controls. Enable `remote` for the paired operations. |
| `remote` | Scoped worker capability discovery, prepared feature operations, and installed workflows on exact worker identities. |
| `desktop`, `terminal` | Discover, open, renew, and close admitted remote sessions. The desktop viewer supports native frames and input. Terminals support cursor reads, input, resize, and release. |
| `browser` | Discover granted renderers, open an isolated session on the selected worker network, navigate, capture PNGs, send viewport input, and act on accessibility elements. Use the `navigation` action to read the active tab address and back/forward availability. `navigation-go` (SDK `NavigateBrowser`) accepts an HTTP or HTTPS address and returns the accepted destination without capturing an image or waiting for navigation state. `navigation-back`, `navigation-forward`, and `navigation-reload` return navigation state without waiting for an image. Use `navigation-history` or the SDK’s `BrowserHistory` method for up to 16 entries from the active isolated tab. Pass the returned `before` or `after` cursor as `history_cursor`, or call the SDK’s `BrowserHistoryPage` method. Offsets are relative to the current entry. After navigation or a tab switch, start a new read if the cursor is rejected. Internal pages and addresses with user credentials are omitted. Poll `navigation` or take a semantic snapshot to observe a page that is still loading. Use `navigation-stop` or the SDK’s `StopBrowserLoading` method to stop pending loads in the selected tab and return its navigation state. The `viewport` action reports the current pixel dimensions. Send `viewport-resize` with width and height to set them without taking a screenshot. The actions reuse the active renderer and its egress grants. |
| `commands` | List, invoke, or queue exact operator-defined command profiles through the private broker. |
| `mcp.admin.read` | Read official registry metadata, validate the workspace MCP config, and inspect a local MCPB archive. |

To print the active isolated tab to PDF, send the browser action `print` with
optional `print.landscape` and `print.background` booleans. Use the returned
SHA-256 digest and size to fetch the PDF with `print-read`. Pass
`read_pdf.sha256` and the zero-based byte offset in `read_pdf.offset`.
Each result contains up to 16 KiB. The renderer retains one export up to 2 MiB
in memory until the next successful print or until the browser session closes.
The REST SDK methods are `PrintBrowser` and `ReadBrowserPDF`.

With `workflows.read`, `dockpipe.workflow.workspace.tests` lists local test
entrypoints by workflow name, workflow YAML path, and test script path.
Use `only` for an exact name and `after` to continue a page. The resolver uses
configured workflow roots within the served workspace. Use the separate
approval-backed CLI invocation to run tests in the live local workspace.
For a source-bound workflow test, enable `workflows.run`. Validate the
workflow, then call
`dockpipe.workflow.workspace.prepare_test` with the workflow name, source
digest, target, and any supporting files and artifacts. Choose `local`
for the embedded worker or `paired` for the configured worker. The
default follows the listener's configured workflow route. After operator
approval, start with the same target. DockPipe stages the captured files
and runs the reviewed script from its staged workflow directory. A listener
with both routes can monitor local and paired runs by their original IDs.

For a same-host terminal, enable `terminal` and set `local_terminal` in
the operator-owned capability file. Supply an absolute `executable` and
optional `args`, such as `{"executable":"/bin/sh","args":["-i"]}`. DockPipe
starts the terminal service under its embedded broker and grants the root
ID `workspace`. The shell starts in the serving workspace with the DockPipe
service account's filesystem access. This grant is for an unrestricted host
shell. The shell starts with a limited environment that excludes the MCP
bearer credentials. To serve terminals on paired workers, configure
`scoped_remote_state`. Both modes use the same exact target, epoch,
admission, cursor, and lease operations.

For a restricted same-host terminal, enable `terminal` and set
`"local_restricted_terminal":{"runtime_root":"/absolute/curated/runtime"}`
in the operator-owned capability file. Use the existing Linux Bubblewrap
provider and its curated shell filesystem. Keep credentials out of that
filesystem and keep the capability file, run store, and worker state
outside both mounted directories. The broker grants the `workspace` root
with `restricted: true` and mounts it read-only by default. Set `writable`
to `true` in the restricted terminal configuration to allow workspace
writes. Choose either `local_restricted_terminal` or `local_terminal`
for the workspace. If the Linux provider cannot verify isolation, the
listener refuses to start with the requested restricted grant.

Set `local_terminal_state` to a dedicated owner-only absolute directory
disjoint from the served workspace to retain the embedded worker identity
and private recovery receipts across listener restarts. Only one listener
can use the directory at a time, and it is bound to the selected workspace.
The listener starts a fresh worker generation and terminal epoch after
restart. Existing terminal references require a fresh session.

To grant same-host container terminals, enable `terminal` and set
`local_container_terminals` to the exact full Docker container IDs,
in a capability file outside the served workspace, with a dedicated
`local_terminal_state` directory. The embedded worker
uses the local Docker socket and the same signed terminal route as a
paired worker. A container-only configuration does not add a host terminal
grant. List the granted IDs with `dockpipe.terminal.catalog` and prepare
the selected container with its full ID and the supported shell path.
If the worker retains an unresolved prior session for that container,
it refuses a new shell until the operator verifies cleanup. Stop the
listener, then use the same workspace and capability file with the
operator's local CLI.

```sh
dockpipe terminal recovery list --workdir /absolute/workspace --capabilities-file /absolute/capabilities.json
dockpipe terminal recovery reconcile --workdir /absolute/workspace --capabilities-file /absolute/capabilities.json --receipt ID --expected-sha256 SHA256
```

Review the original terminal reference, container ID, and phase from the
list and supply its SHA-256. Reconciliation verifies the exact Docker exec
or the durable pre-attach phase. The command leaves unconfirmed receipts
in place. It never creates or starts an exec or stops or removes a container.

For same-host browsing on supported Linux hosts, enable `browser` and set
`local_browser` to an object with `chromium` (the absolute path to the
installed renderer) and `destination` (one approved host and port, such
as `127.0.0.1:8080`). DockPipe checks Chromium isolation at startup and
provisions the renderer and signed network relay in the existing service
process. Local browser sessions use the same catalog, exact target identity,
and scoped broker connection as paired sessions. For paired targets provide
`scoped_remote_state`. The embedded renderer and its scoped relay close
with the MCP service.

For installed packages, use `dockpipe.package.list` or the SDK's
`ListInstalledPackages`. The result includes package paths, origin stores,
whether the native package command can remove an archive, and inventory
warnings. Every call reads the same stores as `dockpipe package list --format
json`. Pass the returned `snapshot` with `next_offset` to continue. A changed
inventory returns HTTP 409 so the caller can restart at offset zero.

For catalog browsing and installation, set `package_sources` in the capability file to a map
from source names to HTTPS catalog URLs. Use `dockpipe.package.sources` to
discover the names. Use `dockpipe.package.catalog` or
`BrowsePackageCatalog` to page through the serving platform's package
catalog. Hidden packages are available through `include_hidden`. Pass the
same filter and the returned `snapshot` and `next_offset` to continue. A
change to the full catalog returns HTTP 409 on a subsequent page.

Use `dockpipe.package.prepare_install` to prepare a
package by source, kind, name and optional codec. To install the exact
Marketplace selection, pass its `version` and `archive_sha256` for the chosen
codec. This is also how to install a newer version of an installed package.
Pass the browsed `catalog_sha256` to require that exact catalog during preparation. The review captures the
archive SHA-256 and the fingerprint of the complete platform catalog used
for dependencies. After operator approval, use the shared start and
monitor operations. A changed catalog requires fresh preparation and
review. The installer verifies package archives and dependencies before
publishing them to the user store. The current monitored-run preview has a
30-second execution deadline, including dependency download and verification.

For removal, use `dockpipe.package.prepare_remove` or the SDK's
`PreparePackageRemoval` with the absolute archive path from inventory.
The prepared command captures the archive path and SHA-256. Review the
revision, have the operator approve its digest, then call
`dockpipe.workflow.run` or the SDK's `Start`. Retrieve the result through
the usual run ID and monitor tools. The worker checks the archive digest
before removal. Package data and settings stay in their existing stores.

Enable `packages.clone` on the MCP host for
`dockpipe.package.prepare_clone` or the SDK's `PreparePackageClone`. Supply
the installed user-store archive path, workflow entry, and a new directory
name. The revision binds the archive SHA-256, destination and local worker.
After approval, start the revision with `target: local`. DockPipe checks
`allow_clone: true` and the archive digest, then publishes the package under
the serving workspace's `workflows` directory. If the destination exists,
the run fails and preserves that directory. The reviewed clone command has
atomic no-replace implementations for Linux, macOS and Windows. Native
macOS and Windows end-to-end clone qualification is pending.

For paired operations in `remote`, `desktop`, `terminal`, or `browser`, set
`scoped_remote_state` to an absolute directory outside the served workspace, holding an existing authenticated
scoped operator session. Dockpipe reuses broker and worker grants. The service
requires separate local action for sign-in, pairing, and native consent.

REST clients list capability descriptors at `GET /api/v1/capabilities` and
submit the published input object to `POST /api/v1/capabilities/{name}`.
The REST SDK exposes these through `Capabilities` and `Invoke`. MCP publishes
the same configured actions as named tools. Browser captures are MCP image
content and SDK responses carry the PNG bytes.

Profiles select a fixed executable and fixed argument vector. Omitting the
executable selects the running Dockpipe binary. Profiles can wrap existing
Dockpipe CLI commands, including explicitly configured host or remote commands.
Use trusted executables and arguments. The caller selects the profile by name.
`dockpipe.cli.invoke` waits for a bounded result and returns its run ID.
`dockpipe.cli.profile.start` accepts `profile` and `idempotency_key` and returns
the broker job immediately. Repeat the same inputs to recover its ID. Use
`dockpipe.run.monitor`, `dockpipe.run.monitor.log`, and
`dockpipe.run.monitor.cancel` with that ID after reconnecting.
Native capability tools call their owning services directly. To allow separately
reviewed arbitrary CLI argument vectors, use the command revision flow above.

### System and containers

These MCP tools and typed REST SDK methods use the native system inspector
and container commands. The REST route is `POST /api/v1/capabilities/{name}`
with the listed tool name.

| MCP tool | SDK method | Operation |
| --- | --- | --- |
| `dockpipe.system.snapshot` | `SystemSnapshot` | Read local processes, executions, and system counters. |
| `dockpipe.system.remote.catalog` | `RemoteSystemCatalog` | List paired identities with monitoring grants. |
| `dockpipe.system.remote.snapshot` | `RemoteSystemSnapshot` | Read the latest broker sample for the exact node and fingerprint. |
| `dockpipe.containers.list` | `ContainerInventory` | Read local Docker inventory. |
| `dockpipe.containers.read` | `ContainerRead` | Inspect an exact object or read a bounded container log. |
| `dockpipe.containers.control` | `ContainerControl` | Start, stop, or restart a full container ID. |
| `dockpipe.containers.remote.catalog` | `RemoteContainerCatalog` | Read paired Docker targets and the read/control IDs published by the broker. |
| `dockpipe.containers.remote.prepare` | `PrepareRemoteContainer` | Prepare `snapshot`, `inspect`, `logs`, `start`, `stop`, or `restart` for an exact paired worker. |

Submit a prepared paired container intent with `SubmitRemoteFeature`, then
poll or cancel the same intent. The broker filters inventory and authorizes
the exact object, while the worker independently checks its local grant.
The paired system snapshot preserves the broker's freshness and category
filtering. Use the terminal lifecycle for granted container shells.
Container and terminal recovery actions use the existing native operator flow.

To qualify the native Linux container lifecycle, set
`DOCKPIPE_TEST_DOCKER_IMAGE_ID` to an exact, locally installed SHA-256 image
ID with a POSIX shell and run
`go test -race ./src/lib/application -run '^TestRESTDockerNativeLifecycle$' -count=1`.
The fixture uses the local Docker socket, creates two restricted,
network-isolated containers, and removes those exact containers on cleanup.
The signed paired worker uses that same daemon for lifecycle controls and
container terminal I/O, resize, reconnect and release. The fixture never
pulls an image. It also verifies the standalone embedded route against the
same daemon without a host shell grant. The local operator CLI
reconciles receipts with authoritative closure. Exact recovery when
Docker cannot confirm whether an attach request started remains open.

### Workspace Files operations

The desktop Files pane and `dockpipe files --request` use the same file
request and revision contract as the API. File `content` is base64 in JSON,
including when the bytes contain a byte-order mark or non-text data. Use
workspace-relative paths. Directory lists use the returned `after` cursor and
`revision` with the same list settings on subsequent pages.

| MCP tool | REST SDK method | Actions |
| --- | --- | --- |
| `dockpipe.files.read` | `FilesRead`, `FindWorkspaceFile` | `list`, `read`, `stat`, `read-chunk`, `find` |
| `dockpipe.files.write` | `FilesWrite` | `create`, `write`, `patch`, `rename`, `delete`, `mkdir` |
| `dockpipe.files.remote.prepare` | `PrepareRemoteFile` | Prepare any granted action for an exact paired worker and root. |

Each method posts to `/api/v1/capabilities/{name}` using the MCP tool name.
Pass the last read revision to write, rename, or delete a file. On a conflict,
refresh the file before preparing another mutation. For paired roots, enable
`remote`, discover a granted worker and root with `dockpipe.remote.catalog`,
and prepare the exact file request. Submit it through `SubmitRemoteFeature`,
then use the original intent with `RemoteFeatureStatus` or `CancelRemoteFeature`.
The worker owns the file operation and the broker owns its receipt and result.

For paired binary files, `DownloadRemoteWorkspaceFile` reads metadata and
reconstructs the file in 16 KiB chunks against one SHA-256 revision. The SDK
returns the bytes after verifying the digest. Use `StatRemoteWorkspaceFile`
and `ReadRemoteWorkspaceFileChunk` to read individual ranges. A changed file
revision returns a conflict. `PrepareRemoteFilePatch` binds byte edits to a
worker, root and reviewed revision. Retain the returned intent for explicit
submission and status lookup.

### Managed environments

Use a personal definition `name` or a `path` relative to the configured
workspace. The REST SDK uses the same `POST /api/v1/capabilities/{name}` routes
as these MCP tools.

| Tool | Operation |
| --- | --- |
| `dockpipe.environment.list` | List personal and explicitly selected workspace definitions and their recorded instances. |
| `dockpipe.environment.presets` | Read the VM and container defaults used by the CLI. |
| `dockpipe.environment.validate` | Validate the YAML with DockPipe's environment model. |
| `dockpipe.environment.show` | Read the YAML, current file revision and SHA-256 digest. |
| `dockpipe.environment.status` | Observe a container or read the recorded identity of a VM. |
| `dockpipe.environment.save` | Create a definition or pass its latest `revision` to update it. |
| `dockpipe.environment.prepare_apply` | Prepare a runtime apply using the saved definition's SHA-256 digest. |

Use `EnvironmentDefinitions` or pass `paths` to `dockpipe.environment.list`
to add up to 32 workspace-relative YAML files. Missing and invalid files are
reported per row. Set `observe` to include runtime status for recorded
containers on the local Docker engine. For a VM, `dockpipe.environment.status`
returns its recorded identity and an unverified state. Use the operator's
`dockpipe environment status` command to run a VM provider's status hook.
The empty list request returns personal definitions without probing runtimes.

For apply, the operator reviews the retained YAML, exact command arguments
and worker identity, then approves the revision through the existing approval
endpoint. Start it with `dockpipe.workflow.run` or the SDK's `Start` method.
The embedded broker supervises the CLI apply and retains its run result. The
CLI checks the file's exact digest before invoking a provisioning workflow
or runtime. The separate `environments.apply` grant allows this flow without
exposing arbitrary CLI tools. Blue/green membership, broker access policies,
and administrator input continue through their existing operator flows.

### Environment Access Matrix

Enable `environments.access.preview` to use
`dockpipe.environment.access.inspect` and `dockpipe.environment.access.preview`.
The REST SDK exposes `InspectEnvironmentAccess` and
`PreviewEnvironmentAccess`. Both use the standard versioned capability route.

Inspect a saved access-policy definition for its SHA-256 digest and rule indexes.
Submit that digest and the full replacement grants for each edited rule. The
preview returns the projected Access Matrix and the digest of the YAML the
native renderer would produce. The policy stays on disk at the original
revision. Rule and group membership changes and broker policy application use
the existing native operator flow.

### Run an installed package workflow

With `workflows.run` enabled, select an installed user-store archive from
package inventory. Send its absolute `archive` path and `entry` member to
`dockpipe.workflow.package.prepare_run` or `PreparePackageWorkflow`. You can
also pass `archive_sha256` when you already have the reviewed digest.

The operator review binds the archive, member, digest, workspace and worker.
Start the approved revision with `dockpipe.workflow.run` or `Start` and retain
its run ID. DockPipe verifies the digest and executes the config, imports and
assets from a private extraction of the verified archive. The archive can
include its own tools.

Pass `target: paired` to stage the package on the configured paired worker.
A local preparation with `dependencies` or `artifacts` uses the same signed
staging and execution path through the embedded worker. Start it with
`target: local`. Outputs from staged runs are written to the per-run staging
directory. Request output paths in `artifacts` to retrieve them by run ID.
Local packages without declared dependencies or requested artifacts can run
in the serving workspace.

For package manifest declarations in `depends` and `requires_resolvers`,
pass the complete transitive closure in `dependencies` using installed
user-store archive paths. A `requires_resolvers` entry must select a resolver
package. An optional
`sha256` on each selection detects a changed archive. The review includes
the archive digests, captured file bytes and executable modes, bundle digest
and exact worker. DockPipe checks the closure before approval and before
staging. Approved runs use the captured files even if the installed archives
change. The digest also covers generated workflow and step runtime and image
manifests, which stage without execute permission.
Compiled manifests and dependency digests require a worker that supports
those signed bundle fields. Existing signed workflow delivery limits still
apply. Physical second-host execution remains to be qualified.

### Paired apps

Use `dockpipe.remote.catalog` to discover a worker. Pass its exact `target`
to `dockpipe.remote.app.list` or the SDK's `RemoteApps` method to page through
that worker's granted apps. Entries include the installed profile, title,
presentation kind and the web address when available.

To launch an app, send the captured target, installed profile and a stable
`job_id` to `dockpipe.remote.app.start` or `StartRemoteApp`. The broker admits
the installed profile under its existing `workflows.run` grant. Use the same
job ID with `RemoteWorkflowStatus`, `RemoteWorkflowLog`, and
`CancelRemoteWorkflow` or the corresponding MCP tools. For a web presentation,
call `dockpipe.remote.app.browser` or `ResolveRemoteAppBrowser` with the app
worker target and profile. Use its returned browser target with
`dockpipe.browser.open` and navigate to the returned address. The browser
target has its own generation and the existing browser grant governs
navigation. For a desktop presentation, use `dockpipe.remote.app.desktop`
or `ResolveRemoteAppDesktop` with the app worker target and profile. It defaults
to view. Pass `mode: control` when you need input and the caller has that grant.
The returned target, provider and epoch can be passed directly to
`dockpipe.desktop.viewer.open` or `OpenDesktopViewer`. The viewer opens the
worker's desktop session where the app runs.

### Workspace Git operations

The desktop Git workspace and `dockpipe git --request` use the same operation
names and review snapshots as these capabilities. The REST SDK exposes typed
`GitRead`, `GitWrite`, and `GitPublish` methods. Each posts to
`/api/v1/capabilities/{name}` using the matching MCP tool name.

| Tool and configured grant | Git actions |
| --- | --- |
| `dockpipe.git.read` | `status`, `review-status`, `catalog`, `history`, `commit-review`, `stash-list`, `compare`, `diff` |
| `dockpipe.git.write` | `stage`, `unstage`, `discard`, `commit`, `commit-index`, `branch-create`, `branch-switch`, `branch-delete`, `fetch`, `pull`, `merge`, `stash-save`, `stash-apply`, `stash-pop`, `stash-drop`, `revert`, `cherry-pick`, `operation-continue`, `operation-skip`, `operation-abort`, `resolve-stage`, `resolve-ours`, `resolve-theirs`, `resolve-delete` |
| `dockpipe.git.publish` | `push`, `tag-publish` |

Local operations use the configured repository root. Submit the latest
`snapshot` for mutations and `confirm` for actions that require confirmation
in the Git workspace. The Git backend validates both before applying changes.
If it reports that the project changed since review, read the current status
and review the new snapshot before retrying. GitHub device sign-in uses the
existing operator flow.

For a paired repository, enable `remote` and discover the exact worker and
root ID with `dockpipe.remote.catalog`. Use `dockpipe.git.remote.prepare`
or `PrepareRemoteGit` with that target, root and Git request. Submit the
returned intent with `dockpipe.remote.submit` or `SubmitRemoteFeature`. Poll
or cancel the original intent through `dockpipe.remote.status` or
`dockpipe.remote.cancel`. The broker and worker enforce their Git grants when
admitting and executing the operation.

When a cherry-pick stops, the Git snapshot includes the current commit, the
remaining queue, and unresolved paths. Read and save the selected file through
the granted Files capability, then refresh Git status because editing the file
changes its Git snapshot. Pass the refreshed snapshot and `confirm: true` to
`resolve-stage`. Use the returned snapshot with `operation-continue` once the
operation reports `can_continue`.

### Native desktop viewer

Enable `desktop` and use `dockpipe.desktop.setup.status` or the SDK's
`DesktopSetupStatus` to check scoped sign-in and provider availability before
opening a viewer. Set `mode` to `view` or `control` and optionally pass an exact
target. To check a selection from discovery before launch, pass its `target`,
`provider` and `epoch` together. Setup checks the selected provider version and
epoch without substituting a replacement. The result includes only providers
available for that mode and gives the current operator action when the
requested capability cannot be used.
With no `scoped_remote_state`, the service still starts and publishes the
setup status tool. Paired desktop session tools become available when a
scoped state directory is configured.

| State | Meaning |
| --- | --- |
| `ready` | At least one scoped provider can serve the requested mode. Use its exact target, provider and epoch when opening. |
| `scoped_access_required` | Follow the current scoped pairing or sign-in action. |
| `discovery_unconfirmed` | Check broker and provider connectivity before retrying discovery. |
| `provider_unavailable` | Check native provider installation, OS consent, and the scoped view grant. Unknown or stale target, provider version and epoch selections return the same state. |
| `control_unavailable` | A view provider is available. Ask the operator to review the separate control grant. |

Discover the provider identity and epoch with
`dockpipe.desktop.catalog`. `dockpipe.desktop.viewer.open` takes that captured
target, provider and epoch. `mode` defaults to `view`. A `control` request
requires a separate input grant. Dockpipe opens and renews the desktop session
through the broker and authenticates the provider's encrypted lossless channel.
The service owns the viewer, so a client can reconnect using the same reference.

| MCP tool | REST SDK method |
| --- | --- |
| `dockpipe.desktop.viewer.open` | `OpenDesktopViewer` |
| `dockpipe.desktop.viewer.list` | `ListDesktopViewers` |
| `dockpipe.desktop.viewer.status` | `DesktopViewerStatus` |
| `dockpipe.desktop.viewer.snapshot` | `DesktopViewerSnapshot` |
| `dockpipe.desktop.viewer.input` | `SendDesktopViewerInput` |
| `dockpipe.desktop.viewer.release_input` | `ReleaseDesktopViewerInput` |
| `dockpipe.desktop.viewer.close` | `CloseDesktopViewer` |

Each method uses `POST /api/v1/capabilities/{name}` with the MCP tool name.
After reconnecting, list this listener's active viewers to recover their
references, provider identities and view or control modes. DockPipe checks
the current provider and grants before returning a viewer. Pass `next_after`
as `after` to continue. A page contains up to 16 viewers.

Read snapshots with the last `sequence` as `after`. Set `wait_ms` to wait up
to 5000 milliseconds for a newer frame and use zero for an immediate read.
A timeout or closed viewer returns state without pixels. Canceling a read
leaves the viewer open, and waiting does not renew its lease. MCP returns a
new snapshot as image content and the REST SDK returns the PNG bytes. Input uses
normalized coordinates and HID key usages. The provider keeps its existing
input authority and lease checks. Provider installation, OS consent, and
administrator input are handled by the native operator flow.

For full native PNG frames, use `dockpipe.desktop.viewer.snapshot.export`
(`ExportDesktopViewerFrame` in the SDK). It takes the same viewer reference,
cursor and optional wait as the snapshot operation. A successful export contains
the viewer reference, frame sequence, dimensions, size and SHA-256. Use
`dockpipe.desktop.viewer.snapshot.read` with the reference, sequence, digest and
zero-based offset to read up to 16 KiB. The SDK's `DownloadDesktopViewerFrame`
reconstructs and verifies the PNG. A second authorized client can resume
readback while the viewer lease is active. One frame of up to 2 MiB is retained
per viewer, and an expired or closed viewer cannot serve it.

### Paired terminal lifecycle

Enable `terminal` to expose the same broker-backed terminal lifecycle used by
the desktop terminal and `dockpipe remote terminal`. Each operation is a
named MCP tool and a `POST /api/v1/capabilities/{name}` route. The Go SDK
provides typed methods for these operations.

| MCP tool | DockPipe operation |
| --- | --- |
| `dockpipe.terminal.catalog` | List granted workers, broker epochs, host and restricted roots, and container terminal access. Use `source: local` or `source: paired` to query one broker. |
| `dockpipe.terminal.prepare` | Build a signed-protocol open intent for the exact target, epoch and root or container. |
| `dockpipe.terminal.open` | Admit the intent through the broker and create the worker terminal. |
| `dockpipe.terminal.read` | Read from the last output cursor without renewing the lease. |
| `dockpipe.terminal.poll` | Read from a cursor while renewing the execute lease. |
| `dockpipe.terminal.pulse` | Renew a lease using the original terminal reference. |
| `dockpipe.terminal.input` | Submit bounded bytes and a sequence number. Reuse the exact sequence and bytes when recovering an ambiguous reply. |
| `dockpipe.terminal.resize` | Change PTY columns and rows. |
| `dockpipe.terminal.close` | Request closure on the exact worker. |
| `dockpipe.terminal.release` | Release the reservation after closure. |
| `dockpipe.terminal.release_unconfirmed` | Reconcile release using the original full intent after an ambiguous open. |

Use the same reference and scoped operator identity when reconnecting. The
broker and worker enforce the configured grant and lease. Terminal content
stays in the existing bounded session buffer.


### MCP administration reads

Enable `mcp.admin.read` to use these tools through the serving process.
Each operation posts to `/api/v1/capabilities/{name}` with the tool name.

| MCP tool | REST SDK method |
| --- | --- |
| `dockpipe.mcp.registry.search` | `SearchMCPRegistry` |
| `dockpipe.mcp.registry.versions` | `MCPRegistryVersions` |
| `dockpipe.mcp.registry.show` | `MCPRegistryVersion` |
| `dockpipe.mcp.config.validate` | `ValidateMCPConfig` |
| `dockpipe.mcp.bundle.inspect` | `InspectMCPBundle` |

Registry operations reuse the official registry client and its request and
response bounds. The config check reads `dockpipe.config.json` within the served
workspace and returns a count and validation status. The validator accepts up to
8 MiB and returns HTTP 413 for larger files. Bundle inspection takes a
workspace-relative `path`, expected `sha256`, `platform` and `architecture`.
DockPipe opens the bundle inside the workspace boundary and validates the
archive without materializing it. Bundles with operator-supplied directory
bindings use the existing trusted CLI inspection flow. Installation and
runtime approval remain separate operator actions.

### Remote setup readiness

Enable `remote` with a scoped state directory to check setup before opening a
paired capability. These operations use
`POST /api/v1/capabilities/{name}` with the MCP tool name.

| MCP tool | REST SDK method |
| --- | --- |
| `dockpipe.remote.setup.status` | `RemoteSetupStatus` |
| `dockpipe.remote.nodes` | `RemoteNodes` |
| `dockpipe.remote.groups.list` | `RemoteConnectionGroups` |
| `dockpipe.remote.groups.preview` | `PreviewRemoteConnectionGroup` |

Readiness uses the same broker session check as
`dockpipe remote security-status`. It returns the state, optional session
expiry and, when action is required, a stable operator handoff.

| Operator action | Handoff |
| --- | --- |
| `configure_scoped_client` | Register the scoped client with the chosen broker. |
| `repair_scoped_client` | Inspect the configured scoped-state directory and its registration using the trusted operator setup. |
| `sign_in` | Complete native scoped sign-in. |
| `confirm_sign_out` | Repeat the native Lock action to confirm revocation with the broker. |
| `check_broker_and_sign_in` | Check the broker connection, then sign in again when reachable. |

Use the existing [remote setup actions](remote-nodes.md#pair-and-run) to
complete the handoff. A `ready` response omits `operator_action`.

The nodes tool lists enrolled workers. The group list reports authorized
members and their online identities. A group preview resolves a specific
worker and generation under the existing broker grant. Use that identity
for review, and refresh the preview after a membership or worker change.
These operations are read-only.

### Environment drafts

`dockpipe.environment.generate` and the typed SDK method
`GenerateEnvironment` use the same preset resolution and validation as
`dockpipe environment generate`. The capability posts to
`/api/v1/capabilities/dockpipe.environment.generate` and returns the
structured definition, its YAML and the SHA-256 of those bytes. It accepts VM,
container and workflow-backed definitions. Use `environments` to enable
generation. Saving the YAML uses the separate write capability and apply
continues through the existing operator approval flow.

To apply a saved definition, call `dockpipe.environment.prepare_apply`
or the SDK method `PrepareEnvironmentApply` with its exact digest.
The trusted operator reviews that environment revision and approves its
digest. Start it with `dockpipe.environment.apply` or `ApplyEnvironment`
at `POST /api/v1/environment-applies`. The service returns the run ID
before execution completes. Reuse the start request and idempotency key
to recover that ID. An environment edit after approval fails the apply
before provisioning.

For workflow-backed environments, the review includes the resolved
workflow locator and a digest of its YAML, imported YAML, and package
compatibility manifest when present. Apply reads those sources again and
executes the parsed workflow only if the digest still matches. It uses
the reviewed workspace source or installed package without compiling a
replacement during apply. Refresh older reviews to capture the workflow
source. Separate scripts, resolver assets, and transitive package
dependencies still need their own immutable binding.

### Revision-bound file ranges

For a large file, call `dockpipe.files.read` with `action: stat` and its
workspace-relative path. The result gives the byte size and SHA-256 revision
without the file content. Then send `action: read-chunk` with that path,
revision and a zero-based byte offset. Each read returns up to 16 KiB.
Use `range.next_offset` until `range.done` is true. A changed file rejects
the old revision. The 1 MiB file editor limit still applies.

The SDK exposes `StatWorkspaceFile` and `ReadWorkspaceFileChunk`.
`DownloadWorkspaceFile` verifies the exact bytes against the initial
revision. For paired roots, use the same actions through
`dockpipe.files.remote.prepare` and the signed feature submission path.

To find literal text in a saved UTF-8 file, send `action: find` with the
path, revision and `search.query`. Matching is case-insensitive by default.
Set `search.case_sensitive` for exact case. Results contain non-overlapping
byte offsets and lengths. Pass `range.next_offset` as `search.offset` for
the next page and keep the query and revision unchanged. Each page returns
up to 64 matches. Use `FindWorkspaceFile` locally or
`FindRemoteWorkspaceFile` with the paired worker and root's read grant.

To edit part of an existing file, use `dockpipe.files.write` with
`action: patch`, the original revision, and a list of `patches`. Each patch
contains a byte `offset`, the byte count to `delete`, and optional base64
`content` to insert. Offsets refer to the original file. Supply ranges in
ascending order with no overlap. A request can insert up to 8 KiB across up
to 32 ranges. DockPipe applies all ranges together and returns the new revision.
`PatchWorkspaceFile` exposes the same operation in the SDK. Paired patches
require the exact root's existing write grant.

### System process inspection

Enable `system` for `dockpipe.system.processes.list` and
`dockpipe.system.processes.inspect` (`SystemProcesses` and
`InspectSystemProcess` in the REST SDK). Process pages return up to 32
entries in PID order. Pass `next_after_pid` as `after_pid` to read the next
page. Each page uses a fresh observation, so processes can exit or appear
between reads. Inspect requires the sampled PID and start token together.

Configured paired callers use `dockpipe.system.remote.processes.list` and
`dockpipe.system.remote.processes.inspect` for the latest signed system
sample. They must provide the discovered node and fingerprint and hold the
existing system monitoring grant. The page includes the sample time and
state. The paired inspector checks an observed process in that sample.
Readback omits command arguments and environment values.

### Retained execution activity

Enable `activity.read` for `dockpipe.activity.list` (`Activity` in the REST
SDK) and `dockpipe.activity.inspect` (`InspectActivity`). List uses the same
workspace history as `dockpipe runs observe` and the desktop Execution
Explorer. Pass `next_after` back as `after` to resume a page. If an execution
used as the cursor rotates out of retained history, refresh the list.

Inspect takes an exact execution ID and includes up to 32 recent operation
summaries. Each summary gives the unit, status, timestamp and duration.
A notice identifies shared workflow history or an unavailable log. The
listener reads operation references inside the configured workspace and
omits raw output, internal paths and process start identities. Service run
and signed broker status remain available through their existing monitor
methods.

### Runtime Git sessions

Enable `sessions.read` to use `dockpipe.session.list` (`Sessions` in the
REST SDK) and `dockpipe.session.inspect` (`InspectSession`). List returns
up to 20 sessions in ID order and a `next_after` cursor when more are visible.
Inspect requires an exact ID. The result gives the branch, base ref, status,
relative workspace, storage mode and operator policy. List returns an error
if the runtime session directory has more than 1,024 entries. Inspect still
accepts an exact session ID in that case.

The serving repository root can see records stored in its own runtime state.
A listener inside a managed worktree can read the current session record.
Session reads omit remote URLs, event-log paths and host storage identifiers.
Use the native operator controls to switch, checkpoint or publish a session.

### Paired workflow and CLI jobs

Enable `remote` and use `dockpipe.remote.workflow.catalog` to discover the
installed profiles the scoped caller can run. A worker operator can configure
an exact `cli_arguments` vector in a [worker profile](remote-nodes.md#choose-an-installed-profile).
Use the target identity from the current catalog and a caller-chosen job ID.
The broker owns job visibility, assignment, live logs, cancellation, and results.

| MCP tool | REST SDK method |
| --- | --- |
| `dockpipe.remote.workflow.catalog` | `RemoteWorkflowCatalog` |
| `dockpipe.remote.workflow.prepare` | `PreparePairedProfile` |
| `dockpipe.remote.workflow.start` | `StartRemoteWorkflow` |
| `dockpipe.remote.workflow.jobs` | `RemoteWorkflowJobs` |
| `dockpipe.remote.workflow.status` | `RemoteWorkflowStatus` |
| `dockpipe.remote.workflow.log` | `RemoteWorkflowLog` |
| `dockpipe.remote.workflow.artifacts.list` | `RemoteWorkflowArtifacts` |
| `dockpipe.remote.workflow.artifacts.read` | `ReadRemoteWorkflowArtifact` |
| `dockpipe.remote.workflow.cancel` | `CancelRemoteWorkflow` |

Each method posts to `/api/v1/capabilities/{name}` using the listed MCP tool
name. If the start reply is lost, DockPipe reads the original broker job and
returns it when the target, ID and profile match. If the service cannot confirm
admission, retry with the same ID, target and profile. The worker configuration
owns the exact command arguments.

For a per-run operator review, call `dockpipe.remote.workflow.prepare` with
the discovered target and profile. The revision binds that profile to the
signed broker and exact worker generation. For an installed CLI profile, pass
`arguments` to include the exact argv in the review. The request adds an
execution condition: the paired worker must confirm its installed argv
matches before launch. A mismatch fails the run and leaves the installed
profile unchanged. A worker and broker supporting the argv digest are required
when supplying arguments. Review and approve the revision digest
through the existing approval endpoints, then call `dockpipe.workflow.run`
or `Start` with `target: paired`. The run ID also identifies the signed broker
job for the shared status, log and cancel tools. The broker and worker recheck
the profile grant at admission and execution. The direct installed-profile
start remains available for profiles already granted by the worker operator.

To submit argv for a command that has no installed profile, call
`dockpipe.remote.cli.prepare` (`PreparePairedCLI`) with the target discovery
identity and argument vector. The retained revision includes the exact argv
and `paired_profile.bundle_digest`. The broker operator grants that digest in
the scoped client's `workflows.run` bundle list. The broker operator can
verify it with `dockpipe remote cli-delivery-digest -- <argv>`. The worker
operator sets the working directory when pairing with
`--allow-delivery --cli-delivery-workdir <directory>`. Both controls are required along with per-run approval.
The worker runs its installed DockPipe executable with the reviewed argv and
uses the configured directory as the process working directory. It rejects
changed bytes and deliveries with mixed workflow and CLI content.

The artifact methods read the same retained result as
`dockpipe remote result --id <job> --out <directory>` and the desktop
**Workflows → Logs & remote jobs → Remote jobs** view. The broker first checks
the caller's access to the job. Listing returns each published path, byte
size and SHA-256. To download, pass the job ID and exact path to the read
method. Start at offset zero, then use `next_offset` until `done` is true.
Each response carries up to 256 KiB as base64 in JSON. The client can verify
the reconstructed bytes against the manifest digest. A read refers to the
retained job result, so later changes to the worker's files have no effect.

### Browser sessions and element automation

| MCP tool | REST SDK method |
| --- | --- |
| `dockpipe.browser.catalog` | `BrowserCatalog`, `BrowserCatalogFrom` |
| `dockpipe.browser.open` | `OpenBrowser` |
| `dockpipe.browser.sessions` | `ListBrowserSessions` |
| `dockpipe.browser.action` | `BrowserAction` |
| `dockpipe.browser.close` | `CloseBrowser` |

Each method posts to `/api/v1/capabilities/{name}` using the listed MCP tool
name. Browser and terminal catalogs return entries from available configured
sources. Set `source` to `local` or `paired` to query one broker and receive its
error if it is unavailable. Open a session with an authorized renderer target, then send actions
with the returned session ID. The listener permits two simultaneous sessions.
Each has its own tabs and page state. A new client can list active session IDs,
exact worker identities and expiry times. The broker checks the exact worker identity
and destination grants for the renderer and site traffic. The session ends
when closed, when its service lifetime expires, or when the scoped lease
is revoked.

Use `capture-export` to retain a PNG and receive its size, dimensions and
SHA-256 without embedding the image in that response. Use `capture-read`
with `read_screenshot.sha256` and a zero-based `read_screenshot.offset`.
Each read returns up to 16 KiB. A newly connected client can continue the read
using the same authorized browser session. The renderer retains one
screenshot of up to 2 MiB until it is replaced or the session closes.
The REST SDK provides `ExportBrowserScreenshot`, `ReadBrowserScreenshot`,
and `DownloadBrowserScreenshot` for digest-verified reconstruction.

To find literal visible text in the active tab, send `dockpipe.browser.action`
with `command.kind: find` and `command.find.text` (up to 512 UTF-8 bytes), or
call `FindBrowserText` in the REST SDK. `case_sensitive` and `backwards`
are optional. Repeating a search moves from the active selection and wraps
within the active document. The action returns whether it found a match.
The result has no page text, total match count or screenshot.


For browser element automation, send `{"kind":"snapshot"}` in the browser
action's `command`. The snapshot contains accessible roles, names, and bounded
element references from the top-level document. Use the latest `snapshot_id`
and `element_ref` with an element action.

| Command kind | Behavior |
| --- | --- |
| `element-click` | Scroll the resolved element into view and click it if it is still the hit target. |
| `element-type` | Type the supplied `text` into the resolved field. |
| `element-clear` | Clear the resolved editable field. |
| `element-select` | Select the unique enabled option with the exact `option` label in a native single-select. |
| `element-check` / `element-uncheck` | Set the checked state of a native checkbox. |
| `element-scroll` | Scroll the resolved element into view. |

The renderer's `tab-list`, `tab-open`, `tab-select`, and `tab-close`
actions manage up to eight tabs within one browser session. The SDK exposes
`ListBrowserTabs`, `OpenBrowserTab`, `SelectBrowserTab`, and
`CloseBrowserTab` over the same REST capability. An open starts a blank tab.
Pass `tab_id` when selecting or closing one. Navigation, capture and input
operate on the selected tab. Take a fresh semantic snapshot after selecting
another tab. Close the browser session to close its final tab.

Use `snapshot-controls` to include available checked and selected states.
Both snapshot kinds accept `snapshot_filter` with an exact `role` or a literal
`name_contains` substring, both case-insensitive. The renderer applies the
filter before capping the response. Set `limit` to return 1–32 matching
elements. A filtered request defaults to 32. The REST SDK exposes
`BrowserSnapshot` over the same capability. For example, set
`"snapshot_filter":{"role":"button","name_contains":"save","limit":4}`
to look for up to four matching controls on the active document.
Both snapshot kinds provide references for the same actions. References are
consumed on a dispatch attempt. Refresh after actions,
navigation, or a stale result. DockPipe rejects clicks obstructed by other
elements. An element click dispatches DOM activation in the isolated browser
world after rechecking the hit. Use viewport pointer input for pages that
require trusted pointer events. DockPipe inserts text into the resolved element
and stops if the field loses focus. It emits DOM input events.
Snapshots omit the accessibility field-value property. The existing viewport
actions are available when a renderer or element cannot provide these semantics.


The Linux paired-browser fixture uses a signed test broker and the real
renderer. It opens a scoped target through the REST SDK, submits a local
form through MCP, and reads a PNG through the SDK. Set
`DOCKPIPE_TEST_CHROMIUM` to a local Chromium executable and run
`python3 workflows/ci/core/assets/scripts/test.py -race ./src/lib/application -run TestRESTPairedBrowserLifecycle`.
The remote relay runs on the test machine, so this fixture does not exercise
a second physical host or its native lock and sleep integration.
