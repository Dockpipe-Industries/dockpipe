# TASK-060 — Full Dockpipe migration to PipeLang

**Status.** Local backlog draft awaiting architecture review. No module port or GitHub issue creation is authorized by this record.

Rebuild Dockpipe’s product behavior in PipeLang in reviewable vertical slices. Scope includes the CLI, workflow and package engine, runtimes, data stores, broker integration, workers, distribution, and Desktop. Use the port to remove duplicate implementations, simplify how contributors build and extend features, improve consistency across operating systems, and measure memory and performance outcomes. Every retained native adapter needs an explicit choice and a reason.

## Scope and dependencies

- Inventory the full repository across command families, workflow compilation and execution, runtime isolation, dependencies and package lifecycles, data and identity ownership, broker and worker services, SDK assets, platform integrations, release workflows, and user-facing apps.
- Design each module for **standalone** local execution, **embedded** Desktop operation, and **federated** service use. Document which abilities each mode needs. Keep UI rendering, domain logic, storage, execution, and platform adapters distinct. Use the same typed public service contract and application logic in each supported mode.
- Qt remains Dockpipe’s UI toolkit. PipeLang applications use Dockpipe’s first-class Qt integration for standalone windows and embedded views. PipeView can author views through that integration. Keep Qt presentation and native event handling on the client or host, with typed services independent of UI process lifetime.
- Consume Pipe Network Protocol (PNP) through the pinned PipeLang SDK from the independently released `pnp` repository, with the public C++ SDK available to native consumers. See [TASK-059](../open-federated-application-network/overview.md). Local discovery and independently executable service seams can proceed before federation.
- Keep compiler and SDK work with the [PipeLang owner](../go-first-pipelang-backend-services/overview.md). When a valid module requirement exposes an SDK or PipeView gap, write a minimal reproduction and owner-side acceptance test. Consume the published, pinned fix.

## Features and stories

The [core and CLI plan](core-and-cli.md) covers the runtime, service, package,
worker, and distribution ports. The [app module plan](module-plan.md) covers
desktop surfaces and the staging defects. Git is the proposed first federated
app. Its reference slice exercises shared protocol and engine boundaries
before more modules depend on them.

| Feature | Story | Acceptance evidence |
| --- | --- | --- |
| **MIG-F01 Inventory and baseline** | **MIG-101** Map modules and their user journeys, data, platform integrations, and owners. | Inventory assigns each current surface an owner, entry points, service and persistence contracts, compatibility risks, and a port or retained-native decision. Identify gaps in representative test coverage. |
| | **MIG-102** Extract existing feedback into linked bug and migration stories. | Each issue has an observable symptom, reproduction or missing-evidence note, impact, owning feature, and regression check. Deduplicate against current task owners. Capture supported-platform cold/warm timings for UI interaction, async work, remote operations, and cancellation. |
| **MIG-F02 Shared migration contracts** | **MIG-201** Specify typed service boundaries, event and operation states, host SDK contracts, and the PipeView composition model. | Define success, cancellation, failure, timeouts, progress, recovery, version negotiation, and compatibility across deployment models. One fixture suite runs against local and remote implementations. |
| | **MIG-202** Define data and release migration, rollback, and native ownership. | Test upgrade from an existing installation with settings, data, and permissions. Verify interrupted migration and rollback. Document native adapters that remain necessary for OS integration and performance. |
| **MIG-F03 Reference slice** | **MIG-301** Select a bounded but representative module with I/O, UI, and typed failure paths. | Capture its current behavior and known bugs, approve the target contract, and show it running offline standalone, embedded, and federated where applicable. Use the public SDK and test with existing data. |
| **MIG-F04 Incremental module rollout** | **MIG-401** Port modules in dependency order, keeping compatible entry points during transition. | Each slice proves agreed parity, approved fixes, data compatibility, support on its target platforms, and rollback. Run failure, cancellation, UI responsiveness, and remote permission tests before switching any default. |
| | **MIG-402** Retire old implementations after their consumers move. | Confirm supported callers, persisted data, and package extensions work through the replacement. Record remaining platform dependencies and remove the legacy path only after the replacement and rollback gates pass. |
| **MIG-F05 Full product cutover** | **MIG-801–816** Port the core, CLI, runtime services, package tooling, workers, and distribution. | A full installed release passes the common service contracts and platform qualification gates. Every in-scope legacy path has a removal result or a reviewed retained-native decision. |

## DockPipe MCP and REST SDK

