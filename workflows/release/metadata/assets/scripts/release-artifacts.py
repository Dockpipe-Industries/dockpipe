#!/usr/bin/env python3
"""Validate optional stores and prepare the independent CLI/desktop release catalog."""
import argparse
from contextlib import contextmanager
import ctypes
import errno
import hashlib
import json
import os
import re
import shutil
import stat
import sys
import tempfile
import zipfile
from pathlib import Path

PLATFORMS = ("linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64")
FLATPAK_PLATFORM = "linux-amd64-flatpak-org.kde.Platform-6.10"


def digest(path):
    checksum = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            checksum.update(block)
    return checksum.hexdigest()


def verify_store(directory):
    manifest_path = directory / "packages-store-manifest.json"
    if directory.is_symlink() or manifest_path.is_symlink():
        raise ValueError(f"Package store must use regular paths: {directory}")
    manifest = json.loads(manifest_path.read_text())
    packages = manifest.get("packages")
    if type(manifest.get("schema")) is not int or manifest["schema"] != 1 or not isinstance(packages, dict):
        raise ValueError(f"Invalid package store: {directory}")
    workflows = packages.get("workflows", [])
    resolvers = packages.get("resolvers", [])
    if not isinstance(workflows, list) or not isinstance(resolvers, list):
        raise ValueError(f"Invalid optional package lists: {directory}")
    # Existing published stores may retain a core record. Validate its bytes for
    # readback compatibility, but new stores and installers do not require it.
    legacy_core = packages.get("core")
    if legacy_core is not None and not isinstance(legacy_core, dict):
        raise ValueError(f"Invalid legacy core record: {directory}")
    entries = [*workflows, *resolvers]
    if legacy_core:
        entries.append(legacy_core)
    names = set()
    for entry in entries:
        if not isinstance(entry, dict):
            raise ValueError(f"Invalid package entry: {directory}")
        name = entry.get("tarball")
        checksum = entry.get("sha256")
        if (not isinstance(name, str) or not name or Path(name).name != name
                or name in names or not isinstance(checksum, str)
                or not re.fullmatch(r"[0-9a-f]{64}", checksum)):
            raise ValueError(f"Invalid or duplicate store entry: {name}")
        names.add(name)
        path = directory / name
        if path.is_symlink() or not path.is_file() or digest(path) != checksum:
            raise ValueError(f"Package checksum mismatch: {path}")
    allowed_files = names | {name + ".sha256" for name in names} | {"packages-store-manifest.json"}
    for path in directory.iterdir():
        if path.is_symlink() or not path.is_file() or path.name not in allowed_files:
            raise ValueError(f"Unexpected store payload: {path}")
    return len(entries)


def publish_staged_store(staged, destination):
    if os.name == "nt":
        staged.rename(destination)
        return

    system = ctypes.CDLL(None, use_errno=True)
    source_name = os.fsencode(staged)
    destination_name = os.fsencode(destination)
    if sys.platform == "linux":
        rename = getattr(system, "renameat2", None)
        at_current_directory = -100
        rename_no_replace = 1
        arguments = (ctypes.c_int(at_current_directory), ctypes.c_char_p(source_name),
                     ctypes.c_int(at_current_directory), ctypes.c_char_p(destination_name),
                     ctypes.c_uint(rename_no_replace))
        if rename is None:
            # Some Linux C libraries expose the kernel operation only through syscall.
            syscall_number = {"x86_64": 316, "aarch64": 276}.get(os.uname().machine)
            if syscall_number is None:
                raise OSError(errno.ENOTSUP, "Atomic release staging requires renameat2", destination)
            result = system.syscall(ctypes.c_long(syscall_number), *arguments)
        else:
            result = rename(*arguments)
    elif sys.platform == "darwin":
        rename = system.renamex_np
        rename.argtypes = (ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint)
        rename_exclusive = 4
        result = rename(source_name, destination_name, rename_exclusive)
    else:
        raise OSError(errno.ENOTSUP, "Atomic release staging is unavailable on this platform", destination)
    if result != 0:
        code = ctypes.get_errno()
        raise OSError(code, os.strerror(code), destination)



