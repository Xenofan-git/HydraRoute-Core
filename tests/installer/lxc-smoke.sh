#!/bin/bash
# GitHub-hosted disposable Ubuntu runner ONLY. Never run on a production host.
set -euo pipefail
: "${GITHUB_ACTIONS:?Use a disposable GitHub Actions runner}"
: "${LAB_DIST:?}"
: "${LAB_RELEASE:?}"
: "${LAB_MODE:?}"
[[ "$LAB_MODE" = online || "$LAB_MODE" = offline ]]
name=hrcore-installer-lab
cleanup() {
 rc=$?
 if (( rc != 0 )); then
  sudo lxc-info -n "$name" || true
  sudo iptables -vnL FORWARD || true
  sudo iptables -t nat -vnL POSTROUTING || true
  sudo lxc-attach -n "$name" -- ip -4 route show || true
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
# Set the guest's own networkd configuration to match the LXC address;
# the first matching .network file wins. Do not mix DHCP and static IP.
rootfs="/var/lib/lxc/$name/rootfs"
sudo install -d -o 1000000 -g 1000000 "$rootfs/etc/systemd/network"
cat <<'EOF' | sudo tee "$rootfs/etc/systemd/network/00-hrcore-lab.network" >/dev/null
[Match]
Name=eth0
[Network]
DHCP=no
Address=10.0.3.50/24
Gateway=10.0.3.1
EOF
sudo chown 1000000:1000000 "$rootfs/etc/systemd/network/00-hrcore-lab.network"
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
# Assert the address after networkd has completed configuration.
attach systemctl is-active --quiet systemd-networkd
attach networkctl status eth0 --no-pager || true
test "$(attach ip -4 -o addr show dev eth0 scope global | awk '{print $4}')" = 10.0.3.50/24
# Test a harmless systemd service with the same filesystem sandbox options as Core.
# No production service has been installed yet.
attach systemd-run --wait --collect --unit=hrcore-sandbox-preflight -p User=nobody -p NoNewPrivileges=yes -p PrivateTmp=yes -p PrivateDevices=yes -p ProtectSystem=strict -p ProtectHome=yes -p ProtectKernelTunables=yes -p ProtectKernelModules=yes -p ProtectControlGroups=yes -p RestrictNamespaces=yes /usr/bin/true
echo LXC_SYSTEMD_SANDBOX_PREFLIGHT_PASS
# Use the lab host resolver, without changing production DNS.
resolver=$(awk '$1=="nameserver" && $2 !~ /^127\./ && $2 ~ /^[0-9.]+$/ {print $2; exit}' /run/systemd/resolve/resolv.conf /etc/resolv.conf 2>/dev/null || true)
[[ -n "$resolver" ]] || { echo "No usable runner upstream DNS resolver" >&2; exit 1; }
attach sh -c 'rm -f /etc/resolv.conf; printf "nameserver %s\n" "$1" > /etc/resolv.conf' sh "$resolver"
test "$(attach systemd-detect-virt)" = lxc
sudo grep -Eq '^lxc.idmap = u 0 1000000 65536' "/var/lib/lxc/$name/config"
# Minimal bootstrap. Separate the dependency/bootstrap failure from the release download.
attach getent ahostsv4 github.com >/dev/null || { echo "LAB_NETWORK_DNS_FAILED" >&2; exit 1; }
echo LAB_NETWORK_DNS_PASS
attach bash -c 'command -v curl >/dev/null && test -s /etc/ssl/certs/ca-certificates.crt || (apt-get update && apt-get install -y --no-install-recommends curl ca-certificates)'
attach sh -c 'cat > /root/hrcore-install.sh' < deploy/install.sh
if [[ "$LAB_MODE" = offline ]]; then
 # Offline acceptance uses official release files fetched on the host,
 # with guest dependencies provisioned before invoking the installer.
 bundle=$(mktemp -d)
 release=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.1
 for f in SHA256SUMS hrapi-linux-amd64 xray-linux-amd64 hydraroute-core.service hydraroute-update.service hydraroute-core.conf; do
  curl -fsSL --retry 2 "$release/$f" -o "$bundle/$f"
 done
 bash deploy/install.sh --verify-only --bundle "$bundle"
 attach apt-get update
 attach apt-get install -y --no-install-recommends python3 openssl iproute2 util-linux mawk coreutils
 attach mkdir -m 0700 /root/hrcore-bundle
 tar -C "$bundle" -cf - . | attach tar -C /root/hrcore-bundle -xf -
 rm -rf "$bundle"
 python3 tests/installer/interactive-install.py sudo lxc-attach -n "$name" -- bash /root/hrcore-install.sh --bundle /root/hrcore-bundle
else
 python3 tests/installer/interactive-install.py sudo lxc-attach -n "$name" -- bash /root/hrcore-install.sh
fi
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
echo "LXC_INSTALL_REBOOT_PEER_PASS mode=$LAB_MODE"
