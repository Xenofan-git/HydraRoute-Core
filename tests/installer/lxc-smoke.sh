#!/bin/bash
# GitHub-hosted disposable Ubuntu runner ONLY. Never run on a production host.
set -euo pipefail
: "${GITHUB_ACTIONS:?Use a disposable GitHub Actions runner}"
: "${LAB_DIST:?}"
: "${LAB_ARCH:?}"
case "$(uname -m):$LAB_ARCH" in x86_64:amd64|aarch64:arm64|arm64:arm64) ;; *) echo "Native architecture mismatch" >&2; exit 1;; esac
: "${LAB_RELEASE:?}"
: "${LAB_MODE:?}"
: "${LAB_BUNDLE:?}"
LAB_BUNDLE=$(realpath "$LAB_BUNDLE")
(cd "$LAB_BUNDLE"; sha256sum -c SHA256SUMS)
[[ "$LAB_MODE" = online || "$LAB_MODE" = offline ]]
name=hrcore-installer-lab
cleanup() {
 rc=$?
 if (( rc != 0 )); then
  sudo lxc-info -n "$name" || true
  sudo iptables -vnL FORWARD || true
  sudo iptables -t nat -vnL POSTROUTING || true
  sudo lxc-attach -n "$name" -- ip -4 route show || true
  sudo lxc-attach -n "$name" -- ip -4 addr show || true
  sudo lxc-attach -n "$name" -- systemctl status hydraroute-core hydraroute-update systemd-networkd-wait-online --no-pager || true
  sudo lxc-attach -n "$name" -- systemctl list-jobs --no-pager || true
  sudo lxc-attach -n "$name" -- systemd-analyze critical-chain network-online.target hydraroute-core.service || true
  sudo lxc-attach -n "$name" -- journalctl -b -u systemd-networkd-wait-online --no-pager -n 80 || true
  sudo lxc-attach -n "$name" -- ss -lntp || true
  sudo lxc-attach -n "$name" -- journalctl -b -u hydraroute-core -u hydraroute-update --no-pager -n 100 || true
  # Record the updater's local error reason, without the release body.
  sudo lxc-attach -n "$name" -- python3 -c 'import json,socket; s=socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect("/run/hydraroute-update/agent.sock"); s.sendall(b"GET /status HTTP/1.0\r\nHost: localhost\r\n\r\n"); f=s.makefile("rb"); raw=f.read(); d=json.loads(raw.split(b"\r\n\r\n",1)[1]); print(json.dumps({k:d.get(k) for k in ("installed","available","phase","message")},ensure_ascii=False))' || true
  sudo journalctl -k -b --no-pager -n 250 | grep -Ei 'apparmor|denied|audit' | tail -60 || true
  sudo lxc-attach -n "$name" -- systemctl --failed --no-pager || true
  sudo lxc-attach -n "$name" -- journalctl -b -u systemd-networkd -u systemd-resolved --no-pager -n 80 || true
  if [[ -n ${mirror_dir:-} && -f "$mirror_dir/https.log" ]]; then tail -60 "$mirror_dir/https.log" || true; fi
  sudo tail -100 /tmp/hrcore-lxc-start.log 2>/dev/null || true
  sudo tail -80 /tmp/hrcore-lxc-console.log 2>/dev/null || true
 fi
 if [[ ${api_redirect_active:-false} = true ]]; then
  sudo iptables -t nat -D PREROUTING -i lxcbr0 -s 10.0.3.50/32 -d 10.0.3.1/32 -p tcp --dport 443 -j REDIRECT --to-ports 18443 || true
 fi
 sudo lxc-stop -n "$name" -k 2>/dev/null || true
 sudo lxc-destroy -n "$name" 2>/dev/null || true
 if [[ -n ${mirror_pid:-} ]]; then kill "$mirror_pid" 2>/dev/null || true; wait "$mirror_pid" 2>/dev/null || true; fi
 if [[ -n ${mirror_dir:-} ]]; then rm -rf -- "$mirror_dir"; fi
 for log in /tmp/hrcore-lxc-start.log /tmp/hrcore-lxc-console.log; do
  if sudo test -f "$log"; then sudo chown "$(id -u):$(id -g)" "$log"; chmod 0600 "$log"; fi
 done
}
trap cleanup EXIT
sudo apt-get update
sudo apt-get install -y --no-install-recommends lxc lxc-templates lxcfs uidmap dnsmasq-base
# Configure only the disposable runner's standard LXC bridge.
sudo sed -i '/^USE_LXC_BRIDGE=/d' /etc/default/lxc-net
echo 'USE_LXC_BRIDGE="true"' | sudo tee -a /etc/default/lxc-net >/dev/null
sudo systemctl restart lxc-net
ip -4 addr show lxcbr0
# GitHub runner only: Docker may set FORWARD policy DROP. Permit only
# this lab container's outbound web/DNS and established replies.
# Keep the rest of the runner's firewall and isolation unchanged.
uplink=$(ip -4 route show default | awk 'NR==1 {print $5}')
test -n "$uplink"
sudo iptables -I FORWARD 1 -i lxcbr0 -o "$uplink" -s 10.0.3.50/32 -p tcp -m multiport --dports 53,80,443 -m conntrack --ctstate NEW,ESTABLISHED -j ACCEPT
sudo iptables -I FORWARD 1 -i lxcbr0 -o "$uplink" -s 10.0.3.50/32 -p udp --dport 53 -m conntrack --ctstate NEW,ESTABLISHED -j ACCEPT
sudo iptables -I FORWARD 1 -i "$uplink" -o lxcbr0 -d 10.0.3.50/32 -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
sudo iptables -t nat -A POSTROUTING -s 10.0.3.50/32 -o "$uplink" -j MASQUERADE
sudo sysctl -w net.ipv4.ip_forward=1
# Explicitly test an unprivileged user namespace; do not disable AppArmor.
sudo usermod --add-subuids 1000000-1065535 --add-subgids 1000000-1065535 root
cat > /tmp/hrcore-lxc.conf <<'EOF'
lxc.net.0.type = veth
lxc.net.0.link = lxcbr0
lxc.net.0.flags = up
lxc.idmap = u 0 1000000 65536
lxc.idmap = g 0 1000000 65536
EOF
sudo lxc-create -n "$name" -f /tmp/hrcore-lxc.conf -t download -- -d "$LAB_DIST" -r "$LAB_RELEASE" -a "$LAB_ARCH"
# Use LXC's standard generated AppArmor profile for systemd system containers.
# Nesting is a documented platform option, not an installer-side modification.
# This is a disposable lab, with an unprivileged user mapping and AppArmor retained.
printf '%s\n' 'lxc.apparmor.profile = generated' 'lxc.apparmor.allow_nesting = 1' | sudo tee -a "/var/lib/lxc/$name/config" >/dev/null
sudo grep -E '^lxc\.(idmap|apparmor|net\.0\.ipv4)' "/var/lib/lxc/$name/config"
sudo aa-status --enabled
# LXC creates only the veth. Guest networkd is the sole IPv4/route owner,
# so its wait-online service can actually observe a configured interface.
rootfs="/var/lib/lxc/$name/rootfs"
sudo install -d -o 1000000 -g 1000000 "$rootfs/etc/systemd/network"
cat <<'EOF' | sudo tee "$rootfs/etc/systemd/network/00-hrcore-lab.network" >/dev/null
[Match]
Name=eth0
[Link]
RequiredForOnline=routable
RequiredFamilyForOnline=ipv4
[Network]
DHCP=no
Address=10.0.3.50/24
Gateway=10.0.3.1
LinkLocalAddressing=no
IPv6AcceptRA=no
EOF
sudo chown 1000000:1000000 "$rootfs/etc/systemd/network/00-hrcore-lab.network"
boot_started=$SECONDS
sudo lxc-start -n "$name" -d -l DEBUG -o /tmp/hrcore-lxc-start.log -L /tmp/hrcore-lxc-console.log
sudo lxc-wait -n "$name" -s RUNNING -t 60
attach() { sudo lxc-attach -n "$name" -- "$@"; }
ready=false
for i in $(seq 1 60); do
 if [[ $(sudo lxc-info -n "$name" -sH) = STOPPED ]]; then echo "Container PID 1 exited before installation" >&2; exit 1; fi
 if attach systemctl show -p Version --value >/dev/null 2>&1 && attach ip -4 addr show scope global | grep -q 'inet '; then ready=true; break; fi
 sleep 1
