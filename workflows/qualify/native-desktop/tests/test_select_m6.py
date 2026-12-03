"""Verify the M6 probe selects only an idle slot authorized for this workflow."""

import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

SCRIPT = Path(__file__).resolve().parents[1] / 'assets/scripts/select-m6.py'
SPEC = importlib.util.spec_from_file_location('select_m6', SCRIPT)
routing = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(routing)


class SelectM6Tests(unittest.TestCase):
    def setUp(self):
        self.repository = 'example-org/example-repo'
        self.group = {
            'name': 'dockpipe-m6',
            'visibility': 'all',
            'restricted_to_workflows': True,
            'allows_public_repositories': True,
            'selected_workflows': [f'{self.repository}/{routing.QUALIFICATION_WORKFLOW}'],
        }
        self.runner = {
            'busy': False,
            'status': 'online',
            'labels': [{'name': label} for label in ('self-hosted', 'macOS', 'ARM64', 'dockpipe-m6-arm64')],
        }

    def test_selects_available_runner_across_pages(self):
        pages = [{'runners': [dict(self.runner, busy=True)]}, {'runners': [self.runner]}]
        with mock.patch.object(routing, 'read_api', side_effect=[self.group, pages]) as request:
            self.assertTrue(routing.available('3', self.repository))
        request.assert_any_call('orgs/example-org/actions/runner-groups/3')
        request.assert_called_with(
            'orgs/example-org/actions/runner-groups/3/runners?per_page=100', paginate=True,
        )

    def test_busy_offline_and_nonmatching_runners_use_hosted(self):
        for runner in (dict(self.runner, busy=True), dict(self.runner, status='offline'),
                       dict(self.runner, labels=[]), dict(self.runner, busy=None)):
            with self.subTest(runner=runner):
                with mock.patch.object(routing, 'read_api',
                                       side_effect=[self.group, [{'runners': [runner]}]]):
                    self.assertFalse(routing.available('3', self.repository))

    def test_workflow_and_repository_access_are_required(self):
        for group in (dict(self.group, selected_workflows=[]),
                      dict(self.group, restricted_to_workflows=False),
                      dict(self.group, allows_public_repositories=False)):
            with self.subTest(group=group):
                with mock.patch.object(routing, 'read_api', return_value=group) as request:
                    self.assertFalse(routing.available('3', self.repository))
                    request.assert_called_once()

        selected = dict(self.group, visibility='selected')
        idle = [{'runners': [self.runner]}]
        with mock.patch.object(routing, 'read_api', side_effect=[selected, [{'repositories': []}]]):
            self.assertFalse(routing.available('3', self.repository))
        access = [{'repositories': [{'full_name': self.repository}]}]
        with mock.patch.object(routing, 'read_api', side_effect=[selected, access, idle]):
            self.assertTrue(routing.available('3', self.repository))

    def test_missing_configuration_and_probe_timeout_emit_hosted_fallback(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / 'output'
            for token, repo, calls in (
                ('', self.repository, 0),
                ('fixture-token', '', 0),
                ('fixture-token', '../example-repo', 0),
                ('fixture-token', self.repository, 1),
            ):
                with self.subTest(configured=bool(token), repository=repo):
                    output.write_text('')
                    variables = {'GITHUB_OUTPUT': str(output), 'GH_TOKEN': token,
                                 'DOCKPIPE_M6_RUNNER_GROUP_ID': '3',
                                 'GITHUB_REPOSITORY': repo}
                    with mock.patch.dict(os.environ, variables):
                        failure = subprocess.TimeoutExpired(['gh', 'api'], 8)
                        with mock.patch.object(routing, 'read_api', side_effect=failure) as request:
                            routing.main()
                    self.assertEqual(request.call_count, calls)
                    self.assertEqual(output.read_text(), 'available=false\n')


if __name__ == '__main__':
    unittest.main()
