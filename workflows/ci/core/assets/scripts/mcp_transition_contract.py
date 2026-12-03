#!/usr/bin/env python3
"""Run the DockPipe wire contract through the PipeServe migration host."""

import argparse
import base64
import contextlib
import hashlib
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import secrets
import select
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.parse

from mcp_contract import ContractFailure, PIPESERVE_RESPONSE_BYTES, ServiceClient, require

WIRE_FIXTURE = Path(__file__).with_name("mcp_contract.py")
CAPABILITIES = [
    "activity.read", "scope.read", "sessions.read", "workspaces.read", "catalog", "workflows.read", "workflows.run",
    "packages.read", "packages.catalog", "packages.install", "packages.remove", "packages.clone", "dependencies.review",
    "files.read", "files.write", "git.read", "git.write", "git.publish",
    "environments", "environments.write", "environments.apply", "environments.access.preview", "system",
    "containers.read", "containers.control", "remote", "desktop", "terminal",
    "browser", "mcp.admin.read",
]


def openssl(root, *args):
    return subprocess.run(
        ["openssl", *args], cwd=root, check=True, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, timeout=10,
    ).stdout


def create_certificates(root):
    openssl(
        root, "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
        "-subj", "/CN=DockPipeFixture", "-keyout", "ca.key", "-out", "ca.crt",
    )
    for name, extensions in (
        ("server", "subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n"),
        ("client", "extendedKeyUsage=clientAuth\n"),
    ):
        (root / f"{name}.ext").write_text(extensions, encoding="utf-8")
        openssl(
            root, "req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}",
            "-keyout", f"{name}.key", "-out", f"{name}.csr",
        )
        openssl(
            root, "x509", "-req", "-days", "1", "-in", f"{name}.csr",
            "-CA", "ca.crt", "-CAkey", "ca.key", "-CAcreateserial",
            "-extfile", f"{name}.ext", "-out", f"{name}.crt",
        )
    certificate = openssl(root, "x509", "-in", "client.crt", "-outform", "DER")
    return hashlib.sha256(certificate).hexdigest()


@contextlib.contextmanager
def listener(root, env, name, args, scheme):
    diagnostics = root / f"{name}.stderr"
    with diagnostics.open("w+", encoding="utf-8") as log:
        process = subprocess.Popen(
            args, cwd=root, env=env, stdout=subprocess.PIPE, stderr=log, text=True,
        )
        try:
            ready, _, _ = select.select([process.stdout], [], [], 12)
            address = process.stdout.readline().strip() if ready else ""
            url = urllib.parse.urlsplit(address)
            if url.scheme != scheme or url.hostname != "127.0.0.1" or not url.port:
                log.seek(0)
                raise RuntimeError(f"{name} did not start a loopback listener\n{log.read()}")
            yield address, url.port
        finally:
            if process.poll() is None:
                process.terminate()
            try:
                process.wait(timeout=8)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)
            process.stdout.close()


def verify_certificate_required(port, ca):
    client = http.client.HTTPSConnection(
        "127.0.0.1", port, context=ssl.create_default_context(cafile=ca), timeout=5,
    )
    try:
        client.request("GET", "/api/v1/capabilities")
        response = client.getresponse()
        raise RuntimeError(f"client without a certificate got HTTP {response.status}")
    except (ssl.SSLError, ConnectionError):
        pass
    finally:
        client.close()


