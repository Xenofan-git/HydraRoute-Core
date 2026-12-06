#!/bin/bash
set -euo pipefail
: "${GITHUB_ACTIONS:?Use a disposable CI runner}"
cd "$(dirname "$0")/../.."
archive=$(realpath "${1:?accepted image directory}")
(cd "$archive"; sha256sum -c SHA256SUMS)
bash -n deploy/docker/bootstrap.sh
tmp=$(mktemp -d)
export COMPOSE_PROJECT_NAME="hrcore-archive-ci-${GITHUB_RUN_ID:-$$}"
export HRCORE_IMAGE=hydraroute-core:v1.0.2
export HR_PANEL_HOST=127.0.0.1 HR_PANEL_PORT=17890 HR_PANEL_BIND_IP=127.0.0.1
cleanup(){
 rc=$?
 trap - EXIT
 if test -f "$tmp/compose.yaml"; then
  if ((rc!=0)); then docker compose -f "$tmp/compose.yaml" logs --tail=80 core >&2 || true; fi
  docker compose -f "$tmp/compose.yaml" down -v --remove-orphans || true
 fi
 rm -rf "$tmp"
 exit "$rc"
}
trap cleanup EXIT
docker load -i "$archive/hydraroute-core.tar.gz"
test "$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.version"}}' "$HRCORE_IMAGE")" = v1.0.2
tar -xzf "$archive/docker-compose-bundle.tar.gz" -C "$tmp" --no-same-owner
python3 tests/installer/interactive-install.py --docker bash "$tmp/install.sh"
compose=(docker compose -f "$tmp/compose.yaml")
"${compose[@]}" exec -T core /usr/local/libexec/hydraroute/hrapi -version | grep -Fx v1.0.2
"${compose[@]}" exec -T core cat /var/lib/hydraroute/state/auth/credentials.json | python3 -c 'import json,sys;assert json.load(sys.stdin)["username"]=="hydraroutecore"'
"${compose[@]}" exec -T core cat /var/lib/hydraroute/panel-tls/cert.pem > "$tmp/cert.pem"
test "$(curl --noproxy '*' --cacert "$tmp/cert.pem" -sS -o /dev/null -w '%{http_code}' https://127.0.0.1:17890/login)" = 200
test "$(curl --noproxy '*' --cacert "$tmp/cert.pem" -sS -o /dev/null -w '%{http_code}' https://127.0.0.1:17890/v1/runtime)" = 401
before=$("${compose[@]}" ps -q core)
bash "$tmp/install.sh"
test "$before" = "$("${compose[@]}" ps -q core)"
echo DOCKER_RELEASE_ARCHIVE_PASS
