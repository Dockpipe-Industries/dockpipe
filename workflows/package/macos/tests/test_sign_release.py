import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch


def load(name):
    source = Path(__file__).resolve().parents[1] / "assets/scripts" / f"{name}.py"
    spec = importlib.util.spec_from_file_location(name, source)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


signing = load("sign-release")
notary = load("notarize")


class SigningTests(unittest.TestCase):
    def test_every_private_input_is_required_and_removed_from_environment(self):
        for missing in signing.PRIVATE_INPUTS:
            values = {name: "test" for name in signing.PRIVATE_INPUTS if name != missing}
            with self.subTest(missing=missing), patch.dict(os.environ, values, clear=True):
                with self.assertRaisesRegex(SystemExit, missing):
                    signing.signing_inputs()
                self.assertFalse(os.environ)

    def test_wrong_team_wrong_role_and_ambiguous_identity_fail(self):
        entry = '1) ABC "Developer ID Application: Example (ABCDEFGHIJ)"'
        identity = signing.select_identity(entry, "Application", "ABCDEFGHIJ")
        self.assertEqual(identity, "Developer ID Application: Example (ABCDEFGHIJ)")
        for listing, kind in ((entry, "Installer"), (entry * 2, "Application"),
                              (entry.replace("ABCDEFGHIJ", "OTHER"), "Application")):
            with self.assertRaises(SystemExit):
                signing.select_identity(listing, kind, "ABCDEFGHIJ")

    def test_failed_import_restores_search_list_and_deletes_keychain(self):
        calls = []

        def security(*args, **kwargs):
            calls.append(args)
            if args[1] == "import":
                raise SystemExit("failed import")
            return '"/old login"'

        with tempfile.TemporaryDirectory() as directory, patch.object(signing, "run", security):
            values = {"APPLE_APPLICATION_P12": "YQ==", "APPLE_APPLICATION_PASSWORD": "test"}
            with self.assertRaisesRegex(SystemExit, "failed import"):
                with signing.signing_keychain(Path(directory), values):
                    self.fail("failed import must block signing")
            self.assertEqual(calls[-2], ("security", "list-keychains", "-d", "user", "-s", "/old login"))
            self.assertEqual(calls[-1][1], "delete-keychain")

    def test_cli_archive_rejects_extra_files_and_links(self):
        with tempfile.TemporaryDirectory() as directory:
            archive = Path(directory) / "cli.tar.gz"
            destination = Path(directory) / "dockpipe"
            for unsafe in ("extra", "link", None):
                with tarfile.open(archive, "w:gz") as package:
                    member = tarfile.TarInfo("dockpipe")
                    if unsafe == "link":
                        member.type = tarfile.SYMTYPE
                        member.linkname = "../outside"
                    else:
                        member.size = 3
                    package.addfile(member, io.BytesIO(b"cli"))
                    if unsafe == "extra":
                        package.addfile(tarfile.TarInfo("unexpected"))

                if unsafe:
                    with self.assertRaises(SystemExit):
                        signing.unpack_cli(archive, destination)
                    self.assertFalse(destination.exists())
                else:
                    signing.unpack_cli(archive, destination)
                    self.assertEqual(destination.read_bytes(), b"cli")

    def test_nested_code_signed_before_parent_with_helper_entitlements(self):
        with tempfile.TemporaryDirectory() as directory:
            app = Path(directory) / "DockPipe.app"
            framework = app / "Contents/Frameworks/QtWebEngineCore.framework"
            helper = framework / "Helpers/QtWebEngineProcess.app"
            for path in (app / "Contents/Helpers/dockpipe", app / "Contents/Helpers/dockpipe-system-auth",
                         app / "Contents/Helpers/dockpipe-terminal-host",
                         app / "Contents/MacOS/dockpipe-workspace-reader",
                         helper / "Contents/MacOS/QtWebEngineProcess"):
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"\xcf\xfa\xed\xfe")

            with patch.object(signing, "run") as run:
                signing.sign_app(app, "test")
                calls = [call.args for call in run.call_args_list]
                signed = [args[-1] for args in calls[:-1]]
                self.assertLess(signed.index(helper), signed.index(framework))
                self.assertIn("--entitlements", calls[signed.index(helper)])
                self.assertEqual(signed[-1], app)
                self.assertTrue(all("--deep" not in args for args in calls[:-1]))
                self.assertIn("--verify", calls[-1])

            (app / "escape").symlink_to(directory)
            with self.assertRaises(ValueError):
                signing.sign_app(app, "test")


@patch.dict(os.environ, {"DOCKPIPE_MAC_NOTARY_PROFILE": "test"}, clear=True)
class NotaryTests(unittest.TestCase):
    @patch.object(subprocess, "run")
    def test_nonaccepted_response_never_staples(self, run):
        for status in ("Invalid", "Rejected", "In Progress"):
            run.reset_mock()
            run.return_value.stdout = json.dumps({"id": "sample", "status": status})
            with self.assertRaises(SystemExit):
                notary.notarize("app.zip", "DockPipe.app")
            run.assert_called_once()

    @patch.object(subprocess, "run")
    def test_accepted_app_requires_successful_staple_and_validation(self, run):
        run.return_value.stdout = '{"id":"sample","status":"Accepted"}'
        notary.notarize("app.zip", "DockPipe.app")
        commands = [call.args[0] for call in run.call_args_list]
        self.assertEqual(commands[1:], [
            ["xcrun", "stapler", "staple", "DockPipe.app"],
            ["xcrun", "stapler", "validate", "DockPipe.app"],
        ])
        for call in run.call_args_list:
            self.assertTrue(call.kwargs["check"])

    @patch.object(subprocess, "run")
    def test_cli_submission_uses_team_key_without_stapling(self, run):
        os.environ.clear()
        os.environ.update(DOCKPIPE_MAC_NOTARY_KEY="test.p8", APPLE_KEY_ID="key", APPLE_ISSUER_ID="issuer")
        run.return_value.stdout = '{"id":"sample","status":"Accepted"}'
        notary.notarize("cli.zip")
        run.assert_called_once()
        self.assertIn("--issuer", run.call_args.args[0])