def verify_registered_capability(origin, root, env, remote_enabled):
    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, True)
    client.connect()
    if remote_enabled:
        for tool, required in (("dockpipe.remote.app.list", {"target"}),
                               ("dockpipe.remote.app.start", {"target", "profile", "job_id"}),
                               ("dockpipe.remote.app.browser", {"target", "profile"}),
                               ("dockpipe.remote.app.desktop", {"target", "profile"})):
            descriptor, _ = client.request("GET", f"/api/v1/capabilities/{tool}", "REST paired app capability schema")
            require(descriptor["name"] == tool and set(descriptor["input_schema"]["required"]) == required,
                    f"PipeServe changed the public schema for {tool}")
    path = "/api/v1/capabilities/dockpipe.files.read"
    descriptor, _ = client.request("GET", path, "REST enabled file capability")
    require(descriptor["name"] == "dockpipe.files.read" and descriptor["input_schema"], "enabled capability lost its schema")
    arguments = {"action": "read", "path": "adapter-fixture.txt"}
    mcp = client.tool("dockpipe.files.read", arguments)["result"]
    rest, _ = client.request("POST", path, "REST adapter fixture read", arguments)
    require(mcp == rest and base64.b64decode(rest["content"], validate=True) == b"registry adapter fixture\n",
            "the registry-based MCP adapter changed the scoped file read")
    search = {"action": "find", "path": arguments["path"], "revision": rest["revision"],
              "search": {"query": "ADAPTER"}}
    mcp_matches = client.tool("dockpipe.files.read", search)["result"]
    rest_matches, _ = client.request("POST", path, "REST adapter literal file search", search)
    require(mcp_matches == rest_matches and rest_matches["matches"] == [{"offset": 9, "length": 7}]
            and rest_matches["range"]["done"] and "content" not in rest_matches,
            "the adapter changed the literal match or returned unintended file bytes")
    provider_root = root / "global" / "packages" / "resolvers" / "fixture.provider"
    provider_root.mkdir(parents=True)
    (provider_root / "profile").write_text(
        "DOCKPIPE_DEPENDENCY_LIFECYCLE_PROTOCOL=dockpipe.dependency.inventory/v1\n"
        "DOCKPIPE_DEPENDENCY_LIFECYCLE_WORKFLOW=inspect.yml\n", encoding="utf-8",
    )
    (provider_root / "package.yml").write_text(
        "schema: 1\nkind: resolver\nname: fixture.provider\nversion: 1.0.0\n", encoding="utf-8",
    )
    (provider_root / "inspect.yml").write_text("name: inventory-fixture\n", encoding="utf-8")
    provider_request = {"resolver": "fixture.provider"}
    provider = client.tool("dockpipe.dependency.provider.inspect", provider_request)["result"]
    rest_provider, _ = client.request("POST", "/api/v1/capabilities/dockpipe.dependency.provider.inspect",
                                      "REST dependency provider identity", provider_request)
    require(provider == rest_provider == {"id": "fixture.provider", "version": "1.0.0"},
            "PipeServe changed the native inventory provider identity")
    dependency_request = {"inventory": {
        "schema": "dockpipe.dependency.inventory/v1",
        "provider": {"id": "fixture", "version": "1.0.0"},
        "machine": "local", "observed_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "observations": [{
            "id": "tool", "dependency": "tool", "location": "/fixture/tool", "method": "fixture",
            "installed_version": "1.0.0", "active_version": "1.0.0", "active_state": "running",
            "assessment": {"status": "affected", "advisory_url": "https://example.invalid/advisory",
                           "fixed_version": "2.0.0", "reason": ""},
        }],
        "gaps": [],
    }}
    assessment = client.tool("dockpipe.dependency.assess", dependency_request)["result"]
    rest_assessment, _ = client.request("POST", "/api/v1/capabilities/dockpipe.dependency.assess",
                                        "REST dependency assessment", dependency_request)
    require(assessment == rest_assessment and assessment["affected"] == 1,
            "PipeServe changed dependency assessment")
    plan_request = dict(dependency_request, pin="1.0.0")
    plan = client.tool("dockpipe.dependency.plan", plan_request)["result"]
    rest_plan, _ = client.request("POST", "/api/v1/capabilities/dockpipe.dependency.plan",
                                  "REST dependency dry-run plan", plan_request)
    require(plan == rest_plan and plan["dry_run"] and not plan["executable"]
            and plan["steps"][0]["decision"] == "pin-conflict",
            "PipeServe changed dependency review decisions or authority")
    page = client.tool("dockpipe.system.processes.list", {"limit": 1})["result"]
    require(page["processes"], "the serving host process page is empty")
    identity = {name: page["processes"][0][name] for name in ("pid", "start_token")}
    process, _ = client.request("POST", "/api/v1/capabilities/dockpipe.system.processes.inspect",
                                "REST process identity", identity)
    require(all(process[name] == value for name, value in identity.items()),
            "REST did not find the process identity from MCP")
    activity = client.tool("dockpipe.activity.list", {})["result"]
    rest_activity, _ = client.request("POST", "/api/v1/capabilities/dockpipe.activity.list", "REST Activity page", {})
    require(activity == rest_activity, "MCP and REST disagreed on the Activity page")
    sessions = client.tool("dockpipe.session.list", {})["result"]
    require(sessions == {"sessions": []}, "the empty scoped session inventory changed through the REST adapter")
    policy_file = root / "workspace" / "access-matrix-fixture.yaml"
    client_key = base64.urlsafe_b64encode(bytes(32)).decode().rstrip("=")
    token_hash = "c" * 64
    policy = f"""# operator review
schema: dockpipe.environment/v1
kind: access-policy
name: fixture
access:
  - source: {{node: workstation, fingerprint: {"a" * 64}}}
    destination: {{node: windows, fingerprint: {"b" * 64}}}
    client_key: {client_key}
    client_token_hash: {token_hash}
    grants:
      - feature: files.read
        roots: [documents]
"""
    policy_file.write_text(policy, encoding="utf-8")
    reference = {"path": policy_file.name}
    matrix = client.tool("dockpipe.environment.access.inspect", reference)["result"]
    require(matrix["sha256"] == hashlib.sha256(policy.encode()).hexdigest() and token_hash not in json.dumps(matrix),
            "Access Matrix inspection changed the digest or exposed credential material")
    edit = {"reference": reference, "sha256": matrix["sha256"],
            "edits": [{"index": 0, "grants": [{"feature": "files.read", "roots": ["new-root"]}]}]}
    tool = "dockpipe.environment.access.preview"
    preview = client.tool(tool, edit)["result"]
    rest_preview, _ = client.request("POST", f"/api/v1/capabilities/{tool}", "REST Access Matrix preview", edit)
    require(preview == rest_preview and preview["proposed"]["sha256"] != matrix["sha256"]
            and preview["proposed"]["rules"][0]["grants"] == edit["edits"][0]["grants"]
            and policy_file.read_text(encoding="utf-8") == policy,
            "Access Matrix preview changed across the native adapter or wrote the source file")

    fixture = root / "workspace" / "paged-binary"
    original = bytes(range(256)) * 400
    fixture.write_bytes(original)
    stat = client.tool("dockpipe.files.read", {"action": "stat", "path": fixture.name})["result"]
    require(stat["metadata"]["size"] == len(original) and stat["revision"] == hashlib.sha256(original).hexdigest(),
            "MCP file metadata did not describe the large binary fixture")

    result = bytearray()
    while len(result) < len(original):
        offset = len(result)
        arguments = {"action": "read-chunk", "path": fixture.name, "revision": stat["revision"], "offset": offset}
        if offset == 0:
            part = client.tool("dockpipe.files.read", arguments)["result"]
        else:
            part, _ = client.request("POST", path, "REST workspace file chunk", arguments)
        data = base64.b64decode(part["content"], validate=True)
        require(part["revision"] == stat["revision"] and part["range"]["offset"] == offset
                and part["range"]["next_offset"] == offset + len(data) and 0 < len(data) <= 16 << 10,
                "file chunk changed its revision or bounds")
        result.extend(data)
    require(result == original and part["range"]["done"], "paged read changed the original workspace file bytes")
    replacement = b"\x00DockPipe\xff"
    patch = {"action": "patch", "path": fixture.name, "revision": stat["revision"],
             "patches": [{"offset": 70000, "delete": 3, "content": base64.b64encode(replacement).decode()}]}
    edited = client.tool("dockpipe.files.write", patch)["result"]
    updated = original[:70000] + replacement + original[70003:]
    require(edited["revision"] == hashlib.sha256(updated).hexdigest() and fixture.read_bytes() == updated,
            "the MCP file patch changed unrelated bytes")
    client.request("POST", path, "REST stale file revision", arguments, expected_status=409)
    client.request("POST", "/api/v1/capabilities/dockpipe.files.write",
                   "REST stale file patch", patch, expected_status=409)

    media, _ = client.request("GET", "/api/v1/capabilities/dockpipe.browser.action", "REST image capability")
    require(media.get("mcp_image_field") == "image", "browser image projection was not advertised")
    client.request("GET", "/api/v1/capabilities/dockpipe.not.enabled", "REST disabled capability", expected_status=404)


