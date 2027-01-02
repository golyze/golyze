# `golyze rule rename`

`golyze rule rename` gives a rule of the repository another ID, everywhere the repository names it.

```console
$ golyze rule rename local/no_time_now local/use_clock
renamed local/no_time_now to local/use_clock in 3 files
.golyze.yaml
.golyze/baseline/local/use_clock.yaml
internal/api/handler.go
```

It gives a [rule of your own](custom-rules.md) another ID and changes nothing else, so `golyze run` finds the same as before:

- **The rule:** change the `Name` of its analyzer first. golyze then builds the rules to read their names, and does the rest.
- **Configurations:** the `.golyze.yaml` next to the rule and every file in the repository that extends it, whatever its name, `overrides` included. Comments and formatting stay.
- **Suppressions:** `//golyze:ignore` and `//golyze:ignore-file` comments in the files under those configurations, also in files that the build leaves out. `//nolint` comments stay.
- **Judgments:** those that [`golyze feedback`](cli-feedback.md) recorded go on counting under the new ID when the `Name` is all that changed in the rules. Any other edit of their source, also of a comment, [ends judgments](cli-feedback.md). golyze renames those of the rule too, and names on stderr the files of those that do not count.
- **Outcomes:** the [findings that are open](new-findings.md#outcomes-of-findings) in this checkout go on under the new ID. What was counted before stays under the old one.
- **Baselines:** the file of the rule gets the new name. When both IDs have an entry, the larger number stays.

**After a merge with a branch from before the rename**, run the same command again. It gives the new ID to what that branch brought under the old one: comments, configurations, recorded findings and judgments. `golyze run` reports the comments and findings until then, and [`golyze rule stats`](cli-rule-stats.md) names the judgments that do not count.

**When a shared module renamed the rule**, take its new version instead of changing the `Name`, and run the command before or after you copy its configuration. [Share rules and levels between repositories](custom-rules.md#share-rules-and-levels-between-repositories) has the steps.

Another rule with the same ID, in a module that does not see this one, is left alone. When you lint with `--config FILE`, pass it here too: golyze then finds the rule with that configuration, and rewrites the comments of all files that no `.golyze.yaml` with another such rule applies to. What the baseline has for the other files counts for that other rule, so `golyze run --config FILE` reports it again.

It writes all files or none, and nothing outside the repository or through a symbolic link. It exits with code 2 and changes nothing when:

- one of the IDs does not start with `local/`: built-in rules keep the names that golyze gives them;
- no analyzer has the new `Name`, or one still has the old;
- the new name is no Go identifier, such as `no-quit`, which an analyzer [cannot have](custom-rules.md#analyzers);
- nothing names the old ID;
- a configuration has both IDs, or another rule has the new one;
- no configuration has the new ID, and a comment or a baseline of the repository has it, as from a rule that is gone;
- a configuration cannot be read, or names the rule in a way that golyze cannot edit, such as a YAML alias;
- the working tree leaves out a file with the old ID, as in a sparse checkout: the message has the command that checks it out;
- the directory is in no git repository.

When a file cannot be written or changed in between, it exits with code 2 and puts back what it wrote.

Give the old ID to another rule only in a later change: within one, `golyze run --new` takes the one rule for the other.

The command reads the configurations as they are. Undo a temporary change of one first: when it does not have the rule at the rename, `golyze run` reports what its baseline has once the rule is back.

A `.golyze.yaml` that is added after the rename, or on another branch, can have something in the baseline under the old ID, also for packages that were there before. golyze then exits with code 2 until the file with `renames` tells whether that was for the renamed rule or for another one. The message has both lines to choose from. An agent has to ask the user which one it is.
