# Native Worker Package ABI v1

The native worker contract is independent of the Qt Display and Workspace SDKs.
It runs an explicitly selected package module inside Dockpipe's dedicated macOS
app host mode, with the existing `com.dockpipe.launcher` app identity. It does not
carry media, input events, credentials or a second remote protocol.

This source slice is not a published SDK release. Existing published Display SDK
1.0 artifacts are unchanged. Packages must consume a separately versioned header
artifact; do not infer a sibling checkout or add it to old SDK manifests.

The C-compatible contract is
[`DockpipeNativeWorkerPackage.h`](../../src/dockpipe-app/src/host-sdk/contracts/DockpipeNativeWorkerPackage.h).
Export `dockpipe_native_worker_package_v1` with C linkage and default visibility.
The synchronous entrypoint runs once on the main thread. It receives trusted CLI
and state references, an opaque owner-selected JSON profile (at most16KiB), and a
thread-safe nonblocking stop callback. Borrowed strings remain valid only until
return. No allocator or C++ object crosses the boundary.

The package owns its native run loop, explicit local setup/status operations and
all backend algorithms. It must poll the stop callback during active work and
native waits, preserve cancellation and uncertainty, and join owned native work
and children before setting `cleanup_verified=1`. A stop request never grants or
renews authority. It must not install process-wide signal handlers.

The host initializes result to Failure/unknown. Success and Cancelled are distinct
outcomes; cleanup is independent. Missing/invalid/unknown cleanup never becomes
success. The host retains the module for process life and never calls `dlclose`.
Unknown cleanup ends this dedicated process without unloading code referenced by
late callbacks. Providers must retain any state referenced by those callbacks.
After a local stop, the host allows at most15s before an unknown forced exit.
The provider and core's existing session leases remain independently enforced.

## Explicit host invocation

```text
DockPipe.app/Contents/MacOS/DockPipe --native-worker-host --request /absolute/private/host.json
```

Dispatch occurs before QApplication, GUI single-instance handling and ordinary
GUI arguments. Other arguments cannot be mixed into this dedicated mode. Other
platforms fail explicitly; normal GUI startup is unchanged. No app, service or
remote session starts automatically merely because a package is installed.

On macOS, the executable path alone does not determine the privacy permission
subject. Direct spawning can inherit the calling application's responsibility,
even when the accessing process is the correctly signed Dockpipe host. Launch
the canonical app through Launch Services, or qualify a GUI login agent's
application association, and check effective native access in that exact launch
context. For an explicit background invocation through Launch Services:

```text
open -n -g -W -a /absolute/DockPipe.app --args --native-worker-host --request /absolute/private/host.json
```

The `open` process is a waiter, not the native worker. Its exit status does not
replace the package's exact completion and cleanup evidence. A successful module
load or an enabled Settings row does not establish effective native access.

The v1 descriptor is an owned 0600 canonical regular file, at most 32 KiB. It contains
exactly:

```json
{
  "schema": "dockpipe.native-worker-host/v1",
  "module": {"path": "/absolute/package/module.so", "sha256": "<64 lowercase hex>"},
  "cli": {"path": "/absolute/DockPipe.app/Contents/Helpers/dockpipe", "sha256": "<64 lowercase hex>"},
  "state_directory": "/absolute/private/paired-state",
  "profile": {},
  "trust": {"mode": "production", "team_identifier": "<10-character Team ID>"}
}
```

All paths must already be canonical. State must be owned0700. Images are regular,
root/current-user owned, not group/world writable, hash-pinned and at most128MiB;
the CLI must be executable and must be the host app's bundled CLI. The package
profile is opaque: only the package interprets its schema or local actions.

Production requires a valid Developer ID Application chain, the same selected
Team ID for app/module/CLI, and Hardened Runtime on the actual host. The app's
identifier remains `com.dockpipe.launcher`. Code signing requirements are checked,
never rewritten. Library-validation disabling is rejected; there is no fallback
to unsigned/foreign-team code or automatic re-signing on the client.

