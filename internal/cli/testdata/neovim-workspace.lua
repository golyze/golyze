-- What TestNeovimWorkspace has Neovim do: it opens a module of a go.work, then
-- removes in another one what caused a finding of the first.
local ws, result = vim.env.TEST_WORKSPACE, {}

local function wait(what, done)
  assert(vim.wait(120000, done, 20), "waited for " .. what)
end

local ok, err = pcall(function()
  vim.o.hidden = true
  vim.cmd.edit(ws .. "/app/main.go")
  local app = vim.api.nvim_get_current_buf()
  wait("the finding", function() return #vim.diagnostic.get(app) > 0 end)
  vim.cmd.edit(ws .. "/lib/lib.go")
  wait("golyze", function() return #vim.lsp.get_clients({ bufnr = 0 }) > 0 end)
  result.servers = #vim.lsp.get_clients()
  vim.api.nvim_buf_set_lines(0, 5, 6, true, { "// Fine." })
  vim.cmd.write()
  wait("the finding to go", function() return #vim.diagnostic.get(app) == 0 end)
end)
result.error = not ok and tostring(err) or nil
local file = assert(io.open(vim.env.TEST_RESULT, "w"))
file:write(vim.json.encode(result))
file:close()
vim.cmd("qa!")
