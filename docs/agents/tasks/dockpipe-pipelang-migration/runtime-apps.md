# Runtime application port stories

These drafts are part of [TASK-060](overview.md). The existing engine and CLI stay behind bounded native adapters during the port. Use the [module plan](module-plan.md) for shared safety rules and defect timing.

## MIG-601 — Select and switch a workspace across apps

- **Outcome.** Files, Git, Terminal, and other workspace views consume a common typed reference to a machine or group, authorized root, and concrete runtime identity. Environments owns discovery and selection; each app owns its active work and unsaved-change decisions.
- **Before porting.** Verify the remote workspace picker fix for staging issue 1. Handle locked or revoked roots and dirty editor state. Establish the minimal reference contract needed by MIG-501 and MIG-504.
- **Acceptance.** Switch between two granted folders on one worker and two identically named folders on different workers. Ensure the menu, contents, and session identity agree. Missing grants do not trigger local fallback. A stale reply cannot undo a new selection.

## MIG-602 — Port Environments definitions, inventory, and logical targets

- **Outcome.** One Environments app owns definition parsing, desired state, observed inventory, and apply diagnostics. Use the same editable YAML and CLI-visible model for personal and repo-backed definitions. Present machines, delegated VMs, and containers in list and canvas. A named blue/green target can be used by app pickers, CLI, and workflows.
- **Boundary.** Provider adapters own provisioning and runtime details. Separate guest identities and grants from the parent host. Treat a YAML definition, observed runtime, and authorized action as distinct records.
- **Dependencies.** MIG-601, MIG-604, and the [Environments backlog](../managed-environments/overview.md). Reuse the [connection group contract](../remote-node-onboarding/connection-groups.md).
- **Acceptance.** Compare CLI and GUI round trips for existing definitions. A group chooses the sole eligible online member, asks when both are eligible, and refuses if neither is eligible. An admission identity change rejects the preview. Cutover and rollback affect new work, while direct maintenance and pinned existing sessions still work. Verify delegated guest identity across reboot and recreation separately.

## MIG-603 — Port pairing and connection setup

- **Outcome.** A user can connect a machine to an existing broker or a supported managed destination. Hosting a broker lives under Advanced. The UI identifies receiving and managing roles, pairing destination, and availability independently.
- **Before porting.** Verify staging issue 2 in the installed app. Deduplicate warnings, put each warning beside the relevant action, and explain the managing host or address when known.
- **Dependencies.** Existing pairing and trust providers, MIG-604 authority, and the [pairing design](../remote-node-onboarding/pairing-and-managed-broker.md).
- **Acceptance.** Exercise receiver-only, host-only, both roles, and a worker managed by a different broker. Cancel or reject approval without creating an enrollment. Verify a single successful pairing and an authenticated test result. Keep managed destinations capability-gated until qualified.

## MIG-604 — Port access policy and secure operator experiences

- **Outcome.** Define directional source-to-destination grants by capability and named folder or resource. The Environment YAML contract and settings experience use the same preview and apply service. The broker filters visible targets and capabilities, then denies unauthorized jobs before queueing. The worker rechecks grants before execution and enforces resource boundaries.
- **Boundary.** Keep OS-owned authentication and credential storage in the platform adapter. Pairing, owner authority, and scoped client access stay distinct. Use authenticated session supervision and revoke affected leases, including when the data path is direct. The UI filters unavailable actions. Direct callers face the same enforcement.
- **Before porting.** Qualify staging issues 12–13 on installed builds. Exercise role-aware Windows status, the real Windows Hello prompt, refusal from a different account or session, and unlock dialog accessibility on each desktop platform.
- **Acceptance.** Prove both directions on one isolated broker using independently scoped identities. Deny unenrolled clients, hidden features, sibling folders, root escapes, stale policies, and direct unauthorized requests. A denied workflow leaves no queued job or materialized bundle. Revocation after queueing prevents assignment. Show typed lock/expiry/unavailable states without exposing credentials or raw logs. [Bidirectional access matrix](../remote-node-onboarding/bidirectional-remote-testing.md)

## MIG-605 — Stabilize and port service lifecycle status

