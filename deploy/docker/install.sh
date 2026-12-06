#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
file=compose.yaml
case "${1:-}" in
 "") ;;
 --host-network) file=compose.host.yaml;;
 *) echo "Usage: $0 [--host-network]" >&2; exit 1;;
esac
test "$#" -le 1
docker info >/dev/null
compose=(docker compose -f "$file")
"${compose[@]}" config --quiet
image=$("${compose[@]}" config --images)
test -n "$image"
if ! docker image inspect "$image" >/dev/null 2>&1; then
 if [[ "$image" = hydraroute-core:local ]]; then
  bash build.sh "$image"
 else
  "${compose[@]}" pull core
 fi
fi
if [[ -n "$("${compose[@]}" ps --status running -q core)" ]]; then
 echo "Core is already running. Settings were not changed."
 exit 0
fi
if [[ "$image" = hydraroute-core:local ]]; then
 expected=$(git rev-parse HEAD)
 actual=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
 if [[ "$actual" != "$expected" ]]; then
  echo "The local image belongs to a different source revision. Run bash build.sh hydraroute-core:local explicitly." >&2
  exit 1
 fi
fi
if "${compose[@]}" run --rm -T --no-deps core check-account; then
 echo "Existing administrator and settings will be retained."
else
 rc=$?
 if [[ "$rc" != 3 ]]; then
  echo "Cannot validate the data volume; no account was overwritten." >&2
  exit "$rc"
 fi
 read -r -p 'Administrator [hydraroutecore]: ' user </dev/tty
 user="${user:-hydraroutecore}"
 read -r -s -p 'Password (12–1024 bytes): ' password </dev/tty; echo
 read -r -s -p 'Confirm password: ' confirmation </dev/tty; echo
 trap 'unset password confirmation' EXIT
 [[ "$password" = "$confirmation" ]] || { echo "Passwords do not match." >&2; exit 1; }
 printf '%s\n' "$password" | "${compose[@]}" run --rm -T --no-deps core init "$user"
 unset password confirmation
 trap - EXIT
 printf 'Administrator: %s\n' "$user"
fi
"${compose[@]}" up -d --wait --wait-timeout 120
host=$("${compose[@]}" exec -T core printenv HR_PANEL_HOST)
port=$("${compose[@]}" exec -T core printenv HR_PANEL_PORT)
printf '\nPanel: https://%s:%s/\n' "$host" "$port"
"${compose[@]}" exec -T core openssl x509 -in /var/lib/hydraroute/panel-tls/cert.pem -noout -fingerprint -sha256 -dates
"${compose[@]}" ps core
