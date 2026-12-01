#!/usr/bin/env python3
"""Describe the CI work attributable to an exact GitHub merge candidate or push."""
import html
import json
import os
from pathlib import PurePosixPath
import re
import subprocess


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
        and not {'assets', 'examples', 'fixtures', 'samples', 'testdata'}.intersection(parts)
    ):
        return 'Documentation scanned by repository policy and layout checks', REPOSITORY_LANES

    if path.startswith('tests/integration-tests/test_') and len(parts) == 3 and path.endswith('.sh'):
        return 'Docker integration case, its fresh CLI input, and ShellCheck', frozenset(
            ('linux-cli', 'linux-shellcheck', 'linux-integration'),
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
    return 'Report-only dependency plan for dev', affected, impacts, unknown


def summary(target, paths, outcomes, job):
    reason, affected, impacts, unknown = plan(target, paths)
    lines = [
        '### CI efficiency pilot',
        '',
        reason + '. Both required jobs retain their existing steps and conditions.',
        'Other workflow triggers, qualification, and manual paths follow their existing rules.',
        '',
        '| Job | Validation | Shadow decision | Fresh step outcome |',
        '| --- | --- | --- | --- |',
    ]
    for name, label in LANES[job].items():
        action = 'Would run' if name in affected else 'Would skip'
        recorded = outcomes.get(name, '').split()
        states = [state for state in ('failure', 'cancelled', 'success', 'skipped') if state in recorded]
        outcome = ', '.join(states) or 'unavailable'
        if name not in affected and {'failure', 'cancelled'}.intersection(states):
            outcome = f'**{outcome} in a lane the plan would skip**'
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


def main():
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

    outcomes = json.loads(os.environ.get('DOCKPIPE_CI_STEP_OUTCOMES', '{}'))
    report = summary(target, paths, outcomes, os.environ['GITHUB_JOB'])
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as output:
        output.write(report)
    print(report)


if __name__ == '__main__':
    main()
