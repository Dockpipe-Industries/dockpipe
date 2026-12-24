"""Pass only public metadata to the compiled PipeLang policy."""
import os
from pathlib import Path
from subprocess import DEVNULL, run
import tempfile


def evaluate(*arguments):
    with tempfile.TemporaryDirectory() as directory:
        output = Path(directory).resolve() / "plan"
        result = run([os.environ["DOCKPIPE_MAC_SIGNING_POLICY"], output, *arguments],
                     stdout=DEVNULL, env={}, timeout=30)
        if result.returncode:
            raise SystemExit("PipeLang signing policy rejected the request")

        return output.read_text(encoding="utf-8").splitlines()
