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


# The supervised desktop process requests a replacement after a language change.
RESTART_EXIT_CODE = 75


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

        try:
            previous.sendall(b"replace\n")
            with previous.makefile("rb") as reply:
                if reply.readline(16) == b"closed\n":
                    return
        except (BrokenPipeError, ConnectionResetError, TimeoutError):
            pass

        # The startup mutex is held here. An absent endpoint means the
        # previous supervisor finished cleanup while replacement began.
        try:
            endpoint.lstat()
        except FileNotFoundError:
            return
        raise RuntimeError("the previous test launcher did not confirm closure")


def start_candidate(endpoint, label, command):
    # The candidate retains the lease even if the supervisor is killed.
    descriptor = os.open(endpoint.with_name("candidate.lock"), os.O_CREAT | os.O_NOFOLLOW | os.O_RDWR, 0o600)
    with os.fdopen(descriptor, "rb") as lease:
        try:
            fcntl.flock(lease, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError("the previous candidate still owns the test slot") from None

        environment = dict(
            os.environ,
            DOCKPIPE_TEST_WINDOW_LABEL=label,
            DOCKPIPE_TEST_SUPERVISED_RESTART="1",
            DOCKPIPE_TEST_SLOT_FD=str(lease.fileno()),
        )
        return subprocess.Popen(command, env=environment, pass_fds=(lease.fileno(),), start_new_session=True)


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
            child = start_candidate(endpoint, label, command)
            fcntl.flock(start_lock, fcntl.LOCK_UN)
            while True:
                exit_code = child.poll()
                if exit_code is not None:
                    if exit_code != RESTART_EXIT_CODE:
                        return exit_code
                    child = start_candidate(endpoint, label, command)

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