- **Outcome.** Port service status and update coordination through a typed lifecycle client. Keep service registration, account ownership, and native start/stop in platform adapters.
- **Separate repair.** Qualify the Windows automatic worker service and investigate the unsuccessful on-machine update from staging issue 2 in the current lifecycle owner. Keep the broker and headless worker separate from the interactive desktop provider.
- **Acceptance.** Verify work before login, after reconnect, and after controlled upgrade on a disposable Windows installation. Ensure a single consumer owns the enrollment, renews claims, and keeps pairing intact. Exercise graceful stop, restart, interrupted update, and retirement of the former scheduled worker entry. [Windows boot worker](../remote-node-onboarding/pairing-and-managed-broker.md#windows-boot-worker)

## MIG-606 — Port Workflow Studio over existing validation contracts

- **Outcome.** Author, edit, validate, and preview workflows in a standalone or embedded Studio. Where authoring is federated, resolve the referenced source and typed inputs through the owning authorized service.
- **Boundary.** Reuse the existing workflow, package, and PipeLang validators and execution model. Preview never executes. Treat stored YAML and editor drafts as versioned documents.
- **Dependencies.** MIG-504, MIG-506, and MIG-607.
- **Acceptance.** Round-trip existing workspace and package workflows. Validate typed inputs, import graphs, script paths, schema errors, and undo before save. Compare validation results through the CLI and UI. Verify cancellation and stale diagnostics when switching inputs or roots.

## MIG-607 — Expose a typed catalog of workflows and tools

- **Outcome.** Keep workflow metadata, typed inputs, provenance, and repository/package discovery in a read-only catalog app service. Studio, Apps, and launchers consume it in-process or on authorized remote targets.
- **Dependencies.** Existing resolver and package contracts, MIG-601 context, and MIG-705 for installation status.
- **Acceptance.** Compare CLI and GUI discovery for workspace and installed package workflows. Test name collisions, unavailable package metadata, secrets represented as references, remote grant filters, scope changes, and no eager process startup during navigation.

## MIG-608 — Port execution sessions, runs, logs, and artifacts

- **Outcome.** A typed Execution app owns saved launch contexts, job intent, state, log and artifact references, and cancellation UX. The runtime owns process lifecycle and admission. Local and remote consumers observe the same bounded state transitions.
- **Dependencies.** MIG-604 authorization, MIG-607 catalog, and MIG-702 notifications.
- **Acceptance.** Migrate saved contexts and open prior results. Prove local execution and remote exact-worker selection, large log limits, scoped artifact retrieval, cancellation, app close and reopen, interrupted assignments, and status recovery without duplicate work. Unavailable environments decline a launch with an actionable state.

## MIG-609 — Port Browser without moving the renderer into the broker

- **Outcome.** The Browser app owns tabs, profiles, navigation, and persisted state. Keep the native renderer and extension SDK behind an adapter. Use PNP services to authorize remote network context and transport, while the client renders pages.
- **Before porting.** Run the installed Windows native baseline for staging issue 11 and verify the current lightweight loading view.
- **Acceptance.** Measure click-to-loading, click-to-view, and click-to-interactive, cold and warm. Preserve tabs and avoid warming unused renderers. Check private local and authorized remote browsing, isolation of profiles and trust, denied networks, reconnect, and no automatic fallback to the local network. [Remote Browser backlog](../remote-browser-contexts/overview.md)

## MIG-610 — Port Terminal session control and rendering

- **Outcome.** Expose typed terminal session open, attach, output, input, resize, cancel, and close operations. Render them in standalone or embedded views. Keep PTY, ConPTY, process control, and renderer integration behind platform adapters.
- **Dependencies.** MIG-601, MIG-604, and a native provider model that can enforce any promised shell restrictions. A shell starting folder does not enforce filesystem confinement.
- **Acceptance.** Verify local and federated shell selection, input and output, attach/reconnect, cancellation, revocation, and terminal resize on each supported platform. Check cleanup on disconnect, backpressure under noisy output, no cross-session input, and no silent local shell fallback. Qualify the existing compositor and transparency fixtures separately from session protocol proof.

## MIG-611 — Port Desktop session control to a public application contract

- **Outcome.** Keep the Remote Desktop app’s viewing and session control separate from provider capture, native input, encoding, and media transport. Advertise only provider capabilities available on the exact authorized host and session.
- **Dependencies.** MIG-604, MIG-704 platform permissions, and the [native desktop backlog](../native-remote-desktop/overview.md).
- **Acceptance.** Verify view, control, and privileged input as separate grants. Capture and input remain owned by the platform provider. Test offer, attach, resize, close, and revocation with stale references and reconnect. Confirm a headless worker alone does not advertise desktop hosting.

## MIG-612 — Qualify Desktop provider compatibility and recovery

- **Separate baseline.** Keep installed Windows clipboard/reconnect and platform-specific capture and input gaps with the existing native provider owners. Carry qualification into the port. Preserve distinctions between outbound viewing and inbound hosting, and between direct and relayed sessions.
- **Acceptance.** Record installed viewer and host versions, provider mode, and grants. Test clipboard directions, keyboard and pointer input, denied elevated input, disconnect and reconnect, provider crashes, session cleanup, and switching targets. Attach native results from the [remote platform matrix](../../../runtime/remote-platforms.md).

## MIG-613 — Port the Containers app with explicit workload grants

- **Outcome.** Use typed inventory, logs, inspect, lifecycle, and exec operations for local or authorized remote containers. Keep daemon access, resource identity, and checks on the runtime owner. An exec opens a scoped session through the terminal boundary.
- **Dependencies.** MIG-602 inventory, MIG-604 permissions, and MIG-610 for exec.
- **Acceptance.** Verify read-only, lifecycle, and exec permissions independently. Refuse stale container IDs and unauthorized destructive actions. Exercise slow daemon calls without blocking navigation, terminated containers, cancellation, and reconciliation after an uncertain operation.

## MIG-614 — Port system and workload observability

- **Outcome.** Publish typed health and bounded telemetry from each authorized provider. Views consume monitoring snapshots and operation events without owning polling or service lifecycle.
- **Dependencies.** MIG-604 and MIG-608. Coordinate security events with [existing monitoring work](../unified-security-monitoring/overview.md).
- **Acceptance.** Render local and remote snapshots with source, freshness, and unavailable states. Slow or disconnected systems do not block the UI. Revoked subscriptions stop updating and hide protected details. Test bounded subscriptions, event ordering, aggregation, and cleanup.
