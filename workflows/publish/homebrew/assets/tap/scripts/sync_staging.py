#!/usr/bin/env python3
"""Prepare or propose a verified staging formula and desktop cask; never execute downloaded code."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import urllib.error
import urllib.request

from staging_formula import ORIGIN, candidate_order, candidate_parts, parse_checksums, render, render_cask


SOURCE = "Dockpipe-Industries/dockpipe"
BASE = "dev"
FORMULA = "Formula/dockpipe-staging.rb"
CASK = "Casks/dockpipe-desktop-staging.rb"


def download(path):
    # Keep HTTP status separate from the body: curl transport failures must not
    # accidentally admit the legacy-pointer fallback.
    url = f"{ORIGIN}/{path}"
    with tempfile.TemporaryDirectory(prefix="dockpipe-homebrew-download-") as temporary:
        body = Path(temporary) / "response"
        command = [
            "curl", "--fail", "--silent", "--show-error", "--retry", "2",
            "--connect-timeout", "15", "--max-time", "60", "--proto", "=https",
            "--output", str(body), "--write-out", "%{http_code}", url,
        ]
        try:
            subprocess.check_output(command)
        except subprocess.CalledProcessError as error:
            if error.returncode == 22 and error.output == b"404":
                raise urllib.error.HTTPError(url, 404, "Not Found", {}, None) from error
            raise
        return body.read_bytes()


def github(path, payload=None, allow_missing=False, method="GET"):
    headers = {"Accept": "application/vnd.github+json", "User-Agent": "dockpipe-homebrew-sync",
               "X-GitHub-Api-Version": "2022-11-28"}
    token = os.environ.get("GH_TOKEN")
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = None if payload is None else json.dumps(payload).encode()
    if payload is not None:
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(f"https://api.github.com/repos/{path}", data=data,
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


def completed_candidate(pointer, catalog, run):
    candidate = pointer["candidate"]
    version, run_id, attempt, short_sha = candidate_parts(candidate)
    manifest = f"packages/candidates/{candidate}/release-manifest.json"
    if pointer.get("channel") != "staging" or pointer.get("version") != version or pointer.get("manifest") != manifest:
        raise ValueError("Staging pointer identity mismatch")
    source_sha = catalog.get("source_sha", "")
    if (catalog.get("schema") != 1 or catalog.get("channel") != "staging"
            or catalog.get("candidate") != candidate or catalog.get("version") != version
            or not re.fullmatch(r"[0-9a-f]{40}", source_sha) or not source_sha.startswith(short_sha)):
        raise ValueError("Staging catalog provenance mismatch")
    validate_run(run, int(run_id), int(attempt), source_sha)
    if run.get("status") == "completed" and run.get("conclusion") == "success":
        return True
    if run.get("status") != "completed":
        return False

    # A publisher-only retry can reuse the release identity allocated earlier.
    run_path = f"{SOURCE}/actions/runs/{run_id}"
    latest = github(run_path)
    latest_attempt = latest.get("run_attempt")
    if not isinstance(latest_attempt, int) or latest_attempt <= int(attempt):
        return False
    validate_run(latest, int(run_id), latest_attempt, source_sha)
    if latest.get("status") != "completed" or latest.get("conclusion") != "success":
        return False

    release = github(f"{SOURCE}/releases/tags/v{candidate}", allow_missing=True)
    if (not release or release.get("tag_name") != f"v{candidate}"
            or release.get("target_commitish") != source_sha
            or release.get("draft") is not False or release.get("prerelease") is not True):
        return False

    original_jobs = github(f"{run_path}/attempts/{attempt}/jobs?per_page=100")["jobs"]
    latest_jobs = github(f"{run_path}/attempts/{latest_attempt}/jobs?per_page=100")["jobs"]
    original_meta = successful_job(original_jobs, "staging-release / meta")
    retained_meta = successful_job(latest_jobs, "staging-release / meta")
    publisher = successful_job(latest_jobs, "staging-release / Publish staging candidate")
    return bool(original_meta and retained_meta and publisher
                and original_meta.get("started_at") and original_meta.get("completed_at")
                and retained_meta.get("started_at") == original_meta["started_at"]
                and retained_meta.get("completed_at") == original_meta["completed_at"])


def validate_run(run, run_id, attempt, source_sha):
    if (run.get("id") != run_id or run.get("run_attempt") != attempt
            or run.get("head_sha") != source_sha or run.get("head_branch") != "staging"
            or run.get("event") != "push" or run.get("path") != ".github/workflows/ci.yml"
            or run.get("repository", {}).get("full_name") != SOURCE):
        raise ValueError("Release does not match the staging CI run")


def successful_job(jobs, name):
    matches = [job for job in jobs if job.get("name") == name]
    if len(matches) == 1 and matches[0].get("conclusion") == "success":
        return matches[0]
    return None


def latest_release():
    try:
        pointer_bytes = download("packages/runtime/latest.json")
    except urllib.error.HTTPError as error:
        if error.code != 404:
            raise
        # Older channels used one pointer for the host release and Marketplace.
        # Only a missing new pointer admits that transition fallback.
        pointer_bytes = download("packages/latest.json")
    pointer = json.loads(pointer_bytes)
    candidate = pointer["candidate"]
    _, run_id, attempt, _ = candidate_parts(candidate)
    # Construct the path from the validated identity, never from an arbitrary pointer URL.
    base = f"packages/candidates/{candidate}"
    catalog_bytes = download(f"{base}/release-manifest.json")
    catalog = json.loads(catalog_bytes)
    run = github(f"{SOURCE}/actions/runs/{run_id}/attempts/{attempt}")
    if not completed_candidate(pointer, catalog, run):
        print("Staging publication has not completed successfully; leaving the tap unchanged.")
        return None
    checksums = parse_checksums(download(f"{base}/SHA256SUMS.txt").decode())
    if checksums.get("release-manifest.json") != hashlib.sha256(catalog_bytes).hexdigest():
        raise ValueError("Release catalog checksum mismatch")
    return candidate, {FORMULA: render(candidate, checksums), CASK: render_cask(candidate, checksums)}


def require_forward_update(current, candidate, formula):
    if current == formula:
        return False
    if current:
        match = re.search(r'^  version "([^"]+)"$', current, re.MULTILINE)
        if not match:
            raise ValueError("Existing formula has no recognized candidate version")
        if candidate_order(candidate) < candidate_order(match[1]):
            raise ValueError("Refusing to roll back the staging formula")
        if candidate_order(candidate) == candidate_order(match[1]) and candidate != match[1]:
            raise ValueError("Conflicting identity for an existing candidate")
    return True


def output(name, value):
    if os.environ.get("GITHUB_OUTPUT"):
        with Path(os.environ["GITHUB_OUTPUT"]).open("a") as stream:
            stream.write(f"{name}={value}\n")


def prepare(directory):
    result = latest_release()
    if result is None:
        output("changed", "false")
        return
    candidate, contents = result
    changed = False
    for name, content in contents.items():
        current_path = Path(name)
        current = current_path.read_text() if current_path.exists() else ""
        changed = require_forward_update(current, candidate, content) or changed
    output("changed", str(changed).lower())
    if not changed:
        print(f"Tap already contains {candidate}.")
        return
    directory.mkdir(parents=True, exist_ok=True)
    for name, content in contents.items():
        (directory / Path(name).name).write_text(content)
    (directory / "candidate.txt").write_text(candidate + "\n")
    print(f"Prepared {candidate} for native Homebrew validation.")


def check_pair(directory, base_sha, head_ref):
    if not re.fullmatch(r"[0-9a-f]{40}", base_sha):
        raise ValueError("Expected an exact pull request base SHA")

    contents = {name: (directory / name).read_text() for name in (FORMULA, CASK)}
    versions = set()
    for content in contents.values():
        matches = re.findall(r'^  version "([^"]+)"$', content, re.MULTILINE)
        if len(matches) != 1:
            raise ValueError("Expected one version per tap file")
        versions.add(matches[0])

    if len(versions) != 1:
        raise ValueError("Formula and cask candidates differ")

    candidate = versions.pop()
    candidate_parts(candidate)
    for name, content in contents.items():
        existing = github(f"{SOURCE}/contents/{name}?ref={base_sha}", allow_missing=True)
        if existing is not None:
            current = base64.b64decode(existing["content"]).decode()
            require_forward_update(current, candidate, content)

    if head_ref.startswith("homebrew/"):
        if head_ref != f"homebrew/{candidate}" or latest_release() != (candidate, contents):
            raise ValueError("Proposal no longer matches the current verified release")


def propose(directory):
    if os.environ.get("GITHUB_REPOSITORY") != SOURCE or os.environ.get("GITHUB_REF") != "refs/heads/master":
        raise ValueError("Proposals require Dockpipe's trusted master branch")

    candidate = (directory / "candidate.txt").read_text().strip()
    latest = latest_release()
    if latest is None or latest[0] != candidate:
        print("Candidate superseded or unavailable. Skipping proposal.")
        return

    contents = latest[1]
    for name, content in contents.items():
        if (directory / Path(name).name).read_text() != content:
            raise ValueError("Tested tap content differs from the current release metadata")

    base_ref = github(f"{SOURCE}/git/ref/heads/{BASE}")
    base = github(f"{SOURCE}/git/commits/{base_ref['object']['sha']}")
    entries = []
    for name, content in contents.items():
        existing = github(f"{SOURCE}/contents/{name}?ref={base['sha']}")
        current = base64.b64decode(existing["content"]).decode()
        if require_forward_update(current, candidate, content):
            entries.append({"path": name, "mode": "100644", "type": "blob", "content": content})

    if not entries:
        print(f"{BASE} already contains {candidate}.")
        return

    tree = github(f"{SOURCE}/git/trees", {
        "base_tree": base["tree"]["sha"],
        "tree": entries,
    }, method="POST")

    # A retry can reuse only the exact expected tree on the same dev parent.
    branch = f"homebrew/{candidate}"
    reference = github(f"{SOURCE}/git/ref/heads/{branch}", allow_missing=True)
    if reference:
        head = reference["object"]["sha"]
        existing = github(f"{SOURCE}/git/commits/{head}")
        parents = [parent["sha"] for parent in existing["parents"]]
        if parents != [base["sha"]] or existing["tree"]["sha"] != tree["sha"]:
            raise ValueError("Existing proposal requires manual review")
    else:
        commit = github(f"{SOURCE}/git/commits", {
            "message": f"Update Dockpipe Homebrew staging to {candidate}",
            "tree": tree["sha"],
            "parents": [base["sha"]],
        }, method="POST")
        head = commit["sha"]
        github(f"{SOURCE}/git/refs", {"ref": f"refs/heads/{branch}", "sha": head}, method="POST")

    for name, content in contents.items():
        verified = github(f"{SOURCE}/contents/{name}?ref={head}")
        if base64.b64decode(verified["content"]).decode() != content:
            raise ValueError("Proposal differs from the tested content")

    if github(f"{SOURCE}/git/ref/heads/{branch}")["object"]["sha"] != head:
        raise ValueError("Proposal branch moved during verification")

    review = f"https://github.com/{SOURCE}/compare/{BASE}...{branch}?expand=1"
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
        summary.write(f"[Review {candidate} against {BASE}]({review}) at `{head}`\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("prepare", "propose", "check"))
    parser.add_argument("--output", type=Path, default=Path("prepared"))
    arguments = parser.parse_args()

    if arguments.command == "check":
        check_pair(Path.cwd(), os.environ["TAP_BASE_SHA"], os.environ["TAP_HEAD_REF"])
    elif arguments.command == "prepare":
        prepare(arguments.output)
    else:
        propose(arguments.output)
