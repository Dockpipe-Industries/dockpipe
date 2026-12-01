# TASK-059 — Pipe Network Protocol (PNP)

**Status.** Local backlog draft awaiting architecture review. Implementation, repository extraction, and GitHub publication require separate approval.

Create `pnp` as a new, independently released repository for Pipe Network Protocol (PNP), its reference connectivity runtime, and public C++ and PipeLang SDKs. Native apps can operate offline, connect through infrastructure their users control, or opt into managed infrastructure. This is the protocol foundation for the [full Dockpipe migration to PipeLang](../dockpipe-pipelang-migration/overview.md).

## Existing foundations and gaps

| Area | Documented foundation | Discovery question |
| --- | --- | --- |
| Identity and authorization | Paired workers, signed machine requests, and a local OS-authenticated operator. [Remote nodes](../../../runtime/remote-nodes.md) | Which authorities can become reusable application principals? Bidirectional delegation and cross-broker trust need independent contracts and proof. |
| Execution and routing | Bounded workflow delivery, worker admission, cancellation, results, and pinned blue/green selections. [Remote nodes](../../../runtime/remote-nodes.md#bluegreen-targets) | Which parts belong in generic sessions and target resolution? Keep workflow execution inside the Dockpipe adapter. |
| Connectivity and sessions | Desktop, terminal, and network features have separate broker paths. [Browser contexts](../remote-browser-contexts/overview.md), [remote desktop](../native-remote-desktop/overview.md) | Inventory each identity, grant, stream, and relay path before standardizing shared behavior. General P2P and NAT traversal remain proposals. |
| Packaging and hosting | Versioned packages, external resolvers, and a pinned PipeLang dependency. [Package model](../../../packages/package-model.md), [PipeLang backend services](../go-first-pipelang-backend-services/overview.md) | Determine which protocol, runtime, broker, and SDK artifacts can ship independently and record migration and compatibility costs. |

Discovery must cite source, tests, and protocol versions for each claim. Record verified behavior, platform gaps, and proposed work separately. Coordinate with [remote onboarding](../remote-node-onboarding/overview.md), [network policy](../configurable-networking/overview.md), [OIDC trust](../oidc-workload-federation/overview.md), and [storage mounts](../paired-storage-mounts/overview.md).

## Architecture invariants

- Standalone apps work without a broker, cloud account, desktop host, or full Dockpipe installation. Private self-hosted, direct, and managed deployments share portable public contracts.
- Identity, reachability, pairing, and authorization have separate lifecycles. The broker and resource host enforce directional capability and resource grants before admitting operations. Revocation ends affected sessions and blocks new work. Existing jobs and sessions retain the exact worker identity they started on.
- Brokers coordinate identity, discovery, policy, and session establishment. Applications own their storage, replication, caches, synchronization, and consistency policies. Keep large or latency-sensitive data on suitable direct links or authorized relays.
- First-party and third-party apps use the same public SDK. The networking stack has no dependency on Dockpipe Desktop, application business logic, or specific provider packages. Dockpipe, ForgePipe, and other consumers use pinned published artifacts.
- The C++ and PipeLang SDKs implement the same documented wire contracts and consume the same versioned schemas and conformance fixtures. Dockpipe services use the PipeLang SDK to implement typed application behavior. Native transports can sit behind a reviewed ABI where that reduces duplication and meets lifetime, platform, and performance requirements.
- The protocol repository owns trust, session, discovery, interoperability, and reference broker mechanics. Dockpipe owns workflow scheduling and admission, assignment and recovery, job and artifact state, and provider policy. The product worker implements Dockpipe’s service contracts using the protocol SDK.
- Prefer established transports, cryptography, and identity standards. Specify compatibility, negotiated capabilities, resource budgets, cancellation, timeouts, and partial failure at each remote boundary.

## Features and stories

| Feature | Story | Acceptance evidence |
| --- | --- | --- |
| **NET-F01 Discovery** | **NET-101** Inventory current networking, broker, execution, security, packaging, and PipeLang boundaries. | Map each surface to owner, source, wire version, caller, test coverage, and reuse or extraction decision. Record baseline local and remote behavior for Linux, macOS, and Windows. |
| | **NET-102** Review protocol boundaries and a staged extraction, including adapters for current callers. | Review all proposed decisions below. Produce a dependency graph, a compatibility budget, and a migration and rollback path for the first cross-repository slice. |
| **NET-F02 Independent foundation** | **NET-201** Specify identities, pairing, authorization, discovery, negotiation, extensions, and structured errors. | A second independent implementation exchanges normative fixtures without importing Dockpipe internals. Unknown required extensions and incompatible versions fail explicitly. |
| | **NET-202** Define typed request and response, events, subscriptions, and bidirectional streaming. | Conformance tests cover cancellation, deadlines, size limits, backpressure, ordering, reconnect, and replay semantics. |
| | **NET-203** Establish `pnp` and publish the reference runtime, self-hostable broker, C++ SDK, and PipeLang SDK. | Build and run in a clean checkout without Desktop or sibling repos. A C++ consumer and a PipeLang service interoperate using published artifacts. Run old/new and mixed-SDK fixtures for typed outcomes, bounded streaming, cancellation, trust, and version negotiation before promotion. |
| **NET-F03 Secure connectivity** | **NET-301** Define application and service identity, resource-level grants, filtered discovery, and supervised sessions. | Denied identities cannot discover resources, read sibling folders, submit ungranted workflows, or bypass the same rules through direct endpoints. Threat-model tests cover the cases below. |
| | **NET-302** Support authenticated direct links, NAT traversal, and relay fallback. | Run local, private self-hosted, and restricted-network fixtures. Verify bounded fallback, equivalent policy across transports, isolation, and teardown on revocation within the published bound. |
| | **NET-303** Define logical targets and failover. | Exercise zero, one, and multiple eligible targets. Detect a changed binding before submission and demonstrate that existing work stays pinned during failover and rollback. |
| **NET-F04 Reference application** | **NET-401** Select one small Dockpipe module and implement it against the public SDK. | The same contract and service logic pass offline standalone, embedded, and federated tests. A local Qt front end hosted through Dockpipe can call the local or remote service. The protocol and SDKs remain independent of Qt. |
| **NET-F05 Ecosystem options** | **NET-501** Specify cross-broker federation and third-party bindings after single-broker qualification. | Two independently administered brokers prove explicit trust, tenant isolation, grant intersection, downgrade refusal, and independent recovery after a trust link is revoked. |
| | **NET-502** Evaluate ForgePipe and optional managed developer infrastructure. | A workload and latency study covers multiplayer discovery, lobbies, peer connectivity, and authoritative servers. A separate service design covers managed brokers, relays, backups, storage, database and compute, with self-hosted equivalents and an explicit developer metering and tenant model. |

Sequence discovery and review → minimal independent foundation → secure connectivity and first reference app → incremental consumers → ecosystem expansion. Basic authorization and conformance are prerequisites for the first reference app. Federation and managed services wait for that proof.

## Proposed architecture decisions

| Decision | Options and review evidence |
| --- | --- |
| Repository and release topology | Plan `pnp` with `protocol/`, `runtime/`, `broker/`, `sdk/cpp/`, `sdk/pipelang/`, `conformance/`, `tests/`, `examples/`, and `docs/`. Review license, ownership, CI, artifact distribution, wire-version policy, and rollback before extraction. |
| Protocol and transport | Compare reuse of current transports with standard RPC and streaming choices. Decide negotiation, current and previous version support, extension registries, and the independent implementation language based on conformance and interoperability cost. |
| SDK implementations and native ownership | Define how SDKs share schemas and fixtures, and compare sharing transport primitives against independent implementations. Document buffer ownership, copy and callback lifetimes, error and cancellation propagation, and memory limits at any host boundary. |
| Runtime deployment | Compare embedding and a shared local service. Measure footprint, startup, throughput, and recovery. Prove separate application identities and grants before sharing a broker connection. |
| Trust boundary | Decide principal and tenant representation, trust and key rotation, pairing, revocation propagation, audit retention, direct/relay policy, and recovery after broker failure or compromise. |
| Data and hosting | Compare local files or databases, client-server, peer-hosted, distributed, and hybrid patterns. Defer storage providers and backup policy to opt-in services or extensions. |

## Release and security evidence

- Publish a threat model covering malicious clients and workers, broker compromise, incompatible peers, transport downgrade, confused deputies, tenant leakage, unauthorized pre-queue submissions, and grant revocation on direct and relayed sessions. Exercise both broker and host enforcement. Scope shell access through verified execution isolation where required.
- Run normative wire fixtures, a second implementation, mixed-version tests, rollback exercises, and platform regression tests for pairing, execution, cancellation, Files and Git, session lifetimes, and package-based installation. An unsupported mandatory capability fails closed.
- Establish numeric latency, memory, delivery, and revocation gates from reproducible baselines in NET-101. Include packet loss, partitions, relay traffic, concurrent sessions, and restart recovery. Keep live customer tenants and permissions outside qualification.

**Non-goals.** Mandatory managed services, a browser runtime, blockchain, new cryptographic primitives, shared storage as a protocol requirement, and a one-step replacement of the current network stack. Game replication, prediction, lag compensation, and anti-cheat stay in ForgePipe. Developer tools, collaboration, engineering simulation, peer file sharing, and games are candidate examples after the reference app.

**Open risks.** Premature extraction can freeze accidental internal contracts. Direct paths complicate revocation and diagnostics. Federation multiplies trust, identity, and downgrade risks. Decide the first independently testable protocol slice, the first reference application, and which supported platforms need native admission and recovery proof before promotion.
