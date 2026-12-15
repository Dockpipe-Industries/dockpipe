"""Generate a Homebrew pair from the immutable files of one published release."""
import hashlib
import json
import re
from dataclasses import dataclass
from pathlib import Path


STAGING = re.compile(r"([0-9]+\.[0-9]+\.[0-9]+)-staging\.([1-9][0-9]*)\.([1-9][0-9]*)\.([a-f0-9]{12})")
STABLE = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+")


def parse_checksums(text):
    checksums = {}
    for line in text.splitlines():
        match = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9_.-]+)", line)
        if not match or match[2] in checksums:
            raise ValueError("Invalid or duplicate release checksum")
        checksums[match[2]] = match[1]
    return checksums


@dataclass(frozen=True)
class Release:
    channel: str
    identity: str

    def __post_init__(self):
        pattern = {"stable": STABLE, "staging": STAGING}.get(self.channel)
        if not pattern or not pattern.fullmatch(self.identity):
            raise ValueError("Invalid Homebrew channel or version")

    @property
    def version(self):
        return self.identity.split("-")[0]

    @property
    def suffix(self):
        return "-staging" if self.channel == "staging" else ""

    @property
    def order(self):
        version = tuple(map(int, self.version.split(".")))
        if self.channel == "stable":
            return version
        match = STAGING.fullmatch(self.identity)
        return (*version, int(match[2]), int(match[3]))

    @property
    def directory(self):
        folder = "candidates" if self.channel == "staging" else "releases"
        return f"packages/{folder}/{self.identity}"

    def verify(self, pointer, manifest, sums, release, source):
        if (pointer.get("artifact_class") != "runtime"
                or pointer.get("manifest") != f"{self.directory}/release-manifest.json"):
            raise ValueError("Runtime pointer moved or is invalid")

        catalog = json.loads(manifest)
        if (catalog.get("schema") != 1 or catalog.get("artifact_class") != "runtime"
                or catalog.get("source_sha") != source or not re.fullmatch("[0-9a-f]{40}", source)):
            raise ValueError("Invalid release catalog provenance")

        staging = self.channel == "staging"
        if staging and not self.identity.endswith("." + source[:12]):
            raise ValueError("Candidate does not match the release commit")

        for metadata in (pointer, catalog):
            if (metadata.get("version") != self.version
                    or metadata.get("channel", "stable") != self.channel
                    or metadata.get("candidate") != (self.identity if staging else None)):
                raise ValueError("Wrong channel or version")

        if (release["tag_name"] != "v" + self.identity or release["draft"]
                or release["prerelease"] != staging or release["target_commitish"] != source):
            raise ValueError("GitHub release does not match publication")

        checksums = parse_checksums(sums.decode())
        if checksums.get("release-manifest.json") != hashlib.sha256(manifest).hexdigest():
            raise ValueError("Invalid release catalog checksum")

        assets = {asset["name"]: asset.get("digest") for asset in release["assets"]}
        for name, payload in (("SHA256SUMS.txt", sums), ("release-manifest.json", manifest)):
            if assets.get(name) != "sha256:" + hashlib.sha256(payload).hexdigest():
                raise ValueError(f"GitHub digest mismatch for {name}")

        for arch in ("arm64", "amd64"):
            for filename in self.filenames(arch):
                if filename not in checksums or assets.get(filename) != "sha256:" + checksums[filename]:
                    raise ValueError(f"Unverified release asset {filename}")
        return checksums

    def filenames(self, arch):
        return (
            f"dockpipe_{self.version}_darwin_{arch}.tar.gz",
            f"dockpipe-desktop_{self.version}_darwin_{arch}.zip",
        )

    def render(self, checksums, native_upgrade=False):
        paths = (f"Formula/dockpipe{self.suffix}.rb", f"Casks/dockpipe-desktop{self.suffix}.rb")
        contents = {}
        for index, kind in enumerate(("formula", "cask")):
            blocks = []
            for arch, condition in (("arm64", "on_arm"), ("amd64", "on_intel")):
                name = self.filenames(arch)[index]
                checksum = checksums.get(name, "")
                if not re.fullmatch("[0-9a-f]{64}", checksum):
                    raise ValueError(f"Missing or invalid checksum for {name}")
                url = f"{origin(self.channel)}/{self.directory}/{name}"
                blocks.append(f'  {condition} do\n    url "{url}"\n    sha256 "{checksum}"\n  end')

            template = Path(__file__).with_name(f"{kind}.rb.template").read_text()
            values = {
                "NATIVE_UPGRADE": (
                    '\n  postflight_steps do\n'
                    '    run "DockPipe.app/Contents/MacOS/DockPipe", args: ["--reconcile-native-workers"], base: :appdir\n'
                    '  end\n' if native_upgrade else ""
                ),
                "CLASS": "DockpipeStaging" if self.suffix else "Dockpipe",
                "VERSION": self.identity,
                "LABEL": " (staging)" if self.suffix else "",
                "SUFFIX": self.suffix,
                "PLATFORMS": "\n\n".join(blocks),
            }
            for key, value in values.items():
                template = template.replace(f"@{key}@", value)
            contents[paths[index]] = template
        return contents


def origin(channel):
    return {"stable": "https://packages.dockpipe.com", "staging": "https://packages.staging.dockpipe.com"}[channel]
