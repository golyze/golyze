# `golyze config schema`

```sh
golyze config schema > golyze.schema.json
```

`golyze config schema` prints on stdout a JSON Schema (draft 7) of `.golyze.yaml`, with each built-in rule, its description and its options with their types and defaults, and the presets. It reads no file, so the output depends only on the golyze you run. `local/` IDs are accepted without a check. How to use it: [Editor completion](configuration.md#editor-completion).

The schema and golyze reject the same unknown keys, unknown built-in rules, and unknown options and wrong types of a rule that is on, with these differences:

- It checks the options of a rule that is `off` too, which golyze does not.
- It looks no deeper than the type of an option that is a map or a list, and does not check what a text holds, such as a regular expression.
- It accepts any option of a `local/` rule, and does not look for the rule.
- It rejects some values that golyze takes by chance, such as `true` or a number for an option that is a list of words, or a number for a path in `ignores`.
