# `golyze skill`

`golyze skill` prints instructions for coding agents that match the installed version.

```console
$ golyze skill list
golyze-rule	Turn a convention of the repository into a golyze rule. Use when asked to write or improve a lint rule, or to find what a linter could check in AGENTS.md or CLAUDE.md.
golyze-setup	Set up golyze in a repository. Use when asked to set up, add or adopt golyze, or to finish a setup that golyze init started.
golyze	Lint Go code with golyze and fix what it reports. Use after editing Go files, and before adding a suppression comment or changing .golyze.yaml.
$ golyze skill get golyze
```

A skill tells a coding agent how to work with golyze. It is part of the binary, so it describes the version that is installed. `golyze skill get` prints it as Markdown in the [Agent Skills](https://agentskills.io) format.

- **`golyze`** covers which command to run after an edit, how to read the findings, and what to do when one cannot be fixed. It has the agent ask you before it adds a suppression, records a baseline or weakens a rule.
- **`golyze-rule`** covers [rules of your own](custom-rules.md). The agent looks for conventions in `AGENTS.md` and `CLAUDE.md` that a linter can check, and proposes them. The rules you agree to it writes, tests and adds at `shadow`, and it asks you before one goes to `warning` or `error`.
- **`golyze-setup`** covers setting golyze up in a repository. The agent runs [`golyze init`](cli-init.md) and looks at the findings, the other linters, how the repository installs its tools, and its files for agents. Then it proposes in one message what to fix and record, the option [`allow`](configuration.md#comments-of-other-tools), golyze for the team and CI, the skill to install, a line for `AGENTS.md`, and exceptions for the files of the setup that Git ignores. It writes nothing but `.golyze.yaml` before you answer.

Both commands work in any directory and without network access. An unknown name exits with code 2 and lists the skills.

## Install the skill

Agents find a skill in a directory of the repository. The one to install there is short: it says when to use golyze, and has the agent run `golyze skill get golyze`. [Coding agents](coding-agents.md) has the line for `AGENTS.md` that goes with it. [Getting started](getting-started.md#have-agents-run-it) has the commands that install it with [`gh skill`](https://cli.github.com/manual/gh_skill), in GitHub CLI 2.90.0 or later, once for each directory that your agents read.

- **To update it,** run `gh skill update golyze`. It seldom changes, since the instructions are part of golyze.
- **For all your repositories,** add `--scope user`. The agent uses golyze only in those with a `.golyze.yaml`, or when you ask it to set golyze up.
- **Without `gh`,** run `npx skills add golyze/golyze`, which finds the same skill.
- **A skill that an earlier `golyze init` wrote** keeps working, but `gh skill update` skips it, because it does not say where it came from. Install it once more with `--force` to have it updated from then on.

Where golyze is not installed, the agent tells you that the code was not linted. It does not install golyze by itself.

The skill `golyze` names the other two. To start with one of them, tell the agent to run `golyze skill get golyze-setup` or `golyze skill get golyze-rule`, and to follow it.
