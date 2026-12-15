# Homebrew release publication

The [release workflow](../../../.github/workflows/release.yml) calls the
[Homebrew workflow](../../../.github/workflows/homebrew-staging.yml) after the
corresponding package publisher succeeds. Staging uses the complete candidate
ID. Production uses the allocated release version. Both values come from the
release metadata job. Dry runs, forks and PRs cannot update the tap.

The first successful Homebrew publication creates an independent history on
`homebrew-tap` in the Dockpipe repository. Each channel appears on its first
successful publication. The branch contains generated files only. Reserve it
for the publisher and restrict other writers with repository rules before
directing users to the tap. Keep the application branches protected.

| Source | CLI formula | Desktop cask |
| --- | --- | --- |
| staging | dockpipe-staging | dockpipe-desktop-staging |
| master | dockpipe | dockpipe-desktop |

The publisher checks the runtime pointer, source commit, manifest and SHA256SUMS
against the GitHub release and its four macOS asset digests. Both Mac architectures
install and test the generated files before publication. The write job regenerates
them from the public release and compares the exact bytes with the tested artifact.
It updates the pair in one fast-forward, preserving the other channel. A retry
of identical content makes no commit. Older versions and changed bytes for an
existing version fail. No release numbers are maintained on source branches.

If a job fails after package publication, rerun the failed Homebrew jobs on
the original run while that release is still current. A newer publication takes
precedence. Do not rebuild or republish packages to retry a tap update.

## Cutover

Check the published branch and test the [one-time setup](../../../docs/install.md#homebrew-tap-setup)
on a Mac. Verify both a fresh install and an upgrade from the old tap. Keep
the old tap available until the replacement is verified. Retire its scheduler
separately. The built-in publisher uses no polling or cross-repository access.

## Native worker upgrade

The publisher validates each platform's native worker record against its
verified cask ZIP digest. Matching releases add a `postflight_steps` invocation
of the installed app relative to Homebrew's selected app directory. Older
releases without the headless contract omit that invocation. The app checks
release metadata independently before any service action. Per-package errors
are reported to the operator without reverting the cask or successful packages.
See [native package upgrades](../../../docs/packages/native-worker-sdk.md#upgrading-registered-packages).
