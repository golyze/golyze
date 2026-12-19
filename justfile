default:
    @just --list

# Run every check CI runs.
check: format-check lint test lint-actions

format:
    cargo fmt --all
    gofmt -w cmd bench

format-check:
    cargo fmt --all -- --check
    test -z "$(gofmt -l cmd bench)" || (gofmt -l cmd bench && exit 1)

lint:
    cargo clippy --workspace --all-targets --locked -- -D warnings
    go vet ./...

test:
    cargo test --workspace --all-targets --locked
    go test ./...

build:
    cargo build --workspace --locked
    go build ./...

# actionlint does not know the `uses: $/...` form that actions.lock needs
# to cover same-repository actions, so only that error is ignored.

lint-actions:
    actionlint -ignore 'specifying action "\$/'
    zizmor --offline .github
