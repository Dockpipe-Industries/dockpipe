# Environments

An environment definition describes a VM, a container, an [existing Compose project](compose-environments.md), or a blue/green target. A VM can declare its
guest OS and hardware, and a Docker container can declare its image and settings.
A workflow-backed definition uses
normal project and package workflow resolution, with the workflow provider
owning its runtime settings, inputs and lifecycle.
Kubernetes pod environments are unsupported and excluded from Canvas and List.
An explicit pod kind in a CLI command or YAML definition returns an unsupported
error. The definitions inventory reports those files as invalid with the
`unsupported-kind` reason.

```bash
dockpipe environment generate --name dev-vm --kind vm --workflow linux-vm
dockpipe environment generate --name dev-vm --kind vm --workflow linux-vm --file ./dev-vm.yaml
dockpipe environment apply --file ./dev-vm.yaml -- <provider-arguments>
```

`generate` prints editable YAML by default. Use `--personal` to save to the
Dockpipe user scope or `--file` to choose a path, including a path in a project
you share. `create` saves the definition and starts the environment.
It saves in the user scope by default. Generation and creation refuse to
overwrite an existing definition. Use `show --name NAME` for a personal
definition or `show --file PATH` for a definition at an explicit location.

```yaml
schema: dockpipe.environment/v1
name: dev-vm
kind: vm
provision:
  workflow: linux-vm
```

Personal definitions use `environments/<name>.yaml` under Dockpipe's normal
user data root. `DOCKPIPE_GLOBAL_ROOT` selects that root for a custom layout.
An explicit definition file uses its directory for workflow resolution unless
you pass `--workdir`. A personal definition uses the current working directory
unless you pass `--workdir`.

`dockpipe environment definitions` returns the saved personal definitions as
JSON. Repeat `--file PATH` to include specific project definitions in the same
result. Each entry includes its scope and either a validated definition or a
file-specific error. These entries describe saved configuration.

Select a saved definition in Canvas or List and use **Apply** to run
the same action through the GUI. Personal definitions use the current project
while explicit files use their containing directory.

To create a VM on a paired computer, connect to it in **Remote Desktop**
using **Control** mode. In the host's Dockpipe app, choose
**Add Environment → Virtual machine**. The VM provider, installer media, and resulting disk
belong to that host. On a headless host, run `dockpipe environment create` in
an authorized remote Terminal with the host’s installed VM resolver and
installer ISO. Direct remote placement from the local VM form is not yet supported.

## Broker access policies

One broker can delegate access between independently paired machines.
On the source machine, run `dockpipe remote client-init`. Dockpipe creates an
outbound client credential in private local state and shows the source identity,
client public key, and token hash. Use those three registration references in
the policy.
Keep the private credential on that machine. Its worker credential continues
to receive jobs independently. After pairing with a different broker or as a
different machine identity, run `dockpipe remote client-init` again and give
the new registration to the broker owner. If the previous broker cannot
confirm sign-out, ask its owner to revoke the old client's access.

After the broker owner applies the policy, run `dockpipe remote unlock`.
Dockpipe prompts through the local OS and opens a scoped broker session.
Use `dockpipe remote lock` to end the session. Signing out locks this device
immediately and asks the broker to end its session. If the broker is unreachable, repeat
`dockpipe remote lock` when it reconnects to finish signing out that session.
If Lock reports an unreadable local session, keep the file for recovery. A
broker owner can revoke the device's enrollment or remove its grants if
local recovery is unavailable. The broker checks the current grant
throughout active connections.

On the broker owner computer, save a definition such as the one below.
Use the destination's enrolled fingerprint from `dockpipe remote nodes`.
Each grant applies in one direction. Grant the reverse direction separately.

Use the YAML draft to define rules, access groups, and group links. Each rule
binds a scoped client registration to a paired destination and lists the
allowed features and resource identifiers. Remove a rule to revoke that
direction when the policy is applied.

To edit an existing draft with the CLI, run
`dockpipe environment access-matrix --file ./fleet.environment.yaml`.
Save the JSON output, edit its rules, groups, or links, and pass it back with
`--edit-file` and the inspection's `sha256` value in `--expected-sha256`.
The CLI renders the updated YAML for review. With `--copy-name`, it renders a
copy under a different policy name.

