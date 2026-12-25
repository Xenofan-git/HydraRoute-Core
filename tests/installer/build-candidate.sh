#!/bin/bash
set -euo pipefail
out="${1:?candidate directory required}"
mkdir -p "$out"
case "$(uname -m)" in
 x86_64) arch=amd64; digest=eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce;;
 aarch64|arm64) arch=arm64; digest=913432ba34b5775dbbfbaca5507f7e6c68ef6bfe1a44c1445bbd1d024d64301d;;
 *) echo "Unsupported native build architecture" >&2; exit 1;;
esac
test "${LAB_ARCH:-$arch}" = "$arch"
# Native runner, pinned custom Xray from the stable release.
curl -fsSL --retry 3 "https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0/xray-linux-$arch" -o "$out/xray-linux-$arch"
printf '%s  %s\n' "$digest" "$out/xray-linux-$arch" | sha256sum -c -
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags='-X hydraroute.local/core/internal/panelupdate.Version=v1.0.3' -o "$out/hrapi-linux-$arch" ./cmd/hrapi
cp deploy/systemd/hydraroute-{core,update,tproxy}.service deploy/systemd/hydraroute-tproxy.socket deploy/systemd/90-native-tproxy.conf deploy/sysusers/hydraroute-core.conf deploy/uninstall.sh deploy/native-tproxy.sh "$out/"
(cd "$out"; sha256sum "hrapi-linux-$arch" "xray-linux-$arch" hydraroute-core.service hydraroute-update.service hydraroute-core.conf uninstall.sh hydraroute-tproxy.service hydraroute-tproxy.socket 90-native-tproxy.conf native-tproxy.sh > SHA256SUMS)
bash deploy/install.sh --verify-only --bundle "$out"
