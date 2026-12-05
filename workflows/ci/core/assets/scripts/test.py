#!/usr/bin/env python3
"""Run generic Go unit tests outside the invoking workflow's runtime context."""
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
from time import monotonic

INTENTIONAL_INPUTS = ('DOCKPIPE_TEST_', 'DOCKPIPE_BOOTSTRAP_', 'DOCKPIPE_GO_SDK_')
# This is a package deadline. The slowest measured hosted package was about 203s.
DEFAULT_PACKAGE_TIMEOUT = '-timeout=8m'
PACKAGE_TIMING = re.compile(rb'^(?:ok[ \t]+|FAIL[ \t]+)([a-zA-Z0-9_./-]+)[ \t]+([0-9]+\.[0-9]+)s(?:[ \t]|$)')
TIMING_ROWS = 10


def unit_environment(environment, root):
    root = root.resolve(strict=True)
    selected = {key: value for key, value in environment.items()
                if not key.startswith('DOCKPIPE_') or key.startswith(INTENTIONAL_INPUTS)}
    # macOS exposes its default temporary directory through the /var symlink.
    # Keep fixtures on canonical paths without relaxing runtime path guards.
    for key in ('TMPDIR', 'TMP', 'TEMP', 'GOTMPDIR'):
        selected[key] = str(root)
    for key, directory in (('DOCKPIPE_GLOBAL_ROOT', 'global'), ('DOCKPIPE_SYSTEM_ROOT', 'system')):
        path = root / directory
        path.mkdir()
        selected[key] = str(path)
    return selected


def go_test_arguments(arguments, source, platform_name, *, prioritize_ci=False):
    full_suite = (
        arguments in ([], ['./...'], ['-count=1', './...'])
        or (prioritize_ci and arguments == ['-parallel', '2', './...'])
    )
    if not full_suite and not prioritize_ci:
        return arguments

    remote = 'src/lib/infrastructure/remote'
    workspace_git = 'src/lib/infrastructure/workspacegit'
    priorities = (workspace_git, remote) if platform_name == 'nt' else (remote, workspace_git)
    if not full_suite:
        # The CI planner passes exact package paths and disables result caching.
        if arguments[:1] != ['-count=1'] or not all(package.startswith('./') for package in arguments[1:]):
            return arguments

        priority_packages = ['./' + package for package in priorities]
        rank = {package: index for index, package in enumerate(priority_packages)}
        selected = sorted(arguments[1:], key=lambda package: rank.get(package, len(rank)))
        return [arguments[0], *selected]

    # Go runs each package only once when it also matches the wildcard.
    packages = []
    for package in priorities:
        directory = source / package
        if directory.is_dir() and directory.resolve() == directory:
            packages.append('./' + package)
    return [*arguments[:-1], *packages, './...']


def with_package_timeout(arguments, goflags):
    try:
        flags = shlex.split(goflags)
    except ValueError:
        # Go owns diagnostics for invalid GOFLAGS syntax.
        return arguments
    if any(flag.startswith(('-timeout=', '--timeout=')) for flag in flags):
        return arguments
    return [DEFAULT_PACKAGE_TIMEOUT, *arguments]

def run_go_tests(command, source, environment):
    summary_path = environment.get('GITHUB_STEP_SUMMARY')
    if not summary_path:
        return subprocess.run(command, cwd=source, env=environment, check=False).returncode

    started = monotonic()
    timings = []
    with subprocess.Popen(command, cwd=source, env=environment, stdout=subprocess.PIPE) as process:
        for line in process.stdout:
            sys.stdout.buffer.write(line)
            sys.stdout.buffer.flush()
            match = PACKAGE_TIMING.match(line)
            if match:
                package, seconds = match.groups()
                timings.append((float(seconds), package.decode('ascii')))
                timings.sort(reverse=True)
                del timings[TIMING_ROWS:]
        status = process.wait()

    try:
        with open(summary_path, 'a', encoding='utf-8') as summary:
            print(f'### Go tests (total {monotonic() - started:.2f}s)', file=summary)
            if timings:
                print('\n| Slowest packages | Seconds |\n| --- | ---: |', file=summary)
                for seconds, package in timings:
                    print(f'| `{package}` | {seconds:.2f} |', file=summary)
            print(file=summary)
    except OSError as error:
        print(f'Go timing summary unavailable: {error}', file=sys.stderr)
    return status


def main():
    source = Path(os.environ.get('DOCKPIPE_SOURCE_ROOT', os.getcwd())).resolve(strict=True)
    go = os.environ.get('DOCKPIPE_TEST_GO', 'go')
    prioritize_ci = os.environ.get('DOCKPIPE_CI_PRIORITIZE_GO_PACKAGES') == 'true'
    arguments = go_test_arguments(sys.argv[1:], source, os.name, prioritize_ci=prioritize_ci)
    # testing.T.TempDir reads GOTMPDIR. Keep Unix socket fixtures independent
    # of both the workflow artifact path and the host's long temp path.
    temporary_parent = Path('/tmp').resolve(strict=True) if os.name == 'posix' else None
    selected_parent = os.environ.get('DOCKPIPE_TEST_TEMP_PARENT')
    if selected_parent:
        directory = Path(selected_parent)
        if not directory.is_absolute() or directory.is_symlink() or not directory.is_dir():
            raise ValueError('The Go test temporary parent must be an existing absolute directory')

        temporary_parent = directory.resolve(strict=True)

    with tempfile.TemporaryDirectory(prefix='dp-unit-', dir=temporary_parent) as temporary:
        environment = unit_environment(os.environ, Path(temporary))
        environment.pop('DOCKPIPE_TEST_TEMP_PARENT', None)
        arguments = with_package_timeout(arguments, environment.get('GOFLAGS', ''))
        return run_go_tests([go, 'test', *arguments], source, environment)


if __name__ == '__main__':
    raise SystemExit(main())
