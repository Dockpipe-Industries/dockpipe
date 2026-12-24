# Existing Compose projects

An environment can follow an existing Linux Compose project in **Environments**
on Canvas and List. Start with one running or stopped project. Use the exact
project name and repeat `--compose-file` in the original order, with canonical
absolute paths on the Docker host.

```bash
dockpipe environment generate --personal --name Demo --kind compose \
  --project demo --compose-file /srv/demo/compose.yaml
dockpipe environment status --name Demo
dockpipe environment definitions --observe
```

Use `--file ./demo.yaml` instead of `--personal` to save a selected definition.
Paths and worker identities are deployment-specific. Keep personal definitions
private. To select a paired worker, also pass `--node` and `--fingerprint` from
its paired identity when generating the operator's definition. Both peers need
Compose inventory support. A refreshed inventory uses the worker's current
generation and existing container read permission. A limited inventory that
omits topology cannot verify membership. Missing or stale identity, unverified
files, conflicting ownership and incomplete inventory disable control. The
definition remains available when offline. There is no local fallback.

Discovery reads Compose labels without changing ownership. Labels are a
matching aid on a trusted daemon. They do not prove provenance. The project
state is running if any service runs. Inspect individual replicas and health
before acting. Select a service in either view for controls, or use the full
container ID from status.

[View the two-service example on Canvas](images/compose-canvas.png) or [inspect a service in List](images/compose-list.png).

```bash
dockpipe environment stop --name Demo --container-id "$ID"
dockpipe environment start --name Demo --container-id "$ID"
dockpipe environment restart --name Demo --container-id "$ID"
```

These actions recheck membership and target only that ID. Worker controls
require a separate container control grant. Grants for an old container ID do
not transfer to a replacement.

## Review one service on its Linux host

Use a trusted local project with locally available images and exactly one
existing container for the selected service. On Canvas or List, select the
service and choose **Manage service → Review service update**. Check the
project, ordered paths, service, current ID and selected binding names before
choosing **Update service**. The GUI pins the selected ID with
`--container-id`. A stale selection requires another refresh.
It can run arbitrary code with Docker privileges. Review the files, image,
mounts, interpolation, provider and any referenced resources before approval.
Only use projects whose inputs you control. Keep configuration stable during
execution. The review covers the ordered top-level files, definition, service,
and selected provider references and hooks. It does not freeze transitive
includes, image tags, bind mounts or other external inputs.

```bash
dockpipe environment reconcile --name Demo --service web
dockpipe environment reconcile --name Demo --service web --approve "$DIGEST"
```

The first command prints the scope, current ID and approval digest. Approval
follows the logical service across normal replacements. Dockpipe rechecks
the current ID during execution. Compose decides whether to replace the
selected service using detached up with no dependencies, pulls or builds.
There is no down, volume renewal or orphan cleanup. Keep data in volumes.
A failed or interrupted update can leave partial changes. Refresh status
and inspect Docker before retrying. No rollback is implied.

To resolve values on the host, add a selection under `compose` in the
worker-local environment definition. Configure the named environment in
`dockpipe.config.json` beside the first Compose file using the existing
[secret resolver](vault.md), including the installed 1Password resolver
where appropriate. Never put values in the definition.

```yaml
compose:
  project: demo
  files: [/srv/demo/compose.yaml]
  secrets:
    environment: development
    bindings: [APP_TOKEN]
```

Use required interpolation such as `${APP_TOKEN:?required}` only on the intended
service. The Linux CLI provides selected values to Compose via an anonymous, sealed Linux
memory file on stdin. It uses a minimal process environment and replaces the default
.env input. Avoid projects depending on implicit shell variables or dotenv.
Single quotes, backslashes and multiline values are unsupported. Docker and
the target process can access injected environment values. Never interpolate
secrets into labels, commands, images, log output or published artifacts.
Provider authentication remains independent. A changed value alone does not
change review scope. A changed binding, source file or hook requires review.

## Paired reconciliation

On the worker, use a personal definition of the same name without a worker
field and preview it locally. Configure an [installed CLI profile](remote-nodes.md#choose-an-installed-profile)
with exactly these arguments, substituting the reviewed digest.

```json
["environment", "reconcile", "--name", "Demo", "--service", "web", "--approve", "<digest>"]
```

The worker must already have access to its provider through the normal
noninteractive resolver path. The operator needs permission for the installed
workflow profile as well as inventory. Use the worker digest and a unique job ID.

```bash
dockpipe environment reconcile --name Demo --service web --approve "$DIGEST" \
  --profile demo-web --job-id demo-update-001
dockpipe remote result --id demo-update-001
```

In the desktop service menu, **Review service update** accepts the installed
profile name and the digest reviewed by the worker operator. Confirm the
worker fingerprint and container before choosing **Submit update**.
The menu requires container control permission. The CLI profile itself
uses the independent workflow grant.

Submission is asynchronous. Check the job before retrying. No secret values
are forwarded. The profile binds exact arguments and an approved worker-local
definition. Changing the reviewed scope requires updating the profile.

## Disposable test

The [two-service example](../../examples/compose-environment/compose.yaml)
uses a cached Alpine 3.23 image and no network. On an isolated Linux test
daemon with Docker Compose, run the following from the source root.

```bash
DOCKPIPE_COMPOSE_TEST_CLI="$DOCKPIPE_BIN" go test \
  ./src/lib/application/internal/remotecmd ./src/lib/infrastructure/remote \
  -run '^TestCompose(DisposableLifecycle|ProfileQualification)$' -count=1
```

The tests select random projects on the local system Docker socket. They
verify synthetic rotation, stable no-op IDs, an isolated paired profile and
a database volume sentinel, then remove their own containers and volumes.
They never require access to a live provider account.
