# Exact Browser SDK preparation

`prepare-browser-sdk.py` consumes the committed
`workflows/dependencies/browser-sdk/assets/spatialweb-browser.lock.json`. It downloads public immutable
release assets and verifies their publisher attestations; it never chooses a latest
release or resolves a branch. Qt remains separate and must match **6.10.3**.

```bash
python3 workflows/dependencies/browser-sdk/assets/scripts/prepare-browser-sdk.py \
  --lock workflows/dependencies/browser-sdk/assets/spatialweb-browser.lock.json \
  --platform linux-amd64 --output /absolute/new/browser-sdk \
  --receipt /absolute/new/browser-sdk-receipt.json
```

The output prefix and optional receipt file must be fresh. `--local-assets DIR`
uses already downloaded assets while retaining checksum and public attestation
verification for all three files. `gh attestation verify` requires access to public
GitHub attestations. The helper does not use private repository credentials.

The original Spatial-Web lock contains `schema: 1`,
`product: "SpatialWebBrowserSDK"`, an exact `version`, `qt_version: "6.10.3"`,
`source_repository: "Dockpipe-Industries/Spatial-Web"`, the exact 40-character
`source_sha`, `release`, and `platforms`. `release` contains only the source
repository and tag `browser-sdk-<version>-staging.<source_sha>`.

`platforms` must contain exactly `linux-amd64`, `linux-arm64`, `darwin-amd64`,
`darwin-arm64`, and `windows-amd64`. Each entry contains:

- `artifact`, `metadata`, and `file_manifest`: exact `{name, size_bytes, sha256}`
  pins for `<product>-<version>-<platform>.tar.gz`, `.release.json`, and
  `.files.json` respectively.
- `compiler`: exact producer `{id, version}`. Linux uses GNU, macOS AppleClang,
  and Windows MSVC. The lock preserves the full producer compiler version.
- Windows alone also requires `msvc_runtime: "dynamic-release-/MD"`.

Populate this lock from the published candidate's verified assets and compiler
metadata. Dockpipe configures CMake with the exact Browser version from the selected
lock and exports that same version in the Launcher SDK configuration. The native
runtime staging rules support the 0.1.0 and 0.2.0 Browser ABI layouts.

The helper validates metadata, inventory, every archive file, required public
header/CMake package, and rejects Qt/Projection/spatial runtime bundling. Archive
extraction rejects links, special files, duplicate and unsafe portable paths, and
excessive archive, decompressed, metadata, member, or installed sizes. Installation
uses a temporary sibling directory and publishes the fresh prefix only after all
checks pass. Publisher attestations must bind the exact source SHA, dev ref, and
`.github/workflows/browser-sdk.yml` in the selected publisher repository.

The prefix retains the original platform metadata and inventory, unchanged
`consumer-lock.json`, and `consumer-receipt.json`. The same receipt is printed as
JSON and optionally written to `--receipt`. It contains `selected_platform`,
`installed_prefix`, the unchanged full `lock_sha256`, all three selected exact
`pins`, and source/Qt/compiler/release `identity` (plus Windows runtime). Downstream
packaging must compare these values against the selected committed lock and use
the returned prefix; the receipt is evidence, not a replacement for verification.

Network-free boundary tests (only attestation verification is mocked):

```bash
python3 -B -m unittest discover -s workflows/dependencies/browser-sdk/tests \
  -p test_prepare_browser_sdk.py -v
```

## Launcher SDK candidates

When a Browser ABI update requires rebuilding optional packages, the Launcher SDK
workflow can prepare an attested candidate before changing the installed desktop
and Flatpak pins. Commit the candidate's native matrix lock at
`workflows/build/launcher-sdk/assets/spatialweb-browser.lock.json`.
The workflow selects it with `--launcher-sdk`. The build records the selected
lock in its source identity and the publisher verifies the same lock against the
qualification receipt. Once the desktop uses that version, remove the candidate
lock so Launcher SDK publication follows the desktop pin again.

## Extracted PipeBrowser qualification

The committed lock selects the CMake package and publisher. The new native
profile requires `PipeBrowserSDK` version 0.2.0 from
`Dockpipe-Industries/dockpipe-packages`. It exports `PipeBrowser::Browser` through
`PipeBrowser`. The separately attested KDE build exports the same target through
`PipeBrowserFlatpak`. The legacy headers and library filenames remain unchanged.
An unavailable package or mismatched publisher stops the build.

To qualify an installed SDK locally, set `CMAKE_PREFIX_PATH` to the installed
PipeBrowser and Qt prefixes and use a fresh build directory.

```sh
python3 workflows/shared/launch.py workflows/build/desktop-development/config.yml -- \
  --output /tmp/dockpipe-pipebrowser-build \
  --configure-argument=-DDOCKPIPE_USE_PIPEBROWSER=ON \
  --target browser-test
```

This local option is unavailable for release and Launcher SDK builds. Those
builds select the publisher from the verified locks at the existing paths.
Update both native and Flatpak pins from the corresponding immutable releases
before switching distribution. The Launcher SDK records the exact CMake package
and version selected by its own build.
