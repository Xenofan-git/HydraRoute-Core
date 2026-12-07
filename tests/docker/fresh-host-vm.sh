#!/bin/bash
# Use a clean, disposable cloud image with no host Docker mutations.
set -euo pipefail
test "${GITHUB_ACTIONS:-}" = true
test "${RUNNER_ENVIRONMENT:-}" = github-hosted
arch=${1:?}; distro=${2:?}; mode=${3:?}; who=${4:?}
case "$arch" in amd64) test "$(uname -m)" = x86_64;; arm64) test "$(uname -m)" = aarch64;; *) exit 2;; esac
case "$distro" in
 debian13) url=https://cloud.debian.org/images/cloud/trixie/latest; image=debian-13-genericcloud-$arch.qcow2; sums=SHA512SUMS; check=sha512sum;;
 ubuntu2404) url=https://cloud-images.ubuntu.com/noble/current; image=noble-server-cloudimg-$arch.img; sums=SHA256SUMS; check=sha256sum;;
 ubuntu2604) url=https://cloud-images.ubuntu.com/resolute/current; image=resolute-server-cloudimg-$arch.img; sums=SHA256SUMS; check=sha256sum;;
 *) exit 2;;
esac
case "$arch" in
 amd64) packages=(qemu-system-x86); core=5e8e13e9c514fd6c059f178e6880ed84df9c7123fadb1a1596933f2a7ad18d67; xray=eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce;;
 arm64) packages=(qemu-system-arm qemu-efi-aarch64); core=0992f81a9692c7d934025dc311612bb79e355c40bda06661ecec62eee7de1745; xray=913432ba34b5775dbbfbaca5507f7e6c68ef6bfe1a44c1445bbd1d024d64301d;;
esac
sudo apt-get update
sudo apt-get -y --no-install-recommends install "${packages[@]}" qemu-utils cloud-image-utils
d="$RUNNER_TEMP/hrcore-fresh-vm"
mkdir -p "$d"
curl -fsSL --retry 3 "$url/$sums" -o "$d/$sums"
curl -fsSL --retry 3 "$url/$image" -o "$d/$image"
# Integrity against the checksum file from the same official HTTPS source.
(cd "$d"; awk -v n="$image" '$2==n || $2=="*"n {print $1"  "n; found++}END{if(found!=1)exit 1}' "$sums" | "$check" -c -)
qemu-img create -f qcow2 -F qcow2 -b "$d/$image" "$d/run.qcow2" 16G
python3 - "$d" "$mode" "$who" "$core" "$xray" <<'PY'
import base64,json,shlex,sys
from pathlib import Path
d,mode,who,core,xray=sys.argv[1:]
dest=Path(d)
root='/var/tmp/hrcore-docker-qa'
readme=Path('README.md').read_text()
commands=[l for l in readme.splitlines() if l.startswith("bash -c '") and 'docker-install.sh' in l]
cmd=next(l for l in commands if ('--host-network' in l)==(mode=='host'))
inner=shlex.split(cmd)[2]
needle='curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.2/docker-install.sh -o "$f"'
assert inner.count(needle)==1
# Only substitute candidate bootstrap retrieval: no changes to APT logic.
launcher='#!/bin/bash\n'+inner.replace(needle,'cp -- /var/tmp/hrcore-docker-qa/bootstrap.sh "$f"')+'\n'
files={
 'launcher.sh':launcher.encode(),
 'bootstrap.sh':Path('deploy/docker/bootstrap.sh').read_bytes(),
 'interactive-install.py':Path('tests/installer/interactive-install.py').read_bytes(),
 'guest.sh':Path('tests/docker/fresh-host-guest.sh').read_bytes(),
 'mode':mode.encode(),'run-as':who.encode(),'expected-core':core.encode(),'expected-xray':xray.encode(),
}
cloud={'hostname':'hrcore-docker-qa','manage_etc_hosts':True,'ssh_pwauth':False,'disable_root':True,
 'package_update':False,'package_upgrade':False,
 'write_files':[{'path':root+'/'+name,'permissions':'0644','encoding':'b64','content':base64.b64encode(data).decode()} for name,data in files.items()],
 'runcmd':[['bash','-c','set -o pipefail; bash '+root+'/guest.sh 2>&1 | tee /dev/console; rc=$?; echo HRC_FRESH_VM_EXIT=$rc >/dev/console; shutdown -h now; exit "$rc"']]}
(dest/'user-data').write_text('#cloud-config\n'+json.dumps(cloud)+'\n')
(dest/'meta-data').write_text('instance-id: hrcore-docker-qa\nlocal-hostname: hrcore-docker-qa\n')
PY
cloud-localds "$d/seed.img" "$d/user-data" "$d/meta-data"
common=(-smp 2 -m 3072 -display none -monitor none -serial stdio -no-reboot -drive "if=virtio,format=qcow2,file=$d/run.qcow2" -drive "if=virtio,format=raw,readonly=on,file=$d/seed.img" -netdev user,id=n0 -device virtio-net-pci,netdev=n0,romfile=)
if [[ "$arch" = amd64 ]]; then
 timeout 1500 qemu-system-x86_64 -machine q35 -accel tcg,thread=multi -cpu max "${common[@]}" 2>&1 | tee "$d/console.log"
else
 cp /usr/share/AAVMF/AAVMF_VARS.fd "$d/vars.fd"
 timeout 1500 qemu-system-aarch64 -machine virt,gic-version=3 -accel tcg,thread=multi -cpu max -drive if=pflash,format=raw,readonly=on,file=/usr/share/AAVMF/AAVMF_CODE.fd -drive "if=pflash,format=raw,file=$d/vars.fd" "${common[@]}" 2>&1 | tee "$d/console.log"
fi
grep -q FRESH_HOST_ACCEPTANCE_PASS "$d/console.log"
grep -q HRC_FRESH_VM_EXIT=0 "$d/console.log"
