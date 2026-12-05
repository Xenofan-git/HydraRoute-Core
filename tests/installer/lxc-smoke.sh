#!/bin/bash
# GitHub-hosted disposable Ubuntu runner ONLY. Never run on a production host.
set -euo pipefail
: "${GITHUB_ACTIONS:?Use a disposable GitHub Actions runner}"
: "${LAB_DIST:?}"
: "${LAB_RELEASE:?}"
name=hrcore-installer-lab
cleanup() {
 sudo lxc-stop -n "$name" -k 2>/dev/null || true
 sudo lxc-destroy -n "$name" 2>/dev/null || true
}
trap cleanup EXIT
sudo apt-get update
sudo apt-get install -y --no-install-recommends lxc lxc-templates uidmap dnsmasq-base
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
lxc.idmap = u 0 1000000 65536
lxc.idmap = g 0 1000000 65536
EOF
sudo lxc-create -n "$name" -f /tmp/hrcore-lxc.conf -t download -- -d "$LAB_DIST" -r "$LAB_RELEASE" -a amd64
sudo lxc-start -n "$name" -d -l DEBUG -o /tmp/hrcore-lxc-start.log
sudo lxc-wait -n "$name" -s RUNNING -t 60
attach() { sudo lxc-attach -n "$name" -- "$@"; }
for i in $(seq 1 60); do
 if attach systemctl show -p Version --value >/dev/null 2>&1 && attach ip -4 addr show scope global | grep -q 'inet '; then break; fi
 sleep 1
done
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
