"""Check the actual hosted release gates without starting a release."""
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[4]


class ReleasePreflightTests(unittest.TestCase):
    def test_missing_runner_archive_blocks_both_channels_before_release(self):
        workflow = yaml.safe_load((ROOT / ".github/workflows/release.yml").read_text())
        for job, channel in (("publish", "release"), ("publish-staging", "staging")):
            with self.subTest(job=job), tempfile.TemporaryDirectory() as scratch:
                steps = workflow["jobs"][job]["steps"]
                gate = next(step for step in steps if "--validate-only" in step.get("run", ""))
                release = next(step for step in steps if "action-gh-release@" in step.get("uses", ""))
                self.assertLess(steps.index(gate), steps.index(release))
                self.assertNotIn("if", gate)
                self.assertFalse(gate.get("continue-on-error"))

                entry = f"workflows/publish/r2/{channel}.yml"
                command = ["python3", "workflows/shared/launch.py", entry]
                self.assertEqual(shlex.split(gate["run"]), [*command[:2], "--validate-only", entry])
                self.assertIn(" ".join(command), [step.get("run") for step in steps])
                self.assertNotIn("trusted_executable", (ROOT / entry).read_text())

                environment = dict(os.environ, DOCKPIPE_BOOTSTRAP_ARCHIVE=str(Path(scratch) / "missing"))
                result = subprocess.run(shlex.split(gate["run"]), cwd=ROOT, env=environment,
                                        capture_output=True, text=True, timeout=30)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Bootstrap archive size differs", result.stderr)
