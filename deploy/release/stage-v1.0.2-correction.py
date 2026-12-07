#!/usr/bin/env python3
"""Stage the four v1.0.2 correction assets offline on Linux.

Usage: python3 deploy/release/stage-v1.0.2-correction.py ORIGINAL_ASSETS NEW_DIRECTORY
ORIGINAL_ASSETS must be a dedicated directory containing exactly the 18
original public assets. NEW_DIRECTORY must not exist. This does not publish.
"""
import argparse
import ctypes
import hashlib
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile

ORIGINAL_SUMS = "c0ef4d069fc12de1ce94c195011cd451c68f23cd507e71b8cd6c612ec9131dbd"
CORE_REVISION = "69c51d29f3039ae6c20ee7e4b5ac4623badd3e17"
XRAY_NOTICE = "Xray-BUILD-MANIFEST.txt"
STALE_NOTICE = (b"Core release binaries from e96d48c0128883cc36cbffa40e635dbb22ed5238."
                b" Core updater remains Core-only.\n")
STAGED = {"docker-install.sh", XRAY_NOTICE, "CORE-BUILD-PROVENANCE.txt", "SHA256SUMS"}
BOOTSTRAP = Path(__file__).resolve().parents[1] / "docker/bootstrap.sh"


def open_regular(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    if not stat.S_ISREG(os.fstat(fd).st_mode):
        os.close(fd)
        raise ValueError(f"not a regular file: {path}")
    return os.fdopen(fd, "rb")


def verified_inputs(source):
    with open_regular(source / "SHA256SUMS") as stream:
        manifest = stream.read(4096)
    if hashlib.sha256(manifest).hexdigest() != ORIGINAL_SUMS:
        raise ValueError("original SHA256SUMS does not match the pinned public manifest")
    checksums = {}
    notice = None
    for line in manifest.decode("ascii").splitlines():
        match = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9_.-]+)", line)
        if not match:
            raise ValueError("invalid pinned manifest entry")
        digest, name = match.groups()
        if name in checksums or name in {".", "..", "SHA256SUMS"}:
            raise ValueError(f"invalid or duplicate asset: {name}")
        checksums[name] = digest
    if {p.name for p in source.iterdir()} != set(checksums) | {"SHA256SUMS"}:
        raise ValueError("original directory does not contain exactly the public asset set")
    for name, digest in checksums.items():
        with open_regular(source / name) as stream:
            if name == XRAY_NOTICE:
                notice = stream.read(4096)
                actual = hashlib.sha256(notice).hexdigest()
            else:
                checksum = hashlib.sha256()
                for block in iter(lambda: stream.read(1 << 20), b""):
                    checksum.update(block)
                actual = checksum.hexdigest()
        if actual != digest:
            raise ValueError(f"original asset SHA-256 mismatch: {name}")
    if not notice or not notice.endswith(STALE_NOTICE) or notice.count(STALE_NOTICE) != 1:
        raise ValueError("unexpected historical Xray notice")
    return checksums, notice[:-len(STALE_NOTICE)]


def rename_noreplace(source, dest):
    # Atomic publication of a complete local directory, refusing even an empty
    # pre-existing destination. No fallback to a check-then-overwrite rename.
    func = ctypes.CDLL(None, use_errno=True).renameat2
    func.argtypes = [ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint]
    func.restype = ctypes.c_int
    if func(-100, os.fsencode(source), -100, os.fsencode(dest), 1):
        err = ctypes.get_errno()
        raise OSError(err, os.strerror(err), dest)


def stage(source, target):
    if os.path.lexists(target):
        raise FileExistsError(f"output already exists: {target}")
    checksums, notice = verified_inputs(source)
    with open_regular(BOOTSTRAP) as stream:
        bootstrap = stream.read()
    with tempfile.TemporaryDirectory(prefix=".hrcore-correction-", dir=target.parent) as scratch:
        tmp = Path(scratch) / "assets"
        tmp.mkdir(mode=0o700)
        files = {
            "docker-install.sh": bootstrap,
            XRAY_NOTICE: notice + (
                f"Published AMD64 binary SHA-256: {checksums['xray-linux-amd64']}\n"
                f"Published ARM64 binary SHA-256: {checksums['xray-linux-arm64']}\n"
                f"Corresponding source archive SHA-256: {checksums['xray-source-4e91203.tar.gz']}\n"
            ).encode("ascii"),
            "CORE-BUILD-PROVENANCE.txt": (
                f"HydraRoute Core v1.0.2\nSource revision (unchanged published Core build): {CORE_REVISION}\n"
                "The Docker bootstrap and release notices were corrected separately; no rebuild.\n"
                "SHA-256 of unchanged Core executables and Docker images:\n"
                + "".join(f"{checksums[name]}  {name}\n" for name in (
                    "hrapi-linux-amd64", "hrapi-linux-arm64",
                    "hydraroute-core-docker-amd64.tar.gz", "hydraroute-core-docker-arm64.tar.gz"))
            ).encode("ascii"),
        }
        revised = {**checksums, **{name: hashlib.sha256(data).hexdigest() for name, data in files.items()}}
        files["SHA256SUMS"] = "".join(f"{revised[name]}  {name}\n" for name in sorted(revised)).encode("ascii")
        if files.keys() != STAGED:
            raise ValueError("unexpected output set")
        for name, data in files.items():
            (tmp / name).write_bytes(data)
        script = tmp / "docker-install.sh"
        script.chmod(0o755)
        subprocess.run(["bash", "-n", script], check=True, env={"PATH": os.defpath})
        rename_noreplace(tmp, target)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("original_assets", type=Path)
    parser.add_argument("new_directory", type=Path)
    args = parser.parse_args()
    try:
        stage(args.original_assets, args.new_directory)
    except (OSError, ValueError, AttributeError, subprocess.CalledProcessError) as error:
        print(f"staging refused: {error}", file=sys.stderr)
        sys.exit(1)
