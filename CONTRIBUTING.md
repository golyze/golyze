# Contributing

Bug reports and issues are welcome. golyze is a Go linter for AI coding agents, with which a repository [adopts analyzers gradually](README.md#why-golyze) and then moves them into `go test`. It has few built-in rules on purpose: `golyze rule add` takes any other analyzer, so a request for a new built-in linter needs a reason why that is not enough.

The design still changes often. Before a large pull request, open an issue so that we can agree on the direction first. Small fixes can go straight to a pull request.

## Use of AI

You may use AI for issues and pull requests, and you do not have to say so. You are responsible for what you send:

- Before you report a problem or change what golyze does, run golyze, yourself or through your agent. The steps and the output in the text come from that run.
- If you found a problem only by reading the code, and it has not happened in practice, say so. It gets a low priority, and we may close it without a change.

## Set up

[Go](https://go.dev/doc/install) 1.27 or later and a C compiler are enough to change Go code. `go.mod` names the Go release that CI uses, and an older `go` command downloads it by itself:

```sh
go test ./...
go vet ./...
go run ./cmd/golyze run ./...                  # golyze lints itself with .golyze.yaml
gofmt -l cmd bench internal golyzemain release .golyze/rules  # lists files that need formatting
```

Tasks run through [just](https://github.com/casey/just), and CI runs the same recipes. A [Nix](https://nixos.org) dev shell provides just and every other tool the repository uses:

```sh
nix develop --command just check    # format check, lint, tests and workflow lint
nix develop --command just format   # format Go sources
nix develop --command just test     # tests only
```

`just test-neovim` tests the configuration of [docs/editors.md](docs/editors.md) in Neovim, and needs `GOLYZE_TEST_NVIM` set to a `nvim` binary.

Without Nix, install just yourself, and [arbitre](https://github.com/jdx/arbitre), [shellcheck](https://github.com/koalaman/shellcheck) and [zizmor](https://github.com/zizmorcore/zizmor) if you change a workflow.

To try a change on another module, install your build with `go install ./cmd/golyze`.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/golyze`, `golyzemain`, `internal` | golyze itself: loading, type checking, the analysis driver, the cache, built-in and custom rules |
| `bench` | The benchmark corpus and the harness that measures golyze on it, and compares it with go vet and staticcheck ([README](bench/README.md)) |
| `release` | The scripts that build a release and check its installation, and the test of which files call for one ([Releases](#releases)) |
| `skills` | The skill that `gh skill` installs for agents ([Documentation](#documentation)) |
| `docs` | Documentation ([contents](docs/README.md)) |
| `site` | The configuration of the site that shows the pages of `docs` |

Read the relevant section of the [design doc](docs/design.md) before you change behavior, and update it when a decision changes. A proposal to add, drop, postpone or redesign something quotes what it already decided.

## Documentation

The README and the pages in `docs` describe the golyze we are building toward, and mark what does not work yet as *(planned)*. A pull request that implements a feature also removes its *(planned)* marks and its row in the roadmap of the README, which lists only what is not done.

`docs/rules.md` and `docs/recommended-rules.md` are generated from the rules in the code, and a test fails when they differ. Each rule of `golyze:recommended` has a file in `internal/linters/examples`, which says why the code goes wrong, with a program that the rule reports and one that it does not. `golyze explain` prints it, and a test lints both programs. After you add or change a built-in rule, or update a linter, write it again:

```sh
go test ./internal/doctest -run TestRulesPage -update
```

`docs/third-party-licenses.md` is generated too, from the dependencies golyze links and the copies in `internal/third_party`. Its test also fails when the license of one of them is not known to fit the MIT license, and says what to do. After you add or remove a dependency, write it again:

```sh
go test ./internal/doctest -run TestThirdPartyLicenses -update
```

`internal/skill` has the instructions for agents that `golyze skill get` prints, one Markdown file for each skill. Update them when you change a command or what an agent should do with a finding. A test runs every command they name. `skills/golyze/SKILL.md` is what users [install for their agents](docs/cli-skill.md#install-the-skill). It only says when to use golyze and names the command that prints the instructions, so that no copy of them goes stale.

A test loads the YAML examples and the complete Go files in the README, `docs` and `internal/skill`, so a rule ID or option that does not exist fails it. An example of something planned starts with a comment that contains `(planned)`, and the test skips it.

Other tests compare what is written by hand with the code: the commands in `docs/cli.md`, the flags and defaults on the page of each command (`docs/cli-run.md` for `golyze run`), and every rule that a page names. A command that does not work yet has `(planned)` in its row.

### Write a page

- **One page has one purpose.** A guide leads to a goal in steps, a reference says what there is, and [What golyze reports](docs/what-golyze-reports.md) explains how the parts work together. A reference page links to the explanation instead of repeating it.
- **What most readers need comes first.** The page of a command starts with what it is for, an example and its flags. Rare conditions come at the end, under a heading that names the condition.
- **A finding is a finding** in every page for users, not an issue or a violation. An old finding is one that the code already has, and the baseline is the record of them.
- **A new command** gets a page `docs/cli-<command>.md`, with a hyphen for each space, and a row in `docs/cli.md`. The menu of the site takes it from that row.
- **When a heading or page moves,** add the old anchor to `site/moved.ts`, so that links from outside still lead to it.

### The documentation site

`site` builds a site from the pages of `docs` for users, with [VitePress](https://vitepress.dev). The pages stay ordinary Markdown that reads well on GitHub: no front matter, HTML, components or other syntax of VitePress, and nothing but the language after a code fence. The build refuses what could run code. What only the site needs is in `site`, and `site/.vitepress/config.ts` lists the published pages. A link to any other file leads to GitHub.

`README.md` links to the published pages on golyze.dev, without `.html`, as in `https://golyze.dev/cli#cache`. The pages of `docs` link to each other as files, which works on GitHub and on the site. The link check covers both.

The start page shows "Why golyze?", "Getting started" and one of the highlights of `README.md`. It finds them by their headings, and the build fails when one is gone. The steps to set golyze up are on one page, `docs/getting-started.md`, which has a heading with an example for each way to install golyze, once for the installation and once for CI. The site turns these headings into buttons that show one way at a time, also for the command on the start page, which comes from the same page. `site/install.ts` names the ways, and the build fails when the page does not have them in both places. A change of the workflow for CI goes into the example of each way.

The first screen of the start page and the look of the site are in `site/.vitepress/theme`. The site follows the light or dark setting of the system, and loads nothing from another host.

```sh
nix develop --command just site-dev     # serve the site, and reload it when a page changes
nix develop --command just site-format  # format its code
nix develop --command just site-check   # check its code, build it, and check its links and anchors as CI does
```

The code of the site is TypeScript. [Oxfmt](https://oxc.rs/docs/guide/usage/formatter) formats it, [Oxlint](https://oxc.rs/docs/guide/usage/linter) lints it, and [tsrs](https://github.com/oxc-project/tsrs) checks its types, also in the Vue components. [Corepack](https://github.com/nodejs/corepack) runs the version of [pnpm](https://pnpm.io) that `site/package.json` names.

Without Nix, install Node.js 26, Corepack (`npm install --global corepack`) and [lychee](https://github.com/lycheeverse/lychee).

The Site workflow uploads a preview of a pull request that changes the site, and the pull request links to it as a deployment. A pull request from a fork gets none; its built site is the artifact `site` of the workflow run. A merge into `main` publishes the site on [golyze.dev](https://golyze.dev).

When a bad version is out, a maintainer brings the one before it back, and reverts the cause on `main`, because the next deployment publishes `main` again:

```sh
nix develop --command just site-install
cd site
nix develop --command corepack pnpm exec wrangler login
nix develop --command corepack pnpm exec wrangler rollback --name golyze-docs
```

## Tests

CI runs every test on every pull request, and most of its time goes to `internal/cli`, where a test runs the whole command. So write a test in the lowest place that can show the defect:

| What can go wrong | Where the test belongs |
|---|---|
| A decision, such as what counts as new or which rule wins | The package that decides, as a table of inputs of the function. When it cannot be called without running golyze, separate the decision from the reading and writing first |
| A rule or option of a linter | `internal/linters`, and the rule's file in `internal/linters/examples` |
| What a run finds, without its output | `internal/engine` |
| A result from the cache that an empty cache would not give | The table of `TestCachedEdits` ([The cache](#the-cache)) |
| A diagnostic in the editor that depends on the order of edits | The sequences of `TestLSPSequences` |
| Output, exit codes, flags, Git, and how the parts are connected | `internal/cli`, with one case for each connection and not for each input |

**Before you add a test,** look for a table or a relation between runs that takes the case as another input. One more case there costs less than a test of its own, and the next reader finds it beside the others.

**Show that it detects the defect.** Undo the fix, and see the test fail. Do the same before you delete a test: break the code that it is about, and name the test that still fails.

**Do not build a golyze for a Go rule** unless the build is what the test is about. Each set of rules costs seconds of CPU on every run of CI. `noCalls`, `rulesOf` and `compiledRules` in `internal/cli/standin_test.go` give a rule to the test binary, which then acts as the golyze with that rule.

**Keep the input small.** A Git repository, a second module or an import of `fmt` that the defect does not need makes the test slower and hides what it is about. A rule with facts, or a run with build tags, analyzes everything that the code imports.

**Compare what the test is about.** The whole output is right where an extra line would be a defect. Elsewhere, compare the part, so that a better message breaks the one test of that message.

**Fuzz targets** are for what reads the text of a user. `go test` runs their seeds like any test, and this looks for more inputs. CI does not do it, so run it after a change to such a reader, and add what it finds to the seeds:

```sh
go test ./internal/config -run '^$' -fuzz '^FuzzReader$' -fuzztime 1m -fuzzminimizetime 1s
```

Each test job of CI ends with the ten tests that took longest.

## The cache

With the cache of earlier runs, golyze has to report the same as with an empty cache. `TestCachedEdits` in `internal/cli` makes a table of edits to a small module, and compares the two after each edit and again after taking it back. When a cached run was wrong, add its edit to the table. A case that needs a rule written in Go belongs in a test of its own, in `internal/worker` or `internal/cli`, because golyze builds a binary for it.

A case with `stale` or `staleUndone` is a known bug, with the number of its issue. The test fails once golyze gets it right, and the pull request that fixes it removes the mark.

After a change to what golyze keeps in the cache, or to how it finds out that a result still holds, also look for edits that nobody thought of. This makes many kinds of edits to each file and directory of the same module, with many rules and with single ones, and lists those after which the two differ. It takes about ten minutes, and also lists the edits of the known bugs:

```sh
go run ./internal/cachetest/generate
go run ./internal/cachetest/generate -run 'm/embed/'  # only the edits whose names match
```

Both start from edits that someone thought of. `just cache-trace` starts from what the system saw: it lints some small modules below `strace`, takes every path that golyze, go, the C compiler and pkg-config read, looked for or listed, and changes what is there. So it also finds a file that golyze does not know to be an input. The modules use a workspace, a vendor directory, embedded files, links, cgo, pkg-config and a Go rule; when golyze or go comes to read a new kind of file, add one that has it to [`trees.go`](internal/cachetest/trace/trees.go).

```sh
just cache-trace                              # each change alone
just cache-trace -tree '^embed$' -v           # one module, with the paths and who read them
just cache-trace -sample 3 -seed 2            # one in three of the changes; seeds 0 to 2 give all
just cache-trace -sequences 1000 -seed 2      # random sequences of changes, shortened when one fails
```

It needs Linux, `strace` and a user other than root. [A workflow](.github/workflows/cache-trace.yaml) makes all changes and 1,000 sequences every night, and keeps an issue open while there is a difference. On a pull request that changes what golyze reads or caches, it makes a third of the changes and 150 sequences, and the number of the pull request decides which. The command fails on a difference that is not in [`known.go`](internal/cachetest/trace/known.go), and on one in there that is gone. `-golyze` takes a build of any version, so it also tells which one brought a difference.

## Both builds of Go rules

golyze has to report the same with Go rules whichever way [`GOLYZE_RULE_BUILD`](docs/custom-rules.md#build-from-compiled-packages) builds them. Two checks compare `full` and `prebuilt`, and fail when golyze fell back to the full build. Both also run the default, `auto`, with an empty build cache and with a full one, and fail when it picks the slower build:

- `just test-release` builds a release of your checkout and lints with it. It has a table of rule modules that a build can get wrong, such as one with cgo or one that reads a file next to its source. It also runs golyze's own lint, with `auto`, and the [published analyzers of the benchmark](bench/README.md#published-analyzers) on golyze. CI runs it on every pull request, and on macOS for the one of the release.
- [`release/check-rule-builds.sh`](release/check-rule-builds.sh) does it with a published release, which downloads its compiled packages as it does for users. The Install workflow runs it on every platform after a release.

When the two differed for someone's rule, add what is special about its module to the table, `prebuiltCases` in `internal/worker/prebuilt_test.go`.

The job lint of CI builds golyze from the checkout, for which no release has compiled packages, so `auto` always takes the full build there. `golyze run -v` says how the golyze that lints was built, and why.

## Crashes of rules

A rule meets code in the tests of other projects that its own tests never show it. `just crash-check` takes the Go files below the `testdata` directories of the modules that `go.mod` requires directly and of `go/types`, makes each a package of its own, and lints them with every built-in rule. It fails when golyze crashes. [A workflow](.github/workflows/crash-check.yaml) runs it on a pull request that changes a linter, what loads or checks the code, or the toolchain.

Fix what it finds. A failure that cannot be fixed yet goes in [`internal/crashcheck/known.yaml`](internal/crashcheck/known.yaml), which says how to write an entry.

## Agreement with the go command

A run must not pass on code that does not build, nor report a type error in code that does. `just build-check` takes the inputs of Go's own tests at the release that `go.mod` pins: the files of `test/`, those of `internal/types/testdata`, and the file trees of the scripts that test `cmd/go`, which have modules, workspaces, vendoring, cgo, build tags and embedded files. It runs `go build`, `go vet`, the build of `go test`, and `golyze run` on each, and fails when one side accepts what the other rejects, when they name different lines, or when golyze crashes or does not end. Of a script it carries out only the commands that change files, modules or the environment, and compares wherever the script has go read packages. No workflow runs it: run it by hand after a change of what loads or checks the code, or of the toolchain. With an empty build cache it writes some gigabytes to it; `-shard 1/8` takes an eighth of the inputs.

The differences that golyze accepts are in [`internal/buildcheck/known.yaml`](internal/buildcheck/known.yaml), each with the reason. An entry that no longer differs fails the check. Fix any other difference, or add it there when `docs/design.md` says why golyze does not follow go.

To look at some inputs, give a part of their names: `just build-check -v -run mod_vendor`. `-source` takes a source tree of Go instead of fetching it, and `-golyze` a binary to check.

## Data races

`just test-race` runs the tests of the packages that load, check and analyze code with the race detector, since a data race there passes every other check. [A workflow](.github/workflows/race.yaml) runs it on a pull request that changes one of them, a linter or the toolchain. The job `test (others)` then leaves these packages out. It also leaves out the tests of the copied code when a pull request does not change it. On `main` it runs all.

## Linters and copied code

golyze runs linters from other projects, and holds copies of some of their code in `internal/third_party`. These files record where each comes from and what golyze does not take, so that a change upstream can be noticed:

- [`internal/upstream/linters.yaml`](internal/upstream/linters.yaml): the modules of each linter, and the defaults that golyze changes
- [`internal/upstream/options.yaml`](internal/upstream/options.yaml): the options, flags and rules of the linters that golyze offers under another name or not at all
- [`internal/upstream/copies.yaml`](internal/upstream/copies.yaml): the upstream module, version and files of each copy
- [`internal/upstream/findings.yaml`](internal/upstream/findings.yaml): why the findings of rules changed with an update

The comments at the top of each file explain its fields. This test compares the files with the code and with the upstream files, which it downloads. Its messages name what is missing and where to add it:

```sh
go test ./internal/upstream
```

### Add or remove a linter

A rule gets into the core when it meets [the bar](docs/design.md#what-the-core-holds). Any other analyzer works as a [Go rule](docs/custom-rules.md#analyzers) of the repository that wants it.

Add its record to `linters.yaml` or remove it. List a module under `modules` of the linter when golyze takes rules or options from it, and under `libraries` when the linter only uses it. Record a default that golyze sets in place of the linter's own under `defaults`.

### Record an option, flag or rule that golyze does not offer

The test reads the options, flags and rules from the code of each linter's module, and fails for one that golyze neither offers nor records. It does so for a linter you add, and after an update that brings a new one. Then do one of these:

- **Offer it.** Nothing to record when golyze has an option of the same name for the whole linter, or a rule of that name. When the name differs, or only some of the linter's rules have the option, add it to `offered-as` of the module in `options.yaml`, with golyze's name.
- **Decide not to offer it.** Add it to `not-offered` of the module, with a reason that a user who misses it can judge:

  ```yaml
    honnef.co/go/tools:
      not-offered:
        - reason: .golyze.yaml turns rules on and off.
          items: [option Config.Checks]
  ```

It works in the other direction too: the test names an option or rule of golyze that it does not find in the module. Add it to `offered-as` when the module has it under another name, and to `not-found`, with where it is, when the module defines it in a way that the test cannot read, such as a parameter of a function. Remove the records of an option that upstream or golyze removed.

### Update a linter

A release that changes no option can still change what a linter reports. The Linter updates check ([`linter-updates.yaml`](.github/workflows/linter-updates.yaml)) runs on a pull request that changes `go.mod` or a copy. When a module or copy that a linter is built from differs, directly or through another module, it compares golyze from before and after:

- the options, flags and rules of the modules that `linters.yaml` names
- the findings of every rule of the affected linters, with default options, in the repositories of the `updates` group of the [corpus](bench/README.md)
- the same in the test code that the new version of the module ships, for the linters that have rules from the module

The summary of the run lists the differences by rule, and says what is left to do:

- **An option, flag or rule is new upstream.** Offer it, or [record why not](#record-an-option-flag-or-rule-that-golyze-does-not-offer).
- **The findings of a rule changed.** Find out why, in the code of the linter if its release notes do not say. When the change is right, explain it in [`internal/upstream/findings.yaml`](internal/upstream/findings.yaml), in one line for each rule. The summary has the lines to fill in:

  ```yaml
  modules:
    honnef.co/go/tools:
      v0.8.2:
        staticcheck/SA4006: Also reports ...; intended upstream.
  ```

  A changed message counts too, and is listed apart from new and lost findings.
- **golyze no longer has a rule**, because upstream removed it. Explain that in `findings.yaml` too: a configuration that names the rule stops working.
- **A rule lost all of its findings.** A record does not settle this, because nothing shows that the rule still works. If it does, add a repository in which it finds something to the `updates` group.
- **golyze failed on one side.** It crashed, or took longer than three minutes. The error is in the summary.

Each golyze lints everything twice, and what differs between its own two runs is listed and left out. To compare on your machine, with the update in your checkout and `../base` a checkout of the commit before it:

```sh
go build -o /tmp/compare-head ./internal/upstream/compare
(cd ../base && go build -o /tmp/compare-base ./internal/upstream/compare)
/tmp/compare-head plan -base ../base -out /tmp/plan     # /tmp/plan/plan.json names the linters
go run ./bench findings -group updates -plan /tmp/plan -linters staticcheck -base /tmp/compare-base -head /tmp/compare-head -run /tmp/results
/tmp/compare-head report -plan /tmp/plan -results /tmp/results
```

The comparison cannot see:

- behavior behind an option that is not the default
- behavior on an operating system other than the Linux of the runner
- code that appears neither in the repositories nor in the test code. About 30 of the imported modules ship no test code, so only the repositories cover them.
- rules that find nothing in this code on either side. The summary lists them as not verified.
- test code that does not type-check outside its own test, which no rule looks at. The summary counts the files.
- what a linter finds only inside a Go module, in test code without a `go.mod`

To run the check on GitHub for a branch without a pull request, name the commit before the update. It has to be in the history of the branch:

```sh
gh workflow run linter-updates.yaml --ref <branch> -f base=<commit>
```

### The nightly comparison

Eleven repositories do not show every change, so [another workflow](.github/workflows/nightly-findings.yaml) repeats the comparison on `main` every night with the `diag` group of the corpus. It lints only when a module or copy of a linter was updated since the last commit without an open difference.

When findings changed without a record, or a rule lost all of its findings, it opens an issue with the rules and the lines to fill in. The issue closes by itself once `findings.yaml` explains them, or golyze finds the same as before again. Until then every night compares with the same commit, so only the lines of `findings.yaml` that are newer than that commit count. Add them in a pull request that updates no linter: the Linter updates check refuses a record of an earlier update.

A repository that could not be compared is listed in an issue of its own, and keeps the commit from moving on too. When the next night does not settle it, look at who fails:

- **Neither, because the repository could not be fetched**: when it moved, correct its `url` in [`bench/corpus.json`](bench/corpus.json). When it is gone, move it to `excluded` there.
- **Both golyzes, or the newer one**: fix golyze. For a bug of a linter that only its upstream can fix, leave the linter out in that repository with `without` in `corpus.json`, and say why. The summary of each run lists what is left out.
- **Neither, but files do not type-check**: a rule sees nothing in them. Find out why in the repository, such as a C header that the job does not install.
- **Only the older one**, such as with a crash that is fixed since: the two can never be compared. Look at what the newer one finds in the repository, then go on from a commit of `main` that works. No run compares what changed before it:

  ```sh
  gh workflow run nightly-findings.yaml -f base=<commit>
  ```

### Record a copy

1. Put the files in a directory of their own in `internal/third_party`, with the upstream license. Copy whole packages at their upstream paths, and wire them in with a `replace` in `go.mod`, or copy only the files you need.
2. For a copy with a `replace`, add the module to the list of copies in [`renovate.json5`](renovate.json5), so that Renovate does not raise its version in `go.mod` alone. `go test ./internal/renovatetest` compares the two. The Go rules of a repository are built with such a copy, so its packages have to export what those of upstream do. `go test ./internal/upstream` names what is missing.
3. Add the directory to `copies.yaml`, with the upstream `module` and the `version` you copied.
4. Under `files`, list each file that you changed, with the change in a sentence. List a file that has another path upstream or holds parts of upstream files with the paths in `from`.
5. Under `own`, list the files that are not from upstream, such as tests you wrote.
6. Leave out files that are identical to the upstream file at the same path. The test takes every file that is not listed for one, and fails when it differs.
7. Say in a `GOLYZE.md` or `README.md` in the directory why the copy exists, and why its output stays the same.

Text or code that you take from the module into a file outside `internal/third_party` goes under `outside`, by the file's path from the root. Nothing finds such a file for you, so record it when you add it.

To update a copy, take the upstream files again, reapply the changes, and set the new `version`, in `go.mod` too when it replaces the module. A new version in `go.mod` alone fails the test, because the copy would stay as it is.

When a later upstream version changes nothing that matters for a copy, keep the copy and record the version you looked at:

```yaml
    reviewed:
      version: v1.3.0
      reason: Only the command changed, which the copy leaves out.
```

### The daily check of the copies

[A workflow](.github/workflows/upstream-copies.yaml) compares every copy with the latest release of its upstream each day. It opens an issue for an upstream when a file that golyze copied changed after the `version` or `reviewed` of the copy, when rules or options were added, or when [OSV](https://osv.dev) knows a vulnerability of the copied version. An upstream without releases is compared with the latest commit of its default branch, on Mondays.

The issue closes by itself once the copy is updated as in [Record a copy](#record-a-copy), or its record says why it stays as it is. The pull request of an update also gets the comparison of [Update a linter](#update-a-linter). Closed by hand without either, it opens again on the next run. `reviewed` does not settle a vulnerability. When one does not matter for the copy, record that too:

```yaml
    vulnerabilities:
      GO-2026-1234: The copy leaves the server out, which has it.
```

What could not be checked is listed in an issue of its own. To see what the check would write, without writing it:

```sh
go run ./internal/upstream/copies -out /tmp/copies
```

### The comparison with go vet and staticcheck

For the rules it shares with go vet and staticcheck, golyze is meant to report what they report. [A workflow](.github/workflows/nightly-differences.yaml) runs the three with the same versions of the rules every night, over the repositories of the corpus, and keeps an issue open while something differs without a recorded reason. [The benchmark's README](bench/README.md#comparison-with-go-vet-and-staticcheck) says what is compared.

Each difference is settled in one of two ways, and the issue then closes by itself:

- **golyze is wrong.** Fix it.
- **The difference is right.** Say why in [`bench/differences.yaml`](bench/differences.yaml), with the rule and as many of the other fields as it takes to cover nothing else. The summary of each run names the entries that cover nothing any more.

A repository that could not be compared is listed in an issue of its own. The reasons are mostly those of [the nightly comparison](#the-nightly-comparison) of two versions of golyze.

To compare one repository on your machine:

```sh
go run ./bench diff -repo cobra
```

### Add a scheduled check

A workflow that writes issues on a schedule hands a report, which the package [`internal/scheduled`](internal/scheduled) describes, to [`scheduled-issues.yaml`](.github/workflows/scheduled-issues.yaml). That workflow has the only job with `issues: write`: do not give the permission to a job that builds or runs code from other projects. CI of pull requests warns when the last run of a workflow with a schedule failed, and when the last one that succeeded is more than 3 days old, or 10 for a weekly workflow. This needs no change for a new one.

### Update the standard library bundles

golyze ships the facts and types of the standard library in [`internal/stdfacts/data`](internal/stdfacts/data). [A workflow](.github/workflows/stdfacts.yaml) generates them from `main` every day on Linux and macOS. When they differ from the committed ones, it opens or updates one pull request from the branch `stdfacts/update`, as the `golyze-release` App. Merge it after its checks pass. It opens nothing when a platform is missing, for example without a macOS runner; the next run tries again, and `gh workflow run stdfacts.yaml` does so at once.

A pull request that adds an analyzer with facts, changes the options of one or moves the Go release in `bench/corpus.json` has to update them itself, or `TestStdFactsCoverCorpusGo` fails. Run the workflow on its branch, and copy the files of both artifacts into the directory. Do not commit what `just stdfacts` writes on your machine: the types hold the paths of the Go release's files, and the workflow would replace them.

## Issues

The forms in [`.github/ISSUE_TEMPLATE`](.github/ISSUE_TEMPLATE) are for reports from outside. Maintainers and their agents write a bug with the headings of its form, and a feature or task with `Behavior`, `Done when` and `Out of scope`.

- Every issue has a type, which `gh issue create --type` sets: `Bug` when golyze behaves differently from what it documents, crashes, hangs or uses resources without limit, `Feature` when a user would see new or better behavior, and `Task` when users do not see the result.
- An issue that has to wait for another one says so with `--blocked-by <number>`, not only in the text.
- Most issues have no label. `gh label list` says when to add one. The labels are declared in golyze/infra, and one created on GitHub is deleted.
- Work can start on an issue that no open issue blocks and that does not have the label `needs-decision`: `gh issue list --search "-is:blocked -label:needs-decision"`.

## Pull requests

- By opening a pull request, you provide your contribution under the [MIT license](LICENSE) of golyze.
- Commit messages and titles follow [Conventional Commits](https://www.conventionalcommits.org), with a scope when one fits: `fix(worker): ...`. The title becomes the commit on `main` and decides the next version, so the PR title check fails on another form. Mark a breaking change with `!`: `feat(config)!: ...`.
- Code, comments, commit messages and documentation are in English.
- A pull request that makes golyze slower fails the Bench check. When the cost is worth it, a maintainer adds the `bench-accept` label and re-runs the failed jobs. This accepts only the commit whose jobs were re-run: after a new push, remove the label and add it again.
- The `automerge-gate/all-passed` check waits for every other check on the pull request and passes only if none of them failed. It runs again by itself after a change of the title and after a re-run of any job in the Pull request workflow, which holds CI, Bench and the lockfile check. After a re-run of any other check, re-run it too.
- A new workflow that runs on every pull request is called from [`pull-request.yaml`](.github/workflows/pull-request.yaml) and listed in the `needs` of its last job. The gate also waits for a workflow that starts by itself, but holds a runner meanwhile.

## Releases

Merging the release pull request is all it takes to release. The [Release](.github/workflows/release.yaml) workflow opens and updates that pull request, which changes only `VERSION`, after CI has passed on `main`. Its CI also runs [Go rules](docs/custom-rules.md#analyzers) in a release build and the tests about letter case in file names on macOS, which other pull requests do not wait for. The workflow uses [golyze/release-action](https://github.com/golyze/release-action), as the one of `golyze-vscode` does, and acts as the `golyze-release` GitHub App, through [workload federation](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/creating-a-workload-federation-policy-for-a-github-app), so no key is stored. After the merge:

1. The newest commit on `main` gets the tag once it has passed CI, with the changes merged until then. If CI fails, nothing is tagged; merge a fix, and leave `VERSION` as it is.
2. The [Publish](.github/workflows/publish.yaml) workflow builds the archives and the [compiled packages](docs/custom-rules.md#build-from-compiled-packages) for Go rules, signs them with an attestation and publishes the release, which cannot be changed afterwards. If it fails, re-run its failed jobs; the next push to `main` starts it again too. To give up on a version, delete its draft release after the next version is tagged.
3. The [Homebrew](.github/workflows/homebrew.yaml) workflow starts the update of [golyze/homebrew-tap](https://github.com/golyze/homebrew-tap), which verifies the release and commits its formula. It acts as the `golyze-tap` GitHub App, which can start and stop workflows of the tap but not write to it. An update that fails, mostly because GitHub has no macOS runner, is tried up to four times. After that, each push to `main` that passes CI starts it again until the formula is at the latest release; `gh workflow run homebrew.yaml` does so at once.
4. The [Install](.github/workflows/install.yaml) workflow installs the release with mise and Nix on every platform, and compares [both builds of Go rules](#both-builds-of-go-rules) with it. Then it writes the flake in [`release/nix`](release/nix), with the hashes of the archives, to the branch `nix`, as the `golyze-release` App. The flake cannot be on `main`: the archives contain the commit they are built from, so no commit can hold their hashes. A failed update is tried again as for Homebrew. mise reads the releases by itself.

### Follow the releases of Go

A release is built with the Go of the `toolchain` line in `go.mod`, which is the latest stable one, and its notes name it. Where golyze builds from [compiled packages](docs/custom-rules.md#build-from-compiled-packages), the Go rules of users run on it too.

- **After a patch release of Go,** update the `toolchain` line soon, in a pull request with the type `fix`, which calls for a release. Users with another Go version download golyze's.
- **Before a new minor version of Go,** compare the findings of golyze built with the release candidate and with the current Go, on repositories of the [corpus](bench/README.md), with built-in rules and with Go rules. Release with `1.N.0` only when each difference has an explanation. Until such a release, users who have the new Go compile everything.
- **When a release of Go breaks rules,** users can go back with `GOLYZE_RULE_BUILD=full` and a Go of their choice. Release golyze with the Go before it, or with the fix.

### What calls for a release

A commit calls for a release when it is a `feat`, `fix`, `perf`, `revert` or breaking change, and changes a file that reaches users: `cmd`, `golyzemain`, `internal`, `skills`, `go.mod` or `go.sum`, except for tests and the packages in `internal` that golyze does not link. The input `paths` in `release.yaml` lists them. Other commits are part of the next release.

| Version | Meant for | Next version |
|---|---|---|
| `0.0.x` | Trying out the release process | Always the next patch version |
| `0.x`, from `0.1.0` | General use | Minor for `feat` and breaking changes, otherwise patch |

A pull request that adds a rule to a preset or takes one out is a `feat`, or a breaking change, since [presets change only with the minor version](docs/design.md#upgrades-and-rule-changes).

To choose the version yourself, as for `0.1.0`, change `VERSION` in a pull request of your own.

To correct a bad release, release a fix, or a revert of the change when the cause is not clear yet. Only for a version that does harm, such as one that misses violations or breaks code with a fix, also add a [`retract`](https://go.dev/ref/mod#go-mod-file-retract) line to `go.mod`.

To check that this repository built a file you downloaded:

```sh
gh attestation verify golyze_linux_amd64.tar.gz --repo golyze/golyze --signer-workflow golyze/golyze/.github/workflows/publish.yaml
```
