import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest


LAUNCHER = Path(__file__).resolve().parents[1] / "assets/scripts/test-launcher.py"


@unittest.skipUnless(sys.platform in ("linux", "darwin"), "requires Unix sockets")
class TestLauncher(unittest.TestCase):
    def setUp(self):
        # The supervisor binds a Unix socket below each fixture slot.
        directory = tempfile.TemporaryDirectory(dir="/tmp")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        executables = tempfile.TemporaryDirectory()
        self.addCleanup(executables.cleanup)
        self.child = Path(executables.name) / "candidate"
        self.child.write_text(f"""#!{sys.executable}
import os
from pathlib import Path
import signal
import sys

assert sys.argv[1] == "--allow-second-instance"
assert os.environ["DOCKPIPE_TEST_SUPERVISED_RESTART"] == "1"
os.fstat(int(os.environ["DOCKPIPE_TEST_SLOT_FD"]))
observation = Path(sys.argv[2])
label = os.environ["DOCKPIPE_TEST_WINDOW_LABEL"]
if label == "original" and not observation.with_suffix(".restart").exists():
    observation.with_suffix(".restart").touch()
    sys.exit(75)
temporary = observation.with_suffix(".tmp")
temporary.write_text(f"{{label}} {{os.getpid()}}")
temporary.replace(observation)
signal.pause()
""")
        self.child.chmod(0o700)

    def launch(self, slot, label, *, capture_error=False):
        parent = subprocess.Popen([
            sys.executable, str(LAUNCHER), "--slot", str(self.root / slot),
            "--label", label, str(self.child), str(self.root / label),
        ], stderr=subprocess.PIPE if capture_error else None, text=True)
        if parent.stderr is not None:
            self.addCleanup(parent.stderr.close)
        self.addCleanup(self.stop, parent)
        return parent

    def start(self, slot, label):
        observation = self.root / label
        parent = self.launch(slot, label)
        deadline = time.monotonic() + 20
        while not observation.exists() and parent.poll() is None and time.monotonic() < deadline:
            time.sleep(0.05)
        self.assertTrue(observation.exists(), f"candidate did not publish readiness (supervisor status {parent.poll()})")
        ready_label, ready_pid = observation.read_text().split()
        candidate_pid = int(ready_pid)
        self.addCleanup(self.stop_candidate, candidate_pid)
        self.assertEqual(ready_label, label)
        os.kill(candidate_pid, 0)
        return parent, candidate_pid

    def test_replaces_owned_candidate_and_keeps_other_slot(self):
        original, original_pid = self.start("primary", "original")
        self.assertTrue((self.root / "original.restart").exists())
        unrelated, unrelated_pid = self.start("other", "unrelated")
        replacement, replacement_pid = self.start("primary", "replacement")

        self.assertEqual(original.wait(timeout=20), 0)
        with self.assertRaises(ProcessLookupError):
            os.kill(original_pid, 0)
        self.assertIsNone(unrelated.poll())
        os.kill(unrelated_pid, 0)
        self.assertIsNone(replacement.poll())
        os.kill(replacement_pid, 0)

    def test_refuses_to_replace_candidate_after_supervisor_is_killed(self):
        original, original_pid = self.start("primary", "original")
        original.kill()
        original.wait(timeout=20)

        replacement = self.launch("primary", "replacement", capture_error=True)
        _, error = replacement.communicate(timeout=20)
        self.assertEqual(replacement.returncode, 1)
        self.assertIn("the previous candidate still owns the test slot", error)
        self.assertFalse((self.root / "replacement").exists())
        os.kill(original_pid, 0)

    @staticmethod
    def stop_candidate(pid):
        try:
            os.kill(pid, signal.SIGTERM)
        except ProcessLookupError:
            pass

    @staticmethod
    def stop(process):
        if process.poll() is None:
            process.send_signal(signal.SIGTERM)
            process.wait(timeout=20)


if __name__ == "__main__":
    unittest.main()
