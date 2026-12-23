default:
    @just --list

# Run every check CI runs.
check: format-check lint test lint-actions

format:
    gofmt -w cmd bench hint internal golyzemain

format-check:
    test -z "$(gofmt -l cmd bench hint internal golyzemain)" || (gofmt -l cmd bench hint internal golyzemain && exit 1)

# golyze is built rather than run with `go run`, which turns every exit code
# into 1. A merge resolved in an editor can leave diff3's base marker behind, which
# neither the Go tools nor Markdown complain about. `=======` is left out
# because Markdown uses it for headings.
# hint is a Go module of its own, which `./...` leaves out.
lint: yaml-extension
    go vet ./...
    go build -o dist/golyze ./cmd/golyze
    dist/golyze run ./...
    cd hint && go vet ./... && ../dist/golyze run ./...
    ! git grep -n -E '^(<<<<<<<|\|\|\|\|\|\|\||>>>>>>>)( |$)'

# Third-party code keeps the names its upstream uses.
yaml-extension:
    #!/usr/bin/env bash
    set -euo pipefail
    files=$(git ls-files --cached --others --exclude-standard -- '*.yml' ':!internal/third_party')
    if [ -n "$files" ]; then
        printf 'rename these files to .yaml:\n%s\n' "$files" >&2
        exit 1
    fi

test *args:
    go test {{ args }} ./...
    cd hint && go test {{ args }} ./...

build:
    go build ./...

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

# actionlint does not know the `uses: $/...` form that actions.lock needs
# to cover same-repository actions, so only that error is ignored.
actionlint:
    actionlint -ignore 'specifying action "\$/'

# CI runs zizmor through its action instead, with the same options.
lint-actions: actionlint
    zizmor --offline .github
