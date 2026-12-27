-- What TestNeovimFixes has Neovim do after it read the blocks of docs/editors.md
-- as its init.lua: it saves a file with a safe fix, and applies quick fixes.
local project, result = vim.env.TEST_PROJECT, vim.env.TEST_RESULT
local out = { messages = {} }

local checks = 0
vim.lsp.handlers["window/logMessage"] = function(_, message)
  if message.message:find("^golyze checked") then
    checks = checks + 1
  end
end
vim.lsp.handlers["window/showMessage"] = function(_, message)
  table.insert(out.messages, message.message)
end

local function wait(what, done)
  assert(vim.wait(120000, done, 20), "waited for " .. what)
end

local function read(file)
  local f = assert(io.open(project .. "/" .. file))
  local text = f:read("a")
  f:close()
  return text
end

local function text() return table.concat(vim.api.nvim_buf_get_lines(0, 0, -1, true), "\n") .. "\n" end

-- quickfix chooses the fix of the finding in a line, or its action with a title.
local function quickfix(line, title)
  local found
  wait("the finding in line " .. line, function()
    found = vim.diagnostic.get(0, { lnum = line - 1 })[1]
    return found ~= nil
  end)
  vim.api.nvim_win_set_cursor(0, { line, found.col })
  vim.lsp.buf.code_action({ apply = true, filter = function(a) return vim.startswith(a.title, title or "Fix ") end })
end

local function steps()
  vim.cmd.edit(project .. "/a/a.go")
  wait("the first check", function() return checks > 0 end)
  vim.api.nvim_buf_set_lines(0, 1, 1, false, {
    "", 'import "fmt"', "", "func F(/* 日本語𝒳 */ x interface{}, n string) string {",
    "\tprintln(n)", '\t/* é𝒳 */ return fmt.Sprintf("%s", n)', "}",
  })
  vim.cmd.write()
  out.saved, out.unsaved = read("a/a.go"), vim.bo.modified

  quickfix(6)
  wait("the reason", function() return #out.messages > 0 end)
  local before = text()
  assert(before == out.saved, "a refused fix changed the text")
  quickfix(7)
  wait("the quick fix", function() return text() ~= before end)
  out.fixed = text()

  -- Before the next check, which has another line for the finding.
  vim.api.nvim_buf_set_lines(0, 0, 0, false, { "// Unsaved." })
  wait("the finding in its new line", function() return #vim.diagnostic.get(0, { lnum = 5 }) == 1 end)
  local unsaved = text()
  quickfix(6, "Add //golyze:ignore ")
  wait("the comment", function() return text() ~= unsaved end)
  out.ignored = text()

  vim.cmd("silent write")
  vim.cmd.edit(project .. "/a/new.go")
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { "package a", "", "func G(x interface{}) {}" })
  wait("golyze", function() return #vim.lsp.get_clients({ bufnr = 0, name = "golyze" }) > 0 end)
  vim.cmd.write()
  out.new = read("a/new.go")
end

local ok, err = pcall(steps)
out.error = not ok and tostring(err) or nil
local file = assert(io.open(result, "w"))
file:write(vim.json.encode(out))
file:close()
vim.cmd("qa!")
