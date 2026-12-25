import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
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


@unittest.skipUnless(os.environ.get("DOCKPIPE_MAC_SIGNING_POLICY"), "requires compiled PipeLang policy")
class PolicyIntegrationTests(unittest.TestCase):
    def test_keychain_listing_preserves_duplicates_and_role(self):
        name = "Developer ID Application: Example (ABCDEFGHIJ)"
        entry = f'1) ABC "{name}"'
        self.assertEqual(signing.select_identity(entry, "Application", "ABCDEFGHIJ"), name)

        for listing, kind in ((entry, "Installer"), (entry * 2, "Application"),
                              (entry.replace("ABCDEFGHIJ", "OTHER"), "Application")):
            with self.assertRaises(SystemExit):
                signing.select_identity(listing, kind, "ABCDEFGHIJ")

    def test_ticket_plan_round_trip(self):
        self.assertEqual(notary.evaluate("receipt", "cli", "sample", "Accepted"), [])
        for target in ("app", "pkg", "dmg"):
            self.assertEqual(notary.evaluate("receipt", target, "sample", "Accepted"), ["staple", "validate"])

        for status in ("Invalid", "Rejected", "In Progress"):
            with self.assertRaises(SystemExit):
                notary.evaluate("receipt", "app", "sample", status)


class SigningTests(unittest.TestCase):
    def test_lipo_input_precedes_architecture_list(self):
        binary = Path("Example.app/Contents/MacOS/Example")
        for arch, cpu in (("arm64", "arm64"), ("amd64", "x86_64")):
            with self.subTest(arch=arch), patch.object(signing, "run") as run:
                signing.verify_architecture(binary, arch)
                run.assert_called_once_with("lipo", binary, "-verify_arch", cpu)

    @unittest.skipUnless(sys.platform == "darwin", "requires Apple clang and lipo")
    def test_native_lipo_accepts_matching_thin_binaries_only(self):
        with tempfile.TemporaryDirectory() as directory:
            for arch, cpu, mismatch in (("arm64", "arm64", "amd64"), ("amd64", "x86_64", "arm64")):
                binary = Path(directory) / f"thin {arch}"
                subprocess.run(["xcrun", "clang", "-arch", cpu, "-x", "c", "-", "-o", binary],
                               input=b"int main(void) { return 0; }", check=True)

                signing.verify_architecture(binary, arch)
                with self.assertRaisesRegex(SystemExit, "lipo failed"):
                    signing.verify_architecture(binary, mismatch)

    def test_every_private_input_is_required_and_removed_from_environment(self):
        for missing in signing.PRIVATE_INPUTS:
            values = {name: "test" for name in signing.PRIVATE_INPUTS if name != missing}
            with self.subTest(missing=missing), patch.dict(os.environ, values, clear=True):
                with self.assertRaisesRegex(SystemExit, missing):
                    signing.signing_inputs()
                self.assertFalse(os.environ)

    def test_only_common_names_reach_policy(self):
        entry = '1) ABC "Developer ID Application: Example (ABCDEFGHIJ)"'
        name = "Developer ID Application: Example (ABCDEFGHIJ)"
        with patch.object(signing, "evaluate", return_value=[name]) as evaluate:
            self.assertEqual(signing.select_identity(entry, "Application", "ABCDEFGHIJ"), name)
            evaluate.assert_called_once_with("identity", "ABCDEFGHIJ", "Application", name)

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

    def test_framework_alias_under_symlinked_temp_parent_stays_inside_bundle(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            physical = root / "private" / "var"
            physical.mkdir(parents=True)
            (root / "var").symlink_to(physical, target_is_directory=True)
            app = root / "var" / "DockPipe.app"
            versions = app / "Contents/Frameworks/Example.framework/Versions"
            (versions / "A").mkdir(parents=True)
            (versions / "Current").symlink_to("A", target_is_directory=True)

            with patch.object(signing, "evaluate", return_value=[]), patch.object(signing, "run") as run:
                signing.sign_app(app, "test")
                run.assert_called()

                run.reset_mock()
                (versions / "escape").symlink_to(root, target_is_directory=True)
                with self.assertRaises(ValueError):
                    signing.sign_app(app, "test")
                run.assert_not_called()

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

            with patch.object(signing, "evaluate", return_value=["Contents/Helpers/dockpipe com.example.cli"]), \
                    patch.object(signing, "run") as run:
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
            with patch.object(notary, "evaluate", side_effect=SystemExit) as policy:
                with self.assertRaises(SystemExit):
                    notary.notarize("app.zip", "app", "DockPipe.app")
                policy.assert_called_once_with("receipt", "app", "sample", status)
            run.assert_called_once()

    @patch.object(subprocess, "run")
    def test_accepted_app_requires_successful_staple_and_validation(self, run):
        run.return_value.stdout = '{"id":"sample","status":"Accepted"}'
        with patch.object(notary, "evaluate", return_value=["staple", "validate"]):
            notary.notarize("app.zip", "app", "DockPipe.app")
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
        with patch.object(notary, "evaluate", return_value=[]) as policy:
            notary.notarize("cli.zip", "cli")
            policy.assert_called_once_with("receipt", "cli", "sample", "Accepted")
        run.assert_called_once()
        self.assertIn("--issuer", run.call_args.args[0])
