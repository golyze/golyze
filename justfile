default:
    @just --list

# For the recipes that run tests. The collector took a fifth of their CPU time, much of it
# in go commands that end before they need the memory. A golyze for which these are set
# does not limit its memory itself, so the tests of that unset them.
collect_less := 'export GOGC="${GOGC:-400}" GOMEMLIMIT="${GOMEMLIMIT:-4GiB}"'

# For a golyze that builds itself with Go rules, which it does with this setting: with
# another one, the go command finds nothing of what is compiled here.
worker_cgo := if os() == "macos" { "" } else { "CGO_ENABLED=0" }

# Run every check CI runs, but test-neovim, which needs a Neovim.
check: format-check lint test lint-actions

format:
    gofmt -w .golyze/rules cmd bench internal golyzemain release

format-check:
    test -z "$(gofmt -l .golyze/rules cmd bench internal golyzemain release)" || (gofmt -l .golyze/rules cmd bench internal golyzemain release && exit 1)

# golyze is built rather than run with `go run`, which turns every exit code
# into 1.
# golyze's own rules are a Go module of their own, which `./...` leaves out.
lint: yaml-extension conflict-markers action-tags artifact-overwrite docs-readers
    go vet ./...
    {{ worker_cgo }} go build -o dist/golyze ./cmd/golyze
    dist/golyze run ./...
    cd .golyze/rules && go vet ./... && ../../dist/golyze run ./...

# A merge resolved in an editor can leave diff3's base marker behind, which
# neither the Go tools nor Markdown complain about. `=======` is left out
# because Markdown uses it for headings.
conflict-markers:
    ! git grep -n -E '^(<<<<<<<|\|\|\|\|\|\|\||>>>>>>>)( |$)'

# Third-party code keeps the names its upstream uses, and GitHub ignores the
# settings of the issue chooser in a config.yaml.
yaml-extension:
    #!/usr/bin/env bash
    set -euo pipefail
    files=$(git ls-files --cached --others --exclude-standard -- '*.yml' ':!internal/third_party' ':!.github/ISSUE_TEMPLATE/config.yml')
    if [ -n "$files" ]; then
        printf 'rename these files to .yaml:\n%s\n' "$files" >&2
        exit 1
    fi

# `gh actions-lock --verify` only warns about a commit hash, and actions.lock
# then does not cover the action.
action-tags:
    #!/usr/bin/env bash
    set -euo pipefail
    if git grep --untracked -nE '^[^#]*uses:.*@[0-9a-f]{40}' -- .github; then
        echo 'name a version tag in these lines, then run `gh actions-lock`' >&2
        exit 1
    fi

