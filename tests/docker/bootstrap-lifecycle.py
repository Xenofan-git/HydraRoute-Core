#!/usr/bin/env python3
"""Exercise signals and a concurrent destination against the real bootstrap."""
import gzip
import hashlib
import io
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tarfile
import tempfile
import time

BOOTSTRAP = Path(__file__).resolve().parents[2] / "deploy/docker/bootstrap.sh"


def write_exec(path, script):
    path.write_text("#!/bin/bash\nset -eu\n" + script)
    path.chmod(0o700)


with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    bin_dir = root / "bin"
    bin_dir.mkdir()
    assets = root / "assets"
    assets.mkdir()
    write_exec(bin_dir / "docker", '''
case "$1" in
  info) [[ "$#" = 1 ]] || printf 'aarch64\\n' ;;
  compose) if [[ "${2:-}" = up ]]; then echo "--wait --wait-timeout"; fi;;
load) ;;
  image) case "$4" in *Architecture*) echo arm64;; *version*) echo v1.0.2;; *) exit 99;; esac ;;
  *) exit 99 ;;
esac
''')
    write_exec(bin_dir / "curl", '''
next=; url=; output=
for arg; do
  if [[ "$next" = out ]]; then output=$arg; next=; continue; fi
  case "$arg" in https://*) url=$arg;; -o) next=out;; esac
done
cp -- "$ASSETS/${url##*/}" "$output"
''')
    write_exec(bin_dir / "tar", '''
if [[ "${HOLD_TAR:-0}" = 1 ]]; then
  prev=
  for arg; do
    if [[ "$prev" = -C ]]; then
      printf '%s\\n' "$arg" > "$SIGNAL_READY"
      break
    fi
    prev=$arg
  done
  while [[ ! -e "$RELEASE_TAR" ]]; do sleep 0.05; done
fi
exec "$REAL_TAR" "$@"
''')
    with gzip.open(assets / "hydraroute-core-docker-arm64.tar.gz", "wb") as file:
        file.write(b"synthetic-docker-load; actual engine covered separately")
    with tarfile.open(assets / "docker-compose-bundle.tar.gz", "w:gz") as archive:
        for name, blob in {
            "compose.yaml": b"services: {}\n",
            "compose.host.yaml": b"services: {}\n",
            "install.sh": b"#!/bin/bash\nexit 0\n",
            "README.md": b"# Verified fixture\n",
        }.items():
            entry = tarfile.TarInfo(name)
            entry.size = len(blob)
            archive.addfile(entry, io.BytesIO(blob))
    manifest = assets / "SHA256SUMS"
    manifest.write_text("".join(
        f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n"
        for p in sorted(assets.iterdir())
    ))
    dest = root / "output" / "project"
    ready = root / "tar-started"
    gate = root / "release-tar"
    env = dict(os.environ, PATH=f"{bin_dir}:{os.environ['PATH']}", ASSETS=str(assets),
               SIGNAL_READY=str(ready), RELEASE_TAR=str(gate), REAL_TAR=shutil.which("tar"),
               HRCORE_DOCKER_DIR=str(dest))

    def start(hold=False):
        ready.unlink(missing_ok=True)
        gate.unlink(missing_ok=True)
        return subprocess.Popen(["bash", str(BOOTSTRAP)], env=dict(env, HOLD_TAR=str(int(hold))),
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                start_new_session=True)

    def await_stage(child):
        deadline = time.monotonic() + 8
        while not ready.exists() or not ready.read_text().strip():
            if child.poll() is not None or time.monotonic() >= deadline:
                raise RuntimeError("bootstrap did not enter tar extraction")
            time.sleep(0.02)
        stage = Path(ready.read_text().strip())
        assert stage.is_dir() and stage.stat().st_mode & 0o777 == 0o700
        assert stage.parent == dest.parent and not dest.exists()
        return stage

    def stop_after_test(child):
        if child.poll() is None:
            os.killpg(child.pid, signal.SIGKILL)
            child.communicate(timeout=6)

    child = start(hold=True)
    try:
        stage = await_stage(child)
        os.killpg(child.pid, signal.SIGTERM)
        _, errors = child.communicate(timeout=12)
        assert child.returncode == 143 and not dest.exists() and not stage.exists(), errors
    finally:
        stop_after_test(child)
    print("SIGTERM during extraction: no final directory, private stage removed")

    child = start(hold=True)
    try:
        stage = await_stage(child)
        os.killpg(child.pid, signal.SIGKILL)
        child.communicate(timeout=12)
        # SIGKILL cannot run the shell cleanup. Its private sibling must not block a retry.
        assert child.returncode == -signal.SIGKILL and not dest.exists() and stage.is_dir()
    finally:
        stop_after_test(child)
    child = start()
    try:
        _, errors = child.communicate(timeout=12)
        assert child.returncode == 0 and (dest / "README.md").is_file(), errors
    finally:
        stop_after_test(child)
    print("SIGKILL during extraction: final directory absent; fresh retry succeeded")
    shutil.rmtree(dest)
    shutil.rmtree(stage)

    child = start(hold=True)
    try:
        stage = await_stage(child)
        dest.mkdir()
        (dest / "other-install").write_text("do not replace")
        gate.touch()
        _, errors = child.communicate(timeout=12)
        assert child.returncode != 0 and "no files replaced" in errors, errors
        assert [p.name for p in dest.iterdir()] == ["other-install"] and not stage.exists()
        assert (dest / "other-install").read_text() == "do not replace"
    finally:
        stop_after_test(child)
    print("Concurrent destination: existing directory preserved; verified stage removed")
