-- What TestNeovimPinnedSecondProject has Neovim do: it saves a file with a safe
-- fix in the second of two projects that pin golyze.
local other, result = vim.env.TEST_OTHER, {}

local ok, err = pcall(function()
  vim.cmd.edit(other .. "/a/a.go")
  assert(vim.wait(120000, function() return #vim.diagnostic.get(0) > 0 end, 20), "waited for the finding")
  vim.cmd.write()
  local file = assert(io.open(other .. "/a/a.go"))
  result.saved = file:read("a")
  file:close()
end)
result.error = not ok and tostring(err) or nil
local file = assert(io.open(vim.env.TEST_RESULT, "w"))
file:write(vim.json.encode(result))
file:close()
vim.cmd("qa!")
