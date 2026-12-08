#!/bin/bash
set -euo pipefail
umask 077
version=v1.0.3
base="https://github.com/Xenofan-git/HydraRoute-Core/releases/download/$version"
case "${1:-}" in ""|--host-network) ;; *) echo "Usage: $0 [--host-network]" >&2; exit 1;; esac
test "$#" -le 1
die(){ printf 'ERROR: %s\n' "$*" >&2; exit 1; }
# Cloud-init and minimal non-login shells may omit HOME. Resolve the effective
# account rather than guessing /root or using the invoking user's directory.
ensure_home(){
 if [[ -z "${HOME:-}" ]]; then
  local entry
  entry=$(getent passwd "$EUID") || die 'Cannot resolve the current account home.'
  IFS=: read -r _ _ _ _ _ HOME _ <<<"$entry"
 fi
 [[ "$HOME" = /* && -d "$HOME" ]] || die 'Current account HOME is not an existing absolute directory.'
 export HOME
}
ensure_home
# Refuse existing project directories before package installation or image load.
dest="${HRCORE_DOCKER_DIR:-$HOME/.local/share/hydraroute-core/docker}"
if [[ -e "$dest" || -L "$dest" ]]; then echo "Existing installation directory: $dest. Preserve it and follow the Docker update guide." >&2; exit 1; fi

installed(){ [[ "$(dpkg-query -W -f='${db:Status-Status}' "$1" 2>/dev/null || true)" = installed ]]; }
platform(){
 [[ -r /etc/os-release ]] || die 'Cannot detect Linux distribution.'
 . /etc/os-release
 case "${ID:-}:${VERSION_ID:-}" in
  debian:13) distro_compose=docker-compose; distro_engine=(docker.io docker-cli);;
  ubuntu:24.04|ubuntu:26.04) distro_compose=docker-compose-v2; distro_engine=(docker.io);;
  *) die 'Automatic Docker package setup supports Debian 13 and Ubuntu 24.04/26.04. Install Docker Engine and Compose v2 manually on other systems.';;
 esac
 case "$(dpkg --print-architecture)" in amd64|arm64) ;; *) die 'Unsupported package architecture';; esac
}
apt_install(){
 local -a admin=()
 local policy=$1; shift
 if (( EUID != 0 )); then command -v sudo >/dev/null || die 'Root or sudo is required to install missing packages.'; admin=(sudo); fi
 "${admin[@]}" apt-get update
 # Only install the requested packages and dependencies; never run upgrade,
 # remove, autoremove or change repositories. A fresh host can require
 # synchronized library updates (e.g. curl/libcurl on Ubuntu cloud images).
 local plan
 plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install "$@") || die 'APT cannot install the required packages without removals.'
 printf '%s\n' "$plan"
 if grep -Eq '^Remv |^Purg |[1-9][0-9]* downgraded' <<<"$plan"; then
  die 'APT would remove or downgrade packages. Review the package plan manually.'
 fi
 # When an engine already exists, even dependency upgrades may restart it.
 # Do not change any installed package in that case.
 if [[ "$policy" = existing ]] && grep -Eq '^Inst [^ ]+ \[' <<<"$plan"; then
  die 'Existing Docker: APT would upgrade installed packages. Prepare dependencies manually.'
 fi
 "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install "$@"
}
prepare_docker(){
 local -a missing=()
 local pair
 # A fully provisioned host follows the original path, including a working
 # rootless/remote engine. It does not need APT, systemd or root.
 for pair in curl:curl sha256sum:coreutils tar:tar gzip:gzip awk:mawk mktemp:coreutils mv:coreutils dirname:coreutils mkdir:coreutils rm:coreutils; do
  command -v "${pair%%:*}" >/dev/null || missing+=("${pair#*:}")
 done
 if [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then missing+=(ca-certificates); fi
 if (( ${#missing[@]} )); then
  platform
  local policy=fresh
  if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then policy=existing; fi
  apt_install "$policy" "${missing[@]}"
 fi
 if ! command -v docker >/dev/null; then
  platform
  [[ -z "${DOCKER_HOST:-}${DOCKER_CONTEXT:-}${DOCKER_CONFIG:-}" ]] || die 'Custom Docker endpoint configured; install the matching client manually.'
  # A fresh host only. Never take over an existing container runtime or an
  # installation whose CLI is missing. Do not purge any packages or data.
  local pkg
  for pkg in docker.io docker-ce docker-ce-cli docker-cli docker-compose docker-compose-v2 docker-compose-plugin podman-docker containerd containerd.io runc; do
   ! installed "$pkg" || die "Existing runtime package $pkg; repair/install Docker manually."
  done
  [[ ! -e /var/lib/docker && ! -e /var/lib/containerd && ! -e /etc/docker && ! -S /var/run/docker.sock && ! -e "$HOME/.local/share/docker" && ! -e "$HOME/.docker" ]] || die 'Existing Docker/runtime data found; automatic installation refused.'
  ! command -v dockerd >/dev/null || die 'An existing Docker daemon binary was found; repair the installation manually.'
  [[ "$(cat /proc/1/comm)" = systemd ]] || die 'Fresh Docker installation requires a Linux host with systemd. Do not run this inside an ordinary container.'
  if (( EUID != 0 )); then
   command -v sudo >/dev/null || die 'Run as root or install sudo.'
   printf '%s\n' 'Docker is absent. Installing the system engine with sudo; the new Compose project will belong to root.'
   exec sudo -H --preserve-env=HRCORE_DOCKER_DIR,HR_PANEL_HOST,HR_PANEL_PORT,HR_PANEL_BIND_IP,HR_PANEL_LISTEN_IP,HRCORE_IMAGE bash "$0" "$@"
  fi
  printf '%s\n' 'Installing Docker Engine and Compose from the existing distribution APT repositories.'
  apt_install fresh "${distro_engine[@]}" "$distro_compose"
  systemctl enable --now docker.service
 fi
 docker info >/dev/null || die 'Docker is installed but its daemon is unavailable or access was denied. Check the existing service/context and permissions; it was not restarted or replaced.'
 if ! docker compose version >/dev/null 2>&1; then
  platform
  [[ -z "${DOCKER_HOST:-}${DOCKER_CONTEXT:-}" && "$(docker context show)" = default ]] || die 'Custom Docker context; install the matching Compose plugin manually.'
  local compose_pkg
  if installed docker-ce-cli; then compose_pkg=docker-compose-plugin
  elif installed docker.io || installed docker-cli; then compose_pkg="$distro_compose"
  else die 'Unrecognized Docker installation; install the matching Compose plugin manually.'
  fi
  apt_install existing "$compose_pkg"
 fi
 docker compose version >/dev/null || die 'Docker Compose plugin is unavailable.'
 local compose_help
 compose_help=$(docker compose up --help) || die 'Docker Compose is not functional.'
 [[ "$compose_help" == *--wait* && "$compose_help" == *--wait-timeout* ]] || die 'Docker Compose must support up --wait and --wait-timeout. Upgrade the plugin manually.'
}
prepare_docker "$@"
case "$(docker info --format '{{.Architecture}}')" in
 x86_64|amd64) arch=amd64;;
 aarch64|arm64) arch=arm64;;
 *) die 'Unsupported Docker server architecture';;
esac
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
# GNU mv releases differ in whether a no-clobber refusal returns 0 or 1.
if ! mv -T -n -- "$stage" "$dest"; then
 if [[ -e "$dest" || -L "$dest" ]]; then
  die "Installation directory appeared concurrently; no files replaced: $dest"
 fi
 die "Cannot move the verified Compose directory into place: $dest"
fi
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
