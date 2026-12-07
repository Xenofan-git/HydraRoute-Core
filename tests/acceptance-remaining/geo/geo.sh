#!/bin/bash
set -eEuo pipefail
umask 077
cd "$(dirname "$0")"
[[ ${GITHUB_ACTIONS:-} = true && ${RUNNER_ENVIRONMENT:-} = github-hosted && $EUID == 0 && $(uname -m) = x86_64 ]]
project=hr102-closing-geo
[[ -z $(docker ps -aq --filter label=com.docker.compose.project=$project) ]]
[[ -z $(docker volume ls -q --filter label=com.docker.compose.project=$project) ]]
root=$(mktemp -d)
unit="hr102-closing-geo-fixture"
export HR_PANEL_PORT=17903 HR_PANEL_HOST=127.0.0.1 HR_PANEL_BIND_IP=127.0.0.1
export LAB_CA="$root/ca.pem"
c=(docker compose -p "$project" -f compose.yaml -f "$root/override.yaml")
cleanup(){ systemctl stop "$unit" 2>/dev/null || true; "${c[@]}" down -v --remove-orphans >&2 || true; rm -rf "$root"; }
trap cleanup EXIT
trap 'echo "ERROR line=$LINENO status=$?" >&2' ERR
cat >"$root/override.yaml" <<'YAML'
services:
  core:
    extra_hosts:
      - "geo1.test:127.0.0.3"
      - "geo2.test:127.0.0.3"
      - "plain.test:127.0.0.3"
    environment:
      SSL_CERT_FILE: /run/hr-lab-ca.pem
    volumes:
      - ${LAB_CA}:/run/hr-lab-ca.pem:ro