def verify_git_conflict_review(origin, root, env):
    workspace = root / "workspace"

    def git(*arguments, expected=0):
        command_env = dict(env, GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        result = subprocess.run(["git", *arguments], cwd=workspace, env=command_env,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=5)
        require(result.returncode == expected, f"Git fixture failed for {arguments}: {result.stdout!r}")
        return result.stdout.decode().strip()

    git("init", "--initial-branch=main")
    git("config", "user.name", "DockPipe Git Fixture")
    git("config", "user.email", "fixture@example.invalid")
    git("config", "commit.gpgsign", "false")
    path = "git-conflict-fixture.txt"

    def commit(value):
        (workspace / path).write_text(value + "\n", encoding="utf-8")
        git("add", "--", path)
        git("commit", "-m", value)
        return git("rev-parse", "HEAD")

    commit("base")
    git("switch", "-c", "source")
    incoming = commit("source")
    git("switch", "main")
    initial = commit("destination")
    git("cherry-pick", incoming, expected=1)

    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, True)
    client.connect()
    read_tool = "dockpipe.git.read"
    review, _ = client.request("POST", f"/api/v1/capabilities/{read_tool}", "REST pending Git operation", {"action": "status"})
    require(review["operation"]["current"] == incoming and review["operation"]["conflicts"] == [path],
            "the REST Git review lost the active conflict")
    request = {"action": "compare", "comparison": "combined", "paths": [path], "snapshot": review["snapshot"]}
    compared = client.tool(read_tool, request)["result"]
    require(compared["snapshot"] == review["snapshot"] and compared["review"]["conflict"]
            and compared["review"]["path"] == path, "MCP did not retain the conflict from the REST Git review")

    write_tool = "dockpipe.git.write"
    stale_request = {"action": "operation-abort", "confirm": True, "snapshot": "stale-review"}
    rejected, _ = client.call("tools/call", {"name": write_tool, "arguments": stale_request}, "MCP stale Git review")
    require(rejected.get("isError") and "the project changed since review; refresh before continuing" in json.dumps(rejected),
            "MCP did not explain how to recover from a stale Git review")
    client.request("POST", f"/api/v1/capabilities/{write_tool}", "REST stale Git review", stale_request, expected_status=422)
    aborted = client.tool(write_tool, {"action": "operation-abort", "confirm": True, "snapshot": compared["snapshot"]})["result"]
    require(aborted["head"] == initial and "operation" not in aborted and git("show", f"HEAD:{path}") == "destination",
            "MCP did not restore the original Git state after abort")


