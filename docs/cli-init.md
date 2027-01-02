# `golyze init`

`golyze init` writes a first `.golyze.yaml`, and prints the commands to run next.

```console
$ golyze init
Wrote .golyze.yaml, which applies to this module.
To see what the code breaks, run:
  golyze run
To record what you do not fix now, run:
  golyze baseline update
To have an agent look at the repository and propose the rest of the setup, tell it:
  Run `golyze skill get golyze-setup` and follow it to set up golyze in this repository.
Or do it by hand. To have agents lint the Go code that they edit, install the skill for those that you use:
  gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
  gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
```

It writes a `.golyze.yaml` with `golyze:recommended`, and nothing else. It does not lint. What to do about the findings is your decision: fix them, or [record them](cli-baseline-update.md).

| Where it runs | Where it writes |
|---|---|
| In a Go module | The root of the module |
| In a `go.work` workspace, in none of its modules | The directory of the `go.work` |
| Elsewhere, with Go modules below | The current directory |
| Elsewhere, without any, or with only some that Git ignores | Nothing, and it exits with 2 |

Its output has:

- **The modules that the file applies to,** all of them by name. Modules with a `.golyze.yaml` of their own are not among them, nor are those in which `golyze run` finds no package, as long as it finds one in another: without Go code, or with files that the build leaves out, such as the `tools.go` of a module for tools. In a Git repository, only the modules count that Git tracks or would add, not those in a `node_modules` that Git ignores.
- **The next commands,** in the form that [the layout needs](configuration.md#several-modules): with the target `work` for the modules of a workspace, or a `cd` for one that no workspace has. After three, a line says for how many modules the same is left to run.
- **The pattern, when Git ignores the file.** Other machines, such as CI, run without it then.
- **What to tell an agent** that is to propose [the rest of the setup](cli-skill.md), and the commands that [install the skill](cli-skill.md#install-the-skill) by hand.

It overwrites nothing, and writes nothing and exits with 2 where a `.golyze.yaml` applies already, or when there is a `golyze.yaml`, `golyze.yml` or `.golyze.yml`, which golyze does not read. Where it would write the file and one is there already, it still prints the modules and the commands, for a setup that is not finished. [`golyze baseline update`](cli-baseline-update.md) needs a commit to compare with, so commit the code before you record what it breaks.
