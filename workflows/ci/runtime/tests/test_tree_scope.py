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
    'test': ('Runtime Go tests', 'Build amd64 .deb (for test_deb_install.sh)',
             'Shell unit tests', 'Integration tests (Docker)'),
    'test-windows': ('Pinned package-store composition on Windows', 'Runtime Go tests',
                     'clone-worktree include script (bash + git)'),
}

RECEIPT_FIXTURE = """
import io
import json
import os
import urllib.parse
from unittest.mock import patch


def respond(request, timeout):
    target = urllib.parse.urlsplit(request.full_url)
    responses = json.loads(os.environ['RECEIPT_RESPONSES'])
    response = responses[target.path]
    if 'query' in response:
        assert urllib.parse.parse_qs(target.query) == response['query'], target.query
    if response.get('unavailable'):
        raise OSError('Actions API unavailable')
    return io.BytesIO(json.dumps(response['body']).encode())


with patch('urllib.request.urlopen', side_effect=respond):
    exec(compile(os.environ['WORKFLOW_SCRIPT'], '<tree comparison>', 'exec'))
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
                           CI_QUALIFICATION='ci', CI_ALLOW_REUSE='true',
                           GITHUB_API_URL='https://api.example.invalid',
                           GITHUB_REPOSITORY=REPOSITORY)
        environment.update(overrides)
        step = workflow('ci-tree-scope')['jobs']['compare']['steps'][1]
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
        for case in ('missing', 'cancelled', 'in_progress', 'other_sha', 'fork', 'skipped', 'unavailable'):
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
                else:
                    receipts[runs_path]['unavailable'] = True
                output, summary = self.compare('push', self.push(), receipts=receipts)
                self.assertEqual('unchanged=false\n', output)
                self.assertIn('Trees match. Prior base qualification could not be verified.', summary)

    def test_native_only_reuses_a_full_native_dispatch(self):
        required_jobs = ('Native desktop host qualification', 'owned-symbols (macos-15)',
                         'owned-symbols (macos-15-intel)', 'windows-terminal', 'flatpak-host / desktop')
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
        compare_checkout = workflow('ci-tree-scope')['jobs']['compare']['steps'][0]
        self.assertEqual('true', compare_checkout['continue-on-error'])
        self.assertEqual('false', compare_checkout['with']['persist-credentials'])
        ci = workflow('ci')
        for name in ('test', 'test-windows'):
            job = ci['jobs'][name]
            self.assertIn(f"|| '{name}'", job['name'])
            self.assertNotIn('unchanged', job['if'])
            gated_steps = {step['name'] for step in job['steps'] if 'unchanged' in step.get('if', '')}
            self.assertEqual(set(CI_JOBS[name]), gated_steps)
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
        ):
            with self.subTest(decision=decision, proof=proof, result=result):
                outcomes = {name: {'result': result} for name in required}
                outcomes['tree-scope'] = {'result': proof}
                env = dict(os.environ, QUALIFICATION_RESULTS=json.dumps(outcomes),
                           VERIFIED_UNCHANGED=str(decision).lower())
                run = subprocess.run(['bash', '-c', step['run']], env=env, capture_output=True, timeout=15)
                self.assertEqual(succeeds, run.returncode == 0, run.stderr)


if __name__ == '__main__':
    unittest.main()
