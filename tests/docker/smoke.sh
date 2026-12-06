#!/bin/bash
# Real Docker Engine acceptance. Use a dedicated test runner, not a production host.
set -euo pipefail
cd "$(dirname "$0")/../.."
mode="${1:-bridge}"
export HRCORE_IMAGE="${HRCORE_IMAGE:-hydraroute-core:ci}"
export HR_PANEL_HOST=127.0.0.1 HR_PANEL_BIND_IP=127.0.0.1 HR_PANEL_LISTEN_IP=127.0.0.1
case "$mode" in
 bridge) file=deploy/docker/compose.yaml; export HR_PANEL_PORT=17890;;
 host) file=deploy/docker/compose.host.yaml; export HR_PANEL_PORT=17891;;
 *) echo "Invalid network mode" >&2; exit 1;;
esac
project="hrcore-docker-ci-$mode-${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
compose=(docker compose -p "$project" -f "$file")
tmp=$(mktemp -d)
fixture="$project-vless-fixture"
cleanup(){
 rc=$?
 trap - EXIT
 if ((rc!=0)); then
  "${compose[@]}" ps -a >&2 || true
  "${compose[@]}" logs --no-color --tail=80 core >&2 || true
  docker logs --tail 30 "$fixture" >&2 || true
 fi
 docker rm -f "$fixture" >/dev/null 2>&1 || true
 "${compose[@]}" down -v --remove-orphans >/dev/null || true
 rm -rf -- "$tmp"
 exit "$rc"
}
trap cleanup EXIT
"${compose[@]}" config --quiet
# Empty volume must not start with a default account or accept a weak password.
if "${compose[@]}" run --rm -T --no-deps core run; then echo "Unprovisioned start accepted"; exit 1; fi
if printf '%s\n' short | "${compose[@]}" run --rm -T --no-deps core init; then echo "Weak password accepted"; exit 1; fi
password='fixture-only-pass-2026'
printf '%s\n' "$password" | "${compose[@]}" run --rm -T --no-deps core init dockerlab
"${compose[@]}" run --rm -T --no-deps core check-account
if printf '%s\n' 'another-fixture-password' | "${compose[@]}" run --rm -T --no-deps core init dockerlab; then echo "Existing account replaced"; exit 1; fi
"${compose[@]}" up -d --wait --wait-timeout 120
cid=$("${compose[@]}" ps -q core)
test -n "$cid"
docker inspect "$cid" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];h=d["HostConfig"];assert d["Config"]["User"]=="10001:10001";assert h["ReadonlyRootfs"] and not h["Privileged"] and "ALL" in h["CapDrop"] and h["Init"];assert any("no-new-privileges" in x for x in h["SecurityOpt"]);assert all(m["Type"]=="volume" and m["Destination"]=="/var/lib/hydraroute" or m["Type"]=="tmpfs" and m["Destination"]=="/tmp" for m in d["Mounts"]);assert h["NetworkMode"]=="host" if sys.argv[1]=="host" else h["NetworkMode"]!="host";print("Container isolation PASS")' "$mode"
# Running Core must retain the volume lock across exec.
if "${compose[@]}" run --rm -T --no-deps core check-account; then echo "Concurrent volume access accepted"; exit 1; fi
"${compose[@]}" exec -T core cat /var/lib/hydraroute/panel-tls/cert.pem > "$tmp/cert.pem"
url="https://127.0.0.1:$HR_PANEL_PORT"
http(){ curl --noproxy '*' --cacert "$tmp/cert.pem" --max-time 90 "$@"; }
expect(){ local code=$1; shift; local got; got=$(http -sS -o "$tmp/reply" -w '%{http_code}' "$@"); [[ "$got" = "$code" ]] || { echo "Expected HTTP $code, got $got"; cat "$tmp/reply"; exit 1; }; }
login(){
 expect 200 -c "$tmp/cookies" -H "Origin: $url" -H 'Content-Type: application/json' --data '{"username":"dockerlab","password":"fixture-only-pass-2026"}' "$url/auth/login"
 grep -q $'\tTRUE\t' "$tmp/cookies"
}
auth(){ http -fsS -b "$tmp/cookies" -H "Origin: $url" -H 'Content-Type: application/json' "$@"; }
expect 200 "$url/login"
expect 401 "$url/v1/runtime"
expect 401 "$url/healthz"
expect 403 -H 'Host: bad.invalid' "$url/login"
expect 403 -H 'Origin: https://bad.invalid' -H 'Content-Type: application/json' --data '{"username":"dockerlab","password":"fixture-only-pass-2026"}' "$url/auth/login"
login
auth "$url/v1/panel/update" | python3 -c 'import json,sys;d=json.load(sys.stdin);assert d["phase"]=="container" and not d["ready"]'
expect 409 -b "$tmp/cookies" -H "Origin: $url" -H 'Content-Type: application/json' --data '{"action":"check"}' "$url/v1/panel/update"
echo "HTTPS, authorization and image-only updater PASS"
# Local VLESS fixture, in the same network namespace, no outside proxy or credentials.
cat > "$tmp/fixture.json" <<'JSON'
{"log":{"loglevel":"warning"},"inbounds":[{"listen":"127.0.0.1","port":29999,"protocol":"vless","settings":{"clients":[{"id":"00000000-0000-4000-8000-000000000001"}],"decryption":"none"},"streamSettings":{"network":"tcp","security":"none"}}],"outbounds":[{"protocol":"freedom","tag":"direct"}]}
JSON
chmod 644 "$tmp/fixture.json"
start_fixture(){
 local namespace="container:$cid"
 [[ "$mode" != host ]] || namespace=host
 docker run -d --rm --name "$fixture" --network "$namespace" --no-healthcheck \
  --user 10001:10001 --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --mount "type=bind,src=$tmp/fixture.json,dst=/fixture.json,readonly" \
  --entrypoint /usr/local/libexec/hydraroute/xray "$HRCORE_IMAGE" run -config /fixture.json >/dev/null
 for i in $(seq 1 20); do
  if "${compose[@]}" exec -T core sh -c 'ss -H -ltn | grep -q "127.0.0.1:29999"'; then return 0; fi
  sleep 1
 done
 echo "VLESS fixture did not listen" >&2; return 1
}
start_fixture
auth -X POST --data '{"id":"dockerlab","source_id":"dockerlab","enabled":true,"listen":"127.0.0.1","port":16090,"strategy":"random","links":["vless://00000000-0000-4000-8000-000000000001@127.0.0.1:29999?encryption=none&security=none&type=tcp#dockerlab"]}' "$url/v1/profiles" >/dev/null
auth -X POST --data '{}' "$url/v1/profiles/refresh" >/dev/null
auth -X PUT --data '{"enabled":true,"listen":"127.0.0.1","port":16080,"default_action":"direct","rules":[]}' "$url/v1/routing" >/dev/null
# The pinned Xray freedom outbound intentionally blocks proxied loopback
# management endpoints. Use a public HTTPS resource on the same GitHub
# service already required to download the verified Xray build.
# Keep the fixture local and keep all production firewall rules unchanged.
target=https://github.com/robots.txt
curl --noproxy '*' -fsS --retry 2 --max-time 15 "$target" | grep -i 'User-agent:' >/dev/null
auth "$url/healthz" | python3 -c 'import json,sys;d=json.load(sys.stdin);assert d["runtime"]["running"] and d["runtime"]["configured"]'
verify_payload(){ grep -i 'User-agent:' >/dev/null; }
socks_request(){
 "${compose[@]}" exec -T core curl --noproxy '' -fsS --retry 2 --retry-delay 1 --max-time 15 --proxy "socks5h://127.0.0.1:$1" "$target" | verify_payload
}
socks_request 16090
socks_request 16080
if [[ "$mode" = host ]]; then
 curl --noproxy '' -fsS --retry 2 --max-time 15 --proxy socks5h://127.0.0.1:16080 "$target" | verify_payload
