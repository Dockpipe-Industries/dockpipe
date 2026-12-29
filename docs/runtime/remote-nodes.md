# Remote nodes

`dockpipe remote` delivers one explicitly assigned workflow to a user-owned node. The node makes
outbound HTTPS requests and invokes the existing local CLI. No SSH server, inbound worker port,
inbound shell endpoint or automatic Git operation is involved. Source delivery is an explicit,
bounded snapshot; it does not synchronize an entire checkout.

In **Environments → Network**, see your current network, connect this computer
to a network, or author an access policy. To host a network, choose **Advanced →
Create a network**. To approve computers joining a network you manage, use
**Advanced → Allow computers to join**. The **Workflows** page handles delivery,
and **Executions → Runs & logs → Remote jobs** shows results. The current single-operator implementation has Linux loopback
and local UI test evidence. Darwin builds and launchd manifests alone do not establish
complete native Mac pairing, sleep/wake or end-to-end provider acceptance.
Remote broker initialization and provider setup require Linux or macOS.
Workers can receive workflows from an existing broker on Linux, macOS and Windows.
With current broker, worker and operator builds, a paired delivery-only worker
appears under **Workflows → Run on** while it is connected. Selecting it applies
to that workflow. The preview and submission bind the worker fingerprint and
its current generation. Its delivery grant leaves Files, Git, Terminal and
other feature permissions independent.

## Ownership

Core owns the provider-neutral protocol, pairing, job state, cancellation, local invocation,
results, and process supervision. Resolvers own browser authentication, tunnels, DNS, and provider
configuration. Workflows still define what runs; runtimes still define local isolation. DorkPipe
retains graph scheduling, placement, fan-out, and distributed orchestration ownership.

