#!/bin/bash
set -euo pipefail
out="${1:?candidate directory required}"
mkdir -p "$out"
# The stable v1.0.0 release contains the identical audited custom Xray.
# Pin its digest from the saved v1.0.1 manifest, not the current release metadata.
curl -fsSL --retry 3 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0/xray-linux-amd64 -o "$out/xray-linux-amd64"
printf '%s  %s\n' eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce "$out/xray-linux-amd64" | sha256sum -c -
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-X hydraroute.local/core/internal/panelupdate.Version=v1.0.1' -o "$out/hrapi-linux-amd64" ./cmd/hrapi
cp deploy/systemd/hydraroute-{core,update}.service deploy/sysusers/hydraroute-core.conf "$out/"
(cd "$out"; sha256sum hrapi-linux-amd64 xray-linux-amd64 hydraroute-core.service hydraroute-update.service hydraroute-core.conf > SHA256SUMS)
bash deploy/install.sh --verify-only --bundle "$out"
