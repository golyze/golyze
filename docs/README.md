# golyze documentation

These pages describe the golyze we are building toward. Anything marked *(planned)* does not work yet; everything else works in a build from `main`.

## Using golyze

- [Command line](cli.md): commands, flags, exit codes and output formats
- [Rules](rules.md): every built-in rule, what it reports, and which preset has it
- [Configuration](configuration.md): `golyze.yaml`, suppression comments, and moving from golangci-lint
- [Custom rules](custom-rules.md): `go/analysis` analyzers and pattern rules of your own
- [Editors](editors.md): the findings and their fixes in Neovim, with `golyze lsp`
- [Benchmarks](benchmarks.md): how fast golyze is, and how that was measured

## Building golyze

- [Design](design.md): goals, architecture, decisions and open questions
- [Performance log](performance-log.md): what was measured and tried, and what came of it
- [Benchmark corpus](../bench/README.md): the repositories and the harness behind the numbers
- [Contributing](../CONTRIBUTING.md): the development setup
- [Third-party licenses](third-party-licenses.md): the code of other projects that golyze contains, and its licenses
- [Brand](brand/README.md): the logo and how to use it
