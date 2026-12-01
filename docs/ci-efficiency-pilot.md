# Dockpipe CI change scope

CI selects work for PRs targeting `dev` and pushes to `dev` using the verified Git
comparison and the planner stored at the comparison base. The full suite runs for
shared inputs, unknown paths, an unavailable planner or comparison, `staging`,
`master`, and manual full runs.

| Verified change | Validation |
| --- | --- |
| Documentation only | Public configuration and repository layout checks. |
| Individual Docker integration test files | Repository checks, a fresh Linux CLI, ShellCheck on the selected files, and those Docker cases. |
| Go test source in domain packages under `src/lib/domain` | Repository checks and the owning Go test packages on Linux and Windows. Go files in SDK and other package trees keep full CI. |
| Shared integration helpers, workflow policy, source, toolchain, or unclassified files | Full CI and the applicable platform qualification. |

Mixed Go and Docker test changes run full CI. The native host check skips platform
execution only for verified docs-only PRs targeting `dev`. The required summary
check stays present and verifies all platform outcomes. CodeQL and standalone Flatpak
workflows use their own triggers. The `DOCKPIPE_CI_CODEX` opt-in retains full CI.

The Linux x86-64 build-reuse probe follows PipeLang's Linux JSON approach.
It reports candidate verification alongside a fresh build and test run.
[Dockpipe story #332](https://github.com/Dockpipe-Industries/dockpipe/issues/332)
[PipeLang implementation PR #115](https://github.com/Dockpipe-Industries/pipelang/pull/115)
[PipeLang hosted `dev` run](https://github.com/Dockpipe-Industries/pipelang/actions/runs/46338957222)

Open the GitHub Actions run summary for the Linux and Windows dependency decisions,
changed paths, and corresponding step outcomes. On full `dev` runs, the Linux test job
fingerprints the fresh build and passes its SHA-256 to the separate **Report Linux CLI candidate**
job. That job reads Actions metadata using the verifier from the PR base or the
current `dev` push. If the trusted revision has no verifier, the report records a
miss. The candidate stays out of the test execution path.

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
| Repository and security checks | Public configuration boundary, workflow and release contracts, staticcheck, ShellCheck, layout and source/package policy, `govulncheck` and `gosec`. Keep the existing CI checks and execution conditions. |
| Desktop, compiler, SDKs and release qualification | Keep the separate Flatpak, native macOS, SDK and candidate workflows, release packaging, platform and sanitizer qualification. Their ownership and inputs extend beyond the standalone Linux CLI pilot. |

The full pre-build workflow-contract gate includes the pinned repository-quality
suite. Its six offline cases use their own fake CLI, so CI runs those cases once
before the build. The sample has workflow-step timings for the other suites.

## Extending the change scope and build reuse

When adding a selective path, record the retained tests and build inputs. Compare
the result with a full run against the same change and measure wall time and runner
minutes. Review a successful exact candidate and mismatched, corrupted, or untrusted
candidates before using a prior artifact in place of a fresh build.
