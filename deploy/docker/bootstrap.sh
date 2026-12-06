#!/bin/bash
set -euo pipefail
umask 077
version=v1.0.2
base="https://github.com/Xenofan-git/HydraRoute-Core/releases/download/$version"
case "${1:-}" in ""|--host-network) ;; *) echo "Usage: $0 [--host-network]" >&2; exit 1;; esac
test "$#" -le 1
for cmd in docker curl sha256sum tar awk mktemp; do command -v "$cmd" >/dev/null || { echo "Missing dependency: $cmd" >&2; exit 1; }; done
docker info >/dev/null
docker compose version >/dev/null
case "$(docker info --format '{{.Architecture}}')" in
 x86_64|amd64) arch=amd64;;
 aarch64|arm64) arch=arm64;;
 *) echo "Unsupported Docker server architecture" >&2; exit 1;;
esac
dest="${HRCORE_DOCKER_DIR:-$HOME/.local/share/hydraroute-core/docker}"
if [[ -e "$dest" || -L "$dest" ]]; then echo "Existing installation directory: $dest. Preserve it and follow the Docker update guide." >&2; exit 1; fi
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
fetch(){ curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --connect-timeout 15 --max-time 300 "$base/$1" -o "$work/$1"; }
fetch SHA256SUMS
for f in "hydraroute-core-docker-$arch.tar.gz" docker-compose-bundle.tar.gz; do
 fetch "$f"
 sum=$(awk -v n="$f" '$2==n{if(++c!=1||length($1)!=64||$1!~/^[0-9a-f]+$/)exit 2;h=$1}END{if(c!=1)exit 2;print h}' "$work/SHA256SUMS")
 (cd "$work"; printf '%s  %s\n' "$sum" "$f" | sha256sum -c -)
done
docker load -i "$work/hydraroute-core-docker-$arch.tar.gz"
# Archives are exported from the accepted CI image with an explicit release tag.
image="hydraroute-core:$version"
test "$(docker image inspect --format '{{.Architecture}}' "$image")" = "$arch"
test "$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image")" = "$version"
mkdir -p "$(dirname "$dest")"
mkdir -m 700 "$dest"
tar -xzf "$work/docker-compose-bundle.tar.gz" -C "$dest" --no-same-owner
printf 'Compose directory: %s\n' "$dest"
cd "$dest"
export HRCORE_IMAGE="$image"
bash install.sh "$@"
