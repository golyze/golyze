# `golyze rule demote`

`golyze rule demote` lowers a style rule from `error` to `warning` when people keep judging it as not useful, and prints the numbers that speak for it.

```console
$ golyze rule demote
staticcheck/ST1005: error -> warning (9 of 31 judged findings are not useful)
  .golyze.yaml:14
```

[Lowering rules that are not useful](configuration.md#lowering-rules-that-are-not-useful) has a scheduled job that runs it and opens a pull request.

- **When:** at least 30 [judgments](cli-feedback.md) of findings that `golyze rule sample` picked count and are committed, and more than 10% of them are not useful. `golyze rule stats` has the same numbers for one module, but counts judgments before they are committed. How often a rule fires or is fixed plays no role.
- **Only style rules.** `golyze explain` says whether a rule is one, and [a rule of your own](custom-rules.md#style-rules) needs a mark. Any other rule with such numbers is named and stays as it is. When an entry has the mark and another one that decides for a configuration lacks it, golyze names the latter with its line.
- **What it changes:** each entry that has the rule at `error`, also in `overrides` and in a file that `extends` names. It turns no rule off.
- **What it cannot change**, it names with the line, and the rule stays at `error` everywhere: an entry in another module or outside the repository, behind a symbolic link, or that uses a YAML alias.
- **Two rules with one ID**, in modules that do not see each other, are lowered each by its own judgments. An entry that both take from one file is not changed.
- **Modules that share an entry**, as with one `.golyze.yaml` for the repository, decide about it together, and all get the lower level. The command adds up their judgments, and prints those of each module:

  ```text
  local/noprintln: error -> warning (4 of 30 judged findings are not useful: 0 of 10 in ., 4 of 20 in lib)
    .golyze.yaml:4
  ```

  - Only a run in the module that has the file lowers the entry, or one outside of every module for a file that is in none, as at the root of a workspace without a `go.mod`. In any other module, golyze prints the command to run.
  - A module that replaces the entry with one of its own decides about its own, and does not count here.
  - It lints each module with such judgments, also one in `testdata` or below a directory that starts with `_`. It lints one that `go.work` does not use with `GOWORK=off`. When one does not compile, golyze names it on stderr, and its judgments count. When golyze cannot lint one at all, its judgments do not count: stderr has the reason, and what to run to see it.
- It does not commit. An agent asks the user before it runs the command.
- `--config FILE` is that of `golyze run`. The exit code is 0 also when there is nothing to lower, and 2 for wrong usage, outside a git repository, or for code of its module that cannot be analyzed. Nothing is written then.
