# Windows MSI (WiX 3)

Builds **`dockpipe_<version>_windows_amd64.msi`**: per-user install to `%LOCALAPPDATA%\dockpipe`, appends that directory to the **user** `PATH` (no admin for silent install), and includes **Dockpipe** by default in release builds, with the full Qt runtime and a per-user Start Menu shortcut. The GUI shell remains an optional MSI feature; the CLI is required.

## Release pipeline (optional)

**Push to `master`:** the GitHub **Release** workflow builds the MSI when the committed marker file **`workflows/package/windows-msi/assets/SHIP_MSI`** is present. This repository now keeps that marker checked in so normal releases publish **`dockpipe_<version>_windows_amd64.msi`** alongside the zip.

**Manual `workflow_dispatch`:** use input **`build_msi`** (default **true**).

## Local producers and packaging

Use the separate CLI, desktop and MSI workflows with an admitted Go toolchain, Qt 6.10.3, Browser SDK and WiX 3.14. The MSI packager accepts produced files; it does not compile the CLI or download a catalog.

```powershell
python workflows/shared/launch.py workflows/build/cli/config.yml -- --version 0.6.0 --target windows/amd64 --worker-host --output bin/dockpipe.exe
python workflows/shared/launch.py workflows/build/desktop/windows.yml -- -Version 0.6.0 -StageDir bin/desktop-stage
python workflows/shared/launch.py workflows/package/windows-msi/config.yml -- -Version 0.6.0 -SourceExe bin/dockpipe.exe -LauncherStageDir bin/desktop-stage -OutDir bin/msi-dist -WixRoot C:/tools/wix314
```

Omit `-LauncherStageDir` for an explicit CLI-only MSI. Both variants include
`dockpipe-worker.exe`, which starts the scheduled worker without a console window.
The packager reads it beside `-SourceExe` by default. Use `-WorkerHost` when it is
staged separately. A catalog store is optional and can be passed as `-PackageStoreDir`.

For a native ARM64 CLI-only MSI, build the CLI and worker host with
`--target windows/arm64 --worker-host`, then pass `-Architecture arm64` to the
same MSI workflow. WiX produces `dockpipe_<version>_windows_arm64.msi`.
The packager checks the PE architecture of the native entry points.
An equal-version MSI in the same install scope must be removed before that
ARM64 package can be installed. The ARM64 GUI still needs its matching pinned
Browser SDK and Qt runtime. The default release pipeline builds the amd64 MSI.

To build a separate boot-worker MSI, pass `-BootWorker` and the target
`-Architecture` with just the built CLI. It produces
`dockpipe-boot-worker_<version>_windows_<architecture>.msi` and installs the
service executable under `Program Files\Dockpipe Worker`. This package has
its own upgrade family. The desktop install and `PATH` are independent.

