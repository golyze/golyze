#!/usr/bin/env bash
# Checks that the golyze on PATH, which has to be that of a release, reports the
# same with Go rules that it built from the compiled packages of the release as
# with those of the full build (see GOLYZE_RULE_BUILD in docs/custom-rules.md), and
# picks the faster build by itself. It needs go and jq.
set -euo pipefail
dir=$(mktemp -d)
mkdir "$dir/m"
cd "$dir/m"
printf 'module example.com/m\n\ngo 1.25\n' > go.mod
cat > m.go <<'EOF'
package m

import (
	"os"
	"time"
)

func F() time.Time {
	os.Remove("f")
	return time.Now()
}
EOF
golyze rule new own
golyze rule add github.com/kisielk/errcheck/errcheck@v1.30.0
# Passed by path, since the release can look for another name than this commit.
printf 'rules:\n  local/own: error\n  local/errcheck: error\n' > lint.yaml

# lint NAME BUILD GOCACHE
lint() {
  echo "== $1"
  local status=0
  # Nothing that one build leaves in golyze's cache may help another.
  GOLYZE_RULE_BUILD=$2 GOLYZE_CACHE=$dir/$1/golyze GOCACHE=$3 \
    golyze run --config lint.yaml --format json ./... > "$dir/$1.json" 2> "$dir/$1.err" || status=$?
  cat "$dir/$1.err" "$dir/$1.json"
  echo "$status" > "$dir/$1.status"
  # How golyze was built.
  jq -r '"packages compiled besides those of the release: \(.Compiled | length); full build: \(.InFull // "" | if . == "" then "-" else . end)"' "$dir/$1"/golyze/worker/*/info.json || true
}
# from_release NAME
from_release() { jq -e '.Compiled | length > 0' "$dir/$1"/golyze/worker/*/info.json > /dev/null; }
# same NAME
same() {
  diff "$dir/full.status" "$dir/$1.status"
  diff "$dir/full.json" "$dir/$1.json"
}

lint full full "$dir/go-full"
lint prebuilt prebuilt "$dir/go-prebuilt"

if [ "$(cat "$dir/full.status")" != 1 ] || ! grep -q '"local/own"' "$dir/full.json" || ! grep -q '"local/errcheck"' "$dir/full.json"; then
  echo "the full build should have reported local/own and local/errcheck" >&2
  exit 1
fi
# golyze compiles everything when it cannot use the compiled packages, and the
# comparison would then be of the full build with itself.
if ! from_release prebuilt; then
  echo "golyze did not build from the compiled packages of the release" >&2
  exit 1
fi
same prebuilt
echo "both builds report the same"

# setup-go sets GOTOOLCHAIN=local, with which auto downloads no Go. This checkout can
# have a later one than the release.
export GOTOOLCHAIN=auto
lint auto-cold auto "$dir/go-auto"
if grep -q 'set it to full or prebuilt' "$dir/auto-cold.err"; then
  echo "v0.0.8 and older have no auto"
  exit
fi
same auto-cold
if ! from_release auto-cold; then
  echo "without a build cache, auto should have used the compiled packages of the release" >&2
  exit 1
fi
lint auto-warm auto "$dir/go-full"
same auto-warm
if from_release auto-warm; then
  echo "with all packages in the build cache, auto should have used those" >&2
  exit 1
fi
echo "auto picks the build that has less to compile"
