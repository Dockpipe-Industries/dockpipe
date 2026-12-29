"""Exercise the native installer with isolated manager and identity fixtures."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


@unittest.skipUnless(os.name == "posix", "requires a POSIX shell")
class NativeManagerTest(unittest.TestCase):
    def setUp(self):
        installer = Path(__file__).resolve().parents[3] / "install/distribution/assets/scripts/install.sh"
        source = installer.read_text(encoding="utf-8")
        helper = source.split("run_root() {", 1)[1].split("\n}", 1)[0]
        self.script = 'set -eu\nid=fixture\ngoarch=arm64\nrun_root() {' + helper + '\n}\nrun_root "$MANAGER" install example'

    def test_manager_preflight(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for manager in ("apk", "dnf", "yum", "rpm", "pacman", "apt-get"):
                with self.subTest(manager=manager):
                    identity = root / "id"
                    identity.write_text("#!/bin/sh\necho 0\n")
                    identity.chmod(0o700)
                    env = dict(PATH=directory, MANAGER=manager)
                    command = ["/bin/sh", "-c", self.script]
                    missing = subprocess.run(command, env=env, capture_output=True, text=True)
                    self.assertNotEqual(missing.returncode, 0)
                    self.assertIn("DOCKPIPE_INSTALL_MODE=portable", missing.stderr)

                    tool = root / manager
                    tool.write_text('#!/bin/sh\nif [ "$1" = --version ]; then exit "$STATUS"; fi\necho "$*"\n')
                    tool.chmod(0o700)
                    for status in ("1", "0"):
                        result = subprocess.run(command, env=dict(env, STATUS=status), capture_output=True, text=True)
                        self.assertEqual(result.returncode, int(status))
                        self.assertEqual(result.stdout, "install example\n" if status == "0" else "")

                    identity.write_text("#!/bin/sh\necho 1000\n")
                    denied = subprocess.run(command, env=dict(env, STATUS="0"), capture_output=True, text=True)
                    self.assertNotEqual(denied.returncode, 0)
                    self.assertIn("sudo", denied.stderr)
                    self.assertEqual(denied.stdout, "")

    def test_manager_only_on_sudo_path(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            elevated = root / "elevated"
            elevated.mkdir()
            calls = root / "calls"
            tools = {
                root / "id": "echo 1000",
                root / "sudo": """
if [ "$1" = --version ]; then
    exit 0
fi
export PATH="$ROOT_BIN"
exec "$@"
""",
                elevated / "apt-get": """
echo "$*" >> "$CALLS"
if [ "$1" = --version ]; then
    exit "$STATUS"
fi
""",
            }
            for path, body in tools.items():
                path.write_text("#!/bin/sh\n" + body)
                path.chmod(0o700)

            env = dict(PATH=directory, MANAGER="apt-get", ROOT_BIN=str(elevated), CALLS=str(calls))
            for status in ("1", "0"):
                result = subprocess.run(
                    ["/bin/sh", "-c", self.script],
                    env=dict(env, STATUS=status),
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(result.returncode, int(status), result.stderr)

            self.assertEqual(calls.read_text().splitlines(), ["--version", "--version", "install example"])
