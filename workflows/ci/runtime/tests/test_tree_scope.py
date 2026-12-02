"""Exercise the hosted comparison against real Git commits and workflow guards."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


WORKFLOWS = Path(__file__).resolve().parents[4] / '.github/workflows'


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

    def compare(self, name, event, **overrides):
        self.event.write_text(json.dumps(event), encoding='utf-8')
        self.output.write_text('', encoding='utf-8')
        self.summary.write_text('', encoding='utf-8')
        ref = 'refs/pull/17/merge' if name == 'pull_request' else 'refs/heads/dev'
        environment = dict(os.environ, GITHUB_EVENT_NAME=name, GITHUB_REF=ref,
                           GITHUB_EVENT_PATH=str(self.event), GITHUB_SHA=self.candidate,
                           GITHUB_OUTPUT=str(self.output), GITHUB_STEP_SUMMARY=str(self.summary),
                           CI_CHECKOUT_OUTCOME='success', CI_REF_PROTECTED='true')
        environment.update(overrides)
        step = workflow('ci-tree-scope')['jobs']['compare']['steps'][1]
        subprocess.run(['bash', '-c', step['run']], cwd=self.repo, env=environment,
                       check=True, timeout=15)
        return self.output.read_text(), self.summary.read_text()

    def pull(self, base=None, head=None):
        return {'number': 17, 'pull_request': {
            'base': {'sha': base or self.base}, 'head': {'sha': head or self.head},
        }}

    def push(self, before=None):
        return {'ref': 'refs/heads/dev', 'before': before or self.base, 'after': self.candidate}

    def test_ancestry_only_merge_and_protected_push_prove_the_same_tree(self):
        self.assertNotEqual(self.base, self.candidate)
        tree = self.git('rev-parse', 'HEAD^{tree}')
        for name, event in (('pull_request', self.pull()), ('push', self.push())):
            with self.subTest(event=name):
                output, summary = self.compare(name, event)
                self.assertEqual('unchanged=true\n', output)
                for value in (self.base, self.candidate, tree, 'Trees match'):
                    self.assertIn(value, summary)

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
        for name in ('govulncheck + gosec', 'Dockpipe workflow — test', 'Upload CI scan receipts'):
            step = next(step for step in ci['jobs']['test']['steps'] if step.get('name') == name)
            self.assertNotIn('unchanged', step.get('if', ''))
        self.assertNotIn('unchanged', ci['jobs']['staging-release']['if'])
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
