#!/usr/bin/env bash
# Run with a dedicated directory holding the exact original public assets.
set -euo pipefail
script="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)/deploy/release/stage-v1.0.2-correction.py"
original="$(cd "$1" && pwd)"
work="$(mktemp -d "$(dirname "$original")/.verify-correction.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/input" "$work/combined"
for f in "$original"/*; do ln -- "$f" "$work/input/"; done
python3 "$script" "$work/input" "$work/staged"
cmp "$work/staged/docker-install.sh" "$(dirname "$script")/../docker/bootstrap.sh"
for f in "$work/input"/*; do ln -- "$f" "$work/combined/"; done
for f in "$work/staged"/*; do
    rm -f -- "$work/combined/${f##*/}"
    ln -- "$f" "$work/combined/"
done
(cd "$work/combined" && sha256sum --strict -c SHA256SUMS)
test "$(find "$work/staged" -type f | wc -l)" = 4
for f in "$work/input"/*; do
    case "${f##*/}" in docker-install.sh|Xray-BUILD-MANIFEST.txt|SHA256SUMS) continue;; esac
    cmp -- "$f" "$work/combined/${f##*/}"
done
if python3 "$script" "$work/input" "$work/staged"; then exit 1; fi
mkdir "$work/existing-empty"
if python3 "$script" "$work/input" "$work/existing-empty"; then exit 1; fi
test -z "$(ls -A "$work/existing-empty")"
rm -- "$work/input/SHA256SUMS"
printf 'untrusted\n' > "$work/input/SHA256SUMS"
if python3 "$script" "$work/input" "$work/mutated-manifest"; then exit 1; fi
rm -- "$work/input/SHA256SUMS"
ln -- "$original/SHA256SUMS" "$work/input/"
rm -- "$work/input/hrapi-linux-arm64"
printf 'untrusted\n' > "$work/input/hrapi-linux-arm64"
if python3 "$script" "$work/input" "$work/mutated-elf"; then exit 1; fi
rm -- "$work/input/hrapi-linux-arm64"
ln -s -- "$original/hrapi-linux-arm64" "$work/input/"
if python3 "$script" "$work/input" "$work/symlink-elf"; then exit 1; fi
test ! -e "$work/mutated-manifest" && test ! -e "$work/mutated-elf" && test ! -e "$work/symlink-elf"
echo 'PASS: byte identity, updated complete manifest, nonclobber, and invalid input refusal'
