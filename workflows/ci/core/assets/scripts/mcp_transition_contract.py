#!/usr/bin/env python3
"""Run the DockPipe wire contract through the PipeServe migration host."""

import argparse
import base64
import contextlib
import hashlib
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import select
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse

from mcp_contract import ServiceClient, require

WIRE_FIXTURE = Path(__file__).with_name("mcp_contract.py")
CAPABILITIES = [
    "scope.read", "workspaces.read", "catalog", "workflows.read", "workflows.run",
    "packages.read", "packages.catalog", "packages.install", "packages.remove",
    "files.read", "files.write", "git.read", "git.write", "git.publish",
    "environments", "environments.write", "environments.apply", "system",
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


def verify_registered_capability(origin, root, env):
    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, True)
    client.connect()
    path = "/api/v1/capabilities/dockpipe.files.read"
    descriptor, _ = client.request("GET", path, "REST enabled file capability")
    require(descriptor["name"] == "dockpipe.files.read" and descriptor["input_schema"], "enabled capability lost its schema")
    arguments = {"action": "read", "path": "adapter-fixture.txt"}
    mcp = client.tool("dockpipe.files.read", arguments)["result"]
    rest, _ = client.request("POST", path, "REST adapter fixture read", arguments)
    require(mcp == rest and base64.b64decode(rest["content"], validate=True) == b"registry adapter fixture\n",
            "the registry-based MCP adapter changed the scoped file read")
    media, _ = client.request("GET", "/api/v1/capabilities/dockpipe.browser.action", "REST image capability")
    require(media.get("mcp_image_field") == "image", "browser image projection was not advertised")
    client.request("GET", "/api/v1/capabilities/dockpipe.not.enabled", "REST disabled capability", expected_status=404)


class BrowserFixturePage(BaseHTTPRequestHandler):
    def do_GET(self):
        body = b"<!doctype html><title>DockPipe fixture</title><button>Fixture control</button>"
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


def verify_browser(origin, page, root, env):
    tls = ssl.create_default_context(cafile=root / "ca.crt")
    tls.load_cert_chain(root / "client.crt", root / "client.key")
    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, {}, True)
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

        arguments["command"] = {"kind": "navigate", "address": f"http://{page}"}
        captured, _ = client.call("tools/call", {"name": "dockpipe.browser.action", "arguments": arguments})
        require(not captured.get("isError"), "the fixture browser returned a tool error")
        frame = next((item for item in captured["content"] if item["type"] == "image"), None)
        require(frame and frame["mimeType"] == "image/png" and base64.b64decode(frame["data"], validate=True)[:4] == b"\x89PNG",
                "the browser did not return a PNG through the public MCP listener")
        require("image" not in captured["structuredContent"]["result"], "MCP duplicated the PNG in browser metadata")
    finally:
        client.tool("dockpipe.browser.close", browser)
    print("Chromium viewport parity and MCP PNG framing passed", file=sys.stderr)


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

    arguments = ["--version"]
    revision = client.tool("dockpipe.cli.prepare", {"arguments": arguments})
    request = {
        "revision_id": revision["revision_id"], "target": "local",
        "approval_id": "", "idempotency_key": secrets.token_hex(16),
    }
    denied, _ = client.call("tools/call", {"name": "dockpipe.cli.run", "arguments": request}, "MCP unapproved CLI")
    require(denied.get("isError"), "an unapproved CLI revision was accepted")
    details, _ = operator.request("GET", "/api/v1/workflow-revisions/" + revision["revision_id"], "REST CLI revision")
    require(details["command"]["arguments"] == arguments, "the operator did not review the exact CLI argv")
    approved, _ = operator.request("POST", "/api/v1/approvals", "REST CLI approval", {
        "revision_id": revision["revision_id"], "digest": revision["digest"],
    }, expected_status=201)
    request["approval_id"] = approved["id"]
    started = client.tool("dockpipe.cli.run", request)

    client = ServiceClient(origin, env["DOCKPIPE_MCP_TOKEN"], tls, measured, True)
    client.connect()
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        run = client.tool("dockpipe.run.get", {"run_id": started["id"]})
        if run["status"] != "running":
            require(run["status"] == "succeeded" and run["exit_code"] == 0 and run["output"],
                    "the harmless approved CLI invocation failed")
            monitor = client.tool("dockpipe.run.monitor", {"run_id": run["id"], "summary": True})["result"]
            require(monitor["id"] == run["id"] and monitor["status"] == "success",
                    "the CLI run was missing from the signed monitor")
            return
        time.sleep(0.1)
    raise RuntimeError("the harmless CLI run did not finish")


def run(dockpipe, host, root, chromium, page):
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
    with listener(root, env, "dockpipe", backend, "http") as (_, port):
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
            verify_registered_capability(origin, root, env)
            if chromium:
                verify_browser(origin, page, root, env)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dockpipe", required=True, type=Path)
    parser.add_argument("--host", required=True, type=Path)
    parser.add_argument("--chromium", type=Path, help="also exercise an installed Chromium against an isolated local page")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="dockpipe-pipeserve-contract-") as directory:
        with browser_fixture_page() if args.chromium else contextlib.nullcontext() as page:
            run(str(args.dockpipe.resolve(strict=True)), str(args.host.resolve(strict=True)), Path(directory),
                str(args.chromium.resolve(strict=True)) if args.chromium else None, page)


if __name__ == "__main__":
    main()
