# Homebrew staging tap

Dockpipe serves the [CLI formula](../../../Formula/dockpipe-staging.rb) and
[desktop cask](../../../Casks/dockpipe-desktop-staging.rb) from the root of
its default branch. See [installation and migration](../../../docs/install.md)
for the explicit remote. Keep the tap name so the cask reuses the CLI.
The stable formula stub in assets is unpublished.

## Review an update

[Homebrew staging](../../../.github/workflows/homebrew-staging.yml) runs from
master after successful staging CI. For recovery, run it manually on master.
The automatic trigger checks the publication job on the exact run attempt.
Both paths verify the public runtime pointer, release manifest checksum,
staging push and candidate identity. Only a 404 permits the legacy pointer.
A publisher retry must retain the original metadata job and match the prerelease.

Intel and Apple Silicon runners test the CLI, desktop, inventory and uninstall
before a write job rechecks the candidate and both files. The repository token
creates a single commit on a new homebrew/<candidate> branch based on dev.
A retry can reuse the same tree and parent. Review any conflicting branch manually.
The job summary links to the comparison. Open a PR to dev there and promote
through staging to master. The tap changes for users when master advances.
PRs touching the tap also run both native checks with read-only permissions.

## Cutover

The initial files came from Dockpipe-Industries/homebrew-dockpipe at
7cc95c1c419851fc52fde0bd72af51073450ee86. Before retiring the old repository,
check that master includes this workflow and a pair at least as new as the old
tap. Test a fresh tap and a remote change on an existing Mac installation.
Confirm the new workflow can qualify an update and publish a review branch.
Then disable the old updater, announce the remote change and archive the old
repository. Remove obsolete cross-repository app settings once unused.
