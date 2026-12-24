# Desktop distribution

Desktop means **GUI shell plus CLI**. Headless servers and CI continue to use the
CLI packages. See [the installation guide](../../../docs/install.md) for user
choices.

The desktop consumes the independently published Spatial-Web Browser SDK 0.1.0.
Set `DOCKPIPE_BROWSER_SDK` to a prefix prepared by
[`prepare-browser-sdk.py`](../../dependencies/browser-sdk/assets/prepare-browser-sdk.md) from the committed
`workflows/dependencies/browser-sdk/assets/spatialweb-browser.lock.json`. Every builder reads back its
receipt, unchanged lock hash and installed file inventory before using its CMake
package. Desktop payloads contain the Browser shared library and license notices;
SDK headers, CMake packages and import libraries remain build inputs. The bounded
`dockpipe-workspace-reader` process ships beside the actual GUI shell executable.

Native amd64 DEBs bundle Qt 6.10.3 on Ubuntu 22.04 with glibc ceiling 2.35.
ARM64 uses an explicit Ubuntu 24.04 builder, matching Qt 6.10.3 ARM64 kit and glibc
ceiling 2.39. It requires Ubuntu 24.04 or a compatible newer runtime. Both bundle
Qt plugins and WebEngine helper/resources/locales; `dpkg-shlibdeps` resolves the
remaining distribution libraries. This change does not qualify ARM64 ForgePipe or
Cockpit. macOS and Windows deploy the matching Qt runtime using native tools.
Flatpak consumes the same public binary SDK and verifies the actual KDE SDK and
BaseApp Core/WebEngine patch versions before building; a `6.10` branch name alone
is insufficient. A mismatch requires a separately qualified SDK built in the
Spatial-Web repository, without embedding its source in Dockpipe.

| Target | Desktop artifact | Contents |
| --- | --- | --- |
| macOS arm64 / amd64 | `dockpipe-desktop_VERSION_darwin_ARCH.dmg` | Apple Installer package: `/Applications/DockPipe.app` plus `/usr/local/bin/dockpipe` symlink |
| macOS Homebrew | `dockpipe-desktop_VERSION_darwin_ARCH.zip` | Same self-contained app; cask depends on the CLI formula |
| Ubuntu 22.04 / 24.04 and Debian 12 / 13 amd64; Pop!_OS 22.04 | `dockpipe-desktop_VERSION_amd64.deb` | GUI shell, private Qt 6.10.3 runtime, icons, menu entry and exact-version CLI dependency |
| Ubuntu 24.04 arm64 | `dockpipe-desktop_VERSION_arm64.deb` | GUI shell, Browser SDK, private Qt 6.10.3 runtime; glibc 2.39 baseline; ForgePipe/Cockpit remain unqualified |
| Windows amd64 | `dockpipe_VERSION_windows_amd64.msi` | CLI, core package, deployed Qt GUI shell and Start menu shortcut; GUI shell selected by default |
| Linux amd64 Flatpak (staging) | `dockpipe-desktop_VERSION_linux_amd64.flatpak` | GUI shell, CLI, core and container clients; requires KDE Platform 6.10; optional packages use a separate runtime-specific store |

The macOS app contains the CLI in `Contents/Helpers`, a wrapper in `Contents/MacOS`,
and only the required core package in `Contents/Resources/share/dockpipe`. The wrapper
sets the existing `DOCKPIPE_SYSTEM_ROOT` only when unset. User data retains its
normal location; no engine-specific macOS app knowledge is needed. GUI shell
discovery preserves explicit `DOCKPIPE_BIN` and repository development binaries,
then checks its sibling CLI before falling back to PATH.

## Native builds and checks

First run `python3 workflows/shared/launch.py workflows/build/platform/config.yml -- VERSION` on the target host.
On Linux, run `bash workflows/build/desktop/assets/scripts/build-linux.sh VERSION release/artifacts`.
It requires Docker and builds natively in Ubuntu 22.04. On amd64 the image installs
the pinned Qt 6.10.3 `gcc_64` SDK using `install-linux-qt.sh`, also used by native
SDK consumers through `DOCKPIPE_QT_ROOT`. ARM64 retains distribution Qt 6.2. The
official modern ARM64 Qt binaries require a newer glibc and do not establish an
Ubuntu 22.04 ARM64 SDK baseline. Do not infer native Cockpit or ForgePipe support
from a successful ARM64 GUI shell build.

The pinned Qt image plugins also carry the admitted builder's `libjpeg.so.8` and
`libtiff.so.5` compatibility ABIs with their copyright and source-package notices.
These private libraries avoid unavailable distribution package names; other
dependencies remain distribution-owned.

