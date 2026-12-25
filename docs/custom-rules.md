# Custom rules

Rules of your own live in `.golyze/rules/`, next to `golyze.yaml`. Their IDs start with `local/`, and a rule runs only when `golyze.yaml` lists it. Lowering its level there, or removing it, needs [an approval](configuration.md#approving-weaker-configuration) as for a built-in rule. So does [a change to what the rule detects](configuration.md#changes-to-your-own-rules) while it is at `warning` or `error`.

| | Use it for | Needs a build |
|---|---|---|
| [Analyzers](#analyzers) | Anything: types, control flow, several files, published analyzers | Yes, done by golyze and cached |
| [Pattern rules](#pattern-rules) | Banning a call or a simple shape of code | No |

A coding agent can find conventions in `AGENTS.md` that a rule could check, and write the rules you agree to: tell it to run [`golyze skill get golyze-rule`](cli.md#golyze-skill) and to follow it.

## Analyzers

An analyzer for golyze is a plain [`go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis) analyzer. It needs no golyze package, so the same code also works in other drivers, such as `go vet -vettool` and a golangci-lint plugin.

### Write one

`golyze rule new` writes an analyzer to start from, with a test:

```console
$ golyze rule new no_time_now
wrote .golyze/rules/notimenow.go, with a test in .golyze/rules/notimenow_test.go and its examples in .golyze/rules/testdata/src/notimenowtest/notimenowtest.go
next: edit the rule and the examples, run `go test ./...` in .golyze/rules, then add local/no_time_now: shadow under rules in golyze.yaml
```

- The rule reports calls of `time.Now` and passes its test as it is, so a later failure comes from your edit.
- The files go to `.golyze/rules/` next to the `golyze.yaml` in effect, or in the current directory without one. golyze prints what to add to `golyze.yaml` and does not change it. At the root of a module without one, it names [`golyze init`](cli.md#golyze-init) first, which records what is there and is therefore the user's decision.
- A name has lower-case letters, digits and `_`. One that is taken is an error, and nothing is written.
- At `shadow`, the rule's findings fail no run, and changing it [needs no approval](configuration.md#changes-to-your-own-rules) while you refine it.

`.golyze/rules/` is a Go module of its own, which keeps the rules' dependencies out of your project. `golyze rule new` and [`golyze rule add`](#use-a-published-one) create it when there is none. In a repository with a `go.work` file, set `GOWORK=off` for the `go` commands that you run there.

The package of the module lists the analyzers in a variable named `Analyzers`:

```go
// .golyze/rules/rules.go
package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

var Analyzers = []*analysis.Analyzer{Clock}

var Clock = &analysis.Analyzer{
	Name: "clock",
	Doc:  "use Clock instead of time.Now",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if fn := typeutil.StaticCallee(pass.TypesInfo, call); fn != nil && fn.FullName() == "time.Now" {
					pass.Reportf(call.Pos(), "use Clock instead of time.Now")
				}
				return true
			})
		}
		return nil, nil
	},
}
```

golyze refuses a module with exit code 2 when [`analysis.Validate`](https://pkg.go.dev/golang.org/x/tools/go/analysis#Validate) does, as `go vet -vettool` would, and names what is wrong. So each analyzer needs a `Doc`, a `Run` and a `Name` that is a Go identifier: `no_exit` works, `no-exit` does not.

After you import another package, run `go mod tidy` there. Enable the rule in `golyze.yaml`. The ID is `local/` and the analyzer's `Name`:

```yaml
extends:
  - golyze:recommended

rules:
  local/clock: error
```

```console
$ golyze run
token/token.go:13:9: error: use Clock instead of time.Now (local/clock)
golyze: fail: 1 error in 4 packages
```

- **Positions:** report every finding at a position in a `.go` file or `go.mod`; for one about a whole package, use the `package` clause of a file that is not generated, since golyze drops findings in generated files. golyze cannot show a finding without a position or in another file, so at `warning` or `error` the run fails with exit code 2 and names the rule; at `shadow` it leaves the finding out without a message, and [`golyze rule sample`](cli.md#golyze-rule-sample) and `golyze rule stats` name it.
- **Tests:** use [`analysistest`](https://pkg.go.dev/golang.org/x/tools/go/analysis/analysistest), as for any analyzer. In a repository with a `go.work` file, run them with `GOWORK=off go test ./...`.
- **Other fields of a diagnostic:** golyze prints neither `URL` nor `Category`. Each entry of `Related` becomes a finding of its own at its position, which a comment that suppresses the main one does not cover.
- **Options:** `options` in `golyze.yaml` set the analyzer's flags. Each takes a string, a number or a boolean. For several values, write one string in the form that the flag reads, such as `names: "Run,Stop"`. A list, a map or `null` is an error. An unknown option is one too, and so are [different options in some files](configuration.md#options-per-file). `golyze explain local/<name>` lists the options with the usage text of their flags.
- **Paths in options:** golyze can start in any directory of the module, so write the path of a file next to `golyze.yaml` as `file: "${configDir}/banned.txt"`. `${configDir}` stands for the directory of the file that the option is written in, also when another one extends that. golyze does not notice when the content of such a file changes: a run with `--no-cache` reads it again.
- **Facts:** golyze encodes an analyzer's facts with `encoding/gob`, as `go vet` does. A package that imports another reads only what the encoding keeps of its facts: an unexported field is empty there, unless the type has a `GobEncode` method that writes it. A fact that cannot be encoded fails the run, with the analyzer's name.
- **No state between packages:** do not collect anything in package variables. golyze runs an analyzer on several packages at once, and skips packages whose results are in the cache. Pass what another package needs as a fact.

### Attach a hint

A hint says what to do instead. A pattern rule has a `hint` key for it, and an analyzer can attach one to each diagnostic with golyze's `hint` package:

```sh
cd .golyze/rules && go get github.com/golyze/golyze/hint
```

```go
pass.Report(hint.Attach(analysis.Diagnostic{
	Pos:     call.Pos(),
	Message: "do not call time.Now",
}, "use clock.Now so tests can control time"))
```

```text
token/token.go:13:9: error: do not call time.Now (local/clock)
	hint: use clock.Now so tests can control time
```

The package is optional, and depends only on `golang.org/x/tools/go/analysis`. The analyzer still works in other drivers, which report the same message. They see the hint as a suggested fix without edits, and most do not print it.

### Offer a fix

The fix is the first one in the diagnostic's `SuggestedFixes` that has edits. It is a suggestion: [`golyze run --fix-suggestions`](cli.md#fixes) applies it, and `--fix` does not. When it never changes what the code does, say so in `golyze.yaml`:

```yaml
rules:
  local/oldlog: { level: error, fix: safe }
```

A fix can edit the files of the package that the finding is in. golyze adds imports of the standard library that a fix needs, and removes those that it leaves unused. When the code no longer type-checks with a rule's fixes, golyze leaves them out in that package and names the rule on stderr.

### Use a published one

`golyze rule add` adds the analyzer of a package to the same module. A version can follow the path, as in `go get`:

```console
$ golyze rule add github.com/kisielk/errcheck/errcheck
added errcheck.Analyzer v1.30.0 to .golyze/rules/rules.go
next: add local/errcheck: shadow under rules in golyze.yaml
```

It takes several packages at once, and then prints the lines for `golyze.yaml` as one block.

- It downloads the package and reads its source, and does not run it. `golyze run` does, once the rule is on.
- The package has to offer exactly one analyzer: a variable, as most have, or a function that needs no arguments. For any other, golyze does not add it, prints what the package offers and says what to write.
- Many projects have their analyzer in a package below the one that they are known by. golyze then names the packages of the module that have one.
- A package whose name is taken or says nothing, such as `analyzer`, is imported under the name of its module, such as `cyclop` for `github.com/bkielbasa/cyclop/pkg/analyzer`.
- The author chose the analyzer's `Name`, so the ID can differ from the last part of the path.

`go.mod` pins the version, so Dependabot and Renovate can update it. An analyzer that needs settings from code goes into the list by hand, next to your own:

```go
// .golyze/rules/rules.go
package rules

import (
	"example.com/shop/rules/ctxfirst" // your own
	"github.com/kkHAIKE/contextcheck" // published
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{
	ctxfirst.Analyzer,
	contextcheck.NewAnalyzer(contextcheck.Configuration{}),
}
```

An analyzer can have settings in the flags of another one that it requires, which `options` do not reach. Set those in an `init` function of the rules. For [NilAway](https://github.com/uber-go/nilaway), this leaves the colors out of the messages and names the packages to check:

```go
package rules

import (
	"go.uber.org/nilaway"
	"go.uber.org/nilaway/config"
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{nilaway.Analyzer}

func init() {
	for name, value := range map[string]string{"pretty-print": "false", "include-pkgs": "example.com/shop"} {
		if err := config.Analyzer.Flags.Set(name, value); err != nil {
			panic(err)
		}
	}
}
```

### How they run

golyze builds itself once more with your analyzers in it, and again when a rule, a dependency or golyze changes. It keeps [the last ten binaries](cli.md#cache). The analyzers then share golyze's type checking and cache with the built-in rules. If the build fails, golyze prints the compiler's output and exits with code 2.

When the `golyze.yaml` files of a run see different rule modules, golyze builds itself once for each set of modules and runs these builds together. A rule that does not build stops only the runs that lint a file it applies to.

**The rules can change built-in rules.** golyze and your analyzers share one version of each module, the newest that either requires. So a dependency of the rules, or an update of one, can raise a module that golyze links, such as that of a built-in linter, and change what built-in rules report. To check, compare the versions that golyze has with those of the rules:

```sh
go version -m "$(command -v golyze)"
cd .golyze/rules && go list -m all
```

A module that has a newer version in the second list is raised.

When a rule panics, golyze prints the stack once, with the number of other packages it panicked in, and exits with code 2. To go on without the rule, set it to `off` in `golyze.yaml`.

When a rule has not returned from a package after 10 seconds, `golyze run` says so on standard error and keeps waiting. It sets no time limit:

```text
golyze: local/clock has been running on example.com/shop/token for 10s
```

`golyze run --new` also runs the rules on the code before the change. A rule that is slow only there is named with the revision, as in `golyze: at origin/main: local/clock has been running …`.

A rule that looks beyond the package it checks, for example by reading a file or listing what an import declares, makes golyze check more packages again after an edit. `golyze run -v` names the line that causes it.

The first build needs golyze's own source. A release downloads the source of its version with the `go` command, which follows your `GOPROXY` and checks it against the checksum database, and the modules it depends on, 72 MB in all. With empty caches, the first run took 50 seconds on a GitHub Linux runner, 45 of them to compile. With the Go caches of an earlier run it took 2 seconds, so keep those in CI too. Later runs use the binary in golyze's cache and need no network, and a build after an edit of a rule takes its modules from the Go module cache. If the download fails, golyze prints what the `go` command said and exits with code 2. A golyze that you built from a clone uses the source there, so keep the clone where it was.

> [!WARNING]
> With analyzers enabled, `golyze run`, `golyze baseline record`, `golyze baseline compact` and `golyze config show` build and run Go code from the repository without asking, as `go test` does. `golyze explain` of a Go rule, or of the linter `local`, does so even when no analyzer is enabled, and so do `golyze run --rules`, `golyze baseline record --rules`, `golyze rule sample`, `golyze rule stats` and `golyze feedback` with a `local/` ID that is neither a pattern rule nor an analyzer enabled for the linted files. `golyze rule rename` does so with all analyzers that a baseline of the repository has, and with those next to the rule or that any configuration in the repository uses, whatever the name of its file, where it has to tell them apart from the rule. `golyze rule sample`, `golyze rule stats`, `golyze rule demote` and `golyze feedback` lint the module, so they build and run analyzers as `golyze run` does. `golyze rule new` and `golyze rule add` run none of it, and neither do pattern rules.

## Pattern rules

A pattern rule is one YAML file. The file name is the rule's ID, here `local/no-time-now`:

```yaml
# .golyze/rules/no-time-now.yaml
message: Do not call time.Now.
hint: Use clock.Now so tests can control time.
pattern: time.Now()
examples:
  invalid: ["func f() { _ = time.Now() }"]
  valid: ["func f() { _ = time.Unix(0, 0) }"]
```

`message`, `hint` and `pattern` are required. An ID that a Go rule or a rule of an extended configuration already has is an error, as is a rule that does not load. `golyze rule test` checks the examples, and `golyze rule try` runs a rule on one file while you write it. Both import the standard library packages that the code names. `rule try` checks the file together with its package, so a rule matches in it what it matches in `golyze run`. It prints the file, line and column of each match, or says that nothing matched, and [exits with 0 either way](cli.md#golyze-rule-try).

When a pattern does not match as you expect, [`golyze rule ast`](cli.md#golyze-rule-ast) shows how Go parses the code, the types golyze sees, and the names to write in `object`:

```sh
golyze rule ast internal/api/handler.go:42
```

Without arguments, `golyze rule test` tests the pattern rules that the configuration of the current directory sees. For those of a [`golyze.yaml` below it](configuration.md#several-configurations), it names the directories to run it in on stderr, and the exit code stays the same.

`golyze run` checks the examples too, so that an edit which stops a rule from matching cannot pass as a clean result:

- It checks each enabled rule whose file changed since its examples last passed, and again after golyze or Go changes. The result is kept in the cache, so `--no-cache` checks every time.
- An example that does not hold exits with code 2, with the message of `golyze rule test`, and no findings are printed.
- Only examples that type-check with the standard library alone are checked. One that uses packages of your repository or of a dependency can break without a change to the rule, so only `golyze rule test` checks it.
- `golyze run` also leaves out an example whose missing import could be either of two standard library packages, such as `template.New`. Write the import to have it checked. `rand` is `crypto/rand` and `json` is `encoding/json` where both have the name used.
- A rule needs no examples for `golyze run`. `golyze rule test` asks for at least one invalid and one valid one.

### Patterns

A pattern is a snippet of Go with metavariables:

| | Matches |
|---|---|
| `$x` | One expression, statement or type. Used twice, both must be the same source text |
| `$*args` | Any number of arguments or statements |
| `$_`, `$*_` | The same, without a name |

In a string, a rune literal or a comment of a pattern, `$` is plain text: `os.ExpandEnv("$HOME")` matches that code.

A `var`, `const` or `type` declaration as a pattern matches in a function and at package level. It does not match a declaration inside a group of several, such as `var (a = 1; b = 2)`.

A pattern of one import, such as `import "io/ioutil"`, matches it in a group too. The finding is then at its line in the group, and a `fix` replaces that line.

A key and its value, such as `Timeout: $_`, match an element of a composite literal, so `not-has: ["Timeout: $_"]` asks whether a literal leaves the field out. YAML needs the quotes.

- The key can be any expression: `"id": $_` and `$k: $_` match elements of a map.
- Go writes a labeled statement the same way, so `$l: $_` matches those too. A semicolon at the end, as in `$l: $_;`, matches only labeled statements.
- For several elements, write the literal around them: `http.Client{$*_, Timeout: $_, $*_}`.

In a file that imports `"C"`, a pattern matches the code as it is written, such as `C.CString($s)`. A `fix` is not applied there.

Four keys take lists of patterns that look around the match:

| Key | The finding is reported only when |
|---|---|
| `inside` | Each pattern encloses the match |
| `not-inside` | No pattern encloses the match |
| `has` | The match contains at least one of the patterns, at any depth |
| `not-has` | The match contains none of them |

This rule reports a loop that defers, at the loop:

```yaml
# .golyze/rules/no-defer-in-loop.yaml
message: Do not defer in a loop.
hint: Move the body into a named function.
pattern: "for $_, $_ := range $_ { $*_ }"
has: ["defer $_($*_)"]
examples:
  invalid: ["func f(fs []*os.File) { for _, f := range fs { if f != nil { defer f.Close() } } }"]
  valid: ["func f(fs []*os.File) { for _, f := range fs { f.Close() } }"]
```

- In `has` and `not-has`, a metavariable that `pattern` also uses must be the same source text in both. With `pattern: "func($db *sql.DB) { $*_ }"`, `has: ["$db.Ping()"]` looks for a `Ping` on that parameter only. `inside` and `not-inside` do not tie names to `pattern`.
- A pattern of several statements in `inside` or `not-inside` encloses what is in the statements it matches, the first and the last included, not the rest of their block. With `$m.Lock()`, `$*_` and `$m.Unlock()`, that is from `Lock` to the next `Unlock`. To enclose the whole block, start and end the pattern with `$*_`.
- What a match contains is everything below it, function literals included. When `pattern` is several statements, it is those statements, not the rest of their block. A pattern in `has` or `not-has` can match those statements themselves.
- A `$*_` in a list takes as many elements as it can. `where` is checked on that one binding, so `log.Printf($*_, $e, $*_)` with a condition on `$e` looks at one argument only.
- `where` can also narrow a metavariable that only `has` uses, but not one that `not-has` uses without `pattern`. `message` takes the metavariables of `pattern`.

### Conditions and options

`where` narrows what a metavariable may match, and `options` lets `golyze.yaml` change the rule without editing it:

```yaml
# .golyze/rules/no-banned-call.yaml
options:
  functions: { type: "[]string", default: [time.Now] }
message: "Do not call {f}."
hint: Use clock.Now so tests can control time.
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
examples:
  invalid: ["func f() { _ = time.Now() }"]
  valid: ["func f() { _ = time.Unix(0, 0) }"]
```

| Condition | Holds when |
|---|---|
| `type: T` | The expression has type `T` |
| `implements: I` | Its type implements the interface `I` |
| `assignable-to: T` | It can be assigned to `T` |
| `object: { in: [...] }` | It refers to one of the named functions, methods, types or variables, such as `time.Now` or `(net/http.Client).Do` |
| `text: REGEXP` | Its source text matches |
| `not: {...}` | The condition inside does not hold |

`type` compares types, not how they are written: `[]byte` also holds for a `[]uint8`, `rune` for an `int32`, `any` for an `interface{}`, and `string` for a value declared with an alias of `string`. The other way round, a `T` that names an alias, as `example.com/m.ID`, holds only for a value declared with that alias. The names of parameters and results in a function type are still compared as written.

`assignable-to` takes such types too: `net/http.Header`, `*net/http.Request`, `[]byte` or `map[string]error`. It also holds for `nil` where `T` is a pointer, slice, map, channel, function or interface. `implements` takes the name of an interface, or one written out, as `interface{ Close() error }`. For both, the code need not import the package of the type: see [Names](#names).

An option's type is `string`, `int`, `bool` or `[]string`. Three conditions take one, as `$options.<name>` in place of the whole value:

- `object: { in: $options.functions }` takes a `[]string`.
- `type: $options.banned` takes a `string`. While it is empty, no expression has the type.
- `text: $options.names` takes a `string`, which has to be a regular expression, also in `golyze.yaml`. An empty one matches any text.

golyze refuses a rule with an option in `implements` or `assignable-to`, with one of another type, or with more than the option in the value, as in `text: ^$options.names`.

#### Names

`object` takes names with the import path of their package, not its name: `path/filepath.Glob`, and `filepath.Glob` matches nothing.

- A function, type, variable, constant or field is `path.Name`, as in `time.Now` or `net/http.Timeout`.
- A method is `(path.Type).Method`, without `*`, with the type that declares it. `t.Errorf` on a `*testing.T` is `(testing.common).Errorf`, and a method of `os.PathError`, an alias, is one of `(io/fs.PathError)`.
- A predeclared name has no package: `len`, and `Error` for the method of `error`.
- What a file takes from `C` has the name that cgo gives it in the package: `C.free` is `example.com/m._Cfunc_free`, and as a `type`, `C.char` is `example.com/m._Ctype_char`.
- What a function declares has no name, such as a parameter or a local variable, so `object` never holds for it, even where it shadows a function of the package. A field or method of a type declared there is still named as above.

[`golyze rule ast`](cli.md#golyze-rule-ast) prints the name of anything in your code.

A wrong name makes a rule find nothing, so golyze checks the names. `golyze run` stops, with exit code 2, only on a likely mistyping of a name of the standard library, such as `os.ReadFil`, and `golyze rule test` says more:

| Name | `golyze run` | `golyze rule test` |
|---|---|---|
| `os.ReadFil`: the case of letters, two letters swapped, or a small letter left out or doubled | fails | fails |
| `os.Foobar`: another name that the package does not have | goes on | fails |
| `filepath.Glob` for `path/filepath.Glob` | goes on | fails, and only notes it when a `go.mod` of the repository names a module that starts with `filepath` |
| A method, a field, a package that is not in the build, anything in doubt | goes on | at most a note |

```text
.golyze/rules/r.yaml:5: local/r: object "filepath.Glob" matches nothing: there is no package filepath; did you mean path/filepath.Glob?
```

`golyze run` decides by the rule file, `golyze.yaml` and the golyze version alone, so that a rule that is right for you does not stop the run of a colleague with another Go or another directory. It therefore says nothing of `filepath.Glob`, which can be a package of yours: run `golyze rule test` after writing a rule. `golyze rule test` fails on a name only when it can tell: it takes a name that the installed Go declares anywhere, a field or a name of another platform too, and only notes one in a package that it cannot read in full, as of a Go newer than golyze's.

Both check the names that a rule file has, the defaults of its options included, and those that `golyze.yaml` gives an option. `golyze rule test` with rule files as arguments does not read `golyze.yaml`, and `golyze run` checks only enabled rules. The names in `type` are not checked, nor those that an option gives it. Both commands fail on a rule whose `assignable-to` is not written as a type, such as `[]`, or whose `implements` cannot be an interface, such as `*net/http.Request`. `assignable-to` also refuses a struct with an embedded field.

`implements` and `assignable-to` name a type with the import path of its package too: `net/http.Handler`, `example.com/m/store.Store`. They hold for a value also when its package does not import that of the type, and golyze reads the package when nothing in the run does. The name of the package can stand for its import path, as in `http.Handler`, but the import path is safer, since what the name means can depend on the linted package:

- When the linted package imports packages of that name, directly or through others, one of those is taken.
- Otherwise it is the only package of that name with such a type, in the standard library and among those that the run reads. That depends on what you lint.

A name without a package is a type of the package that is linted. In one that has no such type, the condition and its `not` report nothing.

When golyze cannot tell which type a name means, its package does not compile, or a type argument does not fit, the rule reports nothing that depends on it, neither with the condition nor with `not`. `golyze run` says so on stderr each time, without a change of the exit code:

```text
golyze: local/r reports nothing that depends on the type rand.Source, which golyze cannot find: in package example.com/m it can be math/rand.Source or math/rand/v2.Source; write the import path
```

### Fix what a rule reports

A rule that knows what to write instead can carry a `fix`, the code that replaces the match:

```yaml
# .golyze/rules/no-println.yaml
message: Do not call log.Println.
hint: Use log.Print.
pattern: log.Println($*args)
fix: log.Print($*args)
examples:
  invalid:
    - code: 'func f() { log.Println("a") }'
      fixed: 'func f() { log.Print("a") }'
  valid: ['func f() { log.Print("a") }']
```

It is a suggestion: [`golyze run --fix-suggestions`](cli.md#fixes) applies it, and `--fix` does not. When it never changes what the code does, declare it with `fix-safety: safe` in the rule file, and `--fix` applies it too. The key [`fix`](configuration.md#fixes) in `golyze.yaml` wins over the rule file, in both directions.

A rule that is new or at `shadow` can carry `fix-safety: safe` without an approval. The key and `fix` are part of [what the rule detects](configuration.md#changes-to-your-own-rules), so adding or changing either on a recorded rule at `warning` or `error` needs one. The key `fix` in `golyze.yaml` is [not compared](configuration.md#approving-weaker-configuration), so watch for `fix: safe` there in a review.

- **Metavariables** are those of `pattern`, and stand for the source text that they matched. `$_` and `$*_` have no name to use. In a string or a comment of the fix, `$x` is plain text.
- **Parentheses** are added where the code needs them: with the pattern `double($x)` and the fix `$x + $x`, `double(a) * 3` becomes `(a + a) * 3`.
- **Kinds of code:** an expression can become an expression or, where it is a statement of its own, statements. Statements become statements, and a function declaration another one.
- **Several statements:** when `pattern` has more than one, only the matched ones are replaced. The statements are found in a block and in the body of a `case` or `select` clause. The rule reports each of these once, at its opening brace or at `case` or `default`, and the fix changes every match in it. Each of them ends at the first statement where it can, so with `$m.Lock()`, `$*body` and `$m.Unlock()`, each `Lock` goes with the next `Unlock`. A `$*rest` at the end takes the rest of the block.
- **Imports:** golyze adds those of the standard library, and removes those that are left unused. The file has to import any other package already, or the code does not compile with the fix and golyze leaves it out.
- **No fix:** a match gets none when it is a key and its value, when the fix would delete a comment, when a `...` after an argument has no place in it, when `gofmt` would drop parentheses that the code needs, or when Go does not allow the code there, such as a call on the left of an assignment. The finding is reported as usual, and `golyze rule try` says why.

`golyze rule try` prints the fixed code below a finding:

```console
$ golyze rule try .golyze/rules/no-println.yaml a.go
a.go:6:2: Do not call log.Println.
  fixed to:
    log.Print("a", b)
```

A rule with a fix needs at least one example with `code` and `fixed`. `golyze rule test` applies the fix, as often as `golyze run` would, and compares the result with `fixed`. Layout and imports are not compared. `golyze run` checks the examples that have `fixed` too, and asks for none.

## Premises

A rule can become wrong when something it relies on changes: a rule against closures that capture loop variables reports only false positives once a module's `go` line reaches 1.22. A rule declares what it depends on under `premise`, and golyze proposes removing it where that no longer holds.

A pattern rule declares it in its file:

```yaml
# .golyze/rules/no-loop-capture.yaml
message: This closure captures the loop variable.
hint: Pass it as an argument.
pattern: "for $i := range $_ { go func() { $*_ }() }"
has: ["$i"]
premise:
  go: "<1.22"
```

A Go rule, a published one too, declares it in `golyze.yaml` next to the level:

```yaml
rules:
  local/pooled:
    level: error
    premise:
      require:
        golang.org/x/sync: ">=v0.5.0 <v1.0.0"
        github.com/pkg/errors: # any version
```

- **`go`** is compared with the `go` line of the module's `go.mod`, as precisely as it is written: `<=1.21` holds for `go 1.21.5`. A `go.mod` without the line counts as 1.16, as the go command reads it.
- **`require`** maps a module that `go.mod` has to require to a range of versions, or to nothing for any version. A version starts with `v` as in `go.mod`, versions are in semantic version order, and a line marked `// indirect` counts.
- A range is one or more of `<`, `<=`, `>`, `>=` and `=`, each with a version, separated by spaces. Everything under `premise` has to hold.

The version is the one on the `require` line of the `go.mod` of the module that the linted file is in. A `replace` to another version, and a workspace that selects a newer one, are not seen.

While the premise holds, the rule works as usual. In a module where it does not, the rule reports nothing, and `golyze run` says so on standard error, one line for each rule and module, or for each failing part where configurations of the module give the rule different premises:

```text
local/no-loop-capture is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from golyze.yaml:6
```

The line names every entry to remove: the one under `rules` and the overrides that turn the rule on. It says only that the rule is not needed in this module when removing them may not be safe: the rule is set in a file that the configuration extends or one above the module, the entry replaces one of an extended file, or another module keeps the premise, one of the run or one nested below the `golyze.yaml`. A module that is neither, such as one beside it whose configuration extends this file by path, is not looked at, and neither is one under `vendor`, `testdata` or a directory whose name starts with `.` or `_`:

```text
local/pooled is not needed in this module: it applies to golang.org/x/sync >=v0.5.0 <v1.0.0, and api/go.mod does not require it (set in golyze.yaml:3)
```

The line does not change the exit code. The `json` format has the same in `NotNeeded`, and [`golyze config show`](cli.md#golyze-config-show) and [`golyze explain`](cli.md#golyze-explain) print the premise of a rule.

A premise is for the repository's own rules. It is an error on a built-in rule, under `overrides`, which do not change it, and in `golyze.yaml` for a pattern rule that declares one itself. Like [options](configuration.md#order), it is part of the value: a later entry for the rule, in a file that extends this one, replaces it.

## Judging what a rule finds

A rule that fires often is not thereby right. Before you raise one from `shadow`, read some of what it finds and record what you read:

```sh
golyze rule sample local/no-time-now
golyze feedback local/no-time-now internal/db/db.go:42 --useful
golyze feedback local/no-time-now internal/db/db.go:97 --not-useful --reason "a test fixes the clock here"
```

[`golyze rule sample`](cli.md#golyze-rule-sample) picks 30 findings from the existing code, the same ones each time, and [`golyze feedback`](cli.md#golyze-feedback) writes each judgment to a file of its own under `.golyze/feedback/`, to commit. The reasons of the wrong ones say how to narrow the rule. A change to what the rule detects ends the judgments from before it.

Before you raise the rule to `error`, see what the judgments say:

```sh
golyze rule stats local/no-time-now
```

Raise it when [`golyze rule stats`](cli.md#golyze-rule-stats) says that the rule meets the 10% bar. When it names the rule, narrow it by the reasons that it prints, and judge the sample again. `too few` asks for more judgments.

Judgments need no approval. A team that lists `.golyze/` in `CODEOWNERS` can leave them out, with a line that names no owner after it:

```text
.golyze/               @your-org/lint-owners
**/.golyze/feedback/
```

## Style rules

A rule about style can turn out to be not worth failing runs. When you mark it with `style: true`, [`golyze rule demote`](cli.md#golyze-rule-demote) lowers it from `error` to `warning` once more than 10% of at least 30 judged findings are not useful. A pattern rule has the mark in its file:

```yaml
# .golyze/rules/no-naked-interface.yaml
message: Write any instead of interface{}.
hint: Replace interface{} with any.
pattern: interface{}
style: true
```

A Go rule, a published one too, has it in `golyze.yaml` next to the level:

```yaml
rules:
  local/receivername:
    level: error
    style: true
```

- **Leave it off a rule about correctness or security.** Without the mark no number lowers a rule.
- **Adding it can need an approval.** `golyze rule demote` approves the lower level by itself, so `golyze/weakened-config` [reports](configuration.md#changes-to-your-own-rules) the mark on a recorded rule at `warning` or `error` until a person approves it. Until then the command does not lower the rule. A rule that is new or at `shadow` can carry the mark without an approval, and taking it away needs none. Once the baseline is [compacted](configuration.md#keep-the-baseline-small) without the mark, adding it again needs a new approval.
- **It changes nothing else**: neither what the rule finds, so it ends no judgment, nor the level.
- **golyze marks its built-in rules itself**, those about layout, naming, comments, the size of code, or the choice between forms that do the same. No mark means that a rule can also point at a bug, a vulnerability or a performance problem, or that this is in doubt. `golyze explain` shows the mark for all rules. The key is an error on a built-in rule, under `overrides`, and in `golyze.yaml` for a pattern rule.
- Like a [premise](#premises), it is part of the value: a later entry for the rule, in a file that extends this one, replaces it. The rule is lowered only when every configuration that has it at `error` has the mark.

## Renaming a rule

The ID of a rule is in its file or its analyzer, in `golyze.yaml`, in suppression comments, in the baseline and in the [judgments](#judging-what-a-rule-finds). [`golyze rule rename`](cli.md#golyze-rule-rename) changes all of them:

```sh
golyze rule rename local/no-time-now local/use-clock
```

For an analyzer, change its `Name` first, and nothing else in the same step: when the baseline has the Go rules, the command refuses with another change in them, which needs [an approval](configuration.md#changes-to-your-own-rules) first. Write the name after `Name:` as a string, not as a constant, so that golyze can compare the rules with what was approved.

## Sharing rules in a monorepo

Rules belong to the `golyze.yaml` next to them. A configuration that extends another one by path gets its rules too:

```yaml
extends:
  - ../../golyze.yaml
```

Two rules with the same ID are an error, so a module cannot replace a shared rule by accident.

See [Custom rules in the design doc](design.md#custom-rules) for the reasoning and the open questions.
