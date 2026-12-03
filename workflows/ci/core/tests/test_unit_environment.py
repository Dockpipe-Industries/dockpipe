"""The canonical Go child owns fresh package state and no parent run context."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class GoUnitChildEnvironmentTests(unittest.TestCase):
    def test_real_child_retains_tool_inputs_and_isolates_parent_context(self):
        script = Path(__file__).resolve().parents[1] / 'assets/scripts/test.py'
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            go = root / 'selected-go'
            go.write_text('#!' + sys.executable + '\nimport json, os, sys\n'
                          'print(json.dumps({"arguments":sys.argv[1:], "cwd":os.getcwd(), "environment":dict(os.environ)}))\n')
            go.chmod(0o755)
            environment = dict(os.environ, DOCKPIPE_SOURCE_ROOT=str(root), DOCKPIPE_TEST_GO=str(go),
                               DOCKPIPE_EVENT_LOG='unrelated-parent-event-log', DOCKPIPE_PACKAGE_ROOT='parent-package',
                               DOCKPIPE_PACKAGES_ROOT='parent-packages', DOCKPIPE_BIN='parent-cli',
                               DOCKPIPE_GLOBAL_ROOT='parent-global', DOCKPIPE_SYSTEM_ROOT='parent-system',
                               DOCKPIPE_BOOTSTRAP_ARCHIVE='selected-bootstrap', DOCKPIPE_GO_SDK_ARCHIVE='selected-sdk',
                               GOCACHE='selected-go-cache', GOTMPDIR='parent-workflow-artifacts/gotmp')
            result = subprocess.run([sys.executable, str(script), '-run', 'OwnedTest', './...'],
                                    env=environment, check=True, capture_output=True, text=True, timeout=15)
            child = json.loads(result.stdout)
            self.assertEqual(child['arguments'], ['test', '-timeout=8m', '-run', 'OwnedTest', './...'])
            self.assertEqual(child['cwd'], str(root))
            diagnostic = subprocess.run(
                [sys.executable, str(script), './...'],
                env=dict(environment, GOFLAGS='-trimpath "-timeout=15m"'),
                check=True, capture_output=True, text=True, timeout=15,
            )
            self.assertEqual(json.loads(diagnostic.stdout)['arguments'], ['test', './...'])
            actual = child['environment']
            for name in ('DOCKPIPE_EVENT_LOG', 'DOCKPIPE_PACKAGE_ROOT', 'DOCKPIPE_PACKAGES_ROOT',
                         'DOCKPIPE_BIN', 'DOCKPIPE_SOURCE_ROOT'):
                self.assertNotIn(name, actual)
            for name in ('DOCKPIPE_TEST_GO', 'DOCKPIPE_BOOTSTRAP_ARCHIVE', 'DOCKPIPE_GO_SDK_ARCHIVE', 'GOCACHE'):
                self.assertEqual(actual[name], environment[name])
            self.assertNotEqual(actual['DOCKPIPE_GLOBAL_ROOT'], environment['DOCKPIPE_GLOBAL_ROOT'])
            self.assertNotEqual(actual['DOCKPIPE_SYSTEM_ROOT'], environment['DOCKPIPE_SYSTEM_ROOT'])
            temporary_root = str(Path(actual['DOCKPIPE_GLOBAL_ROOT']).parent)
            for name in ('TMPDIR', 'TMP', 'TEMP', 'GOTMPDIR'):
                self.assertEqual(actual[name], temporary_root)
            if os.name == 'posix':
                self.assertEqual(Path(temporary_root).parent, Path('/tmp').resolve())
                self.assertTrue(Path(temporary_root).name.startswith('dp-unit-'))

    @unittest.skipIf(os.name != 'posix', 'POSIX fake Go executable')
    def test_summary_orders_timings_and_preserves_the_test_exit(self):
        script = Path(__file__).resolve().parents[1] / 'assets/scripts/test.py'
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            summary = root / 'summary.md'
            go = root / 'selected-go'
            go.write_text(
                '#!/bin/sh\n'
                "printf 'ok\\tfast/package\\t0.010s\\nFAIL\\tslow/package\\t3.750s\\n'\n"
                'exit 1\n'
            )
            go.chmod(0o755)
            environment = dict(os.environ, DOCKPIPE_TEST_GO=str(go), GITHUB_STEP_SUMMARY=str(summary))

            result = subprocess.run([sys.executable, str(script), './...'], env=environment,
                                    capture_output=True, text=True, timeout=15)

            self.assertEqual(1, result.returncode)
            self.assertIn('FAIL\tslow/package\t3.750s', result.stdout)
            rows = [line for line in summary.read_text().splitlines() if line.startswith('| `')]
            self.assertEqual(['| `slow/package` | 3.75 |', '| `fast/package` | 0.01 |'], rows)

    def test_full_native_suites_start_with_the_platform_slowest_packages(self):
        script = Path(__file__).resolve().parents[1] / 'assets/scripts/test.py'
        specification = importlib.util.spec_from_file_location('go_unit_runner', script)
        runner = importlib.util.module_from_spec(specification)
        specification.loader.exec_module(runner)
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory).resolve(strict=True)
            self.assertEqual(['./...'], runner.go_test_arguments([], source, 'nt'))
            paths = ['src/lib/infrastructure/remote', 'src/lib/infrastructure/workspacegit']
            for path in paths:
                (source / path).mkdir(parents=True)
            packages = ['./' + path for path in paths]

            self.assertEqual([*packages, './...'], runner.go_test_arguments([], source, 'posix'))
            self.assertEqual(['-count=1', *reversed(packages), './...'],
                             runner.go_test_arguments(['-count=1', './...'], source, 'nt'))
            custom = ['-run', 'OwnedTest', './src/lib/infrastructure/...']
            self.assertEqual(custom, runner.go_test_arguments(custom, source, 'nt'))
            self.assertEqual(custom, runner.go_test_arguments(custom, source, 'nt', prioritize_ci=True))

            contained = ['-parallel', '2', './...']
            self.assertEqual(contained, runner.go_test_arguments(contained, source, 'posix'))
            self.assertEqual(['-parallel', '2', *packages, './...'],
                             runner.go_test_arguments(contained, source, 'posix', prioritize_ci=True))

            scoped = ['-count=1', './src/cmd', *packages]
            self.assertEqual(scoped, runner.go_test_arguments(scoped, source, 'nt'))
            for platform, ordered in (('posix', packages), ('nt', list(reversed(packages)))):
                with self.subTest(platform=platform):
                    self.assertEqual(['-count=1', *ordered, './src/cmd'],
                                     runner.go_test_arguments(scoped, source, platform, prioritize_ci=True))
                    limited = ['-count=1', './src/cmd', packages[0]]
                    self.assertEqual(['-count=1', packages[0], './src/cmd'],
                                     runner.go_test_arguments(limited, source, platform, prioritize_ci=True))

            if os.name == 'posix':
                alias = source / paths[0]
                alias.rmdir()
                alias.symlink_to(source / paths[1], target_is_directory=True)
                self.assertEqual([packages[1], './...'],
                                 runner.go_test_arguments([], source, 'posix'))

    @unittest.skipIf(sys.platform == 'win32', 'POSIX temporary-directory alias')
    def test_linked_temporary_root_is_canonicalized_before_child_execution(self):
        script = Path(__file__).resolve().parents[1] / 'assets/scripts/test.py'
        specification = importlib.util.spec_from_file_location('go_unit_runner', script)
        runner = importlib.util.module_from_spec(specification)
        specification.loader.exec_module(runner)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            target = root / 'real'
            target.mkdir()
            alias = root / 'alias'
            alias.symlink_to(target, target_is_directory=True)

            environment = runner.unit_environment({'TMPDIR': str(alias)}, alias)

            for name in ('TMPDIR', 'TMP', 'TEMP', 'GOTMPDIR'):
                self.assertEqual(environment[name], str(target))
            self.assertEqual(environment['DOCKPIPE_GLOBAL_ROOT'], str(target / 'global'))
            self.assertEqual(environment['DOCKPIPE_SYSTEM_ROOT'], str(target / 'system'))

    @unittest.skipIf(os.name != 'posix', 'POSIX isolated Go runner')
    def test_container_temporary_parent_applies_to_compiler_and_fixtures(self):
        script = Path(__file__).resolve().parents[1] / 'assets/scripts/test.py'
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary).resolve()
            go = parent / 'selected-go'
            go.write_text(
                '#!' + sys.executable + '\n'
                'import json, os, sys\n'
                'print(json.dumps({"arguments": sys.argv[1:], "environment": dict(os.environ)}))\n'
            )
            go.chmod(0o755)

            environment = dict(os.environ, DOCKPIPE_TEST_GO=str(go),
                               DOCKPIPE_TEST_TEMP_PARENT=str(parent))
            result = subprocess.run([sys.executable, str(script)], env=environment, check=True,
                                    capture_output=True, text=True, timeout=15)

            observed = json.loads(result.stdout)
            self.assertEqual(observed['arguments'], [
                'test', '-timeout=8m', './src/lib/infrastructure/remote',
                './src/lib/infrastructure/workspacegit', './...',
            ])
            fixture_environment = observed['environment']
            self.assertEqual(fixture_environment['GOTMPDIR'], fixture_environment['TMPDIR'])
            fixture = Path(fixture_environment['GOTMPDIR'])
            self.assertEqual(fixture.parent, parent)
            self.assertFalse(fixture.exists())


if __name__ == '__main__':
    unittest.main()
