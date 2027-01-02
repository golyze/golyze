# golyze for golangci-lint users

golyze does not replace golangci-lint. It has fewer linters and no formatters, and does not read `.golangci.yml`. It adds a short loop for coding agents: a run after an edit takes [less than a second](benchmarks.md) and reports only what the change added. An analyzer can also start working while old code still breaks it.

This page is for running golyze next to golangci-lint, and for moving single linters over. What it says about golangci-lint was checked with version 2.16.0.

## Decide

- **Stay with golangci-lint alone** when it already does what you need: its linters are on, old findings are not in the way, and nobody waits for it while editing.
- **Add golyze** when a coding agent changes the code, when you want to turn on an analyzer that old code breaks, or when you write [rules of your own](custom-rules.md).
- **Remove golangci-lint** only if you can do without its formatters and [the linters that `golyze rule add` cannot add](#linters-that-golyze-rule-add-cannot-add). Of 75 public repositories with a golangci-lint configuration, 65 turn on at least one of those linters.

## What golyze checks without a configuration

Of the five linters that golangci-lint runs by default, golyze runs a part:

| golangci-lint | golyze without a configuration | To get the rest |
|---|---|---|
| govet | 9 of its 36 default checks | Turn on the other 27, such as `govet/copylocks` and `govet/lostcancel` |
| staticcheck | 38 of its 154 default checks | Turn on the other 116, such as `staticcheck/SA1019` and `staticcheck/SA4006` |
| unused | Nothing | Turn on `unused/unused-object` |
| errcheck | Nothing | Add it as a rule |
| ineffassign | Nothing | Add it as a rule |

> [!WARNING]
> A run of golyze that passes does not mean that golangci-lint passes. Without errcheck, for example, golyze says nothing about an unchecked error.

[Presets](configuration.md#presets) says why those checks are off. [The default checks of golangci-lint](#the-default-checks-of-golangci-lint) has a configuration with all of them.

## Run both

1. **[Install golyze](https://github.com/golyze/golyze#installation) and set it up** in the module. It leaves `.golangci.yml` alone. In [Fiber](https://github.com/gofiber/fiber), which has many `//nolint` comments:

   ```console
   $ golyze init
   Wrote .golyze.yaml, which applies to this module.
   ...
   $ golyze run
   ...
   state.go:152:56: error: golyze does not honor //nolint; this run has no error or warning that it is for; remove it if the repository runs no linter that reads it, such as golangci-lint (golyze/foreign-suppression)
   golyze: fail: 1037 errors in 99 packages
   ```

2. **Allow the comments of golangci-lint** in `.golyze.yaml`. Otherwise each new `//nolint` fails `golyze run`:

   ```yaml
   extends:
     - golyze:recommended

   rules:
     golyze/foreign-suppression: { level: error, options: { allow: [nolint] } }
   ```

   With the comments of staticcheck in the code, such as `//lint:ignore SA1019`, write `[nolint, lint]`. golyze does not report the comments that an analyzer reads by itself, such as `#nosec` ([Comments of other tools](configuration.md#comments-of-other-tools)). In Fiber, `nolint` leaves nothing to report.

3. **Record what is left**, if there is something that you do not fix now:

   ```sh
   golyze baseline update
   ```

4. **Commit** `.golyze.yaml` and, when something was recorded, the `.golyze` directory.

5. **In CI, keep the job of golangci-lint** and add [one for golyze](getting-started.md#run-it-in-ci). Once you add analyzers such as errcheck, golyze needs Go 1.27 or later to build them, and `GOTOOLCHAIN: auto` in that workflow lets the `go` command download it.

6. **Tell agents when to run which.** [Install the skill](getting-started.md#have-agents-run-it) for them, or add the first of these lines to `AGENTS.md`. Add the one for golangci-lint if there is none, since golyze does not have all of its checks:

   ```md
   - After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
   - Before finishing, run `golangci-lint run` once.
   ```

### Accept a finding that both report

golyze does not honor `//nolint`, and golangci-lint does not know `//golyze:ignore`. A line that both report needs both comments, the one for golyze above it:

```go
//golyze:ignore govet/printf the format is wrong on purpose
fmt.Printf("%d\n", name) //nolint:govet,staticcheck // the format is wrong on purpose
```

## Move a linter to golyze

This is worth it for a linter that you cannot turn on because of old findings, or that agents should hear from on every edit. Take one linter at a time:

1. **Turn it on in golyze.** A built-in rule needs only a level in `.golyze.yaml`. The others are added first, for errcheck with `golyze rule add github.com/kisielk/errcheck/errcheck`. [Adopt an analyzer](adopt-an-analyzer.md) goes through all steps with it.
2. **Carry its settings over by hand**, before you record anything. `golyze explain local/errcheck` lists the options. An option takes one value, so a setting with a list, as in importas and forbidigo, [needs some Go](#settings-with-several-entries). Some settings [have another name](#settings-under-another-name). A default can differ from the one in golangci-lint, and golyze may then pass where golangci-lint fails: [these settings](#defaults-that-differ) match it for errorlint, mirror, nakedret, usetesting, sloglint and decorder. To see such differences in another linter, compare the findings with those of `golangci-lint run --enable-only errcheck`.
3. **Record the old findings** with `golyze baseline update`. They include what `//nolint` comments and the exclusion presets of golangci-lint hid. In [cobra](https://github.com/spf13/cobra), errcheck has 65 findings in golyze, and none in golangci-lint with the presets of that repository.
4. **Turn it off in `.golangci.yml`,** and remove its `//nolint` comments. Where a finding is to stay for good, write `//golyze:ignore local/errcheck <reason>`.

| In `.golangci.yml` | In `.golyze.yaml` |
|---|---|
| `linters.enable` | An entry under `rules` for each check |
| `linters.default` | `standard`, the default: [what golyze checks without a configuration](#what-golyze-checks-without-a-configuration) compares the two. `none`: leave `extends` out, so that only the rules under `rules` run, without golyze's two about suppression comments. Keep it when you take entries from [the list of the default checks](#the-default-checks-of-golangci-lint), which leaves out those that `golyze:recommended` turns on. `all` and `fast`: none; turn on each rule by its ID |
| `linters.disable` | Each rule of the linter that is on, set to `off`; no entry names a whole linter. [`golyze config show <file>`](cli-config-show.md) lists the rules |
| `linters.settings` | [`options`](configuration.md#rules) of the rule, or [Go](#settings-with-several-entries) for several entries. For `checks` of staticcheck and `enable` or `enable-all` of govet, see [Settings that choose checks](#settings-that-choose-checks) |
| `linters.exclusions.paths` | [`ignores`](configuration.md#files), with globs instead of regular expressions: `(a\|b)` is `{a,b}`. golangci-lint matches an entry against the path of a file, so one such as `examples$`, as `golangci-lint migrate` writes, excludes no Go file: leave it out. `examples/` is `**/examples/**` |
| `linters.exclusions.rules` with `path` and `linters` | [`overrides`](configuration.md#options-per-file) that turn the rule `off` |
| `linters.exclusions.rules` with `path-except` and `linters` | The rule `off` under `rules`, and `overrides` that turn it on for the files that `path-except` matches |
| `linters.exclusions.rules` with `text` or `source` | None. Use a comment, or leave the finding in the record |
| `linters.exclusions.presets` | None |
| `linters.exclusions.generated` | `strict`, the default: nothing, golyze skips these [generated files](configuration.md#files) too. `lax`: list in `ignores` the files that only `lax` skips. `disable`: none; golyze does not check a generated Go file |
| `run.tests: false` | `ignores: ["**/*_test.go"]`. With this glob, golyze does not load test files either |
| `run.build-tags` | [`builds`](configuration.md#files) |
| `issues.new-from-rev`, `issues.new-from-merge-base` | [`golyze run --new`](new-findings.md) |
| `formatters` | None |

### Settings that choose checks

In golyze, each check of staticcheck and govet is a rule with a level of its own, so no option stands for these settings. [The list of the default checks](#the-default-checks-of-golangci-lint) is right only without them. With them, change it as follows, or golyze passes without the checks that you turned on:

- **`checks` of staticcheck** replaces the default of golangci-lint. With `all` in it, as in `checks: ["all", "-QF1008"]`, add the six that the default leaves out: `staticcheck/ST1000`, `staticcheck/ST1003`, `staticcheck/ST1016`, `staticcheck/ST1020`, `staticcheck/ST1021` and `staticcheck/ST1022`. Then set those that `checks` excludes to `off`, here `staticcheck/QF1008`. Without `all`, golangci-lint runs only the checks that the setting names, such as `SA*`.
- **`enable-all: true` of govet** adds `govet/atomicalign`, `govet/deepequalerrors`, `govet/fieldalignment`, `govet/findcall`, `govet/httpmux`, `govet/nilness`, `govet/reflectvaluecompare`, `govet/shadow` and `govet/unusedwrite`. It also adds `govet/sortslice`, which `golyze:recommended` has. Set those that `disable` names to `off`.
- **`enable` of govet** adds the checks that it names to the default.

gocritic has [options for this](#gocritic-as-a-rule).

### Settings under another name

These settings need no Go, though they look as if they had no counterpart:

| In `.golangci.yml` | In `.golyze.yaml` |
|---|---|
| `exclude-functions` of errcheck | `local/errcheck: { level: error, options: { exclude: "${configDir}/errcheck-exclude.txt" } }`, with the functions in that file, one on each line |
| `default-signifies-exhaustive: true` of exhaustive | `local/exhaustive: { level: error, options: { d: true } }` |

Write the path of the file with [`${configDir}`](custom-rules.md#analyzers): a relative path works only where golyze starts in the directory of the file.

golyze [does not notice an edit](custom-rules.md#write-one) of the file of `exclude`. After one, run `golyze run --no-cache`, and in CI that saves the [cache](cli.md#cache), pass the flag on every run. Such a run stores nothing, so a later run without the flag can still give the old result.

### Settings with several entries

Most configurations of importas and forbidigo have several aliases or patterns. The flags of both analyzers, `alias` and `p`, read one value each time they are set, and `options` set a flag once.

> [!WARNING]
> Do not join the entries with commas. importas reads `alias: "fmt:f,strings:s"` as one alias, for an import path `fmt:f,strings`, and `p: "^print$,^println$"` is one regular expression. Neither matches anything, so `golyze run` passes without having checked what you asked for.

Set such a flag in an `init` function of the rules, once for each entry. After `golyze rule add github.com/julz/importas github.com/ashanbrown/forbidigo/v2/pkg/analyzer`, change the file to this:

```go
// .golyze/rules/rules.go
package rules

import (
	forbidigo "github.com/ashanbrown/forbidigo/v2/pkg/analyzer"
	"github.com/julz/importas"
	"golang.org/x/tools/go/analysis"
)

// The list and init need the same analyzer, and each call returns a new one.
var forbid = forbidigo.NewAnalyzer()

// Analyzers are the rules. The ID of each is local/ and the analyzer's Name.
var Analyzers = []*analysis.Analyzer{
	importas.Analyzer,
	forbid,
}

func init() {
	setEach(importas.Analyzer, "alias",
		"k8s.io/api/core/v1:corev1",
		"k8s.io/apimachinery/pkg/apis/meta/v1:metav1",
	)
	setEach(forbid, "p",
		`^print(ln)?$`,
		`{p: '^fmt\.Print.*$', msg: 'use the logger'}`,
	)
}

func setEach(a *analysis.Analyzer, flag string, values ...string) {
	for _, value := range values {
		if err := a.Flags.Set(flag, value); err != nil {
			panic(err)
		}
	}
}
```

- **An alias** is `pkg`, a colon and `alias` of the entry in `.golangci.yml`.
- **A pattern** is the regular expression alone, or `{p: '…', pkg: '…', msg: '…'}`, where `p` is `pattern` of the entry in `.golangci.yml`. A pattern with `pkg` matches nothing without `options: { analyze_types: true }`.
- **Settings with one value** stay in `options`, such as `no-extra-aliases: true`. Leave `alias` and `p` out there: a value adds one more entry to those in `init`.

For another analyzer whose setting is a list, the usage text in `golyze explain` may not say how its flag reads several values. Try two entries on code that breaks both.

### Linters that golyze can run

These are the linters that at least 13 of the 75 repositories turn on, without the default five. modernize is built in, with [a rule for each check](rules.md#modernize) except `omitzero`, which modernize itself has left out since. `golyze:modern` turns on most of them, and the table there shows which. gocritic needs [some Go](#gocritic-as-a-rule). For the others, run `golyze rule add` with the package:

| Linter | Package |
|---|---|
| asciicheck | `github.com/golangci/asciicheck` |
| bidichk | `github.com/breml/bidichk/pkg/bidichk` |
| bodyclose | `github.com/timakin/bodyclose/passes/bodyclose` |
| copyloopvar | `github.com/karamaru-alpha/copyloopvar` |
| durationcheck | `github.com/charithe/durationcheck` |
| errorlint | `codeberg.org/polyfloyd/go-errorlint/errorlint` |
| exhaustive | `github.com/nishanths/exhaustive` |
| forbidigo | `github.com/ashanbrown/forbidigo/v2/pkg/analyzer` |
| gocheckcompilerdirectives | `4d63.com/gocheckcompilerdirectives/checkcompilerdirectives` |
| goprintffuncname | `github.com/golangci/go-printf-func-name/pkg/analyzer` |
| gosec | `github.com/securego/gosec/v2/goanalysis` |
| importas | `github.com/julz/importas` |
| makezero | `github.com/ashanbrown/makezero/v2/pkg/analyzer` |
| mirror | `github.com/butuzov/mirror` |
| nilerr | `github.com/gostaticanalysis/nilerr` |
| noctx | `github.com/sonatard/noctx` |
| perfsprint | `github.com/catenacyber/perfsprint/analyzer` |
| predeclared | `github.com/nishanths/predeclared/passes/predeclared` |
| reassign | `github.com/curioswitch/go-reassign` |
| rowserrcheck | `github.com/golangci/rowserrcheck/passes/rowserr` |
| testifylint | `github.com/Antonboom/testifylint/analyzer` |
| thelper | `github.com/kulti/thelper/pkg/analyzer` |
| tparallel | `github.com/moricho/tparallel` |
| usestdlibvars | `github.com/sashamelentyev/usestdlibvars/pkg/analyzer` |
| usetesting | `github.com/ldez/usetesting` |
| wastedassign | `github.com/sanposhiho/wastedassign/v2` |

These need a few lines of Go, because the package has several analyzers or its analyzer takes settings. `golyze rule add` prints what the package offers:

| Linter | Package |
|---|---|
| asasalint | `github.com/alingse/asasalint` |
| depguard | `github.com/OpenPeeDeeP/depguard/v2` |
| nakedret | `github.com/alexkohler/nakedret/v2` |
| sqlclosecheck | `github.com/ryanrolds/sqlclosecheck/pkg/analyzer` |
| whitespace | `github.com/ultraware/whitespace` |

For sqlclosecheck, take `sqlclosecheck.NewDeferOnlyAnalyzer()`, as golangci-lint does. `NewClosedAnalyzer` reports nothing in v0.6.0.

### Defaults that differ

With these settings, golyze reports what golangci-lint does by default. Use them also when `.golangci.yml` has other settings for the linter, since golangci-lint keeps its default for each one that is not there: with `errorlint: { asserts: true }`, it still checks `fmt.Errorf`.

| Linter | Setting | Without it |
|---|---|---|
| errorlint | `options: { errorf: true }` | Misses `%v` for an error in `fmt.Errorf` |
| mirror | `options: { with-tests: true }` | Misses test files |
| nakedret | `nakedret.NakedReturnAnalyzer(&nakedret.NakedReturnRunner{MaxLength: 30})` in the list `Analyzers` | Reports every naked return, also in short functions |
| usetesting | `options: { ossetenv: true }` | Misses `os.Setenv` |
| sloglint | `sloglint.New(&sloglint.Options{NoMixedArguments: true})` in the list `Analyzers` | Misses key-value pairs mixed with attributes |
| decorder | `options: { disable-dec-num-check: true, disable-dec-order-check: true, disable-init-func-first-check: true }` | Reports the number and order of declarations, which golangci-lint does not check by default |

Change only what `.golangci.yml` sets itself: for decorder, for example, leave out an option that it sets to `false`.

### Linters that `golyze rule add` cannot add

- **gocritic** has an analyzer, but it lacks about 40 of the checks, such as `assignOp` and `unslice`, and says nothing when an option turns one of them on. `golyze rule add` refuses it. [Below](#gocritic-as-a-rule) is a rule that runs them all.
- **dogsled, dupl, goconst, godot, misspell, prealloc, revive, unconvert and unparam** offer no [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer that it could add. With 20 to 70 lines of Go in `.golyze/rules`, each of them runs in golyze. [Below](#unconvert-as-a-rule) is the code for unconvert.
- **Two rules of revive** have a counterpart that it can add. In 46 public repositories, `github.com/gostaticanalysis/unuseparam` reported every line that `unused-parameter` did, and `github.com/nishanths/predeclared/passes/predeclared` 90% of those of `redefines-builtin-id`.
- **nolintlint** is a part of golangci-lint. For golyze's own comments, there are [`golyze/suppression-reason` and `golyze/unused-suppression`](configuration.md#suppressions).

For a linter that is not on this page, try `golyze rule add` with its package. When it finds no analyzer, it says so and changes nothing.

### unconvert as a rule

This rule runs [unconvert](https://github.com/golangci/unconvert), and offers a fix where the converted expression needs no parentheses. It leaves out one kind that golangci-lint reports: conversions of values from `syscall`, `golang.org/x/sys` and cgo. Their types can differ between operating systems and architectures. `int(syscall.Stdin)`, for example, looks unnecessary on Linux and macOS, but the build for Windows needs it. The rule does not follow such a value through a variable.

```go
// .golyze/rules/rules.go
package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/golangci/unconvert"
	"golang.org/x/tools/go/analysis"
)

// Analyzers are the rules. The ID of each is local/ and the analyzer's Name.
var Analyzers = []*analysis.Analyzer{
	{Name: "unconvert", Doc: "report unnecessary type conversions", Run: runUnconvert},
}

func runUnconvert(pass *analysis.Pass) (any, error) {
	found := map[string]map[[2]int]bool{}
	for _, p := range unconvert.Run(pass) {
		if found[p.Filename] == nil {
			found[p.Filename] = map[[2]int]bool{}
		}
		found[p.Filename][[2]int{p.Line, p.Column}] = true
	}
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) != 1 {
				return true
			}
			p := pass.Fset.Position(c.Lparen)
			if found[p.Filename][[2]int{p.Line, p.Column}] && !platformDependent(pass, c.Args[0]) {
				pass.Report(analysis.Diagnostic{Pos: c.Lparen, Message: "unnecessary conversion", SuggestedFixes: removal(c)})
			}
			return true
		})
	}
	return nil, nil
}

// platformDependent reports whether e uses a value of syscall, golang.org/x/sys
// or C, whose type can differ on another operating system or architecture.
func platformDependent(pass *analysis.Pass, e ast.Expr) (yes bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if o := pass.TypesInfo.Uses[id]; o != nil && o.Pkg() != nil {
				if _, name := o.(*types.PkgName); !name {
					p := o.Pkg().Path()
					yes = yes || p == "syscall" || p == "C" || strings.HasPrefix(p, "golang.org/x/sys/")
				}
			}
		}
		return !yes
	})
	return yes
}

func removal(c *ast.CallExpr) []analysis.SuggestedFix {
	switch c.Args[0].(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.BasicLit:
		cut := func(from, to token.Pos) analysis.TextEdit { return analysis.TextEdit{Pos: from, End: to} }
		return []analysis.SuggestedFix{{Message: "remove the conversion", TextEdits: []analysis.TextEdit{cut(c.Pos(), c.Args[0].Pos()), cut(c.Args[0].End(), c.End())}}}
	}
	return nil
}
```

If the repository has rules already, add the entry to their list `Analyzers`. Otherwise, create the module first:

```sh
cd .golyze/rules
go mod init example.com/shop/rules # only when there is no go.mod yet; not the path of a package of yours
go get github.com/golangci/unconvert golang.org/x/tools/go/analysis
go mod tidy
```

Then turn on `local/unconvert` in `.golyze.yaml`, and record the old findings with `golyze baseline update`.

### gocritic as a rule

This rule runs the checks that golangci-lint runs by default: all but those that gocritic tags as experimental, opinionated or about performance. `options` turn on others and turn some off, as in `options: { enable: "performance, hugeParam", disable: "unslice, elseif" }`. The rule has no settings for a single check.

The lists of checks and tags in `.golangci.yml` become these options. Each takes the names of checks and of tags as one string, separated by commas, not as a list:

- **`enabled-checks` and `enabled-tags`** are `enable`. With `disable-all: true`, also put the default checks that you do not want in `disable`.
- **`enable-all: true`** is `enable: "diagnostic, style, performance"`, since every check has one of these tags. Without it, `disable` alone leaves the experimental, opinionated and performance checks off.
- **`disabled-checks` and `disabled-tags`** are `disable`, which turns on nothing else: `disabled-checks: [exitAfterDefer]` becomes `options: { disable: exitAfterDefer }`.

What `disable` names stays off, also when a name in `enable` has it too, as in golangci-lint. A name that is neither a check nor a tag of gocritic is an error.

```go
// .golyze/rules/rules.go
package rules

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-critic/go-critic/checkers"
	"github.com/go-critic/go-critic/linter"
	"golang.org/x/tools/go/analysis"
)

// Analyzers are the rules. The ID of each is local/ and the analyzer's Name.
var Analyzers = []*analysis.Analyzer{gocritic}

var gocritic = &analysis.Analyzer{Name: "gocritic", Doc: "run the checks of gocritic", Run: runGocritic}

var enable, disable string

func init() {
	gocritic.Flags.StringVar(&enable, "enable", "", "checks and tags to turn on, separated by commas")
	gocritic.Flags.StringVar(&disable, "disable", "", "checks and tags to turn off, separated by commas")
	// Without this, gocritic lacks the checks that it writes as ruleguard rules.
	if err := checkers.InitEmbeddedRules(); err != nil {
		panic(err)
	}
}

func runGocritic(pass *analysis.Pass) (any, error) {
	infos := linter.GetCheckersInfo()
	on := map[string]bool{}
	for _, info := range infos {
		on[info.Name] = !slices.ContainsFunc(info.Tags, func(tag string) bool {
			return tag == linter.ExperimentalTag || tag == linter.OpinionatedTag || tag == linter.PerformanceTag
		})
	}
	// disable comes last, so that what it names stays off.
	for i, names := range []string{enable, disable} {
		for name := range strings.SplitSeq(names, ",") {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			known := false
			for _, info := range infos {
				if info.Name == name || slices.Contains(info.Tags, name) {
					on[info.Name], known = i == 0, true
				}
			}
			if !known {
				return nil, fmt.Errorf("gocritic has no check or tag %q", name)
			}
		}
	}
	ctx := linter.NewContext(pass.Fset, pass.TypesSizes)
	ctx.SetPackageInfo(pass.TypesInfo, pass.Pkg)
	for _, info := range infos {
		if !on[info.Name] {
			continue
		}
		c, err := linter.NewChecker(ctx, info)
		if err != nil {
			return nil, err
		}
		for _, f := range pass.Files {
			ctx.SetFileInfo(filepath.Base(pass.Fset.Position(f.Pos()).Filename), f)
			for _, w := range c.Check(f) {
				d := analysis.Diagnostic{Pos: w.Pos, Message: info.Name + ": " + w.Text}
				if w.HasQuickFix() {
					edit := analysis.TextEdit{Pos: w.Suggestion.From, End: w.Suggestion.To, NewText: w.Suggestion.Replacement}
					d.SuggestedFixes = []analysis.SuggestedFix{{Message: "apply the replacement", TextEdits: []analysis.TextEdit{edit}}}
				}
				pass.Report(d)
			}
		}
	}
	return nil, nil
}
```

Create the module as for [unconvert](#unconvert-as-a-rule), with `go get github.com/go-critic/go-critic/checkers`, and turn on `local/gocritic`.

## The default checks of golangci-lint

This turns on every check that golangci-lint runs without a configuration. On five public repositories, golyze then reported all of the 1,102 lines that golangci-lint did. It reported more, mostly because it does not honor `//nolint`. When `.golangci.yml` [chooses checks](#settings-that-choose-checks) of staticcheck or govet, change the list accordingly.

```sh
golyze rule add github.com/kisielk/errcheck/errcheck github.com/gordonklaus/ineffassign/pkg/ineffassign
```

```yaml
extends:
  - golyze:recommended

rules:
  local/errcheck: error
  local/ineffassign: error
  unused/unused-object: error
  govet/atomic: error
  govet/bools: error
  govet/buildtag: error
  govet/composites: error
  govet/copylocks: error
  govet/directive: error
  govet/errorsas: error
  govet/hostport: error
  govet/ifaceassert: error
  govet/inline: error
  govet/loopclosure: error
  govet/lostcancel: error
  govet/nilfunc: error
  govet/printf: error
  govet/shift: error
  govet/slog: error
  govet/stdmethods: error
  govet/stdversion: error
  govet/stringintconv: error
  govet/structtag: error
  govet/testinggoroutine: error
  govet/tests: error
  govet/timeformat: error
  govet/unreachable: error
  govet/unsafeptr: error
  govet/unusedresult: error
  govet/waitgroup: error
  staticcheck/QF1001: error
  staticcheck/QF1002: error
  staticcheck/QF1003: error
  staticcheck/QF1004: error
  staticcheck/QF1005: error
  staticcheck/QF1006: error
  staticcheck/QF1007: error
  staticcheck/QF1008: error
  staticcheck/QF1009: error
  staticcheck/QF1010: error
  staticcheck/QF1011: error
  staticcheck/QF1012: error
  staticcheck/S1000: error
  staticcheck/S1001: error
  staticcheck/S1002: error
  staticcheck/S1003: error
  staticcheck/S1004: error
  staticcheck/S1005: error
  staticcheck/S1006: error
  staticcheck/S1007: error
  staticcheck/S1008: error
  staticcheck/S1009: error
  staticcheck/S1010: error
  staticcheck/S1011: error
  staticcheck/S1012: error
  staticcheck/S1016: error
  staticcheck/S1017: error
  staticcheck/S1018: error
  staticcheck/S1019: error
  staticcheck/S1020: error
  staticcheck/S1021: error
  staticcheck/S1023: error
  staticcheck/S1024: error
  staticcheck/S1025: error
  staticcheck/S1028: error
  staticcheck/S1029: error
  staticcheck/S1030: error
  staticcheck/S1031: error
  staticcheck/S1032: error
  staticcheck/S1033: error
  staticcheck/S1034: error
  staticcheck/S1035: error
  staticcheck/S1036: error
  staticcheck/S1037: error
  staticcheck/S1038: error
  staticcheck/S1039: error
  staticcheck/S1040: error
  staticcheck/SA1003: error
  staticcheck/SA1006: error
  staticcheck/SA1008: error
  staticcheck/SA1012: error
  staticcheck/SA1014: error
  staticcheck/SA1015: error
  staticcheck/SA1017: error
  staticcheck/SA1019: error
  staticcheck/SA1021: error
  staticcheck/SA1024: error
  staticcheck/SA1026: error
  staticcheck/SA1027: error
  staticcheck/SA1028: error
  staticcheck/SA1029: error
  staticcheck/SA1030: error
  staticcheck/SA1032: error
  staticcheck/SA2000: error
  staticcheck/SA2001: error
  staticcheck/SA2002: error
  staticcheck/SA3000: error
  staticcheck/SA4000: error
  staticcheck/SA4001: error
  staticcheck/SA4003: error
  staticcheck/SA4004: error
  staticcheck/SA4006: error
  staticcheck/SA4009: error
  staticcheck/SA4010: error
  staticcheck/SA4011: error
  staticcheck/SA4012: error
  staticcheck/SA4016: error
  staticcheck/SA4017: error
  staticcheck/SA4018: error
  staticcheck/SA4019: error
  staticcheck/SA4021: error
  staticcheck/SA4023: error
  staticcheck/SA4025: error
  staticcheck/SA4026: error
  staticcheck/SA4028: error
  staticcheck/SA4031: error
  staticcheck/SA4032: error
  staticcheck/SA5001: error
  staticcheck/SA5002: error
  staticcheck/SA5004: error
  staticcheck/SA5008: error
  staticcheck/SA5009: error
  staticcheck/SA5010: error
  staticcheck/SA5012: error
  staticcheck/SA6000: error
  staticcheck/SA6001: error
  staticcheck/SA6002: error
  staticcheck/SA6003: error
  staticcheck/SA6005: error
  staticcheck/SA6006: error
  staticcheck/SA9001: error
  staticcheck/SA9002: error
  staticcheck/SA9003: error
  staticcheck/SA9004: error
  staticcheck/SA9005: error
  staticcheck/SA9006: error
  staticcheck/SA9007: error
  staticcheck/SA9009: error
  staticcheck/ST1001: error
  staticcheck/ST1005: error
  staticcheck/ST1006: error
  staticcheck/ST1008: error
  staticcheck/ST1011: error
  staticcheck/ST1012: error
  staticcheck/ST1013: error
  staticcheck/ST1015: error
  staticcheck/ST1017: error
  staticcheck/ST1018: error
  staticcheck/ST1019: error
  staticcheck/ST1023: error
```

Keep your entry for `golyze/foreign-suppression` next to them, and record the old findings with `golyze baseline update`.
