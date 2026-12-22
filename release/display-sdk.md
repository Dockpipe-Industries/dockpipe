# Native Display SDK candidates

`DockPipeDisplaySDK` is the small core-owned QWidget display interface SDK. It
exports `LauncherDisplayPackage.h`, `LauncherNativeLibraryScope.h`, relocated
CMake imports, license and candidate metadata. It does not distribute the
Launcher UI library, Qt, GIO, a display backend or a VM application. Packages
implement the display interface and own their native runtime closures.

## Qualification and publication

[The candidate workflow](../.github/workflows/display-sdk-candidate.yml) builds
Qt **6.10.3** consumers on Linux amd64, Windows amd64 and macOS arm64.
Pull requests targeting `staging` or `master` and pushes to either branch also
qualify macOS amd64. The same SDK path filters apply to all three branches.
It uses aqtinstall **3.3.0** and the same native Qt kit families as the desktop
release, without WebEngine. Linux arm64 has no qualified acquisition/CI lane in
this workflow; do not infer its support from the portable headers.

The [native build](../workflows/build/display-sdk/action.yml) runs the
[PipeLang producer](../workflows/build/display-sdk/producer/src/Display.pipe)
through a trusted Dockpipe executable step. The same host installs and relocates
the interface, builds a consumer, checks its machine type, runs CTest and verifies
the resulting delivery. Only the completed archive, file manifest and release
receipt move to the publication job.

The producer hashes the selected sources before and after qualification and
checks the installed interface headers and license against the original files.
It admits exactly seven regular files totaling at most 2 MiB. It rejects links,
aliases, unexpected runtime payloads and target mismatches. PipeLang.Archives
writes ordered deterministic TAR members and a single gzip stream. The producer
checks the stream, regenerates the expected archive from the installed files
and compares the digest and both receipts. The final directory becomes visible
only after verification through an exclusive rename on the same volume.

The source identity includes the headers, consumer, CMake files, workflow,
producer and pinned dependencies. `source_sha` identifies the caller-supplied
checkout. Hosted jobs provide the exact `GITHUB_SHA`.


Pull requests and promotion pushes qualify artifacts only. An accepted `dev`
push must pass all three development builds before publishing their matching
platform artifacts. Intel Mac qualification produces a workflow artifact only.
The publisher separately rejects manual dispatch, other
repositories/branches/events and malformed source identities. This workflow has
no manual publication dispatch or production-channel promotion.

Each published platform gets its own immutable prerelease tag:

```text
display-sdk-1.0.0-PLATFORM-staging.FULL_40_CHARACTER_SOURCE_SHA
```

The tag is bound to that exact source commit. Its three assets are:

```text
DockPipeDisplaySDK-1.0.0-PLATFORM.tar.gz
sdk-files.json
sdk-release.json
```

Separate platform tags prevent collisions between metadata asset names. The
publisher checks product/version/interface/Qt/platform/source/compiler identity,
archive size and SHA-256, manifest SHA-256 and required native qualification
receipts. Archive delivery is capped at 4 MiB and each JSON asset at 128 KiB.

The shared PipeLang publisher provides bounded release inventory
lookup, exact commit/tag verification, sanitized command failures and remote
asset hash/size comparison. A new release is created as a draft, checked by its
numeric release ID, then made a prerelease with `--latest=false`. Complete
matching drafts resume; matching published releases are read back without
replacement. Any remote tag or asset mismatch fails instead of uploading,
clobbering, deleting or moving it. Final release and tag readback are required.
Attestations cover the archive and both metadata files.

Consumers must select a particular platform/source tag and verify its archive
and manifest hashes; discovery of a newer candidate does not update an existing
lock. A Display SDK candidate does not publish catalog packages, update core
package-store pins or release the Dockpipe application.

## Native qualification

PRs and dev pushes compile native tools from the pinned PipeLang revision
and verify the Dockpipe executable against its lock. The separate publisher
uses the checksum-locked Linux toolchain. Staging and master pushes require
a reviewed per-platform bundle from the private build inputs. Each ZIP
contains the native Dockpipe and Display executables and a generated
`sources.json` mapping every path under `workflows/build/display-sdk/producer`
to the SHA-256 of the file compiled or used as input. The composite action checks
the independent bundle pin before extraction and rejects stale sources. Rebuild
the bundle when any producer input changes.

Promotion CI uses `DOCKPIPE_DISPLAY_TOOLS_URL` as an HTTPS base URL and
`DOCKPIPE_DISPLAY_TOOLS_SHA256` as a JSON map keyed by platform. Local replay
can set `DOCKPIPE_DISPLAY_TOOLS_DIR` to the directory containing the ZIPs.
Both paths require the reviewed pin. Intel needs its own bundle for promotion.

After verifying a local bundle, bind its Display executable and digest to
`DISPLAY_PRODUCER_BIN` and `DISPLAY_PRODUCER_SHA256`. Use absolute paths with
forward slashes, fresh sibling work and output directories outside the checkout,
and the native Qt 6.10.3 compiler environment.

```sh
"$DISPLAY_CLI" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/build/display-sdk/config.yml -- \
  --source-root "$PWD" --development-source --platform "$TARGET" \
  --work-directory "$SCRATCH/work" --output "$SCRATCH/display-sdk" \
  --qt-root "$QT_ROOT" --cmake "$CMAKE" --ctest "$CTEST" --contracts
```

Repeat with `--verify-only` in place of `--contracts` to check the existing
delivery and build records. For a committed checkout replace
`--development-source` with `--source-sha` and the full revision. A development
receipt cannot pass the publisher. Run the [publication contract suite](../workflows/publish/shared/README.md)
separately. Hosted attestations, GitHub release readback and promotion-only
Intel execution require their respective hosted lanes.
