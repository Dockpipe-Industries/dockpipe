# CLI and GUI Environments

The CLI is the entry point for creating an environment, generating editable
YAML and applying an existing definition. The GUI consumes the same scoped
definition and inventory. Personal definitions use Dockpipe's user data root.
Users select a project path explicitly for shareable YAML. Disks, caches,
credentials and pairing keys stay in their owning runtime or host state.
Project mounts and sync require an explicit choice. Files targets the selected
environment's filesystem and stays independent of the definition location.

## Dockpipe networks

Environments shows the current Dockpipe network in its toolbar. A computer
joins a network from its own Dockpipe client. Network operators approve join
requests and grant access to other computers and features through the broker.
The Network menu also opens the access-policy editor. Creating a network and
opening enrollment are advanced network actions. Add Environment creates a VM,
creates a container, or imports environment YAML.

A network needs its own YAML definition for its name, connection endpoint,
and an optional provider or broker configuration reference. The definition
is separate from environment YAML and can reference the access policy for
that network. Keep pairing credentials, private keys, and active connection
state in the private store. Applying a definition should preserve an existing
pairing when the broker identity matches, and require enrollment approval
when joining a different broker. The current toolbar reads the existing CLI
connection state. Network YAML loading and switching between saved networks
remain to be implemented together with independent per-network state.

### Broker-managed network configuration

The broker already persists and enforces the active access rules, group
membership, and group links. The editor's YAML is currently a local draft.
Extend the network configuration so authorized network administrators can
open and edit the current configuration from any approved computer. Store
reviewed network configuration and its revision history on the broker, with
YAML import and export for portable copies and offline editing.

Bind a proposed change to the network identity and the revision it was
created from. Show the diff before activation and reject a stale revision
with a prompt to reload. Keep changes and rollbacks in the same reviewed
activation flow. Include active configuration and revision history in
broker backup and restore. Keep enrollment tokens and private keys in their
existing credential stores.

### Hosted broker storage

Keep the local file store as the default for self-hosted networks. Add
PostgreSQL as an optional broker state backend for deployments that need a
managed database. Use one state backend per broker. Cover schema upgrades,
transactional policy changes, tested backups, point-in-time recovery, and
restore verification. Give the built-in issuer's signing key its own
secret-store backup and recovery path.

Make storage and sign-in independent configuration choices. A broker using
managed PostgreSQL can offer its built-in issuer or connect to an external
OIDC provider. That provider owns authentication, while the broker owns
network membership, machine access policy, and session revocation.

Before offering Dockpipe Cloud sign-in in a shipped staging app, deploy the
Cloud issuer's discovery, authorization, token, and key endpoints to staging.
Register a test client with the exact HTTPS callback for the qualification
broker, then exercise sign-in and broker-side privilege checks with a staging
account.

### Native sign-in and private network trust

Keep sign-in anchored to the app window. Use the operating system's external
web authentication session where it supports the broker's callback contract.
Keep a browser handoff for other platforms. The broker owns callback
validation and session issuance, including when sign-in opens over the app.
Keep the identity provider page in an external user agent so its password,
MFA, and browser session stay outside the Dockpipe process.
For the built-in issuer, qualify completing Dockpipe app sign-in from the
native security-key dialog alone, while keeping the standards-based browser
flow available to other registered clients.
The desktop now renders the built-in broker's confirmation in a dedicated
same-origin browser modal after the hardware-key prompt. External provider
login pages continue through the system browser.

Self-hosted networks can enroll machines by verifying their identities
directly. A private HTTPS endpoint also needs browser and client TLS trust.
Guide operators through verifying a private CA or broker certificate as a
separate step when a public certificate is unavailable. Pairing approval and
certificate trust must each be explicit before opening sign-in.
Prefer a stable broker hostname for the issuer and callback. Preserve the
broker's registered issuer identity when changing an HTTPS deployment.

### Tenant networks on hosted Dockpipe

Give each hosted tenant an isolated Dockpipe network within the managed
service. Show that boundary in the Environments canvas, with the tenant's
machines, blue/green targets, and access groups inside it.

