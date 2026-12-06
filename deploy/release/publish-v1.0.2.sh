#!/bin/bash
# One-time, exact-artifact publication from the approved release branch.
set -euo pipefail
: "${GITHUB_ACTIONS:?GitHub-hosted release runner required}"
: "${GITHUB_SHA:?}"
: "${CORE_RUN:?}"
: "${LXC_RUN:?}"
: "${DOCKER_RUN:?}"
test "$GITHUB_REPOSITORY" = Xenofan-git/HydraRoute-Core
test "$GITHUB_REF" = refs/heads/release/v1.0.2
test "$(git rev-parse HEAD)" = "$GITHUB_SHA"
repo="$GITHUB_REPOSITORY"
version=v1.0.2
for run in "$CORE_RUN" "$LXC_RUN" "$DOCKER_RUN"; do
 gh api "repos/$repo/actions/runs/$run" | jq -e --arg sha "$GITHUB_SHA" '.head_sha==$sha and .status=="completed" and .conclusion=="success"' >/dev/null
done
# This release must not replace any existing tag or release.
test -z "$(git ls-remote origin refs/tags/v1.0.2)"
test "$(git ls-remote origin refs/heads/main | cut -f1)" = 53679df2b83e58f9e0c2b244c9c5248ed081af20
git merge-base --is-ancestor 53679df2b83e58f9e0c2b244c9c5248ed081af20 "$GITHUB_SHA"
work="$RUNNER_TEMP/hrcore-release-v102"
mkdir -p "$work/assets"
out="$work/assets"
for arch in amd64 arm64; do
 gh run download "$LXC_RUN" --repo "$repo" -n "hrcore-candidate-$arch" -D "$work/native-$arch"
 (cd "$work/native-$arch"; sha256sum -c SHA256SUMS)
 install -m 755 "$work/native-$arch/hrapi-linux-$arch" "$out/"
 install -m 755 "$work/native-$arch/xray-linux-$arch" "$out/"
 go version -m "$out/hrapi-linux-$arch" | grep -F "vcs.revision=$GITHUB_SHA"
 go version -m "$out/hrapi-linux-$arch" | grep -F "GOARCH=$arch"
 for f in hydraroute-core.service hydraroute-update.service hydraroute-core.conf uninstall.sh; do
  case "$f" in *.service) source="deploy/systemd/$f";; *.conf) source="deploy/sysusers/$f";; *) source="deploy/$f";; esac
  cmp "$source" "$work/native-$arch/$f"
  cp "$source" "$out/$f"
 done
 gh run download "$DOCKER_RUN" --repo "$repo" -n "hrcore-docker-accepted-$arch" -D "$work/docker-$arch"
 (cd "$work/docker-$arch"; sha256sum -c SHA256SUMS)
 jq -e --arg arch "$arch" --arg sha "$GITHUB_SHA" '.[0] | .Architecture==$arch and .Config.Labels["org.opencontainers.image.revision"]==$sha and .Config.Labels["org.opencontainers.image.version"]=="v1.0.2"' "$work/docker-$arch/image-inspect.json" >/dev/null
 cp "$work/docker-$arch/hydraroute-core.tar.gz" "$out/hydraroute-core-docker-$arch.tar.gz"
 docker load -i "$out/hydraroute-core-docker-$arch.tar.gz"
 test "$(docker image inspect -f '{{.Id}}' hydraroute-core:v1.0.2)" = "$(jq -r '.[0].Id' "$work/docker-$arch/image-inspect.json")"
 docker tag hydraroute-core:v1.0.2 "hydraroute-core:v1.0.2-$arch"
