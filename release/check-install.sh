#!/usr/bin/env bash
# Checks that the golyze on PATH is the one of a release, such as v1.2.3, and
# that it lints. It needs go.
set -euo pipefail
tag=$1
bin=$(command -v golyze)
echo "$bin"
got=$(golyze version)
if [ "$got" != "golyze $tag" ]; then
  echo "installed \"$got\" for $tag" >&2
  exit 1
fi

dir=$(mktemp -d)
cd "$dir"
case "$(uname -sm)" in
  "Darwin arm64") platform=darwin_arm64 ;;
  "Darwin x86_64") platform=darwin_amd64 ;;
  "Linux aarch64") platform=linux_arm64 ;;
  "Linux x86_64") platform=linux_amd64 ;;
  *) echo "no archive for $(uname -sm)" >&2; exit 1 ;;
esac
curl -fsSL --retry 3 "https://github.com/golyze/golyze/releases/download/$tag/golyze_$platform.tar.gz" | tar -xz golyze
cmp golyze "$bin"

mkdir m
cd m
printf 'module example.com/m\n\ngo 1.25\n' > go.mod
# Named here, so that the check does not depend on what the default preset holds.
printf 'rules:\n  govet/printf: error\n' > .golyze.yaml
printf 'package m\n\nimport "fmt"\n\nfunc F() { fmt.Printf("%%d", "x") }\n' > m.go
status=0
out=$(golyze run ./...) || status=$?
echo "$out"
if [ "$status" != 1 ] || [[ $out != *govet/printf* ]]; then
  echo "golyze run exited with $status and should have reported govet/printf" >&2
  exit 1
fi
