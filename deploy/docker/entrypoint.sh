#!/bin/sh
set -eu
umask 077
root=/var/lib/hydraroute
bin=/usr/local/libexec/hydraroute
state="$root/state"
tls="$root/panel-tls"
die(){ printf '%s\n' "HydraRoute Docker: $*" >&2; exit 1; }
[ "$(id -u)" = 10001 ] || die "Run as UID 10001, not root"
[ -d "$root" ] && [ -w "$root" ] && [ ! -L "$root" ] || die "Persistent volume must be writable by UID 10001"
[ "$(stat -c '%u:%a' "$root")" = 10001:700 ] || die "Persistent volume must be owned by UID 10001 with mode 0700"
# A named volume may belong to only one running Core. Never run two instances over it.
exec 9>"$root/.container.lock"
flock -n 9 || die "This data volume is already in use"
mkdir -p "$state/geo-assets" "$root/config"
for dir in "$state" "$state/geo-assets" "$root/config"; do
 [ ! -L "$dir" ] && [ "$(stat -c '%u:%a' "$dir")" = 10001:700 ] || die "Unsafe volume directory: $dir"
done
case "${1:-run}" in
 check-account)
  [ "$#" -eq 1 ] || die "Unexpected command arguments"
  account="$state/auth/credentials.json"
  if [ ! -e "$account" ] && [ ! -L "$account" ]; then exit 3; fi
  [ -f "$account" ] && [ ! -L "$account" ] && [ "$(stat -c '%u:%a' "$account")" = 10001:600 ] || die "Unsafe administrator credential file"
  exit 0
  ;;
 init)
  [ "$#" -le 2 ] || die "Usage: init [username]; supply password on stdin"
  exec "$bin/hrapi" -auth-init -auth-user "${2:-hydraroutecore}" -state-dir "$state"
  ;;
 run)
  [ "$#" -le 1 ] || die "Unexpected command arguments"
  ;;
 *) die "Use check-account, init [username] or run";;
esac
[ -f "$state/auth/credentials.json" ] && [ ! -L "$state/auth/credentials.json" ] || die "Initialize administrator first: docker compose run --rm -T core init"
host=${HR_PANEL_HOST:-127.0.0.1}
port=${HR_PANEL_PORT:-17890}
case "$host" in ''|*[!A-Za-z0-9.-]*|[-.]*|*.) die "HR_PANEL_HOST must be an IPv4 address or DNS name";; esac
case "$port" in ''|*[!0-9]*) die "Invalid HTTPS port";; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || die "HTTPS port must be 1024–65535"
# Bridge uses its real interface address (no wildcard or relaxation of Core's API boundary).
address=${HR_PANEL_LISTEN_IP:-}
if [ -z "$address" ]; then
 address=$(ip -4 -o addr show dev eth0 scope global | awk '{sub(/\/.*/,"",$4); print $4}')
fi
case "$address" in ''|*[!0-9.]*|0.0.0.0) die "Set a specific IPv4 listen address";; esac
[ "$address:$port" != "127.0.0.1:17890" ] || die "HTTPS cannot overlap the loopback HTTP health listener; use another port"
if [ ! -e "$tls" ] && [ ! -L "$tls" ]; then
 tmp=$(mktemp -d "$root/.panel-tls.XXXXXXXX")
 trap 'rm -rf -- "$tmp"' EXIT HUP INT TERM
 case "$host" in *[!0-9.]*) san="DNS:$host";; *) san="IP:$host";; esac
 openssl req -x509 -newkey rsa:2048 -sha256 -nodes -days 365 \
   -subj "/CN=$host" -addext "subjectAltName=$san" -addext "extendedKeyUsage=serverAuth" \
   -keyout "$tmp/key.pem" -out "$tmp/cert.pem" 2>/dev/null
 chmod 0600 "$tmp/key.pem"
 mv -T "$tmp" "$tls"
 trap - EXIT HUP INT TERM
fi
[ -d "$tls" ] && [ ! -L "$tls" ] && [ "$(stat -c '%u:%a' "$tls")" = 10001:700 ] || die "Unsafe TLS directory"
for f in "$tls/key.pem" "$tls/cert.pem"; do
 [ -f "$f" ] && [ ! -L "$f" ] || die "Missing or unsafe TLS file"
done
[ "$(stat -c '%u:%a' "$tls/key.pem")" = 10001:600 ] || die "TLS private key must be private"
printf 'Panel: https://%s:%s/\n' "$host" "$port"
openssl x509 -in "$tls/cert.pem" -noout -fingerprint -sha256 -dates
# Core itself verifies certificate expiry, SAN, exact authority and Origin.
exec "$bin/hrapi" -container -listen 127.0.0.1:17890 \
 -https-listen "$address:$port" -https-authority "$host:$port" \
 -https-cert "$tls/cert.pem" -https-key "$tls/key.pem" \
 -state-dir "$state" -xray "$bin/xray" -config "$root/config/xray.json" \
 -restore-config=true -autostart -refresh-interval=6h -retry-min=30s -retry-max=15m