```yaml
schema: dockpipe.environment/v1
name: fleet
kind: access-policy
access:
  - source:
      node: workstation
      fingerprint: "<source enrollment fingerprint>"
    client_key: "<client public key>"
    client_token_hash: "<client token hash>"
    destination:
      node: build-worker
      fingerprint: "<destination enrollment fingerprint>"
    grants:
      - feature: files.read
        roots: [project]
      - feature: git.read
        roots: [project]
      - feature: workflows.run
        profiles: [lint]
      - feature: desktop.view
      - feature: containers.read
        scope: limit
        containers: ["<exact container ID>"]
      - feature: terminal.container
        containers: ["<exact container ID>"]
      - feature: browser.connect
        addresses: ["internal.example:443"]
      - feature: monitoring.system
```

Preview the installed and proposed policy.

```bash
dockpipe environment apply --file ./fleet.environment.yaml
```

After reviewing the preview, copy its JSON `digest` value into the prompt below.
The approval digest binds the exact preview and current broker policy.

```bash
read -r -p 'Reviewed policy digest: ' preview_digest
dockpipe environment apply --file ./fleet.environment.yaml --approve "$preview_digest"
dockpipe environment status --file ./fleet.environment.yaml
```

Applying replaces the broker's complete delegation matrix. Use `access: []`
to revoke all scoped clients. Retain existing rules in the same file when adding
a new machine. The broker owner keeps the existing OS-authenticated
administration path.

Scoped grants apply to the features already enabled on the destination worker.
The broker filters discovery and applies the same checks to direct requests.
Run `dockpipe remote access-policy` to inspect the current policy before
updating your YAML draft.

A rule can require a named account by setting `user: {issuer: ..., subject: ...}`.
Bind the device to that account through the hardware-key-approved network
membership flow first. The broker refuses to apply a rule for a different
account. Removing or changing the binding stops access through that rule.
Clients still authenticate as the named account before making requests.

For features with resource scope, `scope: all` explicitly delegates the
resources the worker enables for that feature, including resources published
later. `scope: limit` requires a nonempty selection. Omitting `scope` preserves
existing policy behavior. Use the stable resource identifiers in the YAML draft.

