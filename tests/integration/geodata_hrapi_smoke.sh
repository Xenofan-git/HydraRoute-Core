#!/usr/bin/env bash
# Opt-in full hrapi + Xray smoke test; no installed services are touched.
set -euo pipefail
# Keep credentials and session cookies private, including under bash -x.
set +x
umask 077
: "${HRCORE_TEST_XRAY:?set absolute path to Xray}"
: "${HRCORE_TEST_XRAY_ASSETS:?set absolute path to GeoData assets}"
: "${HRCORE_TEST_GO:?set absolute path to Go executable}"
root=$(mktemp -d /var/tmp/hrcore-hrapi-geodata.XXXXXXXX)
pid=''
cleanup() {
 if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
 rm -rf -- "$root"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -m 0700 "$root/state" "$root/config" "$root/legacy" "$root/state/geodata"
cp -- "$HRCORE_TEST_XRAY_ASSETS/geoip.dat" "$HRCORE_TEST_XRAY_ASSETS/geosite.dat" "$root/legacy/"
cat > "$root/config/xray.json" <<'JSON'
{"log":{"loglevel":"warning"},"inbounds":[],"outbounds":[{"protocol":"freedom","tag":"direct"}],"routing":{"rules":[{"type":"field","domain":["geosite:google"],"outboundTag":"direct"},{"type":"field","ip":["geoip:private"],"outboundTag":"direct"}]}}
JSON
chmod 0600 "$root/config/xray.json"
"$HRCORE_TEST_GO" build -o "$root/hrapi" ./cmd/hrapi
# Use the same provisioning and login paths as a real panel installation.
# Passwords stay out of command arguments, environment variables and logs.
python3 - "$root" <<'PY'
import json,secrets,subprocess,sys
from pathlib import Path
root=Path(sys.argv[1])
credentials={'username':'geodata-'+secrets.token_hex(8),'password':secrets.token_urlsafe(32)}
subprocess.run([str(root/'hrapi'),'-state-dir',str(root/'state'),'-auth-init',
                '-auth-user',credentials['username']],input=credentials['password']+'\n',
               text=True,check=True,stdout=subprocess.DEVNULL)
(root/'login.json').write_text(json.dumps(credentials))
PY
# The baseline must be a validated generation; the legacy directory is not altered.
mkdir -m 0700 "$root/state/geodata/generation-0"
cp -- "$root/legacy/geoip.dat" "$root/legacy/geosite.dat" "$root/state/geodata/generation-0/"
ln -s generation-0 "$root/state/geodata/current"
port=$(python3 - <<'PY'
import socket
s=socket.socket();s.bind(('127.0.0.1',0));print(s.getsockname()[1]);s.close()
PY
)
base="http://127.0.0.1:$port"
cookies="$root/session.cookies"
launch_app() {
 local assets="$1"
 XRAY_LOCATION_ASSET="$assets" "$root/hrapi" -listen "127.0.0.1:$port" -xray "$HRCORE_TEST_XRAY" -config "$root/config/xray.json" -state-dir "$root/state" -restore-config=true -autostart >"$root/hrapi.log" 2>&1 &
 pid=$!
}
wait_ready() {
 for i in $(seq 1 60); do
  if ! kill -0 "$pid" 2>/dev/null; then cat "$root/hrapi.log" >&2; return 1; fi
  if curl --disable -fsS --noproxy '*' --max-time 1 "$base/healthz" >/dev/null 2>&1; then return 0; fi
  sleep 0.2
 done
 cat "$root/hrapi.log" >&2
 return 1
}
login() {
 local path code
 for path in /v1/runtime /v1/geodata/status; do
  code=$(curl --disable -sS --noproxy '*' --max-time 3 -o /dev/null -w '%{http_code}' "$base$path")
  [[ $code = 401 ]] || { echo "FAIL: unauthenticated $path returned HTTP $code, expected 401" >&2; return 1; }
 done
 # Sessions are process-local. A cookie from the preceding start must fail.
 if [[ -s $cookies ]]; then
  code=$(curl --disable -sS --noproxy '*' --max-time 3 --cookie "$cookies" -o /dev/null -w '%{http_code}' "$base/v1/runtime")
  [[ $code = 401 ]] || { echo "FAIL: previous session returned HTTP $code after restart, expected 401" >&2; return 1; }
 fi
 : > "$cookies"
 code=$(curl --disable -sS --noproxy '*' --max-time 5 --cookie-jar "$cookies" \
  -H "Origin: $base" -H 'Content-Type: application/json' \
  --data-binary "@$root/login.json" -o /dev/null -w '%{http_code}' "$base/auth/login")
 [[ $code = 200 ]] || { echo "FAIL: panel login returned HTTP $code, expected 200" >&2; return 1; }
}
api_get() {
 curl --disable -fsS --noproxy '*' --max-time 3 --cookie "$cookies" "$base$1"
}
start_app() {
 launch_app "$1"
 wait_ready
 login
 api_get /v1/runtime > "$root/runtime.json"
 python3 - "$root/runtime.json" <<'PY'
import json,sys
v=json.load(open(sys.argv[1]));assert v.get('running') and v.get('configured'),v
PY
}
stop_app() { kill "$pid"; wait "$pid" 2>/dev/null || true; pid=''; }
start_app "$root/legacy"
stop_app
start_app "$root/state/geodata/current"
api_get /v1/geodata/status > "$root/status.json"
python3 - "$root/status.json" <<'PY'
import json,sys
v=json.load(open(sys.argv[1]));assert v.get('update',{}).get('ready'),v
PY
stop_app
start_app "$root/legacy"
stop_app
# Managed mode must fail closed if a database is corrupt. Legacy mode must
# remain independently startable even if the managed store is damaged.
printf 'corrupt' > "$root/state/geodata/generation-0/geoip.dat"
# Require an actual startup failure, not an auth error or readiness timeout.
launch_app "$root/state/geodata/current"
for i in $(seq 1 60); do
 if ! kill -0 "$pid" 2>/dev/null; then break; fi
 sleep 0.2
done
if kill -0 "$pid" 2>/dev/null; then
 echo 'FAIL: hrapi stayed alive with corrupt managed GeoData' >&2
 exit 1
fi
if wait "$pid"; then
 pid=''
 echo 'FAIL: hrapi exited successfully with corrupt managed GeoData' >&2
 exit 1
fi
pid=''
start_app "$root/legacy"
for name in geoip.dat geosite.dat; do cmp -- "$root/legacy/$name" "$HRCORE_TEST_XRAY_ASSETS/$name"; done
printf 'PASS: full hrapi + Xray autostart legacy -> managed -> legacy, anonymous API rejected, fresh session after each restart, runtime healthy, corrupt managed startup blocked, legacy recovered\n'
