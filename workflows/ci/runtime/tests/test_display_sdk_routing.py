"""Display SDK qualification and publication use distinct platform sets."""
from pathlib import Path
import unittest

import yaml


WORKFLOW = Path(__file__).resolve().parents[4] / ".github/workflows/display-sdk-candidate.yml"


class DisplaySDKRoutingTests(unittest.TestCase):
    def setUp(self):
        document = yaml.safe_load(WORKFLOW.read_text(encoding="utf-8"))
        self.events = document.get("on", document.get(True))
        self.jobs = document["jobs"]

    def test_intel_qualification_is_limited_to_promotion_branches(self):
        for event in ("pull_request", "push"):
            self.assertEqual(set(self.events[event]["branches"]), {"dev", "staging", "master"})
        self.assertIn("edited", self.events["pull_request"]["types"])

        intel = self.jobs["qualify-intel"]
        self.assertEqual(
            " ".join(intel["if"].split()),
            "${{ github.base_ref == 'staging' || github.base_ref == 'master' || "
            "github.ref == 'refs/heads/staging' || github.ref == 'refs/heads/master' }}",
        )
        rows = intel["strategy"]["matrix"]["include"]
        self.assertEqual([row["platform"] for row in rows], ["darwin-amd64"])
        self.assertTrue(rows[0]["runner"].endswith("-intel"))
        self.assertEqual(intel["steps"], self.jobs["build"]["steps"])

    def test_dev_publication_uses_only_the_three_required_builds(self):
        builds = self.jobs["build"]["strategy"]["matrix"]["include"]
        expected = {"linux-amd64", "windows-amd64", "darwin-arm64"}
        self.assertEqual({row["platform"] for row in builds}, expected)
        self.assertFalse(any(row["runner"].endswith("-intel") for row in builds))

        publish = self.jobs["publish"]
        self.assertEqual(publish["if"], "github.event_name == 'push' && github.ref == 'refs/heads/dev'")
        self.assertEqual(publish["needs"], "build")
        self.assertEqual(self.jobs["build"]["needs"], "publication-contracts")
        self.assertNotIn("package", self.jobs)
        self.assertNotIn("package-intel", self.jobs)
        upload = self.jobs["build"]["steps"][-1]["with"]
        self.assertEqual(upload["name"], "display-sdk-${{ matrix.platform }}")
        self.assertTrue(upload["path"].endswith("/display-sdk/"))
        self.assertEqual(set(publish["strategy"]["matrix"]["platform"]), expected)
