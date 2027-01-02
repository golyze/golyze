#!/usr/bin/env bash
# Builds two archives per platform into dist, byte for byte the same for the
# same commit: golyze, and the compiled packages that golyze builds itself from
# with Go rules (see internal/worker/prebuilt.go). It needs GNU tar. Arguments,
# such as linux/arm64, name the platforms to build instead of all of them.
set -euo pipefail
cd "$(dirname "$0")/.."
epoch=$(git log -1 --format=%ct)
rm -rf dist
mkdir dist
if [ $# = 0 ]; then set -- darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; fi
root=$(pwd -P)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/gocache" ./release/gocache

# A main package like the one that golyze generates, in a workspace like its own.
mkdir "$work/main"
cat > "$work/main/main.go" <<'EOF'
package main

import (
	"os"

	"github.com/golyze/golyze/golyzemain"
)

func main() { os.Exit(golyzemain.Main(os.Args[1:], os.Stdout, os.Stderr, nil)) }
EOF
goline=$(go list -m -f '{{.GoVersion}}' github.com/golyze/golyze)
printf 'module golyze.local/worker\n\ngo %s\n' "$goline" > "$work/main/go.mod"
printf 'go %s\n\nuse (\n\t"%s"\n\t"%s"\n)\n' "$goline" "$work/main" "$root" > "$work/main/go.work"

for target in "$@"; do
  os=${target%/*} arch=${target#*/}
  dir=$work/$os-$arch
  mkdir "$dir"
  export GOOS=$os GOARCH=$arch CGO_ENABLED=0
  # The flags are PrebuiltFlags of internal/worker. Besides what golyze needs, the
  # archive has what rules often import. Without -o, the go command discards what it
  # links, so this leaves out the commands of x/tools, which no rule can import.
  compile=(-trimpath "-gcflags=all=-dwarf=false")
  (
    cd "$work/main"
    export GOCACHE=$dir/cache GOWORK=$work/main/go.work GOFLAGS=-mod=readonly
    packages=$(go list -f '{{if and .GoFiles (ne .Name "main")}}{{.ImportPath}}{{end}}' std golang.org/x/tools/go/{analysis,ast,cfg,ssa,types}/...)
    # shellcheck disable=SC2086 # one argument for each package
    go build -buildvcs=false "${compile[@]}" "-pgo=$root/cmd/golyze/default.pgo" -ldflags '-s -w' . $packages
  )
  prebuilt=dist/golyze_${os}_$arch.gocache
  "$work/gocache" "$dir/cache" "$prebuilt" "$epoch"
  sum=$(sha256sum "$prebuilt" | cut -d ' ' -f 1)
  # Set by the linker, the checksum changes none of the packages in the archive. Those
  # are what golyze is linked from: without -dwarf=false, they would all be compiled
  # again, for debug information that -w leaves out.
  GOCACHE=$dir/cache go build "${compile[@]}" -ldflags "-s -w -X github.com/golyze/golyze/internal/worker.prebuiltSum=$sum" -o "$dir/golyze" ./cmd/golyze
  rm -rf "$dir/cache"
  cp LICENSE README.md docs/third-party-licenses.md "$dir"
  tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner --mode=u=rwX,go=rX -C "$dir" -cf - golyze LICENSE README.md third-party-licenses.md |
    gzip -9n > "dist/golyze_${os}_$arch.tar.gz"
done
cd dist
sha256sum -- *.tar.gz *.gocache > checksums.txt
