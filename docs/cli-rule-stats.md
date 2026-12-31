# `golyze rule stats`

`golyze rule stats` prints how useful each rule was judged to be, and names those that are often not.

```console
$ golyze rule stats
rule                      level   findings  judged  not useful  suppressed  other reports
local/errcheck            error         12       4     too few           9              1
local/require-for-errors  shadow      1025      30      0 (0%)           0              0
local/verify-registry     shadow       390      30    23 (77%)           0              2

local/verify-registry: 23 of 30 judged findings are not useful, above 10%. Narrow the rule or turn it off.
local/require-for-errors: meets the 10% bar.

On this machine, from golyze run --new:
rule                      new  fixed*  line unchanged  removed  suppressed  open  runs until gone (median)
local/errcheck             14      10               1        1           2     0                         1
* Its line changed, which can have another reason: in merged commits, 60 of 98 such changes were fixes.
  A fix on another line is under "line unchanged".
```

It lints the module and lists the rules that have a finding, a suppression or a judgment, unless the rule is off for all that was judged.

| Column | Meaning |
|---|---|
| `level` | The highest level of the rule in a linted file, and `off` where its [premise](custom-rules.md#premises) does not hold in the module |
| `findings` | The findings in the code as it is, as [`golyze rule sample`](cli-rule-sample.md) takes them |
| `judged` | The findings with a judgment that still [counts](cli-feedback.md) and that `golyze rule sample` had picked, also those fixed or suppressed since |
| `not useful` | Those of `judged` with a judgment that they are not. `too few` below 30 judged, unless every finding of the rule is judged, golyze can show all of them, and all of the module compiles |
| `suppressed` | The [suppression comments](configuration.md#suppressions) that cover a finding of the rule, at every level |
| `other reports` | The findings that were only judged although `golyze rule sample` had not picked them. Findings reported on their own are mostly bad ones, so they change no share |

- **A rule is named** when more than 10% of its judged findings are not useful, and meets the bar when less than 10% are. Only the judgments decide that, but a rule with a finding that golyze [cannot show](cli-rule-sample.md) never meets it. Such a finding is named on stderr.
- **Two [rules of your own](custom-rules.md) with one ID**, in modules that do not see each other, have a row each, with their own numbers, in the order of their directories of rules. Each row, and its verdict, names the directory relative to the module root, as in `local/noprintln (sub/.golyze/rules)`, and `--format json` has it as `Dir`. The second table counts the two as one.
- **The numbers are those of one module.** `golyze rule demote` adds up those of [all modules that share an entry](cli-rule-demote.md), so it can lower a rule that is `too few` or meets the bar here.
- **A renamed finding counts once.** A judged finding loses its judgment in `golyze rule sample`, and can be judged again, when its function is renamed or moved to another package. One outside a function (on the package clause, an import, a `_` declaration or `init`) also loses it when its file is renamed. The two judgments then count as one here and for [`golyze rule demote`](cli-rule-demote.md).
- **A removed finding can count with another.** golyze cannot tell a rename from a removal: a judgment whose function or file is gone counts together with that of a finding that has the same line elsewhere, apart from the name of the function or declaration.
- **Judgments that no longer [count](cli-feedback.md)** because the source of the rules or the options changed are in no column. A line below the table says how many files of a rule these are and which of the two changed, and `--format json` has the number as `Outdated`:

  ```text
  local/no_time_now: 30 judgments in .golyze/feedback no longer count, since the source of the rules in .golyze/rules has changed. To judge the findings again, run golyze rule sample local/no_time_now
  ```

  A file leaves the number when its finding is judged again, also under a new name, and the line is gone after the last one. Nothing has to be deleted. Files whose finding is gone are in the number only while no judgment of the rule counts. The line names a finding to judge that `golyze rule sample` does not list, and says so when the rule finds nothing now.

- **Judgments of a rule that is gone or was renamed** do not count, and golyze names their files on stderr. After a rename, [`golyze rule rename`](cli-rule-rename.md) gives them the new ID.
- **`golyze rule stats <rule>`** also prints the reasons given for `not useful`. They say how to narrow the rule.
- **The second table** has [what `golyze run --new` noted](new-findings.md#outcomes-of-findings) on this machine about all checkouts of the module, with the findings still `open` in any of them. It is left out where nothing was noted, as in CI.
- `--format json` prints the same numbers, and also how many findings ended as `rule-changed`.
- `--config FILE` is that of `golyze run`. The exit code is 0 whatever the numbers are, and 2 for wrong usage or code that cannot be analyzed.
