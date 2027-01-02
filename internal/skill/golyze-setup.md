---
name: golyze-setup
description: Set up golyze in a repository. Use when asked to set up, add or adopt golyze, or to finish a setup that golyze init started.
---

# Set up golyze

The user decides what golyze does in the repository. Write `.golyze.yaml`, look at the repository, propose the rest in one message, and wait for the answer. Until then, change nothing else: no code, no record, no other file.

## 1. Write the configuration

```sh
golyze init
```

Run it at the root of the repository. Its first line names every module that the file applies to. Below it are the commands to use in the next steps, since some modules need a `cd`, the target `work` or `GOWORK=off`. It prints them for the first modules only: `and the same for the other 2 modules` means that you run them for the rest of the first line too. When it exits with 2 because the `.golyze.yaml` already exists, it prints the same modules and commands: keep the file and go on.

## 2. Look at the repository

- **Findings.** Run `golyze run` as `golyze init` printed it, for each module that it named. With more than about ten modules, take those with the most code. Read the code of the findings, not only the messages.
- **Other linters.** Look for the configuration of golangci-lint, gosec, revive and the like, and for their runs in CI. golyze reports the comments of golangci-lint and staticcheck, such as `//nolint`, as `golyze/foreign-suppression`.
- **How tools are installed**, for people and in CI: `mise.toml`, `flake.nix`, a `Brewfile`, the workflows in `.github/workflows`.
- **Agents.** Which of `.claude`, `.agents` and `.codex` there are, and whether one skill directory is a link to another. A `skills-lock.json` means that `npx skills` installs the skills. Read `AGENTS.md`, `CLAUDE.md` and the other instructions, and see whether one is a link to another or includes it.
- **What Git ignores.** Run `git check-ignore -v` with the path of each file that you would write or install. It answers for files that do not exist yet too: `.golyze.yaml`, a file of the record such as `.golyze/baseline/govet/unusedresult.yaml`, and the skill, such as `.claude/skills/golyze/SKILL.md`. It prints the pattern and its place before each ignored file. A pattern that starts with `!` is an exception: Git does not ignore that file.

## 3. Propose

Send one message with these points, each with what you would write or run. Leave out what the repository has already.

- **Findings:** how many there are, by rule. Name those that look like real mistakes, with the place and why, and propose to fix them. Propose to record the others, so that `golyze run` passes and reports only new ones. In a repository with many modules, recording can wait: `golyze run --new` shows only what a change adds, also without a record.
- **Other linters:** when the repository keeps golangci-lint or staticcheck, the option `allow`, with `nolint` for the comments of golangci-lint and `lint` for `//lint:ignore`, whichever you found:

  ```yaml
  rules:
    golyze/foreign-suppression: { level: error, options: { allow: [nolint, lint] } }
  ```

- **golyze for the team and CI:** the way that the repository installs its other tools.

  | With | Write or run |
  |---|---|
  | mise | `mise use --pin github:golyze/golyze@<version>` |
  | Nix | the flake input `github:golyze/golyze/nix`, and its `packages.<system>.default` |
  | Homebrew | `brew "golyze/tap/golyze"` in the `Brewfile` |

  The team and CI need the version that writes the record, since another one can report what is recorded. For mise, `<version>` is what `golyze version` prints, such as `v0.0.13`. Without it, mise takes an older release for a day after a new one. Nix and Homebrew give the latest release. When that is not what `golyze version` prints, or when it prints no release, as with `(devel)` or `v0.0.14-0.20261231081525-f2c10e24564e`, propose to record with the release that the team gets. For mise, leave out `@<version>` when you run no release.

  Do not propose `go install` or `go get -tool`: neither builds golyze, because its `go.mod` has a `replace`. In CI, propose a step for pull requests that runs `golyze run --new="origin/$GITHUB_BASE_REF"` where `golyze init` printed `golyze run`. It needs the whole history, which is `fetch-depth: 0` for `actions/checkout`. After `actions/setup-go`, it also needs `GOTOOLCHAIN: auto` under `env`: golyze builds Go rules with Go 1.27 or later, and the `go` command would otherwise not download it.
- **The skill that has agents run golyze:** for the agents that the repository has files of, and once when their skill directories are the same one. With a `skills-lock.json`, that is `npx skills add golyze/golyze --skill golyze --agent claude-code --yes`. Otherwise it is `gh skill install golyze/golyze golyze --agent claude-code`. For `.agents`, which Codex, Cursor, Gemini CLI and others read, the agent is `codex`.
- **One line in the instructions for agents:** the file, the section where it fits, and the text. Take the file that the others link to or include.

  ```md
  - After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
  ```

- **Files that Git ignores:** each of them, with the pattern and its place. The team and CI do not get these files. Propose exceptions, to go below the pattern in its `.gitignore`, or in the one at the root when the pattern is in a file that is not in the repository. For `.golyze.yaml`, that is `!/.golyze.yaml`. Git does not look into an ignored directory, so a file in one needs an exception for each directory above it. For the skill below an ignored `.claude`, these five lines keep the rest ignored:

  ```md
  !/.claude/
  /.claude/*
  !/.claude/skills/
  /.claude/skills/*
  !/.claude/skills/golyze/
  ```

End with the question which of these to do. Then stop, and wait for the answer.

## 4. Do what the user agreed to

1. Add the option `allow` first, so that the comments do not get into the record.
2. Fix what was agreed on.
3. Install golyze for the team, when that was agreed on. From here on, use the version that the team gets: after `mise use`, run `mise exec -- golyze` in place of `golyze`.
4. Record the rest with `golyze baseline update`, as `golyze init` printed it. It compares with a commit, and refuses findings in code that is not on the default branch yet: tell the user about those, and do not run `golyze baseline update --base <commit>` to get around it. In a repository without a commit, ask the user to commit the code first.
5. Do the other points. When a command fails, say so and go on with the next point. Do not write by hand what the command would have installed.
6. Run `golyze run` for the modules that you recorded. It has to pass.
7. Run `git check-ignore -v` again, with the files that you wrote and installed.

Do not commit unless the user asked for it. Tell them what you changed, what is left, which files Git still ignores, and to commit `.golyze.yaml` and the `.golyze` directories with the rest.
