# Dockpipe pairing and managed broker

## Default connection flow

Open **Connect this computer** first. Offer Dockpipe Cloud and an existing
broker as the two destinations. For an existing broker, accept its address or
an invite and use the existing device approval. For Cloud, use browser sign-in
and show a workspace picker when the account has more than one eligible
workspace. Until the Cloud integration is available, show its availability
explicitly and keep the existing broker path usable.

Put **Host a broker** under **Advanced**. A machine can both manage connections
and receive work. Show its roles, the connection destination, and whether it
can receive work. Keep **Start worker** and **Show details** available for a
paired machine without sending the user through pairing again. Treat an
enrollment, a running local process, and an authenticated broker claim as
distinct evidence. Verify setup by running a small workflow on the worker and
reading its result.

## Windows boot worker

The current objective is to ship a reliable boot worker, then verify
[two-way workflow delivery and access policy](bidirectional-remote-testing.md)
on installed workers using one broker. The foreground Windows smoke test
provides an inbound baseline. LLDB setup and interactive access recovery are
outside this checkpoint.

1. Wire the existing SCM worker into supported installation and upgrade.
   Preserve the service account, existing pairing, and private state.
   Transition the scheduled workflow worker without allowing two consumers
   to claim work for the same enrollment.
2. On native Windows, boot without signing in and verify that the worker
   claims a test workflow and returns its result. Repeat after an upgrade
   and verify that the worker identity is unchanged.
3. Use the installed Windows client to send a workflow to a second worker
   on the same broker. Verify that directional feature and folder grants
   deny out-of-scope requests, that an unauthorized workflow never queues,
   and that revocation takes effect on an existing authorized connection.

Use the Windows Service Control Manager for headless work before sign-in.
Run the service under the standard Windows account that owns the paired worker
state. An administrator registers the installed binary with automatic startup.
Windows holds the service logon credentials. Dockpipe uses the account's
existing private worker state and lock, and leaves other account state intact.
Workflow execution runs with the worker account's permissions.

The SCM worker reports Running after it acquires the existing worker lock
and initializes locally. This allows the service to start before network
access is ready. For migration, verify both the SCM state and a workflow
result from the broker before treating the replacement as usable.
The lock held and lock contended cases passed in the local Go regression.
The workflow worker and bidirectional broker fixtures passed, and both
affected packages cross-compiled for Windows x64. Native SCM startup and
installed migration remain unverified.

The [boot-worker MSI build](../../../../workflows/package/windows-msi/README.md)
stages the CLI in Program Files under a dedicated upgrade identity. This
gives the service a protected executable path even when the desktop app is
installed per user. The package includes the elevated registration script.
It checks the exact legacy task definition and account, disables that task,
waits for its process to stop, and enables automatic startup after SCM
confirms that the new worker is running. It rolls back a failed candidate
before restoring the old task. Packaging, successful handoff, and rollback
fixtures passed in PowerShell. The installed upgrade script preserves the
existing SCM registration and worker state. It verifies the Windows Installer
product and restarts a previously running worker after a successful upgrade.
A reboot-required result leaves the automatic worker stopped until the next
boot. Fixtures cover success, a previously stopped service, reboot required,
verified rollback, a changed executable after failure, and an installer that
is busy. A read-only probe on Win11 under Windows PowerShell 5.1 matched the
installed desktop MSI's identity and version to its cached MSI database.

The workflow worker then built the 0.6.42 and 0.6.43 x64 boot-worker MSI
qualification candidates on Win11 with checksum-verified portable WiX 3.14.1.
Both native MSI databases reported the expected machine scope, upgrade family,
and three-file payload. The returned MSI hashes matched the build readback.
The foreground worker could build and inspect the packages without elevation.
Native registration, pre-sign-in execution, and an installed 0.6.42 to 0.6.43
upgrade still need an elevated Windows qualification session.

