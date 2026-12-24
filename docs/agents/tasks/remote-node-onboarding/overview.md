# TASK-036 Remote Node Onboarding

[Issue #462](https://github.com/Dockpipe-Industries/dockpipe/issues/462) tracks
cross-directory inventory, disabled-service recovery, per-role removal,
a second-role warning, occupied broker address checks, role-aware authority
monitoring, tunnel health and recovery, and verified native desktop repair. See
[remote nodes](../../../runtime/remote-nodes.md) for the operator contract.
Native service-manager qualification remains open.

[Desktop broker resolution #525](https://github.com/Dockpipe-Industries/dockpipe/issues/525)
extends the existing binding handoff for [paired workflows #526](https://github.com/Dockpipe-Industries/dockpipe/issues/526).
See the [foreground broker contract](../../../runtime/remote-nodes.md#desktop-broker-resolution-for-a-paired-workflow).
[Local isolation #527](https://github.com/Dockpipe-Industries/dockpipe/issues/527),
[approval UI #528](https://github.com/Dockpipe-Industries/dockpipe/issues/528) and
[provider qualification #529](https://github.com/Dockpipe-Industries/dockpipe/issues/529)
share the same pending handoff. Verify native multi-account isolation, device
enrollment and provider UI on each target before marking qualification complete.
For #528, verify [per-use signing](../../../../src/dockpipe-mobile/README.md#offline-biometric-check)
on physical devices before recording a paired approval. Exercise QR sign-in,
desktop code confirmation and a separate workflow request with the
[interactive broker](../../../runtime/remote-nodes.md#require-a-decision-from-another-device).
The mobile workflow page polls only on explicit review. Shared inbox and
notification delivery remain tracked in #477 and #478.

The [0.6.41 staging desktop issue list](staging-desktop-triage.md) records the
remote workspace picker, connection setup, Files editor, macOS permissions,
Homebrew, and Windows responsiveness and security reports. Each issue has
an acceptance check.

The [pairing and managed broker plan](pairing-and-managed-broker.md) defines
the default connection flow, Advanced broker hosting, the Windows boot worker
and the Cloud identity and backup boundaries.

The [blue and green connection group plan](connection-groups.md) covers
the stable `prod` target, authoritative slot resolution, pinned jobs and
sessions, and isolated cutover and rollback qualification.

The [bidirectional remote testing plan](bidirectional-remote-testing.md)
covers delivery into Windows and tests originating from Windows against a
second machine on the same broker.

## Background worker parity

The current source adds per-user Windows Task Scheduler registration and Linux
OpenRC and XDG desktop startup paths alongside LaunchAgents and systemd user
units. The existing pairing remains the authority for supervised workers.
The worker also keeps polling after transient relay failures outlast one
request retry budget. Installed service startup, crash recovery and logon
recovery remain distinct qualification checks for each backend.

Physical Win11 validated the corrected Scheduler adapter with an isolated
native executable. It normalized the trigger account to the owner SID,
matched the unified scheduling configuration on readback, and verified
demand start, repeat activation and exact cleanup. The full private x64
CLI then activated a temporary owner-bound task on physical Win11, recovered
from a transient relay failure and passed independent cleanup verification.
The native Scheduler failure retry did not relaunch a force-terminated action.
The private q15 CLI now verifies the task before arming its one-minute
registration repetition. On physical Win11 it relaunched after a forced exit,
kept one process across the next repetition and explicitly replaced the task
with the same configuration. MSI installation, actual Windows sign-in and
native ARM64 remain open.

## Windows foreground delivery checkpoint (2026-11-17)

The Windows worker uses a private NTFS lock shared by pairing and delivery.
The lock excludes another worker or pairing attempt and prevents replacement
while held. Windows workflow children receive the Windows user and shell
environment through the existing allowlist and run in the existing Job Object.
The released Machines page tells Windows users how to start the paired worker
in PowerShell. The candidate adds worker service registration on Windows.
Broker hosting remains a Linux and macOS capability.

On 2026-11-20, physical Win11 resumed delivery after its existing foreground
worker started and the broker's public connector recovered. A packaged
PowerShell workflow failed at a 264-character script path and passed with the
same digest under a shorter submission ID. The worker now shortens long
Windows delivery staging names without changing submission IDs or reusing
legacy staging. Native validation on the physical host ran the same staging
code with an equivalent 264-character fixture, invoked PowerShell through
the 242-character compact path and rejected duplicate staging. The existing
paired worker still uses 0.6.39 and has not been upgraded.

The installed Pop!_OS workflow picker omitted a paired physical Windows worker
that accepted CLI delivery. The source now publishes a signed, expiring
workflow-only entry for a paired worker with delivery enabled and feature mode
off. The saved-workflow picker can use that entry while keeping the shared
workspace on its current machine. The broker checks the captured identity
through assignment and the worker checks it before execution. The rebuilt picker
selected a staged delivery-only worker on a disposable Windows 11 Enterprise
Evaluation x64 VM running build 26300 and returned the exact PowerShell workflow
artifact through the isolated broker. The physical pairing still needs to be
rerun with matching broker, worker and operator builds.

Native Windows VM checks pass for lock contention and release, cancellation,
revocation, workflow execution with returned artifacts, and result journal
recovery. A Windows CLI built from the current checkout also paired with an
isolated Linux broker and returned a delivered PowerShell workflow result.
That test used the broker's signed approval protocol with a test hardware key
credential. The full local MSI upgraded the retained Windows VM from 0.6.38
to 0.6.39, installed the exact tested CLI and Start menu shortcut, and passed
the deployed desktop and managed-terminal smoke. The broader Windows desktop
suite still has ten failures and six skips.

A paired physical Windows 11 worker ran a broker-delivered PowerShell workflow
before VM tooling was installed. A subsequent workflow verified and installed
QEMU 11.1.0. The paired worker then booted a disposable, network-disabled x86
diagnostic guest under WHPX and returned its serial marker and QEMU exit code.
The first-party `windows-vm` workflow subsequently resolved the `vm` runtime
and reached the Windows QEMU backend using workspace-local Bash and GNU
timeout. A standalone Windows evaluation fixture was then copied to both
test hosts over private TLS and verified against the same SHA-256. The
Windows QEMU launcher required a test-copy PowerShell argument fix to reach
native guest launch. WHPX then exited at runtime before guest readiness, and
the broker heartbeat stopped the TCG attempts before they returned a guest
witness. A 110-second PowerShell-only probe on the same worker returned
successfully. A shorter TCG run used an ephemeral overlay, reported a running
QEMU guest over QMP, and captured the start of boot from the test disk. Guest
SSH timed out. A separate readback found zero QEMU processes from that delivery
and zero listeners on its three loopback ports. A two-vCPU TCG retry also
lost the broker heartbeat before guest readiness, after its 100-second
progress marker. The broker journal did not identify the failed heartbeat's
underlying error. The retry's postflight confirmed zero test-owned QEMU
processes and loopback listeners and a matching base-image SHA-256. Guest
command execution, managed persistence and graceful guest shutdown remain
unverified.

The Windows QEMU argument fix now lives in the owning resolver package. Its
two launch modes passed a PowerShell argument and exit-code regression.
The worker now retries transient workflow heartbeats within the existing
20-second deadline and reports a sanitized failure category. Focused tests
passed on the physical Windows worker and under the Linux race detector.
The full Linux remote package suite passed. The installed worker still uses
the earlier executable.

On the physical Windows worker, WHPX with the Westmere CPU model and
`kernel-irqchip=off` kept QEMU running through the readiness interval.
At 105 seconds, the guest still showed the boot spinner and neither SSH nor
the guest agent responded. The workflow reached its readiness timeout and
the postflight found zero test-owned processes or loopback listeners.

Local KVM controls booted the same evaluation disk to the Windows lock screen
from an overlay with fresh firmware variables, without TPM or Secure Boot.
QEMU 11 with the Westmere CPU model and bundled EDK2 firmware also booted
the guest, and a loopback-only forward received its SSH banner. A single-vCPU
WHPX run still timed out, with the display uninitialized at 105 seconds.
With Westmere and the default WHPX interrupt controller, the physical Win11
worker reached the Windows lock screen and received the guest SSH banner.
Authenticated readiness still timed out, and the guest agent did not respond.
The KVM control completed SSH key exchange and required authentication.
Postflight found zero test-owned QEMU processes or loopback listeners. A
hash-verified heartbeat-fix candidate is staged in a private Win11 delivery
workspace for a foreground test.

A local QEMU 11 KVM control reached the lock screen on two boots with the
same writable overlay and fresh firmware state. Windows performed an ACPI
shutdown on each boot, and both QEMU processes exited cleanly.

The broker returned the corrected physical Win11 diagnostic. The guest
reached the Windows lock screen under WHPX and presented an SSH banner.
Authenticated SSH and Guest Tools readiness remained unverified. The exact
postflight found zero QEMU processes and zero listeners on the run's three
loopback ports. The fixture used provided-only mode without an explicit
private SSH identity.

A separate macOS qualification worker completed hardware-key pairing and ran
the digest-bound readiness workflow on Darwin ARM64. It opened the verified
QCOW2 read-only. The existing macOS enrollment still matched its prior
broker read-back. The x86-64 emulator advertised TCG. Guest execution and
lifecycle qualification remain open on this Mac.

A follow-up inventory verified the physical Mac's signed native app bundle and
recorded the separately installed Review CLI. That CLI initialized a fresh
project and ran its workflow on macOS ARM64 with a clean environment and a
canonical project path. The live GUI workflow remains open.

## Host-authorized disposable guest enrollment (2026-11-19)

Automate the installation and enrollment of guests owned by the qualification
harness. Keep the ordinary physical-machine flow on hardware-key pairing.

- The operator authorizes an authenticated host to enroll a bounded set of
  disposable guests for a particular run. The authorization names the broker,
  parent machine, run, allowed worker capabilities, guest limit and expiry.
  Guest workers cannot enroll other machines.
- The harness installs the pinned Dockpipe artifact through the owning VM
  transport. It obtains a guest-generated public identity through the same
  run-owned transport. The host binds one enrollment to that key and the
  exact guest and run. The guest proves key possession. Approval consumption
  and enrollment publication must be atomic and support exact read-back.
- The broker checks the grant on worker authentication and when it admits or
  renews a session. Expiry, parent revocation or teardown revokes the guest.
  The harness verifies worker absence and owned session cleanup. Retries
  reconcile the original identity. Cached images and bootstrap media contain
  no broker or guest private identity.
- Prove install, exact enrollment, a real remote workflow, rejection of
  sibling and replayed claims, expiry, revocation, restart and exact cleanup
  on a disposable guest before widening coverage.

The broker and CLI implement the workflow-delivery grant, guest-generated
claim, expiry, and host teardown. Use the [guest enrollment commands](../../../runtime/remote-nodes.md#enroll-guest-workflow-workers-through-their-host)
through the owning guest transport. An isolated broker and a disposable
Ubuntu 24.04 VM passed candidate DEB installation, delegated enrollment,
delivery of a real workflow, host release, exact guest removal, worker
exit and unchanged cached base verification. The isolated broker used the
test operator authority. In the guided Ubuntu driver the optional run grant is
paired with pinned CLI and desktop DEBs at the same version. The driver records
the published baseline before the upgrade, verifies the installed executables
against the selected packages, and releases the grant before the first shutdown.
A subsequent isolated run used the broker's reported grant limit to admit one
guest. Shared grants are rejected before the driver boots the guest because
teardown releases the entire grant. The guest receives the original preparation
request fields and can still run the previously qualified worker build.
The installed Ubuntu candidate also published a workflow-only target, ran a
workflow addressed to that exact target, and disappeared from discovery after
release. The broker rejects broader catalogs and reclaims idle guest
registrations with inactive grants when issuing a new grant. It retains
guests with unresolved jobs for reconciliation. The combined guided GUI
path and coverage of other worker capabilities remain open.

## Remote feature continuation (2026-11-08)

Remote container terminals now have an independent worker grant, exact prepared
references and daemon/ExecID recovery metadata. Git/native mutation recovery uses
an owner-selected delegated Linux cgroup or pre-effect kernel boot fence; uncertain
Docker control requires separately authorized retirement of the captured container.
See [the canonical coverage guide](../../../runtime/invocation-validation.md) for
the trust boundary, macOS reboot requirement and legacy-receipt limits.

The reviewed broker and Darwin arm64 worker updates were approved and applied,
with fresh hardware-key pairing and scoped test grants. Live Files, Git commit,
host PTY, actual container shell/resize/verified close and typed container controls
passed. Live findings repaired EOF close, receipt publication locking, catalog
heartbeat preservation and known cancellation receipts; the original uncertain
terminal obligation remained intact through same-boot rejection. After a separately
approved reboot, exact-reference container reconciliation and retirement passed;
readback confirmed resource absence and catalog release. A real interrupted Git
commit likewise passed same-boot rejection and exact-reference post-reboot
reconciliation, preserving unknown status and repository head without replay. The
worker returned automatically after restart. The subsequent host-terminal pass
added pre-effect boot receipts and exact-reference recovery, fixed Darwin exited-PID
inspection, and hardened desktop close/quota validation. Actual interrupted host
recovery and normal Homebrew Colima login startup passed on the paired worker;
existing containers were preserved. The old receipt-less host reference remains
historically unknown, without an active orphan entry or invented cleanup proof.
See the canonical coverage guide for proof and remaining platform limits.
RDP/Cloudflare configuration changes stay last and have not begun.

The visible-app follow-up repaired missing local terminal companion packaging,
bounded remote typing latency and native Darwin whole-system monitoring. Installed
terminal I/O/resize/cleanup, paired-worker timing and live metric samples passed;
see the canonical coverage guide and
[platform support](../../../runtime/execution-observability.md#platform-and-transport-support).
Feature grants and monitoring opt-in remain independent.

Files/Git now also refresh while visible and avoid repeated navigation/review work;
the canonical coverage guide documents the bounded Files cache and its authority
invalidation. This does not expand worker grants or index the whole machine.

## Completed-job capacity and replay safety (2026-10-24)

- A consenting native validation worker reached the documented lifetime limit of 128
  retained jobs; all jobs were terminal, yet new delivery refused.
- The broker now keeps at most 128 recent jobs and archives oldest terminal metadata
  before admitting new work. Archived IDs preserve exact retry, result, cancellation,
  and worker-result identity; unresolved jobs never retire. Payload storage is unchanged.
- Private bounded immutable records, hot/archive overlap checks, and a persisted
  downgrade guard preserve fail-closed recovery. Backups include terminal archives;
  restoring stale broker metadata is not a supported rollback.
- Focused offline remote/domain tests pass, including restart, conflicting replay,
  incomplete state publication, malformed records, private path bounds, and canceled
  or unknown work. Native APFS and NTFS checks pass. The supported live broker
  service update preserved the original jobs, paired nodes and configuration;
  subsequent Mac package and visible UI validation resumed successfully.

## User-service upgrade recovery (2026-10-13)

- A live pairing failure was traced to a user service still pinned to an older test CLI,
  despite newer desktop installations. Application/package updates did not migrate that service.
- Remote info now reports registration drift, including executable-content changes at the same
  path. Machines offers explicit service replacement/restart with an interruption/custom-settings
  confirmation; hosted brokers have no local service action.
- `remote service --role broker|worker --replace` preserves remote identity/provider state,
  publishes the service definition atomically, and restarts through systemd or launchd. Failed or
  interrupted activation remains update-required until an explicit retry completes.
- Focused remote-command/broker race tests, service failure/retry/cancellation fixtures, launcher
  confirmation/refusal/retry checks, native Linux builds, Go vet, and Darwin arm64 test cross-build
  passed. Rendered UI was inspected; the repaired CLI detects the stale local registration.
- After separate user approval, the affected live Linux broker service was repointed from the old
  test binary to the installed 0.6.13 CLI and restarted. Its prior definition was backed up; no jobs
  were running. The process executable, active service, local broker response, and public tunnel
  response were verified. Revoked enrollments remained revoked until the user's subsequent pairing.
- The Mac subsequently paired and received a newly submitted `test` workflow. Its returned result
  failed at the workflow platform allowlist (`macos` excluded), establishing delivery and worker
  pickup but not successful workflow execution. Native service lifecycle qualification remains
  open; the new upgrade UI/CLI source is not published.
- The authorized portability follow-up enables 31 workflow definitions and matching manifests for
  macOS, including `test`, whose default Docker network is now bridge. See
  [TASK-033](../macos-platform-support/overview.md) and the
  [workflow support guide](../../../workflows/macos.md) for prerequisites and deferred paths.

## Worker setup completion and Activity roles (2026-10-13)

- The user confirmed that the Mac is successfully paired to receive workflows.
  The reported `remote.jobs` missing-operator-file error is an operator-only
  Activity request, not evidence of a submitted workflow failing.
- The launcher now starts the worker user service after successful pairing,
  discloses that behavior before the request, and reports startup failure while
  preserving pairing. The existing service button retries without re-pairing.
- Activity reads the public remote-info projection first. Receive-only workers
  get role guidance, no broker-wide jobs request, and disabled job-management
  actions. CLI operator commands give actionable setup guidance when credentials
  are missing; worker credentials never become operator credentials.
- Focused Go remote tests and the Qt launcher fixture pass. The UI fixture covers
  cancelled pairing, automatic service startup, startup failure and service-only
  retry, plus operator-to-worker Activity transitions. Linux builds pass.
- The broader `go test ./src/lib/... ./src/cmd` sweep was stopped after
  application-IR tests refused to compile generated Go outside the required
  containment runner. This is not full-suite proof; the guard was not bypassed.
- Test service commands are fixtures; no live service was installed or started
  during local verification. Staging promotion is tracked separately. Native Mac
  service readiness and an actual delivered workflow still need verification.

## Objective and authority

Connect Cloudflare through browser login, pair a Mac without SSH, deliver selected workflows with their assets and package dependencies, execute them on an
explicitly consenting worker, and return results. Preserve generic core execution and resolver-owned edges.
The user authorized initial implementation on 2026-10-03 and actual source delivery plus simpler
onboarding on 2026-10-05. This is objective `remote-workflow-delivery-onboarding`. Source/local verification does
not authorize live account mutation, service installation on the current host, or publication.

## File-free pairing and launcher workspace (2026-10-09)

- User authorized secure request/approve pairing and the workflow-focused launcher
  refresh after rejecting invitation-file transfer as onboarding UX.
- Generic remote endpoints now support operator-opened pairing windows, worker
  verification codes, explicit approval/denial, bounded anonymous requests and
  persisted credential identity. Existing file invitations remain supported.
- The launcher exposes Apps, Workflows, Machines and Activity. Machines owns the
  setup/pairing/service controls; workflow delivery previews sources and binds
  submission to their digest. CLI and private state remain the authority.
- Live broker DNS was isolated to the router relay: direct Pi-hole A/AAAA answers
  were valid while router responses were intermittently malformed. After disabling
  relay and renewing the Mac lease, the user confirmed public endpoint HTTP 401.
  This proves reachability, not completed Mac pairing or workflow execution.
- Local validation passes: application/internal command suites, remote domain and
  infrastructure tests, CLI tests, remote race-detector tests, and all seven Qt
  CTest checks. The Qt test exercises machine discovery, a displayed verification
  code, real process cancellation, and preview invalidation/digest submission with
  isolated fixtures. Screenshots were visually inspected.
- Linux CLI and launcher builds and a Darwin arm64 CLI cross-build succeeded.
  Native macOS/Flatpak UI and the live Mac workflow remain untested. The complete
  repository/compiler/release matrix was not run for this local UX iteration.
- Generated test builds: `/tmp/dockpipe-pairing-build/dockpipe`,
  `/tmp/dockpipe-pairing-build/dockpipe-darwin-arm64`, and
  `/tmp/dockpipe-launcher-remote-build/dockpipe-launcher`. Fixture screenshots:
  `/tmp/dockpipe-remote-ui-{machines,pairing,workflows}.png`.
- Existing live services and installed apps are not replaced, and this continuation
  has not been committed or published. Both broker and worker need the updated CLI
  before using online pairing; an older running broker cannot serve the new routes.

## Provider-aware remote setup (2026-10-09)

- User clarified that future Dockpipe-managed access means hosted service with Dockpipe
  Cloud account sign-in, rather than another locally hosted tunnel.
- The public catalog exposes resolved provider metadata. Machines shows the configured
  provider, version, hosting mode and endpoint, with explicit unknown metadata for legacy
  setups. Setup selects installed providers instead of free-text names.
- Generic hosted setup supports a package-owned authentication hook and validated private
  result, authenticated readiness before adoption, and hosted operator routing. It does
  not start a local broker. Existing local administration remains loopback-only.
- Provider changes preserve existing state and require separate state directories. No
  actual Dockpipe Cloud provider, account service, multi-tenant backend or automatic token
  renewal is implemented; these remain separate work.
- Verification: focused catalog/resolver tests, remote command and broker race suites,
  remote-command vet, Linux CLI/Qt builds and all seven Qt CTests passed. Dark/light
  fixture captures were inspected. No live hosted authentication or native Mac/Flatpak
  qualification was performed. Build/capture outputs remain under `/tmp`.
- Source changes and isolated validation only; no installed binaries, active broker,
  accounts or provider resources changed.

## Cloudflare dependency setup (2026-10-09)

- Live user testing reached successful browser authorization and tunnel credential creation, then
  exposed a package validator that incorrectly required `0600` for Cloudflare's `0400` tunnel file.
  The provider adapter now accepts either owner-readable mode without chmod, retains owner/link
  checks, and leaves generic mutable Dockpipe-state permissions unchanged. Package tests cover
  both accepted modes, rejected shared/unreadable/executable modes and links, and recovery without
  repeated tunnel creation. The local test package helper was rebuilt; the user retry passed credential validation and started the broker.

- Follow-up interactive UX repair: remote setup no longer runs an enclosing spinner, and dependency
  installation emits start/final results without timed heartbeat output while a child owns the
  terminal. A handoff message explains installer prompts and hidden password input. This is generic
  CLI behavior, with provider-specific installation still owned by the package.
- The real-PTY regression passes with the local CLI and reproduces prompt interference with the
  installed CLI. It holds a fake password prompt open beyond the old heartbeat interval, checks
  hidden input, and confirms installer failures propagate. No real sudo or Cloudflare calls occur.
- Local retry CLI: `bin/dockpipe-interactive-test`; package override remains
  `/tmp/dockpipe-remote-local-rfgbyfd5/packages`. The running installed CLI is not hot-patched.

- Fixed the native Debian/Ubuntu/Pop!_OS package dependency declaration after installed setup
  reported `installer_present=false`. Adapter and parent package versions advance to 0.3.1.
- The existing approval flow offers Cloudflare's signed APT repository installer, with architecture
  scoping, isolated repository refresh, download cleanup, and failure propagation. Provider logic
  remains package-owned; no engine or workflow-schema changes were required.
- Package tests execute the declared installer with isolated command fixtures, covering success,
  download failure, signing-key installation failure, and repository-refresh failure. The package
  test hook and focused core approval/preflight/bundled-tool regressions pass.
- Flatpak explicitly requires bundled `cloudflared`. Current package metadata, a fresh provider
  helper, and the lock-verified client passed preflight and client execution in the existing Flatpak
  Platform with networking and host integration disabled. This is dependency proof, not live remote
  setup or a full new release build. Native APT mutations were mocked, not applied to the host.
- Generated qualification files remain under `/tmp/dockpipe-cloudflare-dependency-nzpyzrmr`.
  No installed package, Cloudflare account, service, or release was changed by this repair.

## Delivery continuation (2026-10-05)

- State: completed for implementation and local verification. No worktree, commit, push,
  publication, live tunnel/DNS change, credential action, or persistent service installation.
- Implemented explicit worker delivery permission, bounded content-addressed source snapshots,
  safe private staging, package closure and workflow validation, and existing journal/result flow.
- Added CLI preview, source/extra input/package selection, profile-free opt-in pairing, next-step
  guidance, and resolver-owned desktop-session propagation with login progress.
- Real Linux delivery smoke passes with the original sender paths removed before worker start:
  new workflow, assets, extra input, package child workflow, logs, results and identity conflicts.
- Terminal proof passed: focused remote domain/infrastructure/CLI/resolver race suite; application,
  domain, infrastructure, model and CLI regressions; `go vet`; the standard remote package test hook;
  real CLI profile and delivery smokes; native Linux CLI build and Darwin arm64 CLI/helper builds.
  Final offline snapshot tests also cover oversized dependency manifests before YAML parsing.
- The full `go test ./src/lib/... ./src/cmd ./packages/remote/tools/...` attempt is not a pass:
  applicationir generated-Go checks refused the missing 1 GiB cgroup guard. The unrelated remaining
  pipelang compiler test was explicitly stopped after that failure. Its contained full campaign and
  Qt `make build` were not run for this remote-only change. Current application regressions pass,
  including the test recorded as failing in the earlier baseline below.
- Canonical docs and CLI help are updated; remote resolver/package versions are 0.2.0. Core remains
  provider-neutral, provider/browser behavior remains package-owned, and workflow YAML is unchanged.
- Generated binaries, cross-builds and test logs are under `/tmp`; smokes clean their temporary
  broker/worker state. No generated deliverables were added to source. HEAD, stashes and `.vscode`
  settings match the admitted handoff anchors. No additional task or subagent was created.
- Native Mac and live Cloudflare remain separate qualification; the new code is not published.

## Earlier completed state

- Added single-target delivery, private pairing/state, session-bound jobs, durable worker journals,
  cancellation, local workflow profiles, results, and bounded artifact collection.
- Added remote CLI commands and Linux/macOS user-service manifests.
- Added resolver-owned Cloudflare browser login, tunnel/DNS setup, credential separation, and
  preserved evidence for ambiguous provider mutations.
- Core has no provider names/imports. Existing workflow YAML semantics and TASK-015 fixtures stay
  unchanged. DorkPipe retains orchestration and placement ownership.
- Real Linux CLI loopback smoke passed: pairing, native workflow, artifact download, and submission
  idempotence. Race tests cover foreign worker sessions and saved-result recovery without execution.
- Existing `TestRunWorkflowStepsModeCliWorkdirOverridesInheritedEnvMap` fails with
  `resolve project checkout: lstat /path`; reproduced with pre-change `run.go` via a Go overlay.

## Earlier local verification

- Core domain/infrastructure/application/CLI regressions pass with the one independently reproduced
  pre-existing checkout-path test excluded. The unfiltered run remains a preserved failure.
- Focused race tests and `go vet` pass; package tests pass through the standard package test hook.
- The package source hook builds and compiles the resolver. Tarball readback confirms its helper
  has executable permissions and runs after extraction.
- Linux CLI/helper builds and Darwin arm64 CLI/helper cross-builds pass. No native Mac claim.
- Shell syntax and diff whitespace checks pass. The Qt launcher `make build` was not run; this
  change builds the CLI directly and does not modify the launcher.
- Generated outputs: remote helper, resolver staging and tarball under existing `bin/.dockpipe`
  runtime/store helpers; isolated test state and cross-builds under `/tmp`. No generated output
  belongs in the source commit. No account, installed service, commit, or push was performed.

## Remaining qualification

### Launcher provider setup (2026-10-12)

Source changes add a capability-filtered provider Marketplace action directly to
remote setup, return to setup with the installed provider selected, and retain an
existing connection's address while offering provider review from pairing. The
launcher delegates installation to the pinned package CLI and setup to the existing
provider contract; Cloudflare behavior stays package-owned. An explicit connection
refresh follows interactive setup. Local Qt fixtures cover missing providers,
legacy connection display, hosted/local selection and checksum-pinned installation.
Cloudflare fake-provider checks retain browser login, saved-state reuse and the
unknown-create refusal. Live account changes, native Mac UI acceptance and release
publication have not been performed for this change.

- Real Cloudflare browser/account/DNS/readiness with authorization.
- Native Apple Silicon execution, launchd, sleep/wake, and process teardown.
- The actual Nucleon benchmark workflow and source/compiler/measurement evidence on the Mac.

## Boundaries

Initial scope is a single-operator CLI. GUI onboarding, non-Debian native Linux dependency installers, Windows
workers, retention cleanup, large-corpus/whole-checkout synchronization, multi-tenant hosting, and DorkPipe graph
integration remain follow-ups. TASK-015 stays closed on fixture proof. TASK-033 owns wider Mac
qualification. Canonical behavior: [Remote nodes](../../../runtime/remote-nodes.md).

## Staging promotion qualification (2026-10-09)

User approved checkpoint, publication and promotion through js/dev and dev to staging.
The final pass refreshed the exact authored embed manifest for four new Cloudflare helper
files and repaired fresh pairing after access removal: explicit pairing rotates a revoked
credential and still requires a new operator-approved verification code. Tests retain the
old-credential rejection check. Local development CLI/launcher identities now include the
build commit and dirty state; release version injection is preserved.

## P1 authentication and lifecycle hardening refinement (2026-10-26)

Part of the [security and reliability initiative](../dependency-lifecycle/overview.md),
with TASK-039 owning shared authorization contracts, TASK-042 workload identities,
TASK-041 optional approval delivery and TASK-046 enrollment/passkey assessment.
This refines existing pairing ownership; no second pairing or identity task is created.

Inspection of `src/lib/infrastructure/remote/{broker,pairing}.go` found hashed
administrator/worker bearer credentials, operator-opened pairing windows, explicit
code approval and worker revocation. Invitation expiry is not continuing worker
session expiry; the inspected authenticated dispatch does not itself establish
hardware-backed approval or operation-scoped elevated authority. These are design
gaps to address, not evidence of exploitation or implemented enhancements.

Required P1 scope:

- Define mandatory hardware-backed FIDO2/WebAuthn security-key authentication for
  remote pairing authorization. Remote feature unlock uses OS authentication;
  per-operation hardware prompts are deferred configurable policy. Reuse
  established verification libraries and shared TASK-039 identity/grant contracts.
  Specify supported authenticators, RP/origin binding, user presence/verification,
  hardware provenance/attestation policy and enrollment/revocation/recovery.
  A generic or synced passkey must not automatically satisfy a hardware-key policy.
- Define bounded worker/admin session expiry, rotation and revocation, plus scoped
  authorization separate from pairing. Fail closed for missing/expired hardware
  assertions where required; recovery cannot silently downgrade the mandatory gate.
- Pairing only enrolls the machine. Installing/updating software, elevation and
  critical service restarts require exact target/action/plan authority checked by
  the executor at use. Unattended work requires a separately provisioned bounded
  policy; it cannot synthesize a hardware assertion or renew a human grant.
- Coordinate TASK-049/050 existing broker jobs and target recovery. Token renewal,
  reconnect and result retries cannot renew approvals or replay updates.

Acceptance/tests: reject software-only credentials under hardware-required policy,
wrong-origin/RP assertions, replay, expired sessions, revoked keys/workers and
merely paired privileged requests. Verify authorized local/headless human approval,
scoped unattended policy, loss/replacement of a hardware key, audit attribution,
and tunnel heartbeat-loss recovery with TASK-052. Preserve existing pairing
rate limits, private credentials and anonymous-approval rejection tests.

## Remote unlock and global auto-lock policy (2026-10-26 refinement)

User refinement: mandatory physical hardware-key verification applies to approval
of a new pairing. Routine remote operations use an OS-authenticated remote unlock
session; a hardware-key touch for every operation is not the initial requirement.
Per-operation approval rules and remotely delivered approvals remain future work.
This narrows the earlier hardware-approval wording; it does not relax broker-side
scope checks or separate maintenance/restart authority.

Provide one global, machine-level Dockpipe **Security > Remote access** policy,
consumed by the desktop, CLI and shared authorization service. The initial local
broker implementation is recorded below; remaining platform/hosted qualification
is still open.

- **Auto-lock after inactivity:** configurable duration; proposed default 5 minutes,
  with presets such as 1, 5, 15, 30 and 60 minutes plus a validated custom duration.
  Define supported bounds with the session contract. Changing the timeout must not
  silently unlock access. Do not add an unlimited session default.
- **Lock when the computer locks** and **lock on sleep:** separately configurable,
  enabled by default. Start locked after application/service restart; wake does
  not restore the old unlock session. Expose an immediate Lock remote access action.
- Measure inactivity from trusted local human interaction, never broker polling,
  telemetry, background jobs, API calls or automation. Document OS idle detection
  and supported fallback; unavailable lock/sleep integration must be visible.
- Protect the signing credential using the platform authentication/key-storage
  integration. OS reauthentication unlocks proof for a broker-verified scoped
  session; a UI flag or static bearer token alone cannot authorize remote actions.
  Mandatory hardware pairing cannot fall back to an ordinary OS password.
- Local auto-lock stops signing/issuing requests and invalidates local unlock
  state. Broker-side expiry and revocation remain authoritative even if the app
  is bypassed or disconnected. Negotiate a bounded remote session lifetime and
  refresh rules; background activity cannot extend it. A client preference cannot
  exceed a stricter broker policy or renew a separate operation approval.
- Locking prevents new remote actions; already admitted jobs can continue under
  their existing authority. It does not unpair machines, cancel work implicitly
  or change the lifetime of worker machine credentials.
- Keep policy out of project/workflow/package configuration. A repository, resolver,
  MCP client or background workflow must not weaken the user's global lock settings.
  Settings changes that weaken security require an authenticated operator context;
  tightening a policy takes effect immediately. Use one settings owner, not separate
  CLI/UI/MCP policy stores.

Acceptance/tests: cover inactivity boundaries, trusted versus background activity,
OS lock/sleep/wake, process restart, immediate lock, timeout changes while unlocked,
multiple clients, broker expiry/revocation, missing OS integration and a disconnected
client. Prove a direct API call cannot bypass locked/expired authority, mandatory
hardware pairing stays enforced, and existing admitted jobs continue correctly.
Coordinate shared contracts with TASK-039 and qualification with TASK-052.

## Mandatory hardware-key pairing implementation (2026-10-26)

Objective: implement local-owner registration and broker-enforced hardware-key
pairing for review, including persistent identities on both sides. Per-action
prompts, OS-authenticated remote unlock/auto-lock, remotely delivered approvals,
publication and live machine migration remain excluded from this implementation.
The later global lock policy is machine-level; unlocking authorizes the current
OS user, not every user on that machine.

Source now adds a pinned Go-compatible WebAuthn verifier, manufacturer CA
attestation admission, a private localhost ceremony, and broker-side one-use
approval bound to the pending request. Local registration requires the broker
stopped; adding a spare requires an existing key and cannot replace trust roots.
Legacy new/unused file invitations cannot bypass the gate. Existing paired
workers retain their current access pending deliberate revocation/re-pairing.

New workers persist Ed25519 installation identities and pin the broker identity;
requests and responses use one-use signed nonce exchanges. These identities belong
to each private broker/worker state directory, not hostnames or login sessions.
They are installation identities, not hardware-attested machine identities;
OS-keystore/system-service storage is still future work. [Remote nodes](../../../runtime/remote-nodes.md#register-pairing-hardware-keys)
is canonical for commands, trust roots, compatibility and limitations.

Local validation completed:

- Repository Core workflow, `./... -count=1`: passed.
- Focused race tests for remote, remotecmd, hardwarekey and remoteidentity: passed.
- Hardware attestation tests reject missing/self/untrusted attestation, backup
  eligibility, missing presence/verification, wrong origin/RP/challenge and replay.
- Pairing/machine tests cover both identities, stale status, nonce replay/expiry,
  scope changes, denial/close, uncertain persistence and per-node capacity.
- Native CLI build: passed; disposable binary/evidence under a task-owned temporary
  directory. macOS arm64 and Windows amd64 compile-only checks passed for hardwarekey,
  remoteidentity and remote packages. These are not native execution qualification.
- Desktop source-layout checks, local doc links and diff whitespace checks passed.
  Desktop button text and ceremony timeout were updated; no current native Qt build
  was available, so its native interaction test remains pending.
- Independent bounded security review found three issues (historical certificate
  expiry, global challenge starvation and stale pairing status); all were repaired
  and covered by regression tests, with no remaining blocker in that review.

Physical-key/browser interaction and M6 native qualification remain unproven.
The user authorized a local implementation commit after review; no push or CI
pipeline is authorized or started. Key removal/trust rotation, machine-wide OS-keystore storage, remote
unlock policy and per-operation/Cloud approvals remain separate work.
No running broker, physical key, Cloudflare tunnel or remote machine was changed.

## Pre-commit security review (2026-10-26)

A further local review reproduced an active-intermediary replay: a previously
signed machine challenge plus response could authenticate a later exchange. The
broker now signs the fresh client nonce into challenge issuance, and the client
checks it before signing or accepting the response. The regression failed before
the fix and passes after it.

The same review found that the browser launcher exposed its short-lived capability
in process arguments on multi-user systems. Browser launch now uses an owner-only
temporary redirect file; arguments reveal only the file URI, and lifecycle cleanup
removes the file on completion, failure or cancellation.

Pairing consent metadata/options were also unsigned on the operator channel.
Consent is now broker-signed and bound to the requested code and a fresh operator
nonce. The native client verifies it against protected local broker state before
showing it in the browser. Hosted approvals are explicitly refused in this slice;
remote approval remains deferred. Small challenge/consent routes have request
body bounds matched to their wire contracts.

Tests cover transcript replay, substituted consent/keys/options/code, stale
operator nonces, hosted-approval refusal, private launcher permissions and cleanup,
and absence of capabilities from opener arguments. Physical-key/browser and M6
qualification remain pending. The user subsequently authorized a local commit
and physical-key testing. Push, remote CI, service restart and live-state migration
remain outside that authorization; physical-key testing begins with isolated state.


## Native hardware-key interaction (2026-10-26 refinement)

The user requested a normal Dockpipe dialog and terminal CLI interaction instead
of either an embedded or external browser. This supersedes the browser ceremony
presentation described in the initial implementation above; the broker hardware
attestation, signed consent and persistent machine identities are retained.

- Core owns one native FIDO2 adapter over the existing system libfido2 library.
  It leaves CTAP/PIN cryptography to libfido2 and produces responses checked by the
  existing verifier. Native library loading uses supported absolute system paths;
  missing APIs/platform support fail closed. No dependency is installed implicitly.
- The GUI owns a normal key-selection/masked-PIN dialog. CLI uses terminal prompts
  with echo disabled and works without the GUI running. A bounded private child
  process protocol binds each GUI response to one fresh prompt and retained device.
  PINs stay out of command arguments, settings and logs. Closing the GUI cancels;
  terminal cancellation restores input state. Native calls have bounded timeouts.
- No automatic PIN retry, PIN creation/change, key reset or browser fallback.
  First/spare registration actions retain explicit manufacturer trust and the
  stopped-broker requirement. OS-authenticated remote unlock remains separate.
- The first physical-key attempt reached native signing but failed manufacturer
  chain validation. Supplemental published intermediates can now complete a path
  to the explicit self-signed roots; they cannot become independent trust anchors.
  Regression tests cover missing intermediates, complete chains, wrong roots and
  intermediate-only rejection. PIN wording explicitly identifies the existing key
  PIN; it never configures or changes the key.
- Linux/macOS amd64/arm64 native adapters are implemented. Windows native key
  interaction currently fails closed; its platform adapter and native qualification
  remain open under TASK-052. Installation packaging for libfido2 is also pending.
- Full local Go suite, focused security/race suites, native Qt transport/dialog
  checks and CLI build pass. Native adapter macOS arm64 and Windows amd64 compile
  checks pass; the Windows runtime adapter still fails closed as described above.
- The user's Yubico Security Key registered through the production native dialog
  and libfido2 adapter in disposable Linux broker state. A second physical-key
  assertion approved a dummy loopback worker; its signed approval and both saved
  installation identities matched. An administrator token plus code alone was
  rejected before that approval. Test broker/worker processes stopped afterward;
  no services or jobs were installed or run. The PIN was not changed or reset.
- GUI native-key commands now select an operator-controlled CLI rather than
  automatically discovering a project executable, preventing a repository from
  supplying the native PIN endpoint. Explicit absolute host overrides remain
  supported; missing/invalid choices fail clearly. Regression coverage includes
  project/CWD/relative-PATH executable refusal.
- Physical CLI terminal interaction, macOS native key interaction,
  Windows adapter implementation and packaged-install qualification remain open.
  A generated response fixture or successful build is not that acceptance.

The user authorized a local commit of this validated native refinement. The earlier
pairing implementation was committed locally as `794104e9f`. No push, pipeline, production
service change or live machine migration is authorized by this refinement.

### Local macOS application identity refinement

Bundled remote services now associate with their enclosing app's actual bundle
identifier, read using the system plist tool with bounded output and cancellation.
Standalone CLIs do not impersonate an installed application. Packaging gives the
CLI and workspace reader explicit signing identifiers, preserves nested identifiers
when signing the app, and includes a local-network permission purpose string.
Existing service registrations are not rewritten or restarted automatically.

Focused native macOS tests passed for XML/binary plist handling, malformed metadata,
cancellation, output bounds, enclosing-app association and service update behavior.
A registered, explicitly ad-hoc-signed temporary app reached a disposable broker
over verified TLS and submitted signed machine pairing requests. This proves only
that exact development build's connectivity. Consistent Apple-issued signing and
installed-app update/privacy continuity still require release qualification;
ad-hoc identifiers alone do not provide that guarantee. A subsequent fresh
cross-machine test completed with a physical Yubico assertion in the Linux native
dialog. The macOS worker received signed approval, both saved
public machine identities matched the broker state, and authenticated nonce/idle
polls succeeded. The temporary agents were removed, the disposable enrollment was
revoked, and the test broker/listener stopped. Installed services and existing
machine pairings were preserved. This does not qualify a packaged app upgrade or
macOS-hosted physical-key interaction.

A repeated fresh pairing was personally confirmed by the operator after completing
the native PIN/touch interaction. The macOS worker again received approval and
completed authenticated polls, both public machine identities matched, and the
temporary agents, broker and listener were stopped with the test enrollment
revoked. This repeat closes the user-observed cross-machine pairing check; it
does not expand the platform or packaged-upgrade qualification above.


### OS-authenticated remote unlock implementation

The local broker now owns one canonical OS-user remote authority, with an
owner-only Unix socket and kernel-verified caller UID/PID. Its policy location is
resolved from the OS account database, independently of project roots, `HOME`,
XDG overrides and per-connection `--state`. A second local broker cannot create a
second, weaker lock owner. Hosted operator sessions and Windows remain unavailable
until their corresponding native/protocol adapters are implemented; they cannot
fall back to static bearer administration.

The authority starts locked. Native OS authentication creates an ephemeral
in-memory signing credential; it never writes that credential or an unlock lease
to disk. Each administrative HTTP request needs a scoped, single-use proof bound
to the broker identity, OS user, session, operation, body digest and a deadline.
The broker verifies fresh OS state outside the job mutex, then rechecks admission
and a native suspend generation before dispatch. The administrator bearer alone
cannot operate the broker. Replies are authenticated against the pinned broker
identity. A persisted protocol marker makes older strict readers reject hardened
broker state rather than bypass the new boundary.

Default inactivity timeout is 300 seconds, configurable from 60 to 3600 seconds,
with an independent one-hour maximum authorization lifetime. Background traffic
never counts as human input. Native lock/sleep controls default on; unknown
required capability fails closed. Unknown idle tracking uses a fixed timeout from
unlock and is clearly disclosed. Security policy changes always leave access
locked; weakening requires fresh OS authentication, while tightening takes effect
without an additional prompt. Immediate lock, OS lock, inactivity, sleep/resume,
restart and cancelled/invalidated authentication cannot restore authority. These
controls govern new operator actions; admitted worker jobs can finish normally.
Mandatory physical-key pairing remains an additional independent gate.

The desktop exposes **Settings > Security > Remote access** through the same CLI
policy owner. CLI commands are `remote security-status`, `remote unlock`,
`remote lock` and `remote security-policy`. Native dialogs are OS-owned; Dockpipe
never receives an OS password. Linux uses a dedicated polkit `auth_self` action
without cached authorization and trusted local-session/lock signals, with native
GNOME idle tracking. macOS uses a signed native LocalAuthentication helper,
Quartz idle and suspend clocks. Missing native helpers or lock capabilities are
reported explicitly. This is process-protected in-memory authority, not a claim
that existing persisted machine keys are bound to an OS keystore or protected
against arbitrary compromise of the same OS account.

Validation covers direct bearer rejection, replay/body/path substitution,
shared-client locking, policy weakening, inactivity and absolute expiry,
late/cancelled authentication, silent IPC shutdown and admitted work while locked.
Native OS prompt, installed packaging and cross-platform qualification are
separate from deterministic test fixtures. No production service replacement,
per-action hardware prompt, remote approval service or publication is included.

The native helper compiled and passed signature verification on the macOS ARM64
test host. Its read-only snapshot reported known idle, lock and sleep signals;
typed OS-registry fixtures cover missing, ambiguous and positively locked console
states. This check did not invoke LocalAuthentication. The full local Go suite,
affected race suites and Linux/macOS ARM64 CLI builds passed. The operator approved
installation of the root-owned packaged polkit action and personally completed
the native Linux OS prompt against an isolated broker. The authority reported
unlocked, an authenticated `remote nodes` request succeeded, and the same request
was rejected after explicit lock. The global five-minute policy was preserved.
Automatic idle, screen-lock and sleep transitions remain fixture-tested rather
than operator-observed in this run. Flatpak host authentication integration remains
unqualified; the native-host results do not establish sandboxed app support.
The isolated Linux broker reports known idle, screen-lock and sleep capabilities,
including the GNOME Shell-owned screen-saver endpoint. All four focused desktop
tests (remote launcher, execution explorer, launcher settings and remote security)
and the desktop application build passed.

### Action-driven OS re-authentication follow-up

The CLI now owns continuation of a user-requested action across OS unlock. Its
default `--auth auto` handles only the local authority's typed lock denial before
HTTP transmission: authenticate once, reacquire the scoped proof once, then send
the already serialized original request. It never replays an HTTP/network failure.
`--auth never` preserves noninteractive denial for scripts and passive GUI reads.
Cancellation, a second denial or unavailable authority stops without execution.
Hardware-key pairing and worker-local authorization are unchanged.

The GUI delegates user actions to that CLI contract, gives the OS prompt time to
complete, and uses noninteractive status polling for its remote lock indicator.
Settings remains an optional policy/manual-lock surface rather than an unlock
prerequisite. Tests cover bounded continuation, cancellation, text errors that
must not trigger authentication, no network replay, and original-submission
snapshot preservation. A live locked CLI machine-list action opened native OS
authentication and continued successfully to return the existing paired machine.
The operator also personally confirmed the actual desktop flow: clicking Remote
Refresh while locked opened OS authentication, continued automatically and showed
the paired machine without visiting Settings. This proves machine-list
continuation, not a new workflow execution or current worker health; monitoring
was unavailable on the paired worker during this run.
The focused remote/CLI race suites, snapshot-preservation regression, three GUI
tests (remote launcher, execution explorer and remote security widget), and local
CLI/desktop builds passed. Observer fixtures distinguish passive polling from
explicit execution/Docker refresh and verify that only the latter requests
interactive authentication. The operator approved restoration of the original
300-second policy, completed OS authentication, and the authority remained locked.
The local broker service was updated with explicit operator approval for these
tests; no paired-worker installation or hosted pipeline was changed.

[TASK-053](../adaptive-remote-threat-containment/index.yaml) adds a separate P2
research proposal for adaptive threat signals and broker-independent worker
containment. It consumes these authorization outcomes; scores never relax a hard
denial or replace the authoritative lock boundary.


### Remote workspace features implementation in progress (2026-11-08)

The native shell now has an explicit shared machine/root choice for Files, Git,
Containers and Terminal. Dashboard instances can follow that choice or retain an
independent captured target. Saved remote targets include the node fingerprint,
worker generation and root grant ID; missing or changed grants remain unavailable
and never become local operations. File/Git previews retain their original target.

Authenticated feature calls and interactive terminal sessions are implemented as
bounded typed protocols through the core admission boundary. Passive catalog
refresh never prompts for authentication. Loopback/fake-CLI fixtures and local
native PTY tests are implementation evidence; live paired-worker, Windows,
installed Flatpak and cross-platform UI qualification remain open.

Desktop clients now prepare canonical IDs before dispatch and retain only bounded
mutation metadata for the nonmodal Uncertain operations dialog. File reconciliation
revokes the original admission and requires the serial worker's cleanup proof;
`unknown` remains unknown and no write is replayed. Git/container unknowns remain
blocked because descendant-process cleanup proof is unavailable. Reconciled unknown
broker receipts remain within the existing 128-operation/storage bounds.

Compact and full dashboard workflow launchers now hand off the captured local or
remote target explicitly. Remote deliveries retain fingerprint, worker generation
and selected root identity through broker/worker checks and heartbeats, using the
existing reviewed bundle and independent delivery permission. Workflow authoring
stays local. Workflow-source and active graph I/O use the admitted asynchronous
Files client. Fifteen affected native suites now pass, including the full shell,
workflow-source/graph behavior, captured dashboard targets, remote Files/Git/container
transports, recovery and close/discard continuations. Save-and-run blocks machine
changes during preparation; relaunch retains its original target while stopping.
Full affected Go suites and focused races pass. The Linux desktop/helper and Linux,
Windows amd64 and macOS arm64 CLI builds pass; cross-builds are compile/link evidence,
not native platform or live-provider acceptance. All 17 catalogs have 2,412 finished
messages and pass extraction/lrelease checks. Canonical coverage and explicit
constraints remain in [invocation validation](../../../runtime/invocation-validation.md).
Private-endpoint RDP/Cloudflare infrastructure remains last and has not begun.

### Desktop binding qualification

Use a private, disposable project with a named environment called
`qualification` and one binding called `CHECK_FIELD` referencing a non-sensitive
test field. Do not store provider values in fixtures. Run from a trusted
desktop with the installed adapter and an absolute candidate CLI path.

```bash
DOCKPIPE_TEST_BINDING_PROJECT="$QUALIFICATION_PROJECT" \
  go test ./src/lib/application/internal/remotecmd -run '^TestDesktopForwardInstalledResolver$' -count=1
DOCKPIPE_TEST_BINDING_PROJECT="$QUALIFICATION_PROJECT" \
  DOCKPIPE_TEST_BINDING_CLI="$CANDIDATE" \
  go test ./src/lib/infrastructure/remote -run '^TestBindingWorkflowCandidate$/^installed$' -count=1
```

The first check exercises the desktop review and resolver. The second uses
a disposable broker, simulated host consent, the selected provider and a
separate workflow process. It expects a nonempty field and no returned logs or
artifacts. Linux and macOS support this worker fixture. Run the synthetic
worker test with `DOCKPIPE_TEST_BINDING_COMPOSE=1` to include Compose validation.
On Linux, set `DOCKPIPE_TEST_BINDING_PAM_PROBE` to the compiled mobile preview
probe for `TestBindingDeviceReview`. This exercises private PAM allow and deny
policies without changing the system service. Record live device and production
PAM results separately.
