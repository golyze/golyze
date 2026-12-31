# `golyze rule sample`

`golyze rule sample` prints findings of a rule with their code, for you to judge whether the rule is right.

How often a rule finds something does not tell whether it is right. Someone has to read findings, and this picks which.

```console
$ golyze rule sample local/verify-registry
api/queries_pr_test.go:544:4: local/verify-registry: The registry of HTTP stubs is never verified.
    reg := &httpmock.Registry{}
    if tt.httpStubs != nil {
        tt.httpStubs(reg)
internal/skills/discovery/discovery_test.go:642:4: local/verify-registry: The registry of HTTP stubs is never verified. [judged: not useful]
    reg := &httpmock.Registry{}
    defer reg.Verify(t)
    reg.Register(
30 of 390 findings, 1 judged
next: for each finding, run
      golyze feedback local/verify-registry <file>:<line> --useful
      golyze feedback local/verify-registry <file>:<line> --not-useful --reason "..."
```

- **It takes findings from the code as it is**, in the whole module, at any level, `shadow` included, and also those that the [baseline](configuration.md#old-findings) allows. A finding under a suppression comment, in a file of `ignores` or in generated Go code is not one. A rule reports one finding for each line here.
- **It picks 30.** When all 30 are right, the share of wrong ones is below 10% with 95% confidence. A rule with fewer findings lists all. Two [rules of your own](custom-rules.md) with one ID, in modules that do not see each other, are two rules: 30 of each.
- **The choice depends only on the code of each finding**: its line, the declaration that the line is in, and which one it is of several with the same line there. Running it again gives the same findings, also after lines moved or another file changed.
- **A finding with a judgment that still [counts](cli-feedback.md) is marked.**
- **It names on stderr what it cannot show**: a finding of a Go rule at `shadow` [without a position in a Go or assembly file](custom-rules.md#analyzers), with its package. `golyze run` leaves it out without a message, and fails once the rule is at `warning` or `error`. The other findings are listed, and the exit code stays 0.
- It takes `--config FILE` as `golyze run` does, which the commands that it prints have too, and runs [Go rules](custom-rules.md#analyzers) as `golyze run` does. It exits with code 2 when the rule is off for every file, or about golyze's comments or configuration.