else
 # A second container can consume the SOCKS listeners in this namespace.
 docker run --rm --network "container:$cid" --no-healthcheck --entrypoint curl "$HRCORE_IMAGE" --noproxy '' -fsS --retry 2 --max-time 15 --proxy socks5h://127.0.0.1:16080 "$target" | verify_payload
fi
echo "Real modified Xray, VLESS connection and shared SOCKS5 PASS"
# Recreate, not only restart: named volume must preserve cert, login, profile and routing.
docker rm -f "$fixture" >/dev/null
"${compose[@]}" down
"${compose[@]}" up -d --wait --wait-timeout 120
cid=$("${compose[@]}" ps -q core)
"${compose[@]}" exec -T core cat /var/lib/hydraroute/panel-tls/cert.pem | cmp - "$tmp/cert.pem"
expect 401 -b "$tmp/cookies" "$url/v1/runtime"
login
auth "$url/v1/profiles" | python3 -c 'import json,sys;d=json.load(sys.stdin);assert len(d["profiles"])==1 and d["profiles"][0]["id"]=="dockerlab"'
auth "$url/v1/routing" | python3 -c 'import json,sys;d=json.load(sys.stdin)["routing"];assert d["enabled"] and d["port"]==16080 and d["default_action"]=="direct"'
auth "$url/healthz" | python3 -c 'import json,sys;d=json.load(sys.stdin);assert d["runtime"]["running"]'
start_fixture
socks_request 16090 >/dev/null
socks_request 16080 >/dev/null
echo "Container recreation, persistent state and Xray recovery PASS"
"${compose[@]}" stop
[[ "$(docker inspect -f '{{.State.ExitCode}}' "$cid")" = 0 ]]
echo "DOCKER_ACCEPTANCE_PASS: $mode"
