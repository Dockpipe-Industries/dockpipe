# Runtime R2 publication

## Hosted staging and production

Both jobs validate the selected workflow with the locked CLI before signing
or creating a release. They continue to use the released package until a
capable runner, independent verifier and signed package matching the reviewed
publisher source are available. A failed check stops the job.

The authored `config.yml`, `release.yml` and `staging.yml` workflows prepare a
manifest, call the installed `dockpipe-cloudflare` package's
`dockpipe.cloudflare.r2bulk` workflow, and publish ordered metadata only after
all immutable payloads pass its HEAD verification. Use the released CLI selected
by `workflows/shared/bootstrap.lock.json` and the released package and pinned
Python SDK selected by `release/r2bulk.lock.json`. That schema-1 lock declares
`package`, `version`, immutable `manifest_url`, `manifest_sha256`,
`archive_sha256` and `requirements_lock_sha256`.

Bootstrap explicitly downloads the locked public GitHub manifest and archive
with Python's standard library. Its public transport sends no authentication,
uses HTTPS only, permits at most three redirects among `github.com`,
`release-assets.githubusercontent.com` and `objects.githubusercontent.com`,
and bounds request time and download sizes. Both downloaded digests must match
the lock. The catalog must contain exactly the named version and archive.

The runtime-owned `r2bulk-runtime` artifact scope caches the verified archive.
The project must declare this supported package source in `dockpipe.config.json`
before starting the workflow, preserving its other configuration:

```json
{"packages": {"sources": [{"kind": "store", "path": ".toolchains/r2bulk/packages"}]}}
```

Keep `/.toolchains/` ignored. Bootstrap validates that exact declaration and
materializes the verified compiled workflow under
`.toolchains/r2bulk/packages/workflows/dockpipe.cloudflare.r2bulk`. It accepts only
bounded regular files and directories within the expected archive prefix,
rejecting links, traversal and duplicate members. A temporary directory becomes
visible through a final directory rename. A receipt binds the archive SHA and
each file digest; existing cache contents must match before reuse and conflicts
fail without replacement. The resolver sees the declared store at nested-workflow
resolution time. Bootstrap exports `R2_BULK_PYTHON`; it does not depend on a step
output overriding the process-level package root. No sibling checkout or implicit
source fallback is selected. Verified requirements bytes also populate the SDK
runtime scope.
The Python interpreter running bootstrap must provide working `venv` and
`ensurepip` support. Select that interpreter explicitly; bootstrap does not
install operating-system packages or substitute another Python interpreter.

Bulk objects contain an absolute source path, destination key, byte size,
SHA-256, content type and cache control. They include versioned release files
except `release-manifest.json`, plus APT pool files and by-hash indexes. Staging
includes both candidate-specific and permanent APT immutable payload keys.
The package may skip matching remote objects; conflicting existing objects fail.
It uses bounded defaults of four objects and one multipart request each.
The manifest queues larger immutable payloads first, preserving the order of
equal-sized entries.

The original metadata order remains: candidate or stable APT ordinary indexes,
`Release`, `Release.gpg`, `InRelease`; release catalog; staging permanent APT
indexes and signed metadata; runtime `latest.json`. A bulk failure prevents every
metadata upload. The metadata phase additionally requires the package's
`verified-head` state for the exact manifest identity, selected bucket and endpoint. This verifies HEAD
and locally hashed source bytes; it does not claim a full remote GET.

`--dry-run` remains available through `config.yml` arguments. It validates local
inputs, creates the plan, invokes the provider-free package dry run and prints
ordered metadata operations without provider calls. Existing release/channel,
version advancement, symlink, signed APT and unpublished catalog guards remain.
Plans and durable resume journals use the runtime-owned `r2-publication`
artifact scope; SDK virtual environments use the `r2bulk-runtime` artifact scope.

The caller supplies the bucket, HTTPS R2 endpoint and credentials. No deployment
location or account identity is embedded in this public workflow.

The consumer runner is pinned to released CLI `0.6.33`, including archive hashes
for every existing target. Older `0.6.25` and `0.6.29` runners do not resolve this
declared nested package store. Package compilation remains separately qualified
with `0.6.25`; installed-consumer execution uses the newer pinned runner.

## Native 0.2.2 candidate

The following instructions are for offline qualification only. Rebuild and
sign the package after publisher edits. An older signed installer must reject
a source digest mismatch. Never substitute a freshly computed local digest
for a reviewed pin.

## Signed bootstrap

Set `DOCKPIPE_RELEASE_CHANNEL` before preparation and native installation.
`staging` selects `staging-public.pem` and the target tag suffixed with
`-staging`. `production` and Dockpipe's `stable` select `production-public.pem`
and the original target tag. Keep both distinct public keys under
`release/r2bulk-candidates/0.2.2/` identical across the two repositories.
Staging fills a new digest-checked cache from its own tag and installs
offline using the same immutable lock. Neither channel retries another key.
The installer must have its signed `SHA256SUMS` and `SHA256SUMS.sig`
beside it. For offline preparation point `R2_BULK_INPUTS_DIR` at the
signed release assets and supply the matching digest-addressed cache.
The target's
signed inputs and lock must match the checkout before the installer runs.
The installer enforces that lock's manifest and archive digests and
verifies the SDK and native tools. No credentials or key downloads are
needed for signature verification.

