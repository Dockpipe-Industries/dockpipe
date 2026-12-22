# CLI candidate reproduction

The GitHub adapter invokes this Dockpipe build workflow and the sibling
`workflows/publish/cli-candidate` workflow. Builds use the pinned public module
inputs and produce five CLI archives plus their metadata. Publication retains
the exact source/tag, checksums, immutable assets and hosted build attestations.

Normal accepted `dev` pushes build and publish automatically. Path filters can
omit a metadata-only history correction because its source tree is unchanged.
Use the manual `CLI bootstrap candidate` action to reproduce that exact ref.
Manual runs build only by default. Explicit `publish_candidate: true` publishes
only when the selected ref is `dev`; staging, master and feature refs cannot
publish through this route. The publisher checks the request independently.

An identity correction cannot repair existing build attestations. Preserve the
old uploaded candidate as historical evidence and produce a separate candidate
whose tag, source metadata and hosted provenance agree. Never replace existing
assets or relax consumer provenance guards to admit a moved historical tag.

For normal pull-request merges, supply the intended author email explicitly
through `MergePullRequestInput.authorEmail`, bind `expectedHeadOid`, and read back
the actual merge author before adopting its produced candidate. A repository's
local Git configuration does not select GitHub's server-side merge identity.

## Building with PipeLang

The Linux x64 producer lives under [the shared candidate project](../../shared/cli-candidate/src/Builder.pipe). The composite action
`.github/actions/cli-builder` prepares a separate compatible Dockpipe executable,
checks the SDK and link inputs, and builds the producer in job scratch. The
shared workflow bootstrap stays pinned independently. For offline provisioning
set `DOCKPIPE_CLI_TOOLCHAIN_ARCHIVE` to the pinned ZIP containing `sdk/`,
`link/`, `platform/`, `archives/` and `dockpipe`. Hosted builds default to the digest-addressed staging object. Set
`DOCKPIPE_CLI_TOOLCHAIN_URL` only to mirror the same bytes over HTTPS. The action
checks the SHA-256 before extraction in either case. Never use a candidate
being built as its own bootstrap.

The action exports `CLI_CANDIDATE_RUNNER`, `CLI_BUILDER_BIN` and
`CLI_BUILDER_SHA256`. The trusted executable step checks the producer digest
before execution. Use Linux x64 with LLVM and LLD 18, Go 1.26.12, GitHub CLI
with read access, GNU coreutils, jq and Python 3 for the two compatibility
fixtures. PowerShell 7 opens only the independently pinned bootstrap ZIP
before the compiler is available. PipeLang.Archives 0.2.0 writes and verifies
all five release archives. It checks each decompressed file against the
compiled executable and checks canonical names, modes and metadata. The SDK
caps captured stdout at 1 MiB. Truncated metadata fails the build.

Supply an exact 40-character source SHA and absolute paths. Work and output
must be separate, nonexistent directories outside the source tree. Fresh Go
module verification requires the public proxy even after offline SDK setup.

```bash
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps \
  --workdir "$PWD" --workflow-file "$PWD/workflows/build/cli-candidate/config.yml" -- \
  --source-root "$SOURCE_ROOT" --source-sha "$SOURCE_SHA" \
  --repository Dockpipe-Industries/dockpipe \
  --work-directory "$SCRATCH/work" --output "$SCRATCH/output"
```

Run the candidate and transaction suites using the [publisher guide](../../publish/cli-candidate/README.md).
The tests use offline process fixtures and exercise the compiled producer.

### Downstream Linux qualification before release

A consumer may build the CLI with [the isolated bootstrap](assets/bootstrap/Dockerfile).
Pin the recipe commit, full DockPipe source SHA and exact CLI version. Export
the final stage to a fresh directory with Buildx and verify the target's
`executable_sha256`, size and version against the reviewed candidate before use.
The build has no signing or publish step. It qualifies the CLI executable only.
Release consumers still require the official archive and existing provenance checks.
