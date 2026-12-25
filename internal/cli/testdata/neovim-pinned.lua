-- What TestNeovimPinned has Neovim do with the configuration of docs/editors.md
-- for a pinned golyze: open a file of another repository, then one of the
-- project.
local result = {}
local ok, err = pcall(function()
  vim.cmd.edit(vim.env.TEST_OTHER .. "/a/a.go")
  vim.wait(1000)
  result.others = #vim.lsp.get_clients()
  vim.cmd.edit(vim.env.TEST_PROJECT .. "/a/a.go")
  vim.wait(120000, function() return #vim.diagnostic.get(0) > 0 end, 50)
  result.shown = #vim.diagnostic.get(0)
end)
result.error = not ok and tostring(err) or nil
local file = assert(io.open(vim.env.TEST_RESULT, "w"))
file:write(vim.json.encode(result))
file:close()
vim.cmd("qa!")
