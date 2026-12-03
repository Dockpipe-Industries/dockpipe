"""Check that native WorkspaceGit qualification cannot pass an empty run."""
import importlib.util
import json
from pathlib import Path
import unittest
from unittest import mock


SCRIPT = Path(__file__).resolve().parents[1] / 'assets/scripts/workspace-git.py'
SPECIFICATION = importlib.util.spec_from_file_location('native_workspace_git', SCRIPT)
qualify = importlib.util.module_from_spec(SPECIFICATION)
SPECIFICATION.loader.exec_module(qualify)


class WorkspaceGitQualificationTests(unittest.TestCase):
    def test_requires_a_successful_package_and_a_passing_top_level_test(self):
        package_passed = {'Package': qualify.PACKAGE, 'Action': 'pass'}
        test_passed = {**package_passed, 'Test': 'TestWorkspaceGitPushAndFastForwardPull'}
        skipped = {**test_passed, 'Action': 'skip'}
        unrelated = {**test_passed, 'Package': 'dockpipe/src/lib/infrastructure'}
        scenarios = [
            ('real test', [test_passed, package_passed], 0, 0),
            ('no match', [package_passed], 0, 1),
            ('only skips', [skipped, package_passed], 0, 1),
            ('different package', [unrelated, package_passed], 0, 1),
            ('missing package result', [test_passed], 0, 1),
            ('failed process', [test_passed, package_passed], 2, 2),
        ]
        for name, events, status, expected in scenarios:
            with self.subTest(name=name):
                with mock.patch.object(qualify.subprocess, 'Popen') as spawn:
                    child = spawn.return_value.__enter__.return_value
                    child.stdout = iter(json.dumps(event) + '\n' for event in events)
                    child.wait.return_value = status

                    self.assertEqual(expected, qualify.main(['2']))
                    self.assertEqual(
                        spawn.call_args.args[0],
                        ['go', 'test', '-json', '-p', '2', '-count=1', './src/lib/infrastructure/workspacegit'],
                    )


if __name__ == '__main__':
    unittest.main()