@contextmanager
def release_staging_directory(destination):
    parent = destination.parent
    scope = hashlib.sha256(os.fsencode(destination.name)).hexdigest()[:24]
    prefix = f".dockpipe-release-stage-{scope}-"
    if os.name == "nt":
        with tempfile.TemporaryDirectory(dir=parent, prefix=prefix) as temporary:
            yield Path(temporary)
        return

    import fcntl

    # A parent-directory lock serializes recovery and creation without leaving a
    # lock file in the release estate. The kernel releases it on process exit.
    descriptor = os.open(parent, os.O_RDONLY | os.O_DIRECTORY)
    try:
        fcntl.flock(descriptor, fcntl.LOCK_EX)
        for entry in parent.glob(f"{prefix}*"):
            reclaim_release_staging(entry, scope)
        with tempfile.TemporaryDirectory(dir=parent, prefix=prefix) as temporary:
            staging = Path(temporary)
            (staging / "owner").write_bytes(release_staging_owner(staging, scope))
            yield staging
    finally:
        os.close(descriptor)


def release_staging_owner(staging, scope):
    info = staging.lstat()
    return f"dockpipe-release-stage/v1 {scope} {info.st_dev} {info.st_ino}\n".encode("ascii")


def reclaim_release_staging(staging, scope):
    info = staging.lstat()
    if not stat.S_ISDIR(info.st_mode) or stat.S_IMODE(info.st_mode) != 0o700 or info.st_uid != os.geteuid():
        return
    marker = staging / "owner"
    try:
        marker_info = marker.lstat()
    except FileNotFoundError:
        return
    expected = release_staging_owner(staging, scope)
    if (stat.S_ISREG(marker_info.st_mode) and marker_info.st_uid == info.st_uid
            and marker_info.st_size == len(expected) and marker.read_bytes() == expected):
        shutil.rmtree(staging)


def stage_store(directory, destination):
    """Stage explicitly selected optional packages and publish the finished directory."""
    verify_store(directory)
    manifest = json.loads((directory / "packages-store-manifest.json").read_text())
    destination.parent.mkdir(parents=True, exist_ok=True)
    with release_staging_directory(destination) as temporary:
        staged = temporary / "store"
        staged.mkdir()
        for kind in ("resolvers", "workflows"):
            entries = manifest["packages"].get(kind, [])
            if not entries:
                continue
            package_directory = staged / "packages" / kind
            package_directory.mkdir(parents=True)
            for entry in entries:
                name = entry["tarball"]
                shutil.copyfile(directory / name, package_directory / name)
        publish_staged_store(staged, destination)


def native_worker_images(path):
    """Bind both shipped executables to the same final archive consumed by the cask."""
    members = {
        "host_sha256": "DockPipe.app/Contents/MacOS/DockPipe",
        "cli_sha256": "DockPipe.app/Contents/Helpers/dockpipe",
    }
    images = {"archive": path.name, "archive_sha256": digest(path)}
    with zipfile.ZipFile(path) as archive:
        for field, name in members.items():
            entries = [entry for entry in archive.infolist() if entry.filename == name]
            if len(entries) != 1:
                raise ValueError(f"Missing or ambiguous native worker executable {name}")
            entry = entries[0]
            mode = entry.external_attr >> 16
            if not stat.S_ISREG(mode) or not mode & 0o111 or not 0 < entry.file_size <= 128 * 1024 * 1024:
                raise ValueError(f"Invalid native worker executable {name}")
            checksum = hashlib.sha256()
            with archive.open(entry) as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b""):
                    checksum.update(block)
            images[field] = checksum.hexdigest()
    return images


