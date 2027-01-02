# `golyze lsp`

`golyze lsp` is a language server for editors, on stdin and stdout. It shows the findings of `golyze run` next to a language server for Go, such as gopls, with unsaved files as they are in the editor. It also offers their [fixes](fixes.md). [Editors](editors.md) has the configuration for Neovim and VS Code.

**Trust.** golyze checks a module only when it lies in a directory that the editor's settings for the server name in `initializationOptions`:

```json
{ "trusted": ["/home/me/src/my-project"] }
```

The paths are absolute, and a symbolic link counts as the directory that it leads to. In a module that is not trusted, golyze starts no process, and says once how to trust it when a `.golyze.yaml` applies.

> [!WARNING]
> Name the repositories that you trust, and not the directory that you clone everything into. Checking a module, and making a fix in it, can run code: the [Go rules](custom-rules.md#analyzers) of the repository, also those of a `.golyze.yaml` above the trusted directory, and the C compiler for packages that use cgo. That includes the packages that the module imports, wherever they lie: in the module cache, in a directory that `replace` names, or behind a symbolic link that leads out of the trusted directory.

**When it checks.** golyze checks the whole module that a file is in, as `golyze run` does in the root of the module. A new check ends the one that runs. It starts:

- when a file is opened or saved;
- when a `.go` or `.s` file, `go.mod`, `go.work`, `.golyze.yaml` or a file below `.golyze` changes on disk, or a directory with such files is renamed, moved or deleted, if the editor reports that;
- when a configuration that [`extends`](configuration.md) leads to changes, or a file below the `.golyze` beside it, also when it lies elsewhere. This checks the modules that read it. On disk, golyze sees one with another name than `.golyze.yaml` when it ends in `.yaml` or `.yml`.

golyze asks the editor to watch its workspace, and, outside of it, the directories that the last check read: those of configurations, such as a `.golyze.yaml` above the module, of a `go.work` above it, and of the modules that the `go.work` uses or that `replace` takes from a directory. An editor that cannot watch outside of its workspace (`relativePatternSupport` in the protocol) reports no change there, and golyze then sees it when a file of the module is opened or saved. So does a new `.golyze.yaml` in a directory above that no check has read.

A module where no Go file has a `.golyze.yaml` in its directory or above is not checked.

**Several modules.** When a `.go` or `.s` file or `go.mod` of a module changes, golyze then checks the modules that have an open file and depend on that module, directly or not. That goes for the modules of a `go.work` workspace, by a requirement in `go.mod` or by an import, and for a module that `replace` in `go.mod` or `go.work` takes from a directory, by a requirement.

- They are checked one at a time, after the module of the changed file, each trusted as above.
- A module that depends on it and has no open file is not checked, and its findings are removed.

**What it shows.** `error` findings as errors and `warning` findings as warnings, with the message. It underlines from the start of a finding to its [end](cli.md#positions-in-json), and no further than the first line, so that a finding about a loop does not underline its body. Without an end, it underlines the name or number at the start. It leaves out:

- findings that a comment or the [baseline](configuration.md#old-findings) hides, and those at `shadow`;
- `golyze/typecheck` and `golyze/syntax`, which the language server for Go shows.

**While code does not compile.** golyze cannot analyze a package that does not compile, nor those that import it. The editor keeps their last findings, moved with their lines, until golyze can analyze them again, and says how many packages that are. A finding goes away when its line is changed or removed. One that was fixed elsewhere stays until then.

**Fixes.** golyze offers code actions, and changes nothing on its own:

- **Quick fix** (`quickfix`): the fix of one finding, as `golyze run` makes it, with the imports that it needs. A safe one is marked as preferred. The title of any other ends in "(suggestion)", and it may change what the code does. golyze lints the module with the fix once you choose it. If a package would not compile any more, the text stays as it is and the editor shows why.
- **All safe fixes of a file** (`source.fixAll.golyze`): what `golyze run --fix` changes for the findings of the file. golyze first checks the text that the editor has, so an editor can ask for it before each save. When another file changes meanwhile, such as one that the editor saves at the same time, golyze makes the fixes again from the new text. [Editors](editors.md) shows how to turn that on.
- **Comments:** when a fix that golyze offers this way [deletes a comment](fixes.md), the editor shows a message with it, so that you can write it again. The message names up to three, and the log of the language server has all. It comes with the answer to the editor, so also when the editor then does not apply the edit.

Findings stay on their lines while a file is edited, also when it is edited while golyze checks it. A result for an older text, an edit that moves a finding, and an edit that removes the line of one send them again on the lines of the current text, without those on lines that were changed or removed, which come back with the next check. A rewrite of the line of a finding in place sends nothing.

A quick fix is not always there:

- **After an edit** there is none until the next check, also after an edit in another module that the check reads. The same goes for the findings that stay while code does not compile.
- **In a file with unsaved changes**, golyze does not remove unused rule IDs from `//golyze:ignore` comments, because a few rules look at the path of a file and find nothing in unsaved text.
- **The editor** has to support code action literals, and for quick fixes also `codeAction/resolve` for the edit.

**Comments that keep a finding.** Below its fix, a finding has the quick fix `Add //golyze:ignore <rule>`, which adds a [suppression](configuration.md#suppressions) for that rule. It is never marked as preferred and is not part of `source.fixAll.golyze`, so golyze suppresses nothing that you did not choose.

- **Place:** the comment goes at the end of the line. Where another comment or a string over several lines is in the way, it goes on a line of its own above the code, and then covers [more than that line](configuration.md#suppressions). A file that `gofmt` accepts stays so.
- **Reason:** golyze adds none, and `golyze/suppression-reason` reports the comment until you write one. In an editor that supports snippets in edits (`snippetEditSupport` in the protocol), the cursor is where the reason goes.
- **An existing `//golyze:ignore`** is left as it is. Another rule gets a comment of its own, with its own reason.
- **After an edit,** the action is still there for the findings that the editor shows, unlike a fix. The finding goes away with the next check, or, when the package does not compile, once it does.

It is not offered:

- for the rules about these comments, such as `golyze/suppression-reason`, which cannot be suppressed;
- outside of Go files, in a file with a syntax error, and in one with `//line` directives, where a finding can be shown on another line than its own;
- where no comment on a line covers the finding, such as on a comment above the `package` clause or at the end of a block. Use `//golyze:ignore-file` there.

**When something is wrong.** If golyze cannot check a module, for example because of a mistake in `.golyze.yaml`, the findings stay as they were and the editor shows the reason once. It also shows which rule failed in which package. The log of the language server has the details, and every check with its time.