class BrowserFixturePage(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/dense":
            body = b"""<!doctype html><title>DockPipe media fixture</title>
                <canvas width="620" height="440"></canvas>
                <script>
                    const canvas = document.querySelector("canvas");
                    const context = canvas.getContext("2d");
                    const pixels = context.createImageData(canvas.width, canvas.height);
                    let sample = 7347;
                    for (let index = 0; index < pixels.data.length; ++index) {
                        sample ^= sample << 13;
                        sample ^= sample >>> 17;
                        sample ^= sample << 5;
                        pixels.data[index] = index % 4 === 3 ? 255 : sample & 255;
                    }
                    context.putImageData(pixels, 0, 0);
                </script>"""
        else:
            body = b"""<!doctype html><title>DockPipe fixture</title>
                <button style="margin-top:960px" onclick="this.textContent = 'Fixture activated'">Fixture control</button>"""
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_args):
        pass


@contextlib.contextmanager
def browser_fixture_page():
    with ThreadingHTTPServer(("127.0.0.1", 0), BrowserFixturePage) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"127.0.0.1:{server.server_port}"
        finally:
            server.shutdown()
            thread.join()


def browser_control(client, session_id, name):
    arguments = {"id": session_id, "command": {"kind": "snapshot-controls"}}
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        view = client.tool("dockpipe.browser.action", arguments)["result"]
        snapshot = view.get("snapshot", {})
        for element in snapshot.get("elements", []):
            if element["role"] == "button" and element.get("name") == name and element.get("ref"):
                return snapshot["id"], element["ref"]
        time.sleep(0.05)
    raise ContractFailure(f"the browser snapshot did not contain {name!r}")