def prepare(directory, version, candidate="", source_sha=""):
    if candidate and (not re.fullmatch(re.escape(version) + r"-staging\.[0-9]+\.[0-9]+\.[0-9a-f]{12}", candidate)
                      or not re.fullmatch(r"[0-9a-f]{40}", source_sha)
                      or not candidate.endswith(source_sha[:12])):
        raise ValueError("Invalid staging candidate provenance")
    stores = {}
    downloads = {}
    native_workers = {}
    for platform in PLATFORMS:
        store = directory / "stores" / platform
        if store.exists():
            stores[platform] = {
                "manifest": f"stores/{platform}/packages-store-manifest.json",
                "count": verify_store(store),
            }
        suffix = "zip" if platform.startswith("windows") else "tar.gz"
        required = [
            f"dockpipe_{version}_{platform.replace('-', '_')}.{suffix}",
        ]
        if store.exists():
            required.append(f"dockpipe-packages_{version}_{platform}.tar.gz")
        if platform.startswith("linux"):
            arch = platform.split("-")[1]
            required += [f"dockpipe_{version}_{arch}.deb"]
            required += [f"dockpipe_{version}_linux_{arch}.{ext}" for ext in ("rpm", "apk", "pkg.tar.zst")]
            synology_arch = "x64" if arch == "amd64" else "arm64"
            spk = f"dockpipe_{version}_synology_{synology_arch}.spk"
            required.append(spk)
            synology_desktop = f"dockpipe-desktop_{version}_synology_{arch}.tar.gz"
            required.append(synology_desktop)
            desktop_spk = f"dockpipe-desktop_{version}_synology_{synology_arch}.spk"
            offline_spk = f"dockpipe-desktop_{version}_synology_{synology_arch}_offline.spk"
            image_receipt = f"dockpipe-desktop_{version}_synology_{synology_arch}.image.json"
            required.extend([desktop_spk, offline_spk, image_receipt])
            downloads[f"synology-{synology_arch}"] = {
                "cli": spk, "desktop": desktop_spk, "desktop_offline": offline_spk,
                "desktop_image": image_receipt, "desktop_bundle": synology_desktop,
            }
            desktop = f"dockpipe-desktop_{version}_{arch}.deb"
            required.append(desktop)
        elif platform.startswith("darwin"):
            desktop = f"dockpipe-desktop_{version}_{platform.replace('-', '_')}.dmg"
            required += [desktop, desktop.removesuffix(".dmg") + ".zip"]
        else:
            desktop = f"dockpipe_{version}_windows_amd64.msi"
            if not (directory / desktop).is_file():
                desktop = None
        downloads[platform] = {"cli": required[0], "desktop": desktop}
        for name in required:
            if not (directory / name).is_file():
                raise ValueError(f"Missing release artifact: {name}")
        if platform.startswith("darwin"):
            native_workers[platform] = native_worker_images(directory / required[-1])
    flatpak_store = directory / "stores" / FLATPAK_PLATFORM
    flatpak_bundle = f"dockpipe-desktop_{version}_linux_amd64.flatpak"
    if flatpak_store.exists() or (directory / flatpak_bundle).exists():
        if not (directory / flatpak_bundle).is_file():
            raise ValueError("Flatpak store requires its tested desktop bundle")
        if flatpak_store.exists():
            manifest = json.loads((flatpak_store / "packages-store-manifest.json").read_text())
            if manifest.get("platform") != FLATPAK_PLATFORM:
                raise ValueError("Flatpak store has an incorrect runtime target")
            stores[FLATPAK_PLATFORM] = {
                "manifest": f"stores/{FLATPAK_PLATFORM}/packages-store-manifest.json",
                "count": verify_store(flatpak_store),
            }
        downloads[FLATPAK_PLATFORM] = {"cli": flatpak_bundle, "desktop": flatpak_bundle}
    catalog = {"schema": 1, "artifact_class": "runtime", "version": version,
               "stores": stores, "downloads": downloads}
    if native_workers:
        catalog["native_workers"] = native_workers
    if source_sha:
        catalog["source_sha"] = source_sha
    if candidate:
        catalog.update(channel="staging", candidate=candidate)
    (directory / "release-manifest.json").write_text(json.dumps(catalog, indent=2) + "\n")
    files = sorted(path for path in directory.iterdir() if path.is_file() and path.name != "SHA256SUMS.txt")
    (directory / "SHA256SUMS.txt").write_text("".join(f"{digest(path)}  {path.name}\n" for path in files))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("verify-store", "stage-store", "prepare"))
    parser.add_argument("directory", type=Path)
    parser.add_argument("--version")
    parser.add_argument("--destination", type=Path)
    parser.add_argument("--candidate", default="")
    parser.add_argument("--source-sha", default="")
    args = parser.parse_args()
    if args.command == "verify-store":
        print(f"Verified {verify_store(args.directory)} packages in {args.directory}")
    elif args.command == "stage-store":
        if args.destination is None:
            parser.error("stage-store requires --destination")
        stage_store(args.directory, args.destination)
    else:
        if not args.version:
            parser.error("prepare requires --version")
        prepare(args.directory, args.version, args.candidate, args.source_sha)
