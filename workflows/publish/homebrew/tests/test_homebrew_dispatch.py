"""Verify the privilege boundary for staging-to-tap notifications."""
import copy
import importlib.util
from pathlib import Path
import unittest

import yaml


SPEC = importlib.util.spec_from_file_location(
    "homebrew_dispatch", Path(__file__).resolve().parents[4] / 'workflows/publish/homebrew/assets/verify-dispatch.py'
)
DISPATCH = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(DISPATCH)


class HomebrewDispatchTests(unittest.TestCase):
    def setUp(self):
        self.repository = "example/runtime"
        self.run = {
            "repository": {"full_name": self.repository},
            "head_repository": {"full_name": self.repository},
            "path": ".github/workflows/ci.yml",
            "event": "push",
            "head_branch": "staging",
            "status": "completed",
            "conclusion": "success",
        }
        self.jobs = [{
            "name": DISPATCH.PUBLICATION_JOB,
            "status": "completed",
            "conclusion": "success",
        }]

    def test_successful_staging_publication_is_admitted(self):
        self.assertTrue(DISPATCH.published_staging(self.run, self.jobs, self.repository))

    def test_pr_fork_other_branch_and_incomplete_runs_are_rejected(self):
        for field, value in [
            ("event", "pull_request"),
            ("event", "workflow_dispatch"),
            ("head_branch", "master"),
            ("status", "in_progress"),
            ("conclusion", "failure"),
            ("conclusion", "cancelled"),
            ("path", ".github/workflows/release.yml"),
            ("repository", {"full_name": "another/runtime"}),
            ("head_repository", {"full_name": "fork/runtime"}),
        ]:
            with self.subTest(field=field, value=value):
                run = copy.deepcopy(self.run)
                run[field] = value
                self.assertFalse(DISPATCH.published_staging(run, self.jobs, self.repository))

    def test_ci_success_without_successful_publication_is_rejected(self):
        for jobs in [[], self.jobs * 2]:
            self.assertFalse(DISPATCH.published_staging(self.run, jobs, self.repository))
        for conclusion in ["skipped", "failure", "cancelled", None]:
            with self.subTest(conclusion=conclusion):
                jobs = copy.deepcopy(self.jobs)
                jobs[0]["conclusion"] = conclusion
                self.assertFalse(DISPATCH.published_staging(self.run, jobs, self.repository))

    def test_only_dev_pull_requests_skip_intel_verification(self):
        path = Path(__file__).resolve().parents[4] / '.github/workflows/homebrew-staging.yml'
        workflow = yaml.safe_load(path.read_text())

        self.assertEqual(workflow["concurrency"]["cancel-in-progress"],
                         "${{ github.event_name == 'pull_request' }}")
        matrix = workflow["jobs"]["verify"]["strategy"]["matrix"]
        self.assertEqual(matrix["runner"], (
            "${{ fromJSON(github.event_name == 'pull_request' && github.base_ref == 'dev' && "
            """'["macos-26"]' || '["macos-26", "macos-26-intel"]') }}"""
        ))

    def test_workflow_uses_trusted_code_and_scoped_token(self):
        workflow = yaml.load(
            (Path(__file__).resolve().parents[4] / '.github/workflows/homebrew-staging.yml').read_text(),
            Loader=yaml.BaseLoader,
        )
        self.assertEqual(workflow["on"]["workflow_run"]["types"], ["completed"])
        self.assertEqual(workflow["on"]["workflow_run"]["branches"], ["staging"])
        self.assertEqual(workflow["permissions"], {"contents": "read", "actions": "read"})
        self.assertNotIn("secrets.", yaml.dump(workflow))

        jobs = workflow["jobs"]
        for name in ("prepare", "propose"):
            self.assertIn("vars.HOMEBREW_SYNC_ENABLED == 'true'", jobs[name]["if"])
            self.assertIn("refs/heads/master", jobs[name]["if"])

        self.assertTrue(jobs["prepare"]["if"].startswith("github.event_name == 'pull_request' ||"))
        check = next(step for step in jobs["prepare"]["steps"] if "TAP_BASE_SHA" in step.get("env", {}))
        self.assertEqual(check["env"]["TAP_BASE_SHA"], "${{ github.event.pull_request.base.sha }}")
        self.assertIn("sync_staging.py check", check["run"])
        self.assertEqual(jobs["propose"]["needs"], ["prepare", "verify"])
        self.assertIn("github.event_name != 'pull_request'", jobs["propose"]["if"])
        self.assertIn("refs/heads/master", jobs["propose"]["if"])
        self.assertEqual(jobs["propose"]["permissions"], {"contents": "write", "actions": "read"})


if __name__ == "__main__":
    unittest.main()
