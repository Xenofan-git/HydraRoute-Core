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
case "${1:-}" in
 "") ;;
 --check) mode=check;;
 --yes) mode=yes;;
 -h|--help) usage; exit 0;;
 *) usage; die "Unknown option: $1";;
esac
(($# <= 1)) || die "Too many arguments"
[[ $EUID = 0 ]] || die "Run as root or use sudo"
[[ $(cat /proc/1/comm) = systemd ]] || die "A running systemd system is required"
systemctl show -p Version --value >/dev/null || die "Cannot connect to systemd"
for c in systemctl flock mountpoint install mktemp mv; do command -v "$c" >/dev/null || die "Required command missing: $c"; done
lib=/usr/local/libexec/hydraroute
state=/var/lib/hydraroute
units=(hydraroute-core.service hydraroute-update.service)
paths=("$lib" "$state" /etc/systemd/system/hydraroute-core.service /etc/systemd/system/hydraroute-update.service /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service.d /etc/sysusers.d/hydraroute-core.conf)
present=()
loaded=()
preflight() {
 present=()
 loaded=()
 for path in "${paths[@]}"; do
  [[ ! -L "$path" ]] || die "Unexpected symbolic link: $path; inspect manually"
  if [[ -e "$path" ]]; then
   mountpoint -q "$path" && die "Refusing to move mounted path: $path"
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
  loaded+=("$unit")
 done
 # No unknown custom drop-ins: avoid breaking independently administered instances.
 for dir in /etc/systemd/system/hydraroute-core.service.d /etc/systemd/system/hydraroute-update.service.d; do
  [[ ! -d "$dir" ]] || for entry in "$dir"/* "$dir"/.[!.]* "$dir"/..?*; do
   [[ -e "$entry" || -L "$entry" ]] || continue
   case "$entry" in
    /etc/systemd/system/hydraroute-core.service.d/80-lan-panel.conf|/etc/systemd/system/hydraroute-core.service.d/80-lan-panel.conf.disabled) [[ -f "$entry" && ! -L "$entry" ]] || die "Unexpected drop-in: $entry";;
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
exec 9>/run/lock/hydraroute-install.lock
flock -n 9 || die "Another installer or uninstaller is running"
preflight
base=/var/backups/hydraroute
[[ ! -L "$base" ]] || die "Backup directory is a symbolic link"
install -d -m 0700 -o root -g root "$base"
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
