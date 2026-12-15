# Dockpipe CI change scope

CI selects work for PRs targeting `dev` and protected pushes to `dev` using the verified Git
comparison and the planner stored at the comparison base. The full suite runs for
shared inputs and contracts, unknown paths, an unavailable planner or comparison, `staging`,
`master`, and manual full runs.

| Verified change | Validation |
| --- | --- |
| Content edits to existing desktop theme stylesheets | Repository checks, CodeQL, and the focused Qt resource and visual suite. |
| Documentation only | Public configuration and repository layout checks. |
| Individual Docker integration test files | Repository checks, a fresh Linux CLI, ShellCheck on the selected files, and those Docker cases. |
| Go test source in domain packages under `src/lib/domain` | Repository checks and the owning Go test packages on Linux and Windows. Go files in SDK and other package trees keep full CI. |
| Production Go source in the reviewed environment or namespace package | Linux and Windows runtime tests select the owner and its transitive consumers, including imports used only by tests. Other CI checks run in full. |
| Shared integration helpers, workflow policy, other source, toolchain, or unclassified files | Full CI and the applicable platform qualification. |

Mixed Go and Docker test changes run full CI. The native host check remains
present and verifies platform outcomes. It can omit platform execution for a
verified docs-only PR targeting `dev` or when the separate Git tree comparison
confirms an identical checkout and a recent full qualification for its base.
The native host workflow owns that decision for its called Flatpak job.
CodeQL and standalone Flatpak workflows use their own triggers.

The stylesheet route uses the verified candidate diff on PRs targeting `dev`.
It accepts ordinary content edits to the three existing theme files. Additions,
removals, renames, resource manifest changes, and mixed diffs use full
qualification. The native gateway requires a fresh pass from the focused Linux
Qt fixture before it accepts platform skips. The Launcher SDK, Cockpit, and
Flatpak Catalog workflows also use the trusted style decision. An unavailable
base planner, failed comparison, or unsupported stacked event uses the existing
qualification route. Promotion and manual runs keep their full qualification.


An unchanged tree can reuse a native Go result only if the prior run explicitly
confirmed a full package scope on both Linux and Windows. Scoped runs do not
produce that receipt. For a same-repository PR with an identical tree, CI and
native qualification may reuse the passing run of the PR that introduced the
target branch's merge commit. The verifier checks the tested merge's parents
and tree against the actual merge commit and requires all relevant full-coverage
jobs to pass within the existing one-day limit. The `DOCKPIPE_CI_CODEX` opt-in
retains full changed-file CI.

Each native runner resolves its own package graph with the pinned Go toolchain
before applying a Go scope. The graph must include every changed Go source
and test file in its owning package. An unavailable or incomplete graph, or a
changed file excluded by the current platform or build tags, selects full CI on
that runner. CI applies planner output after successful verification.
For the verified Go test-only scope, GitHub-hosted Linux can use its
preinstalled C toolchain after a compile-and-link check for cgo. The standard
dependency installation covers a failed probe and the full host routes.
Selected Go tests run fresh with `-count=1` to exercise real process and
filesystem boundaries. Go's native result cache remains available on existing
eligible test invocations. The Docker quality suite keeps its own full Go
qualification.

Full host runs start the longest Go packages first and still run the entire
module. Scoped CI uses the same order for any of those packages in its
selection. Linux prioritizes remote integration and Windows prioritizes
workspace Git. Explicit test selections and custom Go test arguments retain
their order outside CI.