YAML
python3 fixture.py generate "$root"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=HR QA isolated CA' -addext 'basicConstraints=critical,CA:TRUE' -keyout "$root/ca-key.pem" -out "$LAB_CA" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj '/CN=203.0.113.53' -keyout "$root/key.pem" -out "$root/cert.csr" 2>/dev/null
printf '%s\n' 'subjectAltName=IP:203.0.113.53,IP:203.0.113.54' 'extendedKeyUsage=serverAuth' > "$root/ext"
openssl x509 -req -in "$root/cert.csr" -CA "$LAB_CA" -CAkey "$root/ca-key.pem" -CAcreateserial -days 1 -sha256 -extfile "$root/ext" -out "$root/cert.pem" 2>/dev/null
chmod 644 "$LAB_CA"
docker image inspect hydraroute-core:v1.0.2 --format 'IMAGE {{.Id}} {{.Architecture}}'
pass=$(openssl rand -hex 24)
printf '%s\n' "$pass" | "${c[@]}" run --rm -T --no-deps core init hydraroutecore >/dev/null
boot(){
 "${c[@]}" up -d --wait --wait-timeout 120
 cid=$("${c[@]}" ps -q core)
 docker exec "$cid" cat /var/lib/hydraroute/panel-tls/cert.pem >"$root/panel.pem"
}
fixture(){
 pid=$(docker inspect -f '{{.State.Pid}}' "$cid"); [[ "$pid" =~ ^[0-9]+$ && $pid -gt 1 ]]
 nsenter -t "$pid" -n ip addr add 203.0.113.53/32 dev lo
 nsenter -t "$pid" -n ip addr add 203.0.113.54/32 dev lo
 systemd-run --collect --unit="$unit" /usr/bin/nsenter -t "$pid" -n /usr/bin/python3 "$PWD/fixture.py" serve "$root" >/dev/null
 for i in {1..20}; do docker exec "$cid" curl -fsS https://203.0.113.53/ip1.dat >/dev/null 2>&1 && return; sleep .5; done
 docker exec "$cid" curl --noproxy '*' -v --max-time 4 https://203.0.113.53/ip1.dat >/dev/null || true
 journalctl -u "$unit" -n 25 --no-pager || true
 return 1
}
boot
docker exec "$cid" sha256sum /usr/local/libexec/hydraroute/hrapi /usr/local/libexec/hydraroute/xray
fixture
u=https://127.0.0.1:$HR_PANEL_PORT
http(){ curl --noproxy '*' -sS --cacert "$root/panel.pem" --max-time 100 "$@"; }
auth(){ http --fail-with-body -b "$root/cookies" -H "Origin: $u" -H 'Content-Type: application/json' "$@"; }
login(){ printf '%s' "$pass" | python3 -c 'import json,sys; print(json.dumps({"username":"hydraroutecore","password":sys.stdin.read()}))' | http -f -c "$root/cookies" -H "Origin: $u" -H 'Content-Type: application/json' --data-binary @- "$u/auth/login" >/dev/null; }
login
link='vless://00000000-0000-4000-8000-000000000001@127.0.0.1:29999?encryption=none&security=none&type=tcp#geo-fixture'
sub=$(printf '%s\n' "$link" | base64 -w0)
auth --data "{\"id\":\"geofixture\",\"source_id\":\"geofixture\",\"enabled\":true,\"listen\":\"127.0.0.1\",\"port\":16097,\"strategy\":\"random\",\"subscription\":\"$sub\"}" "$u/v1/profiles" >/dev/null
auth --data '{}' "$u/v1/profiles/refresh" >/dev/null
pack(){
 local name=$1 kind=$2 file=$3 sum peer=203.0.113.53
 [[ "$kind" != geosite ]] || peer=203.0.113.54
 sum=$(sha256sum "$root/$file" | cut -d' ' -f1)
 printf '{"name":"%s","kind":"%s","url":"https://%s/%s","sha256":"%s"}' "$name" "$kind" "$peer" "$file" "$sum"
}
fetch(){
 auth --data "$(pack "$@")" "$u/v1/geodata/install-extra" | tee /dev/stderr | python3 -c 'import json,sys; print(json.load(sys.stdin)["name"])'
}
ip_file=$(fetch ip-fixture geoip ip1.dat)
site_file=$(fetch site-fixture geosite site1.dat)
geo_hashes(){
 docker exec "$cid" sh -ec 'cd /var/lib/hydraroute/state/geo-assets; sha256sum hr-*.dat'
}
initial=$(geo_hashes); printf 'FIRST DOWNLOADS\n%s\n' "$initial"
setroute(){
 auth -X PUT --data "{\"enabled\":true,\"listen\":\"127.0.0.1\",\"port\":16080,\"default_action\":\"direct\",\"rules\":[{\"id\":\"site\",\"name\":\"geo site\",\"enabled\":true,\"match_type\":\"domain\",\"values\":[\"ext:$site_file:fixture\"],\"action\":\"block\"},{\"id\":\"ip\",\"name\":\"geo ip\",\"enabled\":true,\"match_type\":\"ip\",\"values\":[\"ext-ip:$ip_file:fixture\"],\"action\":\"block\"}]}" "$u/v1/routing" >/dev/null
}
proxy(){ docker exec "$cid" curl --noproxy '' -fsS --max-time 4 --proxy socks5h://127.0.0.1:16080 "http://$1:29997/"; }
expect_body(){ local got; got=$(proxy "$1") && test "$got" = HTTP_BODY_EXACT || { echo "UNEXPECTED FAILURE $1"; return 1; }; }
expect_block(){ if proxy "$1" >"$root/out" 2>/dev/null; then echo "UNEXPECTED FORWARD $1"; return 1;fi; }
if [[ "${1:-}" = --negative-only ]]; then
 setroute
 for i in {1..20};do if proxy 127.0.0.3 >/dev/null 2>&1;then break;fi;sleep .5;done
 second=$initial
 ip_block=127.0.0.1
 domain_block=geo1.test
else
auth -X PUT --data '{"enabled":true,"listen":"127.0.0.1","port":16080,"default_action":"direct","rules":[]}' "$u/v1/routing" >/dev/null
for i in {1..30}; do if proxy 127.0.0.3 >/dev/null 2>&1; then break; fi; sleep .5; done
for target in 127.0.0.1 127.0.0.2 127.0.0.3 geo1.test geo2.test; do expect_body "$target"; done
echo GEODATA_CONTROL_ALL_TARGETS_RETURN_BODY
setroute
for i in {1..20};do if proxy 127.0.0.3 >/dev/null 2>&1;then break;fi;sleep .5;done
expect_body 127.0.0.3
expect_block 127.0.0.1
expect_body 127.0.0.2
expect_block geo1.test
expect_body geo2.test
echo GEODATA_REAL_ROUTING_DOWNLOAD_PASS
ip_file=$(fetch ip-fixture geoip ip2.dat)
site_file=$(fetch site-fixture geosite site2.dat)
setroute
second=$(geo_hashes); printf 'UPDATED DOWNLOADS\n%s\n' "$second"; test "$second" != "$initial"
systemctl stop "$unit"
"${c[@]}" rm -sf core
boot
fixture
login
test "$(geo_hashes)" = "$second"
# Wait for the persisted configuration to load; no rule rewrites after recreation.
for i in {1..20};do if proxy 127.0.0.3 >/dev/null 2>&1;then break;fi;sleep .5;done
expect_body 127.0.0.3
expect_body 127.0.0.1
expect_block 127.0.0.2
expect_body geo1.test
expect_block geo2.test
echo GEODATA_UPDATED_PERSISTED_AND_TRAFFIC_PASS
ip_block=127.0.0.2
domain_block=geo2.test
fi
unset pass
for spec in 'site-fixture geosite bad.dat' 'ip-fixture geoip absent.dat'; do
 read -r name kind file <<<"$spec"
 if [[ "$file" == absent.dat ]]; then printf '%s' absent >"$root/$file"; fi
 code=$(http -b "$root/cookies" -H "Origin: $u" -H 'Content-Type: application/json' --data "$(pack "$name" "$kind" "$file")" -o "$root/error" -w '%{http_code}' "$u/v1/geodata/install-extra")
 printf "%s HTTP %s\n" "$file" "$code"
 cat "$root/error"
 test "$code" = 422
 test "$(geo_hashes)" = "$second"
done
expect_body 127.0.0.3
expect_block "$ip_block"
expect_block "$domain_block"
echo GEODATA_BAD_MISSING_LAST_GOOD_UNCHANGED_PASS
