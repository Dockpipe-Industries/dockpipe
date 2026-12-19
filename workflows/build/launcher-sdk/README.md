# Launcher SDK qualification

The [PipeLang producer](../../shared/cli-candidate/src/SdkBuilder.pipe) targets
Linux amd64. Prepare the [pinned tools](../../publish/shared/README.md) with
`contracts: sdk`, Qt 6.10.3 and the [attested Browser SDK](../../dependencies/browser-sdk/assets/prepare-browser-sdk.md).
Use a compiler matching the Browser SDK pin. Both output paths must be fresh,
separate absolute paths outside the checkout.

```sh
export GITHUB_WORKSPACE="$PWD"
export BROWSER_SDK_PREFIX
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/build/launcher-sdk/contracts.yml
"$CLI_CANDIDATE_RUNNER" --no-vault --no-op-inject --no-compile-deps --workdir "$PWD" \
  --workflow-file workflows/build/launcher-sdk/config.yml -- \
  --source-root "$PWD" --development-source --qt-root "$QT_ROOT" \
  --browser-sdk "$BROWSER_SDK_PREFIX" --work-directory "$WORK" --output "$OUTPUT"
```

The producer rechecks the browser prefix, compiler and source identity, verifies
allocated ELF bytes, build ID and exports across stripping, and builds a consumer
after relocation. It fixes Qt resource timestamps and emits a deterministic
regular-file tarball, file inventory and release receipt. A committed build
uses `--source-sha` with the exact commit instead of `--development-source`.
The publisher rejects development receipts.

The install inventory uses physical paths, sorted by UTF-8 bytes. Only file
aliases resolving to a regular file under the install prefix are flattened.
The producer enforces 4,096 entries and 512 MiB of uncompressed payload before
reading contents. PipeLang.Archives 0.2.0 streams the archive, then inflates
and checks every header, payload and padding byte against the requested
members. The producer rechecks the inventory, modes, resolved paths and
digests before writing the manifest. A changed input aborts the delivery.

The build job receives four individual tools from the contract job. Their
ordered filename and SHA-256 inventory must match the job output before the
tools are enabled. No release archive is used to bootstrap a producer.

## Native archive qualification

The archive step can run on Apple Silicon and Windows x64 against the same
Linux amd64 install tree. Use the original file bytes and materialize aliases
as regular files for transfers that cannot preserve symbolic links. Windows
has no portable Unix permission bits. The Linux Launcher payload therefore
assigns 0755 to `bin/dockpipe-terminal-host`, `bin/dockpipe-workspace-reader` and `share/DockPipeLauncherSDK/tools/elf-artifacts`
on that host and 0644 elsewhere. Review this list when adding executable
payloads. Unix hosts continue to use the physical file modes.

PipeLang.Json renders the bounded, ASCII-escaped file manifest with sorted
schema fields and one final newline. Verify its digest alongside the archive.
The Linux Qt build, ABI checks and SDK release receipt remain separate.

## ELF audit and debug separation

The Linux amd64 SDK installs the compiled PipeLang helper at
`share/DockPipeLauncherSDK/tools/elf-artifacts`. The helper calls GNU
binutils and coreutils. Supply absolute paths and a UTF-8 file containing
one exact dynamic export per line. Order is immaterial. Duplicates fail.
Use fresh, distinct output paths and keep the private directory restricted.

```sh
export PIPELANG_APPLICATION_STEPS=33554432
tool="$SDK/share/DockPipeLauncherSDK/tools/elf-artifacts"
"$tool" audit "$PWD/build/libexample.so" "$PWD/exports.txt"
"$tool" split "$PWD/build/libexample.so" "$PWD/exports.txt" \
  "$PWD/runtime/libexample.so" "$PWD/private/libexample.debug"
"$tool" audit-public "$PWD/runtime/libexample.so" "$PWD/exports.txt"
```

Use exit status zero and parse the JSON on stdout. The public audit also
rejects private symbol and debug sections. The split checks the unique GNU
build ID, exact exports, allocated section metadata and SHA-256 digests.
A NOBITS section carries metadata without a payload digest. The debug file
is private and the runtime includes its GNU debug link.

For local production, use the CLI builder action with `contracts: sdk`.
Keep `CLI_ELFARTIFACTS_BIN` and `CLI_ELFARTIFACTS_SHA256` from that setup
alongside the other verified tool inputs. The ForgePipe attestation job
selects `contracts: elf` to compile only the audit helper.

The example sets the same bounded evaluation budget as the producer. Large
symbol tables can exceed PipeLang's default. The helper limits each GNU
tool invocation to 60 seconds and 1 MiB of stdout. Its receipt must also
fit 1 MiB. Allocated byte ranges must fit signed 32-bit file offsets.
Include those limits when evaluating an additional SDK target.
