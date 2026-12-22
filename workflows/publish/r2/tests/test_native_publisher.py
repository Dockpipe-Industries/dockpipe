"""Provider-free checks for the compiled runtime publisher and SDK inventory tool."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


@unittest.skipUnless(os.environ.get("RUNTIME_PUBLISHER_BIN") and os.environ.get("PIPELANG_DATA_BIN"),
                     "select the built runtime publisher and installed pipelang-data")
class StableCatalogTests(unittest.TestCase):
    def prepare(self, **metadata):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name)
        artifacts = root / "artifacts"
        artifacts.mkdir()
        catalog = {"artifact_class": "runtime", "version": "0.6.50", **metadata}
        (artifacts / "release-manifest.json").write_text(json.dumps(catalog))

        apt = root / "apt"
        suite = apt / "dists" / "stable"
        suite.mkdir(parents=True)
        (suite / "InRelease").write_bytes(b"signed index fixture")

        pointer = root / "latest.json"
        plan = root / "plan.json"
        result = subprocess.run([
            os.environ["RUNTIME_PUBLISHER_BIN"], "prepare", os.environ["PIPELANG_DATA_BIN"],
            artifacts, apt, "packages", "0.6.50", "", "stable", pointer, plan,
            "https://example.invalid", "fixture", "dry-run",
        ], capture_output=True, text=True, timeout=30)
        return result, pointer, plan

    def test_stable_catalog_without_channel_or_candidate(self):
        result, pointer, plan = self.prepare()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(pointer.read_text())["version"], "0.6.50")
        self.assertTrue(plan.is_file())

    def test_mismatched_catalog_never_saves_a_plan(self):
        for metadata in ({"version": "0.6.49"}, {"candidate": "candidate"}, {"channel": "staging"}):
            with self.subTest(metadata=metadata):
                result, pointer, plan = self.prepare(**metadata)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Stable catalog", result.stderr)
                self.assertFalse(pointer.exists())
                self.assertFalse(plan.exists())
