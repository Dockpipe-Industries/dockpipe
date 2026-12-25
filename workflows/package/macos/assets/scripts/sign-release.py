"""Sign an immutable macOS build on a fresh runner without executing the payload."""
import base64
from contextlib import contextmanager
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))
from policy import evaluate

PRIVATE_INPUTS = (
    "APPLE_APPLICATION_P12", "APPLE_APPLICATION_PASSWORD",
    "APPLE_INSTALLER_P12", "APPLE_INSTALLER_PASSWORD", "APPLE_NOTARY_P8",
)


def run(*args, capture=False):
    # Never include security import arguments (including passwords) in exceptions.
    result = subprocess.run(args, stdout=subprocess.PIPE if capture else None, text=True)
    if result.returncode:
        raise SystemExit(f"{args[0]} failed with exit code {result.returncode}")
    return result.stdout


def signing_inputs():
    values = {name: os.environ.pop(name, "") for name in PRIVATE_INPUTS}
    for name, value in values.items():
        if not value:
            raise SystemExit(f"Missing signing secret {name}")
    for name in ("APPLE_TEAM_ID", "APPLE_KEY_ID", "APPLE_ISSUER_ID"):
        if not os.environ.get(name):
            raise SystemExit(f"Missing signing variable {name}")
    return values


def select_identity(listing, kind, team):
    names = re.findall(r'"([^"\n]+)"', listing)
    identity, = evaluate("identity", team, kind, *names)
    return identity


@contextmanager
def signing_keychain(work, values):
    keychain = work / "release.keychain-db"
    password = secrets.token_hex(32)
    previous = shlex.split(run("security", "list-keychains", "-d", "user", capture=True))
    run("security", "create-keychain", "-p", password, keychain)
    try:
        run("security", "set-keychain-settings", "-lut", "7200", keychain)
        run("security", "unlock-keychain", "-p", password, keychain)
        run("security", "list-keychains", "-d", "user", "-s", keychain, *previous)
        for kind, tool in (("APPLICATION", "codesign"), ("INSTALLER", "pkgbuild")):
            archive = work / f"{kind}.p12"
            archive.write_bytes(base64.b64decode(values[f"APPLE_{kind}_P12"], validate=True))
            run("security", "import", archive, "-k", keychain, "-T", f"/usr/bin/{tool}",
                "-P", values[f"APPLE_{kind}_PASSWORD"])
            archive.unlink()

        run("security", "set-key-partition-list", "-S", "apple-tool:,apple:,codesign:",
            "-s", "-k", password, keychain, capture=True)
        listing = run("security", "find-identity", "-v", keychain, capture=True)
        team = os.environ["APPLE_TEAM_ID"]
        application = select_identity(listing, "Application", team)
        installer = select_identity(listing, "Installer", team)

        key = work / "notary.p8"
        key.write_bytes(base64.b64decode(values["APPLE_NOTARY_P8"], validate=True))
        yield application, installer, key
    finally:
        try:
            run("security", "list-keychains", "-d", "user", "-s", *previous)
        finally:
            run("security", "delete-keychain", keychain)


def sign(path, identity, *options):
    run("codesign", "--force", "--timestamp", "--options", "runtime",
        "--sign", identity, *options, path)


def sign_app(app, identity):
    # Visit real paths only. Framework aliases must stay inside the app.
    bundle_root = app.resolve(strict=True)
    for path in app.rglob("*"):
        if path.is_symlink():
            path.resolve(strict=True).relative_to(bundle_root)

    identifiers = dict(line.split(" ", 1) for line in evaluate("helpers"))
    for directory, _, names in os.walk(app, topdown=False):
        folder = Path(directory)
        for name in names:
            path = folder / name
            if path.is_symlink() or not path.is_file():
                continue
            with path.open("rb") as stream:
                magic = stream.read(4)
            if magic not in (b"\xcf\xfa\xed\xfe", b"\xca\xfe\xba\xbe", b"\xca\xfe\xba\xbf"):
                continue
            identifier = identifiers.pop(str(path.relative_to(app)), None)
            options = ["--identifier", identifier] if identifier else []
            sign(path, identity, *options)

        if folder.name == "QtWebEngineProcess.app":
            entitlements = folder / "Contents/Resources/QtWebEngineProcess.entitlements"
            sign(folder, identity, "--entitlements", entitlements)
        elif folder.suffix in (".framework", ".app", ".xpc", ".appex"):
            sign(folder, identity)

    if identifiers:
        raise SystemExit("Missing required native helpers: " + ", ".join(identifiers))
    run("codesign", "--verify", "--deep", "--strict", app)