The amd64 deployer checks every ELF against the Ubuntu 22.04 glibc ceiling,
collects the linked SDK library closure and runtime plugins, and uses relative
RPATHs and `qt.conf` under `/usr/lib/dockpipe`. It never copies SDK source, headers,
examples or CMake files into the DEB. The package includes Qt license texts,
upstream SPDX inventories and source references. Every deployed ELF participates
in `dpkg-shlibdeps`; bundled SONAMEs resolve to this package rather than distro Qt.
The installed-runtime check verifies hashes, dependency resolution, Qt isolation
and absence of debug sections.

Native desktop compilation defaults to two workers. Set
`DOCKPIPE_NATIVE_BUILD_JOBS` to a value from one through four to tune CMake
compilation. Public GitHub-hosted Linux, Windows, and Intel macOS release jobs
request four workers. Windows uses Ninja from the Visual Studio environment
when available and falls back to serial NMake. ARM64 macOS release jobs and
the controlled layout diagnostic use two workers.

Linux desktop release builds can set `DOCKPIPE_NATIVE_TEST_JOBS` to one or two.
Public GitHub-hosted Linux amd64 jobs request two CTest workers. Other release
runners keep serial execution. The Linux suite still uses its X11 compositor,
and the terminal idle CPU and dashboard latency checks each run alone.

Native Linux amd64 Release builds retain optimized private symbols before stripping
the public GUI shell and UI library. Set `DOCKPIPE_PRIVATE_DEBUG_DIR` to private storage
outside the artifact directory; the default is the sibling `ARTIFACT_DIRECTORY.private-debug`.
Keep this directory private and retain it alongside the matching release. It is
not an upload or publication input. Qt's vendor runtime arrives separately;
this process does not manufacture upstream private debugging symbols.

The all-inclusive amd64 release lane sets `DOCKPIPE_BUILD_COCKPIT=1` and supplies
the attested `DOCKPIPE_FORGEPIPE_SDK` plus the already-built CLI. The SDK is mounted
read-only, and Cockpit uses the same CMake build and Qt toolchain as the GUI shell.
Its package-owned producer qualifies native rendering and emits a separate
`cockpit-store`; the desktop DEB still contains the GUI shell and runtime only.
On macOS, run `bash workflows/build/desktop/assets/scripts/build-unix.sh VERSION release/artifacts`
with CMake and Qt 6.10.3 including WebEngine, WebChannel and Positioning modules,
with deployment target macOS 13.
The macOS packager verifies each newly created DMG before publishing its final
filename. `macos/verify-dmg.sh` retries the same image only when `hdiutil` exits 1
with the exact observed “Resource temporarily unavailable” diagnostic, at most
three times with two- and four-second delays. Corruption, other errors and
cancellation remain failures. Failed attempts retain their diagnostic logs; the
helper does not detach volumes or terminate DiskImages services. Each synchronous
`hdiutil` command remains under its caller's timeout and cancellation: the native
CI fixture has a three-minute step deadline within a thirty-minute job, and the
release packager runs under its build job's deadline. Direct callers must provide
their own process lifetime boundary; the helper bounds retries, not command time.

