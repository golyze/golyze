default:
    @just --list

# Run every check CI runs.
check: format-check lint test lint-actions

format:
    gofmt -w cmd bench internal golyzemain

format-check:
    test -z "$(gofmt -l cmd bench internal golyzemain)" || (gofmt -l cmd bench internal golyzemain && exit 1)

# A merge resolved in an editor can leave diff3's base marker behind, which
# neither the Go tools nor Markdown complain about. `=======` is left out
# because Markdown uses it for headings.
lint:
    go vet ./...
    ! git grep -n -E '^(<<<<<<<|\|\|\|\|\|\|\||>>>>>>>)( |$)'

test:
    go test ./...

build:
    go build ./...

# Regenerate the standard library facts golyze embeds, for the go command on
# PATH and both CGO_ENABLED values. Rebuild golyze afterwards.
# Bundles for the dev shell's Go and for the Go release the bench corpus pins.
stdfacts:
    #!/usr/bin/env bash
    set -euo pipefail
    go build -o /tmp/golyze-stdfacts ./cmd/golyze
    pinned=$(env -u GOROOT GOTOOLCHAIN=go$(jq -r .go bench/corpus.json) GOFLAGS= GOWORK=off go env GOROOT)
    for goroot in "$(go env GOROOT)" "$pinned"; do
        for cgo in 0 1; do
            PATH="$goroot/bin:$PATH" GOROOT="$goroot" GOTOOLCHAIN=local CGO_ENABLED=$cgo /tmp/golyze-stdfacts internal-stdfacts internal/stdfacts/data
        done
    done

# actionlint does not know the `uses: $/...` form that actions.lock needs
# to cover same-repository actions, so only that error is ignored.

lint-actions:
    actionlint -ignore 'specifying action "\$/'
    zizmor --offline .github
