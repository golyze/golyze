# `golyze feedback`

`golyze feedback` records whether a finding was useful. `golyze rule stats` and `golyze rule demote` count these judgments.

```console
$ golyze feedback local/verify-registry internal/skills/discovery/discovery_test.go:642 --not-useful --reason "the next line defers reg.Verify"
wrote .golyze/feedback/4be1c7a09d25.yaml
```

The file says what was judged:

```yaml
# A judgment of a finding, as `golyze feedback` records it.
rule: local/verify-registry
detects: 9f2c41d8a0b3c5e7
options: {}
useful: false
sampled: true
entry: internal/skills/discovery:TestDiscoverSkills:local/verify-registry
at: internal/skills/discovery/discovery_test.go:642
code: reg := &httpmock.Registry{}
reason: the next line defers reg.Verify
```

`code` is the line of the finding, by which golyze finds it again. Read the file before you commit it when the line can hold a secret, as for a rule about hardcoded credentials.

When several findings in one declaration have the same line, `nth` and `of` say which it is. Once one of them is added or removed, a judgment marks only the finding at its line number, if there is one, which after a removed line can be another of them.

| Flag | Meaning |
|---|---|
| `--useful` | The finding is worth fixing |
| `--not-useful` | It is not. Needs `--reason` |
| `--reason TEXT` | Why |
| `--config FILE` | Use this configuration for every file, as `golyze run` does |

- **A person or an agent** can run it, also for a finding that [`golyze rule sample`](cli-rule-sample.md) did not pick: `sampled` tells the two apart.
- **It needs no review**, since it changes neither the result of a run nor what the baseline allows. Nothing is sent anywhere.
- **Each judgment is a new file** with a random name, so two pull requests never conflict.
- **A judgment counts as long as the rule detects the same.** It no longer does, and its file can be deleted, when:
  - the source of the rules changes (not its `style`), for a rule of the repository;
  - the options in `.golyze.yaml` for the file change;
  - the rule is turned off for the file, or its [premise](custom-rules.md#premises) does not hold in the module.
- **To take a judgment back**, such as one made by mistake, delete its file, and commit that if the judgment was committed. A new judgment of the same finding replaces none. When the finding already has one that says something else, golyze names its file on stderr:

  ```text
  golyze: the finding is also judged not useful, in .golyze/feedback/4be1c7a09d25.yaml; to take a judgment back, delete its file
  ```

- **For a built-in rule**, the file has the golyze version instead of `detects`, and an upgrade does not end the judgment.
- **After a rename**, [`golyze rule rename`](cli-rule-rename.md) keeps the judgments when only the `Name` changes.
- **After a directory becomes a module of its own**, the judgments of its code count in that module, and no longer in the one above. The files can stay where they are: golyze also reads those of the modules above in the repository. New judgments go to `.golyze/feedback/` of the module that has the code.
- A place without a finding of the rule exits with code 2 and writes nothing.

To request a [code owner's review](configuration.md#new-suppressions-and-weaker-configuration) for `.golyze/` without one for each judgment, follow its line in `CODEOWNERS` with one that names no owner:

```text
.golyze/               @your-org/lint-owners
**/.golyze/feedback/
```
