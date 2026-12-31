# What golyze reports

A rule can find something in your code that golyze does not print. This page follows a finding from the rule to the output, and says where it can stop on the way:

1. [The rule is on](#the-rule-is-on) for the file, at a level that is shown.
2. [The file is checked](#the-file-is-checked).
3. [No comment suppresses the finding](#no-comment-suppresses-it).
4. [The finding is not an old one](#it-is-not-an-old-one) that you chose to leave for later.

What passes all four is printed. At the level `error`, it also fails the run.

## The rule is on

Without a configuration, the rules of the preset `golyze:recommended` are on. `.golyze.yaml` turns on others, by [preset](configuration.md#presets) or by their ID, each at a [level](configuration.md#rules):

| Level | Use it for |
|---|---|
| `error` | A mistake that nobody should add. It fails the run |
| `warning` | Advice. It is printed, and the run passes |
| `shadow` | A rule that you are trying out. `golyze run` does not print it, and [`golyze rule sample`](cli-rule-sample.md) shows what it finds |
| `off` | A rule that does not fit your code |

The level can differ from file to file. An [override](configuration.md#options-per-file) turns a rule off in tests, for example.

## The file is checked

golyze leaves out files that match a glob in [`ignores`](configuration.md#files) and generated Go files. It also checks one build at a time: on Linux, it does not see `x_windows.go`.

`golyze run` covers one module, or all of a workspace. Its [last line](cli.md#the-outcome) names other modules that it did not lint, so a `pass` says what it is about.

## No comment suppresses it

A [`//golyze:ignore`](configuration.md#suppressions) comment accepts one finding, and gives the reason:

```go
os.Remove(tmp) //golyze:ignore local/errcheck best-effort cleanup
```

Use it for code that is right although the rule reports it. When you write the same comment in many places, change the options of the rule or turn it off there instead.

## It is not an old one

When you turn on a rule, old code often breaks it in many places. golyze has two ways to report only the rest, and they work together:

| | `golyze run --new` | The baseline |
|---|---|---|
| What it leaves out | What the code had before your change | What a file in the repository records |
| How it knows | It compares your change with an earlier commit | It counts the findings of each rule in each declaration |
| What you maintain | Nothing | `.golyze/baseline/`, with [`golyze baseline update`](cli-baseline-update.md) |
| Where it fits | After an edit, and in pull requests | A run of the whole module, as on the default branch |

**Start with `--new`.** It needs no file, and is enough to keep new findings out of pull requests. [New findings](new-findings.md) says what counts as new.

**Add a baseline** when plain `golyze run` has to pass too, or when you want to see how many old findings are left and fix them step by step. [Adopt an analyzer](adopt-an-analyzer.md) shows that with one rule.

**Do without a baseline** in these cases:

- **There are only a few old findings.** Fix them, and there is nothing to maintain.
- **The rule is often wrong.** A record of wrong findings hides that. [Judge a sample](custom-rules.md#judging-what-a-rule-finds) first, then narrow the rule or turn it off.
- **You want to accept a new finding.** `golyze baseline update` refuses it, because the record is for code from before the rule. Write a comment with the reason.

## When a rule has nothing left

A rule without old findings can stay in golyze, or move to a [`go.vet` file](custom-rules.md#move-a-rule-to-a-govet-file), with which `go test` runs it. Such a file knows no comments, baseline or `.golyze.yaml`, so what golyze held back comes back there. [`golyze rule held`](cli-rule-held.md) lists it before you move the rule.

## Find out why something is not reported

| Question | Command |
|---|---|
| Is the rule on for this file, and which line says so? | [`golyze config show <file>`](cli-config-show.md) |
| Does a comment, an override or `ignores` hold findings back? | [`golyze rule held <rule>`](cli-rule-held.md) |
| Are they in the baseline? | [`golyze baseline --rules <rule> --findings`](cli-baseline.md) |
| Was everything linted? | The [last line](cli.md#the-outcome) of `golyze run` |
| What do the lines above the last one mean? | [Messages of a run](run-messages.md) |
