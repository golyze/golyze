# Adopt an analyzer

An analyzer can start working while old code still breaks it. This page takes [errcheck](https://github.com/kisielk/errcheck), which reports errors that nobody checks, from the first look to the end. The pages it links to have the details of each step.

## Add it

[`golyze rule add`](cli-rule-add.md) puts the analyzer into `.golyze/rules/`, a Go module of its own:

```console
$ golyze rule add github.com/kisielk/errcheck/errcheck
added errcheck.Analyzer v1.30.0 to .golyze/rules/rules.go
next: add local/errcheck: shadow under rules in .golyze.yaml
```

From then on, golyze needs Go 1.27 or later to build the rule. The `go` command downloads it by itself, but not after `actions/setup-go`: in CI, set [`GOTOOLCHAIN: auto`](getting-started.md#run-it-in-ci) for the step that runs golyze.

## Look at what it finds

At `shadow`, a rule fails nothing. [`golyze rule sample`](cli-rule-sample.md) prints its findings with their code, to judge whether they are worth fixing:

```console
$ golyze rule sample local/errcheck
api/api.go:13:9: local/errcheck: unchecked error
        w.Write([]byte("ok"))
    }
...
4 of 4 findings, 0 judged
```

## Turn it on

[Set the rule to `error`](configuration.md#turn-on-a-rule-that-old-code-breaks) in `.golyze.yaml`, and record the old findings in the [baseline](configuration.md#old-findings), one file for each rule:

```console
$ golyze baseline update
local/errcheck: 4 more
golyze: pass: the record matches the code
$ golyze run
golyze: pass: 0 findings in 2 packages; 4 in the baseline not shown
```

## Go on with your work

From now on, new code has to follow the rule. A change that fixes an old finding lowers the record with [`golyze baseline update`](cli-baseline-update.md), which refuses to record what the change wrote:

```console
$ golyze baseline update
store/store.go:24:14: error: unchecked error (local/errcheck)
	not recorded, since the code is new or edited since origin/main
	next: fix the code, or add a //golyze:ignore comment with a reason
local/errcheck: 1 fewer
golyze: fail: 1 finding was not recorded
```

## Finish it

[`golyze baseline`](cli-baseline.md) lists what is left of each rule, and with `--findings` where. When the analyzer offers fixes, [`--recorded`](fixes.md#fix-old-findings) applies them to old findings too:

```sh
golyze baseline --rules local/errcheck                 # how many in which directory
golyze baseline --rules local/errcheck --findings api/... # each with its line
golyze run --rules local/errcheck --fix-suggestions --recorded api/...
golyze baseline update
```

When the file of a rule is gone, all of the code follows it, except where `golyze baseline update --drop-off-rules` dropped the record of files where the rule is off.

## Move it to `go test`, or keep it

A rule with nothing left can stay in golyze or move to a `go.vet` file. [`golyze rule held local/errcheck`](cli-rule-held.md) lists what golyze holds back of it because of comments and `.golyze.yaml`, which the file does not know. The Go code of the rule stays the same:

```text
// go.vet
enable ./... example.com/shop/rules.Analyzers[errcheck]
```

```console
$ GOEXPERIMENT=vetfiles go test ./...
?   	example.com/shop/api	[no test files]
# example.com/shop/store [example.com/shop/store.test]
store/store.go:8:11: unchecked error
go.vet:1:1: 	from analyzer "errcheck" (example.com/shop/rules.Analyzers[errcheck]), enabled here
FAIL	example.com/shop/store [build failed]
FAIL
```

For now, Go reads these files only with `GOEXPERIMENT=vetfiles` set, and a `go mod tidy` without it removes the rules from `go.mod` again. Most repositories should wait with this step until the experiment is over. [Move a rule to a go.vet file](custom-rules.md#move-a-rule-to-a-govet-file) has the commands, what to do about findings that come back, and which analyzers cannot move, since `go test` lets none open files by itself.