[The MCP and REST SDK story](https://github.com/Dockpipe-Industries/dockpipe-packages/issues/34)
uses the Go service as the compatibility baseline for this port. Keep the
versioned REST routes, MCP tool schemas, and result and error shapes in the
[public contract](../../../runtime/mcp-registry.md). Use the CLI inventories
in [core and CLI](core-and-cli.md) and the GUI inventories in the
[module plan](module-plan.md) to map public operations to that contract.

Run the same acceptance fixtures against the Go host and the PipeServe
candidate before changing the default. Cover operator approval for the exact
workflow and target, reconnect by stable run ID, cancellation after live
worker output, and equivalent monitoring with the embedded and configured brokers. Include
scoped paired operations and their denial paths as each service ports.
Verify that completed embedded monitor summaries survive a listener restart
with the original worker and bundle identity.
Preserve the signed delivery digest for ordinary bundles. For compiled package
deliveries, verify that the reviewed digest includes the generated runtime
metadata and that the paired worker loads that policy before executing.
Verify that selecting declared package dependencies binds their archive
digests and that embedded and paired workers stage the same reviewed closure.
DockPipe owns authorization, execution and state in both hosts.
See the [wire fixture and measured PipeServe limits](../../../runtime/mcp-pipeserve-contract.md)
for the shared acceptance command and current transport gaps.

## How fixes enter a port

- **Fix before porting** when a security or reliability issue affects current users and has a safe bounded repair. Carry its regression check into the new implementation.
- **Fix in the port** when the new module owns the root cause and the change has a measurable acceptance criterion. Track and review the behavior change explicitly.
- **Track independently** when a defect belongs to a shared service, dependency, or unrelated surface. Link the existing owner and record whether it blocks the slice.

Measure first and keep UI work asynchronous where it involves I/O or expensive work. Include evidence for fast first paint, responsive switch/navigation, bounded request fan-out, cancellation on context change, and recovery without duplicate operations. Set numeric per-module budgets from the baseline. Keep any behavior change involving data, permissions, or public APIs visible in the migration review.

## Review quality

Each slice starts with the current behavior and constraints, a proposed service and ownership boundary, and comparable fixtures. Reviews examine duplicate rules, execution and memory costs, resource lifetime, authorization, cross-platform behavior, and the steps required to add a representative feature. Record the code paths retired and the boundaries that remain. A PipeLang facade alone does not complete a port when the application policy still lives in the old implementation.

### No-shortcuts rule and PipeLang proposals

- Preserve the behavioral, compatibility, security, and resource guarantees of each slice. Carry forward regression coverage. Any deliberately reduced scope stays open with its owner and acceptance evidence.
- When a port needs repeated boilerplate or a native workaround, assess whether a reusable PipeLang abstraction could hide incidental complexity while keeping the code clear. Bring the opportunity to the PipeLang owner with a small before-and-after example, affected consumers, and consequences for correctness, diagnostics, performance, memory, and compatibility. Consider a standard library, SDK, or language change at the layer that owns the problem.
- If a valid port requirement depends on a missing PipeLang capability, qualify the owning compiler, runtime, or SDK change first. Then use its published, pinned version and verify the migrated Dockpipe consumer. Keep optional language proposals visible for review without making them prerequisites for unrelated slices.

Set measurable gates before choosing a cutover. Compare peak and steady-state working set, allocation churn where supported, buffered data, and resource release after cancellation, repeated operations, and failure. Measure startup and steady-state latency at realistic loads. Run the same contract on native Linux, macOS, and Windows for supported functionality, with explicit platform-only capabilities and limits. Treat lower memory use as an outcome to demonstrate.

## Local issue drafts and review order

Use the task ID as the epic identifier. Use the feature and story IDs above as stable local references. Further drafts should include a parent ID, user outcome, scope and exclusions, dependencies, current evidence, and acceptance checks. Bug drafts also include reproduction, platform, expected and observed behavior, and whether to fix before, during, or independently of the port.

The next planning review chooses the inventory owner, representative platforms, reference module, and first release gate. Extract concrete module stories from that inventory instead of assigning implementation dates or GitHub issue numbers to these drafts. Sequence the port by dependencies and risk. Qualify the reference slice before broad migration.

**Open decisions.** Which first module proves the service and UI boundary with moderate risk? Which existing UIs require compatibility wrappers? Which OS capabilities justify retained native adapters? How long must existing settings, packages, and extension contracts remain compatible?
