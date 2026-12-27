#!/usr/bin/env bash
# Checks that the golyze on PATH, which has to be that of a release, reports the
# same with Go rules that it built from the compiled packages of the release as
# with those of the full build (see GOLYZE_RULE_BUILD in docs/cli.md). It needs
# go and jq.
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

for build in full prebuilt; do
  echo "== $build"
  status=0
  # Nothing that one build leaves behind may help the other.
  GOLYZE_RULE_BUILD=$build GOLYZE_CACHE=$dir/$build/golyze GOCACHE=$dir/$build/go \
    golyze run --config lint.yaml --format json ./... > "$dir/$build.json" 2> "$dir/$build.err" || status=$?
  cat "$dir/$build.err" "$dir/$build.json"
  echo "$status" > "$dir/$build.status"
done

if [ "$(cat "$dir/full.status")" != 1 ] || ! grep -q '"local/own"' "$dir/full.json" || ! grep -q '"local/errcheck"' "$dir/full.json"; then
  echo "the full build should have reported local/own and local/errcheck" >&2
  exit 1
fi
# golyze compiles everything when it cannot use the compiled packages, and the
# comparison would then be of the full build with itself.
if ! jq -e '.Compiled | length > 0' "$dir"/prebuilt/golyze/worker/*/info.json > /dev/null; then
  echo "golyze did not build from the compiled packages of the release" >&2
  exit 1
fi
diff "$dir/full.status" "$dir/prebuilt.status"
diff "$dir/full.json" "$dir/prebuilt.json"
echo "both builds report the same"
