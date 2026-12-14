"""Exercise the hosted comparison against real Git commits and workflow guards."""

from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import yaml


WORKFLOWS = Path(__file__).resolve().parents[4] / '.github/workflows'
REPOSITORY = 'example/dockpipe'
CI_JOBS = {
    'test': ('Runtime Go tests', 'Confirm fresh full Go runtime coverage', 'Build amd64 .deb (for test_deb_install.sh)',
             'Shell unit tests', 'Integration tests (Docker)'),
    'test-windows': ('Pinned package-store composition on Windows', 'Runtime Go tests', 'Confirm fresh full Go runtime coverage',
                     'clone-worktree include script (bash + git)'),
}

RECEIPT_FIXTURE = """
import builtins
import io
import json
import os
from types import SimpleNamespace
import urllib.parse
from unittest.mock import patch


responses = json.loads(os.environ['RECEIPT_RESPONSES'])
elapsed = float(os.environ.get("RECEIPT_INITIAL_ELAPSED", 0))


def advance(seconds):
    global elapsed
    elapsed += seconds


def respond(request, timeout):
    advance(float(os.environ.get('RECEIPT_REQUEST_SECONDS', 0)))
    assert elapsed < float(os.environ['CI_TREE_DEADLINE']), 'request exceeded the shared budget'
    target = urllib.parse.urlsplit(request.full_url)
    query = urllib.parse.parse_qs(target.query)
    response = responses[target.path]
    if 'by_event' in response:
        response = response['by_event'][query['event'][0]]
    if 'by_branch' in response:
        response = response['by_branch'][query['branch'][0]]
    if 'at_completion' in response and elapsed >= response.get('wait_seconds', 0):
        response = response['at_completion']
    if 'query' in response:
        assert query == response['query'], target.query
    if response.get('unavailable'):
        raise OSError('Actions API unavailable')
    return io.BytesIO(json.dumps(response['body']).encode())


# Git subprocesses use the real clock. Only receipt polling advances this fixture.
workflow_clock = SimpleNamespace(sleep=advance, monotonic=lambda: elapsed)


def import_workflow_module(name, *args, **kwargs):
    if name == 'time':
        return workflow_clock
    return builtins.__import__(name, *args, **kwargs)


workflow_builtins = dict(vars(builtins), __import__=import_workflow_module)
with patch('urllib.request.urlopen', side_effect=respond):
    exec(compile(os.environ['WORKFLOW_SCRIPT'], '<tree comparison>', 'exec'),
         {'__builtins__': workflow_builtins, '__name__': '__main__'})
"""


def workflow(name):
    return yaml.load((WORKFLOWS / f'{name}.yml').read_text(), Loader=yaml.BaseLoader)


class TreeScopeTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name)
        self.repo = root / 'repo'
        self.repo.mkdir()
        self.event = root / 'event.json'
        self.output = root / 'output'
        self.summary = root / 'summary'
        self.git('init', '--initial-branch=dev')
        self.git('config', 'user.name', 'CI fixture')
        self.git('config', 'user.email', 'ci@example.invalid')
        (self.repo / 'app.txt').write_text('original\n')
        self.git('add', 'app.txt')
        self.git('commit', '-m', 'base')
        self.base = self.git('rev-parse', 'HEAD')
        self.git('switch', '-c', 'feature')
        self.git('commit', '--allow-empty', '-m', 'non-content change')
        self.head = self.git('rev-parse', 'HEAD')
        self.git('switch', 'dev')
        self.git('commit', '--allow-empty', '-m', 'advance base independently')
        self.base = self.git('rev-parse', 'HEAD')
        self.git('merge', '--no-ff', 'feature', '-m', 'synthetic merge candidate')
        self.candidate = self.git('rev-parse', 'HEAD')

    def git(self, *arguments):
        result = subprocess.run(['git', *arguments], cwd=self.repo, check=True,
                                text=True, capture_output=True, timeout=15)
        return result.stdout.strip()

    def compare(self, name, event, *, receipts=None, **overrides):
        self.event.write_text(json.dumps(event), encoding='utf-8')
        self.output.write_text('', encoding='utf-8')
        self.summary.write_text('', encoding='utf-8')
        ref = 'refs/pull/17/merge' if name == 'pull_request' else 'refs/heads/dev'
        environment = dict(os.environ, GITHUB_EVENT_NAME=name, GITHUB_REF=ref,
                           GITHUB_EVENT_PATH=str(self.event), GITHUB_SHA=self.candidate,
                           GITHUB_OUTPUT=str(self.output), GITHUB_STEP_SUMMARY=str(self.summary),
                           CI_CHECKOUT_OUTCOME='success', CI_REF_PROTECTED='true',
                           CI_QUALIFICATION='ci', CI_ALLOW_REUSE='true', CI_TREE_DEADLINE='240',
                           GITHUB_API_URL='https://api.example.invalid',
                           GITHUB_REPOSITORY=REPOSITORY)
        environment.update(overrides)
        step = next(step for step in workflow('ci-tree-scope')['jobs']['compare']['steps']
                    if step.get('id') == 'compare')
        environment['WORKFLOW_SCRIPT'] = step['run'].split("<<'PYTHON'\n", 1)[1].rsplit('PYTHON', 1)[0]
        environment['RECEIPT_RESPONSES'] = json.dumps(receipts or {})
        subprocess.run([sys.executable, '-I', '-B', '-c', RECEIPT_FIXTURE], cwd=self.repo,
                       env=environment, check=True, timeout=15)
        return self.output.read_text(), self.summary.read_text()

    def receipts(self, workflow='ci.yml', event='push', jobs=None):
        if jobs is None:
            jobs = CI_JOBS
        prefix = f'/repos/{REPOSITORY}/actions'
        runs = {
            'query': {
                'head_sha': [self.base], 'branch': ['dev'], 'event': [event],
                'per_page': ['100'],
            },
            'body': {
                'total_count': 1,
                'workflow_runs': [{
                    'id': 123, 'run_attempt': 2, 'run_number': 100, 'head_sha': self.base,
                    'head_branch': 'dev', 'head_repository': {'full_name': REPOSITORY},
                    'event': event, 'status': 'completed', 'conclusion': 'success',
                    'created_at': datetime.now(timezone.utc).isoformat(),
                }],
            },
        }
        job_response = {
            'query': {'per_page': ['100']},
            'body': {'jobs': [
                {'name': name, 'conclusion': 'success',
                 'steps': [{'name': step, 'conclusion': 'success'} for step in steps]}
                for name, steps in jobs.items()
            ]},
        }
        return {f'{prefix}/workflows/{workflow}/runs': runs,
                f'{prefix}/runs/123/attempts/2/jobs': job_response}

    def pull(self, base=None, head=None):
        return {'number': 17, 'pull_request': {
            'base': {'sha': base or self.base, 'ref': 'dev'}, 'head': {'sha': head or self.head},
        }}

    def push(self, before=None):
        return {'ref': 'refs/heads/dev', 'before': before or self.base, 'after': self.candidate}

    def test_ancestry_only_merge_and_protected_push_prove_the_same_tree(self):
        self.assertNotEqual(self.base, self.candidate)
        tree = self.git('rev-parse', 'HEAD^{tree}')
        for name, event in (('pull_request', self.pull()), ('push', self.push())):
            with self.subTest(event=name):
                output, summary = self.compare(name, event, receipts=self.receipts())
                self.assertEqual('unchanged=true\n', output)
                for value in (self.base, self.candidate, tree, 'Trees match', 'Base run `123` attempt `2`'):
                    self.assertIn(value, summary)

    def test_equal_tree_requires_prior_completed_jobs(self):
        runs_path = f'/repos/{REPOSITORY}/actions/workflows/ci.yml/runs'
        jobs_path = f'/repos/{REPOSITORY}/actions/runs/123/attempts/2/jobs'
        for case in ('missing', 'cancelled', 'in_progress', 'other_sha', 'fork', 'skipped', 'legacy-coverage', 'unavailable'):
            with self.subTest(case=case):
                receipts = self.receipts()
                runs = receipts[runs_path]['body']['workflow_runs']
                if case == 'missing':
                    runs.clear()
                elif case == 'cancelled':
                    runs[0]['conclusion'] = 'cancelled'
                elif case == 'in_progress':
                    runs[0]['status'] = 'in_progress'
                elif case == 'other_sha':
                    runs[0]['head_sha'] = self.head
                elif case == 'fork':
                    runs[0]['head_repository']['full_name'] = 'fork/dockpipe'
                elif case == 'skipped':
                    receipts[jobs_path]['body']['jobs'][1]['conclusion'] = 'skipped'
                elif case == 'legacy-coverage':
                    for job in receipts[jobs_path]['body']['jobs']:
                        for step in job['steps']:
                            if step['name'] == 'Confirm fresh full Go runtime coverage':
                                step['name'] = 'Confirm full Go runtime coverage'
                else:
                    receipts[runs_path]['unavailable'] = True
                output, summary = self.compare('push', self.push(), receipts=receipts)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Trees match. Prior base qualification could not be verified.', summary)

    def test_native_only_reuses_a_full_native_dispatch(self):
        required_jobs = ('Native desktop host qualification', 'owned-symbols (macos-26)',
                         'owned-symbols (macos-26-intel)', 'windows-terminal', 'flatpak-host / desktop')
        for jobs in (required_jobs, required_jobs[:1]):
            with self.subTest(jobs=jobs):
                receipts = self.receipts('native-macos-symbols.yml', 'workflow_dispatch',
                                         dict.fromkeys(jobs, ()))
                output, summary = self.compare('pull_request', self.pull(), receipts=receipts,
                                               CI_QUALIFICATION='native')
                if jobs == required_jobs:
                    self.assertEqual('unchanged=true\n', output)
                    self.assertIn('Base run `123` attempt `2`', summary)
                else:
                    self.assertEqual('unchanged=false\n', output)
                    self.assertIn('Prior base qualification could not be verified', summary)

    def native_pull_receipts(self, *, pending=False, complete_within_budget=True):
        api = f'/repos/{REPOSITORY}'
        workflow = 'native-macos-symbols.yml'
        jobs = ('Native desktop host qualification', 'owned-symbols (macos-26)',
                'owned-symbols (macos-26-intel)', 'windows-terminal', 'flatpak-host / desktop')
        receipts = self.receipts(workflow, 'pull_request', dict.fromkeys(jobs, ()))
        run_path = f'{api}/actions/workflows/{workflow}/runs'
        listing = receipts[run_path]
        run = listing['body']['workflow_runs'][0]
        merge_sha = 'a' * 40
        refs = [
            {'ref': 'refs/pull/12/merge', 'sha': merge_sha,
             'path': f'{REPOSITORY}/.github/workflows/{name}.yml@{merge_sha}'}
            for name in ('flatpak', 'ci-tree-scope')
        ]
        run.update(path=f'.github/workflows/{workflow}', referenced_workflows=refs)
        receipts[run_path] = {'by_event': {
            'workflow_dispatch': {'body': {'total_count': 0, 'workflow_runs': []}},
            'pull_request': listing,
        }}
        receipts[f'{api}/pulls/12'] = {'body': {
            'number': 12,
            'head': {'sha': self.base, 'ref': 'dev', 'repo': {'full_name': REPOSITORY}},
            'base': {'sha': self.head, 'ref': 'staging', 'repo': {'full_name': REPOSITORY}},
        }}
        receipts[f'{api}/git/commits/{merge_sha}'] = {'body': {
            'sha': merge_sha,
            'tree': {'sha': self.git('rev-parse', f'{self.base}^{{tree}}')},
            'parents': [{'sha': self.head}, {'sha': self.base}],
        }}
        if pending:
            completed_run = dict(run)
            run.update(status='in_progress', conclusion=None)
            jobs_path = f'{api}/actions/runs/123/attempts/2/jobs'
            completed_platforms = receipts[jobs_path]
            initial_platforms = {
                'body': {'jobs': [dict(job, status='completed') for job in completed_platforms['body']['jobs']]},
                'at_completion': completed_platforms,
                'wait_seconds': 195 if complete_within_budget else 225,
            }
            initial_platforms['body']['jobs'][-1].update(status='in_progress', conclusion=None)
            receipts[jobs_path] = initial_platforms
            receipts[f'{api}/actions/runs/123'] = {
                'body': dict(run), 'at_completion': {'body': completed_run},
                'wait_seconds': initial_platforms['wait_seconds'],
            }
        return receipts

    def same_repo_pull(self):
        event = self.pull()
        event['pull_request']['head']['repo'] = {'full_name': REPOSITORY}
        return event

    def test_native_reuses_the_full_same_tree_promotion(self):
        for pending in (False, True):
            with self.subTest(pending=pending):
                receipts = self.native_pull_receipts(pending=pending)
                output, summary = self.compare('pull_request', self.same_repo_pull(),
                                               receipts=receipts, CI_QUALIFICATION='native')
                self.assertEqual('unchanged=true\n', output)
                self.assertIn('Native run `123` attempt `2` passed all platforms', summary)
                self.assertIn(f'Producer PR #12 qualified merge `{"a" * 40}`', summary)

    def test_native_timeout_and_partial_promotion_keep_full_ci(self):
        for case in ('time_limit', 'changed_attempt', 'superseded', 'two_running', 'skipped_platform', 'failure'):
            with self.subTest(case=case):
                api = f'/repos/{REPOSITORY}/actions'
                pending = case != 'skipped_platform'
                receipts = self.native_pull_receipts(pending=pending, complete_within_budget=case != 'time_limit')
                jobs = receipts[f'{api}/runs/123/attempts/2/jobs']['body']['jobs']
                if case == 'changed_attempt':
                    receipts[f'{api}/runs/123']['at_completion']['body']['run_attempt'] = 3
                elif case == 'superseded':
                    runs_path = f'{api}/workflows/native-macos-symbols.yml/runs'
                    listing = receipts[runs_path]['by_event']['pull_request']
                    completed_run = receipts[f'{api}/runs/123']['at_completion']['body']
                    newer = dict(completed_run, id=124, run_number=101, conclusion='failure')
                    listing.update(wait_seconds=195, at_completion={'body': {
                        'total_count': 2, 'workflow_runs': [completed_run, newer],
                    }})
                elif case == 'two_running':
                    jobs[-2].update(status='in_progress', conclusion=None)
                elif case == 'skipped_platform':
                    jobs[-1]['conclusion'] = 'skipped'
                elif case == 'failure':
                    receipts[f'{api}/runs/123']['at_completion']['body']['conclusion'] = 'failure'
                output, summary = self.compare('pull_request', self.same_repo_pull(),
                                               receipts=receipts, CI_QUALIFICATION='native')
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Prior base qualification could not be verified', summary)

    def test_slow_receipts_and_native_wait_share_the_job_budget(self):
        self.prepare_merged_pull_base()
        api = f'/repos/{REPOSITORY}'
        receipts = self.native_pull_receipts(pending=True, complete_within_budget=False)
        merged_lookup = f'{api}/commits/{self.base}/pulls'
        receipts[merged_lookup] = {'body': [], 'query': {'per_page': ['100']}}
        output, summary = self.compare(
            'pull_request', self.same_repo_pull(), receipts=receipts, CI_QUALIFICATION='native',
            RECEIPT_INITIAL_ELAPSED='55', RECEIPT_REQUEST_SECONDS='7.9',
        )
        self.assertEqual('unchanged=false\n', output)
        self.assertIn('comparison time budget exhausted', summary)

    def test_native_promotion_requires_proven_merge_and_repository(self):
        api = f'/repos/{REPOSITORY}'
        for case in ('consumer_fork', 'producer_fork', 'workflow_sha', 'merge_tree', 'merge_parent'):
            with self.subTest(case=case):
                receipts = self.native_pull_receipts()
                pull = self.same_repo_pull()
                producer = receipts[f'{api}/pulls/12']['body']
                merge = receipts[f'{api}/git/commits/{"a" * 40}']['body']
                listing = receipts[f'{api}/actions/workflows/native-macos-symbols.yml/runs']
                run = listing['by_event']['pull_request']['body']['workflow_runs'][0]
                if case == 'consumer_fork':
                    pull['pull_request']['head']['repo']['full_name'] = 'fork/dockpipe'
                elif case == 'producer_fork':
                    producer['head']['repo']['full_name'] = 'fork/dockpipe'
                elif case == 'workflow_sha':
                    run['referenced_workflows'][0]['sha'] = 'b' * 40
                elif case == 'merge_tree':
                    merge['tree']['sha'] = 'b' * 40
                else:
                    merge['parents'][1]['sha'] = self.head
                output, summary = self.compare('pull_request', pull, receipts=receipts,
                                               CI_QUALIFICATION='native')
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Prior base qualification could not be verified', summary)

    def prepare_merged_pull_base(self):
        self.base = self.candidate
        self.git('switch', '-c', 'history-only')
        self.git('commit', '--allow-empty', '-m', 'reconcile history')
        self.head = self.git('rev-parse', 'HEAD')
        self.git('switch', 'dev')
        self.git('merge', '--no-ff', 'history-only', '-m', 'synthetic unchanged candidate')
        self.candidate = self.git('rev-parse', 'HEAD')

    def merged_pull_receipts(self, qualification):
        previous_base, source = self.git('show', '-s', '--format=%P', self.base).split()
        native = qualification == 'native'
        workflow_name = 'native-macos-symbols.yml' if native else 'ci.yml'
        jobs = CI_JOBS
        if native:
            jobs = dict.fromkeys(('Native desktop host qualification', 'owned-symbols (macos-26)',
                                  'windows-terminal', 'flatpak-host / desktop'), ())
        receipts = self.receipts(workflow_name, 'pull_request', jobs)
        api = f'/repos/{REPOSITORY}'
        runs_path = f'{api}/actions/workflows/{workflow_name}/runs'
        listing = receipts[runs_path]
        listing['query']['head_sha'] = [source]
        listing['query']['branch'] = ['reviewed-topic']
        run = listing['body']['workflow_runs'][0]
        # The workflow's synthetic checkout and the final merge commit have
        # different commit IDs, with the same tree and ordered parents.
        synthetic = 'a' * 40
        referenced = ('ci-tree-scope', 'flatpak') if native else ('ci-tree-scope', 'go-sdk')
        run.update(head_sha=source, head_branch='reviewed-topic', path=f'.github/workflows/{workflow_name}',
                   referenced_workflows=[
                       {'ref': 'refs/pull/12/merge', 'sha': synthetic,
                        'path': f'{REPOSITORY}/.github/workflows/{name}.yml@{synthetic}'}
                       for name in referenced
                   ])
        earlier_event = 'workflow_dispatch' if native else 'push'
        receipts[runs_path] = {'by_event': {
            earlier_event: {'body': {'total_count': 0, 'workflow_runs': []}},
            'pull_request': listing,
        }}
        producer = {
            'number': 12, 'merged': True, 'merge_commit_sha': self.base,
            'merged_at': datetime.now(timezone.utc).isoformat(),
            'head': {'sha': source, 'ref': 'reviewed-topic', 'repo': {'full_name': REPOSITORY}},
            'base': {'sha': previous_base, 'ref': 'dev', 'repo': {'full_name': REPOSITORY}},
        }
        receipts[f'{api}/commits/{self.base}/pulls'] = {'body': [
            producer,
            {'number': 23, 'merge_commit_sha': None, 'merged_at': None},
        ]}
        receipts[f'{api}/pulls/12'] = {'body': dict(producer)}
        receipts[f'{api}/git/commits/{synthetic}'] = {'body': {
            'sha': synthetic, 'tree': {'sha': self.git('rev-parse', f'{self.base}^{{tree}}')},
            'parents': [{'sha': previous_base}, {'sha': source}],
        }}
        return receipts, run

    def test_reuses_full_qualification_of_the_pr_merged_as_the_base(self):
        self.prepare_merged_pull_base()
        for qualification in ('ci', 'native'):
            with self.subTest(qualification=qualification):
                receipts, _ = self.merged_pull_receipts(qualification)
                output, summary = self.compare('pull_request', self.same_repo_pull(), receipts=receipts,
                                               CI_QUALIFICATION=qualification)
                self.assertEqual('unchanged=true\n', output)
                self.assertIn('Run `123` attempt `2` passed the gated checks', summary)
                self.assertIn(f'Merged PR #12 qualified merge `{"a" * 40}`', summary)

    def test_merged_native_pr_without_intel_is_insufficient_for_promotion(self):
        self.prepare_merged_pull_base()
        api = f'/repos/{REPOSITORY}'

        for branch in ('staging', 'master'):
            with self.subTest(branch=branch):
                receipts, _ = self.merged_pull_receipts('native')
                runs = receipts[f'{api}/actions/workflows/native-macos-symbols.yml/runs']['by_event']
                runs['pull_request'] = {'by_branch': {
                    'reviewed-topic': runs['pull_request'],
                    branch: {'body': {'total_count': 0, 'workflow_runs': []}},
                }}
                receipts[f'{api}/pulls/12']['body']['base']['ref'] = branch
                event = self.same_repo_pull()
                event['pull_request']['base']['ref'] = branch

                output, _ = self.compare('pull_request', event, receipts=receipts, CI_QUALIFICATION='native')
                self.assertEqual('unchanged=false\n', output)

                jobs = receipts[f'{api}/actions/runs/123/attempts/2/jobs']['body']['jobs']
                jobs.append({'name': 'owned-symbols (macos-26-intel)', 'conclusion': 'success'})

                output, _ = self.compare('pull_request', event, receipts=receipts, CI_QUALIFICATION='native')
                self.assertEqual('unchanged=true\n', output)

    def test_merged_pr_requires_exact_tree_provenance_and_full_qualification(self):
        self.prepare_merged_pull_base()
        api = f'/repos/{REPOSITORY}'
        for case in ('different_tree', 'wrong_parent', 'wrong_final_merge', 'unmerged',
                     'fork', 'stale', 'skipped_required_step', 'incomplete_run'):
            with self.subTest(case=case):
                receipts, run = self.merged_pull_receipts('ci')
                pull = receipts[f'{api}/pulls/12']['body']
                merge = receipts[f'{api}/git/commits/{"a" * 40}']['body']
                if case == 'different_tree':
                    merge['tree']['sha'] = 'b' * 40
                elif case == 'wrong_parent':
                    merge['parents'][0]['sha'] = 'b' * 40
                elif case == 'wrong_final_merge':
                    pull['merge_commit_sha'] = 'b' * 40
                elif case == 'unmerged':
                    pull['merged'] = False
                elif case == 'fork':
                    pull['head'] = dict(pull['head'], repo={'full_name': 'fork/dockpipe'})
                elif case == 'stale':
                    run['created_at'] = (datetime.now(timezone.utc) - timedelta(days=2)).isoformat()
                elif case == 'skipped_required_step':
                    jobs = receipts[f'{api}/actions/runs/123/attempts/2/jobs']['body']['jobs']
                    jobs[0]['steps'][0]['conclusion'] = 'skipped'
                else:
                    run.update(status='in_progress', conclusion=None)
                output, summary = self.compare('pull_request', self.same_repo_pull(), receipts=receipts)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Prior base qualification could not be verified', summary)

    def test_stale_or_superseded_success_keeps_full_ci(self):
        runs_path = f'/repos/{REPOSITORY}/actions/workflows/ci.yml/runs'
        for case in ('stale', 'newer_failure', 'newer_in_progress', 'incomplete_listing'):
            with self.subTest(case=case):
                receipts = self.receipts()
                listing = receipts[runs_path]['body']
                run = listing['workflow_runs'][0]
                if case == 'stale':
                    run['created_at'] = (datetime.now(timezone.utc) - timedelta(days=2)).isoformat()
                elif case == 'incomplete_listing':
                    listing['total_count'] = 2
                else:
                    newer = dict(run, id=124, run_number=101)
                    if case == 'newer_failure':
                        newer['conclusion'] = 'failure'
                    else:
                        newer.update(status='in_progress', conclusion=None)
                    listing['workflow_runs'].append(newer)
                    listing['total_count'] = 2
                output, summary = self.compare('push', self.push(), receipts=receipts)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Prior base qualification could not be verified', summary)

    def test_reduced_ci_success_cannot_qualify_another_run(self):
        for index, required_steps in enumerate(CI_JOBS.values()):
            for step_index, name in enumerate(required_steps):
                with self.subTest(step=name, job=index):
                    receipts = self.receipts()
                    jobs_path = f'/repos/{REPOSITORY}/actions/runs/123/attempts/2/jobs'
                    jobs = receipts[jobs_path]['body']['jobs']
                    jobs[index]['steps'][step_index]['conclusion'] = 'skipped'
                    output, summary = self.compare('push', self.push(), receipts=receipts)
                    self.assertEqual('unchanged=false\n', output)
                    self.assertIn('Prior base qualification could not be verified', summary)

    def test_fresh_qualification_override_keeps_full_ci(self):
        output, summary = self.compare('push', self.push(), CI_ALLOW_REUSE='false')
        self.assertEqual('unchanged=false\n', output)
        self.assertIn('This caller requires fresh qualification', summary)

    def test_changed_content_keeps_full_ci_even_with_valid_ancestry(self):
        self.git('switch', 'feature')
        (self.repo / 'app.txt').write_text('updated\n')
        self.git('commit', '-am', 'change product content')
        self.head = self.git('rev-parse', 'HEAD')
        self.git('switch', '--detach', self.base)
        self.git('merge', '--no-ff', 'feature', '-m', 'changed candidate')
        self.candidate = self.git('rev-parse', 'HEAD')
        for name, event in (('pull_request', self.pull()), ('push', self.push())):
            with self.subTest(event=name):
                output, summary = self.compare(name, event)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Trees differ', summary)

    def test_unverifiable_checkout_or_comparison_keeps_full_ci(self):
        self.git('switch', '--detach', self.base)
        self.git('commit', '--allow-empty', '-m', 'divergent history with identical tree')
        divergent = self.git('rev-parse', 'HEAD')
        self.git('switch', 'dev')
        cases = (
            ('pull_request', self.pull(head=self.base), {}),
            ('pull_request', self.pull(), {'GITHUB_SHA': self.base}),
            ('pull_request', self.pull(), {'CI_CHECKOUT_OUTCOME': 'failure'}),
            ('push', self.push(before=divergent), {}),
            ('push', self.push(before='f' * 40), {}),
            ('push', {**self.push(), 'after': self.base}, {}),
            ('push', self.push(), {'CI_REF_PROTECTED': 'false'}),
            ('workflow_dispatch', {}, {}),
        )
        for name, event, overrides in cases:
            with self.subTest(event=name, data=event, overrides=overrides):
                output, summary = self.compare(name, event, **overrides)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Comparison could not be verified', summary)
        (self.repo / 'app.txt').write_text('dirty checkout\n')
        output, summary = self.compare('pull_request', self.pull())
        self.assertEqual('unchanged=false\n', output)
        self.assertIn('checkout does not match the exact event candidate', summary)

    def test_required_jobs_and_security_scans_still_run(self):
        compare_checkout = next(step for step in workflow('ci-tree-scope')['jobs']['compare']['steps']
                                if step.get('id') == 'checkout')
        self.assertEqual('true', compare_checkout['continue-on-error'])
        self.assertEqual('false', compare_checkout['with']['persist-credentials'])
        ci = workflow('ci')
        for name in ('test', 'test-windows'):
            job = ci['jobs'][name]
            self.assertIn(f"|| '{name}'", job['name'])
            self.assertNotIn('unchanged', job['if'])
            gated_steps = {step['name'] for step in job['steps'] if 'unchanged' in step.get('if', '')}
            self.assertEqual(set(CI_JOBS[name]) - {'Confirm fresh full Go runtime coverage'}, gated_steps)
            receipt = next(step for step in job['steps'] if step.get('name') == 'Confirm fresh full Go runtime coverage')
            for condition in ("steps.runtime.outcome == 'success'", "steps.scope.outputs.targets == ''",
                              "steps.scope.outputs.go_targets == ''"):
                self.assertIn(condition, receipt['if'])
        for name in ('govulncheck + gosec', 'Dockpipe workflow — test', 'Upload CI scan receipts'):
            step = next(step for step in ci['jobs']['test']['steps'] if step.get('name') == name)
            self.assertNotIn('unchanged', step.get('if', ''))
        self.assertNotIn('unchanged', ci['jobs']['staging-release']['if'])
        self.assertIn("vars.DOCKPIPE_RELEASE_ENABLED != 'true'",
                      ci['jobs']['tree-scope']['with']['allow_reuse'])
        self.assertNotIn('tree-scope', workflow('codeql')['jobs'])

    def test_native_gate_accepts_skips_only_with_successful_proof(self):
        native = workflow('native-macos-symbols')
        gate = native['jobs']['required-host']
        self.assertEqual('Native desktop host qualification', gate['name'])
        step = gate['steps'][0]
        self.assertIn("needs.tree-scope.result == 'success'", step['env']['VERIFIED_UNCHANGED'])
        required = ('owned-symbols', 'windows-terminal', 'flatpak-host')
        for decision, proof, result, succeeds in (
            (False, 'failure', 'success', True),
            (False, 'success', 'skipped', False),
            (True, 'success', 'skipped', True),
            (True, 'success', 'failure', False),
            (True, 'failure', 'skipped', False),
        ):
            with self.subTest(decision=decision, proof=proof, result=result):
                outcomes = {name: {'result': result} for name in required}
                outcomes['tree-scope'] = {'result': proof}
                outcomes['host-version'] = {'result': 'success'}
                outcomes['desktop-styles'] = {'result': 'skipped'}
                env = dict(os.environ, QUALIFICATION_RESULTS=json.dumps(outcomes),
                           VERIFIED_UNCHANGED=str(decision).lower())
                run = subprocess.run(['bash', '-c', step['run']], env=env, capture_output=True, timeout=15)
                self.assertEqual(succeeds, run.returncode == 0, run.stderr)


if __name__ == '__main__':
    unittest.main()
