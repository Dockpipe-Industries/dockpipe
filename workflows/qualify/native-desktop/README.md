# Native desktop qualification

Run this workflow on the matching macOS or Windows host through the checksum-locked
repository runner. `--jobs 2` sets the default build and test parallelism.
macOS and Windows honor `DOCKPIPE_NATIVE_BUILD_JOBS` from one to four for CMake
compilation. Hosted Macs use `auto` to limit compilation to the physical core
count and four workers, reserving 2 GiB for macOS and budgeting 3 GiB per worker
with a minimum of one. Self-hosted Macs use two. Public hosted Windows runners
use four and other Windows runners use two. Go and CTest continue to
use the requested `--jobs` count. `--check` runs the host-dispatch, deadline and
actual CTest result-contract tests without native desktop builds.

On GitHub-hosted Macs, the runner temp directory provides stable paths for
CMake and SDK headers. Actions caches Qt by runner and installer script hash,
and restores up to 512 MB of ccache objects per runner from compatible branch
scopes. Each new commit can save a new snapshot. Check the build duration and
ccache statistics in the qualification log. Missing ccache falls back to a
normal build. The Browser SDK is verified on every run.

The owning assets preserve the ordered native gates: runtime Git tests and CLI,
matching Qt and attested Browser SDK, macOS symbol/DMG fixtures and deployed app
audit, or Windows standard-user launcher, terminal transport, native embedding,
and complete desktop suite. Every CTest gate rejects an empty selection. Windows
loader/import diagnostics remain advisory; the embedding test remains mandatory.
Fresh JUnit reports must prove an exact non-skipped embedding pass before staging;
CTest success alone cannot satisfy that gate.
macOS offscreen dashboard tests retain software rendering settings.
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