done
"$ready" || { echo "LXC systemd or static IPv4 did not become ready" >&2; exit 1; }
attach ip -4 addr show
attach ip -4 route show
guest_pid=$(sudo lxc-info -n "$name" -pH)
host_label=$(sudo cat "/proc/$guest_pid/attr/current")
printf 'Host AppArmor label: %s\n' "$host_label"
[[ "$host_label" = *lxc-hrcore-installer-lab* && "$host_label" = *'(enforce)'* ]] || { echo "Expected enforced LXC profile" >&2; exit 1; }
attach cat /proc/1/uid_map
# Assert that there is exactly one IPv4 and one default route.
attach systemctl is-active --quiet systemd-networkd
attach networkctl status eth0 --no-pager || true
check_network() {
 test "$(attach ip -4 -o addr show dev eth0 scope global | awk '{print $4}')" = 10.0.3.50/24
 test "$(attach ip -4 route show default | wc -l)" -eq 1
}
check_network
# Exercise the exact same network-online dependency as the shipped services.
# Do not mask wait-online, weaken service dependencies or hide its timeout.
timeout 35s sudo lxc-attach -n "$name" -- systemctl start network-online.target
attach systemctl is-active --quiet network-online.target
attach systemctl show systemd-networkd-wait-online.service -p ActiveState -p Result -p ExecMainStatus
attach systemd-analyze critical-chain network-online.target || true
attach journalctl -b -u systemd-networkd-wait-online --no-pager -n 20 || true
echo "LXC_NETWORK_ONLINE_PASS elapsed=$((SECONDS-boot_started))s"
# Test a harmless systemd service with the same filesystem sandbox options as Core.
# No production service has been installed yet.
attach systemd-run --wait --collect --unit=hrcore-sandbox-preflight -p User=nobody -p NoNewPrivileges=yes -p PrivateTmp=yes -p PrivateDevices=yes -p ProtectSystem=strict -p ProtectHome=yes -p ProtectKernelTunables=yes -p ProtectKernelModules=yes -p ProtectControlGroups=yes -p RestrictNamespaces=yes /usr/bin/true
echo LXC_SYSTEMD_SANDBOX_PREFLIGHT_PASS
# Use the lab host resolver, without changing production DNS.
resolver=$(awk '$1=="nameserver" && $2 !~ /^127\./ && $2 ~ /^[0-9.]+$/ {print $2; exit}' /run/systemd/resolve/resolv.conf /etc/resolv.conf 2>/dev/null || true)
[[ -n "$resolver" ]] || { echo "No usable runner upstream DNS resolver" >&2; exit 1; }
attach sh -c 'rm -f /etc/resolv.conf; printf "nameserver %s\n" "$1" > /etc/resolv.conf' sh "$resolver"
test "$(attach systemd-detect-virt)" = lxc
test "$(attach uname -m)" = "$(uname -m)"
echo "LXC_NATIVE_ARCH_PASS arch=$LAB_ARCH"
sudo grep -Eq '^lxc.idmap = u 0 1000000 65536' "/var/lib/lxc/$name/config"
# Minimal bootstrap. Separate the dependency/bootstrap failure from the release download.
attach getent ahostsv4 github.com >/dev/null || { echo "LAB_NETWORK_DNS_FAILED" >&2; exit 1; }
echo LAB_NETWORK_DNS_PASS
attach bash -c 'command -v curl >/dev/null && test -s /etc/ssl/certs/ca-certificates.crt || (apt-get update && apt-get install -y --no-install-recommends curl ca-certificates)'
# Candidate Core and pinned Xray are built/prepared by an earlier CI job.
# No v1.0.3 release, draft or public download is needed.
if [[ "$LAB_MODE" = offline ]]; then
 attach apt-get update
 attach apt-get install -y --no-install-recommends python3 openssl iproute2 util-linux mawk coreutils
 attach mkdir -m 0700 /root/hrcore-bundle
 tar -C "$LAB_BUNDLE" -cf - . | attach tar -C /root/hrcore-bundle -xf -
 attach sh -c 'cat > /root/hrcore-install.sh' < deploy/install.sh
 install_script=/root/hrcore-install.sh
 install_args=(--bundle /root/hrcore-bundle)
