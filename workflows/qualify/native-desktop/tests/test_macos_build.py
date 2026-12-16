"""Exercise hosted macOS sizing and SDK reuse without downloading Qt."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

SCRIPTS = Path(__file__).resolve().parents[1] / 'assets/scripts'


@unittest.skipUnless(os.name == 'posix' and shutil.which('bash'), 'requires Bash on a POSIX host')
class MacBuildTests(unittest.TestCase):
    def test_workspace_tools_are_built_selected_and_required(self):
        root = SCRIPTS.parents[4]
        targets = (root / 'src/dockpipe-app/cmake/MacOSQualification.cmake').read_text()
        script = (SCRIPTS / 'macos.sh').read_text()
        selection = re.search(r"-R '([^']+)'", script)
        self.assertIsNotNone(selection)
        required = re.findall(r'--require ([-a-z]+)', script)

        self.assertIn('package-navigation-test', targets.split())
        for route in ('sidebar', 'keyboard', 'compact', 'view'):
            case = 'package-navigation-' + route
            with self.subTest(case=case):
                self.assertIsNotNone(re.fullmatch(selection.group(1), case))
                self.assertEqual(required.count(case), 1)

        for case in ('workspace-split-view', 'package-surface', 'native-display-session', 'terminal-widget'):
            with self.subTest(case=case):
                self.assertIn(case + '-test', targets.split())
                self.assertIsNotNone(re.fullmatch(selection.group(1), case))
                self.assertEqual(required.count(case), 1)

        self.assertIn('dashboard-page-test', targets.split())
        self.assertIsNotNone(re.fullmatch(selection.group(1), 'dashboard-package-widget'))
        self.assertEqual(required.count('dashboard-package-widget'), 1)

    def test_compile_workers_respect_capacity_and_explicit_overrides(self):
        command = """
            source ./macos-workers.sh
            sysctl() {
                case "$2" in
                    hw.physicalcpu) echo "$CORES" ;;
                    hw.memsize) echo "$MEMORY" ;;
                    *) return 1 ;;
                esac
            }
            native_build_workers "$1"
        """
        cases = [
            ('auto', 3, 7, 3),
            ('auto', 2, 16, 2),
            ('auto', 8, 16, 4),
            ('auto', 8, 8, 3),
            ('auto', 2, 4, 1),
            ('2', 8, 32, 2),
            ('5', 8, 32, None),
        ]
        for mode, cores, gib, expected in cases:
            with self.subTest(mode=mode, cores=cores, gib=gib):
                result = subprocess.run(
                    ['bash', '-eu', '-c', command, 'workers', mode],
                    cwd=SCRIPTS,
                    env=dict(os.environ, CORES=str(cores), MEMORY=str(gib * 1024**3)),
                    capture_output=True, text=True, timeout=5,
                )
                if expected is None:
                    self.assertNotEqual(result.returncode, 0)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.strip(), str(expected))

    def test_only_complete_hosted_qt_skips_installation(self):
        command = """
            python3() {
                echo "installer started"
                return 42
            }
            source ./macos-qt.sh
            echo "$CMAKE_PREFIX_PATH"
        """
        with tempfile.TemporaryDirectory() as directory:
            sdk = Path(directory) / 'Qt/6.10.3/macos'
            deploy = sdk / 'bin/macdeployqt'
            deploy.parent.mkdir(parents=True)
            deploy.touch(mode=0o755)

            for module in ('Qt6WebEngineCore', 'Qt6WebChannel', 'Qt6Positioning'):
                config = sdk / 'lib/cmake' / module / f'{module}Config.cmake'
                config.parent.mkdir(parents=True)
                config.touch()

            for hosted, complete in [(True, True), (False, True), (True, False)]:
                with self.subTest(hosted=hosted, complete=complete):
                    if not complete:
                        deploy.unlink()

                    environment = dict(os.environ, RUNNER_TEMP=directory,
                                       DOCKPIPE_NATIVE_ROOT=directory if hosted else '')
                    result = subprocess.run(
                        ['bash', '-eu', '-c', command], cwd=SCRIPTS, env=environment,
                        capture_output=True, text=True, timeout=5,
                    )
                    if hosted and complete:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn(str(sdk), result.stdout)
                    else:
                        self.assertEqual(result.returncode, 42)
                        self.assertIn('installer started', result.stdout)

    def test_unavailable_ccache_falls_back_but_invalid_download_fails_closed(self):
        command = """
            unset CMAKE_CXX_COMPILER_LAUNCHER
            curl() {
                while [[ "$1" != --output ]]; do
                    shift
                done

                printf 'invalid archive' > "$2"
                return "$CURL_RESULT"
            }

            tar() {
                echo 'unexpected extraction'
                return 1
            }

            source ./macos-ccache.sh
            enable_native_ccache
            test -z "${CMAKE_CXX_COMPILER_LAUNCHER:-}"
        """
        with tempfile.TemporaryDirectory() as directory:
            for curl_result in ('28', '0'):
                with self.subTest(curl_result=curl_result):
                    environment = dict(os.environ, RUNNER_TEMP=directory, CURL_RESULT=curl_result)
                    result = subprocess.run(
                        ['bash', '-eu', '-o', 'pipefail', '-c', command], cwd=SCRIPTS,
                        env=environment, capture_output=True, text=True, timeout=5,
                    )
                    self.assertNotIn('unexpected extraction', result.stdout)
                    if curl_result == '28':
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn('uncached native build', result.stdout)
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn('FAILED', result.stdout)
