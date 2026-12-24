"""Wait for an explicit Apple acceptance before attaching a ticket."""
import json
import os
from pathlib import Path
import subprocess
import sys


sys.path.insert(0, str(Path(__file__).resolve().parent))
from policy import evaluate


def notarize(upload, target, staple_target=None):
    arguments = ["xcrun", "notarytool", "submit", str(upload)]
    if os.environ.get("DOCKPIPE_MAC_NOTARY_PROFILE"):
        arguments.extend(["--keychain-profile", os.environ["DOCKPIPE_MAC_NOTARY_PROFILE"]])
    else:
        arguments.extend([
            "--key", os.environ["DOCKPIPE_MAC_NOTARY_KEY"],
            "--key-id", os.environ["APPLE_KEY_ID"],
            "--issuer", os.environ["APPLE_ISSUER_ID"],
        ])

    result = subprocess.run(
        [*arguments, "--wait", "--timeout", "20m", "--output-format", "json"],
        stdout=subprocess.PIPE, check=True,
    )
    receipt = json.loads(result.stdout)
    operations = evaluate("receipt", target, receipt["id"], receipt["status"])
    print(f"{Path(upload).name}: Apple submission {receipt['id']} ({receipt['status']})", flush=True)
    for operation in operations:
        if not staple_target:
            raise SystemExit("Missing target for stapler")
        subprocess.run(["xcrun", "stapler", operation, str(staple_target)], check=True)


if __name__ == "__main__":
    notarize(*sys.argv[1:])
