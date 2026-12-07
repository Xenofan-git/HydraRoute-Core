#!/bin/bash
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
[[ ${GITHUB_ACTIONS:-} = true && ${RUNNER_ENVIRONMENT:-} = github-hosted && $EUID = 0 && $(uname -m) = aarch64 ]]
project=hr102-closing-recovery
[[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$project")" ]]
[[ -z "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]]
ns=hr102reco; va=hrr-local; vb=hrr-fixture
! ip netns list | grep -qw "$ns"
! ip link show "$va" >/dev/null 2>&1
! ip link show "$vb" >/dev/null 2>&1
# Disposable hosted runner only; protect its own DNS and pre-existing routes.
test -z "$(ip -4 route show exact 1.1.1.1/32)"
! grep -Eq '^nameserver[[:space:]]+1[.]1[.]1[.]1([[:space:]]|$)' /etc/resolv.conf
if command -v resolvectl >/dev/null; then ! resolvectl dns | grep -qw '1.1.1.1'; fi
d=$(mktemp -d)
port=17907
c=(docker compose --project-name "$project" -f "$d/compose.yaml")
fpid=
cleanup(){
    set +e
    if [[ -n "$fpid" ]]; then kill "$fpid" 2>/dev/null; wait "$fpid" 2>/dev/null; fi
    "${c[@]}" down -v --remove-orphans >&2
    ip route del 1.1.1.1/32 via 10.77.66.2 dev "$va" 2>/dev/null
    ip route del blackhole 1.1.1.1/32 metric 42760 2>/dev/null
    ip netns del "$ns" 2>/dev/null
    ip link del "$va" 2>/dev/null
    rm -rf "$d"
}
trap cleanup EXIT
cat >"$d/compose.yaml" <<'YAML'
services:
  core:
    image: hydraroute-core:v1.0.2
    init: true
    user: "10001:10001"
    restart: unless-stopped
    stop_grace_period: 30s
    network_mode: host
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs:
      - /tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777
    environment:
      HR_PANEL_HOST: 127.0.0.1
      HR_PANEL_PORT: 17907
      HR_PANEL_LISTEN_IP: 127.0.0.1
    volumes:
      - data:/var/lib/hydraroute
volumes:
  data:
YAML
docker image inspect hydraroute-core:v1.0.2 --format 'IMAGE={{.Id}} ARCH={{.Architecture}}'
ip netns add "$ns"
ip link add "$va" type veth peer name "$vb" netns "$ns"
ip address add 10.77.66.1/24 dev "$va"
ip link set "$va" up
ip -n "$ns" addr add 10.77.66.2/24 dev "$vb"
ip -n "$ns" link set lo up
ip -n "$ns" link set "$vb" up
# Internal DNS fixture uses a public-class address so the production direct
# WAN monitor uses its genuine address checks. This namespace has no default
# route or connection to any external service, and slirp egress is disabled.
ip -n "$ns" addr add 1.1.1.1/32 dev lo
ip route add blackhole 1.1.1.1/32 metric 42760
ip route add 1.1.1.1/32 via 10.77.66.2 dev "$va"
test -z "$(ip -n "$ns" route show default)"
ip netns exec "$ns" python3 "$here/fixture.py" "$d" >"$d/fixtures.log" 2>&1 &
fpid=$!
pass=$(openssl rand -hex 24)
printf '%s\n' "$pass" | "${c[@]}" run --rm -T --no-deps core init hydraroutecore >/dev/null
vol="${project}_data"
mp=$(docker volume inspect "$vol" -f '{{.Mountpoint}}')
install -m 600 -o 10001 -g 10001 "$here/xray.json" "$mp/config/xray.json"
"${c[@]}" up -d --wait --wait-timeout 120
cid=$("${c[@]}" ps -q core)
docker exec "$cid" sha256sum /usr/local/libexec/hydraroute/{hrapi,xray}
docker exec "$cid" cat /var/lib/hydraroute/panel-tls/cert.pem >"$d/cert.pem"
printf '%s\n' "$pass" | python3 "$here/probe.py" "$d" "$cid" "$port" "$mp" "$ns" "$vb"
unset pass