## Native PipeLang workflow

Use [trusted.yml](trusted.yml) with a CLI that supports `trusted_executable`.
Supply physical absolute
paths with forward slashes. The publisher holds an exclusive lease in the
selected publication directory for the full release command. The
DockPipe Packages build guide at `workflows/package/build-publisher/README.md`
lists the required absolute paths and pins. Its `assets/installer/README.md`
documents the shared PipeLang installer. Direct runs use signed 0.2.2 offline.
The checkout selects the host lock and reads the SDK and installer digests
from the authenticated inputs. A custom `DOCKPIPE_INSTALL_LOCK` also requires
`DOCKPIPE_INSTALL_LOCK_SHA256`. The signature must still match.

Under `bin/.local/r2bulk/0.2.2/<target>/`, place the installer and signed
inventory in `<channel>/assets/` and the original manifest and archive in
`cache/<manifest_sha256>/`. Use `production` for the `stable` channel.
Override these locations with absolute `R2_BULK_INPUTS_DIR` and
`DOCKPIPE_INSTALL_CACHE` paths. The workflow selects
`DockPipe.Runtime.Publisher.Run` and the matching bulk executable.
Prepare release/artifacts and release/apt first. Supply `RELEASE_VERSION` and
`DOCKPIPE_RELEASE_CHANNEL`. For staging also set `RELEASE_CANDIDATE`.
The workflow starts in dry-run mode. Only set `R2_PUBLISH_DRY_RUN=0` for an
authorized transfer. Use a unique `PUBLICATION_ID` to resume the same plan.
Omit it for a fresh private output directory. A changed plan requires a
different directory. An already published runtime catalog stops a retry
and requires reconciliation before proceeding.

## Native preparation

Use [prepare.yml](prepare.yml) for both channels with the separately pinned
verifier. It owns signed preparation for 0.2.2. Select the target lock under
`release/r2bulk-candidates/0.2.2/` when setting `DOCKPIPE_INSTALL_LOCK`.
The top-level schema-1 lock belongs to the hosted publisher.

The PipeLang channel launcher converts scoped
service credentials into a private temporary profile, removes the key
variables from the child environment and deletes the profile on exit.
Staging requires matching candidate, channel, version and source SHA.
Production rejects a candidate. Existing catalogs and non-advancing
versions block writes. Payload verification precedes signed APT indexes,
the release catalog and the final runtime pointer. Staging updates its
shared APT indexes after the candidate catalog and before the pointer.

## Local rehearsal

Set `R2_BULK_INPUTS_DIR` to the signed Linux assets directory,
`DOCKPIPE_INSTALL_CACHE` to the matching candidate cache and
`DOCKPIPE_BOOTSTRAP_ARCHIVE` to the exact archive from the runner lock.
Use a fresh project and set the channel, version, bucket and HTTPS endpoint
as above. Dry runs require no credentials. Set the verifier bindings described below.

```bash
export DOCKPIPE_RELEASE_CHANNEL=staging
export RUNNER_TEMP="$(mktemp -d)"
local_cli="$DOCKPIPE_BIN"
"$local_cli" --workdir "$PWD" --workflow-file "$PWD/workflows/publish/r2/prepare.yml" --
DOCKPIPE_BIN="$local_cli" R2_PUBLISH_DRY_RUN=1 "$local_cli" --workdir "$PWD" --workflow-file "$PWD/workflows/publish/r2/trusted-channel.yml" --
```

The signed 0.2.2 assets are local. Hosted activation requires public assets matching these pins.

### Trusted PipeLang verifier

Provision a separate verifier from the reviewed producer sources before
using either publisher. Select `Bootstrap.pipe` and
`DockPipe.Install.Bootstrap.Run` in the build-publisher workflow, with
the same source project and pinned SDK inputs as the release producer.
Set `R2BULK_VERIFIER_BIN` to its absolute executable path and
`R2BULK_VERIFIER_SHA256` to the independently reviewed build digest.
Keep both outside the incoming release. Never compute the trusted digest
from an executable supplied by the release being checked.

The host checks that digest before invoking the verifier. PipeLang selects
the channel key, rejects duplicate keys, verifies a bounded signature and
inventory snapshot, checks the literal ordered asset names, and matches
the installer, optional suite, target inputs and lock against signed hashes.
The installer runs only after those checks succeed.

Use the controller-capable build of Bootstrap with the release tools provider
(`PIPELANG_TRANSFER_RELEASE_TOOLS=1` during provider staging). The original
verification-only executable cannot run these workflow steps. The host
authenticates Bootstrap against its independent pin before each invocation.
PipeLang selects the channel, creates a private temporary profile when needed,
checks the signed installer and lock, and launches the verified publisher.
Use the trusted entrypoints below for local qualification.

### TASK-055 local 0.2.2 candidate

Use `trusted-staging.yml` and `trusted-release.yml` for native qualification.
Use the CLI from runner.lock.json and a separately verified Bootstrap.
Supply the matching signed assets through `R2_BULK_INPUTS_DIR`, the
offline cache through `DOCKPIPE_INSTALL_CACHE` and the CLI archive through
`DOCKPIPE_BOOTSTRAP_ARCHIVE`. Keep `R2_PUBLISH_DRY_RUN=1` for qualification.
Release URLs are prospective until the CLI and both channels are published.
