#!/bin/bash
# HydraRoute Core v1.0.1 — Debian/Ubuntu, AMD64/ARM64.
set -euo pipefail
umask 077
release=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.1
revision=4e91203
mode=install
bundle=
local_only=false
die() { echo "ERROR: $*" >&2; exit 1; }
usage() { echo "Usage: $0 [--verify-only | --xray-only] [--bundle DIR] [--local-only]"; }
while (($#)); do
 case "$1" in
 --verify-only) mode=verify; shift;;
 --xray-only) mode=xray; shift;;
 --local-only) local_only=true; shift;;
 --bundle) (($# >= 2)) || die "Missing bundle directory"; bundle="$2"; shift 2;;
 -h|--help) usage; exit 0;;
 *) usage; die "Unknown argument: $1";;
 esac
done
[[ "$local_only" = false || "$mode" = install ]] || die "--local-only applies to fresh installation only"
[[ $(uname -s) = Linux ]] || die "Linux required"
case "$(uname -m)" in
 x86_64) arch=amd64; machine=3e00;;
 aarch64|arm64) arch=arm64; machine=b700;;
 *) die "Unsupported architecture: $(uname -m)";;
esac
[[ "$mode" = verify || $EUID = 0 ]] || die "Run as root, or with sudo on systems that provide it"
platform=unknown
# The fresh-install path supports minimal Debian/Ubuntu images, including LXC.
# Never try to install systemd into a container which does not boot systemd.
if [[ "$mode" = install ]]; then
 [[ $(cat /proc/1/comm) = systemd ]] || die "PID 1 is not systemd. Use a booted Debian/Ubuntu host or LXC container, not a chroot or application container."
 command -v systemctl >/dev/null && systemctl show -p Version --value >/dev/null 2>&1 || die "Cannot connect to systemd inside this system/container"
 if command -v systemd-detect-virt >/dev/null; then
  platform=$(systemd-detect-virt 2>/dev/null || true)
 fi
 printf 'Installation environment: %s (%s)\n' "${platform:-unknown}" "$arch"
 # Fail early before package changes or downloads on an existing installation.
 for path in /usr/local/libexec/hydraroute /var/lib/hydraroute /etc/systemd/system/hydraroute-core.service /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service /etc/sysusers.d/hydraroute-core.conf; do
  [[ ! -e "$path" && ! -L "$path" ]] || die "Existing installation or state: $path. Use --xray-only or manual upgrade."
 done
 for u in hydraroute-core.service hydraroute-update.service; do
  [[ $(systemctl show "$u" -p LoadState --value) = not-found ]] || die "Existing systemd unit: $u"
 done
 # A local bundle is intentionally offline; verification and upgrades never install packages.
 missing=()
 require_package() {
  local cmd="$1" package="$2" item
  command -v "$cmd" >/dev/null && return 0
  for item in "${missing[@]}"; do [[ "$item" != "$package" ]] || return 0; done
  missing+=("$package")
 }
 require_package curl curl
 require_package python3 python3
 require_package flock util-linux
 require_package runuser util-linux
 require_package awk mawk
 require_package sha256sum coreutils
 require_package od coreutils
 require_package tr coreutils
 require_package mktemp coreutils
 require_package install coreutils
 if [[ "$local_only" = false ]]; then
  require_package ip iproute2
  require_package openssl openssl
 fi
 if [[ -z "$bundle" && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then missing+=(ca-certificates); fi
 if (( ${#missing[@]} )); then
  [[ -z "$bundle" ]] || die "Offline bundle requires these installed packages: ${missing[*]}"
  command -v apt-get >/dev/null || die "Install missing packages manually: ${missing[*]}"
  printf 'Installing missing dependencies: %s\n' "${missing[*]}"
  apt-get update && apt-get install -y --no-install-recommends "${missing[@]}" || die "Dependency installation failed; check the package repositories and connectivity"
 fi
fi
for c in sha256sum awk od tr mktemp install; do command -v "$c" >/dev/null || die "Required command missing: $c"; done
if [[ -z "$bundle" ]]; then command -v curl >/dev/null || die "curl required"; fi
work=$(mktemp -d "${TMPDIR:-/var/tmp}/hrcore-install.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
fetch() {
 local name="$1"
 if [[ -n "$bundle" ]]; then
  cp -- "$bundle/$name" "$work/$name"
 else
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 300 --retry 2 "$release/$name" -o "$work/$name"
 fi
}
verify() {
 local name="$1" sum
 sum=$(awk -v n="$name" '$2==n || $2=="*"n {if (++c!=1 || length($1)!=64 || $1 !~ /^[[:xdigit:]]+$/) exit 2; h=$1} END {if(c!=1 || length(h)!=64) exit 2; print h}' "$work/SHA256SUMS") || die "Missing/duplicate/invalid checksum: $name"
 (cd "$work"; printf '%s  %s\n' "$sum" "$name" | sha256sum -c -) || die "Checksum mismatch: $name"
}
elf() {
 local f="$1" header em
 header=$(od -An -tx1 -N6 "$f" | tr -d ' \n')
 em=$(od -An -tx1 -j18 -N2 "$f" | tr -d ' \n')
 [[ "$header" = 7f454c460201 && "$em" = "$machine" ]] || die "Wrong ELF architecture: $f"
}
fetch SHA256SUMS
[[ $(wc -c <"$work/SHA256SUMS") -le 65536 ]] || die "Manifest too large"
files=("xray-linux-$arch")
if [[ "$mode" != xray ]]; then
 files+=("hrapi-linux-$arch" hydraroute-core.service hydraroute-update.service hydraroute-core.conf)
fi
for f in "${files[@]}"; do fetch "$f"; verify "$f"; done
elf "$work/xray-linux-$arch"
chmod 755 "$work/xray-linux-$arch"
[[ $("$work/xray-linux-$arch" version) == *"$revision"* ]] || die "Unexpected Xray revision"
if [[ "$mode" != xray ]]; then
 elf "$work/hrapi-linux-$arch"
 chmod 755 "$work/hrapi-linux-$arch"
 [[ $("$work/hrapi-linux-$arch" -version) = v1.0.1 ]] || die "Unexpected Core version"
fi
echo "Verified HydraRoute release v1.0.1 / Xray $revision / $arch"
[[ "$mode" != verify ]] || exit 0
for c in systemctl curl python3 flock runuser; do command -v "$c" >/dev/null || die "Required command missing: $c"; done
exec 9>/run/lock/hydraroute-install.lock
flock -n 9 || die "Another installer is running"
lib=/usr/local/libexec/hydraroute
state=/var/lib/hydraroute
unit=hydraroute-core.service
health() {
 local require_running="$1" i
 for ((i=0;i<30;i++)); do
  if curl --noproxy '*' -fsS --max-time 2 http://127.0.0.1:17890/healthz 2>/dev/null | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["status"]=="ok" and (sys.argv[1]!="true" or d["runtime"]["running"])' "$require_running" 2>/dev/null; then return 0; fi
  sleep 1
 done
 return 1
}
if [[ "$mode" = xray ]]; then
 # Explicit existing-install upgrade only. Never overwrite Core, agent,
 # service units, GeoData, profiles, DNS settings or saved routing.
 [[ -d "$lib" && ! -L "$lib" && -f "$lib/xray" && ! -L "$lib/xray" ]] || die "Standard installed Xray not found"
 [[ $(systemctl show "$unit" -p User --value) = hydraroute ]] || die "Nonstandard service user; upgrade manually"
 exec_start=$(systemctl show "$unit" -p ExecStart --value)
 [[ "$exec_start" == *"-xray $lib/xray"* && "$exec_start" == *"-config $state/config/xray.json"* ]] || die "Nonstandard runtime paths; upgrade manually"
 systemctl is-active --quiet "$unit" || die "Core must be active before upgrade"
 running=$(curl --noproxy '*' -fsS --max-time 5 http://127.0.0.1:17890/healthz | python3 -c 'import json,sys; print(str(json.load(sys.stdin)["runtime"]["running"]).lower())')
 [[ "$running" = true ]] || die "Xray must be running; upgrade manually if stopped"
 # Use actual configured asset directory; refuse ambiguous/nonstandard env.
 envline=$(systemctl show "$unit" -p Environment --value)
 asset=
 for entry in $envline; do
  case "$entry" in XRAY_LOCATION_ASSET=*) asset=${entry#XRAY_LOCATION_ASSET=};; esac
 done
 [[ "$asset" = /* && -d "$asset" ]] || die "Cannot determine active GeoData directory"
 config="$state/config/xray.json"
 [[ -f "$config" && ! -L "$config" ]] || die "Saved Xray configuration required; upgrade manually"
 stage=$(mktemp "$lib/.xray-stage.XXXXXXXX")
 backup=$(mktemp "$lib/xray.before-4e91203.XXXXXXXX")
 install -m 0755 "$work/xray-linux-$arch" "$stage"
 if ! runuser -u hydraroute -- env XRAY_LOCATION_ASSET="$asset" "$stage" run -test -config "$config"; then
  rm -f -- "$stage" "$backup"; die "Candidate config validation failed; existing Xray unchanged"
 fi
 cp -p -- "$lib/xray" "$backup"
 mv -f -- "$stage" "$lib/xray"
 if systemctl restart "$unit" && health "$running"; then
  echo "Xray upgraded; backup: $backup"
 else
  echo "Readiness failed; restoring $backup" >&2
  install -m 0755 "$backup" "$lib/.xray-rollback"
  mv -f -- "$lib/.xray-rollback" "$lib/xray"
  systemctl restart "$unit" && health "$running" || die "Rollback readiness failed; backup retained: $backup"
  die "Candidate rejected; previous Xray restored"
 fi
 exit 0
fi
# Fresh installation only: never silently replace an existing installation.
for path in "$lib" "$state" /etc/systemd/system/hydraroute-core.service /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service /etc/sysusers.d/hydraroute-core.conf; do
 [[ ! -e "$path" && ! -L "$path" ]] || die "Existing installation or state: $path. Use --xray-only or manual upgrade."
done
for u in hydraroute-core.service hydraroute-update.service; do
 [[ $(systemctl show "$u" -p LoadState --value) = not-found ]] || die "Existing systemd unit: $u"
done
command -v systemd-sysusers >/dev/null || die "systemd-sysusers required"
# Prompt before writing application files or creating credentials.
# Check for a real controlling terminal, not merely the /dev/tty node.
if ! ( : </dev/tty ) 2>/dev/null; then
 die "Interactive terminal required. Open an SSH session or the LXC console and rerun the installer."
fi
# Preserve the loopback HTTP listener for internal health/update checks.
# Direct browser access uses the existing authenticated native HTTPS listener.
lan_ip=
if [[ "$local_only" = false ]]; then
 command -v ip >/dev/null || die "iproute2 required for LAN detection (or use --local-only)"
 lan_candidates=$(ip -j -4 addr show scope global | python3 -c '
import ipaddress,json,sys
networks=[ipaddress.ip_network(n) for n in ("10.0.0.0/8","172.16.0.0/12","192.168.0.0/16")]
seen=set()
for interface in json.load(sys.stdin):
    if "UP" not in interface.get("flags",[]): continue
    for a in interface.get("addr_info",[]):
        ip=ipaddress.ip_address(a["local"])
        if any(ip in n for n in networks) and ip not in seen:
            print(ip); seen.add(ip)
') || die "Cannot enumerate LAN addresses"
 if [[ -n "$lan_candidates" ]]; then
  echo "Available private IPv4 addresses:"
  printf '%s\n' "$lan_candidates"
  default_ip=
  if [[ "$lan_candidates" != *$'\n'* ]]; then default_ip=$lan_candidates; fi
  if [[ -n "$default_ip" ]]; then
   read -r -p "LAN panel IP [$default_ip]; type local for localhost only: " lan_ip </dev/tty
   lan_ip=${lan_ip:-$default_ip}
  else
   read -r -p "Select LAN panel IP from the list (or type local): " lan_ip </dev/tty
  fi
  if [[ "$lan_ip" = local ]]; then lan_ip=; else
   [[ -n "$lan_ip" ]] && grep -Fxq -- "$lan_ip" <<<"$lan_candidates" || die "Select a listed private IPv4 address or local"
   command -v openssl >/dev/null || die "openssl required for HTTPS LAN access"
  fi
 else
  echo "No private IPv4 address found; panel will remain local. Use SSH forwarding."
 fi
fi
# Check listener availability before writing any HydraRoute files.
python3 - "$lan_ip" <<'PYPORT' || die "Panel port 17890 is unavailable. Stop the conflicting application or choose another host/container."
import socket, sys
for address in ["127.0.0.1"] + ([sys.argv[1]] if sys.argv[1] else []):
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
            listener.bind((address, 17890))
    except OSError as exc:
        print(f"Cannot bind {address}:17890: {exc}", file=sys.stderr)
        sys.exit(1)
PYPORT
read -r -p "Administrator login [hydraroutecore]: " auth_user </dev/tty
auth_user=${auth_user:-hydraroutecore}
[[ "$auth_user" =~ ^[a-zA-Z0-9._-]{1,64}$ ]] || die "Invalid administrator login"
read -r -s -p "Administrator password (at least 12 bytes): " auth_password </dev/tty
printf '\n' >/dev/tty
read -r -s -p "Confirm password: " auth_confirm </dev/tty
printf '\n' >/dev/tty
[[ "$auth_password" == "$auth_confirm" ]] || die "Passwords do not match"
auth_bytes=$(printf '%s' "$auth_password" | wc -c)
[[ "$auth_bytes" -ge 12 && "$auth_bytes" -le 1024 ]] || die "Password must be 12–1024 bytes"
unset auth_confirm

install -d -m 0755 "$lib"
install -m 0755 "$work/hrapi-linux-$arch" "$lib/hrapi"
install -m 0755 "$work/hrapi-linux-$arch" "$lib/hrapi-update-agent"
install -m 0755 "$work/xray-linux-$arch" "$lib/xray"
install -d -m 0755 /etc/sysusers.d
install -m 0644 "$work/hydraroute-core.conf" /etc/sysusers.d/hydraroute-core.conf
systemd-sysusers /etc/sysusers.d/hydraroute-core.conf
install -d -m 0700 -o hydraroute -g hydraroute "$state" "$state/config" "$state/state" "$state/state/geo-assets"
printf '%s\n' "$auth_password" | runuser -u hydraroute -- "$lib/hrapi" -auth-init -auth-user "$auth_user" -state-dir "$state/state"
unset auth_password

install -m 0644 "$work/hydraroute-core.service" /etc/systemd/system/hydraroute-core.service
install -m 0644 "$work/hydraroute-update.service" /etc/systemd/system/hydraroute-update.service
if [[ -n "$lan_ip" ]]; then
 tls_dir="$state/panel-tls"
 install -d -m 0750 -o root -g hydraroute "$tls_dir"
 # Self-signed IP certificate, private key never leaves the device.
 openssl req -x509 -newkey rsa:2048 -sha256 -nodes -days 365 \
  -subj "/CN=$lan_ip" -addext "subjectAltName=IP:$lan_ip" \
  -addext "basicConstraints=critical,CA:FALSE" \
  -addext "extendedKeyUsage=serverAuth" \
  -keyout "$tls_dir/panel.key" -out "$tls_dir/panel.crt"
 chown root:hydraroute "$tls_dir/panel.key" "$tls_dir/panel.crt"
 chmod 0640 "$tls_dir/panel.key"
 chmod 0644 "$tls_dir/panel.crt"
 install -d -m 0755 "/etc/systemd/system/$unit.d"
 # Exact selected LAN IP, never wildcard or a public interface.
 # Preserve all standard systemd hardening options and loopback API.
 cat > "/etc/systemd/system/$unit.d/80-lan-panel.conf" <<EOF
[Service]
ExecStart=
ExecStart=$lib/hrapi -listen 127.0.0.1:17890 -xray $lib/xray -config $state/config/xray.json -state-dir $state/state -restore-config=true -autostart -refresh-interval=6h -retry-min=30s -retry-max=15m -https-listen $lan_ip:17890 -https-authority $lan_ip:17890 -https-cert $tls_dir/panel.crt -https-key $tls_dir/panel.key
EOF
 chmod 0644 "/etc/systemd/system/$unit.d/80-lan-panel.conf"
fi
startup_diagnostics() {
 echo "HydraRoute startup diagnostic (environment: ${platform:-unknown}):" >&2
 for service in "$unit" hydraroute-update.service; do
  systemctl show "$service" -p Id -p ActiveState -p SubState -p Result -p ExecMainCode -p ExecMainStatus >&2 || true
 done
 echo "Inspect logs locally: journalctl -u hydraroute-core -u hydraroute-update -b --no-pager -n 80" >&2
 if [[ "$platform" = lxc || "$platform" = lxc-libvirt ]]; then
  echo "LXC: verify systemd, the container network and the host's container policy; use an ordinary Debian/Ubuntu system container." >&2
  echo "The installer does not change host LXC permissions, AppArmor or namespace isolation." >&2
 fi
}
systemctl daemon-reload
if ! systemctl enable --now "$unit" hydraroute-update.service || ! health false || ! systemctl is-active --quiet hydraroute-update.service; then
 startup_diagnostics
 systemctl disable --now "$unit" hydraroute-update.service || true
 die "Startup failed; new files/state retained for diagnosis; no existing installation overwritten"
fi
if [[ -n "$lan_ip" ]]; then
 if ! curl --noproxy '*' --cacert "$tls_dir/panel.crt" -fsS --max-time 5 "https://$lan_ip:17890/login" >/dev/null ||
    [[ $(curl --noproxy '*' --cacert "$tls_dir/panel.crt" -sS -o /dev/null -w '%{http_code}' --max-time 5 "https://$lan_ip:17890/v1/runtime") != 401 ]]; then
  startup_diagnostics
  # Fail closed: preserve the generated drop-in for diagnosis, but disable
  # the external listener and retain the local authenticated panel.
  systemctl stop "$unit"
  mv "/etc/systemd/system/$unit.d/80-lan-panel.conf" "/etc/systemd/system/$unit.d/80-lan-panel.conf.disabled"
  systemctl daemon-reload
  systemctl start "$unit" && health false || die "LAN readiness failed; local recovery failed; inspect journal"
  die "LAN HTTPS readiness/authentication failed; local panel restored at http://127.0.0.1:17890/"
 fi
else
 if ! curl --noproxy '*' -fsS --max-time 5 http://127.0.0.1:17890/login >/dev/null ||
    [[ $(curl --noproxy '*' -sS -o /dev/null -w '%{http_code}' --max-time 5 http://127.0.0.1:17890/v1/runtime) != 401 ]]; then
  startup_diagnostics
  die "Local panel readiness/authentication check failed; inspect journal"
 fi
fi

# Print one final summary only after successful service and access checks.
# Never accept or print the administrator password here.
print_install_summary() {
 local panel_ip="$1" login="$2" architecture="$3" cert_path="${4:-}" fingerprint="${5:-}"
 local panel_url access_mode
 if [[ -n "$panel_ip" ]]; then
  panel_url="https://$panel_ip:17890/"
  access_mode="Локальная сеть (HTTPS)"
 else
  panel_url="http://127.0.0.1:17890/"
  access_mode="Только localhost"
 fi
 printf '\n%s\n' '============================================================'
 printf '%s\n' '       HydraRoute Core успешно установлен'
 printf '%s\n' '------------------------------------------------------------'
 printf 'Версия:         v1.0.1 (%s)\n' "$architecture"
 printf 'Среда:          %s\n' "${platform:-unknown}"
 printf 'Веб-панель:     %s\n' "$panel_url"
 printf 'Логин:          %s\n' "$login"
 printf '%s\n' 'Пароль:         Заданный вами при установке'
 printf 'Режим доступа:  %s\n' "$access_mode"
 printf '%s\n' '------------------------------------------------------------'
 printf '%s\n' 'HydraRoute Core: работает' 'Агент обновления: работает' 'Автозапуск:      включён' 'Xray:            требуется первоначальная настройка'
 printf '%s\n' '------------------------------------------------------------'
 if [[ -n "$panel_ip" ]]; then
  printf '%s\n' 'HTTPS: самоподписанный сертификат, срок действия 365 дней.' 'Перед входом проверьте отпечаток или импортируйте сертификат.'
  printf 'SHA256: %s\n' "$fingerprint"
  printf 'Публичный сертификат: %s\n' "$cert_path"
  printf '%s\n' 'Закрепите IP в DHCP. Не пробрасывайте порт в интернет.'
 else
  printf '%s\n' 'Для входа с другого устройства используйте SSH-туннель:' 'ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP'
 fi
 printf '%s\n' 'Для начала работы добавьте GeoData и подключения в панели.' '============================================================'
}

if [[ -n "$lan_ip" ]]; then
 fingerprint=$(openssl x509 -in "$tls_dir/panel.crt" -noout -fingerprint -sha256)
 print_install_summary "$lan_ip" "$auth_user" "$arch" "$tls_dir/panel.crt" "${fingerprint#*=}"
else
 print_install_summary "" "$auth_user" "$arch"
fi
