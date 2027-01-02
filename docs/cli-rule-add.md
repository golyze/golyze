# `golyze rule add`

`golyze rule add` adds published analyzers to the rules of the repository.

```sh
golyze rule add github.com/kisielk/errcheck/errcheck
golyze rule add github.com/gostaticanalysis/nilerr@v0.1.2
```

It takes the import paths of packages with a [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer and adds those to [the Go module in `.golyze/rules/`](custom-rules.md#use-a-published-one), which it creates when there is none. It then prints the lines that turn the rules on at `shadow`, as one block to paste, and does not edit `.golyze.yaml`.

- **Version:** without one, it is the newest, as for `go get`. For an analyzer that is there already, golyze adds nothing and names the command that changes the version. When the analyzer comes from a [shared list](custom-rules.md#share-rules-and-levels-between-repositories), golyze adds nothing either and names that list, whose module decides on the version.
- **Other versions:** as with `go get`, adding a package can upgrade or downgrade modules that the rules require already, those of other analyzers included. golyze prints a line for each of those that `go.mod` already required directly, such as `downgraded golang.org/x/tools v0.54.0 => v0.20.0`. `added` names the version that `go.mod` ends up with, and says so when that is not the version that you asked for.
- **Judgments:** it changes the source of the rules, so all that [`golyze feedback`](cli-feedback.md) recorded for the rules in this module stop counting, as after `golyze rule new`. Both commands say how many of which rules. Add all rules before you judge the findings of one.
- **Network:** it needs what `go get` needs, and uses the module cache of the `go` command.
- **Code:** it runs none of the package's code, and reads the names of the rules from the source. When code puts a name together, golyze prints no line for that rule and says that `golyze explain local` prints the name.
- **Exit code:** 0 when all analyzers were added. Otherwise 2: golyze adds those that it can and gives the reason for each of the others on stderr. The package offers no analyzer, more than one, or one that needs arguments, or the rules do not build with it.

golyze has no list of linters to choose from. An unknown name in `.golyze.yaml` says so and points here.
