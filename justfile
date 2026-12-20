default:
    @just --list

# Run every check CI runs.
check: format-check lint test lint-actions

format:
    cargo fmt --all
    gofmt -w cmd bench internal golyzemain

format-check:
    cargo fmt --all -- --check
    test -z "$(gofmt -l cmd bench internal golyzemain)" || (gofmt -l cmd bench internal golyzemain && exit 1)

lint:
    cargo clippy --workspace --all-targets --locked -- -D warnings
    go vet ./...

test:
    cargo test --workspace --all-targets --locked
    go test ./...

build:
    cargo build --workspace --locked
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
