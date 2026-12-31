# golyze documentation

golyze is a Go linter for AI coding agents. A repository adopts analyzers while old findings remain, then moves them into `go test` through a [`go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file). [Adopt an analyzer](adopt-an-analyzer.md) shows that path once from start to end. Anything marked *(planned)* does not work yet; everything else works in a build from `main`.

## Using golyze

- [Getting started](getting-started.md): from the installation to pull requests in CI
- [What golyze reports](what-golyze-reports.md): how levels, comments, the baseline and `--new` decide what you see
- [Command line](cli.md): every command, with a page for each, exit codes and output formats
- [Coding agents](coding-agents.md): have your agent run golyze, and what it leaves to you
- [New findings](new-findings.md): `golyze run --new`, for what a change added, also in pull requests
- [Fixes](fixes.md): what `golyze run --fix` changes and what it leaves alone
- [Messages of a run](run-messages.md): look up a line that `golyze run` printed, and what to do about it
- [Recommended rules](recommended-rules.md): why each is there, with code that it reports and code that it does not
- [Rules](rules.md): every built-in rule, what it reports, and which preset has it
- [Configuration](configuration.md): `.golyze.yaml` and suppression comments
- [golyze for golangci-lint users](golangci-lint.md): what golyze checks and what it lacks, how to run both, and how to move a linter
- [Adopt an analyzer](adopt-an-analyzer.md): one analyzer from the first look to a `go.vet` file
- [Custom rules](custom-rules.md): rules of your own, as `go/analysis` analyzers
- [Editors](editors.md): the findings and their fixes in Neovim and VS Code, with `golyze lsp`
- [Benchmarks](benchmarks.md): how fast golyze is, and how that was measured

## Building golyze

- [Design](design.md): goals, architecture, decisions and open questions
- [Performance log](performance-log.md): what was measured and tried, and what came of it
- [Benchmark corpus](../bench/README.md): the repositories and the harness behind the numbers
- [Contributing](../CONTRIBUTING.md): the development setup
- [Third-party licenses](third-party-licenses.md): the code of other projects that golyze contains, and its licenses
- [Brand](brand/README.md): the logo and how to use it
