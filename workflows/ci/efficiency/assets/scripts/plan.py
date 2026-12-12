#!/usr/bin/env python3
"""Describe the CI work attributable to an exact GitHub merge candidate or push."""
import html
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys


LANES = {
    'test': {
        'linux-repository': 'Public configuration and repository layout checks',
        'linux-cli': 'Standalone CLI build',
        'linux-security': 'Go vulnerability and static security scans',
        'linux-runtime': 'Runtime Go tests',
        'linux-contracts': 'Release and pinned repository workflow contracts',
        'linux-static': 'Staticcheck',
        'linux-shellcheck': 'ShellCheck',
        'linux-docker': 'Contained Dockpipe test workflow',
        'linux-shell': 'amd64 deb build and shell unit/install tests',
        'linux-integration': 'Docker integration tests',
        'linux-codex': 'Optional Codex qualification',
        'linux-version': 'Production version check when applicable',
    },
    'test-windows': {
        'windows-repository': 'Repository layout checks',
        'windows-compose': 'Pinned package-store composition',
        'windows-runtime': 'Runtime Go tests',
        'windows-worktree': 'Git Bash worktree qualification',
    },
}
ALL_LANES = frozenset(lane for lanes in LANES.values() for lane in lanes)
REPOSITORY_LANES = frozenset((
    'linux-repository', 'linux-cli', 'linux-security', 'windows-repository', 'linux-codex', 'linux-version',
))
TOOLCHAIN_FILES = frozenset(('go.mod', 'go.sum', 'go.work', 'go.work.sum', 'VERSION'))
DOC_FILES = frozenset(('README.md', 'AGENTS.md', 'CONTRIBUTING.md', 'SECURITY.md'))
COMMIT = re.compile(r'[a-f0-9]{40}')
INTEGRATION_TEST = re.compile(r'tests/integration-tests/(test_[A-Za-z0-9_-]+\.sh)')
GO_TEST = re.compile(r'(src/lib/domain(?:/[A-Za-z0-9_-]+)+)/[A-Za-z0-9_]+_test\.go')
GO_SOURCE = re.compile(r'(src/lib/domain(?:/[A-Za-z0-9_-]+)+)/[A-Za-z0-9_]+\.go')
# Keep source selection to packages whose behavior is covered by Go imports.
# Wire, package, and workflow contracts have consumers outside that graph.
GO_SOURCE_PACKAGES = frozenset((
    'src/lib/domain/environment',
    'src/lib/domain/namespace',
))
# Test-only changes in these packages can scope host Go tests while leaving
# the contained suite and other qualification lanes fully enabled.
HOST_RUNTIME_TEST = re.compile(r'(src/lib/(?:application|infrastructure)(?:/[A-Za-z0-9_-]+)+)/[A-Za-z0-9_]+_test\.go')
HOST_RUNTIME_TEST_PACKAGES = frozenset((
    'src/lib/application/internal/packagecompile',
    'src/lib/infrastructure/packagebuild',
    'src/lib/infrastructure/remote',
    'src/lib/infrastructure/workspacegit',
))
GO_PACKAGE = re.compile(r'dockpipe/[A-Za-z0-9_-][A-Za-z0-9_.-]*(?:/[A-Za-z0-9_-][A-Za-z0-9_.-]*)*')
JSON_SPACE = re.compile(r'\s*')
TEST_FIXTURE_DIRS = frozenset(('assets', 'examples', 'fixtures', 'samples', 'testdata'))
SELECTIVE_MODES = frozenset(('docs', 'integration', 'go', 'styles'))
DESKTOP_STYLESHEETS = frozenset(
    f'src/dockpipe-app/resources/theme/{name}.qss'
    for name in ('dockpipe', 'dockpipe-light', 'dockpipe-dark')
)


def git(*arguments):
    return subprocess.check_output(
        [os.environ.get('DOCKPIPE_CI_GIT', 'git'), *arguments], stderr=subprocess.DEVNULL, timeout=15,
    )


