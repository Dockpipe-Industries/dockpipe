# Branching, CI, and releases

## Model: **`staging` → `master` = ship**

1. **Contributors** (or you) work on **feature branches** or **forks** → open **PR → `staging`**.
2. **Merge to `staging`** when the change is accepted. After green CI, an installable [staging candidate](staging.md) publishes automatically. Continue testing and integrate follow-ups before production. Change **`VERSION`** only to select a new release line or higher numeric floor.
3. When you’re ready to **cut a release**, open **PR `staging` → `master`** (or merge with the same protections). Patch numbers and release notes are generated; the ship PR does not need a version-named notes file.
4. **Merge to `master`** → **Release** workflow runs: artifacts + **GitHub Release** **`vX.Y.Z`**.

**`master`** is **the released line**. **`staging`** holds “next release” integration until you ship.

The current maintainer promotion path is **`js/pipelang` → `js/dev` → `dev` → `staging` → `master`**. Intermediate branches are for integration and qualification; production release publication runs only from `master`.

There is **no separate “push a tag to release”** step for normal flow — the tag is created as part of the GitHub Release. (You can still use **Release → Run workflow** manually for dry-runs.)

### Vetting: PRs only (no direct pushes to `staging` / `master`)

**Use pull requests** instead of pushing straight to protected branches. Typical setup:

- **Outside contributors:** **fork** → **PR → `staging`**.
- **Maintainers:** **feature branch** → **PR → `staging`** (same as contributors), or whatever your org allows on **`staging`**.
- **Release:** **PR `staging` → `master`** when the changes, user documentation and selected release line are ready — merge triggers **Release**.

Turn off **“allow administrators to bypass”** if you want **your own** changes to use the same PR path.

### Default branch = latest release (no drift)

**`master`** should match **what you last shipped** (and the generated release tag on that branch). **`staging`** may be **ahead** until the next ship PR.

**First-time GitHub Actions:** Manual dispatch requires the workflow on the default branch. The staging push path calls the reusable release workflow from the same commit and can qualify candidates before a production merge.

### Recommended flow

1. **On a feature branch:** **Actions → CI → Run workflow** → pick your branch (full tests; **no** VERSION gate).
2. **PR → `staging`:** CI qualifies the changes; PR descriptions document user-visible outcomes.
3. **On `staging`:** Finalize code and user documentation. Adjust **`VERSION`** if the release line or numeric floor must change.
4. **PR `staging` → `master`:** CI qualifies the ship PR; merging starts **Release** without a separate notes-change gate.
5. **Release dry run:** **Actions → Release → Run workflow** → branch + **dry_run: true**.

### CI change scope

On `dev`, verified documentation and isolated Go or Docker test changes run the
checks for those inputs. Promotion branches and manual full runs execute the full
suite. See the [change scope, baseline, and build-reuse probe](../../docs/ci-efficiency-pilot.md).

### Dependabot

[`.github/dependabot.yml`](../../.github/dependabot.yml) groups weekly Go,
GitHub Actions and npm updates for Wrangler and the VS Code extension into one
version-update PR targeting `dev`. The group allows one open PR at a time.
Leave the Dependabot branch unmodified so the bot can refresh it. If a dependency
needs code changes, qualify the combined changes in a separate integration PR
and close the superseded bot PR. Follow `dev` → `staging` → `master` for promotion.

Dependabot reads its configuration from the repository's default branch, so
configuration changes become active after promotion to `master`. Fork owners
using this routing need a `dev` branch.

