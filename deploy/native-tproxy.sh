#!/bin/bash
# Explicit native host support. Does not enable interception or modify routing.
set -Eeuo pipefail
umask 077
die(){ echo "ERROR: $*" >&2; exit 1; }
action=${1:-}
bundle=${2:-$(dirname "$0")}
case "$action" in --install-support|--remove-support) ;; *) die "Usage: $0 --install-support|--remove-support VERIFIED-CANDIDATE-BUNDLE";; esac
[[ $# -le 2 && $EUID = 0 && $(cat /proc/1/comm) = systemd ]] || die "Native systemd host and root required"
command -v systemd-detect-virt >/dev/null || die "Cannot inspect virtualization"
if systemd-detect-virt --container --quiet; then die "Native TProxy support is not installed in containers"; fi
for cmd in ip nft systemctl systemd-analyze flock sha256sum python3 runuser install cmp; do command -v "$cmd" >/dev/null || die "Required tool missing: $cmd"; done
unit=hydraroute-core.service
helper=hydraroute-tproxy.service
sock=hydraroute-tproxy.socket
lib=/usr/local/libexec/hydraroute
units=/etc/systemd/system
dropdir="$units/$unit.d"
drop="$dropdir/90-native-tproxy.conf"
rootstate=/var/lib/hydraroute-tproxy
[[ -f "$lib/hrapi" && ! -L "$lib/hrapi" && $(stat -c '%u' "$lib/hrapi") = 0 ]] || die "Standard Core binary required"
[[ "$(systemctl show "$unit" -p User --value)" = hydraroute && "$(systemctl show "$unit" -p Group --value)" = hydraroute ]] || die "Nonstandard Core identity"
[[ "$(systemctl show "$unit" -p ExecStart --value)" == *"path=$lib/hrapi ;"* ]] || die "Nonstandard Core executable"
[[ "$(systemctl show "$unit" -p NoNewPrivileges --value)" = yes ]] || die "Core hardening is not standard"
systemctl is-active --quiet "$unit" || die "Core must be running"
[[ $("$lib/hrapi" -h 2>&1 || true) == *"-tproxy-agent"* ]] || die "Install the verified TProxy-capable Core binary first"
exec 9>/run/lock/hydraroute-install.lock
flock -n 9 || die "Another installer is running"
[[ ! -L "$dropdir" && ! -L "$rootstate" ]] || die "Nonstandard filesystem paths"
for f in "$helper" "$sock" 90-native-tproxy.conf; do
 [[ -f "$bundle/$f" && ! -L "$bundle/$f" && -f "$bundle/SHA256SUMS" ]] || die "Verified candidate files required: $f"
 expected=$(awk -v n="$f" '$2==n || $2=="*"n {if (++c!=1 || length($1)!=64 || $1 !~ /^[[:xdigit:]]+$/) exit 2; h=$1} END{if(c!=1 || length(h)!=64) exit 2;print h}' "$bundle/SHA256SUMS") || die "Missing checksum: $f"
 [[ "$(sha256sum "$bundle/$f" | cut -d' ' -f1)" = "$expected" ]] || die "Checksum mismatch: $f"
done
status_off(){
 runuser -u hydraroute -- python3 - <<'PY'
import socket,json
with socket.socket(socket.AF_UNIX,socket.SOCK_STREAM) as s:
 s.settimeout(8);s.connect('/run/hydraroute-tproxy/control.sock')
 s.sendall(b'{"method":"status"}\n')
 with s.makefile('rb') as f:r=json.loads(f.readline(65537))
 if r.get('ok') is not True or r.get('available') is not True or r.get('enabled') is not False: raise SystemExit(r.get('error','interception not confirmed off'))
PY
}
no_active_objects(){
 [[ ! -e "$rootstate/state.json" && ! -L "$rootstate/state.json" ]] || die "Disable TProxy from the panel and resolve pending state first"
 python3 - <<'PY'
import subprocess,json
def get(c):return json.loads(subprocess.check_output(c))
doc=get(['nft','-j','list','ruleset'])
if any(x.get('table',{}).get('name')=='hrcore_tproxy_v1' for x in doc['nftables']):raise SystemExit('reserved TProxy nft table exists')
rules=get(['ip','-j','-4','rule','show']);routes=get(['ip','-j','-4','route','show','table','all'])
if any(str(x.get('priority'))=='4201' or str(x.get('table'))=='20436' for x in rules):raise SystemExit('reserved rule exists')
if any(str(x.get('table'))=='20436' for x in routes):raise SystemExit('reserved route exists')
PY
}
if [[ "$action" = --install-support ]]; then
 for path in "$units/$helper" "$units/$sock" "$drop"; do [[ ! -e "$path" && ! -L "$path" ]] || die "Existing support file: $path"; done
 [[ -z "$(systemctl show "$unit" -p CapabilityBoundingSet --value)" && -z "$(systemctl show "$unit" -p AmbientCapabilities --value)" ]] || die "Nonstandard Core capabilities"
 no_active_objects
 created=()
 restarted=false
 rollback(){
  local rc=$?
  if ((rc)); then
   systemctl disable --now "$helper" "$sock" >/dev/null 2>&1 || true
   if [[ -e "$rootstate/state.json" ]]; then
    echo 'TProxy state appeared; not removing support files.' >&2
    systemctl enable --now "$sock" "$helper" || true
    exit "$rc"
   fi
   for file in "${created[@]}"; do rm -f -- "$file"; done
   systemctl daemon-reload || true
   if [[ "$restarted" = true ]]; then systemctl restart "$unit" || true; fi
  fi
 }
 trap rollback EXIT
 install -d -m 0755 "$dropdir"
 for f in "$helper" "$sock"; do
  install -m 0644 "$bundle/$f" "$units/$f"; created+=("$units/$f")
 done
 install -m 0644 "$bundle/90-native-tproxy.conf" "$drop"; created+=("$drop")
 systemd-analyze verify "$units/$helper" "$units/$sock" "$units/$unit"
 systemctl daemon-reload
 systemctl enable --now "$sock" "$helper"
 status_off
 restarted=true
 systemctl restart "$unit"
 systemctl is-active --quiet "$unit"
 [[ "$(systemctl show "$unit" -p AmbientCapabilities --value)" = cap_net_raw ]] || die "Unexpected Core capability set"
 status_off
 trap - EXIT
 echo "Native TProxy support installed; interception remains OFF. Enable only from Hydra settings."
else
 for f in "$helper" "$sock"; do cmp -s "$bundle/$f" "$units/$f" || die "Modified support unit: $f"; done
 cmp -s "$bundle/90-native-tproxy.conf" "$drop" || die "Modified support drop-in"
 status_off
 no_active_objects
 systemctl stop "$helper" "$sock"
 if [[ -e "$rootstate/state.json" ]] || ! (no_active_objects); then
  systemctl start "$sock" "$helper"
  die "TProxy state changed; support retained"
 fi
 systemctl disable "$helper" "$sock"
 rm -f -- "$units/$helper" "$units/$sock" "$drop"
 systemctl daemon-reload
 systemctl restart "$unit"
 systemctl is-active --quiet "$unit"
 echo "Native TProxy support removed; Core settings and routes retained."
fi
