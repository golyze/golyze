# Editors

`golyze lsp` is a language server that shows the findings of `golyze run` in an editor and offers their fixes, next to a language server for Go, such as gopls. [`golyze lsp`](cli.md#golyze-lsp) says what it checks, when, and what it leaves out.

## Neovim

Neovim 0.11 or later starts language servers itself, so golyze needs no plugin. Put this in your `init.lua`, with the directory of the repository that you work on:

```lua
vim.lsp.config("golyze", {
  cmd = { "golyze", "lsp" },
  filetypes = { "go" },
  -- A go.work above the file is the root, or else its go.mod. With root_markers,
  -- Neovim 0.11.0 takes the nearest of both and starts a golyze for each module.
  root_dir = function(bufnr, on_dir)
    on_dir(vim.fs.root(bufnr, "go.work") or vim.fs.root(bufnr, "go.mod"))
  end,
  -- Checking a module can run code of its repository.
  init_options = { trusted = { vim.fn.expand("~/src/my-project") } },
})
vim.lsp.enable("golyze")
```

The findings are diagnostics of Neovim with the source `golyze`.

`golyze` here is the one on the `PATH` of Neovim. With a version manager such as mise or asdf, the directory that you start Neovim in can choose that program, so in someone else's repository Neovim could run what that repository names, whatever `trusted` says. Then write the full path of a `golyze` that is not a shim into `cmd`, or use the configuration for a [pinned golyze](#use-the-golyze-that-the-project-pins).

### Trust a repository

Checking a module can run code of its repository: its [Go rules](custom-rules.md#analyzers), and the C compiler for packages that use cgo. So golyze checks only the modules in the directories that `trusted` names.

To trust one repository and only that one, name its root directory. Everything below a named directory is trusted too, so never name the directory that you clone everything into, such as `~/src`. The Go rules of a `.golyze.yaml` above a trusted directory run too, when it applies there. To trust another repository, add its directory to the list, and restart Neovim.

In a module that is not trusted, golyze starts no process. When a `.golyze.yaml` applies there, it says once how to trust the module. In a trusted module, it names a `golyze.yaml`, `golyze.yml` or `.golyze.yml`, which it does not read.

### Apply fixes

A finding with a [fix](cli.md#fixes) has a code action: put the cursor on the underlined text and press `gra`, or call `vim.lsp.buf.code_action()`. golyze applies the fix together with the imports that it needs. "(suggestion)" at the end means that the fix may change what the code does, so look at the result. If the package would not compile with a fix, golyze leaves the text as it is and says why. No single fix is offered between an edit and the next check, so save the file first.

To keep a finding instead, choose `Add //golyze:ignore <rule>` in the same menu, and write the reason behind the [comment](cli.md#golyze-lsp) that it adds. Because of this action, `vim.lsp.buf.code_action({ apply = true })` also asks when there is only one fix. To apply that without a question, leave the comment out with `filter = function(action) return not vim.startswith(action.title, "Add //golyze:ignore") end`.

golyze changes nothing on its own. To apply the safe fixes of a file each time you save it, add this to your `init.lua`:

```lua
vim.api.nvim_create_autocmd("BufWritePre", {
  pattern = "*.go",
  callback = function(args)
    local clients = vim.tbl_filter(function(client)
      -- Each pinned golyze has a name of its own.
      return vim.startswith(client.name, "golyze")
    end, vim.lsp.get_clients({ bufnr = args.buf }))
    for _, client in ipairs(clients) do
      local start = { line = 0, character = 0 }
      -- Saving waits for golyze, which checks the text first, for 5 seconds at most.
      local response = client:request_sync("textDocument/codeAction", {
        textDocument = { uri = vim.uri_from_bufnr(args.buf) },
        range = { start = start, ["end"] = start },
        context = { diagnostics = {}, only = { "source.fixAll.golyze" } },
      }, 5000, args.buf)
      for _, action in ipairs(response and response.result or {}) do
        vim.lsp.util.apply_workspace_edit(action.edit, client.offset_encoding)
      end
    end
  end,
})
```

When golyze takes longer, or cannot check the module, the file is saved without the fixes.

### Use the golyze that the project pins

`cmd = { "golyze", "lsp" }` runs the `golyze` on your `PATH`. A project that pins golyze, for example with [mise](https://mise.jdx.dev), needs a command that names the project's directory:

```lua
-- Without symbolic links, to compare it with the directory of an opened file.
local dir = vim.fn.expand("~/src/my-project")
local project = vim.uv.fs_realpath(dir) or dir

vim.lsp.config("golyze", {
  -- With -C, mise reads the configuration of this directory, and not of the one
  -- that Neovim or an opened file is in, so no other repository picks the program.
  cmd = { "mise", "-C", project, "exec", "--", "golyze", "lsp" },
  filetypes = { "go" },
  root_dir = function(bufnr, on_dir)
    local name = vim.api.nvim_buf_get_name(bufnr)
    -- A buffer of a plugin, such as zipfile://... or a file in a tar archive
    -- (.../tarfile::...), is no file, and the loop would take it into the project.
    -- The drive of a Windows path has one letter, so it is no scheme.
    if name:find("^%a[%w+.-]+:") or name:find("/tarfile::", 1, true) then
      return
    end
    local dir = vim.fs.dirname(name)
    -- A new file can be in a directory that does not exist yet.
    while not vim.uv.fs_stat(dir) and vim.fs.dirname(dir) ~= dir do
      dir = vim.fs.dirname(dir)
    end
    local real = vim.uv.fs_realpath(dir)
    if real and vim.fs.relpath(project, real) then
      on_dir(project)
    end
  end,
  init_options = { trusted = { project } },
})
vim.lsp.enable("golyze")
```

This golyze starts only for the files of that project, and also runs the `go` that mise picks there. If mise says that the configuration of the project is not trusted, run `mise trust` in it. For another project with a golyze of its own, add a configuration with another name that starts with `golyze`, such as `golyze_other`, so that the hook of [Apply fixes](#apply-fixes) takes it too.

Do not use `mise exec` without `-C`, or a command that looks for the version from the directory of the opened file: any repository that you open could then choose the program that Neovim runs.

### Files that change outside the editor

On Linux, Neovim does not tell a language server about files that change outside the editor, for example through git or a coding agent. golyze checks a module again when you open or save one of its Go files, which is also when it sees a change of a `.golyze.yaml` above the module or of another module of its `go.work`. After such a change, run `:checktime`, which reloads the open files that changed, and then `:edit` in a Go file, which has golyze check the module again, also when no open file changed.

## VS Code

[golyze for VS Code](https://github.com/golyze/golyze-vscode) is the extension that starts `golyze lsp`. It runs the golyze that you have installed, and shows the findings in the editor and in the Problems panel with the source `golyze`.

### Install the extension

Install [golyze](https://marketplace.visualstudio.com/items?itemName=golyze.golyze) from the Marketplace, in the Extensions view or with this command:

```sh
code --install-extension golyze.golyze
```

The README of the extension says what it [requires](https://github.com/golyze/golyze-vscode#requirements), how to [install it from a file](https://github.com/golyze/golyze-vscode#from-a-file) and what its [settings](https://github.com/golyze/golyze-vscode#settings) are.

### Open a module and trust it

Open the root of the module, the directory with its `go.mod`, or a directory above it. golyze checks only modules whose root is in a folder that you have opened. When you open a folder below a `go.mod` that a `.golyze.yaml` applies to, the extension offers to open the root. Open the modules of one `go.work` as one folder, the directory of the `go.work`: when they are [separate folders](https://github.com/golyze/golyze-vscode#several-folders), a finding that depends on a change in another module is updated only after you save that change.

The extension starts golyze only in a [trusted workspace](https://code.visualstudio.com/docs/editor/workspace-trust). Trusting the workspace lets golyze run code of the repository: its [Go rules](custom-rules.md#analyzers), also those of a `.golyze.yaml` above the folder that applies there, and the C compiler for packages that use cgo. The settings in the repository can also name the program to run as golyze, with `golyze.path`. So trust only a repository whose code you would run.

### Save with the fixes

A finding with a [fix](cli.md#fixes) has it in the Quick Fix menu. "(suggestion)" at the end means that the fix may change what the code does, so look at the result. No single fix is offered between an edit and the next check, so save the file first.

To keep a finding instead, choose `Add //golyze:ignore <rule>` in the same menu. It adds a [comment](cli.md#golyze-lsp) and puts the cursor behind it, where you type the reason.

golyze changes nothing on its own. To apply the safe fixes of a file each time you save it, put this in your `settings.json`:

```json
{
  "[go]": {
    "editor.codeActionsOnSave": {
      "source.fixAll.golyze": "explicit"
    }
  }
}
```

`"explicit"` leaves out the saves that VS Code makes on its own, with `files.autoSave`. When golyze cannot check the module, the file is saved without the fixes. A save in the first seconds after a window opens can miss them too. Save the file again.

### A golyze that the project pins

The extension starts golyze in the folder that you open, but it takes the program from the `PATH` of VS Code, which need not have the version of that folder. For a project that pins golyze with [mise](https://mise.jdx.dev), set the shim of mise as `golyze.path` in your user settings:

```json
{
  "golyze.path": "~/.local/share/mise/shims/golyze"
}
```

The shim runs the golyze that mise picks for the folder, with the `go` that mise picks there. A remote window, such as over SSH or in a container, does not use this value from your user settings, so set it in the settings of the remote there (see [Settings](https://github.com/golyze/golyze-vscode#settings)). If mise says that the configuration of the project is not trusted, run `mise trust` in it, and then the command "golyze: Restart Language Server".

## Findings that gopls shows too

gopls runs the analyzers of `go vet`, a part of Staticcheck and the modernizers, and reports unused declarations. golyze has rules for the same, so you see some findings twice, such as those of `govet/printf` and `unused/unused-object`. gopls does not read `.golyze.yaml`, so it can also report a check on a line where golyze reports another rule or nothing.

The source of a diagnostic of gopls, such as `printf` or `S1003`, is the name that turns it off:

| golyze rules | Setting of gopls |
|---|---|
| `staticcheck/<code>` | `staticcheck`: `false` |
| `govet/<name>` | `analyses`: `<name>` set to `false` |
| `modernize/<name>` | `analyses`: `<name>` set to `false` |
| `unused/unused-object` | `analyses`: `unusedfunc` set to `false` |

Some analyzers of gopls report the same as a rule with another name. `staticcheck` set to `false` leaves them on, so each needs its own entry in `analyses`:

| golyze rules | Analyzer of gopls |
|---|---|
| `staticcheck/S1005` | `simplifyrange` |
| `staticcheck/S1010` | `simplifyslice` |
| `staticcheck/SA1019` | `deprecated` |
| `staticcheck/SA1027` | `atomicalign` |
| `staticcheck/SA1028` | `sortslice` |
| `staticcheck/SA4005`, `golyze/lost-write` | `unusedwrite` |
| `govet/nilfunc`, `staticcheck/SA4022`, `staticcheck/SA4023`, `staticcheck/SA4031`, `staticcheck/SA5000` | `nilness` |

### In Neovim

This turns off the analyzers of `go vet` and the modernizers that `golyze:recommended` has too, and the analyzers of gopls that repeat its `staticcheck/S1005`, `S1010`, `SA1027` and `SA1028`:

```lua
local repeated = {
  -- govet
  "appends", "asmdecl", "assign", "atomic", "bools", "buildtag", "cgocall", "defers",
  "directive", "errorsas", "framepointer", "httpresponse", "ifaceassert", "loopclosure",
  "nilfunc", "printf", "shift", "sigchanyzer", "slog", "stdversion",
  "stringintconv", "structtag", "testinggoroutine", "tests", "timeformat", "unmarshal",
  "unsafeptr", "unusedresult", "waitgroup",
  -- modernize
  "atomictypes", "errorsastype", "forvar", "mapsloop", "minmax", "plusbuild",
  "slicescontains", "slicessort", "stditerators", "stringscutprefix", "testingcontext",
  "waitgroupgo",
  -- staticcheck
  "atomicalign", "simplifyrange", "simplifyslice", "sortslice",
}
local analyses = {}
for _, name in ipairs(repeated) do
  analyses[name] = false
end
vim.lsp.config("gopls", {
  settings = { gopls = { analyses = analyses } },
})
```

### In VS Code

This turns off the same analyzers for gopls, which the [Go extension](https://marketplace.visualstudio.com/items?itemName=golang.Go) runs. Put it in your `settings.json`, or in the `.vscode/settings.json` of one repository:

```json
{
  "gopls": {
    "analyses": {
      // govet
      "appends": false, "asmdecl": false, "assign": false, "atomic": false,
      "bools": false, "buildtag": false, "cgocall": false, "defers": false,
      "directive": false, "errorsas": false, "framepointer": false,
      "httpresponse": false, "ifaceassert": false, "loopclosure": false,
      "nilfunc": false, "printf": false, "shift": false, "sigchanyzer": false,
      "slog": false, "stdversion": false,
      "stringintconv": false, "structtag": false, "testinggoroutine": false,
      "tests": false, "timeformat": false, "unmarshal": false,
      "unsafeptr": false, "unusedresult": false, "waitgroup": false,
      // modernize
      "atomictypes": false, "errorsastype": false, "forvar": false,
      "mapsloop": false, "minmax": false, "plusbuild": false,
      "slicescontains": false, "slicessort": false, "stditerators": false,
      "stringscutprefix": false, "testingcontext": false,
      "waitgroupgo": false,
      // staticcheck
      "atomicalign": false, "simplifyrange": false, "simplifyslice": false,
      "sortslice": false
    }
  }
}
```

### What depends on your .golyze.yaml

In test files `golyze:recommended` has `atomictypes` off, so with this list neither gopls nor golyze shows it there. `simplifyrange` also reports a `_` in a range over a function, such as `for _ = range seq`, which `staticcheck/S1005` does not.

What else to turn off depends on your `.golyze.yaml`, because `golyze:recommended` does not have all that gopls shows:

- **`unused/unused-object`:** if it is on, add `"unusedfunc"` to your list.
- **`staticcheck/SA1019`:** if it is on, add `"deprecated"`. gopls then no longer marks deprecated symbols, also those that `SA1019` does not report.
- **`nilness` and `unusedwrite`:** `golyze:recommended` has `govet/nilfunc` and `staticcheck/SA4005`, `SA4022`, `SA4031` and `SA5000`, and the lists leave both analyzers on, so you still see findings of these rules twice: the lists turn off `nilfunc` of gopls, but `nilness` reports such comparisons too. Both analyzers also report what it does not have, such as other nil dereferences, so turning them off loses findings.
- **Staticcheck:** add the codes that you see twice, such as `"S1003"`, to your list. `staticcheck` set to `false`, next to `analyses`, turns all of them off at once, also those that your `.golyze.yaml` does not enable, such as `SA4000` with `golyze:recommended` alone.

What you turn off in your own settings, gopls leaves out in every repository, also in one that golyze does not check. It keeps showing type and syntax errors, which golyze leaves to it.
