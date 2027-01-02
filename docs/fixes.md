# Fixes

Many rules offer a fix with a finding. `golyze run --fix` applies the safe ones, and reports the findings that are left:

```console
$ golyze run --fix
a.go:5:12: fixed: use log.Print (local/oldlog)
b.go:9:2: error: unchecked error (local/errcheck)
2 more findings can be fixed with --fix-suggestions
golyze: fail: 1 error in 2 packages
```

`golyze run --fix-suggestions` also applies the ones that may change what the code does, so look at the result. With `--diff`, either flag prints the changes and writes no file:

```console
$ golyze run --fix --diff
--- a/internal/api/client.go
+++ b/internal/api/client.go
@@ -2,6 +2,6 @@
 
 import "encoding/json"
 
-func Encode(v interface{}) ([]byte, error) {
+func Encode(v any) ([]byte, error) {
 	return json.Marshal(v)
 }
golyze: pass: 0 findings in 1 package
```

A rule's fixes are safe or suggestions as a whole. [Which ones are safe](configuration.md#fixes) is built in, and `.golyze.yaml` can change it.

- **Comments:** a fix can delete a comment along with the code that it replaces. A line on stderr gives each one, so that you can write it again. The same goes for the comments of an import that golyze removes because the fixes left it unused. There is none for a comment that the finding is about, such as an outdated `// +build` line.
- **Field order:** golyze leaves out a fix of `govet/fieldalignment` when a literal without field names, such as `limit{3, 1000, 5}`, could give its values to other fields afterwards. That is so when the package has such a literal of the struct, when a file that the build or `ignores` leaves out can have one, and when another package can write one because every field is exported. A line on stderr says which. In the first case, the fix is made once the literal has field names.
- **Buffers:** `staticcheck/S1030` proposes `buf.Bytes()` for `[]byte(buf.String())`, which is no copy: it changes with the buffer. golyze offers that fix only for a buffer that the function declares and does not use afterwards. The finding stays.
- **Advice:** a suggested fix without edits is no fix, and golyze does not print it.
- **Formatting:** a file that `gofmt` accepts stays so, unless `gofmt` would sort another import under a `//golyze:ignore`. One with `\r\n` at the end of every line counts as accepted when only they are in the way, and keeps them. Other files are not reformatted: a fix that adds or removes blank lines keeps the indentation of the code, but the lines that another fix writes can lack theirs. Added lines end as those around them.
- **Writing:** each file is replaced as a whole, and only after golyze made sure that it can write all of them and that none changed while it ran. Otherwise it writes none and exits with code 2. The same goes for a finding from the [cache](cli.md#cache) that is about another text of its file, which can happen when a file was replaced by one with the same size and modification time. Run the command again with `--no-cache` then. A golyze that is killed with `SIGKILL` while it writes can leave files named `.golyze-fix-…`, which you can delete. The next fix in that directory removes those that are over an hour old.
- **Exit codes** are those of `golyze run` for the findings that are left: 0 when everything was fixed.

What was fixed comes before the findings, one line each. The position is the one that the finding had when it was fixed, so earlier fixes in the file can have moved it. A fix that a later one undid is not listed. `--max-diagnostics` limits these lines apart from the findings, and the `json` format lists them in `Fixed`, in the form of `Issues`.

In the `text` format, a line before the last one counts those that `--fix` can fix; with `--fix`, those that `--fix-suggestions` can. With `--new`, the line is there only with `--fix`, and counts only the new findings.

With `--diff`:

- **Output:** stdout has the diff and then the [last line](cli.md#output-formats), in the `text` form whatever `--format` says. The other lines of `--new` go to stderr, and `--max-diagnostics` does not shorten the diff.
- **As a patch:** `git apply` accepts the last line, so `golyze run --fix --diff | git apply -p1` works in the directory that golyze ran in, and gives the files that `--fix` writes. The files have to be below that directory, so run it at the root of the module, or with `./...` for those below. golyze says so on stderr when one is not.
- **Exit codes** are those of `golyze run` without the flags, since nothing is fixed.

## Fix old findings

With `--recorded`, `--fix` and `--fix-suggestions` also fix what the [baseline](cli-run.md#with-a-baseline) has. Narrow it with `--rules` and paths, and then take what is gone out of the record:

```console
$ golyze run --fix --recorded --rules modernize/any ./api/...
api/api.go:6:15: fixed: any: interface{} can be replaced by any (modernize/any)
to take what was fixed out of the record, run: golyze baseline update --rules modernize/any './api/...'
golyze: pass: 0 findings in 1 package; only modernize/any
$ golyze baseline update --rules modernize/any './api/...'
modernize/any: 1 fewer
golyze: pass: the record matches the code
```

`--recorded` does not go with `--new`.

## What is not fixed

golyze fixes the findings at `warning` and `error` that the run would report. It does not fix those that are:

- suppressed, in generated Go files or under `ignores`;
- in the [baseline](cli-run.md#with-a-baseline), unless `--recorded` is there;
- older than the change, with `--new`.

It also leaves out a fix that edits one of these files:

- a generated Go file, or one under `ignores`;
- a file of another package;
- a file that the targets do not name, when the targets are files;
- a file of another module, vendored ones included;
- a file that is a symbolic link, or that one in another package leads to;
- a file of a module that `go.work` names by a symbolic link;
- a file that imports `"C"`.

A line on stderr names the rule, the first places and the reason when golyze leaves out a fix that the flags ask for.

**Renamed declarations.** The baseline counts by declaration. When a fix renames one, the findings that the baseline had for it are not fixed in that run, but are reported from then on, and the next `--fix` fixes them. [`golyze baseline update`](cli-baseline-update.md) keeps them in the baseline.

**Suppressions.** A fix never makes a `//golyze:ignore` cover other code. An import that it adds gets a declaration of its own where the comment would cover it. A fix that cannot keep to this is left out. Its finding stays reported, and golyze does not count it as one that `--fix` can apply. Examples are a fix that:

- removes the code below a comment and leaves the comment;
- rewrites code under a comment and removes code elsewhere in the file, which it could move under the comment.

**Imports.** golyze removes an import that the fixes left unused, and adds one of the standard library that they need. A fix never makes a file import a package twice, which [`staticcheck/ST1019`](rules.md) reports:

- One that would, as when a parameter hides the name of the import that the file has, is left out, and golyze does not count it as one that `--fix` can apply.
- Of two fixes that would do so together, the second waits for the next pass.
- When a fix leaves an import to golyze and the file has that package under another name, golyze adds none, so the fixed code does not type-check and the fix is left out as below.
- Blank imports do not count.

**Fixes that break the code.** When fixes break a package that type-checked before, or a package of the run that imports it, golyze leaves out what is at fault and applies the rest. The findings are reported as usual, and a line on stderr gives the first error that the code has with the fixes:

- **In code that one fix wrote,** that fix is at fault, and the line names the place of its finding.
- **Elsewhere,** it is every fix of the rule at fault in the package, and the line names the rule and the package. Its error is one of that package, or else of one that it imports or that imports it.

A fix that adds a use of a standard library symbol newer than the file's Go version, as the `go` line of `go.mod` or a build constraint sets it, breaks the code too, since that Go release cannot build it. A use that the file already had holds no fix back.

Packages that the run leaves out, because the targets do not name them or the build tags exclude them, are not checked.

## Several passes

The same edit from two fixes, such as an added import, is made once. Of fixes that overlap or touch otherwise, one is applied. golyze then lints the new code and applies what it finds there, ten times at most.

- **When fixes are left after that,** a line on stderr says to run the command again.
- **When fixes undo each other,** as two checks that contradict each other do, golyze stops instead. A line on stderr names their rules, the file and the lines to change by hand, and another run changes nothing there.
- **Each pass reads the configuration too,** so `--config` has to name a file and not a pipe.
