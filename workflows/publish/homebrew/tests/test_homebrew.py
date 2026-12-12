"""Exercise staging tap provenance, update safety, and workflow publication gates."""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
import urllib.error
from unittest.mock import patch

import yaml


TAP = Path(__file__).resolve().parents[4] / 'workflows/publish/homebrew/assets/tap'
sys.path.insert(0, str(TAP / 'scripts'))
import staging_formula as formula
import sync_staging as sync
sys.path.pop(0)


class HomebrewTests(unittest.TestCase):
    def setUp(self):
        self.candidate = "0.6.0-staging.123.2.aaaaaaaaaaaa"
        self.pointer = {"candidate": self.candidate, "version": "0.6.0", "channel": "staging",
                        "manifest": f"packages/candidates/{self.candidate}/release-manifest.json"}
        self.catalog = {"schema": 1, "version": "0.6.0", "channel": "staging",
                        "candidate": self.candidate, "source_sha": "a" * 40}
        self.run = {"id": 123, "run_attempt": 2, "head_sha": "a" * 40, "head_branch": "staging",
                    "event": "push", "path": ".github/workflows/ci.yml",
                    "repository": {"full_name": sync.SOURCE}, "status": "completed", "conclusion": "success"}
        self.checksums = {}
        for arch in ("arm64", "amd64"):
            self.checksums[f"dockpipe_0.6.0_darwin_{arch}.tar.gz"] = "b" * 64
            self.checksums[f"dockpipe-desktop_0.6.0_darwin_{arch}.zip"] = "d" * 64

    def contents(self):
        return {sync.FORMULA: formula.render(self.candidate, self.checksums),
                sync.CASK: formula.render_cask(self.candidate, self.checksums)}

    def test_cask_requires_verified_native_apps_and_cli_dependency(self):
        rendered = formula.render_cask(self.candidate, self.checksums)
        for arch in ("arm64", "amd64"):
            self.assertIn(f"dockpipe-desktop_0.6.0_darwin_{arch}.zip", rendered)
        self.assertIn('depends_on formula: "dockpipe-industries/dockpipe/dockpipe-staging"', rendered)
        self.assertIn('app "DockPipe.app"', rendered)
        self.assertIn('depends_on macos: ">= :ventura"', rendered)
        self.checksums.pop("dockpipe-desktop_0.6.0_darwin_arm64.zip")
        with self.assertRaises(ValueError):
            formula.render_cask(self.candidate, self.checksums)

    def test_formula_pins_both_standalone_cli_platforms(self):
        rendered = formula.render(self.candidate, self.checksums)
        self.assertIn(f'version "{self.candidate}"', rendered)
        for filename, checksum in self.checksums.items():
            if filename.startswith("dockpipe-desktop"):
                continue
            self.assertIn(f'{formula.ORIGIN}/packages/candidates/{self.candidate}/{filename}', rendered)
            self.assertIn(f'sha256 "{checksum}"', rendered)
        self.assertNotIn('packages/core', rendered)
        self.assertNotIn('packages/workflows', rendered)
        self.assertNotIn('packages/resolvers', rendered)
        self.assertNotIn('dockpipe-packages_', rendered)
        self.assertNotIn('@RELEASE_VERSION@', rendered)
        self.assertNotIn("@CANDIDATE@", rendered)
        self.assertNotIn("@PLATFORMS@", rendered)
        self.assertNotIn('conflicts_with "dockpipe"', rendered)

    def test_rejects_unpinned_inputs_and_ruby_injection(self):
        for candidate in ("0.6.0", '../bad', self.candidate + '"; system("bad")'):
            with self.assertRaises(ValueError):
                formula.render(candidate, self.checksums)
        self.checksums.pop("dockpipe_0.6.0_darwin_arm64.tar.gz")
        with self.assertRaises(ValueError):
            formula.render(self.candidate, self.checksums)
        for text in ("oops", "b" * 64 + "  ../bad", "b" * 64 + "  file\n" + "c" * 64 + "  file"):
            with self.assertRaises(ValueError):
                formula.parse_checksums(text)

    def test_requires_exact_successful_staging_push_provenance(self):
        self.assertTrue(sync.completed_candidate(self.pointer, self.catalog, self.run))
        for key, value in (("id", 999), ("run_attempt", 1), ("head_sha", "b" * 40),
                           ("head_branch", "master"), ("event", "pull_request"),
                           ("repository", {"full_name": "fork/dockpipe"}), ("path", "other.yml")):
            with self.subTest(key=key), self.assertRaises(ValueError):
                sync.completed_candidate(self.pointer, self.catalog, dict(self.run, **{key: value}))
        for status, conclusion in (("in_progress", None), ("completed", "failure"), ("completed", "cancelled")):
            run = dict(self.run, status=status, conclusion=conclusion)
            with patch.object(sync, "github", return_value=run):
                self.assertFalse(sync.completed_candidate(self.pointer, self.catalog, run))
        for pointer in (dict(self.pointer, channel="stable"), dict(self.pointer, manifest="https://evil.test/x")):
            with self.assertRaises(ValueError):
                sync.completed_candidate(pointer, self.catalog, self.run)
        with self.assertRaises(ValueError):
            sync.completed_candidate(self.pointer, dict(self.catalog, source_sha="b" * 40), self.run)

    def test_downloaded_catalog_must_match_release_checksum(self):
        catalog = json.dumps(self.catalog).encode()
        checksums = dict(self.checksums, **{"release-manifest.json": hashlib.sha256(catalog).hexdigest()})
        checksum_text = "".join(f"{digest}  {name}\n" for name, digest in checksums.items()).encode()
        downloads = [json.dumps(self.pointer).encode(), catalog, checksum_text]
        with patch.object(sync, "download", side_effect=downloads), patch.object(sync, "github", return_value=self.run):
            self.assertEqual(sync.latest_release(), (self.candidate, self.contents()))
        downloads[1] = catalog + b" "
        with patch.object(sync, "download", side_effect=downloads), patch.object(sync, "github", return_value=self.run):
            with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                sync.latest_release()

    def test_runtime_pointer_falls_back_only_when_missing(self):
        catalog = json.dumps(self.catalog).encode()
        checksums = dict(self.checksums, **{"release-manifest.json": hashlib.sha256(catalog).hexdigest()})
        checksum_text = "".join(f"{digest}  {name}\n" for name, digest in checksums.items()).encode()
        missing = urllib.error.HTTPError("https://example.invalid/runtime/latest.json", 404, "missing", {}, None)
        responses = [missing, json.dumps(self.pointer).encode(), catalog, checksum_text]
        with patch.object(sync, "download", side_effect=responses) as download, \
                patch.object(sync, "github", return_value=self.run):
            self.assertEqual(sync.latest_release(), (self.candidate, self.contents()))
            self.assertEqual(download.call_args_list[0].args, ("packages/runtime/latest.json",))
            self.assertEqual(download.call_args_list[1].args, ("packages/latest.json",))
        for response in (b"invalid JSON", urllib.error.HTTPError(
                "https://example.invalid/runtime/latest.json", 503, "unavailable", {}, None)):
            with self.subTest(response=type(response).__name__):
                with patch.object(sync, "download", side_effect=[response]) as download:
                    with self.assertRaises((ValueError, urllib.error.HTTPError)):
                        sync.latest_release()
                    self.assertEqual(download.call_count, 1)

    def test_forward_updates_and_idempotency(self):
        current = formula.render(self.candidate, self.checksums)
        self.assertFalse(sync.require_forward_update(current, self.candidate, current))
        newer = "0.6.0-staging.124.1.bbbbbbbbbbbb"
        self.assertTrue(sync.require_forward_update(current, newer, formula.render(newer, self.checksums)))
        for candidate in ("0.6.0-staging.122.9.bbbbbbbbbbbb", "0.6.0-staging.123.1.aaaaaaaaaaaa",
                          "0.6.0-staging.123.2.bbbbbbbbbbbb"):
            with self.assertRaises(ValueError):
                sync.require_forward_update(current, candidate, formula.render(candidate, self.checksums))

    def test_checked_in_pair_matches_templates_and_pinned_checksums(self):
        repository = Path(__file__).resolve().parents[4]
        cli = (repository / sync.FORMULA).read_text()
        desktop = (repository / sync.CASK).read_text()
        candidate = re.search(r'^  version "([^"]+)"$', cli, re.MULTILINE)[1]
        checksums = dict(re.findall(r'url ".*/([^/"]+)"\n    sha256 "([0-9a-f]{64})"', cli + desktop))

        self.assertEqual(cli, formula.render(candidate, checksums))
        self.assertEqual(desktop, formula.render_cask(candidate, checksums))

    def test_pr_checks_destination_and_current_proposal(self):
        contents = self.contents()
        base_sha = "1" * 40
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            for name, content in contents.items():
                path = directory / name
                path.parent.mkdir()
                path.write_text(content)

            with patch.object(sync, "github", return_value=None) as api:
                sync.check_pair(directory, base_sha, "initial-import")
                self.assertEqual(api.call_count, 2)
                for request in api.call_args_list:
                    self.assertTrue(request.args[0].endswith(f"?ref={base_sha}"))

                branch = f"homebrew/{self.candidate}"
                with patch.object(sync, "latest_release", return_value=(self.candidate, contents)):
                    sync.check_pair(directory, base_sha, branch)

                with patch.object(sync, "latest_release", return_value=None):
                    with self.assertRaisesRegex(ValueError, "current verified release"):
                        sync.check_pair(directory, base_sha, branch)

                newer = "0.6.0-staging.124.1.bbbbbbbbbbbb"
                next_cask = formula.render_cask(newer, self.checksums)
                api.side_effect = [None, {"content": base64.b64encode(next_cask.encode()).decode()}]
                with self.assertRaisesRegex(ValueError, "roll back"):
                    sync.check_pair(directory, base_sha, "staging")

                (directory / sync.CASK).write_text(next_cask)
                with self.assertRaisesRegex(ValueError, "candidates differ"):
                    sync.check_pair(directory, base_sha, "staging")

    def test_proposal_is_atomic_and_restricted_to_the_tested_pair(self):
        contents = self.contents()
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            summary = directory / "summary"
            environment = {
                "GITHUB_REPOSITORY": sync.SOURCE,
                "GITHUB_REF": "refs/heads/master",
                "GITHUB_STEP_SUMMARY": str(summary),
            }
            (directory / "candidate.txt").write_text(self.candidate)
            for path, content in contents.items():
                (directory / Path(path).name).write_text(content)

            old = {"content": base64.b64encode(b'  version "0.6.0-staging.122.1.bbbbbbbbbbbb"').decode()}
            current = [{"content": base64.b64encode(value.encode()).decode()} for value in contents.values()]
            base = [{"object": {"sha": "dev-head"}}, {"sha": "dev-head", "tree": {"sha": "base"}}]
            head = {"object": {"sha": "proposal"}}
            responses = base + [old, old, {"sha": "tree"}, None, {"sha": "proposal"}, head, *current, head]

            with patch.dict(os.environ, environment), patch.object(sync, "latest_release", return_value=(self.candidate, contents)):
                with patch.object(sync, "github", side_effect=responses) as api:
                    sync.propose(directory)

                writes = [call for call in api.call_args_list if call.kwargs.get("method") == "POST"]
                tree, commit, reference = writes
                self.assertEqual(tree.args[1]["base_tree"], "base")
                self.assertEqual({entry["path"]: entry["content"] for entry in tree.args[1]["tree"]}, contents)
                self.assertEqual(commit.args[1]["parents"], ["dev-head"])
                self.assertEqual(reference.args[1]["ref"], f"refs/heads/homebrew/{self.candidate}")
                self.assertIn(f"compare/dev...homebrew/{self.candidate}", summary.read_text())

                with patch.object(sync, "github", side_effect=base + current) as api:
                    sync.propose(directory)
                    self.assertEqual(api.call_count, 4)

                unrelated = {"parents": [{"sha": "dev-head"}], "tree": {"sha": "other"}}
                with patch.object(sync, "github", side_effect=responses[:5] + [head, unrelated]):
                    with self.assertRaisesRegex(ValueError, "manual review"):
                        sync.propose(directory)

                (directory / Path(sync.CASK).name).write_text("changed")
                with self.assertRaisesRegex(ValueError, "Tested tap content"):
                    sync.propose(directory)

    def test_untrusted_refs_cannot_propose(self):
        for repository, ref in [(sync.SOURCE, "refs/heads/dev"), ("fork/dockpipe", "refs/heads/master")]:
            with patch.dict(os.environ, GITHUB_REPOSITORY=repository, GITHUB_REF=ref):
                with self.assertRaisesRegex(ValueError, "trusted master"):
                    sync.propose(Path("prepared"))


class RuntimePointerTransportTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.fixture = self.directory / "responses.json"
        self.calls = self.directory / "calls.jsonl"
        curl = self.directory / "curl"
        curl.write_text('''#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys

arguments = sys.argv[1:]
url = arguments[-1]
path = url.split(".com/", 1)[1]
with Path(os.environ["CURL_TEST_CALLS"]).open("a") as stream:
    stream.write(json.dumps(path) + "\\n")
response = json.loads(Path(os.environ["CURL_TEST_RESPONSES"]).read_text())[path]
if "transport_exit" in response:
    sys.stdout.write(response.get("status", "000"))
    sys.exit(response["transport_exit"])
status = response.get("status", 200)
Path(arguments[arguments.index("--output") + 1]).write_bytes(response.get("body", "").encode())
sys.stdout.write(str(status))
sys.exit(22 if status >= 400 else 0)
''')
        curl.chmod(0o755)
        environment = {
            "PATH": str(self.directory) + os.pathsep + os.environ["PATH"],
            "CURL_TEST_RESPONSES": str(self.fixture),
            "CURL_TEST_CALLS": str(self.calls),
        }
        self.environment = patch.dict(os.environ, environment)
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.candidate = "0.6.0-staging.123.2.aaaaaaaaaaaa"
        self.base = f"packages/candidates/{self.candidate}"
        pointer = {
            "candidate": self.candidate,
            "version": "0.6.0",
            "channel": "staging",
            "manifest": f"{self.base}/release-manifest.json",
        }
        catalog = dict(pointer, schema=1, source_sha="a" * 40)
        catalog_bytes = json.dumps(catalog)
        checksums = {
            "release-manifest.json": hashlib.sha256(catalog_bytes.encode()).hexdigest(),
            "dockpipe-core-0.6.0.tar.gz": "b" * 64,
        }
        for architecture in ("amd64", "arm64"):
            checksums[f"dockpipe_0.6.0_darwin_{architecture}.tar.gz"] = "c" * 64
            checksums[f"dockpipe-desktop_0.6.0_darwin_{architecture}.zip"] = "d" * 64
        checksum_body = "".join(f"{digest}  {name}\n" for name, digest in checksums.items())
        self.responses = {
            "packages/runtime/latest.json": {"body": json.dumps(pointer)},
            "packages/latest.json": {"body": "Marketplace metadata is independent"},
            f"{self.base}/release-manifest.json": {"body": catalog_bytes},
            f"{self.base}/SHA256SUMS.txt": {"body": checksum_body},
        }
        self.run = {
            "id": 123,
            "run_attempt": 2,
            "head_sha": "a" * 40,
            "head_branch": "staging",
            "event": "push",
            "path": ".github/workflows/ci.yml",
            "repository": {"full_name": sync.SOURCE},
            "status": "completed",
            "conclusion": "success",
        }

    def release(self):
        self.fixture.write_text(json.dumps(self.responses))
        with patch.object(sync, "github", return_value=self.run):
            return sync.latest_release()

    def requested_paths(self):
        return [json.loads(line) for line in self.calls.read_text().splitlines()]

    def test_runtime_pointer_does_not_read_marketplace_pointer(self):
        candidate, contents = self.release()
        self.assertEqual(candidate, self.candidate)
        self.assertEqual(set(contents), {sync.FORMULA, sync.CASK})
        self.assertNotIn("packages/latest.json", self.requested_paths())

    def test_real_curl_http_404_admits_legacy_fallback(self):
        self.responses["packages/latest.json"] = self.responses["packages/runtime/latest.json"]
        self.responses["packages/runtime/latest.json"] = {"status": 404}
        self.assertEqual(self.release()[0], self.candidate)
        self.assertEqual(self.requested_paths()[:2], [
            "packages/runtime/latest.json", "packages/latest.json",
        ])

    def test_http_errors_do_not_admit_fallback(self):
        for status in (403, 429, 500, 503):
            with self.subTest(status=status):
                self.calls.unlink(missing_ok=True)
                self.responses["packages/runtime/latest.json"] = {"status": status}
                with self.assertRaises(subprocess.CalledProcessError) as failure:
                    self.release()
                self.assertEqual(failure.exception.returncode, 22)
                self.assertEqual(self.requested_paths(), ["packages/runtime/latest.json"])

    def test_transport_failure_does_not_admit_fallback(self):
        self.responses["packages/runtime/latest.json"] = {"transport_exit": 28, "status": "404"}
        with self.assertRaises(subprocess.CalledProcessError) as failure:
            self.release()
        self.assertEqual(failure.exception.returncode, 28)
        self.assertEqual(self.requested_paths(), ["packages/runtime/latest.json"])

    def test_invalid_runtime_json_does_not_admit_fallback(self):
        self.responses["packages/runtime/latest.json"] = {"body": "invalid JSON"}
        with self.assertRaises(ValueError):
            self.release()
        self.assertEqual(self.requested_paths(), ["packages/runtime/latest.json"])

    def test_invalid_runtime_identity_does_not_admit_fallback(self):
        self.responses["packages/runtime/latest.json"] = {"body": '{"candidate":"invalid"}'}
        with self.assertRaises(ValueError):
            self.release()
        self.assertEqual(self.requested_paths(), ["packages/runtime/latest.json"])

    def test_download_preserves_response_body_bytes(self):
        body = "payload\n200\nUnicode: λ\n"
        self.responses["body"] = {"body": body}
        self.fixture.write_text(json.dumps(self.responses))
        self.assertEqual(sync.download("body"), body.encode())

    def test_failed_source_run_cannot_prepare_candidate(self):
        self.run["conclusion"] = "failure"
        self.assertIsNone(self.release())
        self.assertEqual(self.requested_paths(), [
            "packages/runtime/latest.json", f"{self.base}/release-manifest.json",
        ])

    def test_publisher_retry_requires_the_original_metadata_job_and_exact_release(self):
        run_path = f"{sync.SOURCE}/actions/runs/123"
        release_path = f"{sync.SOURCE}/releases/tags/v{self.candidate}"
        original = dict(self.run, conclusion="failure")
        latest = dict(self.run, run_attempt=3)
        meta = {"name": "staging-release / meta", "conclusion": "success",
                "started_at": "2026-11-25T04:37:37Z", "completed_at": "2026-11-25T04:37:54Z"}
        release = {"tag_name": f"v{self.candidate}", "target_commitish": self.run["head_sha"],
                   "draft": False, "prerelease": True}
        publisher = {"name": "staging-release / Publish staging candidate", "conclusion": "success"}
        responses = {
            f"{run_path}/attempts/2": original,
            run_path: latest,
            release_path: release,
            f"{run_path}/attempts/2/jobs?per_page=100": {"jobs": [meta]},
            f"{run_path}/attempts/3/jobs?per_page=100": {"jobs": [dict(meta), publisher]},
        }
        self.fixture.write_text(json.dumps(self.responses))
        with patch.object(sync, "github", side_effect=lambda path, **kwargs: responses[path]):
            candidate, contents = sync.latest_release()
            self.assertEqual(candidate, self.candidate)
            self.assertNotIn('resource "core"', contents[sync.FORMULA])

            publisher["conclusion"] = "failure"
            self.assertIsNone(sync.latest_release())
            publisher["conclusion"] = "success"

            retained_meta = responses[f"{run_path}/attempts/3/jobs?per_page=100"]["jobs"][0]
            retained_meta["started_at"] = "2026-11-25T06:08:35Z"
            self.assertIsNone(sync.latest_release())
            retained_meta["started_at"] = meta["started_at"]

            release["target_commitish"] = "b" * 40
            self.assertIsNone(sync.latest_release())

    def test_release_checksum_mismatch_fails_closed(self):
        self.responses[f"{self.base}/release-manifest.json"]["body"] += " "
        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            self.release()


if __name__ == "__main__":
    unittest.main()
