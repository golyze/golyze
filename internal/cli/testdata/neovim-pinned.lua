-- What TestNeovimPinned has Neovim do with the configuration of docs/editors.md
-- for a pinned golyze: open a file of another repository, then one of the
-- project, then a new one in a directory that does not exist yet, then a
-- buffer of a plugin, which is no file, with the project as current directory.
local result = {}
local ok, err = pcall(function()
  vim.cmd.edit(vim.env.TEST_OTHER .. "/a/a.go")
  vim.wait(1000)
  result.others = #vim.lsp.get_clients()
  vim.cmd.edit(vim.env.TEST_PROJECT .. "/a/a.go")
  vim.wait(120000, function() return #vim.diagnostic.get(0) > 0 end, 50)
  result.shown = #vim.diagnostic.get(0)
  vim.cmd.edit(vim.env.TEST_PROJECT .. "/new/pkg/n.go")
  result.new = vim.wait(10000, function() return #vim.lsp.get_clients({ bufnr = 0 }) > 0 end, 20)
  vim.cmd.cd(vim.env.TEST_PROJECT)
  vim.cmd.enew()
  vim.api.nvim_buf_set_name(0, "tarfile:/nowhere/x.tar::a/a.go")
  vim.bo.filetype = "go"
  vim.wait(1000)
  result.plugin = #vim.lsp.get_clients({ bufnr = 0 })
end)
result.error = not ok and tostring(err) or nil
local file = assert(io.open(vim.env.TEST_RESULT, "w"))
file:write(vim.json.encode(result))
file:close()
vim.cmd("qa!")
