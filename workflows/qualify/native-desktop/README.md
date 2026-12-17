# Native desktop qualification

Run this workflow on the matching macOS or Windows host through the checksum-locked
repository runner. `--jobs 2` sets the default build and test parallelism.
macOS and Windows honor `DOCKPIPE_NATIVE_BUILD_JOBS` from one to four for CMake
compilation. Hosted Macs use `auto` to limit compilation to the physical core
count and four workers, reserving 1 GiB for macOS and budgeting 2 GiB per worker
with a minimum of one. Self-hosted Macs use two. Public hosted Windows runners
use four and other Windows runners use two. Go and CTest continue to
use the requested `--jobs` count. `--check` runs the host-dispatch, deadline and
actual CTest result-contract tests without native desktop builds.

On GitHub-hosted Macs, the runner temp directory provides stable paths for
CMake and SDK headers. Actions caches Qt by runner and installer script hash,
and restores up to 512 MB of ccache objects per runner from compatible branch
scopes. Each new commit can save a new snapshot. Check the build duration and
ccache statistics in the qualification log. The hosted jobs use a pinned universal
ccache binary. A download failure falls back to a normal build after at most
30 seconds. A checksum mismatch fails qualification before extraction.
The Browser SDK is verified on every run.

Hosted x64 Windows qualification uses the checksum-pinned Windows ccache
binary with the same download and integrity policy. It restores only compiler
objects. The Qt installation, Browser SDK verification, Ninja build tree and
test results are fresh. Check the cache statistics after the final Ninja build.
The transport, embedding and full desktop test gates run on every build.

A PR can restore caches from its base branch. Its own writes are only visible
to that PR. Selected changes to desktop workflows, platform build scripts,
Browser SDK locks and CMake configuration on `dev` populate shared compiler
caches for hosted Macs, Windows and the Flatpak host. This run has a separate
concurrency group and omits the full host qualification result.
If a cache expires, the next
build compiles from source. A manual native workflow run on `dev` with the M6
preference off also refreshes both hosted architectures.

The owning assets preserve the ordered native gates: runtime Git tests and CLI,
matching Qt and attested Browser SDK, macOS symbol/DMG fixtures and deployed app
audit, or Windows standard-user launcher, terminal transport, native embedding,
and complete desktop suite. Every CTest gate rejects an empty selection. Windows
loader/import diagnostics remain advisory; the embedding test remains mandatory.
Fresh JUnit reports must prove an exact non-skipped embedding pass before staging;
CTest success alone cannot satisfy that gate.
macOS requires a passing JUnit result for each launcher scenario, the browser
benchmark and all four workspace checks. The workspace checks cover split-view
navigation, package surfaces, native display session shutdown and terminal
interaction. Run them together with
`ctest -R '^(workspace-split-view|package-surface|native-display-session|terminal-widget)$'`.
From the package widget layer, macOS, Windows and Flatpak also require
`dashboard-package-widget`. It runs the restoration test in its own process,
checks the saved layout after reopening the store and verifies that a workspace
switch clears the display without starting work. A skipped restoration fails
qualification even if another Qt test succeeds.

macOS, Windows and Flatpak require four separate package navigation results.
Run them with `ctest -R '^package-navigation-(sidebar|keyboard|compact|view)$'`.
These offscreen tests check launch requests from the sidebar, keyboard,
compact menu and View menu. Verify the installed chat opens separately.

Each launcher scenario has a separate 60-second timeout and reports
its current phase before running the checks. Run all three with
`ctest -R '^remote-launcher'`. The offscreen browser benchmark runs alone with
software rendering and requires p95 below 100 ms in each direction.
The macOS workflow builds its product and test targets through one CMake
dependency graph so the bounded workers can compile independent targets together.

The Intel macOS job has a 50-minute budget; Apple Silicon remains at 30 minutes.
A cold Intel run exhausted the former 30-minute budget while still compiling,
before CTest started. Its launcher compilation took 16 minutes versus 4.8 minutes
in a passing run. Both hosts run the same native tests with two test workers,
including the serial browser benchmark with its 100 ms limit.

GitHub Actions provide host setup, secret references and the pinned Dockpipe
launch adapter. Actual native execution remains required on both macOS runners
and Windows; dispatch tests or Linux inspection do not replace those results.