The [before-sign-in qualification workflow](../../../../workflows/qualify/product/platforms/windows/README.md#boot-worker-before-sign-in)
records the installed binary hash, service ancestry, Session 0, and boot time.
The follow-up audit checks Windows Security events through broker workflow
completion. Win11 correctly rejected the current foreground worker as a boot
service. The audit fixtures passed on Win11 and Linux, including a sign-in
between workflow observation and completion. A positive result under the
installed boot service still requires the approved reboot test.

The foreground Win11 worker staged both qualification MSIs, their checksums,
and the logon audit script in a dedicated Downloads folder and verified the
files there. Staging left the Windows service and scheduled task unchanged.
A follow-up PowerShell 5.1 workflow read back both staged MSIs and the
installed 0.6.41 desktop CLI. Windows reported no boot-worker executable
or `DockpipeWorker` service, and the workflow ran in the signed-in session.
The current Win11 pairing owner has the local Administrators SID in its
filtered token. A native regression verified that the boot worker refuses
this account even while unelevated. Use a Win11 test pairing owned by a
standard Windows account to qualify migration and automatic startup.
Both qualification MSIs were rebuilt with this account check. The native
Windows Installer readbacks matched the expected machine scope and payload,
and the downloaded binaries matched the reported SHA-256 values.

The Windows release job now builds and smoke-tests the boot-worker MSI
alongside the desktop MSI using checksum-pinned WiX. CI uploads the boot
worker as a separate qualification artifact. The release argument and mocked
install fixtures passed locally and in Windows PowerShell 5.1. Public
distribution still needs Windows signing and the enrolled-worker migration,
upgrade, and reboot proof.

The CLI now checks Windows Service Control Manager before changing a scheduled
worker. An SCM registration for the same worker state takes precedence even
when the service is stopped. Connection Settings directs that pairing to
Windows Services and hides the scheduled-worker recovery actions. Native Win11
regressions passed for command parsing, pairing scope, and the legacy task's
least-privilege and ownership checks. The offscreen launcher fixture passed for
running and stopped SCM states and restoration of the ordinary worker controls
when the pairing is managed by Task Scheduler.

Windows services run in Session 0. Keep desktop capture, control and other
interactive features tied to the signed-in session. A future local session
bridge should attach those capabilities to the same enrollment without
starting a second workflow consumer. Qualify work before login,
work after reconnect, graceful service stop and restart, and refusal to start a
second worker on the same state. Exercise updating a registered service and
retiring the former scheduled task without losing pairing or duplicating
queued work. See [Microsoft's service session guidance](https://learn.microsoft.com/en-us/windows/desktop/services/interactive-services).

## Managed broker next

Dockpipe Cloud owns OpenID Connect sign-in, workspace and membership policy,
entitlements, and the broker management experience. The Dockpipe broker owns
enrollment, device grants, queued work, assignment recovery, results and the
broker protocol. Deploy the broker as a separate service. Cloud consumes its
documented management interface, and infrastructure provisioning stays in
the provisioning layer. Avoid adding broker state or execution to the
Cloud identity process.

For the first managed deployment, give each workspace a dedicated broker.
Resolve membership from the authenticated issuer and subject on the server.
Exchange a Cloud session for a short-lived, broker-scoped operator grant.
Use the ID token to establish the Cloud login and a broker-audience access
grant to authorize broker calls.
Enroll machines using a separately authorized, expiring, single-use invite.
Keep existing outbound worker connections and explicit feature grants. The
[hosted broker contract](../../../runtime/remote-nodes.md#hosted-broker-contract)
is the integration starting point. It still needs Cloud sign-in, authorization
and renewal through a production issuer.

Automate encrypted backups of durable broker state and stored payloads. With
the current file-backed broker, capture a consistent checkpoint across the
broker identity, enrollments, grants, assignment and interruption records,
job archives, bundles and results. A database-backed broker must capture its
database and referenced object versions at the same recovery point. Keep
backup and signing keys in managed custody, scope backups to a workspace, and
record restores in the audit history. Demonstrate a restore into isolation
that preserves pairing and rejects cross-workspace access. Fence the replaced
broker before cutover and reconcile interrupted assignments before allowing
new work. Define the retention, recovery point, and recovery time targets
before offering managed backups.
