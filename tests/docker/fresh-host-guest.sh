#!/bin/bash
# Runs only in the disposable CI-created VM, never on a production host.
set -euo pipefail
test "$(hostname -s)" = hrcore-docker-qa
test "$(systemd-detect-virt)" = qemu || test "$(systemd-detect-virt)" = kvm
test "$EUID" = 0
cd /var/tmp/hrcore-docker-qa
export DEBIAN_FRONTEND=noninteractive
if [[ "$(uname -m)" = aarch64 ]]; then
 export HRCORE_TEST_INTERACTIVE_TIMEOUT=2700
fi
printf 'Guest booted: %s kernel=%s\n' "$(uname -m)" "$(uname -r)"
cat /etc/os-release
export HRCORE_DOCKER_DIR=/var/tmp/hrcore-docker-project
export HR_PANEL_HOST=127.0.0.1
export HR_PANEL_BIND_IP=127.0.0.1
export HR_PANEL_LISTEN_IP=127.0.0.1
diagnostics(){
 rc=$?
 if (( rc != 0 )); then
  printf 'FRESH_HOST_FAILURE rc=%s\n' "$rc" >&2
  systemctl status docker containerd --no-pager -l || true
  if command -v docker >/dev/null; then
   docker ps -a || true
   docker compose -f "$HRCORE_DOCKER_DIR/compose.yaml" ps || true
  fi
 fi
}
trap diagnostics EXIT
mode=$(cat mode)
case "$mode" in
 bridge) export HR_PANEL_PORT=17890; file=compose.yaml;;
 host) export HR_PANEL_PORT=17891; file=compose.host.yaml;;
 *) exit 2;;
esac
! command -v docker >/dev/null
test ! -e /var/lib/docker
# Exercise the exact launcher prefix even if a cloud image includes curl.
# Removal is confined to this fresh disposable VM.
if command -v curl >/dev/null; then apt-get -y remove curl; fi
! command -v curl >/dev/null
echo CLEAN_HOST_WITHOUT_DOCKER_OR_CURL
# The launcher is the README command with only its final installer retrieval
# substituted by the checked-out candidate; released payloads are downloaded
# by the real bootstrap over HTTPS and verified normally.
if [[ $(cat run-as) = sudo ]]; then
  useradd -m -s /bin/bash hrcoreqa
  printf '%s\n' 'hrcoreqa ALL=(ALL) NOPASSWD: ALL' >/etc/sudoers.d/99-hrcore-qa
  chmod 0440 /etc/sudoers.d/99-hrcore-qa
  python3 interactive-install.py --docker sudo --preserve-env=HRCORE_DOCKER_DIR,HR_PANEL_HOST,HR_PANEL_BIND_IP,HR_PANEL_LISTEN_IP,HR_PANEL_PORT -H -u hrcoreqa bash launcher.sh
else
  env -u HOME python3 interactive-install.py --docker bash launcher.sh
fi
echo FRESH_HOST_INSTALLER_EXIT_OK
command -v curl
systemctl is-active --quiet docker
docker info --format '{{.Architecture}}'
docker compose version
c=(docker compose -f "$HRCORE_DOCKER_DIR/$file")
"${c[@]}" ps
cid=$("${c[@]}" ps -q core)
test -n "$cid"
test "$(docker inspect -f '{{.State.Health.Status}}' "$cid")" = healthy
test "$(docker inspect -f '{{.HostConfig.Privileged}}' "$cid")" = false
test "$(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' "$cid")" = true
docker exec "$cid" sha256sum /usr/local/libexec/hydraroute/hrapi /usr/local/libexec/hydraroute/xray >elf-sha.txt
grep -Fx "$(cat expected-core)  /usr/local/libexec/hydraroute/hrapi" elf-sha.txt
grep -Fx "$(cat expected-xray)  /usr/local/libexec/hydraroute/xray" elf-sha.txt
docker exec "$cid" cat /var/lib/hydraroute/panel-tls/cert.pem >panel.pem
test "$(curl --noproxy '*' --cacert panel.pem -sS -o /dev/null -w '%{http_code}' "https://127.0.0.1:$HR_PANEL_PORT/login")" = 200
test "$(curl --noproxy '*' --cacert panel.pem -sS -o /dev/null -w '%{http_code}' "https://127.0.0.1:$HR_PANEL_PORT/v1/runtime")" = 401
docker exec "$cid" cat /var/lib/hydraroute/state/auth/credentials.json | python3 -c 'import json,sys; assert json.load(sys.stdin)["username"]=="hydraroutecore"'
before=$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' "$cid")
dockerd_pid=$(systemctl show docker -p MainPID --value)
if bash launcher.sh; then echo 'Repeated bootstrap unexpectedly accepted existing directory' >&2; exit 1; fi
test "$before" = "$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' "$cid")"
test "$dockerd_pid" = "$(systemctl show docker -p MainPID --value)"
echo FRESH_HOST_REPEAT_PRESERVED
"${c[@]}" down -v
echo FRESH_HOST_ACCEPTANCE_PASS
