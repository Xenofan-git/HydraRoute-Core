#!/bin/bash
# GitHub-hosted disposable Ubuntu runner ONLY. Never run on a production host.
set -euo pipefail
: "${GITHUB_ACTIONS:?Use a disposable GitHub Actions runner}"
: "${LAB_DIST:?}"
: "${LAB_RELEASE:?}"
name=hrcore-installer-lab
cleanup() {
 rc=$?
 if (( rc != 0 )); then
  sudo lxc-info -n "$name" || true
  sudo journalctl -k -b --no-pager -n 250 | grep -Ei 'apparmor|denied|audit' | tail -60 || true
  sudo lxc-attach -n "$name" -- systemctl --failed --no-pager || true
  sudo lxc-attach -n "$name" -- journalctl -b -u systemd-networkd -u systemd-resolved --no-pager -n 80 || true
  sudo tail -100 /tmp/hrcore-lxc-start.log 2>/dev/null || true
  sudo tail -80 /tmp/hrcore-lxc-console.log 2>/dev/null || true
 fi
 sudo lxc-stop -n "$name" -k 2>/dev/null || true
 sudo lxc-destroy -n "$name" 2>/dev/null || true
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
# Explicitly test an unprivileged user namespace; do not disable AppArmor.
sudo usermod --add-subuids 1000000-1065535 --add-subgids 1000000-1065535 root
cat > /tmp/hrcore-lxc.conf <<'EOF'
lxc.net.0.type = veth
lxc.net.0.link = lxcbr0
lxc.net.0.flags = up
lxc.net.0.ipv4.address = 10.0.3.50/24
lxc.net.0.ipv4.gateway = 10.0.3.1
lxc.idmap = u 0 1000000 65536
lxc.idmap = g 0 1000000 65536
EOF
sudo lxc-create -n "$name" -f /tmp/hrcore-lxc.conf -t download -- -d "$LAB_DIST" -r "$LAB_RELEASE" -a amd64
# Use LXC's standard generated AppArmor profile for systemd system containers.
# Nesting is a documented platform option, not an installer-side modification.
# This is a disposable lab, with an unprivileged user mapping and AppArmor retained.
printf '%s\n' 'lxc.apparmor.profile = generated' 'lxc.apparmor.allow_nesting = 1' | sudo tee -a "/var/lib/lxc/$name/config" >/dev/null
sudo grep -E '^lxc\.(idmap|apparmor|net\.0\.ipv4)' "/var/lib/lxc/$name/config"
sudo aa-status --enabled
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
attach cat /proc/1/attr/current
attach cat /proc/1/uid_map
# Test a harmless systemd service with the same filesystem sandbox options as Core.
# No production service has been installed yet.
attach systemd-run --wait --collect --unit=hrcore-sandbox-preflight -p User=nobody -p NoNewPrivileges=yes -p PrivateTmp=yes -p PrivateDevices=yes -p ProtectSystem=strict -p ProtectHome=yes -p ProtectKernelTunables=yes -p ProtectKernelModules=yes -p ProtectControlGroups=yes -p RestrictNamespaces=yes /usr/bin/true
echo LXC_SYSTEMD_SANDBOX_PREFLIGHT_PASS
# The disposable runner's DHCP bridge DNS may not forward correctly.
# Use the runner's actual non-loopback upstream resolver only in the lab guest.
resolver=$(awk '$1=="nameserver" && $2 !~ /^127\./ && $2 ~ /^[0-9.]+$/ {print $2; exit}' /run/systemd/resolve/resolv.conf /etc/resolv.conf 2>/dev/null || true)
if ! attach getent ahostsv4 github.com >/dev/null; then
 [[ -n "$resolver" ]] || { echo "No usable runner upstream DNS resolver" >&2; exit 1; }
 attach sh -c 'rm -f /etc/resolv.conf; printf "nameserver %s\n" "$1" > /etc/resolv.conf' sh "$resolver"
fi
attach getent ahostsv4 github.com >/dev/null || { echo "Lab guest cannot resolve GitHub" >&2; exit 1; }
test "$(attach systemd-detect-virt)" = lxc
sudo grep -Eq '^lxc.idmap = u 0 1000000 65536' "/var/lib/lxc/$name/config"
# Minimal bootstrap: everything else is the candidate installer's responsibility.
attach bash -c 'command -v curl >/dev/null && test -s /etc/ssl/certs/ca-certificates.crt || (apt-get update && apt-get install -y --no-install-recommends curl ca-certificates)'
attach sh -c 'cat > /root/hrcore-install.sh' < deploy/install.sh
python3 tests/installer/interactive-install.py sudo lxc-attach -n "$name" -- bash /root/hrcore-install.sh
attach systemctl is-active hydraroute-core hydraroute-update
attach systemctl is-enabled hydraroute-core hydraroute-update
ipaddr=$(attach ip -j -4 addr show scope global | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["addr_info"][0]["local"])')
attach cat /var/lib/hydraroute/panel-tls/panel.crt > /tmp/hrcore-lab-cert.crt
check_peer() {
 test "$(curl --noproxy '*' --cacert /tmp/hrcore-lab-cert.crt --max-time 5 -sS -o /dev/null -w '%{http_code}' "https://$ipaddr:17890/login")" = 200
 test "$(curl --noproxy '*' --cacert /tmp/hrcore-lab-cert.crt --max-time 5 -sS -o /dev/null -w '%{http_code}' "https://$ipaddr:17890/v1/runtime")" = 401
}
check_peer
sudo lxc-stop -n "$name" -t 60
sudo lxc-start -n "$name" -d
sudo lxc-wait -n "$name" -s RUNNING -t 60
for i in $(seq 1 60); do
 if attach systemctl is-active --quiet hydraroute-core && check_peer 2>/dev/null; then break; fi
 sleep 1
done
check_peer
attach systemctl is-active hydraroute-core hydraroute-update
echo LXC_INSTALL_REBOOT_PEER_PASS