| Feature | Scope |
| --- | --- |
| `files.read`, `files.write`, `git.read`, `git.write`, `git.publish` | All worker-enabled folders for the feature, or specific published folder IDs in `roots`. Folder grants are independent of the app’s workspace selector. |
| `containers.read`, `containers.control` | All containers, or exact full container IDs in `containers`. Limited reads omit unrelated inventory, networks and volumes. The picker uses the worker’s live shared container inventory. |
| `desktop.view`, `desktop.control` | View through the installed Dockpipe desktop provider. Ordinary interactive control requires both grants. |
| `desktop.administrator-input` | Allow a named machine to request administrator control on the destination. Requires `desktop.view` and `desktop.control` in the same rule and local consent for each Windows session. |
| `terminal.container` | All containers, or exact full container IDs in `containers`, subject to the worker's Docker exec permission. Also grant `containers.read` to make those containers discoverable in the app. |
| `terminal.restricted` | All restricted folders enabled by the worker, or specific folder IDs in `roots`. Each session exposes one folder. The worker controls whether it is writable. |
| `terminal.host` | Shell under the worker account, with authorized starting folders in `roots`. The shell can reach anything its OS account can access. Use a dedicated account or a container when filesystem isolation is required. |
| `browser.connect` | All worker-approved destinations, or `host:port` and `*.domain.example:port` entries in `addresses`. A wildcard matches subdomains on the given port. The apex requires its own entry. Browser redirects and extra asset connections are checked independently. |
| `monitoring.system`, `monitoring.containers` | System telemetry and container inventory respectively, if the worker shares those samples. |
| `workflows.batch` | Staging preview. Dedicated client key, exact `bundles`, optional `roots` and a separate [finite batch approval](remote-nodes.md#finite-workflow-batches-staging-preview). No other grants for this key. |
| `workflows.run` | All published profiles, or selected `profiles`. `bundles` require exact reviewed digests even when the worker accepts delivered workflows. |

Grant `desktop.administrator-input` on the same rule as `desktop.view` and
`desktop.control` to allow administrator control requests. The Windows
computer needs the Desktop Input component and must approve each request
locally. Removing the grant ends administrator input while ordinary desktop
access follows its existing grants. Workflows run with the worker account's
permissions.

A scoped workflow must match an allowed worker profile or an exact bundle
digest from the CLI workflow preview. Bundle grants can specify existing root
IDs through `roots`. With no roots, the grant only permits a rootless bundle.
A root grant identifies the reviewed destination context. Worker profiles and
delivery policy still govern where code runs and what the worker account can
access.

```bash
dockpipe remote submit --node build-worker --profile lint --id lint-001
```

The example is an unpinned owner submission. It can use an installed profile
without a current advertisement from the worker. With a policy installed, the
broker requires a current profile or bundle-delivery advertisement for scoped
and target-pinned submissions. Scoped clients also need an exact policy grant.
The broker checks those requirements again before assigning queued work. A
policy change never redirects an already assigned workflow to another machine.

## Network access groups

Add `access_groups` and optional `access_group_links` to the same YAML used
for your broker access policy. Each member uses the enrolled machine name and
its exact fingerprint from `dockpipe remote nodes`. The same machine can belong to
one access group. `ungrouped` is reserved for machines outside explicit groups.

```yaml
schema: dockpipe.environment/v1
name: example-network-policy
kind: access-policy
access: []
access_groups:
  - name: production
    members:
      - node: prod-worker
        fingerprint: "<prod-worker's 64-character fingerprint>"
access_group_links:
  - from: ungrouped
    to: production
```

Preview and apply this file through the access policy workflow. In a real
policy, retain the relevant `access` rules. A group link allows a scoped
client's existing directional grants to cross a boundary. It grants no
feature access on its own and leaves the reverse direction closed. The broker
filters scoped discovery and checks the same boundary before scoped operations
and workflow delivery. It closes affected feature sessions when the policy
changes. The broker owner retains administrative access.

Group boundaries apply to Dockpipe operations governed by the broker. The host
network's firewall still controls ordinary IP traffic.

## Blue/green targets

Save the two paired worker identities in one Environment YAML file. Copy each
node name and fingerprint from `dockpipe remote nodes` on the broker you use.

```yaml
schema: dockpipe.environment/v1
name: prod
kind: blue-green
members:
  - node: blue
    fingerprint: "<blue worker's 64-character fingerprint>"
  - node: green
    fingerprint: "<green worker's 64-character fingerprint>"
```

Use the CLI with the operator for that broker to apply the definition.

```bash
dockpipe environment apply --file ./prod.environment.yaml
dockpipe environment status --file ./prod.environment.yaml
dockpipe remote group-resolve --group prod
```

Applying registers or updates `prod` on the broker. Registration requires two
distinct, already paired workers and preserves their individual grants. Status
compares the file to the broker's registered definition and shows its online
members when they match. Applying replaces the saved membership with the file's
members. Review the current registration before reapplying an older file.

Use `dockpipe remote submit --group prod` with the usual workflow bundle
options from the CLI or a workflow step. Use `--group-member blue` or `--group-member green`
when both are online. If both are offline, selection fails. An admitted job or
an open session stays on its captured worker. For other remote CLI operations,
`group-resolve` returns a concrete identity that the operation can use with
its own capability-specific grant and identity checks.

Online status here is Dockpipe worker presence. It does not read or change
production traffic routing.

**Environments** is the entry point for paired hosts, supported VM inventory,
and saved definitions. Choose **Add Environment → Remote machine** to pair
another computer. The same menu opens **Container** and **Virtual machine**
configuration or imports an existing YAML definition.
Selecting an environment in Canvas or List
shows its details and available actions. **Open VM console** opens the provider's native display
for a selected running local VM. This includes the guest boot or installer
screen when the VM provider supplies a display. An enrolled guest can also
appear in **Remote Desktop** when its guest service and desktop grants permit it.

## Virtual machines

In **Add Virtual Machine**, select Ubuntu, Debian, Fedora, Other Linux, or
Windows 11. The OS selection fills in CPU, RAM, and disk defaults. You can edit
the hardware and choose an installer ISO you already have. **Save Definition**
saves the YAML without starting a guest. **Create VM** saves the YAML and opens
the installer through the local VM provider.

```bash
dockpipe environment presets --kind vm
dockpipe environment generate --name dev-vm --kind vm --preset ubuntu \
  --cpus 4 --memory-gib 8 --disk-gib 80 --installer-iso ./media/ubuntu.iso --file ./dev-vm.yaml
dockpipe environment apply --file ./dev-vm.yaml
```

```yaml
schema: dockpipe.environment/v1
name: dev-vm
kind: vm
vm:
  os: ubuntu
  cpus: 4
  memory_gib: 8
  disk_gib: 80
  installer_iso: ./media/ubuntu.iso
```

Relative ISO paths resolve from the definition file. The OS field selects
hardware defaults and guest settings. Supply matching installer media and any
required license. Dockpipe creates the persistent disk in host-owned state.
Disk size applies to the first creation. After installation, remove
`installer_iso` to start from the installed disk on subsequent applies. If more
than one VM resolver is installed, set `vm.resolver` to select one. VM launch
depends on the provider’s host support and prerequisites.

## Docker containers

In **Add Container**, choose a base OS, app image or custom Docker image. Pick
startup, networking and security on **General**. **Advanced** includes the
container user, a read-only root filesystem, a persistent volume, restart policy
and a TCP port published on this computer’s loopback address. **Create Container**
saves YAML and starts the container. **Save Definition** saves YAML for review or
later use. Both use the same definition as the CLI.

```bash
dockpipe environment presets
dockpipe environment generate --name dev-shell --kind container --preset ubuntu \
  --network none --security restricted --user non-root --file ./dev-shell.yaml
dockpipe environment apply --file ./dev-shell.yaml
```

```yaml
schema: dockpipe.environment/v1
name: dev-shell
kind: container
container:
  image: ubuntu:24.04
  startup: keep-running
  network: none
  security: restricted
  user: non-root
```

Presets expand into explicit YAML. Use `--image` for a custom reference and
`--startup keep-running` for shell images that provide `/bin/sleep`. With the
default `image` startup, Docker runs the image’s own command. Docker runs Linux
containers on the current computer. Standard security prevents privilege
escalation and Restricted also drops all Linux capabilities. Host folders
are outside the direct container settings.

Apply starts the matching container or creates it on first use. If its
creation settings change, save a new environment to create a separate
container. A persistent Docker volume belongs to that environment instance.
In **Terminal**, use the target selector to choose a running container.
**Open terminal** in the environment details opens that same Terminal page.
Paired computers also appear in the target selector. Terminal access requires
a worker-owner grant for a starting folder and a shell profile on the selected
computer. The worker owner can grant multiple workspace folders. To offer a
home default, grant the worker account's home folder using the root ID
`home`. Choosing a workspace opens the shell in that workspace. The shell
runs with the worker account's permissions. Windows x64 and ARM64 workers also
require the installed Dockpipe native Terminal helper beside the worker
executable.
For a paired Docker host, select the host as the workspace machine. The
Terminal selector lists its running containers on Linux and macOS when Docker
read and container terminal permissions are both granted.

## Runtime status and ownership

Use `environment status --file PATH` or `environment status --name NAME` to
read the observed state. The GUI requests the same status for its inventory.
A VM provider reports the exact local workspace and run after verifying the
VM process. Status uses that recorded scope without contacting the guest.

Dockpipe labels direct containers automatically. For a workflow-backed
container, provisioning receives `DOCKPIPE_ENVIRONMENT_INSTANCE_ID`. To
associate one container with the definition, use the Docker label
`com.dockpipe.environment.instance=$DOCKPIPE_ENVIRONMENT_INSTANCE_ID`.
An absent or ambiguous runtime association leaves the state unverified.

For workflow-backed definitions, the workflow controls mounts, sync and guest
files. VM disks, caches, local credentials and pairing keys stay in their owning
runtime or host state. Use the workflow provider's credential references for
shareable project inputs.

For a VM that starts from a managed image, pass `--storage-profile NAME` to
`generate` or `create`, or add the following to its YAML.

```yaml
storage:
  profile: team-linux
```

The name selects `environment-storage/<name>.json` in the executing host's
Dockpipe user data root. Store the profile in a directory accessible only to
its owner, with the file readable and writable only by its owner. The profile
uses schema `dockpipe.environment.storage-profile/v1` and names an installed
storage `resolver` and a `secrets` configuration. The latter names the secret
resolver and provides its `parameters` and `bindings`. For private R2
snapshots, use the 1Password secret resolver for the endpoint, bucket, pinned
manifest digest and scoped reader credentials. Keep those references in the
host profile. The R2 reader ships as one compiled resolver executable.

Dockpipe verifies the content-addressed base in its user cache before handing
it to the provisioning workflow. QEMU uses the verified base with a separate
local writable overlay. Applying the definition only reads from cloud storage.

When a saved VM definition is first applied, Dockpipe assigns a local instance
ID and creates private state on the executing host. Applying that same
definition again uses the same instance even if the workflow working directory
changes. A separate definition gets its own instance. For a verified managed
image, QEMU retains one writable overlay per instance and checks that an
existing overlay still points to the selected base before opening it.
