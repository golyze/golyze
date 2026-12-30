---
name: golyze
description: Lint Go code with golyze and fix what it reports. Use in a repository with a .golyze.yaml, after editing Go files and before adding a suppression comment or changing .golyze.yaml. Also use when the user asks to set up golyze. Do not use for other work in a repository without a .golyze.yaml.
---

# golyze

Run `golyze skill get golyze`, and follow what it prints. It matches the installed golyze.

When there is no `golyze` command, do not install it, since the user chooses how. Tell them that the code was not linted, and that https://github.com/golyze/golyze#installation says how to install golyze.
