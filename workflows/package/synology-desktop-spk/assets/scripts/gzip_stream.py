"""Write gzip data using the standard library or a selected parallel compressor."""

from contextlib import contextmanager
import gzip
import os
import subprocess


@contextmanager
def gzip_stream(stream, *, level, pigz=None, gzip_workers=2):
    if pigz is None:
        with gzip.GzipFile(filename="", mode="wb", fileobj=stream, compresslevel=level, mtime=0) as compressed:
            yield compressed
        return

    command = [str(pigz), "-n", f"-{level}", "-p", str(gzip_workers), "-c"]
    environment = {key: value for key, value in os.environ.items() if key not in ("GZIP", "PIGZ")}
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=stream, env=environment) as process:
        try:
            with process.stdin as uncompressed:
                yield uncompressed
            status = process.wait(timeout=120)
        except BaseException:
            process.kill()
            process.wait()
            raise
        if status:
            raise subprocess.CalledProcessError(status, command)
