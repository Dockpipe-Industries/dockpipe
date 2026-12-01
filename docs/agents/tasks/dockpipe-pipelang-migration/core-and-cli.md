# Dockpipe core, CLI, and service port stories

These drafts complete the product scope of [TASK-060](overview.md). The [app module plan](module-plan.md) owns user-facing app slices and staging bug disposition. This plan owns shared CLI and engine behavior the apps consume. Paths describe the current checkout. Story boundaries are proposed.

## Source and responsibility coverage

| Current area | Responsibility and stories |
| --- | --- |
| `src/cmd`, `src/lib/application` | CLI dispatch and compatibility, workflow and package entry points, lifecycle and service use cases. MIG-801–810, MIG-812–814. |
| `src/lib/domain`, `src/lib/model`, `src/schemas` | Typed contracts, validation, authorization, execution state, records, and configuration. MIG-802–805, MIG-807, MIG-809–811. |
| `src/lib/infrastructure`, `src/lib/internal` | Host process and filesystem access, Docker and VM adapters, Git, native credential and platform integration, persistence and transports. MIG-804–805, MIG-808–813. |
| `src/cmd/workerhost`, `application/internal/remotecmd`, `infrastructure/remote` | Operator CLI, product broker, worker, service lifecycle, and protocol integration. MIG-810–813. Paths in this row are relative to the repository or `src/lib`. |
| `src/lib/sdk`, `src/lib/controlassets`, `src/lib/runtimeassets`, `src/lib/sdkassets`, `tooling` | Installed SDK, editor and helper tooling, assets, package consumption, and host interfaces. MIG-806, MIG-814–815. |
| `src/dockpipe-app`, `workflows`, `tests`, `release` | App integration, build, distribution, platform proof, and retirement of old release paths. MIG-814–816 and [app stories](module-plan.md). |

## CLI and engine

### MIG-801 — Port the CLI over shared typed application services

**Outcome.** Keep a first-class CLI for local and remote use. Port argument handling, dispatch, cancellation, errors, and output formatting while sharing business services with the apps and workers. Keep compatibility adapters for existing scripts during migration.

**Acceptance.** Compare installed old and new binaries on the command inventory, exit codes, stdout/stderr, JSON, streaming, signal handling, paths with spaces, and working-directory rules. Test supported automation on native Linux, macOS, and Windows. Show a new command consuming an existing service without reimplementing its rules.

### MIG-802 — Unify configuration, workflow parsing, and schema validation

**Outcome.** Put schema validation, authored YAML semantics, typed inputs, version handling, and settings precedence in PipeLang. Reuse the same contract in compile, validate, run, Studio, language tooling, and packages.

**Acceptance.** Compare valid and invalid legacy definitions, diagnostics, null/default handling, package imports, and unknown-field behavior. Verify equivalent CLI and editor results, source spans, bounded bad-input handling, and compatibility with installed workflow packages.

### MIG-803 — Port workflow planning, runtime selection, and packaged calls

**Outcome.** Implement invocation, targets, capabilities, dependencies, runtime selection, tool resolver selection, and strategy/lifecycle composition in PipeLang. Preserve the existing meanings of workflow, runtime, resolver, and strategy. [Architecture model](../../../concepts/architecture-model.md)

**Acceptance.** Compare normalized plans for host and container steps, nested package calls, capability failures, environment resolution, and selected runtimes and strategies. Prove validation and preview share planning rules with execution. Missing or ambiguous prerequisites fail before side effects.

### MIG-804 — Port execution, process supervision, and native runtime adapters

**Outcome.** Move orchestration and lifecycle state to PipeLang. Keep process groups or job objects, signals, PTY/ConPTY, Docker and VM provider calls, and native isolation mechanisms behind small host interfaces.

**Acceptance.** Exercise concurrent runs, output limits, cancellation, graceful stop, forced cleanup, process trees, and crash recovery on every supported host. Verify container and host isolation explicitly. Compare latency, peak memory, buffer growth, and cleanup under sustained output and repeat cycles.

### MIG-805 — Consolidate storage, paths, state, and artifacts

**Outcome.** Implement one model for project, user, package, session, and artifact scopes, with explicit permissions and storage responsibilities. Port state transitions and result records. Reuse host primitives for atomic publication, file locks, and durability.

**Acceptance.** Read supported existing stores. Test safe path resolution, interrupted writes, concurrent writers, rollback, and retry without duplicated work. Measure state migration cost, artifact streaming memory, and bounded retention with large stores.

## Packages, toolchains, and platform security

### MIG-806 — Port package authoring, compilation, assets, and packaging tools

**Outcome.** Port compile, materialize, pack, and publish-plan behavior, including repository tooling, native templates, and SDK asset delivery. Keep CLI and SDK representation aligned. External packages retain their own implementation and release ownership.

**Acceptance.** Rebuild representative workflow, resolver, and native SDK packages from identical inputs. Compare manifests and artifact content, test clean install of published artifacts, and verify reproducible output where the current format promises it. Qualification uses installed SDKs without sibling source checkouts.

### MIG-807 — Port catalog, resolution, install, and dependency lifecycle

**Outcome.** Move catalog lookup, version pin selection, archive resolution, trust and checksum decisions, installation planning, and update/recovery policy into shared PipeLang services.

**Acceptance.** Cover supported package versions, resolver precedence, offline cached installs, collisions, invalid signatures and checksums, conflicting host requirements, and interrupted install/retry. Compare memory for bounded archive reads and avoid rescanning unchanged stores on hot paths. Carry the existing archive-backed workflow catalog fixture and verify package discovery under isolated installed state.

