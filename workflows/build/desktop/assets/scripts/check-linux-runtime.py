#!/usr/bin/env python3
"""Check the installed modern Linux Qt closure without build-host search paths."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def check(runtime):
    runtime = runtime.resolve()
    manifest = json.loads((runtime / "runtime.json").read_text())
    baselines = {"linux-amd64": "2.35", "linux-arm64": "2.39"}
    if (manifest["qt"] != "6.10.3" or manifest["platform"] not in baselines
            or manifest.get("glibc_max") != baselines[manifest["platform"]]):
        raise RuntimeError("Unexpected deployed Qt runtime identity")
    if manifest["platform"] == "linux-amd64" and "lib/libQt6Multimedia.so.6" not in manifest["files"]:
        raise RuntimeError("Missing deployed Qt Multimedia runtime for native display packages")
    environment = dict(os.environ)
    for name in ("LD_LIBRARY_PATH", "QT_PLUGIN_PATH", "QT_QPA_PLATFORM_PLUGIN_PATH",
                 "QTWEBENGINEPROCESS_PATH", "QTWEBENGINE_RESOURCES_PATH", "QTWEBENGINE_LOCALES_PATH"):
        environment.pop(name, None)
    browser_linked = False
    for relative, digest in manifest["files"].items():
        binary = runtime / relative
        if not binary.resolve().is_relative_to(runtime):
            raise RuntimeError(f"Runtime manifest escapes its install root: {relative}")
        if hashlib.sha256(binary.read_bytes()).hexdigest() != digest:
            raise RuntimeError(f"Runtime file digest mismatch: {relative}")
        output = subprocess.check_output(["ldd", str(binary)], env=environment, text=True, timeout=30)
        if "not found" in output:
            raise RuntimeError(f"Incomplete deployed dependencies: {relative}\n{output}")
        for library, path in re.findall(r"(lib(?:Qt6|SpatialWebBrowser)\S+) => (/\S+)", output):
            resolved = Path(path).resolve()
            if not resolved.is_relative_to(runtime):
                raise RuntimeError(f"{library} escaped the bundled runtime: {path}")
            if relative == "bin/dockpipe-launcher" and library.startswith("libSpatialWebBrowser.so."):
                if str(resolved.relative_to(runtime)) not in manifest["files"]:
                    raise RuntimeError("The launcher loads a Browser runtime outside the deployed inventory")
                browser_linked = True
        sections = subprocess.check_output(["readelf", "-S", "--wide", str(binary)], text=True, timeout=30)
        if re.search(r"\.(?:z?debug)[_.]", sections):
            raise RuntimeError(f"Debug sections shipped in {relative}")
    if not browser_linked:
        raise RuntimeError("The launcher does not load the deployed Browser runtime")
    for relative in ("bin/dockpipe-workspace-reader", "bin/dockpipe-terminal-host", "libexec/QtWebEngineProcess", "resources/qtwebengine_resources.pak",
                     "translations/qtwebengine_locales/en-US.pak", "plugins/platforms/libqxcb.so"):
        if not (runtime / relative).is_file():
            raise RuntimeError(f"Missing deployed runtime file: {relative}")
    terminal_host = runtime.parent.parent / "bin/dockpipe-terminal-host"
    if not terminal_host.is_symlink() or terminal_host.resolve() != runtime / "bin/dockpipe-terminal-host":
        raise RuntimeError("The installed CLI cannot find its bundled terminal provider")
    print(f"PASS: Qt 6.10.3 runtime closure ({len(manifest['files'])} ELF files), no public debug sections")


if __name__ == "__main__":
    check(Path(sys.argv[1]))
