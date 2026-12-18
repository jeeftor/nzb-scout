"""Measure an image or root filesystem's uncompressed regular-file payload."""

import os
import stat
import subprocess
import sys
import tarfile

LIMIT_BYTES = 25_000_000


def tree_payload_size(root: str) -> int:
    """Return the sum of regular-file sizes in a root filesystem tree."""
    total = 0
    for directory, _subdirectories, files in os.walk(root, followlinks=False):
        for name in files:
            path = os.path.join(directory, name)
            mode = os.lstat(path).st_mode
            if stat.S_ISREG(mode):
                total += os.lstat(path).st_size
    return total


def tar_payload_size(stream) -> int:
    """Return the sum of regular-file sizes in a tar stream without extracting it."""
    total = 0
    with tarfile.open(fileobj=stream, mode="r|*") as archive:
        for member in archive:
            if member.isreg():
                total += member.size
    return total


def image_payload_size(image: str) -> int:
    """Measure the final root filesystem of a local Docker image."""
    created = subprocess.run(
        ["docker", "create", image],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        timeout=30,
    )
    if created.returncode != 0 or not created.stdout.strip():
        detail = created.stderr.strip().splitlines()
        suffix = f": {detail[0]}" if detail else ""
        raise RuntimeError(f"could not create a container for the image{suffix}")
    container = created.stdout.strip()
    export = subprocess.Popen(["docker", "export", container], stdout=subprocess.PIPE)
    try:
        if export.stdout is None:
            raise RuntimeError("could not export the image filesystem")
        size = tar_payload_size(export.stdout)
        if export.wait(timeout=30) != 0:
            raise RuntimeError("docker export failed for the image filesystem")
        return size
    finally:
        if export.poll() is None:
            export.kill()
            export.wait()
        subprocess.run(
            ["docker", "rm", "--force", "--volumes", container],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )


def main(arguments: list[str]) -> int:
    """Measure one image reference or root filesystem tree."""
    if len(arguments) != 2:
        return 1
    target = arguments[1]
    try:
        size = tree_payload_size(target) if os.path.isdir(target) else image_payload_size(target)
    except (OSError, RuntimeError, subprocess.SubprocessError, tarfile.TarError) as error:
        print(f"Could not measure the uncompressed image payload: {error}", file=sys.stderr)
        return 1
    print(f"Uncompressed regular-file payload: {size} bytes")
    if size >= LIMIT_BYTES:
        print(f"Image payload is {size} bytes. The limit is under {LIMIT_BYTES} bytes.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
