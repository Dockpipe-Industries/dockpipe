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
    def test_replaces_owned_candidate_and_keeps_other_slot(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            child = root / "candidate"
            child.write_text(f"""#!{sys.executable}
import os
from pathlib import Path
import signal
import sys

assert sys.argv[1] == "--allow-second-instance"
assert os.environ["DOCKPIPE_TEST_SUPERVISED_RESTART"] == "1"
observation = Path(sys.argv[2])
label = os.environ["DOCKPIPE_TEST_WINDOW_LABEL"]
if label == "original" and not observation.with_suffix(".restart").exists():
    observation.with_suffix(".restart").touch()
    sys.exit(75)
temporary = observation.with_suffix(".tmp")
temporary.write_text(label)
temporary.replace(observation)
signal.pause()
""")
            child.chmod(0o700)

            def start(slot, label):
                observation = root / label
                parent = subprocess.Popen([
                    sys.executable, str(LAUNCHER), "--slot", str(root / slot),
                    "--label", label, str(child), str(observation),
                ])
                self.addCleanup(self.stop, parent)
                deadline = time.monotonic() + 20
                while not observation.exists() and parent.poll() is None and time.monotonic() < deadline:
                    time.sleep(0.05)
                self.assertEqual(observation.read_text(), label)
                return parent

            original = start("primary", "original")
            self.assertTrue((root / "original.restart").exists())
            unrelated = start("other", "unrelated")
            replacement = start("primary", "replacement")

            self.assertEqual(original.wait(timeout=20), 0)
            self.assertIsNone(unrelated.poll())
            self.assertIsNone(replacement.poll())
            self.stop(replacement)
            self.stop(unrelated)

    @staticmethod
    def stop(process):
        if process.poll() is None:
            process.send_signal(signal.SIGTERM)
            process.wait(timeout=20)


if __name__ == "__main__":
    unittest.main()
