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
REPOSITORY_LANES = frozenset(('linux-repository', 'windows-repository', 'linux-codex', 'linux-version'))
TOOLCHAIN_FILES = frozenset(('go.mod', 'go.sum', 'go.work', 'go.work.sum', 'VERSION'))
DOC_FILES = frozenset(('README.md', 'AGENTS.md', 'CONTRIBUTING.md', 'SECURITY.md'))
COMMIT = re.compile(r'[a-f0-9]{40}')
INTEGRATION_TEST = re.compile(r'tests/integration-tests/(test_[A-Za-z0-9_-]+\.sh)')
GO_TEST = re.compile(r'(src/lib/domain(?:/[A-Za-z0-9_-]+)+)/[A-Za-z0-9_]+_test\.go')
TEST_FIXTURE_DIRS = frozenset(('assets', 'examples', 'fixtures', 'samples', 'testdata'))
SELECTIVE_MODES = frozenset(('docs', 'integration', 'go'))


def git(*arguments):
    return subprocess.check_output(
        ['git', *arguments], stderr=subprocess.DEVNULL, timeout=15,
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


def impact(path):
    parts = PurePosixPath(path).parts
    if path in DOC_FILES or (
        path.startswith('docs/') and path.endswith('.md')
        and not TEST_FIXTURE_DIRS.intersection(parts)
    ):
        return 'Documentation scanned by repository policy and layout checks', REPOSITORY_LANES

    if INTEGRATION_TEST.fullmatch(path):
        return 'Docker integration case, its fresh CLI input, and ShellCheck', frozenset(
            ('linux-cli', 'linux-shellcheck', 'linux-integration'),
        )

    if GO_TEST.fullmatch(path) and not TEST_FIXTURE_DIRS.intersection(parts):
        return 'Go tests for the owning package on Linux and Windows', frozenset(
            ('linux-runtime', 'windows-runtime'),
        )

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


def summary(target, paths, outcomes, job, mode='full'):
    reason, affected, impacts, unknown = plan(target, paths)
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
    if sys.argv[1:] == ['emit']:
        mode, targets = execution_scope(target, paths)
        selective = 'true' if mode in SELECTIVE_MODES else 'false'
        with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as output:
            output.write(f'mode={mode}\nselective={selective}\ntargets={" ".join(targets)}\n')
        return

    outcomes = json.loads(os.environ.get('DOCKPIPE_CI_STEP_OUTCOMES', '{}'))
    mode = os.environ.get('DOCKPIPE_CI_MODE') or 'full'
    report = summary(target, paths, outcomes, os.environ['GITHUB_JOB'], mode)
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as output:
        output.write(report)
    print(report)


if __name__ == '__main__':
    main()
