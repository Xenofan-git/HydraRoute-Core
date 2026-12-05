#!/bin/bash
# Keep the body in the README's self-contained bootstrap command in sync.
set -eu
export PATH="$PATH:/usr/sbin:/sbin"
admin=()
if (( EUID != 0 )); then admin=(sudo); fi
if [[ $(cat /proc/1/comm) != systemd ]]; then
  echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2
  exit 1
fi
missing=()
for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do
  command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}")
done
[[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates)
if (( ${#missing[@]} )); then
  "${admin[@]}" apt-get update
  "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"
fi
f=$(mktemp)
trap "rm -f -- $(printf %q "$f")" EXIT
curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"
"${admin[@]}" bash "$f"