else
 # Exercise the unchanged download, checksum and dependency code against a
 # private HTTPS fixture. Replace only the endpoint in a disposable copy.
 # The release script itself never accepts arbitrary mirrors or insecure TLS.
 mirror_dir=$(mktemp -d)
 openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=HRCore CI temporary root' -keyout "$mirror_dir/ca.key" -out "$mirror_dir/ca.crt" >/dev/null 2>&1
 openssl req -new -newkey rsa:2048 -nodes -subj '/CN=10.0.3.1' -keyout "$mirror_dir/server.key" -out "$mirror_dir/server.csr" >/dev/null 2>&1
 printf 'subjectAltName=IP:10.0.3.1,DNS:api.github.com\nextendedKeyUsage=serverAuth\n' > "$mirror_dir/extensions"
 openssl x509 -req -in "$mirror_dir/server.csr" -CA "$mirror_dir/ca.crt" -CAkey "$mirror_dir/ca.key" -CAcreateserial -days 1 -extfile "$mirror_dir/extensions" -out "$mirror_dir/server.crt" >/dev/null 2>&1
 attach sh -c 'cat > /usr/local/share/ca-certificates/hrcore-ci-temporary.crt' < "$mirror_dir/ca.crt"
 attach update-ca-certificates
 mkdir "$mirror_dir/files"
 cp -a "$LAB_BUNDLE/." "$mirror_dir/files/"
 sed 's@^release=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.3$@release=https://10.0.3.1:18443@' deploy/install.sh > "$mirror_dir/files/install.sh"
 test "$(diff -u deploy/install.sh "$mirror_dir/files/install.sh" | grep -c '^[+-]release=')" -eq 2
 printf '403\n' > "$mirror_dir/release-status"
 python3 tests/installer/https-bundle.py "$mirror_dir/files" "$mirror_dir/server.crt" "$mirror_dir/server.key" "$mirror_dir/release-status" >"$mirror_dir/https.log" 2>&1 &
 mirror_pid=$!
 for i in $(seq 1 20); do
  if curl --noproxy '*' --cacert "$mirror_dir/ca.crt" -fsS https://10.0.3.1:18443/SHA256SUMS >/dev/null 2>&1; then break; fi
  sleep 1
 done
 attach curl --noproxy '*' -fsS https://10.0.3.1:18443/SHA256SUMS >/dev/null
 # Test the exact public bootstrap body (only the download URL is substituted
 # for the private fixture). Remove curl in this disposable guest, then prove
 # the one-command launcher really installs it before fetching the installer.
 sed 's@https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh@https://10.0.3.1:18443/install.sh@' deploy/bootstrap-install.sh > "$mirror_dir/bootstrap.sh"
 test "$(diff -u deploy/bootstrap-install.sh "$mirror_dir/bootstrap.sh" | grep -c '^[+-]curl ')" -eq 2
 attach sh -c 'cat > /root/hrcore-bootstrap.sh' < "$mirror_dir/bootstrap.sh"
 attach apt-get remove -y curl
 if attach sh -c 'command -v curl >/dev/null'; then echo 'curl fixture was not removed' >&2; exit 1; fi
 echo LXC_BOOTSTRAP_NO_CURL_PRECONDITION_PASS
 install_script=/root/hrcore-bootstrap.sh
 install_args=()
