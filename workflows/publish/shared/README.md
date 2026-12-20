# Candidate publication contract

Publishers select their destination from explicit `--repository owner/name` or the GitHub Actions `GITHUB_REPOSITORY` context. Missing or malformed targets fail before network access. Every GraphQL query, release lookup, create, upload and edit receives that same validated destination; shared transactions contain no deployment target default.

`source-identity.json` pins the accepted artifact origin. It is provenance policy, separate from the destination. CLI, Launcher and Display publication requires an accepted `dev` push from that source repository, its exact commit, qualified artifact metadata and matching immutable tag/digest inventory. An operator may explicitly select another destination for that accepted source; selecting a destination never changes artifact provenance.

CLI version allocation reads the selected destination's published tag history. Its receipt binds that repository URL, source commit, bounded history, digest and allocated version; a publisher cannot reuse it for another destination. SDK source/ABI qualification remains artifact-specific.

## Go, Launcher and Display SDKs

The three SDK workflows select a fixed product in a trusted executable step.
The [PipeLang publisher](../../shared/cli-candidate/src/Publisher.pipe) shares
the CLI transaction with all three SDKs. Only the CLI accepts manual recovery.
The Go compatibility SDK requires a branch workflow dispatch from the source repository. Its tag and release target follow the reproduced source lock, independently of the dispatch commit. The shared offline suite covers both identities.

The Linux x64 [setup action](../../../.github/actions/cli-builder/action.yml)
verifies the pinned toolchain and exports the executable paths and checksums.
Use `DOCKPIPE_CLI_TOOLCHAIN_ARCHIVE` for the local bundle or configure
`DOCKPIPE_CLI_TOOLCHAIN_URL` to mirror the pinned staging input. The publisher-only step builds
the same entry point without loading a publisher from the delivery artifact.
Native SDK compilation and attestations remain in their existing jobs.

Run this from the checkout after setup to exercise the offline SDK contracts.

```bash
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/publish/shared/contracts.yml
```

To validate already qualified assets without making GitHub calls, pass an
absolute delivery path and the full source commit. Launcher resolves the
candidate Browser lock first, then the default lock if the candidate is absent.
It verifies every platform before comparing the Linux compiler, dependency
and interfaces. Display accepts linux-amd64, windows-amd64 and darwin-arm64.
Intel macOS remains qualification-only on promotion branches.

```bash
export GITHUB_WORKSPACE="$PWD"
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/publish/launcher-sdk/config.yml -- \
  --verify-only "$SOURCE_SHA" --directory "$LAUNCHER_DIRECTORY" --repository Dockpipe-Industries/dockpipe
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/publish/display-sdk/config.yml -- \
  --verify-only "$SOURCE_SHA" --directory "$DISPLAY_DIRECTORY" --platform "$DISPLAY_TARGET" \
  --repository Dockpipe-Industries/dockpipe
```

The Launcher archive limit is 512 MiB with 2 MiB per metadata file. Display
uses 4 MiB and 128 KiB respectively. As with CLI publication, captured provider
responses and projected metadata over the SDK's 1 MiB process limit fail closed.

The [Display producer](../../../release/display-sdk.md#native-qualification)
runs on the native Qt worker. The Linux publisher receives the three finished
delivery files and validates the release contract before any GitHub mutation.
