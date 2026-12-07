# HydraRoute Core: installation and operation

[Русский](Quick-Start-RU) · [Releases](https://github.com/Xenofan-git/HydraRoute-Core/releases) · [README](https://github.com/Xenofan-git/HydraRoute-Core#readme)

Choose either native Debian/Ubuntu with systemd (including a system LXC container) or Docker Engine + Compose v2 on Linux. v1.0.2 targets AMD64 and ARM64. Do not share a data volume between Docker and the native installation.

## Native Linux or unprivileged LXC: one command

Run from the target system's interactive console or SSH session, **inside the guest** on Proxmox. You need systemd as PID 1, access to APT repositories and GitHub, and an unused port 17890. Use root directly in LXC or a sudo-enabled account on ordinary Linux. The installer installs missing prerequisites. Keep AppArmor on and do not switch to a privileged container. See the [LXC guide](https://github.com/Xenofan-git/HydraRoute-Core/blob/main/docs/INSTALL-LXC.md).

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

Select a private IPv4 address for HTTPS or choose `local` and use SSH forwarding. Use the default administrator `hydraroutecore` or choose your own. There is no default password: enter and confirm a password of 12–1024 bytes. Verify the displayed HTTPS fingerprint before signing in. On an existing install, choose a settings-preserving Core update, a clean reinstall with a private backup, or cancellation. Native web updates replace Core, not the modified Xray. Do not disable authorization or publicly expose the dashboard port. For native removal with a private backup, use the [native uninstall guide](https://github.com/Xenofan-git/HydraRoute-Core#readme); the Compose removal commands below are Docker-only.

Linux AMD64/ARM64, Docker Engine and Compose v2. The image contains Core and
the project-modified Xray 26.11.9 (4e91203), pinned by SHA-256 along with
its license, build manifest and corresponding source. It runs as UID/GID
10001 with a read-only root filesystem, no Linux capabilities, no privileged
mode and no host Docker socket. No systemd is required.

### Install: release archive or GHCR

The archive bootstrap selects the Docker Engine architecture, verifies the image archive and Compose bundle against SHA256SUMS, and requires no Go. It refuses to overwrite an existing Compose directory. The default directory is `$HOME/.local/share/hydraroute-core/docker`; set `HRCORE_DOCKER_DIR` to change it. For Host, replace the final `bash "$f"` with `bash "$f" --host-network`.

```bash
bash -c 'set -eu; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.2/docker-install.sh -o "$f"; bash "$f"'
```

For a direct GHCR install, verify the Compose bundle before unpacking it and pin the multi-platform index digest. Docker selects the AMD64 or ARM64 image. Check that the inspect output shows your architecture and source revision `69c51d29f3039ae6c20ee7e4b5ac4623badd3e17`. A digest identifies image content; it is not an independent publisher signature. For Host, use `bash install.sh --host-network` as the last command.

```bash
(
  set -eu
  umask 077
  base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.2
  dest="${HRCORE_DOCKER_DIR:-$HOME/.local/share/hydraroute-core/docker}"
  image=ghcr.io/xenofan-git/hydraroute-core@sha256:e6ed5216b526156bf2bb3b4a73a52b04eacc30879001535c7ed576641efa8aea
  test ! -e "$dest" && test ! -L "$dest"
  files=$(mktemp -d)
  stage=
  cleanup() { rm -rf -- "$files"; if [[ -n "$stage" ]]; then rm -rf -- "$stage"; fi; }
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  for name in SHA256SUMS docker-compose-bundle.tar.gz; do
    curl -fsSL --proto '=https' --proto-redir '=https' "$base/$name" -o "$files/$name"
  done
  expected=$(awk '$2=="docker-compose-bundle.tar.gz" {
    if (++count!=1 || length($1)!=64 || $1!~/^[0-9a-f]+$/) exit 2
    hash=$1
  } END {if (count!=1) exit 2; print hash}' "$files/SHA256SUMS")
  (cd "$files"; printf '%s  %s\n' "$expected" docker-compose-bundle.tar.gz | sha256sum -c -)
  docker pull "$image"
  case "$(docker info --format '{{.Architecture}}')" in
    x86_64|amd64) arch=amd64;;
    aarch64|arm64) arch=arm64;;
    *) echo "Unsupported Docker Engine architecture" >&2; exit 1;;
  esac
  actual=$(docker image inspect --format '{{.Os}}/{{.Architecture}} {{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
  printf '%s\n' "$actual"
  test "$actual" = "linux/$arch 69c51d29f3039ae6c20ee7e4b5ac4623badd3e17"
  parent=$(dirname -- "$dest")
  mkdir -p -- "$parent"
  stage=$(mktemp -d -- "$parent/.hrcore-ghcr.XXXXXXXX")
  tar -xzf "$files/docker-compose-bundle.tar.gz" -C "$stage" --no-same-owner
  for required in install.sh compose.yaml compose.host.yaml; do
    [[ -f "$stage/$required" && ! -L "$stage/$required" ]]
  done
  bash -n "$stage/install.sh"
  [[ ! -e "$stage/.env" && ! -L "$stage/.env" ]]
  printf 'HRCORE_IMAGE=%s\n' "$image" > "$stage/.env"
  mv -T -n -- "$stage" "$dest"
  if [[ -d "$stage" ]]; then
    echo "Installation directory appeared concurrently; no files replaced: $dest" >&2
    exit 1
  fi
  stage=
  cd "$dest"
  bash install.sh
)
```

If GHCR is unreachable, use the verified release archive. The originally published v1.0.2 bootstrap could leave a partial directory if extraction was interrupted. The prepared fix verifies the archive, extracts into a private sibling directory, then publishes the complete directory atomically without overwriting an existing path. The GHCR example also stages in a private sibling directory. If interrupted before the atomic rename, the final directory is absent and you can rerun the outer command. If the final path is present, preserve it and the data volume, compare its installer files with a newly verified bundle, and use `HRCORE_IMAGE=hydraroute-core:v1.0.2 bash install.sh` from that verified directory (add `--host-network` for Host). For GHCR use the digest saved in `.env`. If files are partial, prepare a verified bundle separately and inspect the existing volume before retrying. Never run two instances over one volume.

The installer prompts for an administrator and a confirmed password. There is no default password, existing credentials are preserved, and the installer reports the dashboard URL and certificate fingerprint.

Default bridge network publishes HTTPS on https://127.0.0.1:17890/ only.
For a trusted LAN, export `HR_PANEL_BIND_IP`, `HR_PANEL_HOST` and `HR_PANEL_PORT` before the archive one-liner, or place them in the verified bundle’s `.env` before the inner installer. Do not precreate the archive bootstrap destination. Use the actual private IPv4 of the host for both bind IP and panel host, and restrict LAN access with network rules. Match the host and verify the
self-signed certificate fingerprint. Save the selected network variables in the installed bundle’s `.env` without removing `HRCORE_IMAGE`. SSH port forwarding is recommended
for remote access. The certificate persists in the volume (365-day validity);
stop and back up the service before explicitly moving panel-tls aside to
regenerate it.

SOCKS5 and DNS retain their loopback-only boundary. In bridge mode, trusted
client containers can join the Core network namespace using
network_mode: "service:core" in the same project. Linux-only host networking
is available via `bash deploy/docker/install.sh --host-network`; the
default panel is https://127.0.0.1:17891/. Host mode uses the host network
stack and allows local host applications to use loopback SOCKS5/DNS, but
does not isolate networking from the host. Ensure ports are free and do not
run a conflicting native Core. For LAN HTTPS in Host, set `HR_PANEL_HOST` and `HR_PANEL_LISTEN_IP` to the same private host IPv4, choose a free `HR_PANEL_PORT` (normally 17891), and restrict access with host/network rules. Use SSH forwarding or a secured VPN/transport with explicit authentication/access controls for remote SOCKS5 clients; a home router next to Core cannot directly reach its loopback SOCKS5. Do not expose unauthenticated SOCKS5 to the internet.

Run Compose commands from the installed Compose directory (or deploy/docker for source builds) (use -f compose.host.yaml for
host mode). Named volume hydraroute-core_data stores the complete private
state, credentials, subscription encryption key, certificate, configuration
and GeoData; do not share it between running instances.

```bash
docker compose ps
docker compose logs -f core
docker compose restart core
docker compose stop
docker compose up -d --wait
```

### Updates, backup, restore and rollback

Updates replace the whole image. The panel disables the system update
agent in Docker. Stop the service and make a private backup before changing
images, using the same Compose project and file (`-f compose.host.yaml` for Host).
Keep the archive and its checksum private: the archive contains credentials and encryption material. Use a new filename for later backups; the command refuses to overwrite a file.

```bash
docker compose stop
(set -eC; umask 077; docker compose run --rm -T --no-deps --entrypoint tar core -C /var/lib/hydraroute -cpf - . > hydraroute-data.tar; sha256sum hydraroute-data.tar > hydraroute-data.tar.sha256)
docker compose up -d --wait
```

For restoration, use your own verified backup with its `.sha256` file and a compatible reviewed image. First restore to a fresh, separate Compose project and volume. The image may seed empty directories; the command refuses to overwrite existing files. Extraction preserves modes and runs as UID/GID 10001 without restoring archive ownership. The example uses Bridge with an unused local port and a certificate issued for 127.0.0.1; match the saved certificate SAN and use a trusted disposable network if restoring a LAN certificate. Restrict egress when restoring a real backup in a test environment, so saved subscriptions and proxies do not make unintended requests. Stop the test instance when checked and never start two processes using one volume.

```bash
# bridge recovery project; choose an unused port
(
  set -eu
  backup="$PWD/hydraroute-data.tar"
  compose=(docker compose -f compose.yaml -p hydraroute-restore)
  test -s "$backup"
  sha256sum -c "$backup.sha256"
  test -z "$("${compose[@]}" ps --status running -q core)"
  "${compose[@]}" run --rm -T --no-deps --entrypoint sh core \
    -c 'set -eu; cd /var/lib/hydraroute; test -z "$(find . -mindepth 1 ! -type d -print -quit)"; tar --no-same-owner -xpf -' < "$backup"
  HR_PANEL_BIND_IP=127.0.0.1 HR_PANEL_HOST=127.0.0.1 HR_PANEL_PORT=27890 "${compose[@]}" up -d --wait
)
```

Verify login, certificate fingerprint, settings and traffic. For an update, verify/load the new release archive or choose a reviewed registry digest, set `HRCORE_IMAGE` in `.env`, and run `docker compose up -d --wait` using the same network mode. For rollback, back up current state, select the previous verified image/digest and recreate. If state is incompatible, do not point the earlier image at the active volume: restore the pre-update backup separately, verify, then switch. There is no earlier official Docker image baseline for v1.0.2.

`docker compose down` removes containers and keeps the data volume.
`docker compose down -v` also permanently removes that volume, including configuration, credentials and keys; use it only after backing up and confirming the correct Compose project. Optional external SmartDNS is not bundled. Provider-specific connectivity and host-interface operations are outside the initial Docker CI smoke tests.

## What this guide does not certify

[v1.0.2 Docker CI](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078855) runs Bridge and Host checks on both architectures in controlled environments. A verified image, HTTPS and SOCKS5 do not stand in for full restore, web update, DNS/GeoData or failure-recovery acceptance on your host. External SmartDNS is not included. Live XDrive cloud credentials and service calls are outside the acceptance scope unless separately authorized. Do not weaken container security to pass installation.
