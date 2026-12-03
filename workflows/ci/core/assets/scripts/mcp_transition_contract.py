#!/usr/bin/env python3
"""Run the DockPipe wire contract through the PipeServe migration host."""

import argparse
import contextlib
import hashlib
import http.client
import json
import os
from pathlib import Path
import secrets
import select
import ssl
import subprocess
import sys
import tempfile
import urllib.parse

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


def run(dockpipe, host, root):
    env = dict(os.environ, DOCKPIPE_GLOBAL_ROOT=str(root / "global"))
    env["DOCKPIPE_MCP_TOKEN"] = secrets.token_hex(24)
    env["DOCKPIPE_MCP_OPERATOR_TOKEN"] = secrets.token_hex(24)
    fingerprint = create_certificates(root)
    workspace = root / "workspace"
    workspace.mkdir()
    config = root / "capabilities.json"
    config.write_text(
        json.dumps({"enable": CAPABILITIES, "scoped_remote_state": str(root / "scoped")}),
        encoding="utf-8",
    )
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dockpipe", required=True, type=Path)
    parser.add_argument("--host", required=True, type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="dockpipe-pipeserve-contract-") as directory:
        run(str(args.dockpipe.resolve(strict=True)), str(args.host.resolve(strict=True)), Path(directory))


if __name__ == "__main__":
    main()