def unpack_cli(archive, cli):
    with tarfile.open(archive, "r:gz") as source:
        members = source.getmembers()
        if len(members) != 1 or members[0].name != "dockpipe" or not members[0].isreg():
            raise SystemExit("Expected exactly one regular dockpipe executable")
        with source.extractfile(members[0]) as binary, cli.open("xb") as target:
            shutil.copyfileobj(binary, target)
    cli.chmod(0o755)


def verify_architecture(binary, arch):
    cpu = {"amd64": "x86_64", "arm64": "arm64"}[arch]
    # Xcode lipo treats every argument after -verify_arch as an architecture.
    run("lipo", binary, "-verify_arch", cpu)


def main():
    values = signing_inputs()
    version = os.environ["RELEASE_VERSION"]
    arch = os.environ["RELEASE_ARCH"]
    actions = evaluate("release", arch)
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise SystemExit("Invalid release version")

    artifacts = Path(os.environ["DOCKPIPE_CI_SCRATCH"]) / "artifacts"
    stem = f"dockpipe-desktop_{version}_darwin_{arch}"
    archive = artifacts / f"dockpipe_{version}_darwin_{arch}.tar.gz"
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory)
        cli = work / "dockpipe"
        app = work / "DockPipe.app"
        output = work / "signed"
        output.mkdir()
        unpack_cli(archive, cli)
        run("ditto", "-x", "-k", artifacts / f"{stem}.zip", work / "desktop")
        (work / "desktop/DockPipe.app").rename(app)
        if app.is_symlink() or not app.is_dir():
            raise SystemExit("Missing regular app bundle")
        run("codesign", "--verify", "--strict", "--deep", app)

        # Cross-sign without executing either candidate on the credentialed host.
        for binary in (cli, app / "Contents/MacOS/DockPipe"):
            verify_architecture(binary, arch)

        with signing_keychain(work, values) as (application, installer, key):
            env = dict(os.environ, DOCKPIPE_MAC_APP_IDENTITY=application,
                       DOCKPIPE_MAC_INSTALLER_IDENTITY=installer, DOCKPIPE_MAC_NOTARY_KEY=str(key))

            def sign_cli():
                sign(cli, application, "--identifier", "com.dockpipe.cli")
                run("codesign", "--verify", "--strict", cli)
                submission = work / "cli.zip"
                run("ditto", "-c", "-k", "--keepParent", cli, submission)
                subprocess.run([sys.executable, "-I", SCRIPTS / "notarize.py", submission, "cli"],
                               env=env, check=True)
                with tarfile.open(output / archive.name, "x:gz") as package:
                    package.add(cli, arcname="dockpipe", recursive=False)

            def package():
                subprocess.run(["bash", SCRIPTS / "package.sh", version, app, output, "--signed-app"],
                               env=env, check=True)

            operations = {"cli": sign_cli, "app": lambda: sign_app(app, application), "package": package}
            for action in actions:
                operations[action]()

        # Check the exact cask ZIP after the keychain has been removed.
        run("ditto", "-x", "-k", output / f"{stem}.zip", work / "cask")
        cask = work / "cask/DockPipe.app"
        run("codesign", "--verify", "--deep", "--strict", cask)
        run("xcrun", "stapler", "validate", cask)
        run("spctl", "--assess", "--type", "execute", cask)

        for name in (archive.name, f"{stem}.zip", f"{stem}.dmg"):
            (output / name).replace(artifacts / name)


if __name__ == "__main__":
    main()
