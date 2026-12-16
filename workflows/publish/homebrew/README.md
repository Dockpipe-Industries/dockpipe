# Homebrew staging tap

Dockpipe serves the [CLI formula](../../../Formula/dockpipe-staging.rb) and
[desktop cask](../../../Casks/dockpipe-desktop-staging.rb) from the root of
its default branch. See [installation and migration](../../../docs/install.md)
for the explicit remote. Keep the tap name so the cask reuses the CLI.
The stable formula stub in assets is unpublished.

## Review an update

[Homebrew staging](../../../.github/workflows/homebrew-staging.yml) runs from
master after successful staging CI. For recovery, run it manually on master.
Set the Actions variable `HOMEBREW_SYNC_ENABLED` to `true` to opt in to both
triggers. Leave it unset or set it to `false` to pause new proposals. PR tests
remain read-only and run independently of this setting. Only enable proposals
after reviewing the trusted master workflow and branch protections. GitHub
grants the proposal job repository-wide contents write access, including
unprotected refs and releases. The script limits writes to new proposal refs.

The automatic trigger checks the publication job on the exact run attempt.
Both paths verify the public runtime pointer, release manifest checksum,
staging push and candidate identity. Only a 404 permits the legacy pointer.
A publisher retry must retain the original metadata job and match the prerelease.

PRs targeting dev verify the checked-in pair on Apple Silicon. Other PRs
verify both architectures. A new PR commit cancels superseded PR checks
without interrupting staging syncs.

Intel and Apple Silicon runners test the CLI, desktop, inventory and uninstall
before a write job rechecks the candidate and both files. The repository token
creates a single commit on a new homebrew/<candidate> branch based on dev.
A retry can reuse the same tree and parent. Review any conflicting branch manually.
Open a PR to dev from the job summary. Before merging, match the PR head
SHA to the tested commit in that summary and recheck the candidate against
`packages/runtime/latest.json`. If either changed, qualify a fresh proposal.
For each promotion through staging to master, confirm that both files match
the reviewed pair and rerun checks against the current destination if it moved. The tap changes for users when master advances.
PRs touching the tap also run both native checks with read-only permissions.

## Cutover

The initial files came from Dockpipe-Industries/homebrew-dockpipe at
7cc95c1c419851fc52fde0bd72af51073450ee86. Before announcing the migration,

1. Confirm master serves both files. Test a fresh tap and replacement of an
   existing checkout on a Mac. Verify that the new workflow can qualify an
   update and create a review branch.
2. Disable the old updater, let active runs finish and settle any pending
   updates. Record the final old tap commit and keep it frozen.
3. Compare both files on master with that final commit. Require the same
   candidate in both files and no downgrade. For equal versions verify the
   artifact URLs and checksums match. If master is behind, promote the tested
   pair and repeat the comparison before switching users.
4. Announce the migration and archive the old repository. Remove unused
   cross-repository app settings. Keep the new sync switch.
