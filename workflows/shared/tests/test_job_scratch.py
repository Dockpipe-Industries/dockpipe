"""Exercise the Actions entry points on a persistent filesystem."""
import hashlib
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[3]
ACTION = ROOT / ".github/actions/job-scratch"
NODE = shutil.which("node")


@unittest.skipUnless(NODE, "Node is required to replay Actions JavaScript entry points")
class JobScratchTest(unittest.TestCase):
    def start(self, runner_temp, commands, run_id, cleanup_failure="error", stable=False):
        commands.mkdir()
        environment = dict(os.environ, RUNNER_TEMP=str(runner_temp),
                           GITHUB_ENV=str(commands / "env"), GITHUB_STATE=str(commands / "state"),
                           GITHUB_RUN_ID=str(run_id), GITHUB_RUN_ATTEMPT="1", GITHUB_JOB="fixture",
                           GITHUB_STEP_SUMMARY=str(commands / "summary"))
        environment["INPUT_STABLE-BUILD-PATH"] = str(stable).lower()
        environment["INPUT_CLEANUP-FAILURE"] = cleanup_failure
        self.run_action("setup.cjs", environment)
        for line in (commands / "env").read_text().splitlines():
            key, value = line.split("=", 1)
            environment[key] = value
        for line in (commands / "state").read_text().splitlines():
            key, value = line.split("=", 1)
            environment[f"STATE_{key}"] = value
        return environment

    def run_action(self, script, environment, check=True):
        return subprocess.run([NODE, str(ACTION / script)], env=environment, check=check,
                              capture_output=True, text=True, timeout=15)

    @unittest.skipUnless(os.name == "posix", "POSIX signal and symlink fixture")
    def test_completed_failed_and_interrupted_jobs_leave_sibling_and_inputs_intact(self):
        with tempfile.TemporaryDirectory(prefix="scratch replay ") as temporary:
            root = Path(temporary)
            runner = root / "runner temp"
            runner.mkdir()
            protected = {}
            for name in ("checkout", "tool cache", "runner install"):
                area = root / name
                area.mkdir()
                marker = area / "keep"
                marker.write_text(name)
                protected[marker] = name

            sibling = self.start(runner, root / "sibling commands", 365)
            sibling_scratch = Path(sibling["DOCKPIPE_CI_SCRATCH"])
            active = sibling_scratch / "work"
            active.write_text("active sibling")
            payload = b"Dockpipe release fixture\0" * 131072
            published = root / "published.zip"

            for run_id, outcome in enumerate(("success", "failure", "interrupted"), 366):
                environment = self.start(runner, root / f"commands-{run_id}", run_id)
                scratch = Path(environment["DOCKPIPE_CI_SCRATCH"])
                self.assertNotEqual(scratch, sibling_scratch)
                self.assertEqual(Path(environment["TMPDIR"]).resolve(), scratch / "tmp")
                self.assertEqual(Path(environment["GOTMPDIR"]).resolve(), scratch / "tmp")
                (scratch / "link-to-checkout").symlink_to(root / "checkout", target_is_directory=True)
                package = scratch / "package.bin"
                package.write_bytes(payload)
                self.run_action("storage.cjs", environment)

                if outcome == "success":
                    with zipfile.ZipFile(published, "w") as artifact:
                        artifact.write(package, package.name)
                elif outcome == "failure":
                    failed = subprocess.run([sys.executable, "-c", "raise SystemExit(1)"],
                                            env=environment, check=False)
                    self.assertEqual(failed.returncode, 1)
                else:
                    with subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"],
                                          env=environment) as worker:
                        worker.kill()
                        self.assertEqual(worker.wait(timeout=10), -signal.SIGKILL)

                # The Actions scheduler invokes the registered post phase after job steps.
                self.run_action("cleanup.cjs", environment)
                self.run_action("cleanup.cjs", environment)
                self.assertFalse(scratch.exists())
                self.assertEqual(active.read_text(), "active sibling")
                for marker, original in protected.items():
                    self.assertEqual(marker.read_text(), original)

                summary = Path(environment["GITHUB_STEP_SUMMARY"]).read_text()
                self.assertIn(f"run {run_id} attempt 1 job fixture", summary)
                for phase in ("before downloads", "after build or download", "after cleanup"):
                    self.assertRegex(summary, rf"{phase}\): [0-9]+ free bytes")

            destination = self.start(runner, root / "restore commands", 369)
            with zipfile.ZipFile(published) as artifact:
                restored = Path(artifact.extract("package.bin", destination["DOCKPIPE_CI_SCRATCH"]))
            self.assertEqual(hashlib.sha256(restored.read_bytes()).digest(), hashlib.sha256(payload).digest())
            self.run_action("cleanup.cjs", destination)
            self.assertEqual(active.read_text(), "active sibling")
            self.run_action("cleanup.cjs", sibling)
            self.assertEqual(list(runner.iterdir()), [])

    def test_stable_scratch_is_exclusive_and_fresh_on_the_next_build(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            runner = root / "runner"
            runner.mkdir()
            first = self.start(runner, root / "first", 370, stable=True)
            scratch = Path(first["DOCKPIPE_CI_SCRATCH"])
            marker = scratch / "active"
            marker.write_text("keep")

            with self.assertRaises(subprocess.CalledProcessError):
                self.start(runner, root / "collision", 371, stable=True)
            self.assertFalse((root / "collision/state").exists())
            self.assertEqual(marker.read_text(), "keep")

            self.run_action("cleanup.cjs", first)
            second = self.start(runner, root / "second", 372, stable=True)
            self.assertEqual(Path(second["DOCKPIPE_CI_SCRATCH"]), scratch)
            self.assertFalse(marker.exists())
            self.run_action("cleanup.cjs", second)

    def test_cleanup_refuses_runner_root_and_paths_outside_it(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            runner = root / "runner"
            runner.mkdir()
            outside = root / "dockpipe-job-qwerty"
            outside.mkdir()
            environment = self.start(runner, root / "commands", 370)
            for invalid in (runner, outside, runner / "unexpected"):
                unsafe = dict(environment, STATE_scratch=str(invalid))
                result = self.run_action("cleanup.cjs", unsafe, check=False)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Refusing to remove", result.stderr)
                self.assertTrue(outside.is_dir())
            self.run_action("cleanup.cjs", environment)

    @unittest.skipUnless(os.name == "posix" and os.geteuid() != 0, "Requires Unix permissions")
    def test_publication_cleanup_failure_warns_and_keeps_the_job_result(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            runner = root / "runner"
            runner.mkdir()
            for policy in ("error", "warn"):
                with self.subTest(policy=policy):
                    environment = self.start(runner, root / policy, 371, cleanup_failure=policy)
                    scratch = Path(environment["STATE_scratch"])
                    cache = scratch / "cache"
                    cache.mkdir()
                    (cache / "entry").write_text("read-only module")
                    cache.chmod(0o500)
                    try:
                        result = self.run_action("cleanup.cjs", environment, check=False)
                        self.assertTrue(cache.exists())
                        if policy == "warn":
                            self.assertEqual(result.returncode, 0)
                            self.assertIn("::warning title=Job scratch cleanup failed", result.stdout)
                        else:
                            self.assertNotEqual(result.returncode, 0)
                    finally:
                        cache.chmod(0o700)
                        self.run_action("cleanup.cjs", environment)
