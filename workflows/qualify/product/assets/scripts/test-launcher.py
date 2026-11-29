#!/usr/bin/env python3
"""Keep one owned candidate app per private Linux or macOS test slot."""

import argparse
import fcntl
import os
from pathlib import Path
import signal
import socket
import stat
import subprocess
import sys

def close_previous(endpoint):
    try:
        info = endpoint.lstat()
    except FileNotFoundError:
        return

    if not stat.S_ISSOCK(info.st_mode) or info.st_uid != os.getuid():
        raise ValueError("the test slot endpoint is not an owned socket")

    with socket.socket(socket.AF_UNIX) as previous:
        previous.settimeout(20)
        try:
            previous.connect(str(endpoint))
        except FileNotFoundError:
            return
        except ConnectionRefusedError:
            endpoint.unlink(missing_ok=True)
            return

        previous.sendall(b"replace\n")
        with previous.makefile("rb") as reply:
            closed = reply.readline(16)
        if closed != b"closed\n":
            raise RuntimeError("the previous test launcher did not confirm closure")


def stop_candidate(child):
    if child.poll() is not None:
        return

    child.terminate()
    try:
        child.wait(timeout=10)
    except subprocess.TimeoutExpired:
        child.kill()
        child.wait(timeout=5)


def serve_candidate(start_lock, endpoint, label, command):
    with socket.socket(socket.AF_UNIX) as server:
        close_previous(endpoint)
        server.bind(str(endpoint))
        endpoint_identity = endpoint.stat()
        server.listen(1)
        server.settimeout(0.25)
        child = None

        def remove_endpoint():
            try:
                current = endpoint.lstat()
            except FileNotFoundError:
                return
            if os.path.samestat(current, endpoint_identity):
                endpoint.unlink()

        try:
            environment = dict(os.environ, DOCKPIPE_TEST_WINDOW_LABEL=label)
            child = subprocess.Popen(command, env=environment, start_new_session=True)
            fcntl.flock(start_lock, fcntl.LOCK_UN)
            while child.poll() is None:
                try:
                    connection, _ = server.accept()
                except (TimeoutError, socket.timeout):
                    continue

                with connection:
                    connection.settimeout(1)
                    try:
                        with connection.makefile("rb") as message:
                            request = message.readline(16)
                    except (TimeoutError, socket.timeout):
                        continue
                    if request != b"replace\n":
                        continue

                    stop_candidate(child)
                    remove_endpoint()
                    connection.sendall(b"closed\n")
                    return 0

            return child.returncode
        finally:
            if child is not None and child.returncode is None:
                stop_candidate(child)
            remove_endpoint()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--slot", type=Path, required=True, help="private directory shared by launches of this test")
    parser.add_argument("--label", required=True, help="name to show in the test app window")
    parser.add_argument("app", type=Path, help="absolute path to the built app executable")
    parser.add_argument("arguments", nargs=argparse.REMAINDER)
    options = parser.parse_args()

    if not options.app.is_absolute() or not os.access(options.app, os.X_OK):
        parser.error("app must be an absolute executable path")
    if not options.label.strip():
        parser.error("label must not be empty")

    os.umask(0o077)
    slot = options.slot.absolute()
    slot.mkdir(mode=0o700, exist_ok=True)
    info = slot.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        parser.error("slot must be an owner-only directory")

    def interrupt(_signal, _frame):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupt)
    descriptor = os.open(slot / "start.lock", os.O_CREAT | os.O_NOFOLLOW | os.O_RDWR, 0o600)
    with os.fdopen(descriptor, "rb") as start_lock:
        fcntl.flock(start_lock, fcntl.LOCK_EX)
        command = [str(options.app), "--allow-second-instance", *options.arguments]
        return serve_candidate(start_lock, slot / "launcher.sock", options.label, command)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
    except (OSError, RuntimeError, ValueError) as error:
        print(f"Dockpipe test launcher: {error}", file=sys.stderr)
        sys.exit(1)
