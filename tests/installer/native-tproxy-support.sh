#!/bin/bash
# Run only on a disposable GitHub-hosted native runner; no TProxy activation.
set -euo pipefail
: "${GITHUB_ACTIONS:?Disposable CI runner required}"
: "${LAB_BUNDLE:?Verified bundle required}"
LAB_BUNDLE=$(realpath "$LAB_BUNDLE")
(cd "$LAB_BUNDLE"; sha256sum -c SHA256SUMS)
test "$(cat /proc/1/comm)" = systemd
if systemd-detect-virt --container --quiet; then echo "Native runner required" >&2; exit 1; fi
for dir in /usr/local/libexec/hydraroute /var/lib/hydraroute /var/lib/hydraroute-tproxy; do sudo test ! -e "$dir"; done
sudo apt-get update
sudo apt-get install -y --no-install-recommends nftables iproute2
cleanup(){
 rc=$?
 if ((rc)); then
  sudo systemctl status hydraroute-core hydraroute-tproxy.service hydraroute-tproxy.socket --no-pager || true
  sudo journalctl -u hydraroute-core -u hydraroute-tproxy.service --no-pager -n 100 || true
 fi
}
trap cleanup EXIT
python3 tests/installer/interactive-install.py --local-only sudo bash deploy/install.sh --local-only --bundle "$LAB_BUNDLE"
sudo systemctl is-active --quiet hydraroute-core.service
sudo test ! -e /etc/systemd/system/hydraroute-tproxy.service
test -z "$(systemctl show hydraroute-core.service -p AmbientCapabilities --value)"
sudo bash "$LAB_BUNDLE/native-tproxy.sh" --install-support "$LAB_BUNDLE"
sudo systemctl is-active --quiet hydraroute-core.service
sudo systemctl is-active --quiet hydraroute-tproxy.service
sudo systemctl is-active --quiet hydraroute-tproxy.socket
test "$(systemctl show hydraroute-core.service -p User --value)" = hydraroute
test "$(systemctl show hydraroute-core.service -p AmbientCapabilities --value)" = cap_net_raw
test "$(systemctl show hydraroute-tproxy.service -p AmbientCapabilities --value)" = cap_net_admin
test "$(sudo stat -c '%U:%G:%a' /run/hydraroute-tproxy/control.sock)" = root:hydraroute:660
sudo test ! -e /var/lib/hydraroute-tproxy/state.json
if sudo nft list table inet hrcore_tproxy_v1 >/dev/null 2>&1; then echo 'Unexpected active interception'; exit 1; fi
sudo systemctl restart hydraroute-tproxy.service hydraroute-core.service
sudo systemctl is-active --quiet hydraroute-core.service
sudo test ! -e /var/lib/hydraroute-tproxy/state.json
sudo bash "$LAB_BUNDLE/native-tproxy.sh" --remove-support "$LAB_BUNDLE"
sudo systemctl is-active --quiet hydraroute-core.service
sudo test ! -e /etc/systemd/system/hydraroute-tproxy.service
sudo test ! -e /etc/systemd/system/hydraroute-core.service.d/90-native-tproxy.conf
test -z "$(systemctl show hydraroute-core.service -p AmbientCapabilities --value)"
sudo bash "$LAB_BUNDLE/uninstall.sh" --check
sudo bash "$LAB_BUNDLE/uninstall.sh" --yes
echo NATIVE_TPROXY_SUPPORT_DEFAULT_OFF_INSTALL_RESTART_REMOVE_PASS
