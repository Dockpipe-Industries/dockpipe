"""Publish only a verified, native-tested release to the built-in tap."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import urllib.error
import urllib.request

from tap_release import Release, origin


SOURCE = "Dockpipe-Industries/dockpipe"
BRANCH = "homebrew-tap"


def download(channel, path):
    url = f"{origin(channel)}/{path}"
    return subprocess.check_output([
        "curl", "--fail", "--silent", "--show-error", "--retry", "2",
        "--connect-timeout", "15", "--max-time", "60", "--proto", "=https", url,
    ])


def github(path, payload=None, allow_missing=False, method="GET"):
    headers = {"Accept": "application/vnd.github+json", "User-Agent": "dockpipe-homebrew-sync",
               "X-GitHub-Api-Version": "2022-11-28"}
    token = os.environ.get("GH_TOKEN")
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = None if payload is None else json.dumps(payload).encode()
    if payload is not None:
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(f"https://api.github.com/repos/{SOURCE}/{path}", data=data,
                                     headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            if response.status == 204:
                return {}
            return json.load(response)
    except urllib.error.HTTPError as error:
        if allow_missing and error.code == 404:
            return None
        raise


def generate(channel, identity, source):
    pointer = json.loads(download(channel, "packages/runtime/latest.json"))
    if not identity:
        # PR qualification uses the current public staging release, without write access.
        if channel != "staging" or source:
            raise ValueError("Missing release identity")
        identity = pointer["candidate"]

    release = Release(channel, identity)
    metadata = github(f"releases/tags/v{identity}")
    manifest = download(channel, f"{release.directory}/release-manifest.json")
    sums = download(channel, f"{release.directory}/SHA256SUMS.txt")
    checksums = release.verify(pointer, manifest, sums, metadata, source or metadata["target_commitish"])
    # Qualification can still target an older public release without the
    # headless entrypoint. Never launch its normal desktop as a postflight.
    workers = json.loads(manifest).get("native_workers")
    if workers is not None:
        for arch in ("amd64", "arm64"):
            archive = release.filenames(arch)[1]
            record = workers.get(f"darwin-{arch}", {})
            if (record.get("archive") != archive or record.get("archive_sha256") != checksums[archive]
                    or not all(re.fullmatch("[a-f0-9]{64}", record.get(field, ""))
                               for field in ("host_sha256", "cli_sha256"))):
                raise ValueError("Native worker metadata differs from the verified desktop release")
    return release, release.render(checksums, native_upgrade=workers is not None)


def current_file(path, head):
    result = github(f"contents/{path}?ref={head}", allow_missing=True)
    if result is None:
        return None
    if result["type"] != "file" or result["encoding"] != "base64":
        raise ValueError(f"Unexpected tap entry {path}")
    return base64.b64decode(result["content"]).decode()


def publish(release, contents):
    ref = f"heads/{BRANCH}"
    current = github(f"git/ref/{ref}", allow_missing=True)
    tree_request = {"tree": []}
    parents = []
    head = None
    if current:
        head = current["object"]["sha"]
        parents.append(head)
        tree_request["base_tree"] = github(f"git/commits/{head}")["tree"]["sha"]

    for path, content in contents.items():
        previous = current_file(path, head) if head else None
        if previous == content:
            continue
        if previous is not None:
            match = re.search(r'^  version "([^"]+)"$', previous, re.MULTILINE)
            if not match or Release(release.channel, match[1]).order >= release.order:
                raise ValueError(f"Refusing to replace an equal or newer release in {path}")
        tree_request["tree"].append({"path": path, "mode": "100644", "type": "blob", "content": content})

    if not tree_request["tree"]:
        print(f"Tap already contains {release.identity}")
        return

    tree = github("git/trees", tree_request, method="POST")
    commit = github("git/commits", {
        "message": f"Publish Dockpipe Homebrew {release.identity}",
        "tree": tree["sha"],
        "parents": parents,
    }, method="POST")
    sha = commit["sha"]
    if current:
        github(f"git/refs/{ref}", {"sha": sha, "force": False}, method="PATCH")
    else:
        github("git/refs", {"ref": f"refs/{ref}", "sha": sha}, method="POST")

    if github(f"git/ref/{ref}")["object"]["sha"] != sha:
        raise ValueError("Tap moved during publication")
    for path, content in contents.items():
        if current_file(path, sha) != content:
            raise ValueError(f"Published bytes differ for {path}")
    print(f"Published {release.identity} at {sha}")


def run(command, directory):
    channel = os.environ.get("TAP_CHANNEL", "staging")
    identity = os.environ.get("TAP_IDENTITY", "")
    source = os.environ.get("TAP_SOURCE", "")
    if command == "publish":
        allowed = {
            "staging": ("refs/heads/staging", ("push",)),
            "stable": ("refs/heads/master", ("push", "workflow_dispatch")),
        }
        ref, events = allowed[channel]
        if (os.environ.get("GITHUB_REPOSITORY") != SOURCE or os.environ.get("GITHUB_REF") != ref
                or os.environ.get("GITHUB_EVENT_NAME") not in events
                or not identity or not source or source != os.environ.get("GITHUB_SHA")):
            raise ValueError("Publication requires the original trusted release")

    release, contents = generate(channel, identity, source)
    if command == "prepare":
        for name, content in contents.items():
            target = directory / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(content)
        print(f"Prepared {release.identity}")
        return

    for name, content in contents.items():
        if (directory / name).read_bytes() != content.encode():
            raise ValueError(f"Tested artifact differs for {name}")
    publish(release, contents)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("prepare", "publish"))
    parser.add_argument("--output", type=Path, default=Path("prepared"))
    args = parser.parse_args()
    run(args.command, args.output)
