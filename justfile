default:
    @just --list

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
    go build -o dist/golyze ./cmd/golyze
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

# Everything that test-release and test-cli leave out. The longest package,
# internal/engine, uses the cores that the copied code leaves idle.
test-others *args:
    #!/usr/bin/env bash
    set -euo pipefail
    packages=$(go list ./... | grep -v '/internal/cli$')
    go test {{ args }} -skip '^TestReleasedGolyze$' $packages
    (cd .golyze/rules && go test {{ args }} ./...)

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
    # The -run that picks the tests of a process would replace this one.
    if [[ " {{ args }}" =~ \ --?run[=\ ] ]]; then
        exec go test {{ args }} ./internal/cli
    fi
    list=$(go test {{ args }} -list . ./internal/cli)
    shard=${SHARD:-1/1}
    names=$(grep -E '^(Test|Example|Fuzz)' <<< "$list" | awk -v i="${shard%/*}" -v n="${shard#*/}" 'NR % n == i % n')
    pids=()
    for i in 0 1 2 3; do
        run=$(awk -v i="$i" 'NR % 4 == i' <<< "$names" | paste -sd '|' -)
        go test {{ args }} -run "^($run)\$" ./internal/cli &
        pids+=($!)
    done
    failed=0
    for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
    exit "$failed"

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
    go build -o "$bin/golyze" ./cmd/golyze
    go run ./internal/cachetest/trace -golyze "$bin/golyze" -source "$PWD" {{ args }}

# The packages that work concurrently, with the race detector: a data race passes
# every other check. SHARD=1/2 runs half of the tests of internal/engine, which
# take longest, and PART=others the other packages. CI runs it when one of the
# packages changes, see race.yaml.
test-race *args:
    #!/usr/bin/env bash
    set -euo pipefail
    if [ "${PART:-others}" = others ]; then
        go test -race {{ args }} ./internal/load ./internal/check ./internal/driver
    fi
    if [ "${PART:-engine}" = engine ]; then
        binary=$(mktemp -d)/engine.test
        trap 'rm -r "$(dirname "$binary")"' EXIT
        go test -race -c -o "$binary" ./internal/engine
        cd internal/engine
        shard=${SHARD:-1/1}
        names=$("$binary" -test.list . | grep -E '^(Test|Example|Fuzz)' | awk -v i="${shard%/*}" -v n="${shard#*/}" 'NR % n == i % n' | paste -sd '|' -)
        "$binary" -test.timeout 20m -test.run "^($names)\$"
    fi

# The configuration of docs/editors.md in the Neovim that GOLYZE_TEST_NVIM
# names. CI runs it with the versions in ci.yaml; `just test` skips it.
test-neovim *args:
    test -n "${GOLYZE_TEST_NVIM:-}"
    go test {{ args }} -run '^TestNeovim' ./internal/cli

build:
    go build ./...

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
    lychee --offline --include-fragments --no-progress --remap "https://golyze\.dev/([^#]+) file://$PWD/site/.vitepress/dist/\$1.html" *.md docs/*.md docs/brand/*.md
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
