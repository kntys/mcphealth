#!/usr/bin/env bash
# Usage: scripts/build-release.sh v0.2.0
# Builds the release archives and checksums.txt into dist/.
set -euo pipefail
tag=${1:?usage: build-release.sh vX.Y.Z}
cd "$(dirname "$0")/.."
rm -rf dist
mkdir dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os=${target%/*} arch=${target#*/}
  bin=mcphealth
  [ "$os" = windows ] && bin=mcphealth.exe
  dir="$work/$os-$arch"
  mkdir "$dir"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${tag#v}" -o "$dir/$bin" .
  cp LICENSE README.md "$dir/"
  # Names carry no version, so that releases/latest/download/ links keep working.
  if [ "$os" = windows ]; then
    (cd "$dir" && zip -q - "$bin" LICENSE README.md) > "dist/mcphealth-$os-$arch.zip"
  else
    tar -C "$dir" -czf "dist/mcphealth-$os-$arch.tar.gz" "$bin" LICENSE README.md
  fi
done
(cd dist && sha256sum mcphealth-* > checksums.txt)
