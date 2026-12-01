import os
import select
import signal
import subprocess
import sys

with subprocess.Popen(
    [sys.argv[1]], start_new_session=True, stdin=subprocess.PIPE,
    stdout=subprocess.PIPE, bufsize=0
) as fixture:
    try:
        participants = {}
        for _ in range(2):
            if not select.select([fixture.stdout], [], [], 3)[0]:
                raise RuntimeError("fixture children did not start")
            name, pid, session = fixture.stdout.readline().decode().strip().split()
            participants[name] = (int(pid), int(session))

        assert participants["ordinary"][1] == fixture.pid
        assert participants["detached"][0] == participants["detached"][1]
        assert participants["detached"][1] != fixture.pid
        os.killpg(fixture.pid, signal.SIGKILL)
        assert fixture.wait(timeout=3) == -signal.SIGKILL

        # The remaining child retains stdout while its stdin is open.
        # EOF after closing stdin verifies the test owned the remaining child
        # and released it before leaving the scratch directory.
        survives = not select.select([fixture.stdout], [], [], 1)[0]
        fixture.stdin.close()
        assert select.select([fixture.stdout], [], [], 3)[0]
        assert fixture.stdout.read() == b""
        print(f"Detached child survived terminal session kill: {survives}")
        if survives:
            sys.exit(3)
    finally:
        if fixture.poll() is None:
            os.killpg(fixture.pid, signal.SIGKILL)
        fixture.stdin.close()