Bind each enrollment, user session, access policy, approval, and remote
request to the tenant network at the broker. Tenant members and admins can
discover only their own tenant's inventory. Apply access-group rules and
feature and folder grants inside that boundary. Check isolation for direct
machine IDs, group resolution, queued workflows, and retained sessions
through the app, CLI, and broker API.

The managed service can share an issuer and storage infrastructure across
tenants. Keep tenant ownership explicit in the data model and authorization
checks. A tenant network is a logical Dockpipe boundary. A hosting provider
can attach it to a dedicated infrastructure VPC where a deployment needs
that additional network isolation.

### User sign-in and network administration

Dockpipe sign-in identifies the person. Each broker resolves that person's
membership and role for the selected network. Keep user membership separate
from machine enrollment so an approved computer can host work independently
of who signs in to manage it. Dockpipe Cloud sign-in can supply the user
identity for a Cloud network. A self-hosted network can use its configured
identity provider.

Security-key sign-in needs a user credential registration separate from the
broker owner's existing machine-pairing approval keys. A native FIDO2
assertion should prove possession and user verification for the correct
network and a fresh challenge. A managed broker can use OpenID Connect,
starting with Dockpipe Cloud. Resolve users by the verified issuer and
subject, and take their role from the broker's membership record. Bind the
resulting session to the network and recheck membership on privileged
requests so removing a role takes effect for existing sessions.

Qualify this contract in Dockpipe before carrying it into Pipe Net Protocol.
Keep the user identity, network membership and machine enrollment records
distinct so another implementation can enforce the same rules. Record
interoperability cases for an owner grant, an admin policy update, a denied
member request, and revocation of an active admin session.

Start with three network roles:

- **Owner** manages administrators and network recovery.
- **Admin** sees the full network inventory, including isolated groups and
  offline machines. Admins approve enrollment, assign groups, configure
  machine access and supported settings, and review and apply policy changes.
- **Member** discovers the environments and features the broker permits.

Show each signed-in user's role in the Environments Network menu. For admins,
selecting a machine opens its network settings, group membership and access
matrix. Enforce those administrative permissions at the broker for both GUI
and CLI operations. Audit configuration changes with the user identity,
network, affected machines and configuration revision.

Network administration governs Dockpipe configuration. Opening a terminal,
reading files, controlling a desktop or running a workflow still requires
the relevant feature and scope grants. Settings that require local operating
system permission or elevation retain the machine's consent flow.

First milestone: the existing owner can grant a user the Admin role, and
that user can sign in from a second approved computer, see the full network,
and apply a reviewed change to one machine's access. Verify that a Member
sees only entitled environments and the broker denies the same change from
that Member in both the app and CLI.

The first native sign-in slice binds separately paired clients to a named
Admin and accepts an existing broker-trusted hardware key for that account.
Each client continues to use the access matrix for its machine. Removal
requires a fresh security-key assertion and revokes every session for that
account. The owner can manage the memberships and bindings from the CLI,
and the desktop sign-in flow can prompt for the key. Separate user credential
registration, hosted identity onboarding, administrative policy editing and the
Environments role controls remain part of the broader milestone.

Add per-user host approval visibility and permissions across desktop
and mobile. A signed-in user should only see, request or approve operations
granted to that account. Keep the signed decision separate from host
authorization. The destination must validate the exact action through its
native mechanism, such as Linux PAM or macOS Authorization Services, before
executing it.

#### Enroll a trusted device for an existing network account

From a signed-in desktop, the account owner starts **Add my phone**. The
broker issues a short-lived, single-use invitation for that account and
network. After scanning it, the receiving device generates its own
non-exportable key and proves possession. The desktop then asks the owner
to approve that exact public key with their registered security key. The
broker activates the binding only after this approval.

Use the same named membership and broker grants on desktop and mobile.
The enrolled phone can use Face ID or Android biometrics to authorize a
sign-in challenge or a specific approval. An enrolled desktop can use its
native authentication path, such as PAM on Linux. The broker checks the
account, device, operation and current grants before accepting the signed
response. For host actions, the destination OS independently authorizes
the exact operation. Keep fresh security-key approval for trusted-device
enrollment and privileged network policy changes.

