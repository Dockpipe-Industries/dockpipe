#!/usr/bin/env python3
"""Release integrity, publication ordering, and actual APT signature/index checks."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import zipfile
from unittest.mock import patch

MODULE_PATHS = {
    'release-artifacts': Path(__file__).resolve().parents[4] / 'workflows/release/metadata/assets/scripts/release-artifacts.py',
}


def load_module(name):
    spec = importlib.util.spec_from_file_location(name, MODULE_PATHS[name])
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


artifacts_module = load_module("release-artifacts")


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="dockpipe-release-test-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)

    def store(self, directory, core_only=False):
        directory.mkdir(parents=True)
        entries = []
        package_names = ("core",) if core_only else ("core", "workflow", "resolver")
        for name in package_names:
            tarball = f"{name}.tar.gz"
            (directory / tarball).write_bytes(name.encode())
            entries.append({"tarball": tarball, "sha256": hashlib.sha256(name.encode()).hexdigest()})
        (directory / "packages-store-manifest.json").write_text(json.dumps({"schema": 1, "packages": {
            "core": entries[0],
            "workflows": [] if core_only else [entries[1]],
            "resolvers": [] if core_only else [entries[2]],
        }}))

    def test_store_rejects_corruption_and_missing_categories(self):
        self.store(self.root / "store")
        self.assertEqual(artifacts_module.verify_store(self.root / "store"), 3)
        (self.root / "store/core.tar.gz").write_bytes(b"corrupt")
        with self.assertRaises(ValueError):
            artifacts_module.verify_store(self.root / "store")
        (self.root / "store/packages-store-manifest.json").write_text('{"packages": {"core": {}}}')
        with self.assertRaises(ValueError):
            artifacts_module.verify_store(self.root / "store")

    def test_explicit_installer_store_stages_optional_packages_and_preserves_legacy_core(self):
        store = self.root / "store"
        self.store(store)
        before = {path.name: path.read_bytes() for path in store.iterdir()}
        destination = self.root / "app/Contents/Resources/share/dockpipe"
        artifacts_module.stage_store(store, destination)
        files = sorted(path.relative_to(destination).as_posix()
                       for path in destination.rglob("*") if path.is_file())
        self.assertEqual(files, ["packages/resolvers/resolver.tar.gz", "packages/workflows/workflow.tar.gz"])
        self.assertEqual(before, {path.name: path.read_bytes() for path in store.iterdir()})
        self.assertFalse((destination / "packages/core").exists())
        with self.assertRaises(FileExistsError):
            artifacts_module.stage_store(store, destination)
        (store / "resolver.tar.gz").write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            artifacts_module.stage_store(store, self.root / "bad-payload")
        self.assertFalse((self.root / "bad-payload").exists())

    @unittest.skipUnless(os.name == "posix", "Tests POSIX staging recovery")
    def test_stage_store_recovers_only_its_interrupted_transaction(self):
        store = self.root / "store"
        self.store(store)
        destination = self.root / "staged"
        scope = hashlib.sha256(os.fsencode(destination.name)).hexdigest()[:24]
        prefix = f".dockpipe-release-stage-{scope}-"
        abandoned = self.root / f"{prefix}abandoned"
        abandoned.mkdir(mode=0o700)
        (abandoned / "owner").write_bytes(artifacts_module.release_staging_owner(abandoned, scope))
        (abandoned / "partial.tar.gz").write_bytes(b"partial archive")
        unrelated = self.root / f"{prefix}foreign"
        unrelated.mkdir(mode=0o700)
        (unrelated / "owner").write_bytes(b"different owner")
        destination.mkdir()
        with self.assertRaises(FileExistsError):
            artifacts_module.stage_store(store, destination)
        self.assertEqual(list(destination.iterdir()), [])
        self.assertFalse(abandoned.exists())
        self.assertEqual((unrelated / "owner").read_bytes(), b"different owner")
        destination.rmdir()

        artifacts_module.stage_store(store, destination)
        self.assertEqual((destination / "packages/workflows/workflow.tar.gz").read_bytes(), b"workflow")
        self.assertEqual(list(self.root.glob(f"{prefix}*")), [unrelated])

    def test_store_accepts_no_core_and_empty_optional_inventory(self):
        store = self.root / "optional-store"
        store.mkdir()
        manifest_path = store / "packages-store-manifest.json"
        manifest_path.write_text(json.dumps({"schema": 1, "packages": {"workflows": [], "resolvers": []}}))
        self.assertEqual(artifacts_module.verify_store(store), 0)
        stray = store / "undeclared.tar.gz"
        stray.write_bytes(b"undeclared payload")
        with self.assertRaisesRegex(ValueError, "Unexpected store payload"):
            artifacts_module.verify_store(store)
        stray.unlink()
        manifest_path.write_text(json.dumps({"schema": 1, "packages": {"resolvers": [
            {"tarball": "../outside", "sha256": "a" * 64}]}}))
        with self.assertRaisesRegex(ValueError, "Invalid or duplicate"):
            artifacts_module.verify_store(store)

    def test_catalog_requires_every_platform(self):
        with self.assertRaisesRegex(ValueError, "Missing release artifact"):
            artifacts_module.prepare(self.root, "0.6.0")

    def test_flatpak_catalog_requires_matching_runtime_and_bundle(self):
        platform = artifacts_module.FLATPAK_PLATFORM
        store = self.root / "stores" / platform
        self.store(store, core_only=True)
        manifest_path = store / "packages-store-manifest.json"
        manifest = json.loads(manifest_path.read_text())
        bundle = "dockpipe-desktop_0.6.2_linux_amd64.flatpak"
        with patch.object(artifacts_module, "PLATFORMS", ()):
            with self.assertRaisesRegex(ValueError, "tested desktop bundle"):
                artifacts_module.prepare(self.root, "0.6.2")
            (self.root / bundle).write_bytes(b"qualified bundle fixture")
            manifest["platform"] = "linux-amd64"
            manifest_path.write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, "incorrect runtime target"):
                artifacts_module.prepare(self.root, "0.6.2")
            manifest["platform"] = platform
            manifest_path.write_text(json.dumps(manifest))
            artifacts_module.prepare(self.root, "0.6.2")
        catalog = json.loads((self.root / "release-manifest.json").read_text())
        self.assertEqual(catalog["stores"][platform]["count"], 1)
        self.assertEqual(catalog["downloads"][platform], {"cli": bundle, "desktop": bundle})
        self.assertIn(bundle, (self.root / "SHA256SUMS.txt").read_text())

    def worker_zip(self, path, images=("MacOS/DockPipe", "Helpers/dockpipe")):
        with zipfile.ZipFile(path, "w") as archive:
            for name in images:
                entry = zipfile.ZipInfo("DockPipe.app/Contents/" + name)
                entry.external_attr = 0o100755 << 16
                archive.writestr(entry, name.encode())

    def test_worker_provenance_requires_both_regular_executables(self):
        path = self.root / "distribution.zip"
        self.worker_zip(path, ("MacOS/DockPipe",))
        with self.assertRaisesRegex(ValueError, "Missing or ambiguous"):
            artifacts_module.native_worker_images(path)
        with zipfile.ZipFile(path, "a") as archive:
            link = zipfile.ZipInfo("DockPipe.app/Contents/Helpers/dockpipe")
            link.external_attr = 0o120777 << 16
            archive.writestr(link, "elsewhere")
        with self.assertRaisesRegex(ValueError, "Invalid native worker"):
            artifacts_module.native_worker_images(path)

    def test_candidate_catalog_records_provenance_before_checksums(self):
        version = "0.6.0"
        candidate = version + "-staging.123.2." + "a" * 12
        for platform in artifacts_module.PLATFORMS:
            self.store(self.root / "stores" / platform, core_only=True)
            suffix = "zip" if platform.startswith("windows") else "tar.gz"
            names = [f"dockpipe_{version}_{platform.replace('-', '_')}.{suffix}",
                     f"dockpipe-packages_{version}_{platform}.tar.gz"]
            if platform.startswith("linux"):
                arch = platform.split("-")[1]
                names += [f"dockpipe_{version}_{arch}.deb", f"dockpipe-desktop_{version}_{arch}.deb"]
                names += [f"dockpipe_{version}_linux_{arch}.{ext}" for ext in ("rpm", "apk", "pkg.tar.zst")]
                synology_arch = "x64" if arch == "amd64" else "arm64"
                names.append(f"dockpipe_{version}_synology_{synology_arch}.spk")
                names.append(f"dockpipe-desktop_{version}_synology_{arch}.tar.gz")
                names.append(f"dockpipe-desktop_{version}_synology_{synology_arch}.spk")
                names.append(f"dockpipe-desktop_{version}_synology_{synology_arch}_offline.spk")
                names.append(f"dockpipe-desktop_{version}_synology_{synology_arch}.image.json")
            elif platform.startswith("darwin"):
                names += [f"dockpipe-desktop_{version}_{platform.replace('-', '_')}.{extension}"
                          for extension in ("dmg", "zip")]
            for name in names:
                if platform.startswith("darwin") and name.endswith(".zip"):
                    self.worker_zip(self.root / name)
                else:
                    (self.root / name).write_bytes(b"fixture")
        artifacts_module.prepare(self.root, version, candidate, "a" * 40)
        catalog = json.loads((self.root / "release-manifest.json").read_text())
        self.assertEqual(catalog["candidate"], candidate)
        self.assertEqual(catalog["source_sha"], "a" * 40)
        self.assertEqual(catalog["channel"], "staging")
        self.assertEqual(catalog["artifact_class"], "runtime")
        for architecture, label in (("amd64", "x64"), ("arm64", "arm64")):
            record = catalog["native_workers"][f"darwin-{architecture}"]
            self.assertEqual(record["host_sha256"], hashlib.sha256(b"MacOS/DockPipe").hexdigest())
            self.assertEqual(record["cli_sha256"], hashlib.sha256(b"Helpers/dockpipe").hexdigest())
            self.assertEqual(record["archive_sha256"], artifacts_module.digest(self.root / record["archive"]))
            spk = f"dockpipe_{version}_synology_{label}.spk"
            desktop = f"dockpipe-desktop_{version}_synology_{label}.spk"
            bundle = f"dockpipe-desktop_{version}_synology_{architecture}.tar.gz"
            self.assertEqual(catalog["downloads"][f"synology-{label}"],
                             {"cli": spk, "desktop": desktop, "desktop_bundle": bundle,
                              "desktop_offline": desktop.removesuffix(".spk") + "_offline.spk",
                              "desktop_image": desktop.removesuffix(".spk") + ".image.json"})
            self.assertIn(spk, (self.root / "SHA256SUMS.txt").read_text())
            self.assertIn(desktop, (self.root / "SHA256SUMS.txt").read_text())
        self.assertTrue(all(store["count"] == 1 for store in catalog["stores"].values()))
        expected = artifacts_module.digest(self.root / "release-manifest.json")
        self.assertIn(expected + "  release-manifest.json", (self.root / "SHA256SUMS.txt").read_text())
        with self.assertRaises(ValueError):
            artifacts_module.prepare(self.root, version, candidate, "b" * 40)
        self.assertEqual(catalog["downloads"]["darwin-arm64"]["desktop"], "dockpipe-desktop_0.6.0_darwin_arm64.dmg")
        spk = self.root / "dockpipe_0.6.0_synology_arm64.spk"
        saved = spk.read_bytes()
        spk.unlink()
        with self.assertRaisesRegex(ValueError, "Missing release artifact"):
            artifacts_module.prepare(self.root, version, candidate, "a" * 40)
        spk.write_bytes(saved)
        (self.root / "dockpipe-desktop_0.6.0_darwin_arm64.dmg").unlink()
        with self.assertRaisesRegex(ValueError, "Missing release artifact"):
            artifacts_module.prepare(self.root, version, candidate, "a" * 40)

    def test_direct_installer_checks_hashes_before_installing(self):
        import io
        import tarfile

        downloads = self.root / "downloads"
        downloads.mkdir()
        tools = self.root / "tools"
        tools.mkdir()
        fetcher = tools / "curl"
        fetcher.write_text("#!/usr/bin/env python3\nimport os, pathlib, sys\n"
                           "sys.stdout.buffer.write((pathlib.Path(os.environ['TEST_DOWNLOADS']) / sys.argv[-1].split('/')[-1]).read_bytes())\n")
        fetcher.chmod(0o755)
        uname = tools / "uname"
        uname.write_text("#!/bin/sh\nif [ \"$1\" = -m ]; then echo arm64; else echo \"${TEST_OS:-Darwin}\"; fi\n")
        uname.chmod(0o755)
        archive = downloads / "dockpipe_0.6.0_darwin_arm64.tar.gz"
        with tarfile.open(archive, "w:gz") as output:
            payload = b"#!/bin/sh\necho dockpipe-test\n"
            member = tarfile.TarInfo("dockpipe")
            member.size = len(payload)
            member.mode = 0o755
            output.addfile(member, io.BytesIO(payload))
        core = downloads / "dockpipe-core-0.6.0.tar.gz"
        core.write_bytes(b"test-core")
        linux_archive = downloads / "dockpipe_0.6.0_linux_arm64.tar.gz"
        shutil.copyfile(archive, linux_archive)
        checksums = "".join(f"{artifacts_module.digest(path)}  {path.name}\n" for path in (archive, linux_archive, core))
        (downloads / "SHA256SUMS.txt").write_text(checksums)
        env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"],
                   TEST_DOWNLOADS=str(downloads), DOCKPIPE_VERSION="0.6.0", DOCKPIPE_INSTALL_MODE="portable",
                   DOCKPIPE_INSTALL_DIR=str(self.root / "installed"), DOCKPIPE_GLOBAL_ROOT=str(self.root / "data"))
        command = ["sh", str(Path(__file__).resolve().parents[4] / 'workflows/install/distribution/assets/scripts/install.sh')]
        original = archive.read_bytes()
        archive.write_bytes(b"corrupted-download")
        result = subprocess.run(command, env=env, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Checksum mismatch", result.stderr)
        self.assertFalse((self.root / "installed/dockpipe").exists())
        archive.write_bytes(original)
        subprocess.run(command, env=env, check=True, capture_output=True)
        self.assertTrue((self.root / "installed/dockpipe").is_file())
        self.assertFalse((self.root / "data/packages").exists())
        subprocess.run(command, env=dict(env, TEST_OS="Linux"), check=True, capture_output=True)

    @unittest.skipUnless(all(shutil.which(tool) for tool in ("gpg", "gpgv", "apt-ftparchive", "dpkg-deb")), "APT tools required")
    def test_signed_apt_repository_is_readable_and_by_hash(self):
        gpg_home = self.root / "gnupg"
        gpg_home.mkdir(mode=0o700)
        env = dict(os.environ, GNUPGHOME=str(gpg_home))
        self.addCleanup(subprocess.run, ["gpgconf", "--kill", "gpg-agent"],
                        env=env, capture_output=True)
        subprocess.run(["gpg", "--batch", "--pinentry-mode", "loopback", "--passphrase", "",
                        "--quick-generate-key", "Dockpipe test only", "rsa2048", "sign", "1d"],
                       env=env, check=True, capture_output=True)
        listing = subprocess.check_output(["gpg", "--with-colons", "--list-secret-keys"], env=env, text=True)
        fingerprint = next(line.split(":")[9] for line in listing.splitlines() if line.startswith("fpr:"))
        env["APT_SIGNING_FINGERPRINT"] = fingerprint
        artifacts = self.root / "artifacts"
        artifacts.mkdir()
        for arch in ("amd64", "arm64"):
            for name in ("dockpipe", "dockpipe-desktop"):
                package = self.root / arch / name
                (package / "DEBIAN").mkdir(parents=True)
                (package / "DEBIAN/control").write_text(
                    f"Package: {name}\nVersion: 0.6.0\nArchitecture: {arch}\n"
                    "Maintainer: Test <test@example.invalid>\nDescription: Test only\n"
                )
                subprocess.run(["dpkg-deb", "--build", str(package), str(artifacts / f"{name}_0.6.0_{arch}.deb")],
                               check=True, capture_output=True)
        apt = self.root / "apt"
        subprocess.run(["bash", str(Path(__file__).resolve().parents[4] / 'workflows/publish/apt/assets/scripts/build-apt.sh'), str(artifacts), str(apt)], env=env, check=True, capture_output=True)
        for arch in ("amd64", "arm64"):
            index = apt / "dists/stable/main" / f"binary-{arch}"
            packages = (index / "Packages").read_bytes()
            self.assertIn(f"Architecture: {arch}".encode(), packages)
            self.assertIn(b"Package: dockpipe-desktop", packages)
            self.assertEqual((index / "by-hash/SHA256" / hashlib.sha256(packages).hexdigest()).read_bytes(), packages)
        subprocess.run(["gpgv", "--keyring", str(apt / "dockpipe-archive-keyring.gpg"), str(apt / "dists/stable/InRelease")],
                       check=True, capture_output=True)
        # Exercise APT's real trust and index reader without changing system sources or installing.
        lists = self.root / "lists"
        (lists / "partial").mkdir(parents=True)
        source = self.root / "dockpipe.list"
        source.write_text(f"deb [signed-by={apt}/dockpipe-archive-keyring.gpg] file:{apt} stable main\n")
        subprocess.run(["apt-get", "-o", f"Dir::Etc::sourcelist={source}", "-o", "Dir::Etc::sourceparts=-",
                        "-o", f"Dir::State::lists={lists}", "-o", "APT::Get::List-Cleanup=0", "update"],
                       check=True, capture_output=True)

        staged = self.root / "staging-apt"
        subprocess.run(["bash", str(Path(__file__).resolve().parents[4] / 'workflows/publish/apt/assets/scripts/build-apt.sh'), str(artifacts), str(staged)],
                       env=dict(env, APT_SUITE="staging"), check=True, capture_output=True)
        subprocess.run(["gpgv", "--keyring", str(staged / "dockpipe-archive-keyring.gpg"),
                        str(staged / "dists/staging/InRelease")], check=True, capture_output=True)
        self.assertIn("Suite: staging", (staged / "dists/staging/Release").read_text())
        source.write_text(f"deb [signed-by={staged}/dockpipe-archive-keyring.gpg] file:{staged} staging main\n")
        subprocess.run(["apt-get", "-o", f"Dir::Etc::sourcelist={source}", "-o", "Dir::Etc::sourceparts=-",
                        "-o", f"Dir::State::lists={lists}", "-o", "APT::Get::List-Cleanup=0", "update"],
                       check=True, capture_output=True)

        # Simulate installed old packages in a private dpkg status file. Advance the
        # same signed repository URL and ask APT itself to resolve the paired upgrade.
        status = self.root / "installed-status"
        status.write_text("\n".join(
            f"Package: {name}\nStatus: install ok installed\nArchitecture: amd64\n"
            "Version: 0.6.0\nMaintainer: Test <test@example.invalid>\nDescription: Test only\n"
            for name in ("dockpipe", "dockpipe-desktop")))
        for arch in ("amd64", "arm64"):
            for name in ("dockpipe", "dockpipe-desktop"):
                package = self.root / arch / name
                control = package / "DEBIAN/control"
                body = control.read_text().replace("Version: 0.6.0", "Version: 0.6.1")
                if name == "dockpipe-desktop":
                    body += "Depends: dockpipe (= 0.6.1)\n"
                control.write_text(body)
                (artifacts / f"{name}_0.6.0_{arch}.deb").unlink()
                subprocess.run(["dpkg-deb", "--build", str(package), str(artifacts / f"{name}_0.6.1_{arch}.deb")],
                               check=True, capture_output=True)
        next_apt = self.root / "next-apt"
        subprocess.run(["bash", str(Path(__file__).resolve().parents[4] / 'workflows/publish/apt/assets/scripts/build-apt.sh'), str(artifacts), str(next_apt)],
                       env=dict(env, APT_SUITE="staging"), check=True, capture_output=True)
        shutil.copytree(next_apt, staged, dirs_exist_ok=True)
        apt_options = ["-o", f"Dir::Etc::sourcelist={source}", "-o", "Dir::Etc::sourceparts=-",
                       "-o", f"Dir::State::lists={lists}", "-o", f"Dir::State::status={status}",
                       "-o", "APT::Architecture=amd64", "-o", "Debug::NoLocking=1"]
        subprocess.run(["apt-get", *apt_options, "update"], check=True, capture_output=True)
        upgrade = subprocess.check_output(["apt-get", *apt_options, "--simulate", "upgrade"], text=True)
        self.assertIn("Inst dockpipe [0.6.0] (0.6.1", upgrade)
        self.assertIn("Inst dockpipe-desktop [0.6.0] (0.6.1", upgrade)
        self.assertIn("2 upgraded, 0 newly installed, 0 to remove", upgrade)



if __name__ == "__main__":
    unittest.main()
