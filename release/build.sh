#!/usr/bin/env bash
# Builds one archive per platform into dist, byte for byte the same for the
# same commit. It needs GNU tar. Arguments, such as linux/arm64, name the
# platforms to build instead of all of them.
set -euo pipefail
cd "$(dirname "$0")/.."
epoch=$(git log -1 --format=%ct)
rm -rf dist
mkdir dist
if [ $# = 0 ]; then set -- darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; fi
for target in "$@"; do
  os=${target%/*} arch=${target#*/}
  dir=$(mktemp -d)
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "$dir/golyze" ./cmd/golyze
  cp LICENSE README.md docs/third-party-licenses.md "$dir"
  tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner --mode=u=rwX,go=rX -C "$dir" -cf - golyze LICENSE README.md third-party-licenses.md |
    gzip -9n > "dist/golyze_${os}_$arch.tar.gz"
done
cd dist
sha256sum -- *.tar.gz > checksums.txt
