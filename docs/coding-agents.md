# Coding agents

A coding agent that runs golyze after each edit fixes its mistakes before you see them. This page sets that up, and says what the agent then does and what it leaves to you.

## Have your agent run golyze

Install golyze, and tell the agent to [set it up](getting-started.md#set-it-up-with-an-agent). It proposes the two steps below with the rest. To take them by hand:

1. **Install the skill,** once for each directory that your agents read. It tells the agent when to use golyze, and [`gh skill`](https://cli.github.com/manual/gh_skill) keeps it up to date:

   ```sh
   gh skill install golyze/golyze golyze --agent claude-code   # .claude/skills
   gh skill install golyze/golyze golyze --agent codex         # .agents/skills, which Cursor, Gemini CLI and others read too
   ```

2. **Add a line to the instructions for agents,** such as `AGENTS.md` or `CLAUDE.md`:

   ```md
   - After changing Go code, lint it with golyze and fix what it reports: `golyze skill get golyze` says how.
   ```

Do both. An agent reads its instructions in every session, but decides for each task whether to open a skill, and can leave it closed. The line alone is enough for agents without skills.

Commit both files, so that the agents of your team and in CI have them too. Each of them needs golyze: [Install golyze](getting-started.md#install-golyze) has the ways to pin a version in the repository. An agent does not install it by itself, and tells you that the code was not linted.

## What the agent does

After an edit, the agent runs one command until no finding is left:

```console
$ golyze run --new
store/store.go:42:9: error: unchecked error (local/errcheck)
golyze: fail: 1 error in 3 packages; new since origin/main (212 existing not shown)
```

- **Only its own findings.** [`--new`](new-findings.md) leaves out what the code had before, so the agent does not start to clean up old code.
- **Findings elsewhere** that its change caused are listed too, as in callers of a function that it deprecated.
- **The exit code** says whether there is something to fix: [1 for findings, 2 when golyze could not do it](cli.md#exit-codes).
- **The last line** is the outcome. Without it, the output was cut.

The agent reads the same output as you. [Messages of a run](run-messages.md) explains the lines that are not findings. For a script that reads the output, there is [`--format json`](cli.md#output-formats).

## What it leaves to you

The instructions have the agent fix the code whenever it can, and ask you before it:

- adds a [`//golyze:ignore`](configuration.md#suppressions) comment;
- lowers a rule, changes its options, or takes files out of the check;
- edits the files in `.golyze/` by hand.

These are instructions, which an agent can fail to follow. What you can rely on is the run in CI: `golyze run --new` lists each added comment as [`new suppression:`](run-messages.md#new-suppression) and each weaker check as [`weaker:`](run-messages.md#weaker), for the reviewer of the pull request. Neither fails the run.

## Give it rules of your own

An agent that breaks a convention in `AGENTS.md` does not notice. A rule reports it, with the line and what to do instead. Tell the agent:

```text
Run `golyze skill get golyze-rule` and follow it to turn conventions of this repository into rules.
```

It looks for conventions that a linter can check, proposes them, and writes the rules that you agree to, with tests. [Custom rules](custom-rules.md) has the details.

## Documentation for agents

- **On the machine:** [`golyze skill get`](cli-skill.md) and [`golyze explain <rule>`](cli-explain.md) match the installed version and need no network. Prefer them.
- **On the web:** [llms.txt](https://golyze.dev/llms.txt) lists the pages of this documentation. Each page is also there as Markdown, with `.md` at the end of its address, as in `https://golyze.dev/new-findings.md`. They describe `main`.
