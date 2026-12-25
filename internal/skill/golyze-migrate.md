---
name: golyze-migrate
description: Move a Go repository from golangci-lint to golyze. Use when asked to migrate from golangci-lint, to replace it, or to compare the two.
---

# Move from golangci-lint to golyze

`golyze migrate golangci-lint` writes `golyze.yaml`, rewrites `//nolint` comments in the Go files, and records all findings that remain, so that `golyze run` no longer shows them. Look first, ask the user, and run it only after they agree.

## 1. Look, and change nothing

Run this in the Go module, or in each one if the repository has several:

```sh
golyze migrate golangci-lint --dry-run
```

- **One run sees one build.** When CI lints on another OS than yours, set it for every golyze and golangci-lint command here, as in `GOOS=linux golyze migrate golangci-lint --dry-run`. Otherwise CI fails afterwards on files that you never saw.
- **Exit code 1** means that findings remain, which is fine unless the report has `Not confirmed here` or errors in the code. Those, and exit code 2, have to be solved before you migrate. If that changes a file, ask the user first.
- **The configuration is above the module:** name it, as in `golyze migrate golangci-lint --dry-run --config ../.golangci.yaml`.
- **`golyze.yaml` is there already:** migrating would refuse. Ask the user what should become of that file. `golyze migrate golangci-lint --output new.yaml` writes only the configuration: it rewrites no comment and records no finding.

Then run `golangci-lint run --fix=false --max-issues-per-linter=0 --max-same-issues=0` and compare. This works only now, since golangci-lint does not know the rewritten comments. Compare by file and line, because both list one finding for each line, and not always the same one:

- A line that only golangci-lint reports can be a check that would be lost. Find out why. It is none when it belongs to `Exclusions that need a decision`, where the dry run gives only the number of findings and the first place.
- A line that only golyze reports is mostly one that an exclusion hid.

If golangci-lint is not installed, tell the user that you could not compare.

What to do with the parts of the report:

| Part | Do |
|---|---|
| Not carried over: a formatter | golyze does not format. Keep the formatter as a step of its own |
| Not carried over: a linter | A custom one that is a `go/analysis` analyzer can run as a rule of the repository (`golyze skill get golyze-rule`). Otherwise the check is lost |
| Not carried over: a setting or an exclusion | Propose the level or the options that come closest: `golyze explain <rule>` lists them |
| Carried over, please check, or not verified | Check that the result means the same. A path that matches no file may be left over |
| Exclusions that need a decision | golyze reports these findings. Propose to keep the rule, or to turn it off for these files under `overrides` |
| No longer reported | Lost findings. Find out why, and tell the user |
| Reported again, or new findings, because of the rewritten comments | Tell the user. They are recorded like the rest |
| Suppression comments left as they are | They do nothing in golyze. Propose to remove them unless another build needs them |

## 2. Ask

Tell the user all of this in one message, then stop and wait:

- what the command will change: how many comments in which files, and how many findings it records. The record counts every finding of a line, so it can have more than the dry run lists;
- **every** setting that was not converted, with your proposal;
- what differs between the two linters;
- what you would change in step 4, and how CI should install golyze if you do not know (https://github.com/golyze/golyze#installation);
- the question whether to turn on `golyze/new-suppression`, `golyze/weakened-config` and `golyze/missing-baseline`. Say how many suppression comments the repository has, and that with these rules, a new one or a weaker `golyze.yaml` fails `golyze run` until a person approves it. Migrating leaves them off.

If there are uncommitted changes, ask to commit them first, so that the diff shows only the migration.

## 3. Migrate

Once the user agreed:

```sh
golyze migrate golangci-lint
golyze run
```

Read `git diff`, and make the agreed changes to `golyze.yaml`. `golyze run` has to exit with 0 in the end. If it does not, fix the code or ask: do not record findings, add a suppression comment or weaken a rule for it on your own. If CI lints several builds, run it for each, and ask about what is left there.

**Only if the user said yes to the three rules**, set them to `error` in `golyze.yaml`, and as the last change to that file record what is there now:

```sh
golyze baseline record --rules golyze/new-suppression,golyze/weakened-config
```

Without a clear yes, leave them off, and say so in your report.

## 4. Replace golangci-lint

- **CI:** install golyze and run `golyze run`, or `golyze run --new` where only new findings counted, which needs the whole history (`fetch-depth: 0`).
- **Hooks, Makefile and scripts:** `golyze run --new` in a hook, `golyze run` elsewhere.
- **Editors:** remove the settings that start golangci-lint. `golyze lsp` is a language server that shows the findings of golyze and offers their fixes. It checks only the directories that its `initializationOptions` name in `trusted`, and which ones to trust is for the user to decide. For Neovim, https://github.com/golyze/golyze/blob/main/docs/editors.md has the configuration.
- **Formatters** that golangci-lint ran: call them directly.
- **The configuration of golangci-lint:** remove it last, when nothing runs golangci-lint any more.

Then tell the agents that work here about golyze, which `golyze migrate golangci-lint` does not do. Remove what `AGENTS.md` and `CLAUDE.md` say about golangci-lint, and put this line in `AGENTS.md` at the root of the repository, or in `CLAUDE.md` if there is only that:

```md
- After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
```

Also create `.claude/skills/golyze/SKILL.md` and `.agents/skills/golyze/SKILL.md` at the root, both with exactly this text:

```md
---
name: golyze
description: Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing golyze.yaml.
---

# golyze

Run `golyze skill get golyze`, and follow what it prints. It matches the installed golyze.
```

`golyze.yaml` and `.golyze/` belong in the commit. In your report, list again what was not converted and what is still open.
