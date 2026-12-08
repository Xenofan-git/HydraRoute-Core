#!/usr/bin/env python3
"""Exercise the deployment staging boundary without a real Docker daemon."""
import hashlib, io, os, pathlib, shutil, subprocess, tarfile, tempfile

script=pathlib.Path(__file__).resolve().parents[2]/"deploy/docker/bootstrap.sh"
with tempfile.TemporaryDirectory() as tmp:
    base=pathlib.Path(tmp)
    fake=base/"bin";fake.mkdir()
    assets=base/"assets";assets.mkdir()
    def exe(filename,text):
        p=fake/filename;p.write_text("#!/bin/bash\nset -eu\n"+text);p.chmod(0o700)
    exe("docker", '''case "${1:-}" in
info) [[ "$#" = 1 ]] || printf 'x86_64\\n';;
compose) if [[ "${2:-}" = up ]]; then echo "--wait --wait-timeout"; fi;;
load) ;;
image) case "$4" in *Architecture*) echo amd64;; *version*) echo v1.0.3;; *) exit 99;; esac;;
*) exit 99;;
esac
''')
    exe("curl",'''last=; out=; for a; do if [[ "$last" == -o ]]; then out=$a; fi; last=$a; done
cp -- "$TEST_ASSETS/${last##*/}" "$out"
'''.replace('cp -- "$TEST_ASSETS/${last##*/}" "$out"','''url=; for a; do case "$a" in https://*) url=$a;; esac; done
cp -- "$TEST_ASSETS/${url##*/}" "$out"'''))
    realtar=shutil.which("tar")
    exe("tar",'''if [[ "${FAIL_EXTRACT:-}" == yes ]]; then
last=; for arg; do if [[ "$last" == -C ]]; then touch "$arg/partial"; fi; last=$arg; done
exit 24
fi
exec "'''+realtar+'''" "$@"
''')
    (assets/"hydraroute-core-docker-amd64.tar.gz").write_bytes(b"synthetic-image")
    bundle=assets/"docker-compose-bundle.tar.gz"
    with tarfile.open(bundle,"w:gz") as t:
        for name,val in {"install.sh":b"#!/bin/bash\nexit \"${INSTALL_CODE:-0}\"\n","compose.yaml":b"services: {}\n","compose.host.yaml":b"services: {}\n"}.items():
            entry=tarfile.TarInfo(name); entry.size=len(val); t.addfile(entry,io.BytesIO(val))
    (assets/"SHA256SUMS").write_text("".join(hashlib.sha256(p.read_bytes()).hexdigest()+"  "+p.name+"\n" for p in sorted(assets.iterdir())))
    dest=base/"share"/"app"
    env=dict(os.environ,PATH=str(fake)+":"+os.environ["PATH"],TEST_ASSETS=str(assets),HRCORE_DOCKER_DIR=str(dest))
    def run(**flags):return subprocess.run(["bash",str(script),"--host-network"],env=dict(env,**flags),text=True,capture_output=True,timeout=20)
    a=run(FAIL_EXTRACT="yes")
    assert a.returncode==24 and not dest.exists() and not list(dest.parent.glob(".hrcore-bootstrap.*")),a.stderr
    a=run(INSTALL_CODE="25")
    assert a.returncode==25 and (dest/"compose.yaml").is_file() and (dest/"install.sh").is_file() and not list(dest.parent.glob(".hrcore-bootstrap.*")),a.stderr
    assert "--host-network" in a.stdout and "If interrupted, resume" in a.stdout,a.stdout
    a=run()
    assert a.returncode!=0 and (dest/"compose.yaml").is_file(),a.stderr
    second=base/"other"/"new"
    env["HRCORE_DOCKER_DIR"]=str(second)
    a=run()
    assert a.returncode==0 and (second/"compose.host.yaml").is_file(),(a.stdout,a.stderr)
    print("PASS interrupted extraction leaves no final dir; inner failure retains complete verified project; retry guidance, no clobber, and clean success")