def verify_browser(origin, backend_origin, page, root, env, full_media):
    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, not full_media)
    client.connect()
    catalog = client.tool("dockpipe.browser.catalog", {})["result"]
    require(len(catalog) == 1, "the embedded browser did not advertise its fixture grant")
    browser = client.tool("dockpipe.browser.open", catalog[0]["target"])["result"]
    try:
        arguments = {"id": browser["id"], "command": {"kind": "viewport-resize", "width": 640, "height": 480}}
        resized = client.tool("dockpipe.browser.action", arguments)["result"]
        arguments["command"] = {"kind": "viewport"}
        observed, _ = client.request("POST", "/api/v1/capabilities/dockpipe.browser.action", "REST browser viewport", arguments)
        require(resized == observed and observed["viewport"] == {"width": 640, "height": 480},
                "MCP and REST disagreed on the real browser viewport")

        arguments["command"] = {"kind": "navigation-go", "address": f"http://{page}/no-capture"}
        navigated = client.tool("dockpipe.browser.action", arguments)["result"]
        require(navigated.get("ready") and navigated.get("navigation_start") == {"requested_address": f"http://{page}/no-capture"}
                and "image" not in navigated, "navigation-go did not return the accepted address without capturing an image")
        arguments["command"] = {"kind": "navigate", "address": f"http://{page}"}
        captured, _ = client.call("tools/call", {"name": "dockpipe.browser.action", "arguments": arguments})
        require(not captured.get("isError"), "the fixture browser returned a tool error")
        frame = next((item for item in captured["content"] if item["type"] == "image"), None)
        require(frame and frame["mimeType"] == "image/png" and base64.b64decode(frame["data"], validate=True)[:4] == b"\x89PNG",
                "the browser did not return a PNG through the public MCP listener")
        require("image" not in captured["structuredContent"]["result"], "MCP duplicated the PNG in browser metadata")
        second = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, not full_media)
        second.connect()
        active = second.tool("dockpipe.browser.sessions", {})["result"]
        restored, _ = second.request("POST", "/api/v1/capabilities/dockpipe.browser.sessions", "REST active browser sessions", {})
        require(active == restored and len(active) == 1 and active[0]["id"] == browser["id"]
                and active[0]["target"] == catalog[0]["target"] and active[0]["expires_at"],
                "the new client could not discover the exact live browser")
        browser_control(second, browser["id"], "Fixture control")
        filter_request = {"id": browser["id"], "command": {"kind": "snapshot-controls",
                          "snapshot_filter": {"role": "button", "name_contains": "FIXTURE CONTROL", "limit": 1}}}
        filtered = second.tool("dockpipe.browser.action", filter_request)["result"]["snapshot"]
        rest_view, _ = client.request("POST", "/api/v1/capabilities/dockpipe.browser.action",
                                      "REST filtered accessibility snapshot", filter_request)
        rest_snapshot = rest_view["snapshot"]
        require(len(filtered["elements"]) == 1 and filtered["elements"][0]["name"] == "Fixture control"
                and rest_snapshot["elements"] == filtered["elements"] and rest_snapshot["id"] != filtered["id"],
                "PipeServe MCP and REST disagreed on the filtered snapshot")
        snapshot_id, element = rest_snapshot["id"], rest_snapshot["elements"][0]["ref"]
        click = {"kind": "element-click", "snapshot_id": snapshot_id, "element_ref": element}
        result = second.tool("dockpipe.browser.action", {"id": browser["id"], "command": click})["result"]
        require(result.get("ready"), "the second MCP client could not activate the browser control")
        browser_control(client, browser["id"], "Fixture activated")
        find_request = {"id": browser["id"], "command": {"kind": "find", "find": {"text": "Fixture activated"}}}
        match = second.tool("dockpipe.browser.action", find_request)["result"]
        require(match.get("find") == {"matched": True} and "image" not in match,
                "the PipeServe browser did not find text after reconnect")
        stop_request = {"id": browser["id"], "command": {"kind": "navigation-stop"}}
        stopped = second.tool("dockpipe.browser.action", stop_request)["result"]
        rest_stopped, _ = client.request("POST", "/api/v1/capabilities/dockpipe.browser.action",
                                         "REST stop loading", stop_request)
        require(stopped == rest_stopped and stopped["navigation"]["address"] == f"http://{page}/"
                and "image" not in stopped, "MCP and REST disagreed on the active tab after stopping its load")
        baseline = ServiceClient(backend_origin, env["DOCKPIPE_MCP_TOKEN"], None, {}, False)
        expected, png = baseline_large_browser_capture(baseline, page, browser["id"])
        verify_browser_screenshot_chunks(client, second, browser["id"], expected, png)
        if full_media:
            verify_full_browser_media(client, browser["id"], expected, png)
    finally:
        client.tool("dockpipe.browser.close", browser)
    require(client.tool("dockpipe.browser.sessions", {})["result"] == [], "closed browser remained discoverable")
    print("Chromium viewport parity, MCP PNG framing, and cross-client semantic action passed", file=sys.stderr)


def baseline_large_browser_capture(baseline, page, session_id):
    path = "/api/v1/capabilities/dockpipe.browser.action"
    arguments = {"id": session_id, "command": {"kind": "navigate", "address": f"http://{page}/dense"}}
    baseline.request("POST", path, "Loopback navigation to dense media fixture", arguments)
    arguments["command"] = {"kind": "capture"}
    expected, _ = baseline.request("POST", path, "Loopback full browser capture", arguments)
    png = base64.b64decode(expected["image"], validate=True)
    baseline_size = baseline.measurements["Loopback full browser capture"]["response_body_bytes"]
    require(baseline_size > PIPESERVE_RESPONSE_BYTES,
            f"the loopback full browser capture was only {baseline_size} bytes")
    print(f"Loopback capture is {len(png)} PNG bytes in {baseline_size} REST bytes", file=sys.stderr)

    return expected, png


