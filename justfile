default:
    @just --list

# Run every check CI runs.
check: format-check lint test lint-actions

format:
    cargo fmt --all
    gofmt -w cmd bench internal goltmain

format-check:
    cargo fmt --all -- --check
    test -z "$(gofmt -l cmd bench internal goltmain)" || (gofmt -l cmd bench internal goltmain && exit 1)

lint:
    cargo clippy --workspace --all-targets --locked -- -D warnings
    go vet ./...

test:
    cargo test --workspace --all-targets --locked
    go test ./...

build:
    cargo build --workspace --locked
    go build ./...

# Regenerate the standard library facts golt embeds, for the go command on
# PATH and both CGO_ENABLED values. Rebuild golt afterwards.
stdfacts:
    go build -o /tmp/golt-stdfacts ./cmd/golt
    CGO_ENABLED=0 /tmp/golt-stdfacts internal-stdfacts internal/stdfacts/data
    CGO_ENABLED=1 /tmp/golt-stdfacts internal-stdfacts internal/stdfacts/data

# actionlint does not know the `uses: $/...` form that actions.lock needs
# to cover same-repository actions, so only that error is ignored.

lint-actions:
    actionlint -ignore 'specifying action "\$/'
    zizmor --offline .github
