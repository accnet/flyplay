#!/bin/sh
# Builds release binaries for the supported platforms into dist/.
# Usage: sh scripts/build.sh            (all platforms)
#        sh scripts/build.sh linux/amd64
set -eu
cd "$(dirname "$0")/.."
targets="${*:-linux/amd64 linux/arm64 windows/amd64 darwin/arm64}"
version=$(sed -n 's/.*Version *= *"\(.*\)".*/\1/p' embed.go | head -1)
mkdir -p dist
for t in $targets; do
  os=${t%/*}; arch=${t#*/}
  out="dist/flyarcade-$version-$os-$arch"
  [ "$os" = windows ] && out="$out.exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "$out" ./cmd/flyarcade
done
ls -lh dist | grep flyarcade-