def verify_browser_screenshot_chunks(first, second, session_id, expected, png):
    arguments = {"id": session_id, "command": {"kind": "capture-export"}}
    capture = first.tool("dockpipe.browser.action", arguments)["result"]
    metadata = capture["screenshot"]
    require("image" not in capture and metadata["size"] == len(png) and metadata["width"] == expected["width"]
            and metadata["height"] == expected["height"], "screenshot manifest changed the full PNG")
    require(metadata["sha256"] == hashlib.sha256(png).hexdigest(), "screenshot manifest changed the PNG digest")

    received = bytearray()
    while len(received) < metadata["size"]:
        offset = len(received)
        arguments["command"] = {"kind": "capture-read", "read_screenshot": {"sha256": metadata["sha256"], "offset": offset}}
        if not received:
            result = second.tool("dockpipe.browser.action", arguments)["result"]
        else:
            result, _ = second.request("POST", "/api/v1/capabilities/dockpipe.browser.action", "REST screenshot page", arguments)
        chunk = result["screenshot_chunk"]
        require(chunk["offset"] == offset and all(chunk[key] == value for key, value in metadata.items()),
                "screenshot page changed identity during readback")
        data = base64.b64decode(chunk["data"], validate=True)
        require(len(data) == min(16 << 10, metadata["size"] - offset), "screenshot page returned the wrong size")
        received.extend(data)
    require(received == png, "paged screenshot changed the original PNG bytes")
    print(f"Reconstructed all {len(received)} PNG bytes across MCP and REST over mTLS", file=sys.stderr)


def verify_full_browser_media(candidate, session_id, expected, png):
    path = "/api/v1/capabilities/dockpipe.browser.action"
    arguments = {"id": session_id, "command": {"kind": "capture"}}
    failures = []
    try:
        rest, _ = candidate.request("POST", path, "mTLS REST full browser capture", arguments)
        require(rest == expected, "the mTLS REST capture changed the PNG or its metadata")
    except ContractFailure as failure:
        failures.append(str(failure))
    try:
        mcp, _ = candidate.call("tools/call", {"name": "dockpipe.browser.action", "arguments": arguments},
                                "mTLS MCP full browser capture")
        require(not mcp.get("isError"), "mTLS MCP full browser capture returned a tool error")
        images = [item for item in mcp["content"] if item["type"] == "image"]
        require(len(images) == 1 and images[0]["mimeType"] == "image/png"
                and base64.b64decode(images[0]["data"], validate=True) == png,
                "the mTLS MCP capture changed the PNG")
        expected_metadata = {key: value for key, value in expected.items() if key != "image"}
        require(mcp["structuredContent"]["result"] == expected_metadata,
                "the mTLS MCP capture changed browser metadata")
    except ContractFailure as failure:
        failures.append(str(failure))
    require(not failures, "\n".join(failures))


