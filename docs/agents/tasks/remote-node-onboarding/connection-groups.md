# Blue and green connection groups

## Operator workflow

Pair blue and green as separate workers. Each member keeps its own identity,
enrollment, and grants. Offer a connection group named `prod` as one selectable
target in **Environments** and **Run on**. Show which member is live and keep
both members individually selectable for maintenance. Selecting the group
confers only the selected member's existing grants.

Show the group name in the shared machine selector used by Files, Git,
and the other workspace views. Resolve a concrete member and its folder
grant when the operator opens a workspace. A file, Git review, or terminal
session stays on that member until the operator changes its context.

Define the name and the two exact enrolled identities in
[Environment YAML](../../../runtime/environments.md#bluegreen-targets).
Applying the file uses the broker validation shared by `remote group-save`.
The same group name is usable in the app, CLI, and workflow steps that invoke
the CLI. Each member keeps its existing pairing and permissions.

Dockpipe owns the group, worker selection, and job and session routing.
VM creation, power state, deployment, infrastructure changes, and
production traffic routing stay with their existing owners. A managed
environment can supply deployment status through the same provider
boundary. Grouping existing VMs works independently of that integration.

External provisioning tools can create VMs from images with Dockpipe
preinstalled. The image contains the binaries and any approved service setup. Each VM
enrolls separately after provisioning, with its own identity and grants.
Keep pairing credentials and worker identities out of the image. Dockpipe
can run work on the paired VMs without permission to provision, reboot,
replace, or reroute them.

## Online member and admission

Environment YAML groups use fresh authenticated worker presence. When exactly
one member is reachable, it receives new work. When both are reachable, ask
the operator to choose. With neither reachable, stop with an unavailable
message. A worker becoming reachable does not change the identity of active
jobs or open sessions.

## Optional deployment-status integration

For a production group that follows live traffic, read the active slot
through a provider-specific reader outside Dockpipe core. Both workers can
remain online for maintenance, so worker presence alone cannot identify
the live slot. An unavailable active worker leaves the group unavailable.
For Dockpipe Cloud, the reviewed cutover changes the DigitalOcean
production load balancer's sole attached backend. Read actual load-balancer
membership and map its stable member ID to the configured slots. The
`production_active_slot` Terraform input is desired state. Cloudflare DNS
points at the load balancer, and a healthy preview endpoint only proves
candidate readiness. Neither establishes which slot is serving production.

The reader returns an authoritative active slot, a deployment revision that
changes on cutover and rollback, and freshness evidence. If the provider
cannot establish an unambiguous active member, current revision, and freshness,
show the group as unavailable and block group actions. Preserve access to
individually selected members, subject to each worker's own policy.

A preview captures the group, provider revision, and concrete worker identity
and generation. Before admitting the action, revalidate the captured revision
and worker through the same trusted authority. Detect blue → green → blue
between preview and submit. If the provider cannot fence admission against a
concurrent cutover, reject the group action and explain why. A running job or
open session keeps its captured worker for its entire lifetime. If that worker
becomes unreachable, normal job and session recovery applies.

## Isolated proof

Use an isolated broker, a test deployment reader, and two separately enrolled
test workers with distinct grants. For an online-only group, check both
single-member cases, both members online, and neither online. For a group
following production traffic, record all five cases below.

1. With blue live, submit and open a session through `prod`. Verify the
   resolved worker, signature, and permissions.
2. Switch to green. New group actions must reach green and the blue job
   and session must stay on blue.
3. Roll back to blue. New group actions must reach blue while open green
   work stays on green.
4. Select each member directly for maintenance in both states. Verify that
   neither acquires the other member's grants.
5. Reject missing, ambiguous, stale, and unreachable routing reads and any
   revision or worker identity change after preview. Verify that no rejected
   action is admitted or replayed on the other member.

## Live preparation

The reported checksum-verified 0.6.41 staging CLI is installed on staging and
production-green. Both websites returned HTTP 200 after installation.
Production-blue still requires trusted SSH host-key verification. Neither new
worker is enrolled, and the temporary pairing window is closed.

Staging's attempt failed when the worker inherited the admin account's working
directory. Use an explicit worker-owned working directory when reviewing the
next attempt. Automatic approval review blocked the production-green pairing
command over its proposed workflow-execution access. Before any live
enrollment, obtain explicit approval for the production worker account and its
grants and coordinate hardware-key approval with the operator. Keep production
routing and grants outside the isolated qualification.