def verified_changes(event_name, event, head):
    if event_name == 'pull_request':
        pull = event['pull_request']
        base = pull['base']['sha']
        parents = (base, pull['head']['sha'])
    elif event_name == 'push':
        base = event['before']
        if event.get('after') != head:
            return []
        parents = ()
    else:
        return []

    if not all(isinstance(sha, str) and COMMIT.fullmatch(sha) and sha != '0' * 40
               for sha in (base, head, *parents)):
        return []

    if git('rev-parse', 'HEAD').decode().strip() != head:
        return []

    if parents:
        if tuple(git('show', '-s', '--format=%P', head).decode().split()) != parents:
            return []
    else:
        git('merge-base', '--is-ancestor', base, head)

    paths = git('diff', '--no-renames', '--name-only', '-z', base, head, '--')
    return sorted(set(os.fsdecode(path) for path in paths.split(b'\0') if path))


def verified_style_edits(target, paths):
    if (target != 'dev' or os.environ.get('GITHUB_EVENT_NAME') != 'pull_request'
            or not paths or not DESKTOP_STYLESHEETS.issuperset(paths)):
        return False

    try:
        changes = git('diff', '--raw', '--no-renames', '-z', 'HEAD^1', 'HEAD', '--').split(b'\0')
    except (OSError, subprocess.SubprocessError):
        return False

    # Each path must be an ordinary edit to an existing, non-executable file.
    if changes[-1] != b'' or len(changes) != 2 * len(paths) + 1:
        return False

    return all(re.fullmatch(rb':100644 100644 [0-9a-f]+ [0-9a-f]+ M', header)
               and os.fsdecode(path) in paths
               for header, path in zip(changes[:-1:2], changes[1::2]))


def impact(path):
    parts = PurePosixPath(path).parts
    if path in DOC_FILES or (
        path.startswith('docs/') and path.endswith('.md')
        and not TEST_FIXTURE_DIRS.intersection(parts)
    ):
        return 'Documentation scanned by repository policy and layout checks', REPOSITORY_LANES

    if INTEGRATION_TEST.fullmatch(path):
        return 'Docker integration case and ShellCheck', frozenset(
            ('linux-shellcheck', 'linux-integration'),
        )

    if GO_TEST.fullmatch(path) and not TEST_FIXTURE_DIRS.intersection(parts):
        return 'Go tests for the owning package on Linux and Windows', frozenset(
            ('linux-runtime', 'windows-runtime'),
        )

    host_test = HOST_RUNTIME_TEST.fullmatch(path)
    if host_test and host_test[1] in HOST_RUNTIME_TEST_PACKAGES:
        return 'Host Go tests for the verified owner, with other lanes fully enabled', ALL_LANES

    go_source = GO_SOURCE.fullmatch(path)
    if go_source and go_source[1] in GO_SOURCE_PACKAGES:
        return 'Go source requires the owner and its test consumers', ALL_LANES

    if path in TOOLCHAIN_FILES or path.startswith(('.github/', 'workflows/shared/')):
        return 'Shared workflow, toolchain, version, or dependency inputs', ALL_LANES

    if path.startswith(('src/lib/', 'src/cmd/')):
        return 'Shared CLI, engine, worker, broker, or protocol inputs', ALL_LANES

    return None


def plan(target, paths):
    impacts = {path: impact(path) for path in paths}
    unknown = [path for path, decision in impacts.items() if decision is None]

    if target in ('staging', 'master'):
        return 'Full promotion qualification on ' + target, ALL_LANES, impacts, unknown
    if target != 'dev':
        return 'Full qualification for manual or unsupported events', ALL_LANES, impacts, unknown
    if not paths:
        return 'Full qualification because the comparison could not be verified', ALL_LANES, impacts, unknown
    if unknown:
        return 'Full qualification because some paths are unclassified', ALL_LANES, impacts, unknown

    affected = REPOSITORY_LANES.union(*(decision[1] for decision in impacts.values()))
    return 'Dependency plan for dev', affected, impacts, unknown


def execution_scope(target, paths):
    _, affected, _, _ = plan(target, paths)
    if affected == ALL_LANES:
        if target == 'dev':
            domain_inputs = domain_go_inputs(paths)
            if domain_inputs and domain_inputs[0]:
                return 'go-source', []
            if host_runtime_test_inputs(paths):
                return 'go-tests', []
        return 'full', []

    cases = []
    packages = set()
    for path in paths:
        integration = INTEGRATION_TEST.fullmatch(path)
        go = GO_TEST.fullmatch(path)
        if not integration and not go:
            continue

        test = Path(path)
        if not test.is_file() or test.is_symlink():
            return 'full', []
        if integration:
            cases.append(integration[1])
        else:
            packages.add('./' + go[1])

    if cases and packages:
        return 'full', []
    if cases:
        return 'integration', cases
    if packages:
        return 'go', sorted(packages)
    return 'docs', []


