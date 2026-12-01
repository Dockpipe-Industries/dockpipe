# Bidirectional remote testing

Use one broker. Provision Dockpipe on Windows, enroll the Windows machine as
a worker, and grant its client an independent operator session for the test.
Enroll a second machine as a separate worker on the same broker. Worker
credentials only receive work for their own enrollment. An authorized client
sees and can use only its allowed environments. The broker enforces that
policy for inventory and actions. Connecting to a network can pair the
computer for outbound access without enabling a worker service. Incoming
workflow execution is an explicit choice in pairing.

## Broker access matrix

Give operators an access matrix for each source machine or client identity
and each destination environment. Access is directional. An incoming grant
and an outgoing grant are independent, even when both clients are on enrolled
workers using the same broker. Bind source and destination to their
authenticated identities and make undeclared access default to denied.

| Feature | Scopes to expose in the matrix |
| --- | --- |
| Discovery | Visibility of the destination and its allowed capabilities |
| Remote Desktop | View, control, and separately approved administrative input where supported |
| Files | Read and write per shared folder |
| Git | Repository or folder scope, with read and mutation controls |
| Containers | Inventory and logs, lifecycle actions, and exec by allowed workload scope |
| Workflows | Allowed workflow or execution profile, working roots, and separate log and artifact visibility |
| Terminal | Shell access under individually granted roots |
| Browser/network | Allowed services or network scopes under the destination's network grant |
| Monitoring | Visibility of system and container telemetry |

[Environment YAML access policies](../../../runtime/environments.md#broker-access-policies)
now cover app sign-in, Files, Git, container inventory/control, workflow
admission, Dockpipe desktop view/control, terminal, browser connections, and
monitoring. Host terminal roots choose the starting folder. Enforce any shell
filesystem boundary with a dedicated OS account or container. The broker
filters discovery, checks policy before queueing and assigning workflows, and
rechecks current grants on session leases.

Windows administrator input is a separate directional `desktop.administrator-input`
grant. The Environments access matrix creates and edits YAML rules for each
source and destination, including folder, container, browser and workflow scopes.
Saving the file leaves broker permissions pending until preview and apply.
The viewer selects administrator control explicitly and the destination must
approve each session. Policy revocation retires the administrator relay and its
consent even when ordinary desktop control remains granted. The signed broker
regression covers this path with an isolated consent fixture. The native
Windows approval prompt still needs an installed-system test.

The declarative access section covers the identities and scopes of this policy. It expresses source and destination identity references,
capabilities, operations, and named folder or service grants, with no
credentials. Give the broker an authorized policy preview and apply path
that shows additions and revocations. Only an operator with policy-management
authority can apply that section. Preserve the destination worker's own
grant decisions. Effective access is the intersection of the broker policy
and the worker's grants. Keep policy separate from group membership so a
blue/green selection cannot widen access to either member.

In the app, show only permitted destinations, features, actions, and
folders. If access changes while a view is open, disable the affected
controls and explain what changed. Filter broker inventory, discovery,
and group members before sending them to a client.

Keep policy enforcement on both sides of the session. The broker admits
and revokes sessions and rejects direct requests that bypass the picker.
The destination worker enforces feature and folder grants on each
operation, including canonical path checks against traversal and links.
On revocation or a session policy violation, close the affected session at
the broker and worker, including when its data travels directly between
endpoints. The broker can act on session state and authenticated enforcement
events without inspecting file or desktop traffic. Audit changes and denials
with the actor, destination, capability, and scope.

## Acceptance

On November 25, 2026, the installed Windows 0.6.41 worker completed a
PowerShell smoke workflow and returned the expected output with exit code 0.
The scheduled worker was temporarily disabled during the foreground test.
This verifies inbound workflow delivery in the signed-in session. Boot-time
startup, outbound actions from Windows, and interactive grants still need
installed-platform verification. A separate PipeLang job reached the worker
and failed because its LLDB dependency was unavailable.

The Win11 worker also ran the isolated native broker regressions. Two signed
test workers received work in both directions through one loopback broker,
with one execution per job. An environment YAML fixture granted a read to
one named folder while hiding a sibling folder that the worker advertised.
The broker refused writes, ungranted profiles, and ungranted roots before
queue admission, revoked scoped leases, and refused to assign a queued job
after policy removal. The native file worker and exclusive startup lock
fixtures passed. Linux race tests passed for the same authorization and
bidirectional worker paths.

The scoped CLI delivery regression also passed on Linux and under the
installed Win11 worker. Using a temporary loopback broker and a hardware-key
fixture, it paired an outbound client, saved a broker-issued session, and
submitted through the `remote submit` command. The broker admitted the
reviewed worker and folder, refused an advertised sibling folder before
queueing, and withheld the queued job from the worker after grant removal.
The fixture also checked that submission requires scoped sign-in. The
installed cross-machine workflow and boot-service tests are still required.

The current broker catalog showed two live workers for the native check.
Windows returned its installed 0.6.41 version through a delivered workflow.
The macOS worker refused the probe under its existing configuration, which
disallows delivered workflows. Use a test worker with an approved execution
profile or delivery grant for the second endpoint.

1. From a controlling machine, deliver a small test workflow to Windows.
   Verify the Windows installation, worker identity and returned result.
2. From that installed Windows client, select the second machine and deliver
   a workflow. Verify that the submission originated on Windows and the
   second worker signed the result.
3. From the Windows client, open and close an authorized interactive session
   on the second machine. Record the target identity and session cleanup.
4. With a scoped operator account, verify that a disallowed environment is
   absent from the picker and denied if addressed directly.
5. Grant one direction and verify the reverse direction stays denied until
   independently approved. Repeat with a read-only folder grant, a sibling
   folder, and direct requests for ungranted features such as desktop control
   or container exec. Deny an ungranted workflow before it is queued or
   materialized, and recheck workflow and root permissions before a queued
   job starts. For terminal access, verify OS isolation or permissions
   contain the shell to its authorized scope. A starting directory alone
   does not enforce a folder restriction. Revoke a grant and verify new requests are denied and
   the affected active session loses access under its revocation contract.

Use isolated test workers and scoped grants. This proves the inbound worker
and outbound client paths on Windows. The
[blue/green target](connection-groups.md) proof separately covers routing new
actions and keeping running jobs pinned.
