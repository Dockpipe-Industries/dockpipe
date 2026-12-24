# CLI candidate publisher

[Publisher.pipe](../../shared/cli-candidate/src/Publisher.pipe) and the builder
share the allocation history, source identity, JSON models and version rules.
The trusted executable is selected by `CLI_PUBLISHER_BIN` and verified against
`CLI_PUBLISHER_SHA256`. Run it from the exact source root containing VERSION.

## Offline validation

After [toolchain setup](../../build/cli-candidate/README.md#building-with-pipelang),
pass the full source revision and the absolute path to the candidate directory.
This mode stops after receipt and file validation. It never invokes GitHub.

```bash
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/publish/cli-candidate/config.yml -- \
  --verify-only "$SOURCE_SHA" --directory "$CANDIDATE_DIRECTORY" \
  --repository Dockpipe-Industries/dockpipe
```

## Release transaction

The write job independently compiles the publisher from the pinned toolchain.
It downloads only the candidate data artifact and attests all seven files before
invoking the publisher. The accepted source repository and dev ref are fixed.
A manual dispatch must explicitly request publication. An alternate destination
must match the history recorded by the builder.

Lookup projects up to five pages of 100 releases with gh. Responses are capped
at 1 MiB. A missing release can create a prerelease draft. Resume a failed run
by rerunning the same candidate. The publisher looks up the exact numeric ID,
checks uploaded digests and sizes, and only uploads absent files to a draft.
Every upload requires readback. A conflicting, ambiguous or incomplete public
release stops the transaction. The final read verifies the complete inventory,
public status and tag target. No operation deletes or replaces an asset.

### Recovering an interrupted draft

If the create response was lost, rerun only the original failed `publish` job
while its `cli-bootstrap-candidate` artifact is retained (seven days). This
reuses the original allocation and files even if release tags have advanced.

After expiry, a full rebuild of the same revision can resume a single empty
prerelease draft when its target matches and current tags produce the exact
draft tag. A draft with files requires a verified candidate manifest. If
`candidate.empty_draft_allocation_changed` appears and the original artifact
is gone, leave the draft untouched and use a new reviewed dev revision for
the next candidate. Never assign a second version to the interrupted revision.

## Contract tests

The composite action exports path and SHA-256 pairs for Builder, Publisher,
Contracts and Fixture. Run [contracts.yml](contracts.yml) as described in
[the release guide](../../../release/cli-candidate.md#validation-status).
The private test PATH contains only PipeLang process doubles for Go and gh.
The tests run real jq projections and verify operation order, including lost
responses, remote state changes, and retries. Python 3 remains necessary for
the two temporary customer compatibility scripts exercised by the CLI smoke
test. Neither the publisher nor the test driver uses a Python entry point.