### MIG-808 — Port platform environments, provider adapters, and observability collection

**Outcome.** Share Environments policy and inventory for machines, VMs, and containers. Keep Docker, hypervisor, OS queries, and provider APIs behind capability-specific adapters. Reuse one schema for lifecycle and observation outcomes.

**Acceptance.** Compare supported inventory, provisioning, startup, diagnostics, cancellation, and teardown on each platform. Native adapters return typed unsupported states for unavailable capabilities. Test existing provider storage, exact resource identity, access revocation, and lost connectivity before confirming an outcome.

### MIG-809 — Share secrets, authorization, and host identity rules

**Outcome.** Move policy composition, grant semantics, and admission decisions to PipeLang. Keep native key custody, OS authentication, and verifier primitives at narrow audited boundaries. Workflows, sessions, CLI, and apps call the same policy implementation.

**Acceptance.** Exercise lock, expiry, invalid identity, changed grants, unauthorized roots, and refusal before workflow queueing or resource materialization. Verify redacted events and bounded policy processing. Separate native authority tests from protocol and policy tests so passing a simulated case does not qualify an OS credential flow.

## Protocol, broker, and workers

### MIG-810 — Integrate the pinned PNP SDKs

**Outcome.** Consume a published PipeLang SDK for typed Dockpipe service endpoints and clients. Use the published C++ SDK for native consumers where appropriate. Keep one set of wire schemas and conformance fixtures across both languages. Preserve a compatibility bridge for existing broker and worker deployments during the transition.

**Acceptance.** Show an installed C++ client and a PipeLang service interoperating under the same published contract version with request, response, cancellation, subscription, and bounded stream fixtures. Review buffer and callback ownership across any FFI. Verify mixed versions and named incompatibility errors. [Protocol epic](../open-federated-application-network/overview.md)

### MIG-811 — Port Dockpipe broker scheduling and durable admission

**Outcome.** Implement the product broker’s grants, queue, exact-target admission, assignment, delivery, result, and recovery state in PipeLang using protocol identity and sessions. Broker control and resource-host authorization remain independent.

**Acceptance.** Deny unauthorized or stale submissions before queueing. Exercise idempotent retry, grant change before assignment, lost replies, restart recovery, and terminal outcomes. Preserve blue/green preview checks and pinned assignments. Demonstrate old/new broker and worker rollout directions approved by MIG-810 and cover mixed-version refusal.

### MIG-812 — Port workers and registered service lifecycle

**Outcome.** Use shared PipeLang operation handling for work receipt, host-side admission, heartbeats, logs, artifacts, cancellation, and recovery. Encapsulate boot/service registration and local session integration in host adapters.

**Acceptance.** Prove headless service operation before sign-in where supported, native startup and upgrades, single consumer ownership, retained pairing, interrupted assignment, and graceful shutdown. On Windows qualify Service Control Manager operation independently of signed-in desktop features. Measure worker startup, steady-state memory, and repeated-job cleanup.

### MIG-813 — Consolidate Git, Files, and managed session adapters

**Outcome.** Give the CLI, apps, and remote services one implementation of Git review and mutation, Files resource handling, and session control per capability. Keep repository, filesystem, and terminal actions on the resource owner with the existing native primitives until replacements qualify.

**Acceptance.** Use the same contract fixtures through CLI, local app, and federated calls. Exercise stale review, interrupted mutation, root boundaries, large file and diff streaming, cancellation, and revoke/close. List old paths removed and confirm the native adapter does not reimplement service policy. This is the core counterpart to MIG-501–506 and MIG-610.

## Tooling, releases, and retirement

### MIG-814 — Port user and contributor tooling with the published SDK

**Outcome.** Align command documentation, editor schema support, build/test workflow entry points, and SDK generation with the new typed contracts. Preserve installed editor and package consumer compatibility during cutover.

**Acceptance.** Install the CLI and SDK in clean native environments. Author and validate a workflow, build a package, add a small typed service, and call it locally and over the protocol. Compare the code and handoffs required against the current approach. Track compiler or library gaps in PipeLang with consumer fixtures.

### MIG-815 — Qualify distributed releases and rollback

**Outcome.** Update native packaging, package of record, distribution channels, and continuous integration. Record which executable, worker, broker, and SDK version each installed release uses. Upgrade with explicit compatibility and data migration gates.

**Acceptance.** Test clean install, upgrade, and rollback with supported signed artifacts across Linux, macOS, and Windows. Verify all running components use the intended version, existing state can reopen, and baseline release defects stay linked to their owners. Test paired and standalone installs independently.

### MIG-816 — Prove whole-product cutover and retire superseded implementations

**Outcome.** Track every command family, service, data format, and release artifact until ported or explicitly retained at an audited native boundary. Remove compatibility implementations only after their supported consumers and rollback windows are covered.

**Acceptance.** Publish a disposition ledger and full installed parity matrix. Reviews compare rule duplication, steps to add a feature, p50/p95 latency, peak and steady memory, cleanup and resource counts, and repeated failure or cancellation. Validate common behavior on supported platforms and record deliberate differences. The completion decision covers the entire product, including the CLI and engine.

## Rollout order

Baseline CLI, engine, and platform contracts first. Prove a small vertical slice with existing adapters and both installed protocol SDKs. Migrate shared engine and state responsibilities by dependency, then broker and worker dispatch. Port each app or command family over the same service implementation as its owners transition. Require installed compatibility and rollback evidence before dropping legacy entry points.
