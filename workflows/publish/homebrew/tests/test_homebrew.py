"""Verify the two publication channels without writing GitHub refs."""
import base64
import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch


sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "assets/tap/scripts"))
import publish
from tap_release import Release, parse_checksums
sys.path.pop(0)


SHA = "a" * 40
STABLE = Release("stable", "1.2.3")
STAGING = Release("staging", "1.2.3-staging.42.1.aaaaaaaaaaaa")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def fixture(release, workers=None):
    pointer = {
        "artifact_class": "runtime",
        "version": release.version,
        "manifest": f"{release.directory}/release-manifest.json",
    }
    if release.channel == "staging":
        pointer.update(channel="staging", candidate=release.identity)

    catalog = dict(pointer, schema=1, source_sha=SHA)
    if workers is not None:
        catalog["native_workers"] = workers
    manifest = json.dumps(catalog).encode()
    files = {"release-manifest.json": manifest}
    for arch in ("amd64", "arm64"):
        for name in release.filenames(arch):
            files[name] = name.encode()

    sums = "".join(f"{digest(data)}  {name}\n" for name, data in files.items()).encode()
    files["SHA256SUMS.txt"] = sums
    metadata = {
        "tag_name": "v" + release.identity,
        "target_commitish": SHA,
        "draft": False,
        "prerelease": release.channel == "staging",
        "assets": [{"name": name, "digest": "sha256:" + digest(data)} for name, data in files.items()],
    }
    return pointer, manifest, sums, metadata, SHA


def pair(release):
    return release.render(release.verify(*fixture(release)))


class ReleaseTests(unittest.TestCase):
    def test_each_channel_pins_four_native_assets_and_matching_cli(self):
        for release in (STABLE, STAGING):
            files = pair(release)
            suffix = release.suffix
            formula = files[f"Formula/dockpipe{suffix}.rb"]
            cask = files[f"Casks/dockpipe-desktop{suffix}.rb"]
            self.assertIn(f'depends_on formula: "dockpipe-industries/dockpipe/dockpipe{suffix}"', cask)
            self.assertIn('app "DockPipe.app"', cask)
            self.assertIn('depends_on :macos', formula)
            self.assertIn('system bin/"dockpipe", "--workflow-file"', formula)
            domain = "packages.staging.dockpipe.com" if suffix else "packages.dockpipe.com"
            for arch in ("amd64", "arm64"):
                for content, name in zip((formula, cask), release.filenames(arch)):
                    self.assertIn(f'version "{release.identity}"', content)
                    self.assertIn(f'https://{domain}/{release.directory}/{name}', content)
                    self.assertIn(f'sha256 "{digest(name.encode())}"', content)
                    self.assertNotIn("@", content.replace("$@", ""))

    def test_only_verified_worker_releases_run_headless_postflight(self):
        def generate(release, workers):
            pointer, manifest, sums, metadata, source = fixture(release, workers)
            with patch.object(publish, "github", return_value=metadata), patch.object(
                    publish, "download", side_effect=[json.dumps(pointer).encode(), manifest, sums]):
                _, files = publish.generate(release.channel, release.identity, source)
                return files[f"Casks/dockpipe-desktop{release.suffix}.rb"]

        for release in (STAGING, STABLE):
            self.assertNotIn("--reconcile-native-workers", generate(release, None))
            workers = {}
            for arch in ("amd64", "arm64"):
                archive = release.filenames(arch)[1]
                workers[f"darwin-{arch}"] = {
                    "archive": archive, "archive_sha256": digest(archive.encode()),
                    "host_sha256": digest(b"host"), "cli_sha256": digest(b"cli"),
                }
            cask = generate(release, workers)
            self.assertIn("postflight_steps do", cask)
            self.assertIn('args: ["--reconcile-native-workers"], base: :appdir', cask)
            self.assertNotIn("sudo", cask)
            workers["darwin-arm64"]["archive_sha256"] = digest(b"other")
            with self.assertRaisesRegex(ValueError, "Native worker metadata"):
                generate(release, workers)

    def test_wrong_ref_draft_channel_and_stale_inputs_fail(self):
        for release in (STABLE, STAGING):
            for key, value in (("target_commitish", "b" * 40), ("draft", True),
                               ("prerelease", release == STABLE), ("tag_name", "v1.2.4")):
                inputs = fixture(release)
                inputs[3][key] = value
                with self.assertRaises(ValueError):
                    release.verify(*inputs)
            for key in ("version", "manifest", "artifact_class", "candidate", "channel"):
                inputs = fixture(release)
                inputs[0][key] = "wrong"
                with self.assertRaises(ValueError):
                    release.verify(*inputs)

    def test_missing_and_modified_assets_fail(self):
        for index in range(6):
            inputs = fixture(STAGING)
            inputs[3]["assets"].pop(index)
            with self.assertRaises(ValueError):
                STAGING.verify(*inputs)
        pointer, manifest, sums, metadata, source = fixture(STABLE)
        with self.assertRaises(ValueError):
            STABLE.verify(pointer, manifest + b" ", sums, metadata, source)
        with self.assertRaises(ValueError):
            STABLE.verify(pointer, manifest, sums.replace(b"1.2.3", b"1.2.4"), metadata, source)

    def test_version_and_checksum_validation(self):
        for name in ("../bad", '1.2.3";system("bad")', STAGING.identity):
            with self.assertRaises(ValueError):
                Release("stable", name)
        for text in ("invalid", "a" * 64 + "  ../bad", ("b" * 64 + "  file\n") * 2):
            with self.assertRaises(ValueError):
                parse_checksums(text)
        with self.assertRaises(ValueError):
            STAGING.render({})

    def test_numeric_order(self):
        self.assertGreater(Release("stable", "1.10.0").order, STABLE.order)
        self.assertGreater(Release("staging", "1.2.3-staging.42.10.aaaaaaaaaaaa").order, STAGING.order)