fi
run_install() {
 python3 tests/installer/interactive-install.py "$@" sudo lxc-attach -n "$name" -- bash "$install_script" "${install_args[@]}"
}
install_started=$SECONDS
run_install --default-login
echo "LXC_INITIAL_INSTALL_DURATION=$((SECONDS-install_started))s"
if [[ "$LAB_MODE" = online ]]; then
 attach curl --version >/dev/null
 echo LXC_BOOTSTRAP_RESTORED_CURL_PASS
fi
attach systemctl is-active hydraroute-core
attach systemctl is-active hydraroute-update
attach systemctl is-enabled hydraroute-core
attach systemctl is-enabled hydraroute-update
ipaddr=$(attach ip -j -4 addr show scope global | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["addr_info"][0]["local"])')
attach cat /var/lib/hydraroute/panel-tls/panel.crt > /tmp/hrcore-lab-cert.crt
check_peer() {
 test "$(curl --noproxy '*' --cacert /tmp/hrcore-lab-cert.crt --max-time 5 -sS -o /dev/null -w '%{http_code}' "https://$ipaddr:17890/login")" = 200
 test "$(curl --noproxy '*' --cacert /tmp/hrcore-lab-cert.crt --max-time 5 -sS -o /dev/null -w '%{http_code}' "https://$ipaddr:17890/v1/runtime")" = 401
}
check_peer
attach python3 -c 'import json; d=json.load(open("/var/lib/hydraroute/state/auth/credentials.json")); assert d["username"]=="hydraroutecore"'
echo LXC_DEFAULT_LOGIN_PASS
echo LXC_INITIAL_INSTALL_PEER_PASS
sudo lxc-stop -n "$name" -t 60
boot_started=$SECONDS
sudo lxc-start -n "$name" -d
sudo lxc-wait -n "$name" -s RUNNING -t 60
# A two-minute wait-online timeout is now a regression, not acceptable.
# Require the full panel to recover in under 45 seconds.
ready=false
while (( SECONDS - boot_started < 45 )); do
 if check_network 2>/dev/null && attach systemctl is-active --quiet hydraroute-core 2>/dev/null && attach systemctl is-active --quiet hydraroute-update 2>/dev/null && check_peer 2>/dev/null; then ready=true; break; fi
 sleep 1
