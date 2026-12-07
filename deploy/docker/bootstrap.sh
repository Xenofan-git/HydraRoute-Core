#!/bin/bash
set -euo pipefail
umask 077
version=v1.0.2
base="https://github.com/Xenofan-git/HydraRoute-Core/releases/download/$version"
case "${1:-}" in ""|--host-network) ;; *) echo "Usage: $0 [--host-network]" >&2; exit 1;; esac
test "$#" -le 1
for cmd in docker curl sha256sum tar awk mktemp mv; do command -v "$cmd" >/dev/null || { echo "Missing dependency: $cmd" >&2; exit 1; }; done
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
stage=
cleanup(){ rm -rf -- "$work"; if [[ -n "$stage" ]]; then rm -rf -- "$stage"; fi; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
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
# Extract on the destination filesystem, but never into the final directory.
# A failed/exited extraction leaves no partially installed Compose project.
parent=$(dirname -- "$dest")
mkdir -p -- "$parent"
stage=$(mktemp -d -- "$parent/.hrcore-bootstrap.XXXXXXXX")
tar -xzf "$work/docker-compose-bundle.tar.gz" -C "$stage" --no-same-owner
for required in install.sh compose.yaml compose.host.yaml; do
 [[ -f "$stage/$required" && ! -L "$stage/$required" ]] || { echo "Incomplete Compose bundle: $required" >&2; exit 1; }
done
bash -n "$stage/install.sh"
mv -T -n -- "$stage" "$dest"
if [[ -d "$stage" ]]; then
 echo "Installation directory appeared concurrently; no files replaced: $dest" >&2
 exit 1
fi
stage=
printf 'Compose directory (archive fully verified): %s\n' "$dest"
printf 'If interrupted, resume in this verified directory by running: cd %q && HRCORE_IMAGE=%q bash install.sh' "$dest" "$image"
printf ' %q' "$@"
printf '\n'
cd "$dest"
export HRCORE_IMAGE="$image"
bash install.sh "$@"
