#!/bin/bash
# Remove only the standard HydraRoute Core installation, retaining a private backup.
set -euo pipefail
umask 077
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
usage() {
 cat <<'EOF'
Usage: bash uninstall.sh [--check | --yes]
  --check  Read-only preflight; show the paths to be removed.
  --yes    Confirm removal without an interactive prompt.
The standard Core and update-agent services are stopped and disabled.
Application files, configuration, GeoData and credentials are moved to
a private backup under /var/backups/hydraroute. Other software, networking
and the hydraroute system account are not removed.
EOF
}
mode=interactive
inherit_lock=false
case "${1:-}" in
 "") ;;
 --check) mode=check;;
 --yes) mode=yes;;
 -h|--help) usage; exit 0;;
 *) usage; die "Unknown option: $1";;
esac
if (($# == 2)) && [[ "$mode" = yes && "$2" = --inherit-install-lock ]]; then
 inherit_lock=true
else
 (($# <= 1)) || die "Too many arguments"
fi
[[ $EUID = 0 ]] || die "Run as root or use sudo"
[[ $(cat /proc/1/comm) = systemd ]] || die "A running systemd system is required"
systemctl show -p Version --value >/dev/null || die "Cannot connect to systemd"
for c in systemctl flock findmnt readlink cmp grep install mktemp mv; do command -v "$c" >/dev/null || die "Required command missing: $c"; done
lib=/usr/local/libexec/hydraroute
state=/var/lib/hydraroute
units=(hydraroute-core.service hydraroute-update.service)
paths=("$lib" "$state" /etc/systemd/system/hydraroute-core.service /etc/systemd/system/hydraroute-update.service /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service.d /etc/sysusers.d/hydraroute-core.conf)
present=()
loaded=()
managed_lan=/etc/systemd/system/hydraroute-core.service.d/80-lan-panel.conf
lxc_service=/run/systemd/system/service.d/zzz-lxc-service.conf
base=/var/backups/hydraroute
verify_backup_destination() {
 local path="$base"
 while [[ -n "$path" ]]; do
  [[ ! -L "$path" ]] || die "Unexpected symbolic link in backup destination: $path"
  [[ ! -e "$path" || -d "$path" ]] || die "Non-directory backup destination: $path"
  path=${path%/*}
 done
}
verify_managed_lan() {
 local path="$1" content ip expected
 [[ -f "$path" && ! -L "$path" ]] || die "Unexpected drop-in: $path"
 content=$(cat -- "$path") || die "Cannot read drop-in: $path"
 [[ "$content" =~ -https-listen[[:blank:]]([0-9]{1,3}([.][0-9]{1,3}){3}):17890[[:blank:]] ]] || die "Modified LAN drop-in: $path"
 ip=${BASH_REMATCH[1]}
 expected="[Service]
ExecStart=
ExecStart=$lib/hrapi -listen 127.0.0.1:17890 -xray $lib/xray -config $state/config/xray.json -state-dir $state/state -restore-config=true -autostart -refresh-interval=6h -retry-min=30s -retry-max=15m -https-listen $ip:17890 -https-authority $ip:17890 -https-cert $state/panel-tls/panel.crt -https-key $state/panel-tls/panel.key"
 cmp -s -- "$path" <(printf '%s\n' "$expected") || die "Modified LAN drop-in: $path"
}
verify_lxc_service_dropin() {
 local grep_status=0
 command -v systemd-detect-virt >/dev/null &&
  [[ $(systemd-detect-virt --container) = lxc ]] ||
  die "LXC service drop-in outside LXC: $lxc_service"
 [[ -f "$lxc_service" && ! -L "$lxc_service" &&
    $(readlink -f -- "$lxc_service") = "$lxc_service" ]] ||
  die "Unexpected LXC service drop-in: $lxc_service"
 LC_ALL=C grep -aFxq -- '[Service]' "$lxc_service" ||
  die "Unexpected LXC service drop-in: $lxc_service"
 # Distrobuilder's global compatibility drop-in varies by systemd version.
 # Permit only known unprivileged-image directives, never hooks/dependencies,
 # extra sections, or continuations. Leave the generator's file untouched.
 LC_ALL=C grep -aExv -- '(\[Service\]|# This file was created by distrobuilder|ProcSubset=all|ProtectProc=default|ProtectControlGroups=no|ProtectKernelTunables=no|NoNewPrivileges=no|LoadCredential=|PrivateNetwork=no|ImportCredential=|[[:blank:]]*)' "$lxc_service" >/dev/null || grep_status=$?
 [[ "$grep_status" = 1 ]] || die "Unexpected LXC service drop-in directives: $lxc_service"
}
preflight() {
 local path target mount_targets dir entry unit status fragment commandline expected dropins prop value
 local -a dropin_files
 present=()
 loaded=()
 verify_backup_destination
 # Raw kernel mount targets expose nested mounts, including bind mounts, even if the
 # application directory itself is not a mount point. Standard application paths
 # contain no characters escaped by findmnt's raw output.
 mount_targets=$(findmnt --kernel --raw --noheadings --output TARGET) || die "Cannot inspect mounted paths"
 [[ -n "$mount_targets" ]] || die "Cannot inspect mounted paths"
 for path in "${paths[@]}"; do
  [[ ! -L "$path" ]] || die "Unexpected symbolic link: $path; inspect manually"
  if [[ -e "$path" ]]; then
   [[ $(readlink -f -- "$path") = "$path" ]] || die "Unexpected symbolic link in path: $path; inspect manually"
   while IFS= read -r target; do
    if [[ "$target" = "$path" || "$target" = "$path/"* ]]; then
     die "Refusing to move mounted path: $target"
    fi
   done <<< "$mount_targets"
   present+=("$path")
  fi
 done
 for unit in "${units[@]}"; do
  status=$(systemctl show "$unit" -p LoadState --value)
  if [[ "$status" = not-found ]]; then continue; fi
  [[ "$status" = loaded ]] || die "Nonstandard unit state: $unit ($status)"
  fragment=$(systemctl show "$unit" -p FragmentPath --value)
  [[ "$fragment" = "/etc/systemd/system/$unit" ]] || die "Nonstandard unit path: $unit ($fragment)"
  commandline=$(systemctl show "$unit" -p ExecStart --value)
  case "$unit" in
   hydraroute-core.service) expected="$lib/hrapi";;
   hydraroute-update.service) expected="$lib/hrapi-update-agent";;
  esac
  [[ "$commandline" == *"path=$expected ;"* ]] || die "Nonstandard executable: $unit; inspect manually"
  dropins=$(systemctl show "$unit" -p DropInPaths --value) || die "Cannot inspect effective drop-ins: $unit"
  [[ "$dropins" != *$'\n'* ]] || die "Unexpected effective drop-in listing: $unit"
  IFS=' ' read -r -a dropin_files <<< "$dropins"
  for path in "${dropin_files[@]}"; do
   if [[ "$unit" = hydraroute-core.service && "$path" = "$managed_lan" ]]; then
    verify_managed_lan "$managed_lan"
   elif [[ "$path" = "$lxc_service" ]]; then
    verify_lxc_service_dropin
   else
    die "Custom effective drop-in: $unit; manual review required"
   fi
  done
  # Stopping a customized unit must not execute foreign stop hooks or stop dependents.
  for prop in ExecStop ExecStopPost PropagatesStopTo ConsistsOf BoundBy RequiredBy RequisiteOf; do
   value=$(systemctl show "$unit" -p "$prop" --value) || die "Cannot inspect $prop: $unit"
   [[ -z "$value" ]] || die "Nonstandard $prop: $unit; manual review required"
  done
  loaded+=("$unit")
 done
 # No unknown custom drop-ins: avoid breaking independently administered instances.
 for dir in /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service.d; do
  [[ ! -d "$dir" ]] || for entry in "$dir"/* "$dir"/.[!.]* "$dir"/..?*; do
   [[ -e "$entry" || -L "$entry" ]] || continue
   case "$entry" in
    "$managed_lan"|"$managed_lan.disabled") verify_managed_lan "$entry";;
    *) die "Custom drop-in: $entry; manual review required";;
   esac
  done
 done
}
preflight
if (( ${#present[@]} == 0 && ${#loaded[@]} == 0 )); then echo 'HydraRoute Core standard installation not found.'; exit 0; fi
printf 'HydraRoute Core standard uninstall plan:\n'
printf '  %s\n' "${present[@]}"
printf 'Backup destination: /var/backups/hydraroute/uninstall.XXXXXXXX\n'
[[ "$mode" != check ]] || exit 0
if [[ "$mode" = interactive ]]; then
 read -r -p 'Stop and remove HydraRoute Core (retain backup)? Type yes: ' answer </dev/tty || die "Interactive terminal required; use --check to inspect or --yes to confirm"
 [[ "$answer" = yes ]] || { echo 'Cancelled.'; exit 0; }
fi
if [[ "$inherit_lock" = true ]]; then
 # The caller must pass the real lock file on fd 9; flock also verifies
 # that a different process does not own it. Never skip acquiring the lock.
 [[ -e /proc/$$/fd/9 && ! -L /run/lock/hydraroute-install.lock &&
    $(stat -Lc '%d:%i' /proc/$$/fd/9) = "$(stat -Lc '%d:%i' /run/lock/hydraroute-install.lock)" ]] ||
  die "Invalid inherited installer lock"
else
 exec 9>/run/lock/hydraroute-install.lock
fi
flock -n 9 || die "Another installer or uninstaller is running"
preflight
install -d -m 0700 -o root -g root "$base"
verify_backup_destination
backup=$(mktemp -d "$base/uninstall.XXXXXXXX")
printf 'Private backup: %s\n' "$backup"
# Stop the updater before Core, so it cannot change the executable during removal.
for unit in hydraroute-update.service hydraroute-core.service; do
 if [[ " ${loaded[*]} " = *" $unit "* ]]; then
  systemctl disable --now "$unit" || die "Could not stop/disable $unit; backup: $backup"
  if systemctl is-active --quiet "$unit"; then die "Unit remains active: $unit"; fi
 fi
done
# Preserve the original hierarchy for recovery, including configuration and secrets.
for path in "${present[@]}"; do
 destination="$backup$path"
 install -d -m 0700 "$(dirname "$destination")"
 mv -- "$path" "$destination" || die "Could not move $path; partial backup retained: $backup"
done
systemctl daemon-reload
for unit in "${units[@]}"; do
 if systemctl is-active --quiet "$unit"; then die "Unexpected active unit: $unit"; fi
 [[ $(systemctl show "$unit" -p LoadState --value) = not-found ]] || die "Another unit definition remains: $unit"
done
printf '\nHydraRoute Core removed.\nPrivate backup: %s\nOther applications, network settings and system account unchanged.\n' "$backup"