def domain_go_inputs(paths):
    sources = {}
    tests = {}
    for path in paths:
        decision = impact(path)
        if decision and decision[1] == REPOSITORY_LANES:
            continue

        match = GO_SOURCE.fullmatch(path)
        if not match or TEST_FIXTURE_DIRS.intersection(PurePosixPath(path).parts):
            return None

        file = Path(path)
        if not file.is_file() or file.is_symlink():
            return None

        owner = 'dockpipe/' + match[1]
        if GO_TEST.fullmatch(path):
            tests.setdefault(owner, set()).add(file.name)
        elif match[1] in GO_SOURCE_PACKAGES:
            sources.setdefault(owner, set()).add(file.name)
        else:
            return None

    return sources, tests


def host_runtime_test_inputs(paths):
    required_tests = {}
    includes_audited_package = False
    for path in paths:
        decision = impact(path)
        if decision and decision[1] == REPOSITORY_LANES:
            continue

        host_test = HOST_RUNTIME_TEST.fullmatch(path)
        audited = host_test is not None and host_test[1] in HOST_RUNTIME_TEST_PACKAGES
        match = host_test if audited else GO_TEST.fullmatch(path)
        if not match or TEST_FIXTURE_DIRS.intersection(PurePosixPath(path).parts):
            return None

        file = Path(path)
        if not file.is_file() or file.is_symlink():
            return None
        includes_audited_package = includes_audited_package or audited
        required_tests.setdefault('dockpipe/' + match[1], set()).add(file.name)

    return required_tests if includes_audited_package else None


def affected_go_packages(output, sources, tests):
    decoder = json.JSONDecoder()
    main_packages = set()
    consumers = set()
    offset = JSON_SPACE.match(output).end()
    while offset < len(output):
        package, offset = decoder.raw_decode(output, offset)
        offset = JSON_SPACE.match(output, offset).end()
        if not (package.get('Module') or {}).get('Main'):
            continue
        if package.get('Incomplete') or package.get('Error') or package.get('DepsErrors'):
            return []

        name = package['ImportPath']
        test_owner = package.get('ForTest')
        matched = bool(package.get('Match'))
        if not test_owner and not matched:
            # Dependency-only packages and synthetic test executables are not
            # independent test targets. A real import path can end in ".test".
            continue

        owner = test_owner or name
        if not GO_PACKAGE.fullmatch(owner):
            return []
        if not test_owner:
            main_packages.add(owner)
            if owner in sources:
                included = set(package.get('GoFiles', ())) | set(package.get('CgoFiles', ()))
                if not sources[owner] <= included:
                    return []
            if owner in tests:
                included = set(package.get('TestGoFiles', ())) | set(package.get('XTestGoFiles', ()))
                if not tests[owner] <= included:
                    return []

        dependencies = (
            *package.get('Deps', ()),
            *package.get('TestImports', ()),
            *package.get('XTestImports', ()),
        )
        if any(dependency.partition(' [')[0] in sources for dependency in dependencies):
            consumers.add(owner)

    selected = sources.keys() | tests.keys() | consumers
    if not selected <= main_packages:
        return []

    return ['./' + name.removeprefix('dockpipe/') for name in sorted(selected)]


def go_test_scope(target, paths):
    if target != 'dev':
        return []
    tests = host_runtime_test_inputs(paths)
    if tests:
        sources = {}
    else:
        owners = domain_go_inputs(paths)
        if not owners:
            return []
        sources, tests = owners

    if not sources and not tests:
        return []

    try:
        executable = Path(os.environ['DOCKPIPE_CI_GO'])
        if not executable.is_absolute() or executable.resolve().is_relative_to(Path.cwd()):
            return []
        output = subprocess.check_output(
            [str(executable), 'list', '-deps', '-test', '-json', './...'],
            encoding='utf-8', stderr=subprocess.DEVNULL, timeout=45,
        )
        return affected_go_packages(output, sources, tests)
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError):
        return []