# Without it, a re-run leaves two artifacts of one name, and a job that downloads
# it can get the one of the earlier attempt.
artifact-overwrite:
    #!/usr/bin/env bash
    set -euo pipefail
    steps=$(git ls-files --cached --others --exclude-standard -- '.github/*.yaml' | while read -r file; do
        # A step lasts until a line that is not indented deeper than its dash.
        awk '
            function check() { if (upload && !overwrite) print FILENAME ":" upload; upload = overwrite = 0 }
            /^ *(#|$)/ { next }
            { match($0, /^ */) }
            RLENGTH <= indent { check() }
            /^ *- / && !upload { indent = RLENGTH }
            /^ *(- )?uses: *actions\/upload-artifact@/ { upload = FNR }
            /^ *overwrite: true *(#.*)?$/ { overwrite = 1 }
            END { check() }
        ' "$file"
    done)
    if [ -n "$steps" ]; then
        printf '%s\n' "$steps"
        echo 'add `overwrite: true` to the `with:` of these steps' >&2
        exit 1
    fi

# On a pull request that changes nothing but documentation, CI runs only
# test-docs and test-neovim, so a test elsewhere that reads it would not run.
docs-readers:
    #!/usr/bin/env bash
    set -euo pipefail
    if git grep --untracked -nE '"(\.\./)+(docs/.*|bench/README|[^/"]+)\.md"' -- '*_test.go' ':!internal/doctest' ':!internal/third_party' ':!internal/cli/lsp_nvim*_test.go'; then
        echo 'move these tests to internal/doctest' >&2
        exit 1
    fi

# CI runs these three in jobs of their own, test-cli in two. One
# `go test ./...` would run internal/cli in one process, which can pass go
# test's limit of 10 minutes.
test *args: (test-others args) (test-release args) (test-cli args)

# Everything that test-release and test-cli leave out. internal/engine takes as
# long as all the others, and its tests run one after the other on two cores at
# most, so three processes share them while the other packages use what is left.
# LEAVE_OUT is an extended regular expression for packages to leave out, with which
# CI skips those that a pull request cannot fail or that another job tests.
test-others *args:
    #!/usr/bin/env bash
    set -euo pipefail
    {{ collect_less }}
    packages=$(go list ./... | grep -vE '/internal/cli$')
    if [ -n "${LEAVE_OUT:-}" ]; then packages=$(grep -vE "$LEAVE_OUT" <<< "$packages"); fi
    engine= failed=0
    if grep -q '/internal/engine$' <<< "$packages"; then
        packages=$(grep -v '/internal/engine$' <<< "$packages")
        PROCESSES=3 just spread ./internal/engine {{ args }} &
        engine=$!
    fi
    # go test starts the packages in this order. The tests of this one run one after the
    # other and take the longest, so the others would be done long before it.
    packages=$(awk '/\/third_party\/staticcheck$/ { print; next } { rest = rest $0 "\n" } END { printf "%s", rest }' <<< "$packages")
    go test {{ args }} -skip '^TestReleasedGolyze$' $packages || failed=1
    if [ -n "$engine" ]; then wait "$engine" || failed=1; fi
    (cd .golyze/rules && go test {{ args }} ./...) || failed=1
    exit "$failed"

# Builds a release of this source and compares its two ways to build Go rules, the
# full build and GOLYZE_RULE_BUILD=prebuilt, and checks what auto picks: all have to
# report the same, also in golyze's own lint.
test-release *args:
    go test {{ args }} -run '^TestReleasedGolyze$' ./internal/worker

# The tests that read README.md and docs, which docs-readers keeps here.
test-docs *args:
    go test {{ args }} ./internal/doctest

# internal/cli takes as long as all other packages together. Its tests change
# the working directory and the environment, which rules out t.Parallel except
# below a test that does neither, so they are spread over processes instead.
# SHARD=1/2 runs half of them, for a job of CI.
test-cli *args:
    #!/usr/bin/env bash
    set -euo pipefail
    {{ collect_less }}
    dir=$(mktemp -d)
    trap 'rm -r "$dir"' EXIT
    # Or every process would link the golyze that its tests with Go rules run.
    {{ worker_cgo }} go build -o "$dir/golyze" ./cmd/golyze
    # They wait for git and go most of the time, so four would leave cores idle.
    PROCESSES=8 GOLYZE_TEST_GOLYZE="$dir/golyze" just spread ./internal/cli {{ args }}

# Runs the tests of one package in PROCESSES processes at once. Each takes the
# next few tests when it is done, so that all end at about the same time. Of a
# process that passes, nothing is shown, unless there is a -v. The slowest tests are
# listed at the end: the times are of a busy machine, so compare them with each other.
# SHARD=1/2 runs half of the tests.
[private]
spread package *args:
    #!/usr/bin/env bash
    set -euo pipefail
    # The -run that picks the tests of a process would replace this one.
    if [[ " {{ args }}" =~ \ --?run[=\ ] ]]; then
        exec go test {{ args }} {{ package }}
    fi
    dir=$(mktemp -d)
    trap 'rm -r "$dir"' EXIT
    # The test binary knows the flags of go test under longer names, and not
    # those for the build.
    build=() flags=()
    for arg in {{ args }}; do
        case "$arg" in
            -vet=* | -race | -tags=*) build+=("$arg") ;;
            -*) flags+=("-test.${arg#-}") ;;
            *) echo "write the value of a flag after a =, not as $arg" >&2; exit 2 ;;
        esac
    done
    go test "${build[@]}" -c -o "$dir/test" {{ package }}
    cd {{ package }}
    shard=${SHARD:-1/1}
    "$dir/test" -test.list . | grep -E '^(Test|Example|Fuzz)' | awk -v i="${shard%/*}" -v n="${shard#*/}" 'NR % n == i % n' > "$dir/names"
    cat > "$dir/some" <<'EOF'
    #!/usr/bin/env bash
    binary=$1 count=$2 flags=("${@:3:$2}")
    shift $((2 + count))
    names=$(IFS='|'; echo "$*")
    out=$("$binary" -test.v "${flags[@]}" -test.timeout 10m -test.run "^($names)\$" 2>&1)
    code=$?
    # The time of a test does not have that of its parallel subtests in it.
    sed -nE 's/^ *--- [A-Z]+: ([^/ ]*)[^ ]* \(([0-9.]+)s\)$/\2s \1/p' <<< "$out" | sort -rn | awk '!seen[$2]++' >> "$binary.times"
    if [[ " ${flags[*]}" == *" -test.v"* ]]; then
        printf '%s\n' "$out"
    elif [ "$code" != 0 ]; then
        grep -vE '^(=== (RUN|PAUSE|CONT|NAME) | *--- (PASS|SKIP): )' <<< "$out"
    fi
    if [ "$code" != 0 ]; then
        echo "FAIL: a process with these tests: $*"
        exit 1
    fi
    EOF
    trap 'echo "slowest:"; sort -rn "$dir/test.times" | awk "NR <= 10"; rm -r "$dir"' EXIT
    # xargs goes on after a process that fails, and fails at the end.
    # Four tests at a time start fewer processes, but in a package with few tests, a slow
    # one would hold up those after it.
    at_once=$(($(wc -l < "$dir/names") / 50 + 1))
    xargs -P "${PROCESSES:-4}" -n "$((at_once < 4 ? at_once : 4))" bash "$dir/some" "$dir/test" "${#flags[@]}" "${flags[@]}" < "$dir/names"
    echo "ok  {{ package }}: $(wc -l < "$dir/names") tests in ${SECONDS}s"

