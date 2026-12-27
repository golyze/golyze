-- What TestNeovimPinnedSecondProject has Neovim do: it saves a file with a safe
-- fix in the second of two projects that pin golyze.
local other, result = vim.env.TEST_OTHER, {}

local messages = {}
for _, method in ipairs({ "window/logMessage", "window/showMessage" }) do
  vim.lsp.handlers[method] = function(_, message) table.insert(messages, message.message) end
end

-- state says why no finding came.
local function state()
  local clients = {}
  for _, c in ipairs(vim.lsp.get_clients()) do
    table.insert(clients, ("%s root=%s initialized=%s buffers=%s"):format(
      c.name, tostring(c.config.root_dir), tostring(c.initialized), vim.inspect(vim.tbl_keys(c.attached_buffers))))
  end
  return vim.inspect({
    buffer = vim.api.nvim_buf_get_name(0), filetype = vim.bo.filetype,
    clients = clients, messages = messages, diagnostics = vim.diagnostic.get(),
  })
end

local ok, err = pcall(function()
  vim.cmd.edit(other .. "/a/a.go")
  assert(vim.wait(120000, function() return #vim.diagnostic.get(0) > 0 end, 20), "waited for the finding")
  vim.cmd.write()
  local file = assert(io.open(other .. "/a/a.go"))
  result.saved = file:read("a")
  file:close()
end)
result.error = not ok and (tostring(err) .. "\n" .. state()) or nil
local file = assert(io.open(vim.env.TEST_RESULT, "w"))
file:write(vim.json.encode(result))
file:close()
vim.cmd("qa!")