Run `assets/scripts/smoke-test.ps1 -MsiPath <path> -ExpectBootWorker` on a clean,
elevated Windows test lane to verify installation, removal, and that the
installed CLI advertises `remote worker-service --state`. The MSI also
installs `Register-BootWorker.ps1`. After pairing the standard worker account,
ensure the account has the Windows **Log on as a service** right and wait for
its current workflows to finish. Run this script from elevated 64-bit Windows
PowerShell with the state path from `dockpipe remote info` for that account.
Windows authenticates the service account, and the service validates its private
pairing. Site policy controls the logon right.
[Windows service account requirements](https://learn.microsoft.com/en-us/windows/win32/ad/installing-a-service-on-a-host-computer).

To upgrade a registered boot worker, wait for its current workflows to finish,
obtain the expected SHA-256 digest from the trusted Dockpipe release or build
receipt, and run the installed script from elevated 64-bit Windows PowerShell.

```powershell
.\Update-BootWorker.ps1 -MsiPath <newer-boot-worker-msi> -ExpectedSha256 <sha256>
```

The script verifies the digest of the protected staged copy before Windows
Installer opens it. It stops the service for installation and preserves the
service account and startup mode.
Exit code `3010` means Windows needs a reboot to complete the upgrade. The
script leaves the existing automatic service stopped until that reboot.

If the updater is interrupted, rerun it with the same verified MSI. It can
restore the previous worker before installation began or finish restoring
automatic startup after it had verified the new installation. If Windows
Installer reports another transaction in progress, wait for that transaction
to finish before rerunning the updater to verify and restore the previous
worker. Drain workflows again before upgrading a recovered worker. If the
installer outcome was unknown when the updater stopped, it leaves the service
under Manual startup. Inspect Windows Installer and the installed worker
before restoring service, and clear the `PendingUpgrade` registry value under
`HKLM:\SOFTWARE\DockpipeBootWorkerSetup` only after recovery is confirmed.
Finish interrupted registration before starting an upgrade. Finish interrupted
upgrade recovery before running registration again. If both records are present,
inspect the worker and Windows Installer before clearing either record.

To remove a registered worker, wait for active workflows to finish. The MSI
blocks direct uninstall while `DockpipeWorker` is registered. In elevated
Windows PowerShell, remove that service before uninstalling the MSI.

```powershell
Stop-Service -Name DockpipeWorker
sc.exe delete DockpipeWorker
```

Confirm Windows has removed `DockpipeWorker`, then uninstall Dockpipe Boot
Worker. If you are retiring this installation permanently, confirm the
service and MSI are both gone and Windows Installer has no pending transaction
or reboot before removing any remaining upgrade journal.

```powershell
Remove-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\DockpipeBootWorkerSetup' -Name PendingUpgrade
```

The pairing stays in the original private state directory. To resume use of
the previous scheduled worker, re-enable its task after service removal.

To bundle Windows administrator input, supply `-DesktopInputService`,
`-DesktopInputHelper`, and `-DesktopInputNotices` from the signed native desktop
provider build. This variant installs to Program Files on Windows 11 and
requires administrator permission. Windows verifies the signatures of the CLI,
background worker host, service and helper before packaging. To select this
variant in the release entrypoints, set `DOCKPIPE_WINDOWS_DESKTOP_INPUT_STAGE`
for both build and smoke. The directory must contain `dockpipe.exe`,
`dockpipe-worker.exe`, `dockpipe-desktop-input-service.exe`,
`dockpipe-desktop-input-helper.exe`, and `THIRD-PARTY-NOTICES.txt`.

The bundled service uses the existing protected desktop input configuration so an
upgrade can keep the machine's enrollment. It is registered for automatic
startup and the MSI can install before the machine is enrolled. The system-owned
`DockpipeDesktopInput\worker-registration.json` in ProgramData binds the
ordinary worker and optional sender to the paired Windows user and signed
installed binaries. Those processes start after that user signs in. The
administrator input helper uses its existing authorization. Fresh installation
and upgrade verification must cover protected registration, both processes
returning after sign-in, and retirement of the exact previous task registrations.

When a GUI shell payload is supplied, **Dockpipe** is a separate MSI feature. Silent installs can select `ADDLOCAL=MainFeature` for the CLI alone. Native Windows smoke tests exercise the installed GUI shell, feature removal/restoration and uninstall; PowerShell parameter checks on another host do not qualify installation.

## CI

The **`build-msi`** job in **`.github/workflows/release.yml`** runs on **`windows-latest`** only (WiX does not run on Linux). It downloads **`wix314-binaries.zip`**, expands it under **`RUNNER_TEMP`**, and passes that folder as **`-WixRoot`**. **`build.ps1`** also supports an installed WiX layout with **`bin\candle.exe`**. **`GITHUB_ENV`** is avoided for WiX paths.

That job now also runs **`smoke-test.ps1`** to verify silent per-user install, direct execution of the installed **`dockpipe.exe`**, and silent uninstall before publishing the artifact. Release builds require the GUI shell payload. The smoke test also verifies **`dockpipe-launcher.exe`**, **`Qt6Core.dll`**, **`platforms\qwindows.dll`**, and the Start Menu shortcut.

For the machine-wide bundle, use an elevated Windows 11 session to run the
smoke test with `-ExpectDesktopInput`. It verifies the Program Files payload,
machine PATH, common Start Menu shortcut, and service registration and removal.

CI builds the native GUI shell with Qt 6.10.3 and `windeployqt`. Native smoke
starts the installed Qt app, checks its sibling CLI and the background worker
executable, exercises GUI shell feature removal/restoration, and uninstalls.
Portable ZIPs include the CLI and background worker host. These native checks
must pass on Windows.

The MSI job verifies WiX 3.14.1 against its pinned SHA-256 before extracting
it. For the release CLI that provides the boot-worker command, the integrated
release job sets `DOCKPIPE_WINDOWS_BOOT_WORKER_QUALIFICATION=1` to build and
smoke-test the amd64 boot-worker MSI. The candidate is available in the workflow run as
`qualification-windows-boot-worker-amd64`. This separate artifact supports
enrolled-worker migration and boot testing. The public release assembles the
desktop MSI from the signed release artifact.

### Azure Artifact Signing

Staging and production publication sign the desktop MSI in a dedicated Windows
job after packaging and the install smoke test. That job uses GitHub OIDC and
checks for a trusted Authenticode signature with a timestamp before uploading
the MSI for release assembly and hashing. Manual dry runs build and exercise
the MSI without signing. The boot-worker qualification artifact is separate.

Configure `windows-signing-staging` for the `staging` branch and
`windows-signing-production` for `master`. Each GitHub environment uses its
own Entra application with a federated credential for that environment.
Match the subject format reported by the repository’s OIDC settings. Grant
each application **Artifact Signing Certificate Profile Signer** on the
Public Trust profile it uses. An Azure Basic account can use one shared
Public Trust profile for both environments.

Set these GitHub environment secrets to the values for the corresponding
application, account, and profile. The endpoint must match the account region.

| Secret | Value |
| --- | --- |
| `AZURE_SIGNING_CLIENT_ID` | Entra application client ID |
| `AZURE_SIGNING_TENANT_ID` | Entra tenant ID |
| `AZURE_SIGNING_ENDPOINT` | Regional Artifact Signing endpoint |
| `AZURE_SIGNING_ACCOUNT` | Artifact Signing account name |
| `AZURE_SIGNING_PROFILE` | Public Trust certificate profile name |

To verify the published installer on Windows, run
`Get-AuthenticodeSignature -LiteralPath <msi>` and check for `Valid`, the
publisher’s signer certificate, and a timestamp certificate.
