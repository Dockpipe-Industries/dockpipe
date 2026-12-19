# Runtime R2 publication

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

## Hosted staging and production

The local [preparation workflow](prepare.yml) verifies the hosted inputs before
signing or creating the GitHub release. The Linux runner checks the CLI
archive against [runner.lock.json](runner.lock.json) and verifies the
installer, SDK, release lock, archive and publisher source against the
reviewed inputs under `release/r2bulk-candidates/0.2.2/`. The publication
step reopens the installation offline. Any mismatch stops the job.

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
as above. Dry runs require no credentials.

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

The staging and release entrypoints run the trusted PipeLang launcher.
Use the CLI from runner.lock.json and a separately verified Bootstrap.
Supply the matching signed assets through `R2_BULK_INPUTS_DIR`, the
offline cache through `DOCKPIPE_INSTALL_CACHE` and the CLI archive through
`DOCKPIPE_BOOTSTRAP_ARCHIVE`. Keep `R2_PUBLISH_DRY_RUN=1` for qualification.
Release URLs are prospective until the CLI and both channels are published.
