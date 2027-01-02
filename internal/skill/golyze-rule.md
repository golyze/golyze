---
name: golyze-rule
description: Turn a convention of the repository into a golyze rule. Use when asked to write or improve a lint rule, or to find what a linter could check in AGENTS.md or CLAUDE.md.
---

# Write a golyze rule

The user decides which rules the repository has. Propose a rule, wait for the answer, and write only what they agreed to. When they asked for one exact rule, that is the answer: start at step 2. A rule that is already at `warning` or `error` is different: show the user what you would change in it, and ask, before you edit it.

Without a `.golyze.yaml`, golyze is not set up here. Ask the user about that first: `golyze init` does it.

## 1. Propose

Read `AGENTS.md` and `CLAUDE.md`, and sort every convention in them:

- **A built-in rule checks it.** Search the list that `golyze rule list` prints for words of the convention, and see with `golyze explain <rule>` whether the rule is on here. If it is off, propose to turn it on.
- **The code alone shows a violation**, without judgment: a candidate for a rule. So is a banned function or type, although `forbidigo` can ban it too: all bans of `forbidigo` share one ID and one level.
- **Anything else**, such as good names or how to commit, stays in the document.

For each candidate, tell the user:

- what the rule reports, with the places in this repository;
- what stays allowed, such as the package that wraps the banned function;
- whether it is a published analyzer or one to write.

A rule made from a single bug seldom finds another: propose one only for what comes up again.

Then stop, and change no file until the user answers.

## 2. Choose the kind

- **A published analyzer**, when one exists for the convention: most linters for Go offer one.
- **A rule in Go** that you write can check anything: names, types, control flow, several files of a package.

`golyze run` builds and runs the code of both. If `.golyze/rules/` already has rules at `warning` or `error`, ask before you change one of them.

## 3. Write or add it

Each way ends with the line for `.golyze.yaml`, which step 4 adds.

### A published analyzer

```sh
golyze rule add <package>
```

`<package>` is an import path such as `github.com/kisielk/errcheck/errcheck`, with `@version` behind it for one that is not the newest. The command adds the analyzer to the Go module in `.golyze/rules/`, which it creates when needed. It takes several packages at once. With exit code 2 it did not add all of them, and stderr says why not for each:

- The package is not the one with the analyzer. Take one of the packages it lists.
- The analyzer needs arguments, or there are several. Ask the user which settings they want where that changes what is reported, and write what the message shows.
- golyze cannot build the rules with the package, because golyze's own copy of `honnef.co/go/tools` leaves out what it needs. No `go` command in `.golyze/rules/` changes that, so do not add it by hand.

`options` in `.golyze.yaml` set each flag of the analyzer once. A flag that reads one value each time it is set, such as `alias` of importas and `p` of forbidigo, takes `"a,b"` as one value, and the run passes without checking either. Set several values in an `init` function in `.golyze/rules/`, with `Analyzer.Flags.Set` once for each, on the analyzer that the list has. Then see each value report code that breaks it.

A line such as `downgraded github.com/kisielk/errcheck v1.30.0 => v1.8.0` means that the package changed a version that the rules had already, which can change what their analyzers report. Tell the user.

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
- Report each finding at a position in a Go file, or in the assembly file (`.s`) that it is about. One without a position, or in another file, is left out of `golyze run` at `shadow`, where only `golyze rule sample <rule>` and `golyze rule stats` name it on stderr, and fails the run at `warning` or `error`.
- Keep nothing in package variables: golyze skips packages whose results it has, and runs a rule that does on one package at a time, which `golyze run -v` says.

## 4. Try it at shadow

Add the rule to `.golyze.yaml` at the level `shadow`, and turn it off where it does not apply:

```yaml
rules:
  local/no_time_now: shadow
overrides:
  - files: ["clock/**"]
    rules:
      local/no_time_now: off
```

`golyze run` checks the rule but does not list what it finds. `golyze rule sample local/no_time_now` does, for the findings to read: 30 of them, or all when there are fewer. Read each in the code, judge whether it is worth fixing, and record that, with the line that the sample prints:

```sh
golyze feedback local/no_time_now internal/db/db.go:42 --useful
golyze feedback local/no_time_now internal/db/db.go:97 --not-useful --reason "a test fixes the clock here"
```

Judge every one that the sample lists and has not marked, since a choice of which to record would skew the share. A second judgment of a finding does not replace the first: to correct one, delete its file, which the command names. Commit the files in `.golyze/feedback/` with the rule. When findings are not worth fixing, narrow the rule or add an override, and judge the sample again, since a changed rule ends the judgments from before.

The sample and the judgments count one finding of the rule for each line of code. `golyze run` lists all of them from `warning` on, so it can list more, and at `shadow` only the `json` output has them.

## 5. Report and ask

Leave the rule at `shadow`. `golyze rule stats local/no_time_now` counts the judgments, prints why findings are not useful, and names the rule when more than 10% of the judged ones are not. It also says how many judgments a change of the rules ended, whichever rule was edited, until their findings are judged again. Tell the user how many findings it has, how many are worth fixing and why the others are not, and ask about:

- **The level.** Propose `error` or `warning` only when most findings are worth fixing. Otherwise propose to narrow or drop the rule.
- **Whether it is only about style.** If so, propose `style: true` next to its level. `golyze rule demote` can then lower the rule when people keep judging it as not useful. Never propose it for a rule about correctness or security.
- **CI**, when this is the first Go rule here. golyze builds it with Go 1.27 or later, which the `go` command does not download after `actions/setup-go`. Propose `GOTOOLCHAIN: auto` under `env` of each step that runs golyze, if it is not there.
- **The findings that exist.** Either you fix them, or, after the level is raised, you record them with `golyze baseline update`, which also refuses those in code that you wrote.
- **The text in `AGENTS.md`.** Once the rule is at `warning` or `error`, its message says the same at the right moment, so propose to remove the convention there.

Do each only after the user agreed to it. From `warning` on, a change to what the rule finds, to its level or to its files is theirs to decide, as `golyze skill get golyze` says.