# Lints the test data of golyze's dependencies and of go/types with every
# built-in rule, see internal/crashcheck. CI runs it when a linter or the
# toolchain changes.
crash-check:
    go run ./internal/crashcheck

# Looks for files that decide what golyze reports and that its cache does not
# know of, see internal/cachetest/trace. It needs Linux and strace. CI runs it when
# what golyze reads or caches changes.
cache-trace *args:
    #!/usr/bin/env bash
    set -euo pipefail
    bin=$(mktemp -d)
    trap 'rm -r "$bin"' EXIT
    {{ collect_less }}
    {{ worker_cgo }} go build -o "$bin/golyze" ./cmd/golyze
    go run ./internal/cachetest/trace -golyze "$bin/golyze" -source "$PWD" {{ args }}

# The packages that work concurrently, with the race detector: a data race passes
# every other check. SHARD=1/2 runs half of the tests. CI runs it when one of the
# packages changes, see race.yaml.
test-race *args:
    #!/usr/bin/env bash
    set -euo pipefail
    {{ collect_less }}
    failed=0
    for package in load check driver engine; do
        just spread "./internal/$package" -race {{ args }} || failed=1
    done
    exit "$failed"

# The configuration of docs/editors.md in the Neovim that GOLYZE_TEST_NVIM
# names. CI runs it with the versions in ci.yaml; `just test` skips it.
test-neovim *args:
    test -n "${GOLYZE_TEST_NVIM:-}"
    go test {{ args }} -run '^TestNeovim' ./internal/cli

build:
    go build ./...

# Compiles golyze for the platforms of a release besides Linux on amd64. CI runs it
# on pull requests, and release/build.sh on main.
build-platforms:
    #!/usr/bin/env bash
    set -euo pipefail
    for target in darwin/amd64 darwin/arm64 linux/arm64; do
        GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /dev/null ./cmd/golyze
    done

# Check the code of the documentation site, build it, and check the links and
# anchors of the Markdown and of the built pages. The site turns a link to a
# file it does not show into one to GitHub, so only the Markdown shows that such
# a file is missing.
site-check: site-install && site-links
    cd site && corepack pnpm run format:check
    cd site && corepack pnpm run lint
    cd site && corepack pnpm run typecheck
    cd site && corepack pnpm run build
    cd site && corepack pnpm run check-plain

# The part of site-check that needs a built site and no packages. Links to
# golyze.dev are looked up in the built site, since the published one does not
# have the pages and headings of the change yet.
site-links:
    lychee --offline --include-fragments --no-progress --remap "https://golyze\.dev/([^#.]+)(#.*)?\$ file://$PWD/site/.vitepress/dist/\$1.html\$2" --remap "https://golyze\.dev/([^#]+\.(?:md|txt))\$ file://$PWD/site/.vitepress/dist/\$1" *.md docs/*.md docs/brand/*.md site/.vitepress/dist/llms.txt
    lychee --offline --include-fragments --no-progress --root-dir "$PWD/site/.vitepress/dist" site/.vitepress/dist/*.html

# Serve the documentation site and reload it on a change of docs.
site-dev: site-install
    cd site && corepack pnpm run dev

# Format the code of the documentation site.
site-format: site-install
    cd site && corepack pnpm run format

# Corepack takes the version of pnpm from site/package.json.
site-install:
    cd site && corepack pnpm install --frozen-lockfile

# Regenerate the standard library facts golyze embeds, for both CGO_ENABLED
# values. Rebuild golyze afterwards.
# Covers the Go release golyze is built with, the one the bench corpus pins,
# and every release that already has a bundle: a change to an analyzer makes
# all of them stale. Each release is downloaded rather than taken from PATH,
# because Nix patches the standard library of its Go.
stdfacts:
    #!/usr/bin/env bash
    set -euo pipefail
    go build -o /tmp/golyze-stdfacts ./cmd/golyze
    releases=$({ go env GOVERSION; jq -r '"go" + .go' bench/corpus.json; ls internal/stdfacts/data | grep '^go' | cut -d- -f1; } | sort -u)
    for release in $releases; do
        goroot=$(go mod download -json "golang.org/toolchain@v0.0.1-$release.$(go env GOOS)-$(go env GOARCH)" | jq -r .Dir)
        for cgo in 0 1; do
            PATH="$goroot/bin:$PATH" GOROOT="$goroot" GOTOOLCHAIN=local CGO_ENABLED=$cgo /tmp/golyze-stdfacts internal-stdfacts internal/stdfacts/data
        done
    done

arbitre:
    arbitre

# CI runs zizmor through its action instead, with the same options.
lint-actions: arbitre
    zizmor --offline .github
