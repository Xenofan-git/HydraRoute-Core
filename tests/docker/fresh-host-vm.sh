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
# These pins describe the published v1.0.3 Docker image ELF files,
# independently extracted from the SHA256SUMS-verified release archives.
# Candidate binaries are tested separately by the native Docker Engine jobs.
# Keep this historical fresh-host regression pinned to the v1.0.3 tag.
case "$arch" in
 amd64) packages=(qemu-system-x86); core=0b040ba5144e7634c619f5cb3a0ce2ba81e93c7d97daaafed3e634bfc21b8dd0; xray=eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce;;
 arm64) packages=(qemu-system-arm qemu-efi-aarch64); core=ef8e9f516d89a89fbdd83d2c907b1465ac7f4de5694b55d224ad7ce6f29462d9; xray=913432ba34b5775dbbfbaca5507f7e6c68ef6bfe1a44c1445bbd1d024d64301d;;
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
disk="$d/run.qcow2"
disk_format=qcow2
# Ubuntu 26.04 ARM64 previously entered emergency mode when udev coldplug
# exceeded the default 90 s device deadline. Tune only the throwaway guest.
# No required mount, device or service is masked, and the base image is intact.
if [[ "$arch:$distro" = arm64:ubuntu2604 ]]; then
 disk="$d/run.raw"
 disk_format=raw
 qemu-img convert -O raw -S 4096 "$d/run.qcow2" "$disk"
 mountpoint="$d/guest-root"
 mkdir "$mountpoint"
 loop=
 cleanup_mount(){
  if mountpoint -q "$mountpoint"; then sudo umount "$mountpoint"; fi
  if [[ -n "$loop" ]]; then sudo losetup -d "$loop"; fi
 }
 trap cleanup_mount EXIT
 loop=$(sudo losetup --find --show --partscan "$disk")
 [[ "$loop" = /dev/loop[0-9]* ]]
 sudo udevadm settle --timeout=60
 lsblk -o NAME,SIZE,FSTYPE,LABEL "$loop"
 mapfile -t roots < <(lsblk -nrpo NAME,FSTYPE,LABEL "$loop" | awk '$2=="ext4" && ($3=="cloudimg-rootfs" || $3=="writable"){print $1}')
 [[ "${#roots[@]}" = 1 && "${roots[0]}" = "$loop"p* ]]
 sudo mount -t ext4 "${roots[0]}" "$mountpoint"
 sudo grep -qx 'VERSION_ID="26.04"' "$mountpoint/etc/os-release"
 sudo install -d "$mountpoint/etc/systemd/system.conf.d"
 printf '[Manager]\nDefaultDeviceTimeoutSec=600s\nDefaultTimeoutStartSec=600s\n' | sudo tee "$mountpoint/etc/systemd/system.conf.d/90-hrcore-lab-boot-timeouts.conf" >/dev/null
 # Explicit per-mount timeout for the real /boot and /boot/efi devices.
 sudo python3 - "$mountpoint/etc/fstab" <<'FSTAB'
from pathlib import Path
import sys
p=Path(sys.argv[1])
lines=[]
seen=set()
for line in p.read_text().splitlines():
    fields=line.split()
    if line.lstrip().startswith("#") or len(fields)<4 or fields[1] not in ("/boot","/boot/efi"):
        lines.append(line)
        continue
    seen.add(fields[1])
    opts=[x for x in fields[3].split(",") if not x.startswith("x-systemd.device-timeout=")]
    fields[3]=",".join(opts+["x-systemd.device-timeout=600s"])
    lines.append("\t".join(fields))
assert seen=={"/boot","/boot/efi"},seen
p.write_text("\n".join(lines)+"\n")
FSTAB
 sudo sync
 cleanup_mount
 loop=
 trap - EXIT
 echo ARM64_BOOT_DEVICE_TIMEOUTS_CONFIGURED
fi
git fetch --depth=1 origin refs/tags/v1.0.3:refs/tags/v1.0.3
python3 - "$d" "$mode" "$who" "$core" "$xray" <<'PY'
import base64,json,shlex,sys
from pathlib import Path
d,mode,who,core,xray=sys.argv[1:]
dest=Path(d)
root='/var/tmp/hrcore-docker-qa'
import subprocess
readme=subprocess.check_output(['git','show','v1.0.3:README.md'],text=True)
commands=[l for l in readme.splitlines() if l.startswith("bash -c '") and 'docker-install.sh' in l]
cmd=next(l for l in commands if ('--host-network' in l)==(mode=='host'))
inner=shlex.split(cmd)[2]
needle='curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.3/docker-install.sh -o "$f"'
assert inner.count(needle)==1
# Only substitute candidate bootstrap retrieval: no changes to APT logic.
launcher='#!/bin/bash\n'+inner.replace(needle,'cp -- /var/tmp/hrcore-docker-qa/bootstrap.sh "$f"')+'\n'
files={
 'launcher.sh':launcher.encode(),
 'bootstrap.sh':subprocess.check_output(['git','show','v1.0.3:deploy/docker/bootstrap.sh']),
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
cpus=2
memory=3072
vm_timeout=1500
if [[ "$arch" = arm64 ]]; then
 cpus=$(nproc)
 (( cpus <= 4 )) || cpus=4
 memory=4096
 vm_timeout=4500
fi
common=(-smp "$cpus" -m "$memory" -display none -monitor none -serial stdio -no-reboot -drive "if=virtio,format=$disk_format,file=$disk" -drive "if=virtio,format=raw,readonly=on,file=$d/seed.img" -netdev user,id=n0 -device virtio-net-pci,netdev=n0,romfile=)
if [[ "$arch" = amd64 ]]; then
 timeout "$vm_timeout" qemu-system-x86_64 -machine q35 -accel tcg,thread=multi -cpu max "${common[@]}" 2>&1 | tee "$d/console.log"
else
 cp /usr/share/AAVMF/AAVMF_VARS.fd "$d/vars.fd"
 qemu-system-aarch64 --version
 accel=tcg,thread=multi
 cpu=cortex-a76
 if [[ -r /dev/kvm && -w /dev/kvm ]]; then
  probe_rc=0
  timeout 4 qemu-system-aarch64 -machine virt,gic-version=3 -accel kvm -cpu host -smp 1 -m 128 -nodefaults -display none -monitor none -serial none -S >"$d/kvm-probe.log" 2>&1 || probe_rc=$?
  if [[ "$probe_rc" = 124 ]]; then accel=kvm; cpu=host; fi
 fi
 printf 'ARM64 VM accelerator=%s cpu=%s vcpus=%s ram=%sMB deadline=%ss\n' "$accel" "$cpu" "$cpus" "$memory" "$vm_timeout"
 timeout "$vm_timeout" qemu-system-aarch64 -machine virt,gic-version=3 -accel "$accel" -cpu "$cpu" -drive if=pflash,format=raw,readonly=on,file=/usr/share/AAVMF/AAVMF_CODE.fd -drive "if=pflash,format=raw,file=$d/vars.fd" "${common[@]}" 2>&1 | tee "$d/console.log"
fi
grep -q FRESH_HOST_ACCEPTANCE_PASS "$d/console.log"
grep -q HRC_FRESH_VM_EXIT=0 "$d/console.log"
