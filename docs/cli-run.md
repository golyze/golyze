# `golyze run`

`golyze run` lints Go code. It prints one line for each finding, and last how the run ended.

```sh
golyze run                    # the whole module
golyze run internal/...       # some packages
golyze run internal/api/a.go  # one file
golyze run --new              # only what your change added
golyze run --fix              # apply the safe fixes
golyze run --fix --diff       # only show what they would change
```

| Flag | Meaning |
|---|---|
| `--format text\|json` | [Output format](cli.md#output-formats). The default is `text` |
| `--max-diagnostics N` | List only this many findings. The default is 0, which lists all |
| `--config FILE` | Use this configuration for every file instead of the `.golyze.yaml` [nearest to each](configuration.md#several-configurations) |
| `--no-cache` | Neither read nor write results in the [cache](cli.md#cache) |
| `-j N` | Parallelism. The default is 0, which stands for `GOMAXPROCS` |
| `-v` | Print the time of each phase to stderr |
| `--timing` | Print [what each rule costs](#what-each-rule-costs) to stderr. With `-v`, every rule |
| `--deny-warnings` | Exit with 1 for a finding at the `warning` level too. See [Exit codes](cli.md#exit-codes) |
| `--new[=REV]` | Report only what was added since the merge base with the default branch, or since `REV` |
| `--rules ID,...` | Report and fix only [what these rules find](#only-some-rules) |
| `--fix` | Apply the safe [fixes](fixes.md), and report what is left |
| `--fix-suggestions` | The same for the safe fixes and the suggestions |
| `--recorded` | With one of these two flags, also fix the [old findings](fixes.md#fix-old-findings) that the baseline has |
| `--diff` | With `--fix` or `--fix-suggestions`, print what the fixes change as a unified diff instead of the findings, and write no file |

- **[New findings](new-findings.md):** what `--new` compares, and how to use it in pull requests
- **[Fixes](fixes.md):** what `--fix` and `--fix-suggestions` change, and what they leave alone
- **[Messages of a run](run-messages.md):** what the lines between the findings and the last one mean
- **[Output formats](cli.md#output-formats)** and **[exit codes](cli.md#exit-codes)**

## Targets

What `golyze run`, `golyze baseline` and `golyze baseline update` cover depends only on the paths that you give:

- **Without paths,** they cover the whole module that the current directory is in. At the root of a [`go.work` workspace](configuration.md#several-modules) without a `go.mod`, they cover all of its modules. In any other directory without a module, `golyze run` fails, and the error has the commands for the modules below.
- **With paths,** they cover those and nothing else. Paths start at the current directory, so `./...` is all below it.

Flags do not change that. `golyze run --fix` therefore fixes files in the whole module, also when it runs in a directory below its root, and `golyze run --fix ./...` only those below the current directory. A `golyze baseline update` that a run prints has the paths and `--rules` of that run, and records nothing that the run left out.

A target is a path, with or without `./`. Several can be given together:

| Target | What it means |
|---|---|
| `internal/db/a.go` | That file |
| `internal/db` | The package in that directory |
| `internal/...` | The packages in that directory and below it. As for the go command, `...` stands for any text, so `a/.../b` and `exam...` work too |
| `example.com/m/internal/db` | An import path of the module, which works only where no such path exists |
| `work` | All modules of the [`go.work` workspace](configuration.md#several-modules), or without one the current module, where no such path exists |

- **A path wins over a package of the same name.** With a directory `net`, `golyze run net/...` lints that directory and not the packages of the standard library, and in the module `app` with a directory `app`, `app/...` is the directory. When that directory has no packages, the error says which path to use for the import path.
- **A target that starts with `...`** names no directory, so it is matched against import paths, as the go command does.
- **Letter case** is that of the disk. Where the file system ignores it, as on macOS, `./API` is the directory `api`, and findings, globs and the baseline have it by that name.
- **A symbolic link to a directory of the repository** stands for that directory: with a link `alias` to `api`, `golyze run alias/...` is `golyze run api/...`, also as the import path `example.com/m/alias`, and findings, the configuration, and the baseline have `api`. A link that leads out of the repository keeps its name. So does the link by which `go.work` names a module: with `use ./link`, the findings have `link`, and both `link/...` and the directory that it leads to are targets.
- **A path that does not exist, that has no packages,** such as `empty/...`, **or that go cannot load from the current module** is a usage error (exit code 2). The message says what to type instead where golyze can tell.
- **A directory or package whose Go files the build all leaves out,** such as one with only `x_windows.go` on Linux, has no packages, also beside other targets. With `--new` too. It passes when [`ignores`](configuration.md#files) matches all of those files, and a [named file](#single-files) that the build leaves out is no error.

The standard library is no target. `net/http`, `std`, or a wildcard such as `crypto/...` without such a path is an error with exit code 2, and so are `all` and `...`, for which you can use `./...`. To lint it on purpose, for example to try a rule on it, run golyze in its source tree:

```sh
cd "$(go env GOROOT)/src"
golyze run --config ~/shop/.golyze.yaml --rules local/errcheck net/http
```

## With a baseline

When the module has a [baseline](configuration.md#old-findings), the findings it holds are not shown and do not change the exit code. The last line then says how many there are:

```console
$ golyze run
api/client.go:31:11: error: unchecked error (local/errcheck)
golyze: fail: 1 error in 12 packages; 2949 in the baseline not shown
```

- **Above the recorded number**, golyze shows all findings of that rule in that declaration, since it cannot tell which one is new.
- **After a rename or a move**, also to another file or with a new name of the file, the findings of the function are above the number of its new entry. When a declaration with recorded findings of the rule is gone from its file, a line below the finding names it, and [the command](cli-baseline-update.md) that takes its numbers along:

  ```text
  internal/db/client.go:42:12: error: unchecked error (local/errcheck)
  	Close is gone from internal/db/conn.go. If you renamed or moved it, run: golyze baseline update
  ```

  When the finding is in a file that only some builds have, the command starts with the settings of that build, such as `GOOS=linux golyze baseline update` for `client_linux.go`. Run it as it is, also on another system.

- **A record of an older golyze** has declarations without their files. It allows nothing, so all recorded findings fail the run, and a line says `3 findings are recorded without a file, as an older golyze did`, with the command that writes them again. Run it once for [each build](cli-baseline-update.md) that golyze checks.
- **Fixing a finding never fails a run.** When recorded findings are gone from declarations that the change edited, removed or moved, a run of the whole module says so before the last line, in the `text` format: `3 recorded findings are gone; run: golyze baseline update`. The command starts with the settings that the files of the findings need, as after a rename. When no Go file differs from what the command compares with, it counts those of the whole module, since the command then takes out all of them. Until then, another finding of the same rule in the same declaration passes too, except with `--new`.
  - **Another build can still have the finding** when it has the file too, such as one about a call to a function that differs on Windows. golyze lints one build and cannot tell, so when this one leaves out Go files, the line says so:

    ```text
    1 recorded finding is gone in this build, but another one can still have it, such as with GOOS=windows; if your change is why it is gone, or golyze checks only this build, run: golyze baseline update
    ```

    Otherwise leave the record as it is: the line fails nothing, and [the command](cli-baseline-update.md) would take out what the other build still finds. To find out, run golyze for the other build, such as `GOOS=windows golyze run`: it has a line like this one only when the finding is gone there too.
- **With files or packages as targets**, only the findings in them are judged and counted in the last line.
- **`json`** has the number in `InBaseline`, which is left out when it is 0.
- **`--new`** reports what the change wrote also when it is in the baseline, as [New findings](new-findings.md#what-counts-as-new) describes.
- **A baseline that cannot be read** exits with code 2 and names the file. So does one with a symbolic link. When the file is in the conflict of a merge, the message says to run [`golyze baseline update`](cli-baseline-update.md) in the module of the file without paths, with the [`--base`](cli-baseline-update.md) that a run with `--new=REV` needs, or, for a rule that this golyze does not have, to use a version that has it or to remove the file with `git rm`.

## Only some rules

`--rules` takes rule IDs, separated by commas, to look at and fix one rule at a time:

```console
$ golyze run --rules modernize/any
p.go:4:8: error: any: interface{} can be replaced by any (modernize/any)
golyze: fail: 1 error in 1 package; only modernize/any
$ golyze run --rules modernize/any --fix-suggestions
```

- Only findings of these rules are listed, fixed and counted for the exit code. Their levels, options, `overrides`, suppressions and [baseline](#with-a-baseline) stay those of `.golyze.yaml`. It works together with [`--new`](new-findings.md).
- The other rules still run, so that their comments are not reported as unused.
- It turns no rule on. An unknown ID, or a rule that is off for every linted file, is an error with exit code 2. When nothing is left to lint, only an unknown ID that does not start with `local/` is one. To tell whether a `local/` ID is a Go rule that is off, golyze builds and runs the repository's [Go rules](custom-rules.md#analyzers).
- A rule at `shadow` is no error. Its findings are only in the `json` format, and the last line says `(at shadow)`.
- Syntax and type errors are still reported, since the rules cannot run on such a package.

## What each rule costs

`golyze run --no-cache --timing` prints what each rule costs to stderr, after the findings:

```text
times for 102 of 102 packages

rule                            cpu    elapsed  saved if off
nilnesserr/nilness-error      121ms      417ms         121ms
govet/printf                   56ms      112ms          56ms
...
219 more (-v lists them)      838ms     1222ms

linter             cpu    elapsed  saved if off
staticcheck      817ms     1117ms        1285ms
govet            301ms      541ms         603ms
...

shared by several rules        cpu    elapsed         rules
buildir                      364ms     1047ms            53
...
```

Only packages that golyze analyzes have times. Results from the [cache](cli.md#cache) have none, so the first line says how many packages the times are for, and `--no-cache` analyzes them all. The times include what rules do on dependencies to learn facts about them.

- `cpu` is the CPU time summed over the packages. It includes the goroutines a rule starts, which are sampled every 10ms and so only roughly known when they take less than 100ms.
- `elapsed` is the time from start to end, summed over the packages. A rule that waits, for example for a process or a lock, shows only here. On a busy machine it can be several times `cpu`.
- `saved if off` is the CPU time of the rule and of everything that no other rule needs. What it shares is in the last table instead, and is saved only when every rule that needs it is off. In the table of linters, it is for turning off all rules of the linter.

`saved if off` is an estimate. The time the garbage collector takes for a rule is not in it, and a rule can prepare something that the next one then has to prepare itself. To know, compare the CPU time of two runs, with and without the rule.

A table has the 8 rows with the most `cpu` and the 2 others with the most `elapsed`; `-v` prints them all. With `--new`, the times are those of the run on the working tree, not of the one on the state before the change; with `--fix`, those of the run before the fixes. The output is for people and can change.

## Slow runs

When the type check of a package, or a rule on it, has not returned after 10 seconds, `golyze run` says so on standard error and keeps waiting. It sets no time limit:

```text
golyze: the type check has been running on example.com/shop/token for 10s
```

The type checker of Go does not end on some invalid code, such as `unsafe.Sizeof` of a generic type that contains itself with a growing type argument, and `go build` does not end on it either. Fix the code of the named package, then run golyze again.

A run that takes longer than 10 seconds also says how far it is, after 10, 20 and 40 seconds and then every 30 seconds:

```text
golyze: 1204 of 5120 packages done after 20s, dependencies included
```

At its end it names up to three rules that cost most, and what turning each off would save:

```text
golyze: this run took 2m36s; about the CPU time that turning a rule off saves: local/wastedassign 2m18s, local/contextcheck 55s; golyze run --no-cache --timing shows what each rule costs
```

golyze starts to measure after 5 seconds, and only on 50 packages or more, so that short runs do not pay for it. The costs are therefore those of the later part of the run, without the goroutines that a rule starts. A rule is named only when the run would be about 5% shorter without it, so none is when most of the time went into loading the packages. [`--timing`](#what-each-rule-costs) measures the whole run.

A run that needs more memory than it may use spends its time freeing it. golyze takes up to half of the memory of the machine, and at least 3 GiB. In a container with a memory limit, it takes up to 75% of that instead. The processes of one run share that, such as the one that lints the code before the change for `--new`. When that is not enough, a run of more than 5 seconds says so:

```text
golyze: slow: 54% of the CPU time went into freeing memory, because the run needs more than the 6.8 GiB it may use; GOGC=off with GOMEMLIMIT=<n>GiB gives it more
```

In a small container the line says instead that a container with a higher memory limit gives it more.

With `GOGC` or `GOMEMLIMIT` set, golyze leaves both as they are and prints no such line.

All of these lines go to stderr, whatever `--format` says, and can change.

## Single files

For a named Go or assembly (`.s`) file, golyze loads the file's whole package, so names declared in its other files resolve, and reports the findings in that file only, apart from [errors that keep it from being checked](#code-that-does-not-compile). What the file breaks elsewhere, such as a caller in another package, is not reported.

A hook can pass the files of the module that it edited, since the run exits 0 when it skips one for a reason in this table. A deleted file, or one of [another module](#what-a-run-leaves-out), is a usage error.

| Named file | Linted |
|---|---|
| Ignored, excluded from the build, or part of a Go rule under `.golyze/rules` | No |
| Neither a Go nor an assembly file | No |
| Generated | A Go file is not, and an [assembly file](configuration.md#files) is |
| An assembly file in a directory without Go files | No |
| In `testdata`, or in another directory that `./...` skips | Yes, together with its directory. Leave fixtures out in the hook when they are not to compile |

When nothing is left to lint, the [last line](cli.md#output-formats) says why:

```console
$ golyze run README.md
golyze: pass: nothing to lint: README.md is not a Go file
```

## What a run leaves out

**Other builds.** `golyze run` checks one build, or those in [`builds`](configuration.md#files). A file that none of them includes, for example after a `//go:build` line was added to it, is not linted. Only `golyze run --new` says so for a file that the change touches, apart from [a directory without any other file](#targets) that is a target. golyze reads only the files on disk: a run fails with exit code 2 when `-overlay` in `GOFLAGS` replaces one that it would check.

**Other modules.** A module below the current one is not linted either. After a target with `...`, or none, the last line names the modules that the target would cover without their `go.mod`, also those inside another one that is named, and the exit code does not change. After the target `work`, it names those below the directory of the `go.work` file, and `.` for that directory itself, that the file does not use:

```console
$ golyze run
golyze: pass: 0 findings in 1 package; not linted: 1 other module (sub)
```

- **To lint such a module**, run golyze in it, as in `(cd sub && golyze run)`. Its files and directories are targets only [in a `go.work` workspace](configuration.md#several-modules). Without one, naming them is a usage error. Below a `go.work` file that does not use the module, add it with `go work use ./sub`, or run `(cd sub && GOWORK=off golyze run)`.
- **Modules that are not named** are those in `testdata`, `vendor`, a directory that starts with `.` or `_`, one that an `ignore` directive leaves out, or the module cache of the `go` command. Where the directory of the `go.work` file has no `go.mod` for such a directive, those in `node_modules` and in other Git repositories without a module of the workspace are not named either. Of more than three, the line has the number and the first three.
- **With `--new`,** the line has all of those with a Go file, assembly file or `go.mod` that the change added, edited or removed, before the others: `not linted: 1 changed module (sub), 4 other modules (a, b, c, ...)`. Run golyze in each changed one too.

**What functions of other modules do.** Some built-in rules look at what a called function does in its body: whether it passes its arguments on to `fmt.Printf`, has no side effect, takes arguments in pairs, or never returns. golyze reads the bodies of the functions that your code calls for that, in every module. Of two functions in another module that call each other, it does not find this out. The last line does not say so.

**Directories that go cannot import.** go cannot import a package from a directory whose name cannot be in an import path, such as one with a space, `[` or a letter outside of ASCII, and golyze cannot lint it. After a target with `...`, the last line names these directories too, apart from those without a file to lint, and the exit code does not change:

```console
$ golyze run
golyze: pass: 0 findings in 1 package; not linted: 1 directory that go cannot import (a b)
```

A target that names such a directory, such as `./a b` or `./a b/...`, or a file in it that would be linted elsewhere, is a usage error:

```console
$ golyze run './a b'
golyze: ./a b matches no packages: malformed import path "example.com/m/a b": invalid char ' '
golyze: error: the run did not finish
```

## Code that does not compile

Most rules cannot run on a package that does not compile, that imports one that did not parse, or that uses what another one declares with a type that does not exist. The last line names those packages, since more findings can appear in them once the errors are fixed, and the exit code does not change:

```console
$ golyze run
a/b.go:4:9: error: cannot use "s" (untyped string constant) as int value in return statement (golyze/typecheck)
golyze: fail: 1 error in 1 package; not analyzed because of errors: 1 package (a)
```

It says `tests of a` when the errors leave out only test files, such as those of the package `a_test`. A package whose files are all in `ignores` is not named. Of more than three, the line has the number and the first three, and the `json` format has all of them in [`NotAnalyzed`](cli.md#the-outcome).

What golyze reports as a `golyze/typecheck` finding depends on the reason:

- **The package does not type-check:** its errors. When you named only a file, those in the other files of its package are reported too, since they keep the named file from being checked.

  Lines below an undefined name can say that a file which build constraints leave out declares it, with the constraint. Where build tags are all that is missing, one also says how to set them:

  ```text
  app/app.go:5:26: error: undefined: fx.Retention (golyze/typecheck)
  	fx/fx.go declares Retention, but //go:build test_dep leaves it out of this build
  	next: set `builds: { default: { tags: [test_dep] } }` in .golyze.yaml, or run golyze with GOFLAGS=-tags=test_dep
  ```

  `next:` comes once for each set of tags. For another system there is only the line with the file: write the declaration for this system too, or run golyze with that `GOOS`.
- **It uses what another package declares with a type that does not exist:** the first such use, with the package to fix. The package can have no error of its own, or only false ones that come from the missing type. When it has errors of its own too, golyze reports only those.
- **A package that it imports, or one that the declarations of that package need, has a syntax error and is not in the targets:** the error, with the package that has it, at each import that leads to it. In the targets, the package reports the error itself, also with `--new`, where the targets of the command count, not the whole module that golyze lints. golyze does not read the function bodies of most dependencies, so it does not see the errors in them, nor in a package that only they use.
- **The same with a type error:** the finding is at the same imports, and golyze still analyzes the importer. golyze does not see an import that nothing uses in such a package, which takes the function bodies to tell. With `--new` and a path, it reports such an error only for a package of another module.
- **An import cycle:** each import of the cycle in the targets, with the packages in order. When all of those packages are outside the targets, for example in a module that `replace` takes from a directory, the finding is at the import in a target that leads to them.
- **The go command refuses to build it:** the go command's message. The first of these is reported at each place that imports the package. Of the others, which are reported in a target, go names one in a package at a time:
  - an import that it cannot build, such as of a module that `go.mod` does not require;
  - the import of a program;
  - the import of an internal package;
  - a `//go:embed` pattern that matches no file, or a file that go does not embed, such as one behind a symbolic link;
  - a package that is imported in two spellings, such as `example.com/m/util` and `example.com/m/Util`;
  - a `#cgo` line that is not valid;
  - what is wrong with the package as a whole, at a package clause: C, C++, Objective-C or Fortran files without a file that imports `"C"`, two file names that differ only in letter case, or the name of a file or directory that starts with a character such as `+`.

  When the package that go refuses is not in the targets, for example in a module that `replace` takes from a directory, the finding is at each import in a target that leads to it, and names the package. A target that golyze reports says it itself, as with a syntax error.
- **Only `go build` or `go test` refuses it,** in a target. golyze then still analyzes the package:
  - a `//go:embed` directive without the import of `embed`, or on something that it cannot fill, such as a `string` when the patterns name several files;
  - a wrong `//go:linkname` directive;
  - a `//go:debug` line that has no `key=value`, comes twice, or names a setting that the installed Go does not have, or not any more with this value;
  - a function without a body in a package with only Go files;
  - a file in Go's assembly language in a package that uses cgo;
  - a test, benchmark, fuzz test or `TestMain` with a wrong signature, or a second `TestMain` in the external test package.

**Not reported** is an error that only the assembler finds in a `.s` file, where `go build` stops. golyze checks these files only with rules, such as `govet/asmdecl`.

A use of a missing type in a generated file or a file in `ignores` is reported only when the package has no other, so that the package is not left out silently. Nothing is reported when `ignores` matches all of its files.

## Packages that use cgo

When the C compiler or cgo fails on a package, for example because a C header is not installed, golyze reports what it says as a `golyze/typecheck` finding. It lints the other packages, apart from those that depend on the C code of this one: a package that uses its C types or constants, or a constant, or a variable declared without a type, that comes from the size of such a type.

- **One file at a time:** cgo stops at the first file that fails, so an error in another file of the package can show up once that one is fixed.
- **Every run tries again,** so nothing is left in the cache once the header is there.
- **pkg-config and flags:** the same holds when `pkg-config --cflags` fails, for example because a library is not installed, and when the go command refuses a flag that a `#cgo` line or pkg-config gives to the C compiler. The finding is then at `import "C"`:

  ```text
  p/p.go:4:8: error: cgo: pkg-config: Package nosuchlib was not found in the pkg-config search path. (golyze/typecheck)
  ```

- **Generated code that does not compile:** cgo can also succeed and generate such Go code, for example from an `//export` of a generic function. golyze reports the first such error in your file, where the parameter is declared, or else at `import "C"`, unless the package has another error.

**Not reported** are an error in a `.c` file, a library that is missing, a `pkg-config --libs` that fails and a refused flag for the linker or the C++ compiler, because the Go code can be checked without them. It cannot when only the go command may run cgo on the package: the go command also builds the C code, so such an error is then one of the package. Only the go command may run cgo:

- with `CGO_CFLAGS_DISALLOW` or `CGO_CPPFLAGS_DISALLOW`;
- with a flag that `CGO_CFLAGS_ALLOW` or `CGO_CPPFLAGS_ALLOW` permits.

## Rules that are not needed

A rule whose [premise](custom-rules.md#premises) does not hold in a module reports nothing there, and `golyze run` says so on stderr, also with `--new` and `--fix --diff`. The exit code does not change.

- **In the `json` format**, `NotNeeded` lists the same, and is left out when there is none. `Removable` tells whether the line proposes removing the rule.
- **`--new`** judges the premise for the code before the change by the current `go.mod` too, as it judges it by the current configuration. A change that makes a premise hold, such as a new requirement, therefore adds no findings of unchanged code.
