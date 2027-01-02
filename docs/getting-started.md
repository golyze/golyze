# Getting started

Install golyze, set it up in your repository, and have people, agents and CI run it.

## Install golyze

golyze runs on macOS and Linux, on arm64 and amd64, and needs the `go` command. The `0.0.x` releases try out the release process, and `0.1.0` will be the first for general use.

### Homebrew

```sh
brew install golyze/tap/golyze
```

### mise

```sh
mise use --pin github:golyze/golyze
```

This writes the version to `mise.toml`. Commit the file, and your team and CI get the same one. By default, mise waits a day before it offers a new release. When you have recorded findings with a golyze from elsewhere, pin the version that `golyze version` prints, as in `mise use --pin github:golyze/golyze@v0.0.13`: an older one can fail on that record.

### Nix

```sh
nix profile add github:golyze/golyze/nix
```

In a flake, use `github:golyze/golyze/nix` as the input and its `packages.<system>.default`.

### From source

Use Go 1.27 or later:

```sh
git clone https://github.com/golyze/golyze && cd golyze
go install ./cmd/golyze
```

## Set it up with an agent

Tell your coding agent, in the repository:

```text
Run `golyze skill get golyze-setup` and follow it to set up golyze in this repository.
```

It writes a first `.golyze.yaml` and looks at the repository. Then it proposes the rest in one message, and waits for your answer:

- which findings to fix, and which to record
- what to do about the comments of another linter
- how your team and CI get golyze
- the skill and the line that have agents run golyze

If you do all of that with the agent, you can skip to [Lint your module](#lint-your-module).

## Set it up by hand

[`golyze init`](cli-init.md) writes a first `.golyze.yaml`, for the Go module that you are in or, at the root of a repository with several, for all of them. Look at what the code breaks, fix what you want to fix now, and record the rest:

```sh
golyze init
golyze run                # what the code breaks
golyze baseline update    # record what is left, so that golyze run passes
```

Commit `.golyze.yaml` and `.golyze`. Where the modules need another command, such as in a [repository with several](configuration.md#several-modules), `golyze init` prints it.

### If you keep another linter

golyze leaves the configuration of another linter, such as golangci-lint, as it is, and both can run side by side. When you keep golangci-lint or staticcheck, list its comments, `nolint` or `lint`, in the option [`allow`](configuration.md#comments-of-other-tools) of `golyze/foreign-suppression` before you record, or each new `//nolint` fails `golyze run`. [golyze for golangci-lint users](golangci-lint.md) says which checks of golangci-lint golyze has, and which it lacks.

## Lint your module

```sh
golyze run                # everything
golyze run --new          # only what your change added
golyze run --fix          # apply safe fixes; add --diff to only see them
```

Each covers the whole module from any directory in it, or [all modules](configuration.md#several-modules) at the root of a workspace without a `go.mod`. Add paths to cover less, such as `./...` for the current directory and below.

It prints a line per finding, and last how the run ended:

```console
$ golyze run
token/token.go:11:7: error: do not call time.Now: take the time as an argument (local/no_time_now)
token/token.go:16:14: error: printf: fmt.Printf format %d has arg id of wrong type string (govet/printf)
golyze: fail: 2 errors in 3 packages
```

## Have agents run it

A skill tells Claude Code, Codex and other agents when to run golyze. Install it with [`gh skill`](https://cli.github.com/manual/gh_skill), once for each directory that your agents read:

```sh
gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
```

Then add this line to the file with their instructions, such as `AGENTS.md`, since an agent can leave a skill closed:

```md
- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
```

The agent sees only the findings it added, and asks you before it adds a suppression or weakens a rule. [Coding agents](coding-agents.md) has more about both. [Install the skill](cli-skill.md#install-the-skill) says how to update it, and how to install it without `gh`.

## Run it in CI

This GitHub Actions workflow fails a pull request that adds new findings, and passes over those that the code already has. Keep `fetch-depth: 0`, since golyze compares the change with the branch that it goes into. Keep `GOTOOLCHAIN: auto` too: golyze needs Go 1.27 or later to build [Go rules](custom-rules.md#how-they-run), and `actions/setup-go` otherwise keeps the `go` command from downloading it. [Pull requests in CI](new-findings.md#pull-requests-in-ci) covers workspaces, other CI systems and pushes to the default branch.

### Homebrew

It installs the latest release:

```yaml
# .github/workflows/golyze.yaml
name: golyze
on: pull_request
permissions:
  contents: read
jobs:
  golyze:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - run: |
          eval "$(/home/linuxbrew/.linuxbrew/bin/brew shellenv)"
          brew install golyze/tap/golyze
          echo "$(brew --prefix)/bin" >> "$GITHUB_PATH"
      - run: golyze run --new="origin/$GITHUB_BASE_REF"
        env:
          GOTOOLCHAIN: auto # for Go rules, which can need a later Go than go.mod
```

### mise

It installs the version in your `mise.toml`:

```yaml
# .github/workflows/golyze.yaml
name: golyze
on: pull_request
permissions:
  contents: read
jobs:
  golyze:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - uses: jdx/mise-action@v5
      - run: golyze run --new="origin/$GITHUB_BASE_REF"
        env:
          GOTOOLCHAIN: auto # for Go rules, which can need a later Go than go.mod
```

### Nix

It installs the latest release:

```yaml
# .github/workflows/golyze.yaml
name: golyze
on: pull_request
permissions:
  contents: read
jobs:
  golyze:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - uses: cachix/install-nix-action@v32
      - run: nix profile add github:golyze/golyze/nix
      - run: golyze run --new="origin/$GITHUB_BASE_REF"
        env:
          GOTOOLCHAIN: auto # for Go rules, which can need a later Go than go.mod
```

## Where to go next

- [Adopt an analyzer](adopt-an-analyzer.md) while old code still breaks it
- [Move from golangci-lint](golangci-lint.md), or run both
- [See the findings in your editor](editors.md)
- [Write a rule of your own](custom-rules.md)