done
test "$("$out/hrapi-linux-amd64" -version)" = "$version"
cp "$work/docker-amd64/docker-compose-bundle.tar.gz" "$out/"
cp deploy/install.sh deploy/bootstrap-install.sh "$out/"
cp deploy/docker/bootstrap.sh "$out/docker-install.sh"
gh release download v1.0.1 --repo "$repo" -D "$out" -p Xray-LICENSE.txt -p Xray-BUILD-MANIFEST.txt -p xray-source-4e91203.tar.gz
(cd "$out"; sha256sum -c <<'HASHES'
eb3a8528f9efb3984fdca6d09d9fb456d0fc471e0dfe49a253123337f3c2e9ce  xray-linux-amd64
913432ba34b5775dbbfbaca5507f7e6c68ef6bfe1a44c1445bbd1d024d64301d  xray-linux-arm64
1f256ecad192880510e84ad60474eab7589218784b9a50bc7ceee34c2b91f1d5  Xray-LICENSE.txt
b2102138f88c2a5aeef499ef72019fa0926dc79b7a09675237de80193c268d9e  Xray-BUILD-MANIFEST.txt
a0aa331b11e2d4af8f35b34664478f3f3e12d762ea4faf2810acf3dcd599ecad  xray-source-4e91203.tar.gz
HASHES
sha256sum * > SHA256SUMS
sha256sum -c SHA256SUMS)
bash "$out/install.sh" --verify-only --bundle "$out"
notes="$work/notes.md"
cat > "$notes" <<'NOTES'
## Изменения v1.0.2
- Добавлена установка HydraRoute Core в Docker Engine / Compose на Linux AMD64 и ARM64.
- Два сетевых режима: изолированный Bridge и Host для локального доступа к SOCKS5/DNS.
- Контейнер без root, с постоянным томом, встроенным HTTPS и безопасной инициализацией администратора.
- Готовые архивы Docker-образов и установщик без компиляции; инструкция на русском и английском.
- В панели Docker отключён системный агент обновления: обновление заменой образа.
- Бинарники Core и обычный установщик согласованы с версией v1.0.2. Модифицированный Xray 26.11.9 (4e91203) не менялся.

## Changes v1.0.2
- Native Docker Engine / Compose deployment on Linux AMD64 and ARM64, bridge and explicit host network modes.
- Non-root, read-only container, persistent state, native HTTPS and interactive administrator setup.
- Ready-to-load Docker archives and a no-build installer; bilingual documentation.
- Container-aware update guidance; updates replace the image rather than invoking the system updater.
- Core binaries and native installer report v1.0.2. Project-modified Xray 26.11.9 (4e91203) is unchanged.
NOTES
printf '\n[Source](https://github.com/%s/tree/%s) · [Core CI](https://github.com/%s/actions/runs/%s) · [LXC](https://github.com/%s/actions/runs/%s) · [Docker](https://github.com/%s/actions/runs/%s)\n' "$repo" "$GITHUB_SHA" "$repo" "$CORE_RUN" "$repo" "$LXC_RUN" "$repo" "$DOCKER_RUN" >> "$notes"
gh release create "$version" --repo "$repo" --draft --target "$GITHUB_SHA" --title "HydraRoute Core $version" --notes-file "$notes" "$out/"*
# Verify every asset in the private draft before making it latest.
id=$(gh api "repos/$repo/releases" --paginate --jq '.[] | select(.tag_name=="v1.0.2" and .draft==true) | .id')
test -n "$id"
gh api "repos/$repo/releases/$id" > "$work/release-draft.json"
python3 - "$out" "$work/release-draft.json" <<'PY'
import hashlib,json,sys
from pathlib import Path
out=Path(sys.argv[1])
r=json.loads(Path(sys.argv[2]).read_text())
assert r["tag_name"]=="v1.0.2" and r["draft"] and not r["prerelease"]
assets={a["name"]:a for a in r["assets"]}
assert set(assets)=={f.name for f in out.iterdir()}
for f in out.iterdir():
 with f.open("rb") as h:
  digest=hashlib.file_digest(h,"sha256").hexdigest()
 assert assets[f.name]["digest"]=="sha256:"+digest,f.name
 assert assets[f.name]["size"]==f.stat().st_size,f.name
print("DRAFT_ASSETS_VERIFIED",len(assets))
PY
# Fast-forward only. A concurrent change to main must stop publication.
git push origin "$GITHUB_SHA:refs/heads/main"
gh release edit "$version" --repo "$repo" --draft=false --latest
gh api "repos/$repo/releases/latest" | jq -e --arg v "$version" '.tag_name==$v and (.draft|not) and (.prerelease|not)' >/dev/null
test "$(git ls-remote origin "refs/tags/$version" | cut -f1)" = "$GITHUB_SHA"
# Confirm canonical public release bytes, without a GitHub access token.
for f in "$out/"*; do
 name=${f##*/}
 expected=$(sha256sum "$f" | cut -d' ' -f1)
 actual=$(curl -fsSL --retry 3 --connect-timeout 15 --max-time 300 "https://github.com/$repo/releases/download/$version/$name" | sha256sum | cut -d' ' -f1)
 test "$actual" = "$expected"
 echo "Public download verified: $name"
done
echo "STABLE_RELEASE_V102_PUBLISHED"
