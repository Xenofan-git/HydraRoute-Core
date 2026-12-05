#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
version="${1:?Usage: build-panel-release.sh vMAJOR.MINOR.PATCH output-directory}"
dest="${2:?Output directory required}"
[[ "$version" =~ ^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$ ]] || { echo "Invalid stable version" >&2; exit 1; }
mkdir -p "$dest"
dest="$(realpath "$dest")"
for arch in amd64 arm64; do
 CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-X hydraroute.local/core/internal/panelupdate.Version=$version" -o "$dest/hrapi-linux-$arch" ./cmd/hrapi
done
(cd "$dest"; sha256sum hrapi-linux-amd64 hrapi-linux-arm64 > SHA256SUMS; sha256sum -c SHA256SUMS)