An explicit private review descriptor may replace trust with
`{"mode":"review-adhoc","host_sha256":"<64 lowercase hex>"}`. Host, module and
CLI hashes are pinned and signatures must be valid ad-hoc signatures. This mode
is not production signing and does not promise reliable Local Network consent
across host updates. No environment variable enables it implicitly.

The host loads a byte-identical private snapshot after hash/signature validation,
avoiding a package-update race at `dlopen`. This first slice requires a
self-contained native module using OS frameworks; it does not materialize a
caller-selected dependency search path. A provider must bind its artifact to
`dladdr` of its entrypoint/module, not to the host executable hash. Helper and
manifest references should come from its frozen absolute package profile.

## Scope and qualification

This first slice hosts only a package worker. Existing feature-worker services,
pairing, owner grants and desktop references are not migrated. The normal GUI
permission widget remains the local consent UI; native macOS user approval is
still required. Do not claim one-app permission consolidation from a component
build alone: qualify the actual canonical app, LaunchServices/login invocation,
permission status, provider update, revocation and exact cleanup separately.


## Upgrading registered packages

A worker package can declare its own version and required host contract by
using `dockpipe.native-worker-host/v2` and adding one field to the v1
descriptor. The compatibility object has this shape.

```json
{
  "compatibility": {
    "package": "example.renderer",
    "version": "3.2.0",
    "sdk_major": 1,
    "sdk_minor": 0,
    "abi": 1,
    "templates": ["renderer_host_template"]
  }
}
```

The installed host must support the declared ABI, SDK major and at least the
requested SDK minor. The package version is independent of the app version.
Legacy v1 registrations retain their original SDK 1.0 / ABI 1 contract.
A template key names a top-level profile member containing exactly `path`
and `sha256` for a private host descriptor. Legacy v1 references use
`host_template` or a name ending in `_host_template`. The host follows only
these references. Package configuration outside them stays opaque.

The first normal app launch after a macOS Homebrew upgrade or direct install
checks user LaunchAgents across profiles in the background. This runs outside
the cask sandbox so it can verify metadata and update user registrations.
Unchanged registrations require no network request. Removed services stay
absent. Disabled, unloaded and manually stopped services are skipped. Automatic
restart requires a persistent KeepAlive policy and a job that was running or
exited with admission code 2. RunAtLoad alone does not qualify. The app
rechecks job state immediately before restart. Because launchd has no atomic
conditional restart, a concurrent stop after that check can still race with
restart. Independent package failures do not block later registrations.

For changed pins, the release build identifies the exact HTTPS release tag,
source revision, version and platform. The host checks the published tag,
channel and source, verifies the manifest digest against the release assets,
matches the platform archive digest and checks the installed app and bundled
CLI against both image digests from that manifest. It downloads metadata only.
Neither package settings nor local checksums can substitute for publication.
Production still requires the approved Developer ID chain. Ad-hoc review
builds retain their signing mode. The installed module must match its original
pin. No service is upgraded from missing or inconsistent release evidence.

Open **Connection settings** to review startup results and inspect individual
registrations. If the published release was unreachable, check connectivity
and retry the check. Reinstall or reapprove a package requiring a different
module, signing policy, app location or unsupported ABI. An explicit repair
uses the same release checks and asks before restarting a selected service.

The host checks the selected command and descriptor again, including the original state
directory, module and trust policy across the template graph. At most 32
descriptors and eight levels of dependencies are accepted. Repeated references,
cycles, ambiguous substitutions or drift stop the upgrade. The host stages
private content-addressed template copies beside the originals and saves a
private `.previous-<digest>` copy before replacing the root atomically. The
old graph remains available to other services. The app does not rewrite grants,
consent, package binaries or pairing.

Activation requires a stable running service. A package integration may require
additional evidence such as a new provider at the paired broker. Failure restores
the previous descriptor if the active file still matches the staged revision.
Concurrent changes require manual review. After interruption, check the service
and compare its registration with the retained previous copy. Restoring a
descriptor does not reinstall an old app or guarantee a running process. Use
the matching verified distribution if reverting the installation. Each service
has its own upgrade and rollback, independent of other package versions.
