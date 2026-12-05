"""Check prebuilt identity and release publication boundaries without a registry."""

import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest import mock
import yaml


ROOT = Path(__file__).resolve().parents[4]
SCRIPT = ROOT / "workflows/package/synology-desktop-spk/assets/scripts/prebuild.py"
SPECIFICATION = importlib.util.spec_from_file_location("synology_prebuild", SCRIPT)
PREBUILD = importlib.util.module_from_spec(SPECIFICATION)
SPECIFICATION.loader.exec_module(PREBUILD)


class PrebuiltImageTests(unittest.TestCase):
    def test_host_network_deployments_do_not_publish_or_mount_host_control_sockets(self):
        assets = ROOT / 'workflows/package/synology-desktop-spk/assets/desktop'
        for name in ('compose.yml', 'compose-prebuilt.yml'):
            with self.subTest(name=name):
                rendered = (assets / name).read_text().replace('@PULL_POLICY@', 'never')
                service = yaml.safe_load(rendered)['services']['dockpipe']
                self.assertEqual(service['network_mode'], 'host')
                self.assertNotIn('ports', service)
                self.assertNotIn('privileged', service)
                self.assertNotIn('pid', service)
                self.assertFalse(any('docker.sock' in volume for volume in service['volumes']))
                self.assertFalse(any('/etc' in volume or '@appconf' in volume for volume in service['volumes']))

    def test_invalid_native_gateway_fails_before_docker_or_output_creation(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            binaries = {}
            for architecture in ("amd64", "arm64"):
                content = bytearray(120)
                content[:7] = b"\x7fELF\x02\x01\x01"
                machine = PREBUILD.PACKAGING.CLI_PACKAGING.ARCHITECTURES[architecture][2]
                struct.pack_into("<HH", content, 16, 2, machine)
                struct.pack_into("<Q", content, 32, 64)
                struct.pack_into("<HH", content, 54, 56, 1)
                struct.pack_into("<I", content, 64, 1)
                binary = directory / architecture
                binary.write_bytes(content)
                binaries[architecture] = binary
            output = directory / "output"
            images = directory / "images"
            metadata = (directory / "cli.deb", directory / "desktop.deb", "1.2.3")
            with mock.patch.object(PREBUILD.PACKAGING.DESKTOP_PACKAGING, "validate_inputs", return_value=metadata), \
                    mock.patch.object(PREBUILD, "command") as execute:
                with self.assertRaisesRegex(ValueError, "architecture"):
                    PREBUILD.prebuild("1.2.3", "amd64", "a" * 40, "ghcr.io/example/desktop",
                                      binaries["amd64"], metadata[0], metadata[1], output, images,
                                      native_host_binary=binaries["arm64"])
                execute.assert_not_called()
            self.assertFalse(output.exists())
            self.assertFalse(images.exists())

    def test_embedded_container_probe_is_valid_python(self):
        compile(PREBUILD.QUALIFIER.PROBE, "desktop-startup-probe", "exec")

    def test_prebuild_admits_package_checks_archive_and_qualifies_before_publication(self):
        manifest = json.dumps({"config": {"digest": "sha256:" + "a" * 64}}).encode()
        cases = (
            ("unchanged", ["offline", "qualify", "standard"], None),
            ("offline package rejected", ["offline"], "offline package rejected"),
            ("replaced", ["offline"], "SHA-256"),
            ("qualification failed", ["offline", "qualify"], "qualification failed"),
        )
        for case, expected_calls, expected_error in cases:
            with self.subTest(case=case), tempfile.TemporaryDirectory() as temporary:
                directory = Path(temporary)
                cli = directory / "cli.deb"
                desktop = directory / "desktop.deb"
                cli.write_bytes(b"cli")
                desktop.write_bytes(b"desktop")
                output = directory / "packages"
                images = directory / "images"
                calls = []

                def execute(arguments, timeout):
                    if arguments[:3] == ["docker", "buildx", "build"]:
                        target = arguments[arguments.index("--output") + 1].split("dest=", 1)[1]
                        Path(target).write_bytes(b"oci")
                    if arguments[:2] == ["skopeo", "copy"]:
                        target = arguments[-1].split(":", 2)[1]
                        Path(target).write_bytes(b"exported")

                def normalize(source, destination, *, pigz, gzip_workers):
                    self.assertEqual(source.read_bytes(), b"exported")
                    self.assertIsNone(pigz)
                    self.assertEqual(gzip_workers, 2)
                    destination.write_bytes(b"admitted")

                def build(version, architecture, binary, cli_deb, desktop_deb, stage, **flags):
                    archive = flags.get("offline_archive")
                    edition = "offline" if archive is not None else "standard"
                    calls.append(edition)
                    if archive is not None and case == "offline package rejected":
                        raise ValueError("offline package rejected")
                    if archive is not None and case == "replaced":
                        archive.write_bytes(b"replaced")
                    stage.mkdir(exist_ok=True)
                    package = stage / f"{edition}.spk"
                    package.write_bytes(edition.encode())
                    return package

                def qualify(archive, receipt, stage):
                    self.assertEqual(archive.read_bytes(), b"admitted")
                    self.assertFalse(any(output.iterdir()))
                    self.assertTrue((stage / "packages/offline.spk").is_file())
                    calls.append("qualify")
                    if case == "qualification failed":
                        raise ValueError("qualification failed")

                packaging = PREBUILD.PACKAGING
                with mock.patch.object(packaging.DESKTOP_PACKAGING, "validate_inputs", return_value=(cli, desktop, "1.2.3")), \
                        mock.patch.object(packaging.CLI_PACKAGING, "validate_binary"), \
                        mock.patch.object(PREBUILD, "command", side_effect=execute), \
                        mock.patch.object(PREBUILD.subprocess, "run") as inspect_image, \
                        mock.patch.object(PREBUILD.NORMALIZER, "write_loadable_archive", side_effect=normalize), \
                        mock.patch.object(packaging, "build", side_effect=build), \
                        mock.patch.object(PREBUILD.QUALIFIER, "qualify", side_effect=qualify):
                    inspect_image.return_value.stdout = manifest
                    inputs = ("1.2.3", "amd64", "b" * 40, "ghcr.io/example/desktop",
                              cli, cli, desktop, output, images)
                    if expected_error:
                        with self.assertRaisesRegex(ValueError, expected_error):
                            PREBUILD.prebuild(*inputs, native_host_binary=cli)
                        self.assertFalse(any(output.iterdir()))
                        self.assertFalse(any(images.iterdir()))
                    else:
                        standard, offline = PREBUILD.prebuild(*inputs, native_host_binary=cli)
                        self.assertEqual(standard.read_bytes(), b"standard")
                        self.assertEqual(offline.read_bytes(), b"offline")
                        self.assertEqual((images / "amd64.oci.tar").read_bytes(), b"oci")

                self.assertEqual(calls, expected_calls)

    def test_manifest_digest_is_over_exact_registry_manifest_bytes(self):
        config = "sha256:" + "a" * 64
        raw = json.dumps({"schemaVersion": 2, "config": {"digest": config}}).encode()
        digest, image_id = PREBUILD.manifest_identity(raw)
        self.assertEqual(digest, "sha256:" + hashlib.sha256(raw).hexdigest())
        self.assertEqual(image_id, config)

    def test_manifest_rejects_indexes_invalid_config_and_oversized_metadata(self):
        for raw in (b'[]', b'{"manifests":[]}', b'{"config":{"digest":"latest"}}', b' ' * (4 * 1024**2 + 1)):
            with self.subTest(raw=raw[:60]), self.assertRaises(ValueError):
                PREBUILD.manifest_identity(raw)

    def test_registry_writes_belong_to_publication_jobs_and_dry_runs_keep_artifacts(self):
        workflow = yaml.safe_load((ROOT / ".github/workflows/release.yml").read_text())
        jobs = workflow["jobs"]
        for name, job in jobs.items():
            if job.get("permissions", {}).get("packages") == "write":
                self.assertIn(name, {"publish", "publish-staging"})
        build = jobs["build-unix"]
        upload = next(step for step in build["steps"] if step.get("name") == "Retain verified Synology images for publication")
        self.assertTrue(upload["with"]["name"].startswith("synology-image-"))
        for name in ("publish", "publish-staging"):
            steps = jobs[name]["steps"]
            names = [step.get("name") for step in steps]
            self.assertLess(names.index("Publish exact desktop images and verify public access"), names.index("Create GitHub release"))
            self.assertIn("needs.meta.outputs.dry_run == 'false'", jobs[name]["if"])
        self.assertNotIn("packages", build["permissions"])
        package = next(step for step in build["steps"] if step.get("name") == "Package Synology desktop editions")
        command = package["run"]
        self.assertIn('CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build', command)
        self.assertIn('./workflows/package/synology-desktop-spk/assets/native-host', command)
        self.assertIn('--native-host-binary "$native_host_binary"', command)
        self.assertLess(command.index('go build'), command.index('synology-desktop-spk/prebuild.yml'))
        self.assertIn('[[ -x /usr/bin/pigz ]]', command)
        self.assertIn('--pigz /usr/bin/pigz --gzip-workers "$SYNOLOGY_GZIP_WORKERS"', command)
        self.assertIn('"${compressor[@]}"', command)


if __name__ == "__main__":
    unittest.main()
