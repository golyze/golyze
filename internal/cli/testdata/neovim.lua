-- What TestNeovim has Neovim do after it read the configuration of
-- docs/editors.md as its init.lua. After each step it records what the editor
-- shows and what golyze run prints for the same files.
local project, result = vim.env.TEST_PROJECT, vim.env.TEST_RESULT
local records = {}

local started, finished, last = 0, 0, 0
vim.lsp.handlers["window/logMessage"] = function(_, message)
  local text = message.message
  if text:find("^golyze is checking") then
    started = started + 1
  elseif text:find("^golyze checked") or text:find("^golyze could not check") then
    finished = finished + 1
  end
  last = vim.uv.now()
end
vim.lsp.handlers["window/showMessage"] = function() end

-- act runs an action and waits for the check that it causes. A check that
-- another one ends logs no end, so the last one has ended when nothing more
-- comes.
local function act(action)
  local before_started, before_finished = started, finished
  action()
  assert(vim.wait(120000, function()
    return started > before_started and finished > before_finished and vim.uv.now() - last > 1000
  end, 50), "golyze did not check")
end

local function buffer(file)
  return vim.fn.bufnr(project .. "/" .. file)
end

local function record(step)
  local shown = {}
  for _, d in ipairs(vim.diagnostic.get()) do
    table.insert(shown, {
      file = vim.api.nvim_buf_get_name(d.bufnr), source = d.source, code = d.code, message = d.message,
      severity = d.severity, line = d.lnum, col = d.col, endLine = d.end_lnum, endCol = d.end_col,
    })
  end
  local marks, loaded = {}, {}
  for _, b in ipairs(vim.api.nvim_list_bufs()) do
    if vim.api.nvim_buf_is_loaded(b) then
      local file = vim.api.nvim_buf_get_name(b)
      table.insert(loaded, file)
      for name, namespace in pairs(vim.api.nvim_get_namespaces()) do
        if name:find("golyze") and name:find("underline") then
          for _, m in ipairs(vim.api.nvim_buf_get_extmarks(b, namespace, 0, -1, { details = true })) do
            table.insert(marks, { file = file, line = m[2], col = m[3], endLine = m[4].end_row, endCol = m[4].end_col })
          end
        end
      end
    end
  end
  local run = vim.system({ "golyze", "run", "--no-cache", "--format", "json" }, { cwd = project }):wait()
  table.insert(records, { step = step, shown = shown, marks = marks, loaded = loaded, run = run.stdout })
end

local function steps()
  vim.o.hidden = true
  for _, file in ipairs({ "a/a.go", "b/b.go", "c/c.go" }) do
    act(function() vim.cmd.edit(project .. "/" .. file) end)
  end
  record("open")

  vim.cmd.buffer(buffer("a/a.go"))
  vim.api.nvim_buf_set_lines(0, 3, 3, false, { "// F drops an error.", "func F() {", "\tLoad()", "}", "" })
  act(vim.cmd.write)
  record("add a finding above another one")

  vim.cmd.buffer(buffer("c/c.go"))
  vim.api.nvim_buf_set_lines(0, 5, 6, false, { "\t/* é日本𝒳 */ a.Load()" })
  act(vim.cmd.write)
  record("put non-ASCII text before a finding")

  vim.cmd.buffer(buffer("b/b.go"))
  vim.api.nvim_buf_set_lines(0, 5, 6, false, { "\t_ = a.Load" })
  act(vim.cmd.write)
  record("remove a finding")

  vim.cmd.buffer(buffer("a/a.go"))
  act(vim.cmd.edit)
  record(":edit")
  vim.cmd.buffer(buffer("c/c.go"))
  act(vim.cmd.edit)
  record(":edit a file with non-ASCII text")

  vim.api.nvim_buf_set_lines(0, 2, 2, false, { "// Not saved.", "" })
  act(function() vim.cmd("edit!") end)
  record(":edit! after an unsaved edit")

  local file = assert(io.open(project .. "/c/c.go", "a"))
  file:write('\nfunc I() {\n\tpanic("outside")\n}\n')
  file:close()
  act(vim.cmd.checktime)
  record(":checktime after a change outside the editor")
end

local ok, err = pcall(steps)
local file = assert(io.open(result, "w"))
file:write(vim.json.encode({ error = not ok and tostring(err) or nil, records = records }))
file:close()
vim.cmd("qa!")