def verify_reviewed_cli(origin, root, env):
    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    measured = {}
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, measured, True)
    operator = ServiceClient(origin, env["DOCKPIPE_MCP_OPERATOR_TOKEN"], tls, measured, True)
    client.connect()

    help_output = client.tool("dockpipe.cli.commands", {})
    guide, _ = client.request("GET", "/api/v1/cli/commands", "REST CLI command guide")
    require(help_output == guide and guide["sections"], "the MCP and REST CLI guides differed")

    def reconnect():
        restored = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, measured, True)
        restored.connect()
        return restored

    start_reviewed_cli(client, operator, reconnect, ["init", "--gitignore"])
    workspace = root / "workspace"
    starter = workspace / "workflows" / "example" / "config.yml"
    require((workspace / "dockpipe.config.json").is_file() and (workspace / ".gitignore").is_file()
            and "Hello from Dockpipe" in starter.read_text(encoding="utf-8"),
            "the approved init did not create its project in the configured workspace")

    members = {
        "package.yml": b"schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.0\nallow_clone: true\n",
        "config.yml": b"name: fixture\nimports: [steps.yml]\n",
        "steps.yml": b'steps:\n  - kind: host\n    cmd: cat "$DOCKPIPE_WORKFLOW_DIR/assets/message.txt"\n',
        "assets/message.txt": b"PipeServe installed package fixture\n",
    }
    archive = write_fixture_package(root, "fixture", members)
    entry = "workflows/fixture/config.yml"
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    selection = {"archive": str(archive), "entry": entry, "archive_sha256": digest}
    package_tool = "dockpipe.workflow.package.prepare_run"
    package_review = client.tool(package_tool, selection)["result"]
    rest_review, _ = client.request("POST", f"/api/v1/capabilities/{package_tool}", "REST package workflow review", selection)
    require(package_review == rest_review and package_review["revision_id"],
            "MCP and REST disagreed on the installed package revision")
    arguments = ["workflow", "run-package-reviewed", "--archive", str(archive), "--entry", entry,
                 "--workdir", str(workspace), "--expected-sha256", digest]
    run = start_reviewed_cli(client, operator, reconnect, arguments, package_review, "dockpipe.workflow.run")
    require("PipeServe installed package fixture" in run["output"],
            "the monitored archive did not execute its imported step and packaged asset")

    clone_tool = "dockpipe.package.prepare_clone"
    clone_request = dict(selection, name="reviewed-clone")
    clone_review = client.tool(clone_tool, clone_request)["result"]
    rest_clone, _ = client.request("POST", f"/api/v1/capabilities/{clone_tool}", "REST package clone review", clone_request)
    require(clone_review == rest_clone and clone_review["revision_id"], "MCP and REST disagreed on the clone revision")
    clone_arguments = ["workflow", "clone-package-reviewed", "--archive", str(archive), "--entry", entry,
                       "--expected-sha256", digest, "--workdir", str(workspace), "--name", clone_request["name"]]
    start_reviewed_cli(client, operator, reconnect, clone_arguments, clone_review, "dockpipe.workflow.run")
    cloned = workspace / "workflows" / clone_request["name"]
    require((cloned / "assets/message.txt").read_bytes() == members["assets/message.txt"],
            "the approved clone did not publish the reviewed asset")

    child_members = {
        "package.yml": b"kind: resolver\nname: dependency\nversion: 1.0.0\n",
        "profile": b"# resolver fixture\n",
        "assets/scripts/report.sh": (b'#!/bin/sh\necho reviewed-pipeserve-dependency > "$DOCKPIPE_WORKDIR/report.txt"\n'
                                     b'cat "$DOCKPIPE_WORKDIR/report.txt"\n'),
    }
    child = write_fixture_package(root, "dependency", child_members, kind="resolver")
    child_digest = hashlib.sha256(child.read_bytes()).hexdigest()
    members["package.yml"] += b"requires_resolvers: [dependency]\n"
    members["steps.yml"] = b"steps:\n  - kind: host\n    run: scripts/dependency/report.sh\n"
    write_fixture_package(root, "fixture", members)
    staged = {"archive": str(archive), "entry": entry, "target": "host", "artifacts": ["report.txt"],
              "dependencies": [{"archive": str(child), "sha256": child_digest}]}
    package_review = client.tool(package_tool, staged)["result"]
    rest_review, _ = client.request("POST", f"/api/v1/capabilities/{package_tool}", "REST staged package review", staged)
    require(package_review == rest_review and package_review["revision_id"],
            "MCP and REST disagreed on the staged package revision")
    details, _ = operator.request("GET", "/api/v1/workflow-revisions/" + package_review["revision_id"], "REST staged package revision")
    require(details["workspace_delivery"]["bundle"]["package_dependency_digests"] == {"dependency": child_digest},
            "operator review omitted the dependency archive digest")

    child_members["assets/scripts/report.sh"] = b"#!/bin/sh\nexit 83\n"
    write_fixture_package(root, "dependency", child_members, kind="resolver")
    run = start_reviewed_run(client, operator, reconnect, package_review, "dockpipe.workflow.run")
    require("reviewed-pipeserve-dependency" in run["output"], "staged run lost the approved dependency")
    reader = reconnect()
    artifact, _ = reader.request("POST", "/api/v1/capabilities/dockpipe.run.artifacts.read",
                                 "REST retained package artifact", {"id": run["id"], "path": "report.txt"})
    require(artifact["done"] and base64.b64decode(artifact["data"]) == b"reviewed-pipeserve-dependency\n",
            "reconnected client could not retrieve the staged artifact")


def write_fixture_package(root, package_name, members, kind="workflow"):
    category = f"{kind}s"
    archive = root / "global" / "packages" / category / f"dockpipe-{kind}-{package_name}-1.0.0.tar.gz"
    archive.parent.mkdir(parents=True, exist_ok=True)
    with tarfile.open(archive, "w:gz") as package:
        for name, content in members.items():
            member = tarfile.TarInfo(f"{category}/{package_name}/{name}")
            member.size = len(content)
            package.addfile(member, io.BytesIO(content))
    return archive


def start_reviewed_cli(client, operator, reconnect, arguments, revision=None, start_tool="dockpipe.cli.run"):
    if revision is None:
        revision = client.tool("dockpipe.cli.prepare", {"arguments": arguments})
    details, _ = operator.request("GET", "/api/v1/workflow-revisions/" + revision["revision_id"], "REST CLI revision")
    require(details["command"]["arguments"] == arguments, "the operator did not review the exact CLI argv")
    return start_reviewed_run(client, operator, reconnect, revision, start_tool)


