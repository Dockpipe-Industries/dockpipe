"""Check how each release enters the tap publisher."""
from pathlib import Path
import unittest

import yaml


WORKFLOWS = Path(__file__).resolve().parents[4] / ".github/workflows"


def workflow(name):
    return yaml.load((WORKFLOWS / name).read_text(), Loader=yaml.BaseLoader)


class PublicationTests(unittest.TestCase):
    def test_only_completed_publications_feed_homebrew(self):
        jobs = workflow("release.yml")["jobs"]
        for channel, source, version in (("staging", "publish-staging", "candidate"),
                                         ("stable", "publish", "version")):
            job = jobs[f"homebrew-{channel}"]
            self.assertEqual(job["needs"], ["meta", source])
            self.assertEqual(job["uses"], "./.github/workflows/homebrew-staging.yml")
            self.assertEqual(job["with"]["channel"], channel)
            self.assertEqual(job["with"]["identity"], "${{ needs.meta.outputs." + version + " }}")
            self.assertIn("needs.meta.outputs.dry_run == 'false'", job["if"])
            self.assertNotIn("always()", job["if"])
            self.assertNotIn("secrets", job)

    def test_pull_requests_have_no_publication_path(self):
        tap = workflow("homebrew-staging.yml")
        self.assertEqual(set(tap["on"]), {"workflow_call", "pull_request"})
        self.assertEqual(tap["permissions"], {"contents": "read"})
        for name in ("prepare", "verify"):
            self.assertNotIn("permissions", tap["jobs"][name])
        job = tap["jobs"]["publish"]
        self.assertEqual(job["permissions"], {"contents": "write"})
        self.assertEqual(job["needs"], ["prepare", "verify"])
        self.assertIn("inputs.identity != ''", job["if"])
        self.assertIn("refs/heads/master", job["if"])
        self.assertIn("refs/heads/staging", job["if"])
        self.assertNotIn("secrets.", yaml.dump(tap))

    def test_releases_require_both_native_architectures(self):
        verify = workflow("homebrew-staging.yml")["jobs"]["verify"]
        matrix = verify["strategy"]["matrix"]["runner"]
        self.assertIn("github.event_name == 'pull_request' && github.base_ref == 'dev'", matrix)
        self.assertIn("""|| '["macos-26", "macos-26-intel"]'""", matrix)
        self.assertNotIn("continue-on-error", verify)
        commands = "\n".join(step.get("run", "") for step in verify["steps"])
        for command in ("brew install --formula", "brew test", "brew install --cask",
                        "--check-installation", "brew uninstall --cask", "brew uninstall --formula"):
            self.assertIn(command, commands)
