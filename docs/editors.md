# Editors

`golyze lsp` is a language server that shows the findings of `golyze run` in an editor and offers their fixes, next to a language server for Go, such as gopls. [`golyze lsp`](cli.md#golyze-lsp) says what it checks, when, and what it leaves out.

## Neovim

Neovim 0.11 or later starts language servers itself, so golyze needs no plugin. Put this in your `init.lua`, with the directory of the repository that you work on:

```lua
vim.lsp.config("golyze", {
  cmd = { "golyze", "lsp" },
  filetypes = { "go" },
  root_markers = { "go.work", "go.mod" },
  -- Checking a module can run code of its repository.
  init_options = { trusted = { vim.fn.expand("~/src/my-project") } },
})
vim.lsp.enable("golyze")
```

The findings are diagnostics of Neovim with the source `golyze`.

`golyze` here is the one on the `PATH` of Neovim. With a version manager such as mise or asdf, the directory that you start Neovim in can choose that program, so in someone else's repository Neovim could run what that repository names, whatever `trusted` says. Then write the full path of a `golyze` that is not a shim into `cmd`, or use the configuration for a [pinned golyze](#use-the-golyze-that-the-project-pins).

### Trust a repository

Checking a module can run code of its repository: its [Go rules](custom-rules.md#analyzers), and the C compiler for packages that use cgo. So golyze checks only the modules in the directories that `trusted` names.

To trust one repository and only that one, name its root directory. Everything below a named directory is trusted too, so never name the directory that you clone everything into, such as `~/src`. The Go rules of a `golyze.yaml` above a trusted directory run too, when it applies there. To trust another repository, add its directory to the list, and restart Neovim.

In a module that is not trusted, golyze starts no process. When a `golyze.yaml` applies there, it says once how to trust the module.

### Apply fixes

A finding with a [fix](cli.md#fixes) has a code action: put the cursor on the underlined text and press `gra`, or call `vim.lsp.buf.code_action()`. golyze applies the fix together with the imports that it needs. "(suggestion)" at the end means that the fix may change what the code does, so look at the result. If the package would not compile with a fix, golyze leaves the text as it is and says why. No single fix is offered between an edit and the next check, so save the file first.

golyze changes nothing on its own. To apply the safe fixes of a file each time you save it, add this to your `init.lua`:

```lua
vim.api.nvim_create_autocmd("BufWritePre", {
  pattern = "*.go",
  callback = function(args)
    for _, client in ipairs(vim.lsp.get_clients({ bufnr = args.buf, name = "golyze" })) do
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
    local dir = vim.uv.fs_realpath(vim.fs.dirname(vim.api.nvim_buf_get_name(bufnr)))
    if dir and vim.fs.relpath(project, dir) then
      on_dir(project)
    end
  end,
  init_options = { trusted = { project } },
})
vim.lsp.enable("golyze")
```

This golyze starts only for the files of that project, and also runs the `go` that mise picks there. If mise says that the configuration of the project is not trusted, run `mise trust` in it. For another project with a golyze of its own, add a configuration with another name.

Do not use `mise exec` without `-C`, or a command that looks for the version from the directory of the opened file: any repository that you open could then choose the program that Neovim runs.

### Findings that gopls shows too

gopls runs the analyzers of `go vet`, a part of Staticcheck and the modernizers, and reports unused declarations. golyze has rules for the same, so you see some findings twice, such as those of `govet/printf` and `unused/unused-object`. gopls does not read `golyze.yaml`, so it can also report a check on a line where golyze reports another rule or nothing.

The source of a diagnostic of gopls, such as `printf` or `S1003`, is the name that turns it off:

| golyze rules | Turn off in the settings of gopls |
|---|---|
| `staticcheck/<code>` | `staticcheck = false` |
| `govet/<name>` | `analyses = { <name> = false }` |
| `modernize/<name>` | `analyses = { <name> = false }` |
| `unused/unused-object` | `analyses = { unusedfunc = false }` |

This turns off the analyzers of `go vet` and the modernizers that `golyze:recommended` has too:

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
}
local analyses = {}
for _, name in ipairs(repeated) do
  analyses[name] = false
end
vim.lsp.config("gopls", {
  settings = { gopls = { analyses = analyses } },
})
```

In test files `golyze:recommended` has `atomictypes` off, so with this list neither gopls nor golyze shows it there.

The rest depends on your `golyze.yaml`, because `golyze:recommended` does not have all that gopls shows:

- **`unused/unused-object`:** if it is on, add `"unusedfunc"` to the list.
- **Staticcheck:** add the codes that you see twice, such as `"S1003"`, to the list. `staticcheck = false` next to `analyses` turns all of them off at once, also those that your `golyze.yaml` does not enable, such as `SA4000` with `golyze:recommended` alone.

gopls leaves out what you turn off in every repository, also in one that golyze does not check. It keeps showing type and syntax errors, which golyze leaves to it.

### Files that change outside the editor

On Linux, Neovim does not tell a language server about files that change outside the editor, for example through git or a coding agent. golyze checks a module again when you open or save one of its Go files. After such a change, run `:checktime`, which reloads the open files that changed, and then `:edit` in a Go file, which has golyze check the module again, also when no open file changed.

## VS Code *(planned)*

VS Code starts a language server only from an extension, and the one for golyze is not made yet ([#300](https://github.com/golyze/golyze/issues/300)). What `golyze lsp` offers works with the settings that VS Code has for every extension. To apply the safe fixes of a file each time you save it, put this in your `settings.json`:

```json
{
  "[go]": {
    "editor.codeActionsOnSave": {
      "source.fixAll.golyze": "explicit"
    }
  }
}
```

`"explicit"` leaves out the saves that VS Code makes on its own, with `files.autoSave`. The fix of one finding is in the Quick Fix menu on it.

This line tests a pull request from a fork.