def start_reviewed_run(client, operator, reconnect, revision, start_tool):
    request = {
        "revision_id": revision["revision_id"], "target": "local",
        "approval_id": "", "idempotency_key": secrets.token_hex(16),
    }
    denied, _ = client.call("tools/call", {"name": start_tool, "arguments": request}, "MCP unapproved run")
    require(denied.get("isError"), "an unapproved revision was accepted")
    approved, _ = operator.request("POST", "/api/v1/approvals", "REST run approval", {
        "revision_id": revision["revision_id"], "digest": revision["digest"],
    }, expected_status=201)
    request["approval_id"] = approved["id"]
    started = client.tool(start_tool, request)

    client = reconnect()
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        run = client.tool("dockpipe.run.get", {"run_id": started["id"]})
        if run["status"] != "running":
            require(run["status"] == "succeeded" and run["exit_code"] == 0 and run["output"],
                    "the approved run did not succeed")
            monitor = client.tool("dockpipe.run.monitor", {"run_id": run["id"], "summary": True})["result"]
            require(monitor["id"] == run["id"] and monitor["status"] == "success",
                    "the run was missing from the signed monitor")
            return run
        time.sleep(0.1)
    raise RuntimeError("the approved run did not finish")


def run(dockpipe, host, root, chromium, page, full_media):
    env = dict(os.environ, DOCKPIPE_GLOBAL_ROOT=str(root / "global"))
    env["DOCKPIPE_MCP_TOKEN"] = secrets.token_hex(24)
    env["DOCKPIPE_MCP_OPERATOR_TOKEN"] = secrets.token_hex(24)
    fingerprint = create_certificates(root)
    workspace = root / "workspace"
    workspace.mkdir()
    (workspace / "adapter-fixture.txt").write_text("registry adapter fixture\n", encoding="utf-8")
    config = root / "capabilities.json"
    settings = {"enable": CAPABILITIES, "scoped_remote_state": str(root / "scoped")}
    if chromium:
        settings = {
            "enable": [name for name in CAPABILITIES if name not in {"remote", "desktop", "terminal"}],
            "local_browser": {"chromium": chromium, "destination": page},
        }
    config.write_text(json.dumps(settings), encoding="utf-8")
    backend = [
        dockpipe, "mcp", "serve", "--workdir", str(workspace),
        "--capabilities-file", str(config), "--run-store", str(root / "run-store"),
        "--allow-submitted-workflows", "--allow-cli-invocations",
    ]
    tls = [str(root / name) for name in ("server.crt", "server.key", "ca.crt")]
    with listener(root, env, "dockpipe", backend, "http") as (backend_origin, port):
        with listener(root, env, "pipeserve", [host, *tls, fingerprint, str(port)], "https") as (origin, tls_port):
            verify_certificate_required(tls_port, str(root / "ca.crt"))
            for mode in ([], ["--preview-bounds"]):
                subprocess.run(
                    [
                        sys.executable, str(WIRE_FIXTURE), origin, *mode,
                        "--require-discovery-pagination", "--ca-file", tls[2],
                        "--client-cert", str(root / "client.crt"),
                        "--client-key", str(root / "client.key"),
                    ],
                    env=env, check=True, timeout=55,
                )
            verify_reviewed_cli(origin, root, env)
            verify_registered_capability(origin, root, env, "remote" in settings["enable"])
            verify_git_conflict_review(origin, root, env)
            if chromium:
                verify_browser(origin, backend_origin, page, root, env, full_media)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dockpipe", required=True, type=Path)
    parser.add_argument("--host", required=True, type=Path)
    parser.add_argument("--chromium", type=Path, help="also exercise an installed Chromium against an isolated local page")
    parser.add_argument("--require-full-browser-media", action="store_true",
                        help="require unchanged browser PNG responses larger than the preview limit on REST and MCP")
    args = parser.parse_args()
    if args.require_full_browser_media and not args.chromium:
        parser.error("--require-full-browser-media requires --chromium")
    with tempfile.TemporaryDirectory(prefix="dockpipe-pipeserve-contract-") as directory:
        with browser_fixture_page() if args.chromium else contextlib.nullcontext() as page:
            run(str(args.dockpipe.resolve(strict=True)), str(args.host.resolve(strict=True)), Path(directory),
                str(args.chromium.resolve(strict=True)) if args.chromium else None, page, args.require_full_browser_media)


if __name__ == "__main__":
    main()