**Security updates always target the default branch.** GitHub does not apply
`target-branch` to them. Retarget those PRs to `dev` and update their branches
with the current `dev` before qualification; do not bypass required checks.
See [GitHub's target-branch rules](https://docs.github.com/en/code-security/reference/supply-chain-security/dependabot-options-reference#target-branch).

Pipeon desktop changes also run **Pipeon desktop qualification**, which builds
the locked Rust dependency graph on Linux, macOS, and Windows. The Flatpak
qualification alone does not cover this optional Tauri desktop shell.

---

## GitHub Actions scratch and artifact lifetimes

The repository's build and qualification jobs allocate a unique directory directly
under `RUNNER_TEMP` after checkout. They use it for subprocess temporary files,
downloaded SDKs, native build and installer staging, and local copies of artifacts.
The scratch action removes its own allocation in an always-run post phase after
artifact uploads and later action post steps. After a runner crash before post,
GitHub Actions cleans that runner's temp directory when it next initializes a job.
Sharing one runner work directory between concurrent runner services is outside
this pipeline's recovery contract.

Release, SDK, Marketplace, dev.to, and provenance publication jobs report
scratch cleanup failures as warnings so their results reflect the publication
steps. If a warning appears, check the recorded publication result before
retrying the job.

| Lane | Job-owned files | Retained results |
| --- | --- | --- |
| Linux and Windows CI | Bootstrap downloads, test temporary files, Debian install input, scan receipts and CLI observation bundle | Scan evidence and the successful protected-dev candidate. The compiler and test entry points still use the checkout-built CLI in `src/bin`. |
| Native macOS and Windows qualification | Qt and Browser SDK installs, native builds, test homes and installer probes | Logs and the selected Windows loader diagnostic upload. The M6 admission policy is unchanged. |
| Required Flatpak and optional Catalog | Isolated Flatpak user installation, browser and package tools, exported repo, bundles and runtime evidence | The release bundle is uploaded directly after qualification. Qualification runs retain their existing bundles and selected evidence. GUI and DSM fixtures use short Unix socket paths under `/tmp` and own their cleanup. |
| CLI, Launcher, Display, Go SDK, editor, compiler and ForgePipe artifact jobs | Downloaded inputs, extracted tools, package outputs and restored candidate archives | Candidate or immutable release artifacts, with existing checksum and attestation gates. The Go SDK's locked source checkout uses the checkout action's own lifecycle. |
| Release, dry run and staging publication | Platform packages, Synology image inputs, assembled artifacts and APT staging. Azure signing uses the Actions-managed temp directory directly. | Signed MSI, release inputs, diagnostic uploads, dry-run archives and published releases. Downloads retain their original artifact names and internal layouts. |

Release archives stay available through the last verification, upload, or
publication step. The pinned bootstrap removes its local archive as part of
verified extraction, and Windows packaging removes the WiX archive after
checksum verification and extraction. The Flatpak release path avoids a second
local copy of the bundle.

Go dependencies and compiler caches managed by setup-go, the runner tool cache,
OS package storage, and Docker's daemon-managed images and layers have independent
lifetimes. The scratch action leaves those and the checkout alone. Dockpipe's
project state and user-level runtime storage continue to follow the runtime's
own lifecycle.

The scratch action reports filesystem free bytes before downloads, before
cleanup and after cleanup, identified by run ID, attempt and job. Large build and
publication lanes add a sample after build or restore. These are filesystem
samples, so concurrent jobs can affect the readings and a sample can miss
a short-lived peak. Track hosted samples and downstream restore alongside
the CI performance evidence for [#332](https://github.com/Dockpipe-Industries/dockpipe/issues/332).
The persistent-filesystem regression replays the allocation and post phases
with a failed step and a killed worker, keeps an active sibling allocation
and protected paths intact, and checks a downstream artifact's SHA-256.
[Story #366](https://github.com/Dockpipe-Industries/dockpipe/issues/366)

---

## `VERSION` and generated release notes

- **[`VERSION`](../../VERSION)** — single line, semver **`X.Y.Z`** (no `v` prefix). This selects the major/minor release line and minimum patch. Publication generates the next unused numeric patch across stable and staging tags.
- **`artifacts/RELEASE_NOTES.md` in the release job scratch directory** — generated header containing the exact release tag, source commit, pinned install-guide link and comparison link when a previous tag exists.

The publisher appends GitHub's merged-PR changelog. Production compares from the
preceding stable release tag; staging compares from the latest valid host release
tag. SDK and other product tags are excluded. If no eligible prior host tag exists, no comparison link is emitted and GitHub selects its default changelog range for the first release. Read-only dry runs retain the header
and compare link without requesting the write-permission changelog API.

Keep PR titles and descriptions useful to users and link migration guidance or
known limits where needed. The version allocator validates the numeric **`VERSION`**
floor; a manual patch bump or source notes file is not required.

**Docs-only or chore ship PRs** also receive a generated patch. Their PR descriptions
supply the changelog context rather than a separate per-version Markdown file.

---

## CI and required checks

The **CI** workflow reports **`test`** on Ubuntu and **`test-windows`** on
Windows. Linux covers security scans, Go, Debian packaging, and shell and Docker
integration. Windows covers Go, the pinned package-store composition, and Git
worktree fixtures. Go tests that run use `-count=1` and retain the compiler cache.
Only a successful unfiltered run records the fresh full Go coverage receipt
used to verify unchanged-tree qualification.

The separate **CodeQL** workflow reports **CodeQL (Go)** and **CodeQL (Actions)**.
The native desktop workflow reports **Native desktop host qualification**, which
branch rules require on `dev` and `staging`.

---

## What runs when

| Event | Workflow | What it does |
|--------|-----------|----------------|
| **PR** → **`dev`**, **`staging`**, or **`master`** | **CI**, **CodeQL**, **Native desktop qualification** | All three workflows report their checks. CI can select affected tests on `dev`. |
| **Push** to **`dev`**, **`staging`**, or **`master`** | **CI**, **CodeQL** | Both workflows run. With staging releases enabled, successful staging CI calls the release workflow. |
| **workflow_dispatch** on **CI** | **`ci.yml`** | Full Linux and Windows tests by default. The Go SDK inputs select the SDK workflow. |
| **Schedule** (weekly) | **`codeql.yml`** | CodeQL scans Go and Actions. |
| **Push** **`master`** (merge) | **`release.yml`** | Full build + **GitHub Release** with generated `vX.Y.Z`; optional **dev.to** ([devto.md](devto.md)) |
| **workflow_dispatch** on Release | **`release.yml`** | Defaults to **dry_run=true**, without deployment approval; **dry_run=false** requires **`master`** |

> Production **Release** runs on **`push` to `master`**. Successful staging CI calls the same reusable release workflow with the staging channel selected.

---

## Dry-run a release (no GitHub Release)

**Actions → Release → Run workflow** → optional **version**, set **dry_run** to **true** → download the **workflow artifact** (MSI, debs, checksums, etc.).

---

## Local checks before a **ship** PR (`staging` → `master`)

```bash
python3 workflows/shared/launch.py workflows/ci/core/config.yml
python3 workflows/shared/launch.py workflows/ci/workflow-contracts/config.yml -- --suite workflows/release/metadata/tests
```

**Makefile** `deb` / `deb-all` use **`VERSION`** automatically when the file exists.

## Running a fork

CI and manual release dry runs work without an organization allowlist. Automatic
publication is off until the fork owner sets repository variable
`DOCKPIPE_RELEASE_ENABLED=true`. First configure separate `release` and
`release-staging` GitHub environments with your own scoped credentials, signing
identity, endpoint, bucket, and prefix. Preserve the `staging` → `master` release
flow and apply branch protections appropriate for your repository.

Configure those environment secrets and publication variables through your own
private infrastructure/setup process, explicitly selecting the destination
repository. The retired checkout-only setup workflows are not runtime release
inputs. Follow the [public configuration boundary](../../docs/public-repository-boundary.md).
For CLI installation from a fork, use `DOCKPIPE_REPO=your-owner/your-repository`
with the shell installer or `-Repo your-owner/your-repository` with PowerShell.
Official Dockpipe download defaults remain available for ordinary users.

Do not enable `DEVTO_PUBLISH` in a fork unless you deliberately configure your own
article destination and credentials. Follow the [public configuration boundary](../../docs/public-repository-boundary.md)
for operator settings and examples.

## Required desktop host and optional package checks

The required `Native desktop host qualification` check runs for pull requests to
`dev`, `staging` and `master`, and for explicit workflow dispatch. It succeeds
after the existing Windows native host tests, both macOS architecture jobs, and
the runtime Flatpak desktop workflow succeed. For a verified docs-only PR targeting
`dev`, the required gateway accepts a successful scope check and three skipped
platform jobs. Failed, skipped, cancelled or missing platform results fail the
gateway on every full-coverage run.
The generic extension, Browser, terminal, embedding and platform assertions remain
inside those owning jobs; SDK consumer compilation alone does not replace them.

Cockpit SDK/rendering and optional Flatpak catalog integration retain independent
strict package checks and dispatch entrypoints. They are not global prerequisites
for CLI/desktop release. Required runtime tests, CodeQL, review rules, ref scopes
and force-push/deletion protections remain unchanged. The dedicated native rule
uses the host gateway from GitHub Actions app15368; it does not require an optional
package check or grant a bypass. Branch-rule changes are a separate reviewed
remote operation after this workflow is available and qualified on the PR.