class TapTests(unittest.TestCase):
    def setUp(self):
        self.files = {}
        self.head = None
        self.updates = []
        self.api = patch.object(publish, "github", side_effect=self.request)
        self.api.start()
        self.addCleanup(self.api.stop)

    def request(self, path, payload=None, allow_missing=False, method="GET"):
        if path == "git/ref/heads/homebrew-tap":
            if self.head is None:
                self.assertTrue(allow_missing)
                return None
            return {"object": {"sha": self.head}}
        if path == f"git/commits/{self.head}":
            return {"tree": {"sha": "previous-tree"}}
        if path.startswith("contents/"):
            name, ref = path.removeprefix("contents/").split("?ref=")
            self.assertEqual(ref, self.head)
            if name not in self.files:
                self.assertTrue(allow_missing)
                return None
            encoded = base64.b64encode(self.files[name].encode()).decode()
            return {"type": "file", "encoding": "base64", "content": encoded}
        if path == "git/trees":
            self.assertEqual(payload.get("base_tree"), "previous-tree" if self.head else None)
            self.pending = {entry["path"]: entry["content"] for entry in payload["tree"]}
            return {"sha": "next-tree"}
        if path == "git/commits":
            self.assertEqual(payload["parents"], [self.head] if self.head else [])
            self.assertEqual(payload["tree"], "next-tree")
            return {"sha": f"commit-{len(self.updates)}"}
        if path == "git/refs":
            self.assertIsNone(self.head)
            self.assertEqual(method, "POST")
            self.assertEqual(payload["ref"], "refs/heads/homebrew-tap")
        elif path == "git/refs/heads/homebrew-tap":
            self.assertEqual(method, "PATCH")
            self.assertFalse(payload["force"])
        else:
            self.fail(f"Unexpected request {path}")
        self.head = payload["sha"]
        self.files.update(self.pending)
        self.updates.append(self.head)

    def test_atomic_creation_preserves_other_channel_and_is_idempotent(self):
        for release in (STAGING, STABLE, STAGING):
            publish.publish(release, pair(release))
        self.assertEqual(self.files, {**pair(STAGING), **pair(STABLE)})
        self.assertEqual(len(self.updates), 2)
        newer = Release("stable", "1.2.4")
        publish.publish(newer, pair(newer))
        self.assertEqual(self.files, {**pair(STAGING), **pair(newer)})

    def test_no_rollback_or_same_version_replacement(self):
        publish.publish(STABLE, pair(STABLE))
        for release in (Release("stable", "1.2.2"), STABLE):
            changed = {path: data + "\n" for path, data in pair(release).items()}
            with self.assertRaises(ValueError):
                publish.publish(release, changed)
        self.assertEqual(len(self.updates), 1)

    def test_publish_rechecks_tested_files_and_release_context(self):
        for release, branch in ((STAGING, "staging"), (STABLE, "master")):
            environment = dict(GITHUB_REPOSITORY=publish.SOURCE, GITHUB_SHA=SHA,
                               GITHUB_REF=f"refs/heads/{branch}", GITHUB_EVENT_NAME="push",
                               TAP_SOURCE=SHA, TAP_IDENTITY=release.identity, TAP_CHANNEL=release.channel)
            with tempfile.TemporaryDirectory() as root, patch.dict(os.environ, environment):
                directory = Path(root)
                with patch.object(publish, "generate", return_value=(release, pair(release))):
                    publish.run("prepare", directory)
                    for key, bad in (("GITHUB_EVENT_NAME", "pull_request"), ("GITHUB_SHA", "b" * 40),
                                     ("GITHUB_REPOSITORY", "fork/repo"), ("GITHUB_REF", "refs/heads/dev")):
                        with patch.dict(os.environ, {key: bad}), self.assertRaises(ValueError):
                            publish.run("publish", directory)
                    publish.run("publish", directory)
                    next(directory.glob("Formula/*.rb")).write_text("modified")
                    with self.assertRaises(ValueError):
                        publish.run("publish", directory)