def summary(target, paths, outcomes, job, mode='full'):
    reason, affected, impacts, unknown = plan(target, paths)
    if mode == 'styles':
        reason = 'Verified stylesheet edits use the desktop visual qualification job'
        affected = REPOSITORY_LANES
        impacts = {path: ('Shared Qt stylesheet', frozenset()) for path in paths}
        unknown = []
    if mode not in SELECTIVE_MODES and affected != ALL_LANES:
        reason = 'Full qualification because no selective scope was applied'
        affected = ALL_LANES

    lines = [
        '### CI dependency plan',
        '',
        reason + f'. Execution scope: {mode}.',
        '',
        '| Job | Validation | Plan | Step outcome |',
        '| --- | --- | --- | --- |',
    ]
    for name, label in LANES[job].items():
        action = 'Run' if name in affected else 'Skip'
        recorded = outcomes.get(name, '').split()
        states = [state for state in ('failure', 'cancelled', 'success', 'skipped') if state in recorded]
        outcome = ', '.join(states) or 'unavailable'
        if name not in affected and {'failure', 'cancelled'}.intersection(states):
            outcome = f'**{outcome} in an excluded lane**'
        lines.append(f'| {job} | {label} | {action} | {outcome} |')

    if job == 'test':
        lines.extend(('', f'Changed paths: {len(paths)}. Unclassified paths: {len(unknown)}.', ''))
        for path in paths:
            decision = impacts[path]
            why = decision[0] if decision else '**Unclassified**'
            # Quote path bytes for the Markdown report, including control characters.
            safe_path = html.escape(json.dumps(path, ensure_ascii=True))
            lines.append(f'- <code>{safe_path}</code> — {why}')
    return '\n'.join(lines) + '\n'


def event_changes():
    event_name = os.environ['GITHUB_EVENT_NAME']
    target = ''
    paths = []
    try:
        with open(os.environ['GITHUB_EVENT_PATH'], encoding='utf-8') as event_file:
            event = json.load(event_file)

        if event_name == 'pull_request':
            target = event['pull_request']['base']['ref']
        elif event_name == 'push' and event.get('ref') == 'refs/heads/' + os.environ['GITHUB_REF_NAME']:
            target = os.environ['GITHUB_REF_NAME']

        if target in ('dev', 'staging', 'master'):
            paths = verified_changes(event_name, event, os.environ['GITHUB_SHA'])
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError):
        pass

    return target, paths


def main():
    target, paths = event_changes()
    operation = sys.argv[1:]
    if operation in (['emit'], ['emit-verified'], ['emit-style']):
        styles = verified_style_edits(target, paths)
        if operation == ['emit-style']:
            with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as output:
                output.write(f'style_only={str(styles).lower()}\n')
            message = ('Verified desktop stylesheets only. Run the shared Qt visual suite.'
                       if styles else 'No verified stylesheet-only scope. Existing qualification applies.')
            with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as summary_file:
                summary_file.write(f'\n{message}\n')
                if styles:
                    for path in paths:
                        summary_file.write(f'- `{path}`\n')
            return

        mode, targets = ('styles', []) if styles else execution_scope(target, paths)
        go_targets = []
        if operation == ['emit-verified'] and mode in ('go', 'go-source', 'go-tests'):
            go_targets = go_test_scope(target, paths)
            if not go_targets:
                print('Full CI: the runner Go graph did not verify the proposed test scope.')
                mode, targets = 'full', []
            elif mode == 'go':
                targets = go_targets

        selective = 'true' if mode in SELECTIVE_MODES else 'false'
        with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as output:
            output.write(f'mode={mode}\nselective={selective}\ntargets={" ".join(targets)}\n'
                         f'go_targets={" ".join(go_targets)}\n')
        return

    outcomes = json.loads(os.environ.get('DOCKPIPE_CI_STEP_OUTCOMES', '{}'))
    mode = os.environ.get('DOCKPIPE_CI_MODE') or 'full'
    go_targets = os.environ.get('DOCKPIPE_CI_GO_TARGETS', '').split()
    if mode in ('go-source', 'go-tests') and not go_targets:
        mode = 'full'
    report = summary(target, paths, outcomes, os.environ['GITHUB_JOB'], mode)
    if mode in ('go', 'go-source', 'go-tests') and go_targets:
        report += '\nAffected Go test packages: ' + ', '.join(go_targets) + '.\n'
    elif os.environ.get('DOCKPIPE_CI_MODE') in ('go-source', 'go-tests'):
        report += '\nThe Go package graph did not verify a test scope. Full Go test scope was selected.\n'
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as output:
        output.write(report)
    print(report)


if __name__ == '__main__':
    main()