The Linux x86-64 build-reuse probe follows PipeLang's Linux JSON approach.
It reports candidate verification alongside a fresh build and test run.
[Dockpipe story #332](https://github.com/Dockpipe-Industries/dockpipe/issues/332)
[PipeLang implementation PR #115](https://github.com/Dockpipe-Industries/pipelang/pull/115)
[PipeLang hosted `dev` run](https://github.com/Dockpipe-Industries/pipelang/actions/runs/46338957222)

Open the GitHub Actions run summary for the Linux and Windows dependency decisions,
changed paths, and corresponding step outcomes. On full `dev` runs, the Linux test job
fingerprints the fresh build and passes its SHA-256 to the separate **Report Linux CLI candidate**
job. That job reads Actions metadata using the verifier from the PR base or the
current protected `dev` revision. To rehearse an exact match, let a full push to
`dev` complete with a retained candidate, then run the full **CI** workflow
manually on that same protected commit. Leave both SDK-only inputs off. A
manual run builds the CLI and runs the complete Linux and Windows runtime suites
fresh. Only a `dev` push can publish a candidate for another run. A changed
commit, unavailable artifact, or missing verifier produces a reported miss.

## Test deadlines and timings

| Scope | Deadline | Timing evidence |
| --- | --- | --- |
| Go runtime | Eight minutes per package by default. A caller can set `-timeout` in `GOFLAGS` or pass it explicitly for a diagnostic run. The hosted runtime step has a 20-minute ceiling including build and setup. | GitHub Actions reports wall time and the ten slowest completed packages. |
| Shell and Docker | The hosted shell step has ten minutes. The hosted Docker quality and integration steps each have 20 minutes. Integration gives its daemon/image preflight three minutes and each case five minutes. GNU `timeout` sends TERM to the case process group and allows ten seconds before KILL. | Docker reports the elapsed time and outcome for each selected case. Its failure log includes the named case and the original timeout status. |
| Desktop CTest | Cases with an explicit deadline keep it. Other desktop cases get two minutes, including in direct CTest and the Flatpak SDK. | CTest logs case timing. The native qualification, native release, and Flatpak SDK report the ten slowest executed cases from CTest's JUnit output. |

The Go budget allows more than twice the longest sampled hosted package (about
203 seconds on Windows). The Docker case budget leaves room above the previous
roughly three-minute workflow integration case and includes cold setup. These
deadlines bound hangs. Timing summaries are advisory and preserve the original
test result. Compare timings on the same runner OS, architecture, worker
count, and test selection before judging a change. A report alone does not
establish a performance regression.

## Hosted baseline

Five successful first-attempt `CI` runs on December 1, 2026 cover three PRs targeting
`dev` and two pushes to `dev`. The wall column measures GitHub's run creation to its final
update. Job queue measures job creation to runner start. Setup includes runner setup,
checkout, Go setup and the Linux dependency install. All timing columns use seconds
except runner minutes, which sum elapsed time for the Linux and Windows jobs before
billing multipliers or rounding.

| Run | Event | Wall | Queue Linux / Windows | Setup Linux / Windows | Linux CLI / `.deb` builds | Runtime tests Linux / Windows | Linux Docker test / integration | Runner min |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [46560577239](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46560577239) | PR | 875 | 2 / 2 | 36 / 40 | 24 / 7 | 138 / 457 | 273 / 166 | 22.85 |
| [46585384078](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46585384078) | PR | 794 | 3 / 3 | 31 / 31 | 19 / 7 | 133 / 356 | 255 / 157 | 19.95 |
| [46688089242](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46688089242) | PR | 1678 | 3 / 3 | 737 / 17 | 33 / 9 | 148 / 310 | 308 / 179 | 33.80 |
| [46686686066](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46686686066) | Push | 967 | 3 / 3 | 70 / 42 | 29 / 9 | 144 / 482 | 294 / 175 | 25.47 |
| [46698144594](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46698144594) | Push | 993 | 3 / 4 | 46 / 18 | 31 / 10 | 150 / 337 | 316 / 181 | 22.90 |

Test timings are step wall times. They include compilation, container startup or
fixture preparation where the step performs those operations. GitHub's job records
lack a consistent split for pure test execution, compilation within a test step, and
billed runner minutes. The 727-second dependency install in run `46688089242` explains
most of that run's additional wall time. The shadow report does not change setup.

## Pilot lane and retained coverage

The Linux `test` job is the critical path in all five sampled runs. The standalone
Linux CLI is its largest separately timed build step, with a median of 29 seconds.
It has one portable output and several downstream consumers. The `.deb` step invokes
the same builder with a release version while the standalone CI build uses `dev`. Keep
both builds fresh. A packaged artifact requires its own fingerprint and package
qualification before it can share a build. The standalone binary preserves Go's VCS
revision and clean-worktree metadata. The candidate fingerprint therefore requires the
same commit and build profile. Exact matches can occur on reruns or between compatible
consumers of the same commit. A docs-only commit can leave a test suite's inputs
unchanged while still requiring a binary with a new embedded revision. The measured
19–33 seconds is the gross opportunity per exact match. Subtract candidate discovery,
download and verification before estimating an actual saving.

| Check or boundary | Important inputs and evidence retained |
| --- | --- |
| Linux standalone CLI | `workflows/build/cli`, tracked Go and embedded assets, shared workflow runner, Go dependencies and toolchain, Linux x86-64, `CGO_ENABLED=0`, build and linker flags. The fresh build feeds the shell and integration stages. |
| Runtime Go tests on Linux and Windows | `workflows/ci/runtime`, CLI and engine, worker and broker packages, SDK/artifact inputs and host fixtures. Keep native process and OS-specific behavior, including the Windows package-store and Git fixtures. |
| Linux shell and Docker suites | `workflows/ci/shell`, `workflows/ci/integration`, the installed package and native CLI, real processes, Docker, network and filesystem boundaries. Keep shell unit, installer, Docker workflow and end-to-end integration coverage. |
| Repository and security checks | Public configuration boundary, workflow and release contracts, staticcheck, ShellCheck, layout and source/package policy, `govulncheck` and `gosec`. Run the host security scans in every Linux CI scope, including selected tests and verified unchanged-tree runs. |
| Desktop, compiler, SDKs and release qualification | Keep the separate Flatpak, native macOS, SDK and candidate workflows, release packaging, platform and sanitizer qualification. Their ownership and inputs extend beyond the standalone Linux CLI pilot. |

The full pre-build workflow-contract gate includes the pinned repository-quality
suite. Its six offline cases use their own fake CLI, so CI runs those cases once
before the build. The sample has workflow-step timings for the other suites.

The Docker integration suite exercises isolated containers, cross-step outputs,
and a tampered-artifact failure with a small, real three-step workflow. The
separate Docker quality step runs the Go suites and scanners.
It passes four Go package workers on public GitHub-hosted Linux and uses two
for other hosts by default. Parallel tests within each package still use a
limit of two. With three or four package workers, the Go test command uses
`GOMAXPROCS=2` to leave room for subprocess fixtures under the container's
task limit. The container starts the slowest Go packages first. Scanner
setup and execution use their existing thread settings.
On the same four local cores with fresh Go build caches, the
matched runtime pair took 108.0s with two package workers and 89.0s with four.
The three pinned scanner builds took a median of 48.2s and 43.5s respectively
across two runs per setting and produced identical binaries. The hosted
end-to-end saving remains unmeasured.

The shell CLI argument tests use the real CLI and record its Docker build and
run arguments through a local Docker fixture. They verify bundled template
resolution, image-name fallback, and missing-action handling. The shell smoke
and DEB installation tests still run actual Docker containers.

The eleven edge supervisor and manual recovery tests with fake connectors use
Go's virtual test clock. They still check the real journal, actor transitions,
recovery deadline and launch count. The separate process and network
integration tests keep their real boundaries.
The two journal-capacity scenarios run concurrently, each with a separate
broker, HTTP server, workspace, and durable journal.
The operator verification queue, security sampling, and network supervisor
tests use virtual time for deadlines where the platform or start callback is
already a fixture. Trust refresh, feature leases and heartbeat cancellation
retain their real socket or subprocess checks and run independent fixtures
concurrently.
The online pairing test waits for actual broker approval before resuming its
next poll. The signed HTTP flow, saved credentials, revocation and scoped
delivery still use the real broker.

## Flatpak runner time

Three jobs qualified Flatpak on one revision of PR #337. The required generic
build ran for 24m 36s, the standalone generic build for 32m 39s, and optional
catalog qualification for 47m 49s. These durations are job time after runner
assignment. [Required native run](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46778188170) ·
[Standalone run](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46778188105) ·
[Optional catalog run](https://github.com/Dockpipe-Industries/dockpipe/actions/runs/46778188115)

The required native workflow owns generic Flatpak qualification for PRs into
`dev`, `staging`, and `master`. It uses `VERSION` from the checked-out tree,
so manual native qualification and PR qualification use the same version when
the trees match. The single PR build retains the versioned bundle and the host
qualification artifacts. Standalone dispatch and PRs into other branches
retain their existing entry points and next-release candidate version. Release
callers pass their resolved release version and publish the tested bundle
through the release workflow.

The optional catalog configures additional Cockpit tests and checks installed
Marketplace behavior. It keeps its separate build and qualification. Removing
the duplicate generic job should save about 33 runner minutes for a change
like the sample. GitHub Actions measurements are still needed for the new
routing, including any effect on the critical path.

## Native desktop qualification on macOS

The `owned-symbols` job runs on Apple Silicon for PRs into `dev`, their merge
queue, and compiler cache builds on `dev` pushes. PRs into `staging` and
`master`, their merge queues, and full manual runs qualify both Apple Silicon
and Intel. A merged development PR can supply same-tree evidence for another
`dev` PR only. Promotion still requires both architectures.

Homebrew verification also runs on Apple Silicon alone for PRs into `dev`.
Other Homebrew verification runs retain both architectures. SDK builds and
release packaging are unchanged.

## M6 macOS runner

A manual **Native desktop qualification** run on protected `dev` prefers M6
for Apple Silicon when the eligibility check confirms an online, idle slot.
Busy runners, offline runners, missing configuration, and an unavailable or
unapproved runner group select GitHub-hosted `macos-26`. If the hosted pool
has no capacity, GitHub queues the job there. The eligibility check is a
snapshot. If another job takes the M6 slot before GitHub assigns the selected
job, GitHub queues the job in the M6 pool. Leave the dispatch preference off
to select hosted capacity explicitly. PRs and Intel macOS always use hosted
runners.

To enable the preference, add
`Dockpipe-Industries/dockpipe/.github/workflows/native-macos-symbols.yml@refs/heads/dev`
to the selected workflows of the `dockpipe-m6` group. The group must allow
public repositories. If repository access is restricted to selected
repositories, include `Dockpipe-Industries/dockpipe`. Add the custom label
`dockpipe-m6-arm64` to each eligible slot alongside its default
`self-hosted`, `macOS`, and `ARM64` labels. The capacity check and the job
both require these labels. Set the repository variable
`DOCKPIPE_M6_RUNNER_GROUP_ID` to that group's numeric ID. Store a
credential with only organization **Self-hosted runners: read** access as
`DOCKPIPE_M6_RUNNER_STATUS_TOKEN` in the `dockpipe-m6-capacity` environment.
Restrict that environment's deployment branch to `dev`. The probe runs on a
hosted runner and passes only an availability boolean to the dispatch job.

## Extending the change scope and build reuse

When adding a selective path, record the retained tests and build inputs. Compare
the result with a full run against the same change and measure wall time and runner
minutes. Review a successful exact candidate and mismatched, corrupted, or untrusted
candidates before using a prior artifact in place of a fresh build.
