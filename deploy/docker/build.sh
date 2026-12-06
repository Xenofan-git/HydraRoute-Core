#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
image="${1:-hydraroute-core:local}"
version="${2:-v1.0.2}"
[[ "$version" =~ ^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$ ]] || { echo "Invalid version" >&2; exit 1; }
case "$(uname -m)" in
 x86_64) arch=amd64; digest=eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce;;
 aarch64|arm64) arch=arm64; digest=913432ba34b5775dbbfbaca5507f7e6c68ef6bfe1a44c1445bbd1d024d64301d;;
 *) echo "Unsupported architecture" >&2; exit 1;;
esac
git diff --quiet HEAD -- || { echo "Commit source changes before building an identifiable image" >&2; exit 1; }
revision=$(git rev-parse HEAD)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/bundle"
cp deploy/docker/{Dockerfile,entrypoint.sh} "$work/"
base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0
fetch(){
 curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 "$base/$1" -o "$work/bundle/$2"
 printf '%s  %s\n' "$3" "$work/bundle/$2" | sha256sum -c -
}
fetch "xray-linux-$arch" xray "$digest"
fetch Xray-LICENSE.txt Xray-LICENSE.txt 1f256ecad192880510e84ad60474eab7589218784b9a50bc7ceee34c2b91f1d5
fetch Xray-BUILD-MANIFEST.txt Xray-BUILD-MANIFEST.txt 0b57e3f4e17ded908906a6b30b0cb8ee5d81af9ca3746e0c5be132daf470b6ab
fetch xray-source-4e91203.tar.gz xray-source-4e91203.tar.gz a0aa331b11e2d4af8f35b34664478f3f3e12d762ea4faf2810acf3dcd599ecad
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -buildvcs=true -trimpath \
 -ldflags="-s -w -X hydraroute.local/core/internal/panelupdate.Version=$version" -o "$work/bundle/hrapi" ./cmd/hrapi
test "$("$work/bundle/hrapi" -version)" = "$version"
go version -m "$work/bundle/hrapi" | grep -F "vcs.revision=$revision"
docker build --pull --platform "linux/$arch" --build-arg REVISION="$revision" --build-arg VERSION="$version" -t "$image" "$work"