The Cloudflare resolver source lives in the [external remote package](https://github.com/Dockpipe-Industries/dockpipe-packages/tree/master/packages/remote). Additional providers implement the same edge
contract without vendor branches in core. The `dockpipe.remote/v1` transport is
the current node-delivery contract; it does not provide a hosted service by itself.

## Install the resolver

From the app Marketplace, install `dockpipe.cloudflare.remote-edge` on the broker
host. Its title is **Cloudflare Tunnel remote edge**. The worker only needs the CLI.
The resolver was previously published as `cloudflare`; existing installs of that name
are not renamed automatically. New setup commands use the qualified identity below.

In **Environments → Network → Advanced → Create a network**, choose **Install provider** (or **Add provider**)
to open the Marketplace filtered to remote-access resolver packages. Select a package
and choose **Install**. The Dockpipe app uses the catalog's pinned version and checksum,
returns to setup, refreshes installed providers and selects the package you installed.
Choose its setup action to continue; installing or selecting a package alone does not
change your remote connection. Other providers appear through their `remote.edge`
or `remote.broker` package capability, without a Cloudflare-only app path.

An existing connection keeps its remote address visible, including when it was created
before provider metadata was saved. **Review remote setup** from the pairing page
opens the provider selector and pre-fills the existing hostname. Select the provider
that originally created the connection, then complete setup to verify its saved state
and record its provider details. The Dockpipe app does not infer a provider from a hostname
or silently replace an existing connection.

## Build the resolver (package authors)

Build from the external package repository with a pinned absolute `DOCKPIPE_BIN`.
Select `PACKAGE_REPOSITORY` as that checkout. Install the CLI at a stable path before installing services:

```bash
"$DOCKPIPE_BIN" package build source --workdir "$PACKAGE_REPOSITORY" --only remote
```

The package hook uses the source-build SDK, stages a resolver in package runtime state, and compiles
a self-contained resolver tarball with the host-native helper. Only the broker needs this resolver.
Use normal package distribution for that compiled artifact. Compiling the source-only resolver over
it removes the bundled binary. Build separate artifacts for other OS/architecture combinations.

Setup reuses Dockpipe's existing host-dependency preflight. On macOS it can offer the declared
`brew install cloudflared` installer. On Debian/Ubuntu/Pop!_OS it offers the package-declared sudo
installer for Cloudflare's official signed APT repository, scoped to the machine architecture.
The repository refresh targets only Cloudflare, so unrelated repository errors do not block it.
If curl or CA certificates are missing, their bootstrap first uses the existing system repositories.
Flatpak Marketplace artifacts bundle `cloudflared` and never run a native package installer.
Noninteractive setup does not silently approve dependency installation.
During setup, installers and browser-authentication tools own the terminal: no setup spinner or
dependency heartbeat overwrites their prompts. A password prompt may hide typed characters.
`DOCKPIPE_CLOUDFLARED_BIN` selects an explicit executable after preflight.

## Cloudflare setup

Before running local provider setup with a hostname, Dockpipe checks its public
health endpoint without credentials. If a broker answers, setup stops before
provider changes. Connect to the existing broker or choose another hostname.
For provider-assigned addresses the check runs when the address becomes known.
Installing or updating a service at a live address requires a signed response
from the saved broker identity. At login, a registered broker also checks for
a live broker before starting its listener. If networking is unavailable at
login, startup can continue. These checks cannot reserve a hostname or detect
an offline broker.

With a domain already managed by your Cloudflare account:

```bash
dockpipe remote setup --resolver dockpipe.cloudflare.remote-edge --hostname benchmarks.example.com
```

This command authorizes its documented setup effects: browser login, one named tunnel, its DNS
route, private local state, and a user service. Passwords and MFA stay in Cloudflare's browser flow.
Setup reports its login, tunnel, DNS, and readiness stages and prints the next pairing command.
The Dockpipe app's setup button starts this same flow in a terminal for interactive prompts
and browser authentication; there is no command to type. When it finishes, choose
**Check connection** in the app to reload the saved address and provider details.
Cloudflared opens the browser itself; the resolver preserves desktop-session variables including
XAUTHORITY and XDG desktop settings. If no window opens, follow cloudflared's printed login URL
and keep the terminal open. A valid existing account certificate skips browser login explicitly.
Existing account credentials are reused without copying them to nodes. Conflicting DNS records
are not overwritten. Account-management credentials never appear in the runtime command.

The broker listens on `127.0.0.1:47831` and supervises the edge process. Setup checks the authenticated
public endpoint before success. Failure preserves resources and recovery state; an ambiguous tunnel
creation is never automatically repeated. Cloudflare terminates HTTPS and forwards through its
encrypted tunnel to the loopback HTTP origin. It is part of the trusted transport boundary; this
is not opaque end-to-end encryption through Cloudflare. The broker authenticates operators and nodes
itself, without depending on an Access browser challenge for background worker requests.

### Running the broker without a desktop login

Use one supervisor per broker. The ordinary user service remains available for
interactive installations. For an always-on broker use the system service
instructions below. This changes broker startup only. Workers, Docker and any
desktop access still have their own startup and permission requirements.

Use a stable native installation and the existing private state directory.
Run `dockpipe remote broker-boot --state <absolute-directory>` as the broker
owner, with a standard account and storage accessible at boot. It prints a
definition for review. It never elevates, changes OS settings or copies
credentials. Keep operator authentication enabled. The administrator should
verify the executable, account and arguments before installing anything.
An encrypted disk that needs interactive unlock can still delay startup.

Before migrating, drain active jobs and stop the old registration with
`dockpipe remote service --role broker --uninstall --state <absolute-directory>`.
Keep the original state. Manage a system registration through the OS service
manager. Do not also install a login service for the same broker.

**Linux with systemd.** Save the output as `dockpipe-broker.service`. Verify
with `systemd-analyze verify ./dockpipe-broker.service`. Install the reviewed
file as root-owned mode 0644 in `/etc/systemd/system/`, run
`systemctl daemon-reload` and `systemctl enable --now dockpipe-broker.service`
as administrator. It runs under the owner's UID. For an existing enabled
systemd user service, enabling linger with `loginctl enable-linger USER`
instead keeps that user's manager running from boot through logout. Linger
applies to **all** enabled user units for that account. Use only one method.

**macOS.** Save the output as `com.dockpipe.remote.broker.plist` and validate
with `plutil -lint`. As administrator install it under `/Library/LaunchDaemons/`
with owner root, group wheel and mode 0644. Run
`launchctl bootstrap system /Library/LaunchDaemons/com.dockpipe.remote.broker.plist`.
The daemon uses the specified owner's identity and home in the system domain.

**Windows 11.** Record the single command line printed by the CLI. In elevated
PowerShell, set `$command` to this reviewed value, including the double quotes
around both paths. Grant the standard broker owner **Log on as a service**.
Use the account that owns the existing private state. The service rejects
built-in service identities and members of Administrators.

```powershell
New-Service -Name DockpipeBroker -BinaryPathName $command -StartupType Automatic -Credential (Get-Credential)
Start-Service -Name DockpipeBroker
Get-Service -Name DockpipeBroker
```

Test after logout and after boot before login from a separate authorized
machine. Check the public endpoint and a fresh worker observation. Service
registration alone cannot prove tunnel or worker health. To roll back, stop
and disable the system service and remove its registration before restoring
the prior user service. Preserve private state in both directions.

### User-session services

Services use systemd user units on Linux and LaunchAgents on macOS. They retain the installation
user's PATH. They are user-session services, not a promise of operation before login or while the
machine sleeps. Configure power/session policy separately for an always-on benchmark worker.

Docker availability has its own provider lifecycle. A worker returning after login
does not imply that its Docker VM has started. For an existing Colima installation,
`brew services start colima` starts its Homebrew service and registers it for future
logins; coordinate any existing foreground owner and active containers first.
See [Homebrew service semantics](https://docs.brew.sh/Manpage#services-subcommand).
This is user-login startup, not operation before the operating system unlocks.

After installing a new Dockpipe version, open **Connection settings** in
**Environments**. Connection setup shows whether the computer manages
connections, receives work, or does both. It shows the local connection
manager's computer name or the configured address of the manager the worker
uses. The address describes the configuration and can be shown before the
connection is healthy.

When Dockpipe opens after an upgrade, it updates an existing standard work
service registered to the same installation path. The startup check runs once per
app launch. It preserves pairing, provider state and the registered environment.
Restarting the worker can interrupt remote work. Use **Update work service…** for
XDG desktop autostart workers. The Windows boot worker uses its separate
installer and service management procedure.

**Update connection service…** remains the manual broker update. Use
**Update work service…** to review a customized worker or switch its installation
path. Manual replacement asks before changing custom settings and restarting the
service. Failures from either service appear in **Notifications → View details**.

**Local services** lists discovered user registrations across state directories,
including older and test installations. Run `dockpipe remote info --services`
to inspect the same inventory. Each row identifies its role, manager, state
directory and saved endpoint where available. The installation state (current,
update required or unavailable) is separate from the observed process status.
A suspected crash loop reflects repeated launches or manager failure history.
Desktop autostart can report supervisor ownership but has no restart history.
A running process does not prove that a worker is connected to its broker.

**Tunnel health** is shown separately for each broker registration. A running,
unlocked broker can still be unreachable through its public address. Check the
connector state, signed public result, last successful check since broker
startup, and failure reason. HTTP 530 with Cloudflare error 1033 indicates a
tunnel outage. The live worker count uses fresh authenticated feature catalogs.
A paired worker without a current catalog does not contribute to this count.

**Recover tunnel…** previews one restart of the approved candidate snapshot
after a failed cutover. Review the endpoint and digest before confirming.
Recovery requires a local OS-authenticated session, Linux image verification,
no running connector and no unresolved jobs. The result includes a new signed
public check. [CLI recovery](../cli-reference.md#supervised-dependency-activation)
has the same eligibility and approval requirements.

**Refresh native registrations** on macOS lists registered native package
LaunchAgents. An exit code of 2 can indicate failed descriptor admission.
Compare the app, bundled CLI and package module separately. Homebrew and
normal app startup reconcile compatible services automatically. Dockpipe
verifies release metadata and both installed executables. When a check fails,
review the startup results here and check the affected service again after
restoring connectivity or resolving a compatibility or consent issue.
[Native package upgrades](../packages/native-worker-sdk.md#upgrading-registered-packages)
describes template handling, reapproval and rollback.

For a desktop worker choose **Check desktop** in the intended state directory.
Compare the worker and broker fingerprints even when the node name is familiar.
Saved view and input grants, macOS permissions and live broker capabilities are
separate checks. **Repair and restart desktop…** requires a verified pairing
with view granted. Active sessions may disconnect. A new provider must publish
the saved capabilities for the same pairing. If verification fails, inspect
permission settings and run **Check desktop** again. No consent is requested
automatically.

The global remote lock indicator checks for an operator connection before
requesting authority status. A worker-only computer and a computer with no
remote connection do not need a local broker to unlock. Removing the local
broker service keeps its settings but stops local authority checks. Hosted
and scoped operator connections still receive their own security checks.

On macOS, a disabled LaunchAgent can return bootstrap error 5 even when its
plist is valid. Automatic updates leave disabled jobs alone. Choose **Enable
worker…** or **Enable broker…** to enable and start that registration. The CLI
equivalent is `dockpipe remote service --role worker --state <directory> --enable`.
For a specific inventory entry, pass its `--registration <name>` and
`--manager <manager>` together with `--state` for either action. Service names
and state directories must match. When a registration cannot be verified, use
the owning service manager to review it.

Use **Remove broker…** or **Remove worker…** in Connection
settings to stop that local user service and remove its startup registration.
The confirmation describes the interruption. Dockpipe keeps the other role,
pairing, provider resources and saved settings. Use **Install broker service…**
or **Install worker service…** to restore a registration. Adding a second role
requires confirmation in the app. A Windows boot worker is managed separately
through Windows Services.

The CLI equivalents are `dockpipe remote service --role broker --uninstall` and
`dockpipe remote service --role worker --uninstall`. Use the same installation,
user and state directory that registered the service. Custom registrations need
manual review. This is separate from removing a machine's enrollment.

For the CLI, `dockpipe remote service --role worker --update` performs the startup
check. Use `dockpipe remote service --role broker --replace` (or `--role worker`)
to explicitly replace a service from the selected installation. Updates publish
file-backed definitions atomically and retain a pending marker until activation
succeeds. On macOS, a standard in-place worker update restarts the loaded job
with launchd. An unloaded job stays stopped unless Dockpipe is retrying an
interrupted update. A full reload can retry a transient bootstrap failure. If loading
still fails, Dockpipe attempts to restore and load the prior definition. Automatic
restart leaves customized or unverified loaded jobs for manual review. On
systemd, Dockpipe records automatic activation separately so the unit file and
user manager configuration stay intact. Pending manager changes require review.
Automatic updates respect systemd and OpenRC enablement. If a worker is already running after an interrupted
update, Dockpipe preserves it and reports that its version needs review.
`remote info` exposes each local role's `service.state`: `missing`, `update-required`,
`current`, or `unavailable`. This checks registration and completion of the activation
command; it does not prove process health, worker presence, or successful workflow execution.

## Pair and run

### Register pairing hardware keys

New pairings require a physical FIDO2 security key with PIN/user verification and
trusted manufacturer attestation. A synced passkey, software authenticator or
code-only approval cannot satisfy this requirement. This change gates pairing;
it adds no per-action prompts or remote approval service.

On the broker computer, stop the broker service using the operating system's
service controls, then register a key locally:

```bash
dockpipe remote security-key-register --attestation-roots /path/to/verified-manufacturer-roots.pem
```

Obtain the manufacturer's attestation CA certificates through its authenticated
published documentation or metadata and verify the selected roots independently.
Include its published intermediate CA certificates in the PEM bundle when a key
does not return the complete chain. Only explicitly supplied self-signed roots
become trust anchors; supplemental intermediates must chain back to those roots.
Do not use your operating system's general HTTPS CA bundle or an unverified
certificate supplied by a pairing requester. The accepted initial attestation
formats are `packed` and `fido-u2f` with a certificate chain to these explicit
anchors, user presence and user verification, and no backup eligibility/state.
Keys without usable manufacturer attestation are rejected. Certificate validity is
checked at enrollment; stored keys retain that enrollment-time provenance so later
attestation-certificate expiry cannot disable the broker. This is not automatic
manufacturer revocation monitoring. Existing trust anchors
cannot be replaced through this command or broker HTTP APIs.

Dockpipe uses a native FIDO2 adapter through the installed libfido2 library;
no browser, localhost listener or browser extension is used. Linux and macOS
amd64/arm64 adapters load libfido2 only from supported absolute system locations.
The library must already be installed; this command does not install software.
Native Windows key interaction is not implemented in this slice and fails closed.
The existing Windows broker verification and machine identity contracts remain.

From a terminal, the CLI lists connected keys, displays the exact operation and
verified machine details, and asks for the selected key's existing FIDO2 PIN with
echo disabled. Then touch the key. A wrong PIN ends the attempt; there is no
automatic retry, PIN setup, PIN change, reset or fallback to a software credential.
The PIN belongs to the key, not Dockpipe. This prompt never creates a new PIN.
Cancellation restores the terminal. In-flight device operations have a bounded
timeout; device cleanup waits for the native operation to finish.

In the GUI, **Machines → Set up remote access → Pairing security keys** provides
first-key and spare-key registration. Select independently verified manufacturer
PEM roots for the first key. Stop the broker before registering; Dockpipe does not
stop services implicitly. Pairing approval and registration use a normal Dockpipe
dialog with plain consent text, key selection, a masked PIN field and touch status.
Closing the dialog cancels the operation.

The GUI invokes the same CLI with `--interaction gui`. Bounded, request-bound JSON
prompts travel over the child process's private stdout channel and PIN responses
over its stdin pipe; the host consumes control frames without putting them in
logs. CLI defaults to `--interaction terminal` and works without the GUI running.
PINs are not passed in arguments, stored in settings, or written to logs. Owned
buffers are cleared where practical; ordinary Go/Qt heap and OS transport memory
are not a guarantee of locked or completely erased secret memory.

The same broker-side WebAuthn verifier checks native authenticator responses,
manufacturer chains, challenges, user presence and verification. The existing
`localhost` relying-party ID and client-data origin remain signature namespaces
for credential compatibility; they do not cause a web page or listener to open.
No remote administrator token can register keys through HTTP.

Register a spare before relying on a single key. Adding another key uses:

```bash
dockpipe remote security-key-register
```

It first verifies an existing key, then registers the additional key against the
same manufacturer roots. Up to eight keys are supported. Start the broker again
after registration. Losing every registered key requires deliberate local owner
recovery; there is no password fallback or remote reset endpoint. Key removal,
manufacturer trust rotation and automated revocation metadata are not yet exposed.

### Sign in as a named network admin

Use a separate scoped client on each paired computer. Run
`dockpipe remote client-init` on each computer and add its public client key
and token hash to the access policy. Each computer keeps its own machine
identity and feature grants.

On the broker owner computer, use `dockpipe remote network-users keys` to list
registered hardware credential fingerprints. Choose the intended admin's
registered key and create the named account:

```bash
dockpipe remote network-users set --issuer dockpipe:hardware-key \
  --subject network-admin --role admin --credential <fingerprint>
dockpipe remote network-users bind --issuer dockpipe:hardware-key \
  --subject network-admin --client-key <first-client-key>
dockpipe remote network-users bind --issuer dockpipe:hardware-key \
  --subject network-admin --client-key <second-client-key>
```

Each change requires the broker owner's OS-authenticated session and a fresh
security-key assertion. Bind each client to one account. Binding closes its
existing client-only session. Once bound, a client must sign in with that
account's key. Removing the account preserves the client binding so it stays
locked out.

Use **Unlock remote access** in the desktop app or run
`dockpipe remote unlock` on each computer. Verify the account name and touch
the same security key on each computer. Each sign-in creates a separate broker
session. Desktop and CLI operations use the access policy for that computer.

The owner or a signed-in named network admin may remove a membership with a
fresh key assertion:

```bash
dockpipe remote network-users remove --issuer dockpipe:hardware-key --subject network-admin
```

Removal revokes every session for the user and starts closing their active
scoped connections. Restoring the membership requires a fresh sign-in.
Use `dockpipe remote network-users list` to see the stored memberships.

### Sign in through an OpenID Connect provider

An operator can configure a trusted external OIDC issuer alongside the
broker's built-in issuer. For the external provider, register
`https://<broker-host>/v1/scoped-oidc-callback` as the provider's HTTPS
redirect URI and route that path to the broker. Use Authorization Code with
S256 PKCE. Place `oidc.json` in the broker's private remote state directory
with owner-only permissions, then restart the broker.

```json
{
  "issuer": "https://identity.example.com",
  "client_id": "dockpipe-network",
  "redirect_uri": "https://broker.example.com/v1/scoped-oidc-callback",
  "client_secret_env": "DOCKPIPE_REMOTE_OIDC_SECRET"
}
```

For a confidential client, provide the referenced variable in the broker
service environment. Omit `client_secret_env` for a public PKCE client.
Provider discovery must succeed when the broker starts with OIDC configured.

On the broker owner computer, create a membership using the provider's
exact issuer and the user's stable subject for this client. Bind that
membership to each enrolled client public key.

```bash
dockpipe remote network-users set --issuer https://identity.example.com \
  --subject <provider-subject> --role member
dockpipe remote network-users bind --issuer https://identity.example.com \
  --subject <provider-subject> --client-key <client-public-key>
```

On a bound computer, run `dockpipe remote unlock` and open the HTTPS link
it prints. If your desktop build includes **Sign in to network**, you can
instead open **Environments → Network → Sign in to network**, choose
**Continue in browser**, and return to Dockpipe after the browser confirms
sign-in. The enrolled computer receives a session with the existing network
policy grants. The account's provider claims cannot change its broker role.

Assign an already registered hardware key with `--credential` when an
OIDC admin needs to make privileged membership changes. Those changes
still require a fresh assertion from that key. Removing the membership
ends the sessions on its bound computers.

### Sign in with the broker's built-in OpenID Connect issuer

Place an owner-only `oidc-issuer.json` file in the broker's private remote
state directory, then restart the broker.

```json
{
  "issuer": "https://broker.example.com/oidc",
  "client_id": "dockpipe-network"
}
```

Route the issuer's discovery, authorization, token, and signing-key endpoints
and the broker's `/v1/scoped-oidc-builtin-callback` path through the same HTTPS
edge. The broker registers one public client with S256 PKCE and derives its
exact callback URI from the issuer origin. Keep the issuer URL and its
private signing state stable across restarts.

Create a named membership for the built-in issuer, assign a registered
hardware key, and bind the membership to the enrolled client's public key.

```bash
dockpipe remote network-users set --issuer https://broker.example.com/oidc \
  --subject network-member --role member --credential <fingerprint>
dockpipe remote network-users bind --issuer https://broker.example.com/oidc \
  --subject network-member --client-key <client-public-key>
```

Run `dockpipe remote unlock` and complete the native security-key prompt.
The CLI prints the broker's HTTPS confirmation link for you to open.

When your desktop build includes **Sign in to network**, you can also open
**Environments → Network → Sign in to network**. Complete the same security-key
prompt. The app opens the confirmation page in its browser modal and offers
the system browser if the embedded browser cannot load the page.

The broker uses separate memberships and callbacks for the two issuers.
The same subject at different issuers identifies two accounts. Accounts
receive only the broker grants assigned to their enrolled clients.

The native sign-in assertion is single-use and bound to the sign-in.
Privileged membership changes require a new assertion. Removing a
membership revokes its sessions without affecting a separate membership
at the other issuer.

### Back up a self-hosted broker

The broker reads `oidc-issuer.json` and stores its issuer signing key in
`oidc-signing-<issuer-hash>.json` in its private remote state directory.
`broker.json` holds network memberships, enrolled-client bindings, and access
policy. Run `dockpipe remote info --auth never` as the broker account to see
the effective directory. External OIDC keeps provider accounts and credentials
at the provider. The broker still stores local memberships, policy, and its
`oidc.json` connector settings. Supply the referenced external client secret
separately through the broker service environment after recovering a backup.

On Linux or macOS, stop the local broker, then run:

```bash
dockpipe remote backup --output ./dockpipe-broker.dpbak
```

If your desktop build includes **Back up this broker**, you can also find it
under **Environments → Network → Advanced**. The export is encrypted with your
passphrase. Save the file and passphrase
separately. To recover later, choose a new, private directory:

```bash
dockpipe remote backup-restore --input ./dockpipe-broker.dpbak \
  --destination ./restored-broker
```

Restore preserves the broker identity, enrollments, grants, and durable jobs
from the backup. A stale backup can restore revoked access and make a previously
cancelled job eligible for dispatch. The archive has no record of changes made
after it was taken.

Stop the original broker and keep its service stopped during reconciliation.
Before starting the restored broker, stop or disconnect every worker whose
credentials are present in the backup, including workers on the restore host.
Prevent their automatic restart or reconnection. Keep them disconnected until
you have reviewed the restored jobs and cancelled or confirmed each one. A
worker that can reach the listener can claim a queued job before you review it.

The review account can run only one local broker. Confirm that no other broker
owns that account's security authority and that the restore's configured
loopback address is unused. Keep the restored state private and leave it without
`edge.json`. The backup excludes that file, and `serve` starts the configured
edge if it is present. Start the restored broker in the foreground on loopback
only after verifying that no worker can reach it:

```bash
dockpipe remote serve --state ./restored-broker
```

From a terminal in the same OS login session, authenticate locally when
prompted. Compare the restored state with trusted records of changes made
after the backup. Reapply revoked pairings, memberships, and grants. List
restored jobs with `dockpipe remote jobs --state ./restored-broker`.
Use `dockpipe remote cancel --state ./restored-broker --id <job-id>` for work
that was cancelled or should no longer run. Keep the restored broker isolated
if you cannot establish which access and jobs are still valid. After
reconciliation, stop the foreground process before configuring the host
service and public HTTPS edge for the cutover.

Active sign-ins and pending pairing requests must be started again. Archives
with job IDs that differ only in letter case require a case-sensitive restore
directory.

An interrupted restore can leave a private `.dockpipe-restore-*` staging
directory beside the destination with decrypted credentials and signing
material. Keep that directory private. Confirm that no restore is active
before removing it. If the command reports a directory sync failure after
publishing, inspect the visible destination and confirm it is durable before
retrying.

### Host authorization and user permissions

The network account model is also the boundary for remote host approvals.
A future per-user approval grant should control which requests a signed-in
account can see, request, or approve from desktop and mobile clients across
the network. The destination OS remains the final authority for its operation.
Linux integrates through PAM for configured actions. macOS integrates through
a dedicated Authorization Services right. Each host checks the signed
approval against the approved operation and its local security policy. The
named-session feature supplies the account identity for this policy.

### Pair without transferring a file

Use the same updated CLI version on the broker and worker. On the broker, open a
15-minute pairing window:

```bash
dockpipe remote pairing-open
```

On the worker, choose a name and explicitly grant workflow delivery authority:

```bash
dockpipe remote pair --endpoint https://your-broker.example.com --node mac-mini --allow-delivery
```

To enable delivery of reviewed DockPipe argv on this worker, add the
worker-local absolute directory during online pairing:

```bash
dockpipe remote pair --endpoint https://your-broker.example.com --node mac-mini \
  --allow-delivery --cli-delivery-workdir /absolute/worker-project
```

The directory must exist and have no symlink components. Pairing retries
preserve this directory along with the rest of the saved worker authority.
The broker operator can independently calculate the exact bundle grant
without contacting the worker or executing the command:

```bash
dockpipe remote cli-delivery-digest -- get workdir
```

Add the resulting `bundle_digest` to the intended client's `workflows.run`
bundle list. New argv also needs per-run approval. The
[paired CLI contract](workflow-api.md#paired-workflow-and-cli-jobs) describes
preparation in MCP and the REST SDK.

The worker prints a verification code and waits. On the broker, list requests and
approve only after comparing the code and both machine fingerprints on your intended worker:

```bash
dockpipe remote pairings
dockpipe remote approve --code ABCD-1234-5678
```

The code identifies the request. Approval opens the native key prompt and
requires a registered physical key. **Machines → Verify key and approve** uses the
same CLI and broker check. Connect the key to the broker computer. If no key is
accessible, the approval screen shows how to reconnect it and retry. The
connection setup screen has **Register pairing key** for first-time setup.
Code-only HTTP requests are rejected, including local
requests with the administrator token. Approval currently requires the broker
computer's local owner state; hosted/remote approval is deferred. Before showing
consent, the CLI verifies the signed machine details, code and WebAuthn options
against the protected local broker identity and a fresh operator nonce.
Pairing challenges expire within two minutes
and bind the exact code, worker identity and credential, node and pairing expiry.
Denial, pairing-close, identity changes, restart and consumed challenges invalidate
approval. Counters and enrollment publish together; uncertain persistence stops
broker requests until restart and inspection.

For a phone requesting scoped access, the pairing approval screen on the
broker also lets you select machines, features, and any required scope IDs.
Use **Apply to machines** to copy the current machine's selected permissions
to several destinations, then edit any machine individually. Limited folder,
container, and workflow selections are specific to each destination. You can
copy browser address restrictions across machines.
The security key confirms the exact selection and saves enrollment and grants
together. The phone can then connect using the same pending request.

On the computer that runs the broker, an unlocked Dockpipe app shows pending
requests under **Action required** in the notification bell. Select **Review
pairing request** to open the matching request with its verification code.
On the phone, open **Pairing** in the sign-in header to continue a pending
connection. Use **Check pairing** on that screen to check approval. The
phone offers **Connect** after the owner approves it.

### Use the broker computer as a worker

In **Network settings**, select **Enable this computer as a worker**. On a new
connection, check the name, start pairing, and confirm the matching request
with your registered security key. Choose **Enable worker** to install the
service. An existing approved local identity can skip pairing. The broker
continues managing the network. A new worker starts without resource grants.

The CLI equivalent after pairing is `dockpipe remote enable-local-worker --node <name>`
followed by `dockpipe remote service --role worker`. The first command checks
the local enrollment and refuses to reactivate stale feature permissions.
Neither command authorizes workflow delivery or adds file or shell access.

### Review a device’s access

Choose a machine and apply a preset or select individual permissions.
**Read-only** selects monitoring, desktop viewing and read permissions.
**Full access** selects all permissions, including Windows administrator input.
Review the selection before approving. **All** covers current and future
resources made available by that worker. Full terminal access always needs
an explicit starting folder. Clear it on machines without a published folder.
Refresh choices after bringing a worker online. When copying permissions,
choose folders, containers and workflows separately for each destination.
**Fix next** jumps to incomplete selections. Failed approval keeps the draft
in the open review. Closing the review discards it.

To allow a host shell, enable Terminal on the destination computer, then
choose **Full terminal access** and its starting folders in the pairing
approval. The shell has the worker account's permissions. Existing pairings
can add or remove the same grant through the network access policy editor.

Before requesting approval, the worker privately saves its generated token and
Ed25519 installation identity. The broker likewise persists an independent
installation identity. The worker verifies the signed pairing response and pins
the broker key; compare both displayed SHA256 fingerprints as well as the code.
The configured HTTPS origin protects first contact; this is explicit first-use
trust, not hardware attestation of the remote computer. Identities belong to the
saved broker/worker installation state, persist across restarts and hostname
changes, and must not be copied between machines. Private identity storage still
uses the existing OS-user service/state boundary; OS-keystore binding and
machine-wide settings are separate follow-up work.

Newly paired workers prove their private key for each request using a bounded,
one-use broker nonce whose signed issuance binds a fresh client nonce. Recorded
challenge/response pairs cannot authenticate a later exchange. Broker responses
are signed and verified against the pinned
key. A token alone cannot impersonate either side of a new pairing. Changed broker
identity fails closed and needs inspection. Older broker binaries strictly reject the migrated private state; preserve it and
review state compatibility before any downgrade. Existing paired workers retain their
legacy credential behavior until explicitly revoked and re-paired; they are not
silently upgraded or retrospectively hardware-verified.

Retries retain identity and authority. Re-pairing after revocation rotates the
worker credential and requires a fresh hardware-key approval; it cannot widen the
saved execution permission. Public requests are accepted only during the window,
with bounded bodies, 32 retained requests and a global 12-new-requests-per-minute
limit. Names remain untrusted until verified.

Use `remote deny --code <code>` to reject a request or `remote pairing-close` to
close the window and deny all pending requests. Cancelling the worker's wait
preserves its private identity for retry; it does not revoke a request already
approved by the broker. `remote nodes` reports enrollment, not live presence.

In the app, **Connect to a network…** pairs this computer with an existing
network. After approval, register the separate outbound client in
**Settings → Security**. Network access follows the broker's security matrix.
CLI pairing without either `--allow-delivery` or `--allow-features` also
grants no inbound execution.

For an execution worker, prepare its local capabilities explicitly with the
CLI when pairing, then install and start the background service with
`dockpipe remote service --role worker`. With a custom state directory, pass the
same `--state` used for pairing. The worker uses that pairing after restarts.

On Windows the worker runs in the paired user's signed-in session as a Task
Scheduler background task. The installed worker host starts Dockpipe without a
console window. Dockpipe verifies the task definition and the installed
executables before arming periodic startup.
Task Scheduler keeps one instance and can relaunch the worker at the next
scheduled check after an unexpected exit. Update an older registration using
**Update work service…** or `dockpipe remote service --role worker --replace`.

### Windows boot worker

Builds with `remote worker-service` can run workflow delivery as an
automatic Windows service named `DockpipeWorker`. This path uses Windows
Service Control Manager. The desktop pairing flow still uses the per-user
scheduled worker. The separate [boot-worker MSI](../../workflows/package/windows-msi/README.md)
installs the service executable and registration script under Program Files.

Pair a standard Windows account before registering the service. Copy that
account's `state_directory` from `dockpipe remote info`. From elevated 64-bit
Windows PowerShell, run the installed setup script with that directory and
enter the paired account's credentials in the Windows prompt.

If the paired account is running a foreground `dockpipe remote worker`, wait
for its jobs to finish and stop it from its own terminal before registration.
The service must acquire the same worker lock. A scheduled worker is handled
by the registration script during the handoff.

```powershell
& "$env:ProgramFiles\Dockpipe Worker\Register-BootWorker.ps1" `
    -StateDirectory 'C:\Path\To\PairedWorkerState'
```

The setup script verifies and disables the scheduled task associated with the
specified state before starting the service. The service reads its private
pairing under the selected account and must acquire the state lock before
reporting Running. If setup fails, it removes the candidate registration
before restoring a previously enabled task. If setup is interrupted, rerun it
with the same state directory and account. The installer checks its local
setup record against the service and scheduled task before resuming.

For a paired computer using the boot service, `dockpipe remote info` reports
`worker.service.manager` as `windows-service` and shows the local service
status. A running service can still be waiting for a broker connection.
Dockpipe's scheduled-worker start and replace commands refuse to change the
registration for that pairing while Windows manages it. Use Windows Services
for local status or recovery and the boot-worker upgrade script for servicing.

For subsequent upgrades, wait for active workflows to finish and run the
installed `Update-BootWorker.ps1 -MsiPath <newer-boot-worker-msi>` from elevated
64-bit Windows PowerShell. The upgrade preserves the existing Windows service
registration and pairing. If Windows Installer returns `3010`, restart Windows
when ready and verify the worker completes a fresh broker workflow.

The selected account needs the Windows **Log on as a service** right. After
successful setup, the service starts automatically at boot. Verify its SCM status,
check the Application log for `DockpipeWorker`, and confirm a workflow completes
while Windows remains at the sign-in screen. The boot worker runs headless workflows. Desktop, terminal
and network session access requires a separate interactive worker.
[Microsoft's service registration reference](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.management/new-service).

### Other worker startup backends

On macOS it uses a LaunchAgent.
Linux uses the systemd user manager,
an initialized OpenRC user manager (0.62 or newer), or the desktop session's
XDG autostart. Flatpak requires a host systemd user manager for this command.
Those backends start the worker in the signed-in user's environment. Headless
systems without a supported user manager and containers can have their own
supervisor run `dockpipe remote worker`. WSL needs a running distribution.
`dockpipe remote worker` is also available for foreground diagnostics.

View remote job progress in **Executions → Runs & logs → Remote jobs** on the computer
that manages the broker. Pairing authorizes a worker to receive workflows; it does
not give that worker permission to list, submit, cancel or download broker jobs.
A receive-only worker normally has no `operator.json`. Its remote jobs view explains
this role instead of requesting broker-wide jobs. Enrollment or successful service
installation does not prove that a workflow has executed; submit a job from the
managing computer and inspect its result to verify delivery.

On macOS, bundled CLI services associate their launch agent with the enclosing
app's `CFBundleIdentifier`. The app declares why it needs local-network access,
and packaged helpers retain explicit signing identifiers. Standalone CLI installs
do not claim an unrelated app identity. Existing service definitions require an
explicit replacement to adopt the association; installing new bytes alone does
not restart a running service or transfer a privacy permission.

Allow the app in **System Settings → Privacy & Security → Local Network** when
connecting to LAN hosts. Ad-hoc development signatures can test the exact build,
but reliable identity across updates requires a consistent Apple-issued signing
identity. Duplicate permission entries do not establish which build is authorized.

### OS authentication and global remote auto-lock

Local broker administration starts locked. A user-requested operator action
automatically asks for OS authentication when locked and continues with the same
pending request after success. Settings is not required. Manual controls remain
available in **Settings > Security > Remote access** and the CLI:

```sh
dockpipe remote security-status
dockpipe remote unlock
dockpipe remote lock
dockpipe remote security-policy --idle-seconds 300 --absolute-seconds 3600 --lock-on-screen-lock=true --lock-on-sleep=true
```

`unlock` uses an OS-owned authentication dialog; terminal Linux clients use the
OS terminal agent. Dockpipe does not collect the operating-system password.
Physical-key pairing approval still requires the registered key independently.

Use `--auth never` on unattended or background operator commands to fail closed
without opening an authentication prompt. Re-authentication responds only to a
typed lock denial from the local OS authority before HTTP admission. The original
request body and operation are preserved; authentication is attempted once and
the proof is reacquired once. Cancellation or failure sends no request. HTTP
errors, lost replies and expired proofs after transmission never trigger automatic
replay of remote work. Passive GUI monitoring uses `--auth never`.

The shared OS-user policy defaults to five minutes of inactivity, with validated
custom durations from 60 to 43200 seconds (12 hours). Authorization also expires
after one hour regardless of activity by default; `--absolute-seconds` configures
that fixed session lifetime from 60 to 43200 seconds. The earlier limit wins.
For a 12-hour session and inactivity timeout, use:

```sh
dockpipe remote security-policy --idle-seconds 43200 --absolute-seconds 43200
```

Omitted settings retain their current values. Existing policies without
`absolute_seconds` retain the one-hour lifetime. OS lock and sleep locking default
on. All policy changes leave access locked; weakening a setting requires OS authentication,
while tightening takes effect immediately. The next requested remote action can
re-authenticate, or use `remote unlock` explicitly.
Background polling, API requests and running workflows cannot renew inactivity.
Locking blocks new administrative actions and does not cancel admitted jobs or
revoke worker machine credentials.

The policy is a private, versioned `policy.json` under the OS account's canonical
security directory (`~/.local/state/dockpipe/security` on Linux,
`~/Library/Application Support/Dockpipe/security` on macOS, or
`Dockpipe\security` under the Windows Local App Data known folder). Its location ignores
project, Dockpipe-root and home-directory environment overrides. The desktop reads and updates the
same policy through the CLI; it has no separate preference copy. One local broker
owns the canonical authority; concurrent secondary brokers fail closed.

Linux packages install a dedicated `org.dockpipe.remote.unlock` polkit action.
The private qualification Flatpak on Kali 2026.3 Xfce opened the host polkit
prompt and unlocked the native broker. Other Flatpak desktop profiles require
their own installed checks.
A source-build CLI needs that reviewed OS action installed before native
unlock can work. An active local login and a native authentication agent are
required. GNOME exposes trusted idle duration; other desktops currently use the
explicitly reported fixed timeout from unlock. A positive screen-lock signal
from a supported desktop locker takes precedence over a false logind hint.
If required screen-lock or suspend signals are unavailable, access remains
locked. macOS packages include a signed
`dockpipe-system-auth` helper; a bare CLI without its helper cannot unlock.
The Windows 11 broker requires Windows Hello on the unlocked local console.
An ordinary Task Scheduler broker displays the prompt in its own interactive
session. A boot broker runs in Session 0 and continues serving paired workers
while logged out. Operator unlock still requires the owner to be signed in.
Use the same installed Dockpipe executable and Windows account as the service.
A different installation, account, remote desktop or inactive console cannot
authorize a service prompt.

For a boot broker, the command starts a short-lived copy of that executable
on the interactive desktop. The service and helper check the named pipe peer's
Windows account, process image, session and registered service PID. The helper
runs Windows Hello and answers a fresh challenge on a separate, one-use private
pipe only after successful verification. The requesting process cannot submit a
verification result on the operator connection. The service queries the active
console lock state before and after authentication and samples it throughout
the unlocked session. Missing evidence, a changed console or a cancelled prompt
leaves access locked. Windows uses a fixed timeout from unlock for the idle
policy. Use `security-status` to check capabilities and unavailable integrations.

Canceled requests remain denied. An OS sample interrupted solely by caller
cancellation cannot overwrite global security evidence, refresh its timestamps
or renew authorization. Affirmative lock/resume evidence still invalidates the
session unless superseded by a newer independent sample. The sampler's own
two-second timeout, genuine OS errors and invalid input-age data remain failures;
required OS evidence older than three seconds remains unavailable. Background
sampling, idle/absolute expiry and one-use proof checks are unchanged.

On Linux, the authority checks the kernel's completed suspend counter when
available, as well as the suspend-aware clocks. The counter detects
suspend-to-idle cycles that leave the clock difference unchanged.

Signing credentials and unlock sessions exist only in the authority's memory and
are discarded on lock/restart. Static administrator credentials alone cannot
operate the broker; requests and replies carry fresh, scoped cryptographic proof.
This protects against stolen HTTP bearer credentials, not arbitrary compromise
of the broker's OS account. Existing persisted installation keys are still
protected by the existing private-file boundary, rather than an OS keystore.

This changes the local broker protocol. Restart/replace an installed service only
through an explicit upgrade operation; no service is restarted automatically.
Older strict binaries reject the hardened state marker. Preserve state before
migration and do not attempt an older binary against migrated state. Hosted
broker operator access fails closed without a compatible OS-session adapter. Public health metadata and
existing worker identity/heartbeat/result paths do not grant operator access.

### Legacy file invitation recovery

Creating invitations and consuming unused invitation files are disabled because
they would bypass hardware-key pairing. An already consumed legacy invitation can
only recover its exact previously enrolled token; it cannot mint a new identity.
Existing workers can continue running their service without pairing again. New
physical workers use the hardware-key flow above.

### Enroll guest workflow workers through their host

On a broker running a build with guest enrollment support, an OS-authenticated
operator can grant one paired host permission to enroll guests.
Use a separate run name and grant only the guests and time that run needs.
The current grant supports delivered workflows. Terminal, Browser, Remote
Desktop and other feature grants remain independent.

1. On the broker, use `dockpipe remote guest-grant --request grant.json`.
   The owner-private request contains `host` (the paired node name), `run`
   (the run name, at most 48 characters), `guests` (1 to 8), and
   `lifetime_seconds` (60 to 3600). The receipt records the authorized guest
   limit in `guests`. An exact retry returns the original grant while it is active.

   By default the grant and all enrolled workers expire together. For a
   long-lived VM, set `"guests": 1` and add `"persistent_node": "ci-builder"`
   for a run named `ci`. The broker requires the exact node name and a signed
   persistent claim before `expires_at`. Once enrolled, that identity can
   reconnect after the deadline. The deadline still closes admission to new
   identities. Upgrade the broker, host CLI and guest CLI together before
   opting in. Existing grants keep their original deadlines.
2. Install the pinned Dockpipe CLI in the guest. Through the owned guest
   transport, give it an owner-private JSON request containing `endpoint`,
   `node` (beginning with the run name and a hyphen), and `grant` (the
   complete broker receipt). Run `dockpipe remote guest-prepare --request
   prepare.json --state <private-guest-state>`. The response contains the
   signed public claim. The guest retains its private key and token.
3. Return that claim over the owned transport. On the paired host, use
   `dockpipe remote guest-enroll --request claim.json --state
   <paired-host-state>`. Then start `dockpipe remote worker --state
   <private-guest-state>` in the guest. After the worker checks in, the guest
   appears in the workflow target picker.

   For a persistent guest, install `dockpipe remote service --role worker
   --state <private-guest-state>` inside the guest instead of running the
   foreground worker. Preserve its private state and broker connectivity
   across restarts. The macOS LaunchAgent starts at user login. An SSH
   session launched on the host does not provide guest login startup.
   To share guest disk space and process metadata, opt in inside the VM with
   `dockpipe remote monitoring --system --state <private-guest-state>`.
   Check sample freshness with `dockpipe remote observe --node ci-builder`.
   Disposable guests cannot publish monitoring samples.
4. On teardown use `dockpipe remote guest-release --id <grant> --state
   <paired-host-state>`. The broker removes guests with no unresolved jobs
   and retains the inactive records of guests with unresolved jobs. The
   operator can also end the grant with `remote guest-grant-revoke`.
   Verify the worker and VM stopped using the owning runtime. If a grant
   ends during an assignment, preserve the guest journal and review the
   assignment with `remote job-interruption-inspect` before acknowledging it.

The broker rejects guest claims from other hosts, over-limit claims, and
claims outside the grant's run. Loss of the host enrollment invalidates all
its guests, including persistent ones. Release the old grant and provision
a fresh identity when recreating a VM. Never reuse a prior guest's state.
Revoking a persistent guest directly also retires its consumed grant. Resolve
any outstanding jobs before requesting a replacement grant for that node.

When a guest stops connecting, compare the first worker error with the
enrollment deadline. A disposable worker cannot reconnect after expiry.
Restarting the VM does not renew its grant. Check the guest's own Remote
Desktop permissions separately before attempting interactive tests.

An HTTP error during the machine challenge precedes operation dispatch.
The [polling loop](#recovery-and-bounds) retries timeouts (408), overload (429)
and server errors (5xx). A 401 reports rejected admission. None of these responses
establishes a change of broker identity. If identity verification itself
fails, verify the intended broker through the pairing process.

Use `dockpipe remote guest-status --node ci-builder` on the broker to
distinguish `active`, `expired`, `revoked`, `host_inactive` and `grant_missing`
for retained enrollments. A guest retained after release keeps its original
`persistent` flag for reporting only. An active authorization alone cannot confirm that
the worker is online. The older `nodes` listing groups inactive enrollments
under `revoked`. When the broker issues a new grant,
it also reclaims inactive grants and their guest registrations if all of their
jobs are resolved. Keep worker state, credentials, and
writable overlays out of shared base images and saved bootstrap media.

The default local delivery timeout is 3600 seconds, up to 86400 with `--timeout`.
Changing saved profiles or the delivery timeout requires inspecting the private
worker configuration while the worker is stopped; pairing retries do not widen it.

**Delivery grants this broker permission to execute supplied workflow code as the Mac user.** It is
not a sandbox. Only pair with your own trusted broker. Existing profile-only workers remain closed
to delivery. Both broker and worker must use a CLI revision supporting delivery; old versions reject
the new fields. Provider account credentials stay on the broker.

Back on Linux, choose a local workflow and preview the snapshot:

```bash
dockpipe remote submit --node mac-mini --id benchmark-001 \
  --workflow-file workflows/benchmark/config.yml \
  --artifact results/benchmark.json --dry-run
```

Remove `--dry-run` to submit. The preview lists filenames, total bytes, output selections, and the
content digest; it never prints file contents or contacts the broker. Paths resolve from the current
project, or `--workdir <directory>`. Submission sends the selected workflow's directory, including
its assets. A workflow file directly at the project root sends only that file, avoiding accidental
whole-project upload. Use repeatable `--include <relative-file-or-directory>` for inputs outside
the workflow directory, such as source files or small test data.

For package dependencies, add repeatable `--dependency <unpacked-package-directory>`. Each directory
must have a `package.yml` with a unique name and kind `workflow`, `resolver`, or `assets`. Include the
complete `depends` closure; missing dependencies fail with the required name. These are selected
package payloads, not the entire installed store. Bundles and core packages, registry downloads,
compile hooks, host tool installation, and cross-compilation are not performed by delivery. Build
portable source packages or target-compatible payloads first; the Mac still needs its native tools.
For example:

```bash
dockpipe remote submit --node mac-mini --id benchmark-002 \
  --workflow-file workflows/benchmark/config.yml \
  --include fixtures/sample.txt --dependency vendor/metrics \
  --artifact results/benchmark.json
```

The worker verifies the SHA256 digest and package manifest closure, writes the files into a new
private per-job workdir, validates the workflow YAML, then invokes its local Dockpipe executable.
Delivered packages are selected through a generated local project configuration. Global packages
and existing installations are not modified. Workflow imports and external script references must
be included explicitly; arbitrary script dependencies cannot be inferred. Missing runtime inputs
or native tools produce a failed result, not an automatic download or source synchronization.

No sender environment, home directory, project configuration, Git metadata, credential files, or
local state is automatically copied. Hidden paths, common credential filenames, links, special
files, duplicate/case-colliding paths, and file/directory collisions reject the snapshot. Select a
clean source tree rather than renaming private files to evade these checks. Filename checks are not
a secret scanner: review scripts and YAML for embedded secrets. Credentials needed by a workflow
must be configured separately on the worker through its normal local resolver mechanisms.

```bash
dockpipe remote jobs
dockpipe remote job-log --id benchmark-001 --auth never
dockpipe remote result --id benchmark-001
dockpipe remote result --id benchmark-001 --out /private/new-results-directory
dockpipe remote cancel --id benchmark-001
dockpipe remote revoke --id mac-mini
dockpipe remote remove --id mac-mini
```

Selecting a running remote job in **Runs & logs** shows a live preview from a
machine-signed worker on a compatible broker. The preview retains the first
64 KiB of output in broker memory and is read under the operator's existing OS
authorization. It disappears when the job ends or the worker's access is
revoked. During a short connection interruption, the last preview can remain
visible until the same worker assignment resumes publishing. The worker retries
transient connection failures within its existing heartbeat deadline. Download
the result to read the retained final log and artifacts.

`revoke` disables a machine's credential but keeps its enrollment visible.
`remove` deletes its enrollment and pairing records, invalidates its credential,
and removes it from the managed-machine inventory. Recorded jobs and results are
kept. Cancel or resolve queued, running, or unknown jobs before removing their
machine. Reconnecting a removed machine requires a fresh approved pairing.
In the GUI, select a machine and choose **Remove machine…**; this also works for
entries whose access was already removed. The broker service must run a version
that supports removal. If Machines detects a missing or outdated local broker
service, the removal confirmation also explains and requests its update and
restart before deletion. Declining changes neither the service nor the machine;
an update failure stops removal. Removal failures expand the command details.
Broker service updates wait for the OS authority and local HTTP listener to
respond before reporting completion; this readiness check does not unlock access.

### Forward selected development bindings

Use a locally operated broker and a paired, non-guest worker with workflow delivery
enabled. Start with the [workflow example](../workflows/workflow-yaml.md#select-remote-bindings)
and your private [named environment](vault.md#named-environments). Only the workstation
needs the provider and resolver. The sender reads `dockpipe.config.json` from `--workdir`
(default `.`). Configure references there and keep provider configuration out of delivery
files. Mounts map paths and do not carry environment bindings.

1. On the workstation run `dockpipe remote unlock` and `dockpipe remote nodes`.
   Verify the paired fingerprint, then preview the exact source files and names.
   Use the following Bash array from the project root with the example workflow.
   Replace the example node and set `FINGERPRINT` to the verified value.

   ```bash
   job=(remote submit --node worker --workflow-file workflows/demo/config.yml
        --expected-fingerprint "$FINGERPRINT")
   dockpipe "${job[@]}" --id demo1 --dry-run
   ```

2. The worker owner reviews the operation, selected names and source digest.
   On the worker, start the paired worker with the preview's `binding_grant` value.
   This opt-in lasts only for the process. Repeat the flag for additional reviewed
   operations (up to 32). Ordinary pairing or delivery permission alone is insufficient.

   ```bash
   dockpipe remote worker --allow-binding-grant "$BINDING_GRANT"
   ```

3. On the workstation run `dockpipe remote features`. Match the fingerprint again and
   use the live target's `generation`. Review the new preview and set `SENDER_SCOPE`
   to its `sender_scope`. No preview invokes the resolver.

   ```bash
   job+=(--expected-generation "$GENERATION")
   dockpipe "${job[@]}" --id demo1 --dry-run
   dockpipe "${job[@]}" --id demo1 --approve-forward "$SENDER_SCOPE"
   dockpipe remote result --id demo1
   ```

The operator confirms through native OS authentication before the sender resolves
only the selected references. The worker grant binds the node, fingerprint, bundle
digest (including argv for a terminal command), root, environment and binding names.
The sender additionally reviews the canonical project, live generation, selected
reference map, resolver parameters, and profile and hook paths and contents.
Review source changes again. Trust your installed resolver, its dependencies and
the project while it runs. The bundle hash alone cannot authorize forwarding.

For CLI selection, omit the YAML `forward_secrets` block and add
`--secret-environment development --forward-binding TOKEN` to the original array.
Repeat the review with the changed bundle. For a single command, use this array
instead and follow the same review steps. The worker must also grant an unrestricted
Terminal root named `project`. The command runs there under the worker account.
Its starting directory is not a sandbox. Each argument is literal and reviewable.
Never put values in arguments.

```bash
job=(remote submit --node worker --expected-fingerprint "$FINGERPRINT"
     --expected-root project --terminal-command /usr/bin/python3
     --terminal-arg=-c --terminal-arg='import os; assert os.environ["TOKEN"]' --secret-environment development --forward-binding TOKEN)
```

Use plain host workflows or one absolute executable. Interactive terminal sessions,
groups, hosted or delegated operators, installed profiles, dependency bundles,
artifact collection, and test scripts cannot use these grants. Keep binding names
distinct ignoring case and avoid runtime, shell and loader controls. Older peers
without matching grants fail closed. The complete local IPC request including values
must fit 8192 bytes. The job must claim its handoff within one minute and before expiry.

Retry the same submission with its original ID and unchanged arguments if the
reply is lost. The sender checks for an accepted job before invoking the resolver.
A retry returns the existing job without restoring a consumed handoff. Cancelling
a queued job frees its handoff and leaves the original lease deadline unchanged.

**Broker downgrade warning.** The first accepted forwarding job records its
`binding_grant` digest in job history. Older brokers that reject unknown fields
cannot open that state, even after completion or lease revocation. Keep a broker
that understands forwarding for this state directory. Do not delete the field or
restore an older snapshot, as either can lose execution history or authorization
constraints. Use a separate broker state directory for an isolated trial.

#### Desktop broker resolution for a paired workflow

Use this opt-in when a restricted submitter can reach the same user's local
security socket and broker but cannot use the desktop provider. Keep Linux
`NoNewPrivs` and the provider's normal authentication settings intact.
Only a trusted operator should start the broker and choose its project and
scope. The broker must run in a session with its own working OS authentication
agent and provider access. Login hooks that require a terminal still need one.

1. Complete steps 1 and 2 above. On the trusted desktop, run the step 3 preview
   from the trusted project with the verified live target. Review the workflow,
   included files, worker, selected names, resolver installation and references.
   Save the exact `sender_scope` and skip the ordinary submission.
2. When starting the foreground broker for that same state, pin one absolute
   project directory and the reviewed scope. Only one local broker can own the
   security socket. These settings last for this process only.

   ```bash
   dockpipe remote serve --forward-project "$PWD" --forward-scope "$SENDER_SCOPE"
   ```

3. Verify the worker generation is still current and unlock the local operator.
   From the restricted client, use the same workflow array with the exact
   captured files, fingerprint and generation. The client needs the digest and
   selection, but can submit from a copy without the project provider config.

   ```bash
   dockpipe "${job[@]}" --id demo2 --broker-forward "$SENDER_SCOPE"
   ```

The broker verifies the project and sender scope before requesting fresh OS
approval. It resolves the selected named bindings using its own provider session,
including any provider challenge, and rechecks the scope and live worker before
handoff. The local request carries no provider paths, parameters or references.
The caller receives no binding values, approval ticket or provider diagnostics.
The encoded binding payload must fit 8192 bytes. Only the assigned worker can
claim it once. This mode does not accept terminal commands, leases, reuse or
`--approve-forward`. A denied request never falls back to client resolution.
Changes to the workflow, provider source, references or live target require
another review. Rotating a value behind an unchanged reference does not.

Keep the broker's project, resolver files, dependencies and launch environment
outside the submitter's write access. Review what the worker can read and send.
A workflow that discloses values or a process with unrestricted same-account
access can defeat isolation. The submission channel requires the existing
same-user transport and peer checks. The following two controls are independent
and can be combined on the same foreground broker.

#### Local workflows under a separate account

Use a dedicated local worker on Linux, macOS or Windows. The restricted
submitter must have no rights to inspect the worker's processes, change its
files, replace the broker's trusted resolver or administer the worker account.
Use a separate non-administrator account with private worker storage. If these
conditions cannot be met, use a trusted separate machine.

1. Pair the dedicated worker to the broker's numeric loopback endpoint with
   workflow delivery only. Omit installed profiles and interactive features.
   Verify the machine fingerprint and review the binding grant as above.
2. In the worker account, set `DESKTOP_ACCOUNT` to the desktop broker user's
   numeric UID on Linux and macOS or the user's SID on Windows. Start the
   dedicated role with the approved workflow grant.

   ```bash
   dockpipe remote worker --local-bindings-for "$DESKTOP_ACCOUNT" \
     --allow-binding-grant "$BINDING_GRANT"
   ```

3. Preview with the live worker generation. Start the reviewed broker with
   `--forward-local` in addition to `--forward-project` and `--forward-scope`.
   Submit using `--broker-forward` as above.

The dedicated worker rejects an identical account, non-loopback endpoint,
ordinary job or terminal command. Its signed catalog binds both installation
keys and the intended desktop account. The broker checks the local worker
before resolution and again at release. It trusts the enrolled worker binary
and its operator to enforce the account boundary. This is not remote OS
attestation. Pairing alone does not prepare an isolated worker.

The reviewed host workflow runs from its captured bundle. The submitter sees
status and exit information. No process output or artifacts are collected.
A workflow can validate a Compose model with `docker compose config --quiet`.
Do not inject values into Compose YAML, persistent container environment,
build arguments or a daemon the submitter controls. Compose service lifecycle
and any independent service grants remain outside this workflow grant.

#### Require a decision from another device

For a phone, start the broker in an interactive terminal with enrollment
enabled for the reviewed scope.

```bash
dockpipe remote serve --forward-project "$PWD" --forward-scope "$SENDER_SCOPE" \
  --forward-enroll
```

Unlock the broker, then scan its existing pairing QR in the mobile app and
complete normal sign-in. Choose **Set up with biometrics**. On an already
paired phone, use **Workflows → Review secret access → Set up biometric
approvals**. Compare both groups of digits with the foreground terminal.
Confirm with `y` only when they match the phone you are holding. Decline
unexpected prompts. A rejected or expired confirmation stops this foreground
broker. Restart it to try again.

The broker verifies the biometric signature in the signed session and pins
both public identities for this process. Forwarding stays blocked until
confirmation succeeds. Enrollment does not authorize a workflow. Restarting
the broker requires a fresh enrollment or explicit pins. The code is valid
for at most two minutes and cannot be used to sign in.

For a desktop approver, run `dockpipe remote forward-identity` on an enrolled,
signed-in scoped client and verify its fingerprint directly on that device. The desktop owner explicitly
selects that key as an additional approver for one reviewed scope.

```bash
dockpipe remote serve --forward-project "$PWD" --forward-scope "$SENDER_SCOPE" \
  --forward-approver "$CLIENT_FINGERPRINT"
```

After submission and native desktop approval, open **Review secret access**
again. Check the broker and worker fingerprints, generation, workflow digest,
job, binding names, expiry and sender scope. Choose **Approve once** or **Deny**.
Closing the dialog makes no decision. On a second desktop use the scoped client
state and choose one of the last two commands after inspecting the review.

```bash
dockpipe remote forward-review
dockpipe remote forward-approve --review-digest "$REVIEW_DIGEST"
dockpipe remote forward-deny --review-digest "$REVIEW_DIGEST"
```

The review is part of the pending handoff. There is no separate approval
database or background push. The digest includes a random challenge, exact
operation and policy choices. The signed scoped session that read it must
submit the decision within the existing two-minute authorization window.
The broker rechecks the session before resolution and worker release. A
decision receipt confirms only the decision. Locking, cancellation, expiry,
restart, sign-out, denial or loss of the required decision prevents release.
Reconnecting cannot restore a consumed decision.

The desktop client asks for native OS authentication on approval. If using
explicit pins instead of interactive phone enrollment, verify **both** full fingerprints directly in **Workflows → Review
secret access**. Pin the biometric key alongside the scoped client key.

```bash
dockpipe remote serve --forward-project "$PWD" --forward-scope "$SENDER_SCOPE" \
  --forward-approver "$CLIENT_FINGERPRINT" --forward-biometric "$KEY_FINGERPRINT"
```

Choose **Approve once with biometrics** on the enrolled phone. Each approval
requires a fresh signature over the pending review. A signed-in session alone
can deny but cannot approve with this policy. A desktop approval cannot
substitute for a missing phone signature. Changes to enrollment can invalidate
the key. Verify any replacement directly and explicitly repin it before use.
The broker verifies the pinned signature and relies on the operator to enroll
a trusted device. It does not perform remote hardware attestation. The provider
retains its own authentication requirements.

On Linux, add `--forward-pam` alongside `--forward-enroll` or `--forward-approver` to also require a
host administrator's dedicated `/etc/pam.d/dockpipe-forward` service. The
broker requires a root-owned, non-writable-by-others service and executable
`/usr/bin/pamtester`. It requests authentication and account validation for the
desktop user after an affirmative device decision, with a 30-second limit.
Use a service compatible with unattended input. The phone supplies no PAM
password. Missing dependencies, a changed service file, or a denied check
fail closed. No PAM configuration is installed or changed by Dockpipe.
macOS and Windows retain native authentication and reject the Linux-only flag.

#### Network approval notifications

The broker supports one current request per authority. An unlocked, signed-in
scoped desktop checks the notification bell every ten seconds. On a signed-in
phone, tap the access request banner from any page. The CLI equivalent is
`dockpipe remote approval-inbox` followed by `dockpipe remote forward-review`.
A hint contains only a per-device digest and expiration. The CLI exits nonzero
when no current review is available. Use `forward-approve` or `forward-deny`
with `--review-digest` from the fresh review. The first accepted decision closes
the request. A decision alone does not establish execution success.

The default QR policy still requires the enrolled phone. To offer an alternative
on another machine, add `--allow-network-approvals` to `--forward-enroll`.
Use `--forward-approver network` for network delegates alone. Use the **Approvals** tab in the access policy rule editor to configure a
scoped client for the exact source and destination.
The following grant fragments belong inside the rule's `grants` array.
Replace the placeholder with a reviewed bundle digest before applying.

```json
[
  {"feature":"approvals.bindings","bundles":["<bundle SHA-256>"]},
  {"feature":"approvals.host","profiles":["pam","polkit"]}
]
```

Grant only the operations needed. Workflow execution and terminal grants carry
no approval rights. A delegate cannot review its own target machine. Eligibility
depends on the current signed session, group permissions, user binding and
enrollment. A pinned phone is a separate explicit owner grant. The phone still
requires biometric proof for positive decisions. The desktop CLI asks for local
OS verification. A network grant trusts the signed client itself, so assign
it only to trusted devices. The broker cannot attest that a custom client
displayed an OS dialog. Leave network alternatives off for phone-only policy.

#### Host permission checks

A foreground host broker can instead run in standalone approval mode. The
operator maps this machine to its own existing network node. The broker pins
that enrollment. Check this mapping at startup, since it is operator supplied.
For example, on Linux with the dedicated PAM service already installed, run

```bash
dockpipe remote serve --approval-host "$LOCAL_NODE" --forward-enroll \
  --allow-network-approvals --forward-pam
```

Unlock and enroll as above. A same-user local client can then request
`dockpipe remote request-approval --permission pam`. The local IPC process name and PID,
host, operation and expiry appear in the review. A positive decision starts
the fixed PAM check. A nonzero result, cancellation or timeout is not an
approval. Host checks expire after 90 seconds. No application password, command,
custom prompt text or PAM service name is accepted. An IPC process ID identifies
the immediate client only. It cannot establish which application initiated a
system dialog elsewhere.

| Platform | Permission IDs | What happens |
| --- | --- | --- |
| Linux | `pam`, `polkit` | Complete the dedicated PAM check or Dockpipe OS authentication on the host. Only PAM requires `--forward-pam`. |
| macOS | `macos-auth` | Complete Dockpipe authentication on the Mac. |
| Windows | `windows-hello` | Complete Windows Hello on the PC. |
| macOS | `macos-accessibility`, `macos-automation`, `macos-screen`, `macos-files` | Review app-specific setup in Privacy & Security and retry the original operation. |
| Windows | `windows-uac` | Check the publisher and respond to each UAC prompt on the PC. |

The last two rows show instructions only. Dismissal does not grant permission
or report success. The requesting application must check the actual OS state.
Only explicit Dockpipe requests are routed. There is no global monitoring of
other applications' PAM calls or system prompts.

#### Phone or local authentication for Dockpipe

To offer the two methods for a dedicated application request, start an
unlocked foreground broker with an enrolled host and a trusted phone.

```bash
dockpipe remote serve --approval-host "$LOCAL_NODE" --forward-enroll \
  --trusted-phone-auth --approval-push "$PRIVATE_PUSH_CONFIG"
```

Enroll once and compare the codes. For an already pinned phone supply
`--forward-approver` and `--forward-biometric` together in place of
`--forward-enroll`. Push delivery is optional. Keep the host session unlocked.
The option is incompatible with network delegation and mandatory
`--forward-pam`. It leaves existing host checks, workflow binding policy,
broker unlock and provider authentication unchanged.

On Linux, Windows or macOS a same-user client can run
`dockpipe remote request-approval --permission dockpipe-auth`. This asks
for one Dockpipe application authentication. Review the client process,
PID, host and operation on the phone. Approve with a fresh biometric check
or deny. Each foreground host chooses its own `--host-prompt` setting at
startup. A client cannot change the prompt policy.

| Setting | What the host does |
| --- | --- |
| `both` (default with `--trusted-phone-auth`) | Start the native prompt as the phone request becomes available. Use either method. |
| `on-demand` | Offer phone review immediately. Run `dockpipe remote review-local` on this host for a local decision. |

The native method is the host's configured Dockpipe OS check (polkit, Windows
Hello or macOS authentication). Linux fingerprint availability depends on
the local authentication agent and its PAM configuration. The installed
polkit action may describe this as unlocking Dockpipe remote access.
Verify the request before authenticating. An OS dialog that is dismissed or
unavailable leaves the phone option open until the 90-second deadline.

To inspect a pending request, run `dockpipe remote review-local`. Check the
process, host and permission. Enter `approve` to start local verification
when no prompt is active, or `deny` to reject the request everywhere.
The first valid decision wins. Dockpipe cancels outstanding verification
and rejects stale replies. A delivered notification may still be visible.

The requesting process receives only its own result. This grants no OS rights,
issues no reusable ticket and does not intercept login, sudo, UAC or privacy
dialogs. Keep the host's own access checks for those operations.

##### Isolated Linux PAM service

A nonprivileged same-account application can use the dedicated
`dockpipe-user` service through Linux-PAM's `pam_start_confdir`. The test
builds the following private service with an absolute, trusted CLI path.

```text
auth required pam_exec.so quiet /absolute/path/to/dockpipe remote request-approval --permission pam-user
account required pam_localuser.so
```

The application controls the service directory, executable and clean PAM
environment. The helper receives no password. It rejects root, mismatched
accounts, remote hosts and other services. PAM environment fields are
context only. The broker independently verifies the enrolled phone's
signature or local OS authentication. The application must also call
`pam_acct_mgmt` and enforce all required factors. The same-user broker
is not a trust boundary for system login or privilege escalation. Do not
add this example to system, login or sudo stacks.

With Linux-PAM development headers installed, run the private integration
test from the repository root as an ordinary user.

```bash
scratch=$(mktemp -d)
cc src/dockpipe-mobile/testnet/pamprobe/main.c -lpam -o "$scratch/probe"
DOCKPIPE_TEST_USER_PAM_PROBE="$scratch/probe" \
  go test -count=1 ./src/lib/infrastructure/remote -run '^TestTrustedUserPAM$'
```

This uses an isolated broker and synthetic signing key. It checks both
approval paths, a phone denial and a mandatory account denial without
writing system PAM configuration.

#### Optional push delivery

Add `--approval-push /absolute/private/providers.json` to an approval-enabled
foreground broker. An example configuration using external file references is

```json
{
  "apns_topic": "org.example.app",
  "apns_sandbox": true,
  "apns_bearer_file": "/private/path/apple-token",
  "fcm_project": "example-project",
  "fcm_bearer_file": "/private/path/google-token"
}
```

Omit unused providers. Use private regular files outside the checkout. Supply
a current APNs provider JWT or Firebase HTTP v1 OAuth access token in the
corresponding file. The operator's credential manager must refresh it. The
broker rereads the file for each delivery. Never include a token in command
arguments or project configuration. Match the APNs topic and environment to
the signed app. See the [mobile build guide](../../src/dockpipe-mobile/README.md#background-approval-notifications).

Enable approval notifications in the phone menu after sign-in. A signed session
registers a device routing token in broker memory. Explicit sign-out removes
the route. When a saved network locks in the background, the broker invalidates
the session but can retain delivery for up to eight hours for requests pinned
to that phone's biometric key. The phone must sign in again to read the request
and provide fresh biometric proof to approve it. Provider delivery is best effort, one attempt per
registration and request. The payload carries a generic alert and an opaque
reference. A tap fetches the signed details and compares the reference.
Denial of push permission, stale references and provider errors grant nothing.
The in-app banner and bell work independently. The phone needs connectivity
to the paired broker to review and decide, even if a push already arrived.

#### Optional workstation lease

By default each submission resolves once. A named project environment may set
`requested_lease_seconds` (0–3600) to suggest a duration in the preview. This hint
does not change the default or set the approved duration. To explicitly reuse an approval for
five minutes, use the following in place of the one-time submission. Wait for each
handoff before reusing the approval and use a new job ID each time.

```bash
dockpipe "${job[@]}" --id demo1 --approve-forward "$SENDER_SCOPE" --lease 5m
dockpipe "${job[@]}" --id demo2 --reuse-forward
dockpipe remote revoke-forward
```

One OS account has one active approval on its local broker. A fresh approval
replaces it. Durations are whole seconds from one second to one hour, bounded by
the OS session. Neither YAML nor project settings grant trust. Reuse never slides
the deadline or falls back to provider login. Changing the project, provider
source, selection, operation or worker requires fresh approval. Explicit revocation,
expiry, lock, loss of lock evidence, broker shutdown or a new unlock clears the
lease. Restart cannot restore it. Expiry cannot recall values already delivered or
guarantee a fresh provider prompt. Infrastructure approvals remain independent.

The OS-user socket carries the local handoff. The workstation broker holds the
selected values in memory. No HTTP client can retrieve lease plaintext. The worker
signs a fresh X25519 public key with its paired identity. The broker seals the response
with HPKE bound to the assignment and worker session, then signs the response.
A lost response consumes the claim. Check the job before submitting again.

Trust the local OS account, broker, worker, receiving process and descendants.
Dockpipe suppresses forwarded job output and disables artifact collection. A
trusted program can still write files, send data elsewhere or transform values in
ways redaction cannot detect. Avoid commands that print secrets, store credentials
or detach background services. Process memory is not guaranteed to be locked or
completely erased.

### Finite workflow batches (staging preview)

A dedicated scoped client can submit a fixed list of reviewed jobs while the
broker owner is locked. This is disabled until the owner grants
`workflows.batch` and approves a plan. Existing owner timeouts, screen and sleep
locks still apply. No scheduler is installed. Use an existing scheduler to send
each approved submission.

Use matching preview builds for the broker, client and workers. Choose paired
workers with workflow delivery enabled. Run only trusted code. Host commands
can read local files, contact services and start processes under the worker
account. A digest pins the delivered bytes and modes. It cannot freeze external
resources, enforce a sandbox or guarantee a command never prompts.

1. On the owner computer, inspect `dockpipe remote features` and verify each
   worker's node, enrollment fingerprint and current generation. Preview each job
   with a new stable ID. Include any additional fixed input files in both preview
   and submission. Review the actual source and files against the bundle digest.

   ```bash
   job=(remote submit --node "$NODE" --id "$JOB_ID" --workflow-file checks/config.yml
        --expected-fingerprint "$FINGERPRINT" --expected-generation "$GENERATION")
   dockpipe "${job[@]}" --dry-run
   ```

   Use a standalone workflow with `vault: none`, blocking `kind: host` steps
   and fixed `cmd` commands. Avoid imports, input bindings, secret forwarding,
   installed profiles, package dependencies, artifact return, groups, terminal
   commands and CLI deliveries. Review scripts for external dependencies and
   interactive behavior before approving them.

2. Follow the [access policy setup](environments.md) with a dedicated scoped
   client on a separate paired source. Retain unrelated rules. For this key
   use only the following grant on each exact destination. Omit `roots` for
   rootless delivery, or specify approved IDs and pin each job with
   `--expected-root`. Apply the reviewed policy and sign in the scheduler once.

   ```yaml
   grants:
     - feature: workflows.batch
       bundles: ["<reviewed bundle_hash>"]
   ```

3. On the owner computer, create a private JSON file. Set `client_key` to the
   registered public key. Set a UTC deadline within 12 hours. Copy each
   dry run's complete `submission` object into `jobs`.

   ```json
   {
     "client_key": "<public client key>",
     "expires_at": "<RFC3339 deadline>",
     "per_worker": 1,
     "jobs": [
       {
         "node": "worker",
         "id": "check-1",
         "target": {
           "node": "worker",
           "fingerprint": "<enrollment fingerprint>",
           "generation": "<current generation>"
         },
         "bundle_hash": "<reviewed digest>"
       }
     ]
   }
   ```

   Preview the canonical plan, verify every field and use its digest. Approval
   requires an unlocked owner session and fresh native authentication. It does
   not renew that session. Save the returned `batch_id`. Repeating the identical
   approval while active recovers the same ID without extending its deadline.

   ```bash
   dockpipe remote batch-preview --request plan.json
   dockpipe remote batch-approve --request plan.json --approve "$PLAN_DIGEST"
   ```

4. On the signed-in scheduler, use the same job arguments and captured sources
   for each approved ID. Set `BUNDLE_HASH` to that job's reviewed digest.

   ```bash
   dockpipe "${job[@]}" --batch "$BATCH_ID" --auth never --expected-digest "$BUNDLE_HASH"
   ```

   Each key can have one active plan of 1–32 jobs. Workers run in parallel,
   one assignment at a time per enrollment. A retry with the same ID and
   payload during authorization returns status only. Never invent a new ID
   after a lost reply. The owner can inspect results with `remote result --id`.
   A scoped session can end earlier than the plan. A sleeping host cannot
   execute or heartbeat, and an interrupted job may require owner review.

5. To end pending work, run `dockpipe remote batch-revoke --id "$BATCH_ID"`
   as the authenticated owner. Revocation cancels queued jobs. Expiry is
   enforced on broker activity before submission and assignment. Replacing
   the access policy invalidates active plans. A broker restart discards
   approvals and cancels pending batch jobs. Existing assignment recovery,
   explicit cancellation and worker permission checks still apply. Locking
   the owner alone never cancels admitted work.

The broker logs `remote.workflow.batch` decisions with actor role, hashed client
key, batch and job identifiers. Retain service logs for audit. Never put secrets
in identifiers. Before downgrading, preserve the current broker state and
inspect outstanding work. Older strict readers can reject batch grants and
job metadata. Never discard job history to force a downgrade.

### Choose an installed profile

For an installed workflow or fixed Dockpipe command, supply a local profiles
JSON on the worker:

```json
{
  "bench": {
    "workdir": "/Users/you/source/project",
    "workflow": "benchmark",
    "timeout_seconds": 3600,
    "artifacts": ["results/benchmark.json"]
  },
  "workspace": {
    "workdir": "/Users/you/source/project",
    "cli_arguments": ["get", "workdir"],
    "timeout_seconds": 30
  }
}
```

Pair with `--profiles /private/path/profiles.json`, then submit with `--profile bench` or select
the installed `workspace` command profile. A profile selects exactly one of `workflow`, an absolute
`workflow_file`, or `cli_arguments`. The worker passes `cli_arguments` directly to its Dockpipe binary
with `workdir` as the process's current directory. Profiles and delivery can be approved together at
pairing. The worker operator controls paths, arguments, environment, and workflow definitions.

A broker owner can run a fixed installed command with classic `remote submit --profile`.
Delegated submissions and submissions pinned to a worker generation must provide
the exact reviewed argument digest when selecting an installed CLI profile.

A current mobile client can list installed workflow profiles through a current
broker and launch them on a selected machine when `workflows.run` grants access.
The broker and worker check the captured machine identity and generation.
The phone can inspect activity and request cancellation for the runs it owns.

To offer a profile in mobile Apps, add an `app` object to the profile in the
worker's private saved configuration while the worker is stopped. For example,
`"app": {"title": "Generate report", "kind": "background"}` adds a background
app. Use `desktop` for a profile that opens a window in the worker's interactive
desktop session, or `web` with an HTTP or HTTPS `url` for a profile that starts
a web service. The client needs a `workflows.run` grant for that profile and
machine. Dockpipe pins the launch to the selected worker identity. Mobile can
show the launch and its logs. Opening the resulting desktop window or web
service from mobile requires the corresponding mobile viewer.

Pairing files must be mode 0600; state directories must be private. Default state is the existing
global Dockpipe data root plus `remote`; all commands accept `--state` for another private directory.

Download writes `result.json`, `workflow.log`, and configured files under `artifacts/`. Results
record exit status, timing, OS, architecture, and log truncation. The workflow owns source/compiler
identity, benchmark measurements, and fresh output generation. Artifact paths are relative to the
profile checkout or the delivered job workdir;
linked, escaping, or oversized files reject.

## Recovery and bounds

The broker allows 64 nodes, 128 recent jobs in its hot metadata window, 32 MiB of broker metadata, one unresolved
assignment per node, a 24-hour profile timeout, 1 MiB of logs, and 8 MiB of artifacts per job.
A delivery allows at most 1024 regular files and 8 MiB of
source bytes, with canonical relative paths up to 512 characters. Executable bits are preserved;
other source permissions/ownership are not transferred.
Result payloads are stored separately under the private `results/` state directory, with
content digests in the broker metadata; maximum-size valid results fit for every admitted job.
Source bundles are separately retained under private `bundles/` files, with digests in metadata.
When a new job needs capacity, the broker moves the oldest resolved job to an
immutable, digest-checked record under private `terminal-jobs/`. Resolved jobs
include success, failure, cancellation and operator-acknowledged interruptions.
Each archived metadata record is bounded to 16 KiB; result payloads remain separate.
Queued, running and unacknowledged unknown jobs stay in the recent window. If
all 128 jobs are unresolved, the broker refuses new submissions.

Remote terminals have separate limits of eight retained sessions per worker
and 96 per broker. A terminal whose native cleanup is unverified still
counts toward both limits. Lease expiry stops new input and requests cleanup,
but only verified cleanup lets the broker release the session. If the original
worker can report cleanup, retry `dockpipe remote terminal-close --request
<reference-file>` using the original terminal reference. If proof is still
unavailable, inspect the worker host before relying on the terminal being
closed. Capacity remains held while the record is unresolved.

`remote jobs` lists the recent window. Archived jobs and evidence remain available with
`remote result --id`; exact submission retries return the original outcome, different
contents under that ID refuse, and cancel cannot requeue an archived job. Per-ID archives
and payloads accumulate intentionally to preserve execution identities; automatic deletion
is not implemented. Keep `terminal-jobs/`, `results/`, `bundles/`, and
`job-interruption-acknowledgement-*.json` together with `broker.json` for backup/recovery. Worker `deliveries/`
staging and `jobs/` journals are retained for inspection, including failed validation.
Windows workers use a compact staging directory name for long delivery IDs to
leave space for nested scripts. The journal and broker result keep the submitted ID.
Large-corpus transfer is not implemented. Once the first job is retired, broker metadata
contains a downgrade guard that older strict decoders reject. Do not roll back by restoring
a stale pre-migration `broker.json`: it can forget later acknowledged job identities.
Preserve the complete state set and use a broker version that understands archived jobs.

The same submission ID and contents returns its existing job; different contents reject. Assignments
bind a worker session, preventing another process from executing the same job. The worker persists
intent before execution and results before delivery. An interrupted execution becomes `unknown`,
never an automatic retry. Recover its journal and inspect surviving processes before proceeding.
An unknown assignment holds new work on the node. After confirming the interrupted workflow has
stopped and inspecting any effects, use the OS-authenticated broker operator session to review
the exact job and node. `remote result --id <job> --out <new-private-directory>` preserves the
available result evidence for inspection.

```sh
dockpipe remote job-interruption-inspect --id <job> --node <node>
dockpipe remote job-interruption-acknowledge --id <job> --node <node> --review-token <review-token>
```

Inspect returns the retained result digest and the review token for that assignment.
If a guest's grant ended before it delivered a result, inspect returns
`inactive_guest_without_worker_result` and an empty `result_hash`. Verify through
the guest's host that execution stopped, preserve any available worker journal,
and inspect external effects before acknowledging that outcome. Other assignments
without a result require worker journal recovery.

Acknowledgement releases the reviewed assignment hold and keeps the job
`unknown`. The broker retains the original assignment, review receipt and any
worker evidence after guest removal and job archival. A guest whose grant ended
continues to be denied access. Other unresolved assignments still hold new
work. If the acknowledgement response is lost, inspect the same job or retry the exact token.
Restart an exited worker through its existing service lifecycle after the hold is acknowledged.
The broker stores acknowledgement receipts separately from shared job metadata, so existing
operator clients can still read jobs and discover workers. Brokers without this recovery command
continue to hold the node if rolled back. Keep the current metadata and receipts together.

Cancellation is polled during execution. Explicit cancellation reports `cancelled`; a profile
timeout or lost heartbeat stops the process and reports `failure`. A heartbeat can retry transient
failures within its 20-second deadline. Authentication and protocol failures stop execution
immediately. The failure receipt includes a diagnostic category or HTTP status.

Offline polling and result delivery use backoff for transient connection errors
and HTTP 408, 429, or 5xx responses. Each offline polling cycle allows up to
five attempts. If all five fail with transient errors, the worker waits 30 seconds
and starts another cycle. This repeats until the worker reconnects or stops.
For result delivery, the worker makes at most five attempts before exiting.

Authentication, authorization, conflicting state, and malformed responses stop the worker immediately.
The result journal remains available for recovery; restarting delivery never reruns completed work. Offline workers cannot immediately acknowledge cancellation/revocation.
Native process groups are terminated. Workflows that detach services or create external resources
must keep their runtime-owned cleanup and are outside native benchmark qualification.

## Blue/green targets

Use a blue/green target to give two independently paired workers one name in
**Environments**, the shared workspace selector, and **Run on**. Choose
**Environments → Blue/green targets** and select a paired machine for each
member, or apply an [Environment YAML definition](environments.md#bluegreen-targets)
to reuse the same configuration across the app and CLI. Both workers remain
individually selectable. The group uses the exact
paired identities, so re-pairing a member requires reviewing the group again.

Fresh broker presence determines which members are online. With one online
member, new workflows use it. With two online members, choose one explicitly.
With neither online, the group is unavailable. This does not manage VMs or
change deployments. A Files or Git workspace opened through the group stays
bound to the selected worker and its folder grant. Work already submitted
keeps its worker through later changes to the group.

Apply the definition, then list groups, resolve a member for a feature
request, or preview a workflow by group name:

```bash
dockpipe environment apply --file ./prod.environment.yaml
dockpipe remote group-list
dockpipe remote group-resolve --group prod
dockpipe remote submit --group prod --id review-prod --workflow-file ./config.yml --dry-run
```

When both workers are online, add `--group-member <node>`. Use the concrete
worker fingerprint and generation from the preview with the expected bundle
digest when submitting. A changed selection is refused before a job is
created. Each worker still checks its existing workflow delivery permission
before downloading or running the bundle.

## Resolver contract

A normal resolver profile declares `DOCKPIPE_REMOTE_EDGE_SETUP=assets/scripts/setup.sh`. Core locates
it through existing package/store helpers. The relative script runs through Bash with `--state`,
`--output`, `--hostname`, and `--origin`. `DOCKPIPE_BIN` identifies the caller and
`DOCKPIPE_RESOLVER_PROFILE` identifies the selected profile. Additional provider defaults belong in
the resolver. Hostname may be empty for providers that assign endpoints; Cloudflare requires one.

The script publishes private JSON with `schema: dockpipe.remote/v1`, `endpoint`, absolute
`executable`, and `arguments`. Endpoints require HTTPS off numeric loopback. Credentials must be
private file references, never literal tokens in argv. Core supervises the declared process with a
small ordinary environment and verifies public readiness. Ngrok/AWS/Azure are future adapters, not
implemented providers. Cloud-machine provisioning remains runtime-owned work.

### Provider discovery and connection details

`dockpipe catalog list --format json` preserves the `resolvers` name array and adds
`resolver_details`: name, title, version, description, capability and `remote_setup`.
The details describe the profile selected by normal resolver lookup, including project
precedence. Profile values, scripts and credentials are excluded. `remote_setup` is
`local` for an edge setup hook or `hosted` for the hosted contract below. Conflicting
hooks and incompatible capabilities are not offered in the app's provider selector.
Legacy edge profiles without a capability remain supported.

`dockpipe remote info` returns a safe configuration summary: optional `broker` with
mode, endpoint and recorded resolver metadata; optional `worker` with endpoint and node.
It performs no network probe and does not claim the broker or worker is online.
Older local setups show no resolver metadata until setup records it. Core never guesses
from a hostname. A local metadata snapshot is bound to the edge configuration digest;
changing the edge invalidates the displayed provider instead of leaving a stale label.

The Dockpipe app shows the configured provider and address independently of the provider
selected for a new setup. Setup uses the current workspace's resolver catalog and passes
`--workdir` to the CLI. Provider selection itself performs no setup or account mutation.

### Hosted broker contract

A hosted provider is a resolver package with `capability: remote.broker` and
`DOCKPIPE_REMOTE_BROKER_SETUP=assets/scripts/login.sh`. It must not also declare an edge
setup hook. The package owns browser authentication, account selection, credential
renewal and any provider dependencies. The user does not supply a hostname. The current
app hands authentication to a terminal; a fully integrated Dockpipe Cloud account
sign-in experience is future work, not an available provider.

Core runs the relative, non-symlinked Bash script with `--state <private-provider-dir>`
and `--output <private-staging-file>`, plus the same `DOCKPIPE_BIN` and
`DOCKPIPE_RESOLVER_PROFILE` environment as edge setup. The script must write private
JSON (owner-only file permissions, at most 16 KiB) with `schema: dockpipe.remote/v1`,
`endpoint` (HTTPS origin), and `token` (32–8192 visible ASCII bytes, no whitespace). Do not put tokens
in arguments or terminal output. Provider packages are trusted executable code and must
protect authentication material themselves.

The endpoint must implement the existing broker protocol and authenticate the operator
credential. Core validates the result, checks authenticated `/v1/health`, then atomically
adopts the connection in private `connection.json`. Failed or cancelled login leaves
existing connection credentials unchanged. Operator commands use this hosted endpoint;
local administration continues to use loopback. Workers retain explicit consent and
outbound connections. Hosted setup never initializes or starts a local broker or tunnel.

Setup can reauthenticate the same provider and endpoint. Replacing a configured provider,
changing its endpoint or mixing hosted/local broker state is rejected; use a separate
`--state` directory. Automatic provider migration, account logout/revocation, background
token renewal and multi-connection selection in the app are not implemented.
A future Dockpipe-managed provider must implement these identity/service requirements;
this contract alone does not supply a hosted service or multi-tenant authorization.

## Verification

```bash
# From the Dockpipe runtime checkout:
go test -race ./src/lib/infrastructure/remote ./src/lib/application/internal/remotecmd
# From the external package checkout, with its pinned Dockpipe SDK:
python3 "$PACKAGE_REPOSITORY/packages/remote/tests/smoke.py" "$DOCKPIPE_BIN"
python3 "$PACKAGE_REPOSITORY/packages/remote/tests/delivery_smoke.py" "$DOCKPIPE_BIN"
```

The smokes use real CLI broker/worker processes and native workflows on loopback. The delivery
smoke removes the original sender paths before starting an empty worker, executes a workflow
with assets, an extra input and a package dependency, and retrieves logs/results. It also checks
preview, pairing retries/authority changes, and submission identity. Neither smoke contacts
Cloudflare, installs services, or runs a production workload. Resolver tests use fake provider commands and
exercise the desktop environment passed to the browser launcher.

References: [Cloudflare login/setup](https://developers.cloudflare.com/tunnel/features/locally-managed-tunnels/create-local-tunnel/),
[account and tunnel permissions](https://developers.cloudflare.com/tunnel/features/locally-managed-tunnels/tunnel-permissions/).


### Binding a preview to submission

`remote submit --expected-digest <bundle_hash>` requires the exact bundle digest
returned by `--dry-run`. A changed snapshot fails before contacting the broker.
The Dockpipe app uses this to keep the file review and actual delivery consistent.

Removing machine access retains its record. Pairing again with the same name requires a
fresh worker credential and a newly approved verification code. An explicit `remote pair`
rotates a saved revoked credential; the background worker never re-enrolls itself. Old
credentials remain unable to authenticate after replacement.

## Optional machine monitoring

Updated workers can opt into sharing system/process or Docker inventory snapshots
with their existing broker using `dockpipe remote monitoring --system --docker`.
Use the worker's existing `--state` directory; `--disable` revokes both categories.
The running worker reloads this opt-in without restarting. Feature grants alone
do not enable monitoring. macOS workers provide native whole-system counters and
process metadata; per-process CPU and resident memory remain unavailable.
This does not change pairing or workflow-delivery permission. Updated operators
can select that machine in **Executions → System** or **Containers**, or run
`dockpipe remote observe --node <name>`. Remote Docker is read-only inventory and
topology. See [Execution Explorer and telemetry](execution-observability.md#overall-resources-and-remote-machines)
for platform support, freshness, privacy and resource limits.