Windows uses `build-windows.ps1` with Visual
Studio 2022, the same Qt modules and `windeployqt`, then the existing WiX MSI builder.
The native deployment scripts reject missing WebEngine helper/resources/locales.
macOS signs the renderer with Qt's supplied entitlements and preserves them when
signing the enclosing app, following [Qt's WebEngine deployment guide](https://doc.qt.io/qt-6.10/qtwebengine-deploying.html).

`smoke.py` runs the installed GUI shell's `--check-installation` diagnostic outside
the checkout, with isolated user directories and no injected CLI override. It
verifies Qt loads, the selected CLI runs, CLI and GUI shell versions match, and the
actual window stays running. `dockpipe-launcher --version` reports the generated
release version without requiring a display server.
On disposable macOS CI runners, `smoke-unix.sh` mounts the DMG, uses Apple's real
Installer, runs a host workflow through the installed CLI, checks the desktop,
and exercises a second installation. It refuses that system-install test outside
GitHub Actions. `smoke-linux.sh VERSION [ARTIFACT_DIRECTORY]` installs the same CLI
and GUI shell DEBs with APT in clean Ubuntu 22.04/24.04 and Debian 12/13
containers on amd64, and Ubuntu 24.04 on ARM64. Each runtime container starts
without the build toolchain or preinstalled Qt. The smoke test checks runtime
closure and licenses, dependency resolution, core-only inventory, GUI shell
startup, a host workflow, and desktop removal preserving the CLI.
Public GitHub-hosted release jobs run up to two distributions at once.
Set `DOCKPIPE_LINUX_SMOKE_JOBS` from one to four to adjust local concurrency.
The script defaults to one worker, and each distribution must pass.
An additional native Qt probe loads a page and executes JavaScript through the installed
WebEngine helper. Docker build tests and this probe disable Chromium's inner
sandbox only inside disposable test containers, whose namespace restrictions
prevent that sandbox from starting. Installed desktop settings are unchanged;
these checks do not qualify the browser's inner sandbox on a normal desktop.
Windows smoke installs the real MSI, checks the app/CLI, modifies the GUI shell
feature and uninstalls. Homebrew separately tests formula/cask installation and
cask removal on both Mac architectures before updating the tap.

Published staging Linux desktop artifacts include DEBs and the
[Flatpak GUI shell and CLI bundle](../flatpak/README.md), with separate on-demand
runtime-compatible packages. The Flatpak bundle is available from the staging
package host; this does not establish Bazzite/Pipeon or full Podman/SELinux support.
See [Flatpak installation and manual updates](../../../docs/install.md#flatpak-desktop-linux-amd64).
Do not put the glibc Qt binary into
an Alpine package. Other Linux package formats and portable archives remain CLI
options. Native Mac/Windows installation proof cannot be inferred from a Linux
cross-build or script fixture test.

## macOS signing and notarization

The native builder supports these references to an already provisioned keychain:

- `DOCKPIPE_MAC_APP_IDENTITY`: Developer ID Application signing identity.
- `DOCKPIPE_MAC_INSTALLER_IDENTITY`: Developer ID Installer signing identity.
- `DOCKPIPE_MAC_NOTARY_PROFILE`: saved `notarytool` keychain profile.

For local notarization, build the policy on Apple Silicon before using the profile.
Use an absolute output path in a private directory.

```bash
policy_dir="$(mktemp -d)"
export DOCKPIPE_MAC_SIGNING_POLICY="$policy_dir/signing-policy"
bash workflows/package/macos/assets/scripts/build-signing-policy.sh "$DOCKPIPE_MAC_SIGNING_POLICY"
```

The builder verifies a pinned PipeLang SDK archive and the versioned
`PipeLang.Signing` 0.1.0 descriptor and sources from an immutable SDK commit.
The SDK selects each Developer ID and gates ticket operations on acceptance.
Dockpipe's `workflows/package/macos/assets/policy/src/Entry.pipe` defines helper
identifiers, target types and release order. The platform adapters handle keychain
access, files and native tools. A failed policy build or decision stops signing.

The Release workflow builds and smoke-tests ad-hoc packages without credentials.
Ordinary dry runs stop at that level. For publication and signed staging tests, a separate GitHub-hosted job
downloads each architecture's unsigned inputs. Only the signed outputs enter
release assembly, checksums, native worker image records and Homebrew.
The signer uses a temporary keychain, signs nested code before its parent
and submits the standalone CLI, app, installer and DMG to Apple. The CLI ships
as a tarball after acceptance. The app, PKG and DMG carry validated tickets.
Apple Silicon runners compile and test the policy before the secret-bearing step.
They check the input architecture with `lipo` and sign both architectures without
running the candidates. Separate Intel and Apple Silicon runners download the
signed outputs and test the CLI and installer without signing credentials.
Failure on either architecture blocks publication.

Configure the following on both GitHub environments. Restrict
`macos-signing-staging` to the `staging` branch and `macos-signing-production`
to `master`. Protect edits to release workflows and signing scripts on both
branches. Environment access applies to every workflow targeting that environment
on an allowed branch.

| Environment setting | Value |
| --- | --- |
| Variables `APPLE_TEAM_ID`, `APPLE_KEY_ID`, `APPLE_ISSUER_ID` | Developer team and App Store Connect team key identifiers |
| Secrets `APPLE_APPLICATION_P12`, `APPLE_INSTALLER_P12` | Single-line base64 of each password-protected Developer ID export |
| Secrets `APPLE_APPLICATION_PASSWORD`, `APPLE_INSTALLER_PASSWORD` | Respective raw export passwords |
| Secret `APPLE_NOTARY_P8` | Single-line base64 of the App Store Connect team private key |

Validate a staging release on Intel and Apple Silicon before promotion. Check
Apple submission IDs, installed upgrades and the Homebrew smoke results.
For a nonpublishing Apple test, dispatch Release on the protected `staging`
branch with `dry_run=true` and `test_macos_signing=true`. Leave diagnostics
and package display qualification off. This submits real software to Apple and
uses the staging signing environment. The release, R2 and Homebrew publication
jobs remain disabled. Ordinary dry runs do not qualify a signed release.

Qt deployment follows [Qt's macOS deployment guide](https://doc.qt.io/qt-6/macos-deployment.html).
The [Homebrew cask](../../publish/homebrew/README.md) uses an app artifact and formula
dependency as documented in the [Cask Cookbook](https://docs.brew.sh/Cask-Cookbook).
Dynamic Qt license notices are included in the amd64 Linux, macOS and Windows payloads.

## Ownership, updates and removal

The direct macOS installer refuses foreign CLI links/files, an Apple Silicon
Homebrew command, or an existing app without its package receipt. Use the cask
when Homebrew already manages Dockpipe. Do not mix a cask-managed app and a
package-managed app. Re-running the direct installer updates its managed app
and link. It does not install a daemon or change user data.

For a direct-installer removal, first verify the receipt with
`pkgutil --pkg-info com.dockpipe.desktop` and verify that
`readlink /usr/local/bin/dockpipe` reports
`/Applications/DockPipe.app/Contents/MacOS/dockpipe-cli`. Remove that link and
`/Applications/DockPipe.app` with administrator permission, then run
`sudo pkgutil --forget com.dockpipe.desktop`. Do not remove a command managed by
another installer. For Homebrew use `brew uninstall --cask dockpipe-desktop` or
`brew uninstall --cask dockpipe-desktop-staging` for your channel.
The CLI formula remains unless separately removed. All methods retain user data.

## Activation order

1. Run the new release matrix as a dry run and inspect native desktop results.
2. Configure and qualify Apple signing before presenting DMGs as normal public
   desktop downloads; staging outputs must retain their qualification status.
3. Publish a candidate containing the desktop artifacts and complete checksums.
4. Confirm the automatic Homebrew job passes both native checks and publishes
   the matching formula and cask together on the `homebrew-tap` branch.

No live tap or release update is performed by editing these source files.

## Native symbol boundaries

Before macOS signing, the producer explicitly strips only Dockpipe's GUI shell
and host UI dylib, verifies that required external symbols remain unchanged,
and rejects debug sections or private defined symbols. Apple strip may insert
its synthetic `radr://5614542` loader marker; the audit recognizes it only at
symbol index zero with the exact Mach-O type, fields and indirect-symbol-table
preconditions, and records it separately from private symbols. The app carries
`Contents/Resources/dockpipe-native-symbol-audit.json`; its hashes identify the
stripped binaries before signing changes their bytes. Third-party runtime
libraries retain their existing deployment and licensing rules.

The Windows producer rejects PDBs, object files, import libraries and other
private compiler intermediates anywhere in the desktop stage before the MSI
harvests it. Release builds do not enable compiler/linker debug output.


## Browser SDK consumer verification

`browser-runtime.py --sdk PREFIX --platform PLATFORM` validates the prepared
prefix against the committed lock. `--runtime DIR --licenses DIR` copies only the
selected shared library aliases and installed Browser notices. Native Linux uses
the same validator before following ELF dependencies into its private Qt closure.
The SDK prefix is mounted read-only in Docker and Flatpak builds.

Native Linux desktop release builds require the Browser SDK's isolated-session
API at configure time. The installed DEB smoke test starts the packaged
launcher’s Remote Browser helper on X11. It requires the helper to authenticate
to a loopback proxy, load a page at a remote-only hostname, execute the page's
JavaScript, and exit after the parent closes its input.

Flatpak records `browser-abi.txt` from the selected KDE SDK, tests the built
consumer, then checks Browser dependency resolution and the workspace-reader in
the smaller Platform without the SDK mount. Native installed smoke likewise
invokes the adjacent reader against an isolated temporary directory. These source
gates require native matrix execution before claiming released platform parity.
Network-free packaging tests: `python3 -B -m unittest discover -s
workflows/dependencies/browser-sdk/tests -p test_browser_runtime.py -v`.

## Native worker provenance

For macOS releases the build records the exact release API tag URL, source
revision and architecture from the publishing workflow. Release assembly hashes
the two final executables in each cask archive and records those digests and
the archive digest under `native_workers` in the release manifest. The host
verifies this data on upgrades. A build without release coordinates cannot
automatically approve replacement images. See the
[native SDK contract](../../../docs/packages/native-worker-sdk.md#upgrading-registered-packages).
