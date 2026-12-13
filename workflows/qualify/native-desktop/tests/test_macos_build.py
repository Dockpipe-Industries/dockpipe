"""Exercise hosted macOS sizing and SDK reuse without downloading Qt."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

SCRIPTS = Path(__file__).resolve().parents[1] / 'assets/scripts'


@unittest.skipUnless(os.name == 'posix' and shutil.which('bash'), 'requires Bash on a POSIX host')
class MacBuildTests(unittest.TestCase):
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
            ('auto', 3, 16, 3),
            ('auto', 8, 16, 4),
            ('auto', 8, 8, 2),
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