A previously paired device can request a routine sign-in approval from
another device enrolled to the same account. Bind that approval to the
requesting device, network, account and one short-lived sign-in challenge.
Issue only the requesting device's current grants. A device that loses its
account binding must fail closed instead of falling back to unnamed access.

Verify that one account can use multiple enrolled devices, removing one
cuts off its sessions and pending approvals, and removing the account
cuts off every device. Verify that an expired or reused invitation,
replayed approval or changed request fails before the host executes it.
Use permissions from the broker to surface available remote features in
the shared app. The preview test invitation is a separate test contract.

### OpenID Connect provider integration

The broker discovers a configured provider and verifies its authorization-code
callback. The enrolled client redeems the result once through a signed broker
request. The broker issues the existing revocable scoped session for the
matching issuer and subject. **Environments → Network → Sign in to network**
uses the same flow as the CLI. The app shows the scoped broker endpoint and
the signed-in account. The account bound to the enrolled client determines the
issuer. See [broker configuration and sign-in](../../../runtime/remote-nodes.md#sign-in-through-an-openid-connect-provider).

Plan one standards-based OpenID Connect connector for self-hosted and managed
brokers. A network owner configures a trusted issuer, registers the broker's
redirect URI with the provider and supplies the client registration. Use
[OpenID Connect Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html)
to load endpoints and signing keys. Use Authorization Code with S256 PKCE;
verify the issuer, audience, signature, expiry and transaction nonce before
accepting an identity. Provider-specific onboarding can supply presets for
configuration while using the same connector.

Resolve each verified issuer and subject to the existing network membership.
The broker owns its roles, device bindings, session revocation and fresh
security-key checks for privileged changes. Provider group claims may feed an
explicit network mapping. An email address supplies display and contact
information. It does not link accounts or grant network privileges.
Use the broker's revocation path for account removal. Where supported, use
[OIDC Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html)
for upstream session logout and [SCIM](https://www.rfc-editor.org/rfc/rfc7644)
for upstream account provisioning and removal.

Keep the connector outside the host authorization and machine pairing
contracts. Qualify the first connector with two independent providers using
the same issuer configuration contract.

### Built-in OpenID Connect provider

The broker can host one built-in issuer alongside a configured external
provider. Both use explicit issuer-and-subject membership bindings, the same
machine grants, and revocable broker sessions. The built-in issuer exposes
HTTPS discovery, signing keys, authorization and token endpoints for one
registered Dockpipe client. It uses Authorization Code with S256 PKCE,
distinct callback routing, an exact redirect URI, and short-lived, single-use
codes. The signing key persists across restarts.

Built-in sign-in uses a native security-key assertion from the enrolled
client before the browser can authorize the OIDC request. Existing registered
keys keep their native relying-party identity. Privileged membership
changes use a separate fresh assertion through either sign-in method.
See [broker configuration](../../../runtime/remote-nodes.md#sign-in-with-the-brokers-built-in-openid-connect-issuer).

The isolated same-broker test covers both issuers, cross-client and
cross-callback rejection, replay, membership revocation, and fresh
security-key approval. Qualify live providers, signing-key rotation and
client registration separately. Standalone browser authentication using
credentials registered to the issuer's WebAuthn relying party remains future work.

### Network access groups

Add access-group boundaries to the existing Environments Canvas and its
inspector. Preserve the current navigation, machine cards, and environment
creation and connection flows.

An access group isolates a set of paired machine identities within one Dockpipe
network. Group definitions and membership currently live in the broker access
policy YAML. A future network definition can reference that policy. Keep the
access matrix for directional feature and folder grants. Membership supplies
the boundary. Each action still needs its existing access grant. Machines in
an isolated group cannot discover or access machines outside it unless the
operator explicitly grants that cross-group direction. The broker applies the
same rule to discovery, workflow submission, and session creation. Recheck
active leases when the policy changes and close sessions that lose access.

Canvas should show each visible access group as a named boundary containing
its machine cards. Label the boundary at its top edge and keep machine status
and permitted links visible inside it. Selecting the boundary should show its
members and allowed cross-group access in the inspector while keeping the
surrounding topology visible. Show a cross-group link only when it represents
an approved direction and the viewer can see both ends. Rearranging a card on
the canvas should leave its membership intact. A membership change should use the
same policy preview and apply flow as an access-matrix edit. Keep each VM
linked to its owning host. Only show memberships, machines, and links the
viewer is permitted to see. A blue/green target is a separate placement
mechanism. Apply the same authorization to the concrete member it resolves
to before exposing or using that member. Creating a VM on a remote host
requires a grant on the host. The VM receives a distinct identity and only
the explicitly approved membership and grants when it joins.

This boundary governs Dockpipe traffic through the broker. IP-level isolation
requires firewall or network-provider policy, including for arbitrary network
access from a permitted terminal or workflow running on a machine.

The canvas and list must select the same environment and show the same status
and actions. The canvas should show physical host to VM to container, and
physical host directly to container. VM lifecycle operations belong to the
host that runs the VM. Reuse the owner package's VM workflows and runtime
receipts, and Dockpipe's Docker and remote capability contracts. Preserve an
offline entry only when the product has an admitted identity or lifecycle
record for it. Capability actions require the selected runtime, platform,
identity and grants. Supported actions include Terminal, Files, logs, workflows,
Browser, and Remote Desktop on supported graphical sessions.

The target model applies across feature pages. Bare metal and VM guests are
hosts with the full host feature set where their platform, runtime and grants
allow it. A container is its own work target for Terminal, Files, Git, Browser,
workflows and resource monitoring. Containers and Remote Desktop are host
features. Attachment to an owning host is a topology and lifecycle relationship.
Authorized clients can use a paired guest from anywhere its identity and grants
allow. A host's grants do not imply its guest's grants.

Remote host Terminal uses the worker account's shell and starts in its granted
home or selected workspace. The paired worker owns its consent and shell
configuration. The desktop setup can grant a home Terminal while pairing or
enable it for an already paired worker. Source-level broker and real Unix PTY
checks cover multiple granted roots. The Windows host path uses the bundled
native ConPTY provider. A physical Windows fixture verified provider input,
output, resize and cleanup. A signed Windows 11 test MSI installed the full
desktop app and its native Terminal helper. Mouse and keyboard input in the
installed app ran a real local shell command. A signed Windows 11 upgrade
also verified the installed background worker with no visible console.
The Linux desktop app opened its paired Home Terminal and received real
PowerShell output after the worker restarted.

Use the existing host-authorized guest enrollment contract. The paired host
must have explicit provisioning and delegation authority. The guest produces
its own identity and receives only the allowed grants. Reboot retains that
identity. Recreating the guest requires a new identity. Preserve existing
pairings and the ordinary physical pairing path. The [guest enrollment contract](../../../runtime/remote-nodes.md#enroll-guest-workflow-workers-through-their-host)
supports an explicit single `persistent_node` for workflow delivery and locally
enabled monitoring. Provisioning still needs to install the guest service and
verify reconnect after login and replacement on recreation. Extend tested
delegation where needed for guest tools rather than inferring authority from
topology or from a host's ordinary workflow grant.

The managed VM create and start paths currently track the VM instance and
resolver run. They do not call guest enrollment. The Linux qualification
harness exercises the temporary workflow grant separately. A persistent VM
still needs its own pairing, including a Windows VM with the boot worker.

Wire persistent enrollment into first boot through the owning VM provider.
Use the verified guest transport to prepare the guest's key and return its
signed claim to the paired host. The broker should bind the enrollment to
that host, the managed instance, and the explicitly approved guest access.
Keep the same identity on retries and reboots, require a fresh key on
recreation, and leave Windows desktop sharing subject to the active guest
session and its consent. Keep the short-lived workflow grant available for
disposable qualification guests.

An optional storage configuration reference selects an installed resolver
capability. The first storage source is R2 through the existing verified
content-addressed image cache. Verify or reuse the immutable base before
creating a local writable overlay on the VM host. Keep credentials in scoped
references. The public checkout may contain logical profile names. Resolve
the private endpoint, bucket, object or snapshot locator, and authorization
from 1Password through the existing resolver facilities on the executing host.
Keep resolved values and private references out of the public repository,
exported definitions, logs and qualification receipts. Snapshot uploads are
explicit and follow the image license and authorization for the selected
snapshot. Live cloud block storage is a
separate resolver capability. The qualification harness should use the same
environment and resolver contract after the product path is verified.

The initial CLI definition path generates, saves, reads, and applies personal
and explicit project YAML through normal workflow resolution. A local fixture
verified both paths and strict validation. The same `environment apply` entry
point ran the qualification image boot workflow against the pinned public
Ubuntu 24.04 base. The offline guest wrote to its fresh overlay, shut down,
and left the base SHA-256 unchanged. The storage resolver is a self-contained
Go executable in the owning resolver package. Offline tests verified signed
GETs, size and digest checks, cold restore, warm reuse, and concurrent cache
publication with synthetic objects. The rebuilt CLI invoked the packaged
executable and QEMU wrote to a separate overlay while the base digest stayed
unchanged. The resolver currently needs POSIX cache ownership and link
protections. Live 1Password-backed R2 and the qualification harness migration
remain open.

The shared definitions command emits saved personal and explicitly selected
project definitions for both GUI views. The Qt build and focused page and
navigation tests passed, including selection across views and opening the
selected YAML. Native topology, remote host provisioning and enrollment, and
installed GUI proof remain open.

Kubernetes pod environments are deferred. CLI and YAML requests for a pod kind
return an unsupported error, and Canvas and List omit those definitions.

First apply assigns a private VM instance ID to the saved definition. The
QEMU package uses that ID for a fresh durable cohort and retains a writable
overlay for a verified managed image. Tests covered two definitions with the
same base, a repeated apply, concurrent creation, a wrong backing path, and
QEMU's write lock. The VM provider carries the instance ID in its lifecycle
and inventory records. The ID correlates an observed VM with its definition.
Remote authority still requires its own delegated grant.

For local testing, the CLI and GUI now use the same apply path and runtime
status. VM process observations are pinned to the provider's recorded
workspace and run. Local Docker definitions support a direct YAML container
configuration or a workflow that explicitly labels the container with the
instance ID. The Add Container form saves the direct configuration and can
start it immediately. The CLI expands its container presets into the same YAML.
A Linux desktop preview created an Ubuntu container and observed it running.
Local CLI validation verified container reuse, restart, restricted settings,
loopback port binding, and a persistent Docker volume. Remote placement,
guest Docker, and installed platform coverage remain open.
The native Docker apply path now binds the environment name, instance ID,
settings and selected host to the invocation authority before looking up
Docker. Focused tests cover remote authority denial and binding changes when
the settings change. The paired-worker dispatch and its provisioning grant
remain open.

Direct VM definitions declare the OS, CPUs, RAM, new disk size, and optional
installer ISO. The GUI saves the same YAML that CLI presets generate. Apply
uses the installed VM resolver and a persistent disk in the local instance
state directory. A Linux QEMU fixture verified the selected CPU and RAM values
and exact new disk capacity. Full OS installation and platform parity remain
separate qualification requirements.

The original Environments backlog record was not recovered. The user-confirmed
requirements above are the working contract.

Author new qualification policy and assertions in the source-owned PipeLang
product harness. Use native adapters for platform effects and preserve the
existing product registry, assertion identities and receipt checks when moving
an active qualification driver. Keep new Environments checks out of the legacy
Python drivers.

Installed acceptance requires creating a VM through the CLI on an authorized
remote host, matching its identity in both GUI views, using an admitted guest
feature, and observing guest offline while the host remains reachable. Verify
Docker on a physical host and inside a VM where supported. Verify R2 base
selection and reuse, an unchanged base, and a writable local overlay through the
same product path. Keep the existing platform qualification scope and order.

## Existing Compose projects

[Epic #519](https://github.com/Dockpipe-Industries/dockpipe/issues/519) tracks
definitions and ownership (#520), selective lifecycle (#521), paired placement
and binding approvals (#522), and shared views and qualification (#523).
See [Compose environments](../../../runtime/compose-environments.md).
Keep open through installed peer and GUI qualification.
