# `golyze baseline`

`golyze baseline` lists the old findings that are left to fix, by rule or by directory.

```console
$ golyze baseline
staticcheck/ST1003        1119
staticcheck/SA1019        1090
local/errcheck             139
$ golyze baseline --rules staticcheck/SA1019
service/...   838
common/...    145
tests/...      88
$ golyze baseline --rules staticcheck/SA1019 --findings tests/...
tests/api_test.go:12:2: error: SA1019: "io/ioutil" has been deprecated since Go 1.19 (staticcheck/SA1019)
...
88 recorded findings
```

It lints the module and lists how many [recorded findings](configuration.md#old-findings) are still in the code, most first. With one rule in `--rules`, it lists the directories directly below the module, or below the path that was given. Each is a target for the next command, with the same number: `service/...` for all below the directory, and `service` for the files directly in it.

- **`--findings`** lists the findings themselves, with file, line and message, and last their number. Of a declaration that has more than the record, it lists all, since nothing tells which are old. What the run cannot see, such as the findings of a package that does not type-check, is only counted. The findings where the rule is off or its premise does not hold and those in ignored files are counted apart from that number.
- **To fix them**, [`golyze run --fix --recorded`](fixes.md) applies the fixes that the rules offer.

- **Paths**, which mean what they do for [`golyze run`](cli-run.md#targets), and `--rules ID,...` narrow the list. Paths in other modules of a workspace list what those modules have recorded, added up with the rest, also from the root of a workspace without a `go.mod`. `golyze baseline work` adds up all modules of the workspace.
- **The number** of an entry is the smaller one of the record and the code. What no run reports is not in it, and has a row of its own with the recorded number:
  - `(off)`: the rule is off, by `rules`, a preset or an [override](configuration.md#files), in the file of the declaration. [`golyze baseline update --drop-off-rules`](cli-baseline-update.md) drops these from the record. Of a package with a file that does not parse, the rule has to be off in every file of its directory, and the flag keeps the entries until it parses.
  - `(premise)`: the [premise](custom-rules.md#premises) of the rule does not hold for the module, so no run reports the findings. They count again when it does.
  - `(ignored)`: [`ignores`](configuration.md#files) leaves out the file of the declaration, where the rule is not off. Removing the line of `ignores` would bring it back.

```console
$ golyze baseline
local/errcheck       139
staticcheck/ST1003     8 (off)
local/errcheck         3 (ignored)
```
- **Recorded findings that the code no longer has** are not in the list. A line after it has their number, as in [`golyze run`](cli-run.md#with-a-baseline): `1 recorded finding is gone; run: golyze baseline update`. They were fixed, or their function or file was renamed or moved. In the second case they are left to fix, and in the list again after the command. The line is about the whole module, whatever the paths, since a finding can have moved out of them. `no recorded violations` therefore means that the record has none of these either.
  - `1 recorded finding is gone from code that this change did not edit` needs nothing. [The command](cli-baseline-update.md) takes it out when it runs without other changes.
- **`--config FILE`** uses this configuration for every file, as `golyze run` does.
- **Exit code:** 0, also with nothing left. Code that does not compile, or that golyze could not analyze, is handled as by `golyze baseline update`.
