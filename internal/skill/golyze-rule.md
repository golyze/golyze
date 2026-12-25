---
name: golyze-rule
description: Turn a convention of the repository into a golyze rule. Use when asked to write or improve a lint rule, or to find what a linter could check in AGENTS.md or CLAUDE.md.
---

# Write a golyze rule

The user decides which rules the repository has. Propose a rule, wait for the answer, and write only what they agreed to. When they asked for one exact rule, that is the answer: start at step 2. A rule that is already at `warning` or `error` is different: show the user what you would change in it, and ask, before you edit it.

Without a `golyze.yaml`, golyze is not set up here. Ask the user about that first: `golyze init` does it.

## 1. Propose

Read `AGENTS.md` and `CLAUDE.md`, and sort every convention in them:

- **A built-in rule checks it.** Search the list that `golyze rule list` prints for words of the convention, and see with `golyze explain <rule>` whether the rule is on here. If it is off, propose to turn it on.
- **The code alone shows a violation**, without judgment: a candidate for a rule. So is a banned function or type, although `forbidigo` can ban it too: all bans of `forbidigo` share one ID and one level.
- **Anything else**, such as good names or how to commit, stays in the document.

For each candidate, tell the user:

- what the rule reports, with the places in this repository;
- what stays allowed, such as the package that wraps the banned function;
- whether it is a published analyzer, a rule in Go or a pattern rule.

A rule made from a single bug seldom finds another: propose one only for what comes up again.

Then stop, and change no file until the user answers.

## 2. Choose the kind

- **A published analyzer**, when one exists for the convention: most linters for Go offer one.
- **A rule in Go** can check anything: names, types, control flow, several files of a package.
- **A pattern rule** is a YAML file for a banned call, type or shape of code, with conditions on types. It needs no build.

`golyze run` builds and runs the code of the first two. If `.golyze/rules/` already has rules at `warning` or `error`, a change to it needs an approval, so ask first.

## 3. Write or add it

Each way ends with the line for `golyze.yaml`, which step 4 adds.

### A published analyzer

```sh
golyze rule add <package> ...
```

`<package>` is an import path such as `github.com/kisielk/errcheck/errcheck`, with `@version` behind it for one that is not the newest. The command adds the analyzer to the Go module in `.golyze/rules/`, which it creates when needed. It takes several packages at once. With exit code 2 it did not add all of them, and stderr says why not for each:

- The package is not the one with the analyzer. Take one of the packages it lists.
- The analyzer needs arguments, or there are several. Ask the user which settings they want where that changes what is reported, and write what the message shows.

golyze has no list of linters. Look for the package in the documentation of the linter, and do not guess a path.

### A rule in Go

```sh
golyze rule new <name>
```

The name has lower-case letters, digits and `_`, and the ID is `local/<name>`. The command writes a rule that reports calls of `time.Now`, a test, and its examples in `testdata`, and prints where they are. Edit the examples first, then the rule, until the test passes:

- In the examples, a comment `// want "part of the message"` marks each line to report. Put in each form that the rule has to find, and without a comment what to write instead and the most similar code that is fine.
- Run `go test ./...` in `.golyze/rules/`, as the command prints it. With a `go.work` file in the repository it needs `GOWORK=off`.
- Compare types and functions by what they are, as the example does with `typeutil.StaticCallee`, not by the text of the code: a file can import a package by another name.
- Say in the message what to write instead.
- Report each finding at a position in a Go file. One without a position, or in another file, is left out of `golyze run` at `shadow`, where only `golyze rule sample <rule>` and `golyze rule stats` name it on stderr, and fails the run at `warning` or `error`.
- Keep nothing in package variables: golyze checks several packages at once and skips those whose results it has.

### A pattern rule

Write `.golyze/rules/<name>.yaml`. The file name is the ID, here `local/no-time-now`:

```yaml
# .golyze/rules/no-time-now.yaml
message: Do not call time.Now.
hint: Use clock.Now so tests can control time.
pattern: time.Now()
examples:
  invalid: ["func f() { _ = time.Now() }"]
  valid: ["func f() { _ = time.Unix(0, 0) }"]
```

```sh
golyze rule test
golyze rule try .golyze/rules/no-time-now.yaml internal/db/db.go
```

Edit it until `golyze rule test` passes and `golyze rule try` reports what it should in a file of the repository. It prints `file:line:column: message` for each match, or says that the rule matches nothing, and exits with 0 either way: read the output, not the exit code. Exit code 2 means that the rule or the file cannot be read.

- The pattern is Go code. `$x` stands for one expression, statement or type, `$*args` for any number of arguments or statements, and `$_` and `$*_` for the same without a name. In a string, a rune literal or a comment of a pattern, `$` is plain text.
- `time.Now()` matches only calls. `time.Now` also matches the function passed on as a value.
- `"Timeout: $_"`, in quotes, matches a key and its value in a composite literal. `not-has` with it finds a literal that leaves the field out.
- `hint` says what to write instead.
- Under `invalid`, put each form that the rule has to find. Under `valid`, put what to write instead, and the most similar code that is fine.
- When a pattern does not match, `golyze rule ast internal/db/db.go:6` shows how golyze sees that line, with the names for `object`. `object` takes import paths (`path/filepath.Glob`, not `filepath.Glob`), and methods as `(os.File).Close`, with the type that declares them. `implements` and `assignable-to` take import paths too (`net/http.Handler`), and `golyze run` says on stderr when it cannot find such a type.

## 4. Try it at shadow

Add the rule to `golyze.yaml` at the level `shadow`, and turn it off where it does not apply:

```yaml
rules:
  local/no-time-now: shadow
overrides:
  - files: ["clock/**"]
    rules:
      local/no-time-now: off
```

`golyze run` checks the rule but does not list what it finds. `golyze rule sample local/no-time-now` does, for the findings to read: 30 of them, or all when there are fewer. Read each in the code, judge whether it is worth fixing, and record that, with the line that the sample prints:

```sh
golyze feedback local/no-time-now internal/db/db.go:42 --useful
golyze feedback local/no-time-now internal/db/db.go:97 --not-useful --reason "a test fixes the clock here"
```

Judge every one that the sample lists and has not marked, since a choice of which to record would skew the share. The files in `.golyze/feedback/` need no approval: commit them with the rule. When findings are not worth fixing, narrow the rule or add an override, and judge the sample again, since a changed rule ends the judgments from before. At `shadow`, a change to the rule file needs no approval. If `golyze run` reports an override as not approved, ask the user.

At `shadow`, the rule hides no other finding, and all of its findings are in the `json` output. From `warning` on, golyze keeps one finding for each line, one of the highest level there, so `golyze run` can list fewer of yours.

## 5. Report and ask

Leave the rule at `shadow`. `golyze rule stats local/no-time-now` counts the judgments, prints why findings are not useful, and names the rule when more than 10% of the judged ones are not. Tell the user how many findings it has, how many are worth fixing and why the others are not, and ask about:

- **The level.** Propose `error` or `warning` only when most findings are worth fixing. Otherwise propose to narrow or drop the rule.
- **Whether it is only about style.** If so, propose `style: true`, in the file of a pattern rule or next to the level of a Go rule. `golyze rule demote` can then lower the rule when people keep judging it as not useful. Never propose it for a rule about correctness or security. Add it while the rule is at `shadow`: on a recorded rule at `warning` or `error`, golyze reports the mark until the user approves it.
- **The findings that exist.** Either you fix them, or, after the level is raised, the user has them recorded with `golyze baseline record --rules local/no-time-now`.
- **The text in `AGENTS.md`.** Once the rule is at `warning` or `error`, its message says the same at the right moment, so propose to remove the convention there.

Do each only after the user agreed to it. From `warning` on, a change to what the rule finds, to its level or to its files needs their approval, as `golyze skill get golyze` says.