done
"$ready" || { echo LXC_REBOOT_READINESS_FAILED; exit 1; }
check_network
check_peer
attach systemctl is-active hydraroute-core
attach systemctl is-active hydraroute-update
attach systemctl is-active --quiet network-online.target
attach systemd-analyze critical-chain network-online.target hydraroute-core.service || true
attach journalctl -b -u systemd-networkd-wait-online --no-pager -n 20 || true
echo "LXC_INSTALL_REBOOT_PEER_PASS mode=$LAB_MODE elapsed=$((SECONDS-boot_started))s"
# Existing-install menu cancellation, final cancellation and confirmed reinstall.
attach sh -c 'mkdir -p /opt/hrcore-unrelated-fixture; echo untouched > /opt/hrcore-unrelated-fixture/xray; echo retained > /var/lib/hydraroute/state/reinstall-fixture'
before_pid=$(attach systemctl show hydraroute-core -p MainPID --value)
before_state=$(attach sha256sum /var/lib/hydraroute/state/auth/credentials.json)
run_install --cancel-menu
run_install --cancel-reinstall
test "$(attach systemctl show hydraroute-core -p MainPID --value)" = "$before_pid"
test "$(attach sha256sum /var/lib/hydraroute/state/auth/credentials.json)" = "$before_state"
attach test ! -e /var/backups/hydraroute
check_peer
echo LXC_REINSTALL_CANCEL_PASS
if [[ "$LAB_MODE" = online ]]; then
 # The current-release test must not depend on a public API rate limit,
 # runner IP or future public release. Keep the actual agent, its pinned
 # hostname, TLS verification and installer menu unchanged. Redirect only
 # this disposable guest's request to the private, trusted HTTPS fixture.
 attach cp -p /etc/hosts /root/hrcore-hosts-before-api-test
 attach sh -c 'printf "\n10.0.3.1 api.github.com\n" >> /etc/hosts'
 test "$(attach getent ahostsv4 api.github.com | awk '{print $1}' | sort -u)" = 10.0.3.1
 sudo iptables -t nat -I PREROUTING 1 -i lxcbr0 -s 10.0.3.50/32 -d 10.0.3.1/32 -p tcp --dport 443 -j REDIRECT --to-ports 18443
 api_redirect_active=true
 before_binary=$(attach sha256sum /usr/local/libexec/hydraroute/hrapi)
 check_update_unchanged() {
  test "$(attach systemctl show hydraroute-core -p MainPID --value)" = "$before_pid"
  test "$(attach sha256sum /var/lib/hydraroute/state/auth/credentials.json)" = "$before_state"
  test "$(attach sha256sum /usr/local/libexec/hydraroute/hrapi)" = "$before_binary"
  attach test ! -e /var/backups/hydraroute
  check_peer
 }
 # A genuine 403 is an expected negative control, never a successful update.
 if run_install --update-current >"$mirror_dir/forbidden.log" 2>&1; then
  echo 'Updater unexpectedly succeeded on HTTP 403' >&2
  exit 1
 fi
 cat "$mirror_dir/forbidden.log"
 grep -F 'Update check ended: error' "$mirror_dir/forbidden.log"
 attach curl --noproxy '*' --unix-socket /run/hydraroute-update/agent.sock -fsS http://localhost/status | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["phase"]=="error" and d["message"]=="GitHub HTTP 403" and not d["ready"] and d["installed"]=="v1.0.3" and not d.get("available"), d'
 grep -F 'LXC_RELEASE_API_FIXTURE_RESPONSE=403' "$mirror_dir/https.log"
 check_update_unchanged
 echo LXC_UPDATE_HTTP403_SAFE_FAILURE_PASS
 # Test a successful retry through the very same running updater.
 printf '200\n' > "$mirror_dir/release-status"
 run_install --update-current
 attach curl --noproxy '*' --unix-socket /run/hydraroute-update/agent.sock -fsS http://localhost/status | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["phase"]=="current" and d["installed"]==d["available"]=="v1.0.3" and not d["ready"], d'
 grep -F 'LXC_RELEASE_API_FIXTURE_RESPONSE=200' "$mirror_dir/https.log"
 check_update_unchanged
 attach sh -c 'cat /root/hrcore-hosts-before-api-test > /etc/hosts; rm /root/hrcore-hosts-before-api-test'
 sudo iptables -t nat -D PREROUTING -i lxcbr0 -s 10.0.3.50/32 -d 10.0.3.1/32 -p tcp --dport 443 -j REDIRECT --to-ports 18443
 api_redirect_active=false
 echo LXC_CURRENT_UPDATE_NOOP_PASS
fi
run_install --reinstall
attach cat /var/lib/hydraroute/panel-tls/panel.crt > /tmp/hrcore-lab-cert.crt
check_peer
attach bash -c 'set -eu; set -- /var/backups/hydraroute/uninstall.*; test "$#" -eq 1; test "$(cat "$1/var/lib/hydraroute/state/reinstall-fixture")" = retained; test ! -e /var/lib/hydraroute/state/reinstall-fixture; test "$(cat /opt/hrcore-unrelated-fixture/xray)" = untouched; test "$(stat -c %a "$1")" = 700'
echo LXC_MENU_REINSTALL_PASS
# Run the actual user-facing uninstaller in the disposable container.
attach sh -c 'cat > /root/hrcore-uninstall.sh' < deploy/uninstall.sh
attach bash /root/hrcore-uninstall.sh --check
check_peer
attach sh -c 'mkdir -p /opt/hrcore-unrelated-fixture; echo untouched > /opt/hrcore-unrelated-fixture/xray'
python3 tests/installer/interactive-install.py --uninstall sudo lxc-attach -n "$name" -- bash /root/hrcore-uninstall.sh
attach bash -c '
 set -eu
 for unit in hydraroute-core.service hydraroute-update.service; do
  test "$(systemctl show "$unit" -p LoadState --value)" = not-found
 done
 test ! -e /usr/local/libexec/hydraroute
 test ! -e /var/lib/hydraroute
 test "$(cat /opt/hrcore-unrelated-fixture/xray)" = untouched
 set -- /var/backups/hydraroute/uninstall.*
 test "$#" -eq 2
 for backup in "$@"; do
  test -d "$backup/var/lib/hydraroute/state"
  test -f "$backup/usr/local/libexec/hydraroute/hrapi"
  test "$(stat -c %a "$backup")" = 700
 done
'
echo LXC_UNINSTALL_BACKUP_PASS
run_install
attach systemctl is-active hydraroute-core
attach systemctl is-active hydraroute-update
attach cat /var/lib/hydraroute/panel-tls/panel.crt > /tmp/hrcore-lab-cert.crt
check_peer
attach bash -c 'set -eu; set -- /var/backups/hydraroute/uninstall.*; test "$#" -eq 2; test -f "$1/usr/local/libexec/hydraroute/hrapi"; test -f "$2/usr/local/libexec/hydraroute/hrapi"; test "$(cat /opt/hrcore-unrelated-fixture/xray)" = untouched'
attach python3 -c 'import json; d=json.load(open("/var/lib/hydraroute/state/auth/credentials.json")); assert d["username"]=="installerlab"'
echo LXC_CUSTOM_LOGIN_PASS
echo "LXC_REINSTALL_PASS mode=$LAB_MODE"
