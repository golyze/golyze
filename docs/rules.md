<!-- Generated, do not edit: go test ./internal/doctest -run TestRulesPage -update -->

# Rules

These are the rules built into golyze on `main`. For the version you have installed, `golyze rule list` lists the rules, and [`golyze explain <rule>`](cli.md#golyze-explain) prints the options of one and its level.

- **`recommended`:** the rule is in `golyze:recommended`. Without a `golyze.yaml`, the same rules apply, except those that need [a record](configuration.md#approving-new-suppressions).
- **`golyze:<linter>`:** the rule is in the preset of its linter, such as `golyze:gosec`. `golyze:<linter>/all` has every rule of the linter. See [Presets](configuration.md#presets).
- **Fix:** the rule can offer a [fix](cli.md#fixes).

Linters with several rules: [clickhouselint](#clickhouselint), [decorder](#decorder), [embeddedstructfieldcheck](#embeddedstructfieldcheck), [errorlint](#errorlint), [funcorder](#funcorder), [gocritic](#gocritic), [godoclint](#godoclint), [golyze](#golyze), [gosec](#gosec), [govet](#govet), [iface](#iface), [loggercheck](#loggercheck), [mnd](#mnd), [modernize](#modernize), [revive](#revive), [spancheck](#spancheck), [staticcheck](#staticcheck), [testifylint](#testifylint), [thelper](#thelper), [unqueryvet](#unqueryvet). The others are under [Linters with one rule](#linters-with-one-rule).

## Linters with one rule

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `arangolint/arangodb-usage` | opinionated best practices for arangodb client |  | ✓ |  |
| `asasalint/slice-as-variadic-any` | check for pass \[]any as any in variadic func(...any) |  | ✓ |  |
| `asciicheck/non-ascii-identifier` | Report identifiers with non-ASCII symbols. |  | ✓ |  |
| `bidichk/bidirectional-unicode` | Report dangerous bidirectional unicode control characters. |  | ✓ |  |
| `bodyclose/unclosed-body` | checks whether HTTP response body is closed successfully |  | ✓ |  |
| `canonicalheader/non-canonical-header` | canonicalheader checks whether net/http.Header uses canonical header |  | ✓ | ✓ |
| `containedctx/contained-context` | containedctx is a linter that detects struct contained context.Context field |  | ✓ |  |
| `contextcheck/non-inherited-context` | Report functions that use a non-inherited context. |  | ✓ |  |
| `copyloopvar/copied-loop-var` | a linter detects places where loop variables are copied |  | ✓ | ✓ |
| `cyclop/high-complexity` | Report functions and packages whose cyclomatic complexity is above the limit. |  | ✓ |  |
| `depguard/import-not-allowed` | Report imports that are not in a list of acceptable packages. |  | ✓ |  |
| `dogsled/blank-identifiers` | Report assignments with too many blank identifiers. |  | ✓ |  |
| `dupl/duplicate-code` | Report code fragments duplicated across the package. |  | ✓ |  |
| `dupword/duplicate-word` | Report duplicate words in the source code. |  | ✓ | ✓ |
| `durationcheck/duration-multiplication` | check for two durations multiplied together |  | ✓ |  |
| `err113/dynamic-error` | checks the error handling rules according to the Go 1.13 new error type |  | ✓ | ✓ |
| `errcheck/unchecked-error` | Report calls whose error result is not checked. |  | ✓ |  |
| `errchkjson/unchecked-json-error` | Checks types passed to the json encoding functions. Reports unsupported types and reports occurrences where the check for the returned error can be omitted. |  | ✓ |  |
| `errname/error-naming` | Checks that sentinel errors are prefixed with the `Err` and error types are suffixed with the `Error`. |  | ✓ |  |
| `exhaustive/non-exhaustive` | Report switches and map literals that miss enum members. |  | ✓ |  |
| `exhaustruct/missing-struct-fields` | Deprecated, use exhaustruct\_v5. Report struct literals that leave fields uninitialized. |  | ✓ |  |
| `exhaustruct_v5/missing-struct-fields` | Report struct literals that leave fields uninitialized. |  | ✓ | ✓ |
| `exptostd/exp-to-std` | Detects functions from golang.org/x/exp/ that can be replaced by std functions. | ✓ | ✓ | ✓ |
| `fatcontext/nested-context` | detects nested contexts in loops and function literals |  | ✓ | ✓ |
| `forbidigo/forbidden-identifier` | Forbids identifiers |  | ✓ |  |
| `forcetypeassert/forced-type-assertion` | forcetypeassert is finds type assertions which did forcely |  | ✓ |  |
| `funlen/long-function` | Report functions with too many lines or statements. |  | ✓ |  |
| `ginkgolinter/ginkgo-gomega-usage` | enforces standards of using ginkgo and gomega |  | ✓ | ✓ |
| `gocheckcompilerdirectives/invalid-compiler-directive` | Report misspelled or malformed Go compiler directives. |  | ✓ |  |
| `gochecknoglobals/global-variable` | Report global variables. |  | ✓ |  |
| `gochecknoinits/init-function` | Report init functions. |  | ✓ |  |
| `gochecksumtype/non-exhaustive-sumtype` | check exhaustiveness of sum type switch statements |  | ✓ |  |
| `gocognit/high-complexity` | Report functions whose cognitive complexity is above the limit. |  | ✓ |  |
| `goconst/repeated-string` | Report repeated strings that could be replaced by a constant. |  | ✓ |  |
| `gocyclo/high-complexity` | Report functions whose cyclomatic complexity is above the limit. |  | ✓ |  |
| `godot/comment-period` | Check if comments end in a period. |  | ✓ |  |
| `godox/todo-comment` | Report TODO, BUG and FIXME style keywords in comments. |  | ✓ |  |
| `goheader/header-mismatch` | Report files whose header does not match the configured template. |  | ✓ |  |
| `gomoddirectives/go-mod-directive` | Report replace, retract, exclude and other go.mod directives that are not allowed. |  | ✓ |  |
| `gomodguard/blocked-import` | Deprecated upstream in favor of gomodguard\_v2/blocked-import. Report imports of modules that are blocked or not allowed. |  | ✓ |  |
| `gomodguard_v2/blocked-import` | Report imports of modules that are blocked or not allowed. |  | ✓ |  |
| `goprintffuncname/printf-func-name` | Checks that printf-like functions are named with `f` at the end. |  | ✓ |  |
| `gosmopolitan/non-cosmopolitan` | Report i18n-unfriendly code: watched scripts in string literals and time.Local. |  | ✓ |  |
| `grouper/declaration-grouping` | Report const, import, type and var declarations that are not grouped as configured. |  | ✓ |  |
| `importas/import-alias` | Enforce consistent import aliases. |  | ✓ | ✓ |
| `inamedparam/unnamed-interface-param` | reports interfaces with unnamed method parameters |  | ✓ |  |
| `ineffassign/ineffectual-assignment` | detects when assignments to existing variables are not used |  | ✓ |  |
| `interfacebloat/bloated-interface` | A linter that checks the number of methods inside an interface. |  | ✓ |  |
| `intrange/int-range` | intrange is a linter to find places where for loops could make use of an integer range. |  | ✓ | ✓ |
| `iotamixing/iota-mixing` | Report const blocks that mix iota with explicit values. |  | ✓ |  |
| `ireturn/returns-interface` | Accept Interfaces, Return Concrete Types |  | ✓ |  |
| `lll/long-line` | Report lines longer than the limit. |  | ✓ |  |
| `maintidx/low-maintainability` | Report functions whose maintainability index is below the limit. |  | ✓ |  |
| `makezero/non-zero-length-append` | Find slice declarations with non-zero initial length |  | ✓ |  |
| `mirror/mirror-method` | reports wrong mirror patterns of bytes/strings usage |  | ✓ | ✓ |
| `misspell/misspelling` | Find commonly misspelled English words. |  | ✓ |  |
| `musttag/missing-tag` | enforce field tags in (un)marshaled structs |  | ✓ |  |
| `nakedret/naked-return` | Report naked returns in functions longer than a maximum size. |  | ✓ | ✓ |
| `nestif/nested-if` | Report deeply nested if statements. |  | ✓ |  |
| `nilerr/nil-error-return` | nilerr checks returning nil when err is not nil |  | ✓ |  |
| `nilnesserr/nilness-error` | Reports constructs that checks for err != nil, but returns a different nil value error. | ✓ | ✓ |  |
| `nilnil/nil-nil-return` | Checks that there is no simultaneous return of `nil` error and an invalid value. |  | ✓ |  |
| `nlreturn/missing-newline` | Require a new line before return and branch statements. |  | ✓ | ✓ |
| `noctx/missing-context` | noctx finds function calls without context.Context |  | ✓ |  |
| `noinlineerr/inline-error` | Disallows inline error handling (`if err := ...; err != nil {`) |  | ✓ | ✓ |
| `nonamedreturns/named-return` | Reports all named returns |  | ✓ |  |
| `nosprintfhostport/sprintf-host-port` | Checks for misuse of Sprintf to construct a host with port in a URL. |  | ✓ |  |
| `paralleltest/missing-parallel` | Detects missing usage of t.Parallel() method in your Go test |  | ✓ |  |
| [`perfsprint/faster-alternative`](https://github.com/catenacyber/perfsprint) | Checks that fmt.Sprintf can be replaced with a faster alternative. |  | ✓ | ✓ |
| `prealloc/slice-prealloc` | Find slice declarations that could potentially be pre-allocated |  | ✓ |  |
| `predeclared/shadows-predeclared` | find declarations that shadow Go's predeclared identifiers |  | ✓ |  |
| `promlinter/metric-naming` | Check Prometheus metric names with promlint. |  | ✓ |  |
| `protogetter/use-getter` | Reports direct reads from proto message fields when getters should be used |  | ✓ | ✓ |
| `reassign/reassigned-package-variable` | Checks that package variables are not reassigned |  | ✓ |  |
| `recvcheck/mixed-receivers` | checks for receiver type consistency |  | ✓ |  |
| `rowserrcheck/unchecked-rows-err` | Checks whether Rows.Err of rows is checked successfully. |  | ✓ |  |
| [`sloglint/slog-style`](https://go-simpler.org/sloglint) | Ensures consistent code style when using log/slog. |  | ✓ | ✓ |
| `sqlclosecheck/unclosed-sql-resource` | Checks that sql.Rows, sql.Stmt, sqlx.NamedStmt, pgx.Query are closed. |  | ✓ |  |
| `tagalign/tag-alignment` | Report struct tags that are not aligned or sorted. |  | ✓ | ✓ |
| `tagliatelle/tag-case` | Report struct tag names that do not follow the configured case. |  | ✓ |  |
| `testableexamples/missing-example-output` | linter checks if examples are testable (have an expected output) |  | ✓ |  |
| `testpackage/external-test-package` | linter that makes you use a separate \_test package |  | ✓ |  |
| `tparallel/parallel-usage` | tparallel detects inappropriate usage of t.Parallel() method in your Go test codes. |  | ✓ |  |
| `unconvert/unnecessary-conversion` | Report type conversions that do not change the type. |  | ✓ |  |
| `unparam/unused-param` | Reports unused function parameters |  | ✓ |  |
| `unused/unused-object` | checks for unused constants, variables, functions and types |  | ✓ |  |
| `usestdlibvars/stdlib-variable` | A linter that detect the possibility to use variables/constants from the Go standard library. |  | ✓ | ✓ |
| `usetesting/testing-helper` | Reports uses of functions with replacement inside the testing package. |  | ✓ | ✓ |
| `varnamelen/short-variable-name` | Report variable names that are too short for the scope of their usage. |  | ✓ |  |
| `wastedassign/wasted-assignment` | wastedassign finds wasted assignment statements. |  | ✓ |  |
| `whitespace/unnecessary-newline` | Report unnecessary newlines at the start and end of blocks. |  | ✓ | ✓ |
| `wrapcheck/unwrapped-error` | Checks that errors returned from external packages are wrapped |  | ✓ |  |
| `wsl/whitespace` | Deprecated, use wsl\_v5. Add or remove empty lines. |  | ✓ | ✓ |
| `wsl_v5/whitespace` | Add or remove empty lines. |  | ✓ | ✓ |
| `zerologlint/undispatched-event` | Detects the wrong usage of `zerolog` that a user forgets to dispatch with `Send` or `Msg` |  | ✓ |  |

## clickhouselint

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `clickhouselint/chrowserrcheck` | chrowserrcheck checks whether ClickHouse driver Rows.Err is called after Rows.Next() |  | ✓ |  |
| `clickhouselint/chbatchclosecheck` | chbatchclosecheck checks whether defer batch.Close() is called on ClickHouse driver Batch variables |  | ✓ |  |

## decorder

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `decorder/dec-num` | Report multiple type, const or var declarations that are not grouped. |  |  |  |
| `decorder/dec-order` | Report declarations that are not in the configured order. |  |  |  |
| `decorder/init-func-first` | Report init functions that are not the first function in the file. |  |  |  |

## embeddedstructfieldcheck

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`embeddedstructfieldcheck/forbid-mutex`](https://github.com/manuelarte/embeddedstructfieldcheck) | Report sync.Mutex and sync.RWMutex embedded in a struct. |  |  |  |
| [`embeddedstructfieldcheck/misplaced-embedded-field`](https://github.com/manuelarte/embeddedstructfieldcheck) | Report embedded fields listed after regular fields. |  | ✓ |  |
| [`embeddedstructfieldcheck/empty-line`](https://github.com/manuelarte/embeddedstructfieldcheck) | Report a missing empty line between embedded and regular fields. |  | ✓ | ✓ |

## errorlint

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `errorlint/errorf` | Report fmt.Errorf calls that format an error with a verb other than %w. |  | ✓ | ✓ |
| `errorlint/asserts` | Report type assertions and type switches on errors, which miss wrapped errors. |  | ✓ | ✓ |
| `errorlint/comparison` | Report comparisons of errors with == and !=, which miss wrapped errors. |  | ✓ | ✓ |

## funcorder

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`funcorder/constructor`](https://github.com/manuelarte/funcorder) | Report constructors placed before their struct or after its methods. |  | ✓ |  |
| [`funcorder/struct-method`](https://github.com/manuelarte/funcorder) | Report unexported methods placed before exported ones. |  | ✓ |  |
| [`funcorder/function`](https://github.com/manuelarte/funcorder) | Report unexported functions placed before exported ones. |  |  |  |

## gocritic

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `gocritic/appendAssign` | Detects suspicious append result assignments |  | ✓ |  |
| `gocritic/appendCombine` | Detects `append` chains to the same slice that can be done in a single `append` call |  |  |  |
| `gocritic/argOrder` | Detects suspicious arguments order |  | ✓ |  |
| `gocritic/assignOp` | Detects assignments that can be simplified by using assignment operators |  | ✓ |  |
| `gocritic/badCall` | Detects suspicious function calls |  | ✓ |  |
| `gocritic/badCond` | Detects suspicious condition expressions |  | ✓ |  |
| `gocritic/badLock` | Detects suspicious mutex lock/unlock operations |  |  |  |
| `gocritic/badRegexp` | Detects suspicious regexp patterns |  |  |  |
| `gocritic/badSorting` | Detects bad usage of sort package |  |  |  |
| `gocritic/badSyncOnceFunc` | Detects bad usage of sync.OnceFunc |  |  |  |
| `gocritic/boolExprSimplify` | Detects bool expressions that can be simplified |  |  |  |
| `gocritic/builtinShadow` | Detects when predeclared identifiers are shadowed in assignments |  |  |  |
| `gocritic/builtinShadowDecl` | Detects top-level declarations that shadow the predeclared identifiers |  |  |  |
| `gocritic/captLocal` | Detects capitalized names for local variables |  | ✓ |  |
| `gocritic/caseOrder` | Detects erroneous case order inside switch statements |  | ✓ |  |
| `gocritic/codegenComment` | Detects malformed 'code generated' file comments |  | ✓ |  |
| `gocritic/commentFormatting` | Detects comments with non-idiomatic formatting |  | ✓ |  |
| `gocritic/commentedOutCode` | Detects commented-out code inside function bodies |  |  |  |
| `gocritic/commentedOutImport` | Detects commented-out imports |  |  |  |
| `gocritic/defaultCaseOrder` | Detects when default case in switch isn't on 1st or last position |  | ✓ |  |
| `gocritic/deferInLoop` | Detects loops inside functions that use defer |  |  |  |
| `gocritic/deferUnlambda` | Detects deferred function literals that can be simplified |  |  |  |
| `gocritic/deprecatedComment` | Detects malformed 'deprecated' doc-comments |  | ✓ |  |
| `gocritic/docStub` | Detects comments that silence go lint complaints about doc-comment |  |  |  |
| `gocritic/dupArg` | Detects suspicious duplicated arguments |  | ✓ |  |
| `gocritic/dupBranchBody` | Detects duplicated branch bodies inside conditional statements |  | ✓ |  |
| `gocritic/dupCase` | Detects duplicated case clauses inside switch or select statements |  | ✓ |  |
| `gocritic/dupImport` | Detects multiple imports of the same package under different aliases |  |  |  |
| `gocritic/dupOption` | Detects duplicated option function arguments in variadic function calls |  |  |  |
| `gocritic/dupSubExpr` | Detects suspicious duplicated sub-expressions |  | ✓ |  |
| `gocritic/dynamicFmtString` | Detects suspicious formatting strings usage |  |  |  |
| `gocritic/elseif` | Detects else with nested if statement that can be replaced with else-if |  | ✓ |  |
| `gocritic/emptyDecl` | Detects suspicious empty declarations blocks |  |  |  |
| `gocritic/emptyFallthrough` | Detects fallthrough that can be avoided by using multi case values |  |  |  |
| `gocritic/emptyStringTest` | Detects empty string checks that can be written more idiomatically |  |  |  |
| `gocritic/equalFold` | Detects unoptimal strings/bytes case-insensitive comparison |  |  |  |
| `gocritic/evalOrder` | Detects unwanted dependencies on the evaluation order |  |  |  |
| `gocritic/exitAfterDefer` | Detects calls to exit/fatal inside functions that use defer |  | ✓ |  |
| `gocritic/exposedSyncMutex` | Detects exposed methods from sync.Mutex and sync.RWMutex |  |  |  |
| `gocritic/externalErrorReassign` | Detects suspicious reassignment of error from another package |  |  |  |
| `gocritic/filepathJoin` | Detects problems in filepath.Join() function calls |  |  |  |
| `gocritic/flagDeref` | Detects immediate dereferencing of `flag` package pointers |  | ✓ |  |
| `gocritic/flagName` | Detects suspicious flag names |  | ✓ |  |
| `gocritic/hexLiteral` | Detects hex literals that have mixed case letter digits |  |  |  |
| `gocritic/httpNoBody` | Detects nil usages in http.NewRequest calls, suggesting http.NoBody as an alternative |  |  |  |
| `gocritic/hugeParam` | Detects params that incur excessive amount of copying |  |  |  |
| `gocritic/ifElseChain` | Detects repeated if-else statements and suggests to replace them with switch statement |  | ✓ |  |
| `gocritic/importShadow` | Detects when imported package names shadowed in the assignments |  |  |  |
| `gocritic/indexAlloc` | Detects strings.Index calls that may cause unwanted allocs |  |  |  |
| `gocritic/initClause` | Detects non-assignment statements inside if/switch init clause |  |  |  |
| `gocritic/mapKey` | Detects suspicious map literal keys |  | ✓ |  |
| `gocritic/methodExprCall` | Detects method expression call that can be replaced with a method call |  |  |  |
| `gocritic/nestingReduce` | Finds where nesting level could be reduced |  |  |  |
| `gocritic/newDeref` | Detects immediate dereferencing of `new` expressions |  | ✓ |  |
| `gocritic/nilValReturn` | Detects return statements those results evaluate to nil |  |  |  |
| `gocritic/octalLiteral` | Detects old-style octal literals |  |  |  |
| `gocritic/offBy1` | Detects various off-by-one kind of errors |  | ✓ |  |
| `gocritic/paramTypeCombine` | Detects if function parameters could be combined by type and suggest the way to do it |  |  |  |
| `gocritic/preferDecodeRune` | Detects expressions like \[]rune(s)\[0] that may cause unwanted rune slice allocation |  |  |  |
| `gocritic/preferFilepathJoin` | Detects concatenation with os.PathSeparator which can be replaced with filepath.Join |  |  |  |
| `gocritic/preferFprint` | Detects fmt.Sprint(f/ln) calls which can be replaced with fmt.Fprint(f/ln) |  |  |  |
| `gocritic/preferStringWriter` | Detects w.Write or io.WriteString calls which can be replaced with w.WriteString |  |  |  |
| `gocritic/preferWriteByte` | Detects WriteRune calls with rune literal argument that is single byte and reports to use WriteByte instead |  |  |  |
| `gocritic/ptrToRefParam` | Detects input and output parameters that have a type of pointer to referential type |  |  |  |
| `gocritic/rangeAppendAll` | Detects append all its data while range it |  |  |  |
| `gocritic/rangeExprCopy` | Detects expensive copies of `for` loop range expressions |  |  |  |
| `gocritic/rangeValCopy` | Detects loops that copy big objects during each iteration |  |  |  |
| `gocritic/redundantSprint` | Detects redundant fmt.Sprint calls |  |  |  |
| `gocritic/regexpMust` | Detects `regexp.Compile*` that can be replaced with `regexp.MustCompile*` |  | ✓ |  |
| `gocritic/regexpPattern` | Detects suspicious regexp patterns |  |  |  |
| `gocritic/regexpSimplify` | Detects regexp patterns that can be simplified |  |  |  |
| `gocritic/returnAfterHttpError` | Detects suspicious http.Error call without following return |  |  |  |
| `gocritic/ruleguard` | Runs user-defined rules using ruleguard linter |  |  |  |
| `gocritic/singleCaseSwitch` | Detects switch statements that could be better written as if statement |  | ✓ |  |
| `gocritic/sliceClear` | Detects slice clear loops, suggests an idiom that is recognized by the Go compiler |  |  |  |
| `gocritic/sloppyLen` | Detects usage of `len` when result is obvious or doesn't make sense |  | ✓ |  |
| `gocritic/sloppyReassign` | Detects suspicious/confusing re-assignments |  |  |  |
| `gocritic/sloppyTypeAssert` | Detects redundant type assertions |  | ✓ |  |
| `gocritic/sortSlice` | Detects suspicious sort.Slice calls |  |  |  |
| `gocritic/sprintfQuotedString` | Detects manually quoted "%s" directives that can be replaced with %q or %#q |  |  |  |
| `gocritic/sqlQuery` | Detects issue in Query() and Exec() calls |  |  |  |
| `gocritic/stringConcatSimplify` | Detects string concat operations that can be simplified |  |  |  |
| `gocritic/stringXbytes` | Detects redundant conversions between string and \[]byte |  |  |  |
| `gocritic/stringsCompare` | Detects strings.Compare usage | ✓ |  |  |
| `gocritic/switchTrue` | Detects switch-over-bool statements that use explicit `true` tag value |  | ✓ |  |
| `gocritic/syncMapLoadAndDelete` | Detects sync.Map load+delete operations that can be replaced with LoadAndDelete |  |  |  |
| `gocritic/timeExprSimplify` | Detects manual conversion to milli- or microseconds |  |  |  |
| `gocritic/todoCommentWithoutDetail` | Detects TODO comments without detail/assignee |  |  |  |
| `gocritic/tooManyResultsChecker` | Detects function with too many results |  |  |  |
| `gocritic/truncateCmp` | Detects potential truncation issues when comparing ints of different sizes |  |  |  |
| `gocritic/typeAssertChain` | Detects repeated type assertions and suggests to replace them with type switch statement |  |  |  |
| `gocritic/typeDefFirst` | Detects method declarations preceding the type definition itself |  |  |  |
| `gocritic/typeSwitchVar` | Detects type switches that can benefit from type guard clause with variable |  | ✓ |  |
| `gocritic/typeUnparen` | Detects unneeded parenthesis inside type expressions and suggests to remove them |  |  |  |
| `gocritic/uncheckedInlineErr` | Detects unchecked errors in if statements |  |  |  |
| `gocritic/underef` | Detects dereference expressions that can be omitted |  | ✓ |  |
| `gocritic/unlabelStmt` | Detects redundant statement labels |  |  |  |
| `gocritic/unlambda` | Detects function literals that can be simplified |  | ✓ |  |
| `gocritic/unnamedResult` | Detects unnamed results that may benefit from names |  |  |  |
| `gocritic/unnecessaryBlock` | Detects unnecessary braced statement blocks |  |  |  |
| `gocritic/unnecessaryDefer` | Detects redundantly deferred calls |  |  |  |
| `gocritic/unslice` | Detects slice expressions that can be simplified to sliced expression itself |  | ✓ |  |
| `gocritic/valSwap` | Detects value swapping code that are not using parallel assignment |  | ✓ |  |
| `gocritic/weakCond` | Detects conditions that are unsafe due to not being exhaustive |  |  |  |
| `gocritic/whyNoLint` | Ensures that `//nolint` comments include an explanation |  |  |  |
| `gocritic/wrapperFunc` | Detects function calls that can be replaced with convenience wrappers |  | ✓ |  |
| `gocritic/yodaStyleExpr` | Detects Yoda style expressions and suggests to replace them |  |  |  |
| `gocritic/zeroByteRepeat` | Detects bytes.Repeat with 0 value |  |  |  |

## godoclint

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`godoclint/pkg-doc`](https://github.com/godoc-lint/godoc-lint) | Package godoc must start with the package name. |  | ✓ |  |
| [`godoclint/single-pkg-doc`](https://github.com/godoc-lint/godoc-lint) | A package must have a single godoc. |  | ✓ |  |
| [`godoclint/require-pkg-doc`](https://github.com/godoc-lint/godoc-lint) | A package must have a godoc. |  |  |  |
| [`godoclint/start-with-name`](https://github.com/godoc-lint/godoc-lint) | Symbol godoc must start with the symbol name. |  | ✓ |  |
| [`godoclint/require-doc`](https://github.com/godoc-lint/godoc-lint) | Symbols must have a godoc. |  |  |  |
| [`godoclint/deprecated`](https://github.com/godoc-lint/godoc-lint) | Deprecation notes must be formatted correctly. |  | ✓ |  |
| [`godoclint/require-stdlib-doclink`](https://github.com/godoc-lint/godoc-lint) | Standard library symbols in godoc must be doc links. |  |  |  |
| [`godoclint/max-len`](https://github.com/godoc-lint/godoc-lint) | Godoc lines must not be too long. |  |  |  |
| [`godoclint/no-unused-link`](https://github.com/godoc-lint/godoc-lint) | Godoc link definitions must be used. |  |  |  |

## golyze

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `golyze/invalid-suppression` | Report a mistake in a //golyze:ignore comment. Always an error; golyze.yaml cannot set it. |  |  |  |
| `golyze/suppression-reason` | Report a //golyze:ignore comment without a reason. |  |  |  |
| `golyze/unused-suppression` | Report a rule ID in a //golyze:ignore comment that suppressed nothing. |  |  | ✓ |
| `golyze/foreign-suppression` | Report a suppression comment of another tool, such as //nolint or #nosec. | ✓ | ✓ |  |
| `golyze/new-suppression` | Report a //golyze:ignore or //golyze:ignore-file comment that nobody has approved. | ✓ | ✓ |  |
| `golyze/weakened-config` | Report a weaker golyze.yaml or a changed rule of the repository without approval. | ✓ | ✓ |  |
| `golyze/missing-baseline` | Report a module that has no approved configuration in its baseline. | ✓ | ✓ |  |
| `golyze/nil-wrap` | Report wrapping an error that is known to be nil. |  |  |  |
| `golyze/lost-write` | Report a change to a copy of a struct that nothing reads. |  |  |  |
| `golyze/late-header` | Report a response header that is changed after it was sent. |  |  |  |
| `golyze/new-pointer-comparison` | Report comparing with the address of a new value. |  |  |  |
| `golyze/scanner-err-in-loop` | Report Scanner.Err checked only inside the Scan loop. |  |  |  |
| `golyze/local-time-as-utc` | Report local time written as UTC. |  |  |  |

## gosec

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `gosec/G101` | Look for hardcoded credentials |  | ✓ |  |
| `gosec/G102` | Bind to all interfaces |  | ✓ |  |
| `gosec/G103` | Audit the use of unsafe block |  | ✓ |  |
| `gosec/G104` | Audit errors not checked |  | ✓ |  |
| `gosec/G106` | Audit the use of ssh.InsecureIgnoreHostKey function |  | ✓ |  |
| `gosec/G107` | Url provided to HTTP request as taint input |  | ✓ |  |
| `gosec/G108` | Profiling endpoint is automatically exposed |  | ✓ |  |
| `gosec/G109` | Converting strconv.Atoi result to int32/int16 |  | ✓ |  |
| `gosec/G110` | Detect io.Copy instead of io.CopyN when decompression |  | ✓ |  |
| `gosec/G111` | Detect http.Dir('/') as a potential risk |  | ✓ |  |
| `gosec/G112` | Detect ReadHeaderTimeout not configured as a potential risk |  | ✓ |  |
| `gosec/G113` | HTTP request smuggling via conflicting headers or bare LF in body parsing |  | ✓ |  |
| `gosec/G114` | Use of net/http serve function that has no support for setting timeouts |  | ✓ |  |
| `gosec/G115` | Type conversion which leads to integer overflow |  | ✓ |  |
| `gosec/G116` | Detect Trojan Source attacks using bidirectional Unicode characters |  | ✓ |  |
| `gosec/G117` | Potential exposure of secrets via JSON/YAML/XML/TOML marshaling |  | ✓ |  |
| `gosec/G118` | Context propagation failure leading to goroutine/resource leaks |  | ✓ |  |
| `gosec/G119` | Unsafe redirect policy may propagate sensitive headers |  | ✓ |  |
| `gosec/G120` | Unbounded form parsing in HTTP handlers can cause memory exhaustion |  | ✓ |  |
| `gosec/G121` | Unsafe CrossOriginProtection bypass patterns |  | ✓ |  |
| `gosec/G122` | Filesystem TOCTOU race risk in filepath.Walk/WalkDir callbacks |  | ✓ |  |
| `gosec/G123` | TLS resumption may bypass VerifyPeerCertificate when VerifyConnection is unset |  | ✓ |  |
| `gosec/G124` | Insecure HTTP cookie configuration missing Secure, HttpOnly, or SameSite attributes |  | ✓ |  |
| `gosec/G125` | Detect unescaped elements in url.JoinPath calls |  | ✓ |  |
| `gosec/G201` | SQL query construction using format string |  | ✓ |  |
| `gosec/G202` | SQL query construction using string concatenation |  | ✓ |  |
| `gosec/G203` | Use of unescaped data in HTML templates |  | ✓ |  |
| `gosec/G204` | Audit use of command execution |  | ✓ |  |
| `gosec/G301` | Poor file permissions used when creating a directory |  | ✓ |  |
| `gosec/G302` | Poor file permissions used when creation file or using chmod |  | ✓ |  |
| `gosec/G303` | Creating tempfile using a predictable path |  | ✓ |  |
| `gosec/G304` | File path provided as taint input |  | ✓ |  |
| `gosec/G305` | File path traversal when extracting zip archive |  | ✓ |  |
| `gosec/G306` | Poor file permissions used when writing to a file |  | ✓ |  |
| `gosec/G307` | Poor file permissions used when creating a file with os.Create |  | ✓ |  |
| `gosec/G401` | Detect the usage of MD5 or SHA1 |  | ✓ |  |
| `gosec/G402` | Look for bad TLS connection settings |  | ✓ |  |
| `gosec/G403` | Ensure minimum RSA key length of 2048 bits |  | ✓ |  |
| `gosec/G404` | Insecure random number source (rand) |  | ✓ |  |
| `gosec/G405` | Detect the usage of DES or RC4 |  | ✓ |  |
| `gosec/G406` | Detect the usage of deprecated MD4 or RIPEMD160 |  | ✓ |  |
| `gosec/G407` | Use of hardcoded IV/nonce for encryption |  | ✓ |  |
| `gosec/G408` | Stateful misuse of ssh.PublicKeyCallback leading to auth bypass |  | ✓ |  |
| `gosec/G409` | Comparison of an HMAC digest is not constant-time |  | ✓ |  |
| `gosec/G501` | Import blocklist: crypto/md5 |  | ✓ |  |
| `gosec/G502` | Import blocklist: crypto/des |  | ✓ |  |
| `gosec/G503` | Import blocklist: crypto/rc4 |  | ✓ |  |
| `gosec/G504` | Import blocklist: net/http/cgi |  | ✓ |  |
| `gosec/G505` | Import blocklist: crypto/sha1 |  | ✓ |  |
| `gosec/G506` | Import blocklist: golang.org/x/crypto/md4 |  | ✓ |  |
| `gosec/G507` | Import blocklist: golang.org/x/crypto/ripemd160 |  | ✓ |  |
| `gosec/G601` | Implicit memory aliasing in RangeStmt |  | ✓ |  |
| `gosec/G602` | Possible slice bounds out of range |  | ✓ |  |
| `gosec/G701` | SQL injection via taint analysis |  | ✓ |  |
| `gosec/G702` | Command injection via taint analysis |  | ✓ |  |
| `gosec/G703` | Path traversal via taint analysis |  | ✓ |  |
| `gosec/G704` | SSRF via taint analysis |  | ✓ |  |
| `gosec/G705` | XSS via taint analysis |  | ✓ |  |
| `gosec/G706` | Log injection via taint analysis |  | ✓ |  |
| `gosec/G707` | SMTP command/header injection via taint analysis |  | ✓ |  |
| `gosec/G708` | Server-side template injection via taint analysis |  | ✓ |  |
| `gosec/G709` | Unsafe deserialization of untrusted data via taint analysis |  | ✓ |  |
| `gosec/G710` | Open redirect via taint analysis |  | ✓ |  |

## govet

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`govet/appends`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/appends) | check for missing values after append | ✓ | ✓ |  |
| [`govet/asmdecl`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/asmdecl) | report mismatches between assembly files and Go declarations | ✓ | ✓ |  |
| [`govet/assign`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/assign) | check for useless assignments | ✓ | ✓ | ✓ |
| [`govet/atomic`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/atomic) | check for common mistakes using the sync/atomic package | ✓ | ✓ |  |
| [`govet/atomicalign`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/atomicalign) | check for non-64-bits-aligned arguments to sync/atomic functions |  |  |  |
| [`govet/bools`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/bools) | check for common mistakes involving boolean operators | ✓ | ✓ |  |
| [`govet/buildtag`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/buildtag) | check //go:build and // +build directives | ✓ | ✓ |  |
| [`govet/cgocall`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/cgocall) | detect some violations of the cgo pointer passing rules | ✓ | ✓ |  |
| [`govet/composites`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/composite) | check for unkeyed composite literals |  | ✓ | ✓ |
| [`govet/copylocks`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/copylock) | check for locks erroneously passed by value |  | ✓ |  |
| [`govet/deepequalerrors`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/deepequalerrors) | check for calls of reflect.DeepEqual on error values |  |  |  |
| [`govet/defers`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/defers) | report common mistakes in defer statements | ✓ | ✓ |  |
| [`govet/directive`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/directive) | check Go toolchain directives such as //go:debug | ✓ | ✓ |  |
| [`govet/errorsas`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/errorsas) | report passing non-pointer or non-error values to errors.As | ✓ | ✓ |  |
| [`govet/fieldalignment`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/fieldalignment) | find structs that would use less memory if their fields were sorted |  |  | ✓ |
| [`govet/findcall`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/findcall) | find calls to a particular function |  |  | ✓ |
| [`govet/framepointer`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/framepointer) | report assembly that clobbers the frame pointer before saving it | ✓ | ✓ |  |
| [`govet/hostport`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/hostport) | check format of addresses passed to net.Dial |  | ✓ | ✓ |
| [`govet/httpmux`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/httpmux) | report using Go 1.22 enhanced ServeMux patterns in older Go versions |  |  |  |
| [`govet/httpresponse`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/httpresponse) | check for mistakes using HTTP responses | ✓ | ✓ |  |
| [`govet/ifaceassert`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/ifaceassert) | detect impossible interface-to-interface type assertions | ✓ | ✓ |  |
| [`govet/inline`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/inline) | apply fixes based on 'go:fix inline' comment directives |  | ✓ | ✓ |
| [`govet/loopclosure`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/loopclosure) | check references to loop variables from within nested functions | ✓ | ✓ |  |
| [`govet/lostcancel`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/lostcancel) | check cancel func returned by context.WithCancel is called |  | ✓ |  |
| [`govet/nilfunc`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/nilfunc) | check for useless comparisons between functions and nil | ✓ | ✓ |  |
| [`govet/nilness`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/nilness) | check for redundant or impossible nil comparisons |  |  |  |
| [`govet/printf`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/printf) | check consistency of Printf format strings and arguments | ✓ | ✓ | ✓ |
| [`govet/reflectvaluecompare`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/reflectvaluecompare) | check for comparing reflect.Value values with == or reflect.DeepEqual |  |  |  |
| [`govet/shadow`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/shadow) | check for possible unintended shadowing of variables |  |  |  |
| [`govet/shift`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/shift) | check for shifts that equal or exceed the width of the integer | ✓ | ✓ |  |
| [`govet/sigchanyzer`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sigchanyzer) | check for unbuffered channel of os.Signal | ✓ | ✓ | ✓ |
| [`govet/slog`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/slog) | check for invalid structured logging calls | ✓ | ✓ |  |
| [`govet/sortslice`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sortslice) | check the argument type of sort.Slice |  |  | ✓ |
| [`govet/sqlrowserr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sqlrowserr) | report failure to check sql.Rows.Err | ✓ not in tests |  |  |
| [`govet/stdmethods`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stdmethods) | check signature of methods of well-known interfaces |  | ✓ |  |
| [`govet/stdversion`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stdversion) | report uses of too-new standard library symbols | ✓ | ✓ |  |
| [`govet/stringintconv`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stringintconv) | check for string(int) conversions | ✓ | ✓ | ✓ |
| [`govet/structtag`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/structtag) | check that struct field tags conform to reflect.StructTag.Get | ✓ | ✓ |  |
| [`govet/testinggoroutine`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/testinggoroutine) | report calls to (\*testing.T).Fatal from goroutines started by a test | ✓ | ✓ |  |
| [`govet/tests`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/tests) | check for common mistaken usages of tests and examples | ✓ | ✓ |  |
| [`govet/timeformat`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/timeformat) | check for calls of (time.Time).Format or time.Parse with 2006-02-01 | ✓ | ✓ | ✓ |
| [`govet/unmarshal`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unmarshal) | report passing non-pointer or non-interface values to unmarshal | ✓ | ✓ |  |
| [`govet/unreachable`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unreachable) | check for unreachable code |  | ✓ | ✓ |
| [`govet/unsafeptr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unsafeptr) | check for invalid conversions of uintptr to unsafe.Pointer | ✓ | ✓ |  |
| [`govet/unusedresult`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unusedresult) | check for unused results of calls to some functions | ✓ | ✓ |  |
| [`govet/unusedwrite`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unusedwrite) | checks for unused writes |  |  |  |
| [`govet/waitgroup`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/waitgroup) | check for misuses of sync.WaitGroup | ✓ | ✓ |  |

## iface

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`iface/identical`](https://pkg.go.dev/github.com/uudashr/iface/identical) | Detects interfaces within the same package that have identical methods or type constraints. |  | ✓ |  |
| [`iface/unused`](https://pkg.go.dev/github.com/uudashr/iface/unused) | Detects interfaces which are not used anywhere in the same package where they are defined. Exported interfaces are reported without a suggested fix, since they may be used by other packages. |  |  | ✓ |
| [`iface/opaque`](https://pkg.go.dev/github.com/uudashr/iface/opaque) | Detects functions that return an interface type, but only ever return a single concrete implementation. |  |  | ✓ |
| [`iface/unexported`](https://pkg.go.dev/github.com/uudashr/iface/unexported) | Detects interfaces which are not exported but are used as parameters or return values in exported functions or methods. |  |  |  |
| [`iface/unusedmethod`](https://pkg.go.dev/github.com/uudashr/iface/unusedmethod) | Detects interface methods that are never used anywhere in the same package where they are defined. A method is considered used only when invoked or referenced through a value of the interface type; merely implementing the interface does not count as a use. Exported methods are reported without a suggested fix, since they may be used by other packages. |  |  | ✓ |

## loggercheck

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `loggercheck/kitlog` | Check key-value pairs of kitlog calls. |  | ✓ |  |
| `loggercheck/klog` | Check key-value pairs of klog calls. |  | ✓ |  |
| `loggercheck/logr` | Check key-value pairs of logr calls. |  | ✓ |  |
| `loggercheck/slog` | Check key-value pairs of slog calls. |  | ✓ |  |
| `loggercheck/zap` | Check key-value pairs of zap calls. |  | ✓ |  |
| `loggercheck/custom-rules` | Check key-value pairs of the functions the rules option lists. |  | ✓ |  |

## mnd

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `mnd/argument` | magic number detector: argument |  | ✓ |  |
| `mnd/case` | magic number detector: case |  | ✓ |  |
| `mnd/condition` | magic number detector: condition |  | ✓ |  |
| `mnd/operation` | magic number detector: operation |  | ✓ |  |
| `mnd/return` | magic number detector: return |  | ✓ |  |
| `mnd/assign` | magic number detector: assign |  | ✓ |  |

## modernize

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`modernize/any`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_any) | replace interface{} with any |  | ✓ | ✓ |
| [`modernize/atomictypes`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_atomictypes) | replace basic types in sync/atomic calls with atomic types | ✓ not in tests | ✓ | ✓ |
| [`modernize/embedlit`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_embedlit) | simplify references to embedded fields in composite literals |  | ✓ | ✓ |
| [`modernize/errorsastype`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_errorsastype) | replace errors.As with errors.AsType\[T] | ✓ | ✓ | ✓ |
| [`modernize/forvar`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_forvar) | remove redundant re-declaration of loop variables | ✓ | ✓ | ✓ |
| [`modernize/importcomment`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_importcomment) | remove obsolete comments specifying canonical import path |  | ✓ | ✓ |
| [`modernize/mapsloop`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_mapsloop) | replace explicit loops over maps with calls to maps package | ✓ | ✓ | ✓ |
| [`modernize/minmax`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_minmax) | replace if/else statements with calls to min or max | ✓ | ✓ | ✓ |
| [`modernize/newexpr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_newexpr) | simplify code by using go1.26's new(expr) |  | ✓ | ✓ |
| [`modernize/plusbuild`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_plusbuild) | remove obsolete //+build comments | ✓ | ✓ | ✓ |
| [`modernize/rangeint`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_rangeint) | replace 3-clause for loops with for-range over integers |  | ✓ | ✓ |
| [`modernize/reflecttypeassert`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_reflecttypeassert) | replace v.Interface().(T) with reflect.TypeAssert\[T](v) |  | ✓ | ✓ |
| [`modernize/reflecttypefor`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_reflecttypefor) | replace reflect.TypeOf(x) with TypeFor\[T]() |  | ✓ | ✓ |
| [`modernize/slicesbackward`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicesbackward) | replace backward loops over slices with slices.Backward |  | ✓ | ✓ |
| [`modernize/slicesclip`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicesclip) | replace three-index slice expressions with slices.Clip |  | ✓ | ✓ |
| [`modernize/slicescontains`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicescontains) | replace loops with slices.Contains or slices.ContainsFunc | ✓ | ✓ | ✓ |
| [`modernize/slicessort`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicessort) | replace sort.Slice with slices.Sort for basic types | ✓ | ✓ | ✓ |
| [`modernize/stditerators`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stditerators) | use iterators instead of Len/At-style APIs | ✓ | ✓ | ✓ |
| [`modernize/stringscut`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringscut) | replace strings.Index etc. with strings.Cut |  | ✓ | ✓ |
| [`modernize/stringscutprefix`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringscutprefix) | replace HasPrefix/TrimPrefix with CutPrefix | ✓ | ✓ | ✓ |
| [`modernize/stringsseq`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringsseq) | replace ranging over Split/Fields with SplitSeq/FieldsSeq |  | ✓ | ✓ |
| [`modernize/stringsbuilder`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringsbuilder) | replace += with strings.Builder |  | ✓ | ✓ |
| [`modernize/testingcontext`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_testingcontext) | replace context.WithCancel with t.Context in tests | ✓ | ✓ | ✓ |
| [`modernize/unsafefuncs`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_unsafefuncs) | replace unsafe pointer arithmetic with function calls |  | ✓ | ✓ |
| [`modernize/waitgroupgo`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_waitgroupgo) | replace wg.Add(1)/go/wg.Done() with wg.Go | ✓ | ✓ | ✓ |

## revive

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`revive/add-constant`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#add-constant) | Suggests using constant for magic numbers and string literals. |  |  |  |
| [`revive/argument-limit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#argument-limit) | Specifies the maximum number of arguments a function can receive. |  |  |  |
| [`revive/atomic`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#atomic) | Check for common mistaken usages of the `sync/atomic` package. |  |  |  |
| [`revive/banned-characters`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#banned-characters) | Checks banned characters in identifiers. |  |  |  |
| [`revive/bare-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#bare-return) | Warns on bare returns. |  |  |  |
| [`revive/blank-imports`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#blank-imports) | Disallows blank imports. |  | ✓ |  |
| [`revive/bool-literal-in-expr`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#bool-literal-in-expr) | Suggests removing Boolean literals from logic expressions. |  |  |  |
| [`revive/call-to-gc`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#call-to-gc) | Warns on explicit call to the garbage collector. |  |  |  |
| [`revive/cognitive-complexity`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#cognitive-complexity) | Sets restriction for maximum Cognitive complexity. |  |  |  |
| [`revive/comment-spacings`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#comment-spacings) | Warns on malformed comments. |  |  |  |
| [`revive/comments-density`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#comments-density) | Enforces a minimum comment / code relation. |  |  |  |
| [`revive/confusing-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#confusing-naming) | Warns on methods with names that differ only by capitalization. |  |  |  |
| [`revive/confusing-results`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#confusing-results) | Suggests to name potentially confusing function results. |  |  |  |
| [`revive/constant-logical-expr`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#constant-logical-expr) | Warns on constant logical expressions. |  |  |  |
| [`revive/context-as-argument`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#context-as-argument) | `context.Context` should be the first argument of a function. |  | ✓ |  |
| [`revive/context-keys-type`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#context-keys-type) | Disallows the usage of basic types in `context.WithValue`. |  | ✓ |  |
| [`revive/cyclomatic`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#cyclomatic) | Sets restriction for maximum Cyclomatic complexity. |  |  |  |
| [`revive/datarace`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#datarace) | Spots potential dataraces. |  |  |  |
| [`revive/deep-exit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#deep-exit) | Looks for program exits in funcs other than `main()` or `init()`. |  |  |  |
| [`revive/defer`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#defer) | Warns on some defer gotchas. |  |  |  |
| [`revive/dot-imports`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#dot-imports) | Forbids `.` imports. |  | ✓ |  |
| [`revive/duplicated-imports`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#duplicated-imports) | Looks for packages that are imported two or more times. |  |  |  |
| [`revive/early-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#early-return) | Spots if-then-else statements where the predicate may be inverted to reduce nesting. |  |  |  |
| [`revive/empty-block`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#empty-block) | Warns on empty code blocks. |  | ✓ |  |
| [`revive/empty-lines`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#empty-lines) | Warns when there are heading or trailing newlines in a block. |  |  |  |
| [`revive/enforce-map-style`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#enforce-map-style) | Enforces consistent usage of `make(map[type]type)` or `map[type]type{}` for map initialization. Does not affect `make(map[type]type, size)` constructions. |  |  |  |
| [`revive/enforce-repeated-arg-type-style`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#enforce-repeated-arg-type-style) | Enforces consistent style for repeated argument and/or return value types. |  |  |  |
| [`revive/enforce-slice-style`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#enforce-slice-style) | Enforces consistent usage of `make([]type, 0)` or `[]type{}` for slice initialization. Does not affect `make(map[type]type, non_zero_len, or_non_zero_cap)` constructions. |  |  |  |
| [`revive/enforce-switch-style`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#enforce-switch-style) | Enforces consistent usage of `default` on `switch` statements. |  |  |  |
| [`revive/epoch-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#epoch-naming) | Enforces naming conventions for epoch time variables. |  |  |  |
| [`revive/error-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#error-naming) | Naming of error variables. |  | ✓ |  |
| [`revive/error-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#error-return) | The error return parameter should be last. |  | ✓ |  |
| [`revive/error-strings`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#error-strings) | Conventions around error strings. |  | ✓ |  |
| [`revive/errorf`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#errorf) | Should replace `errors.New(fmt.Sprintf())` with `fmt.Errorf()`. |  | ✓ |  |
| [`revive/exported`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#exported) | Naming and commenting conventions on exported symbols. |  | ✓ |  |
| [`revive/file-header`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#file-header) | Header which each file should have. |  |  |  |
| [`revive/file-length-limit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#file-length-limit) | Enforces a maximum number of lines per file. |  |  |  |
| [`revive/filename-format`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#filename-format) | Enforces the formatting of filenames. |  |  |  |
| [`revive/flag-parameter`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#flag-parameter) | Warns on boolean parameters that create a control coupling. |  |  |  |
| [`revive/forbidden-call-in-wg-go`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#forbidden-call-in-wg-go) | Warns on forbidden calls inside calls to wg.Go. |  |  |  |
| [`revive/function-length`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#function-length) | Warns on functions exceeding the statements or lines max. |  |  |  |
| [`revive/function-result-limit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#function-result-limit) | Specifies the maximum number of results a function can return. |  |  |  |
| [`revive/get-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#get-return) | Warns on getters that do not yield any result. |  |  |  |
| [`revive/identical-branches`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#identical-branches) | Spots if-then-else statements with identical `then` and `else` branches. |  |  |  |
| [`revive/identical-ifelseif-branches`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#identical-ifelseif-branches) | Spots `if ... else if` chains with identical branches. |  |  |  |
| [`revive/identical-ifelseif-conditions`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#identical-ifelseif-conditions) | Spots identical conditions in `if ... else if` chains. |  |  |  |
| [`revive/identical-switch-branches`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#identical-switch-branches) | Spots `switch` with identical branches. |  |  |  |
| [`revive/identical-switch-conditions`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#identical-switch-conditions) | Spots identical conditions in case clauses of `switch` statements. |  |  |  |
| [`revive/if-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#if-return) | Redundant if when returning an error. |  |  |  |
| [`revive/import-alias-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#import-alias-naming) | Conventions around the naming of import aliases. |  |  |  |
| [`revive/import-shadowing`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#import-shadowing) | Spots identifiers that shadow an import. |  |  |  |
| [`revive/imports-blocklist`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#imports-blocklist) | Disallows importing the specified packages (optionally path-scoped). |  |  |  |
| [`revive/increment-decrement`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#increment-decrement) | Use `i++` and `i--` instead of `i += 1` and `i -= 1`. |  | ✓ |  |
| [`revive/indent-error-flow`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#indent-error-flow) | Prevents redundant else statements. |  | ✓ |  |
| [`revive/inefficient-map-lookup`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#inefficient-map-lookup) | Spots iterative searches for a key in a map. |  |  |  |
| [`revive/line-length-limit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#line-length-limit) | Specifies the maximum number of characters in a line, with optional per-line exclusions. |  |  |  |
| [`revive/marshal-receiver`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#marshal-receiver) | Checks receiver type consistency for common marshal/unmarshal methods. |  |  |  |
| [`revive/max-control-nesting`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#max-control-nesting) | Sets restriction for maximum nesting of control structures. |  |  |  |
| [`revive/max-public-structs`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#max-public-structs) | The maximum number of public structs in a file. |  |  |  |
| [`revive/modifies-parameter`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#modifies-parameter) | Warns on assignments to function parameters. |  |  |  |
| [`revive/modifies-value-receiver`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#modifies-value-receiver) | Warns on assignments to value-passed method receivers. |  |  |  |
| [`revive/multiline-if-init`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#multiline-if-init) | Flags `if` statements whose init clause spans multiple lines. |  |  |  |
| [`revive/nested-structs`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#nested-structs) | Warns on structs within structs. |  |  |  |
| [`revive/optimize-operands-order`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#optimize-operands-order) | Checks inefficient conditional expressions. |  |  |  |
| [`revive/package-comments`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#package-comments) | Package commenting conventions. |  | ✓ |  |
| [`revive/package-directory-mismatch`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#package-directory-mismatch) | Checks that package name matches containing directory name. |  |  |  |
| [`revive/package-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#package-naming) | Checks that package names follow Go conventions and best practices. |  |  |  |
| [`revive/range`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#range) | Prevents redundant variables when iterating over a collection. |  | ✓ |  |
| [`revive/range-val-address`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#range-val-address) | Warns if address of range value is used dangerously. |  |  |  |
| [`revive/range-val-in-closure`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#range-val-in-closure) | Warns if range value is used in a closure dispatched as goroutine. |  |  |  |
| [`revive/receiver-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#receiver-naming) | Conventions around the naming of receivers. |  | ✓ |  |
| [`revive/redefines-builtin-id`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#redefines-builtin-id) | Warns on redefinitions of builtin identifiers. |  | ✓ |  |
| [`revive/redundant-build-tag`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#redundant-build-tag) | Warns about build tags that are redundant: a `// +build` line, a `go1.X` constraint already guaranteed by go.mod, or a constraint implied by the file name. |  |  |  |
| [`revive/redundant-import-alias`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#redundant-import-alias) | Warns on import aliases matching the imported package name. |  |  |  |
| [`revive/redundant-test-main-exit`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#redundant-test-main-exit) | Suggests removing `Exit` call in `TestMain` function for test files. |  |  |  |
| [`revive/redundant-var-decl`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#redundant-var-decl) | Warns on `var` declarations made redundant by a later `:=` that redeclares the variable. |  |  |  |
| `revive/specify-disable-reason` | Reports `//revive:disable` comments that give no reason. |  |  |  |
| `revive/specify-disable-rule` | Reports `//revive:disable` comments that name no rule. |  |  |  |
| [`revive/string-format`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#string-format) | Warns on specific string literals that fail one or more user-configured regular expressions. |  |  |  |
| [`revive/string-of-int`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#string-of-int) | Warns on suspicious casts from int to string. |  |  |  |
| [`revive/struct-tag`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#struct-tag) | Checks common struct tags like `json`, `xml`, `yaml`. |  |  |  |
| [`revive/superfluous-else`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#superfluous-else) | Prevents redundant else statements (extends `indent-error-flow`). |  | ✓ |  |
| [`revive/time-date`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#time-date) | Reports bad usage of `time.Date`. |  |  |  |
| [`revive/time-equal`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#time-equal) | Suggests to use `time.Time.Equal` instead of `==` and `!=` for equality check time. |  |  |  |
| [`revive/time-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#time-naming) | Conventions around the naming of time variables. |  | ✓ |  |
| [`revive/unchecked-type-assertion`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unchecked-type-assertion) | Disallows type assertions without checking the result. |  |  |  |
| [`revive/unclosed-http-body`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unclosed-http-body) | Warns on HTTP responses whose body is never closed. |  |  |  |
| [`revive/unconditional-recursion`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unconditional-recursion) | Warns on function calls that will lead to (direct) infinite recursion. |  |  |  |
| [`revive/unexported-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unexported-naming) | Warns on wrongly named un-exported symbols. |  |  |  |
| [`revive/unexported-return`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unexported-return) | Warns when a public return is from unexported type. |  | ✓ |  |
| [`revive/unhandled-error`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unhandled-error) | Warns on unhandled errors returned by function calls. |  |  |  |
| [`revive/unnecessary-format`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unnecessary-format) | Identifies calls to formatting functions where the format string does not contain any formatting verbs. |  |  |  |
| [`revive/unnecessary-if`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unnecessary-if) | Identifies `if-else` statements that can be replaced by simpler statements. |  |  |  |
| [`revive/unnecessary-stmt`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unnecessary-stmt) | Suggests removing or simplifying unnecessary statements. |  |  |  |
| [`revive/unreachable-code`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unreachable-code) | Warns on unreachable code. |  | ✓ |  |
| [`revive/unsecure-url-scheme`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unsecure-url-scheme) | Checks for usage of potentially unsecure URL schemes. |  |  |  |
| [`revive/unused-parameter`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unused-parameter) | Suggests to rename or remove unused function parameters. |  | ✓ |  |
| [`revive/unused-receiver`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#unused-receiver) | Suggests to rename or remove unused method receivers. |  |  |  |
| [`revive/use-any`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-any) | Proposes to replace `interface{}` with its alias `any`. |  |  |  |
| [`revive/use-errors-new`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-errors-new) | Spots calls to `fmt.Errorf` that can be replaced by `errors.New`. |  |  |  |
| [`revive/use-fmt-print`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-fmt-print) | Proposes to replace calls to built-in `print` and `println` with their equivalents from `fmt`. |  |  |  |
| [`revive/use-new`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-new) | Proposes to replace a variable declared just to take its address with a call to `new`. |  |  |  |
| [`revive/use-slices-concat`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-slices-concat) | Proposes to replace appends to an empty slice with a call to `slices.Concat`. |  |  |  |
| [`revive/use-slices-sort`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-slices-sort) | Proposes to replace calls to `sort.Ints`, `sort.Strings` and the like with their equivalents from `slices` package. |  |  |  |
| [`revive/use-waitgroup-go`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#use-waitgroup-go) | Proposes to replace `wg.Add ... go {... wg.Done ...}` idiom with `wg.Go`. |  |  |  |
| [`revive/useless-break`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#useless-break) | Warns on useless `break` statements in case clauses. |  |  |  |
| [`revive/useless-fallthrough`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#useless-fallthrough) | Warns on useless `fallthrough` statements in case clauses. |  |  |  |
| [`revive/var-declaration`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#var-declaration) | Reduces redundancies around variable declaration. |  | ✓ |  |
| [`revive/var-naming`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#var-naming) | Naming rules. |  | ✓ |  |
| [`revive/waitgroup-by-value`](https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#waitgroup-by-value) | Warns on functions taking sync.WaitGroup as a by-value parameter. |  |  |  |

## spancheck

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `spancheck/end` | Report spans that are not ended on every path. |  | ✓ |  |
| `spancheck/set-status` | Report error returns that do not set the span status. |  |  |  |
| `spancheck/record-error` | Report error returns that do not record the error on the span. |  |  |  |
| `spancheck/unassigned-span` | Report spans that are started and dropped. |  | ✓ |  |

## staticcheck

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| [`staticcheck/SA1000`](https://staticcheck.dev/docs/checks/#SA1000) | Invalid regular expression | ✓ not in tests | ✓ |  |
| [`staticcheck/SA1001`](https://staticcheck.dev/docs/checks/#SA1001) | Invalid template | ✓ | ✓ |  |
| [`staticcheck/SA1002`](https://staticcheck.dev/docs/checks/#SA1002) | Invalid format in time.Parse | ✓ | ✓ |  |
| [`staticcheck/SA1003`](https://staticcheck.dev/docs/checks/#SA1003) | Unsupported argument to functions in encoding/binary | ✓ | ✓ |  |
| [`staticcheck/SA1004`](https://staticcheck.dev/docs/checks/#SA1004) | Suspiciously small untyped constant in time.Sleep | ✓ | ✓ | ✓ |
| [`staticcheck/SA1005`](https://staticcheck.dev/docs/checks/#SA1005) | Invalid first argument to exec.Command | ✓ | ✓ |  |
| [`staticcheck/SA1006`](https://staticcheck.dev/docs/checks/#SA1006) | Printf with dynamic first argument and no further arguments | ✓ | ✓ | ✓ |
| [`staticcheck/SA1007`](https://staticcheck.dev/docs/checks/#SA1007) | Invalid URL in net/url.Parse | ✓ | ✓ |  |
| [`staticcheck/SA1008`](https://staticcheck.dev/docs/checks/#SA1008) | Non-canonical key in http.Header map | ✓ not in tests | ✓ | ✓ |
| [`staticcheck/SA1010`](https://staticcheck.dev/docs/checks/#SA1010) | (\*regexp.Regexp).FindAll called with n == 0, which will always return zero results | ✓ | ✓ |  |
| [`staticcheck/SA1011`](https://staticcheck.dev/docs/checks/#SA1011) | Various methods in the 'strings' package expect valid UTF-8, but invalid input is provided | ✓ not in tests | ✓ |  |
| [`staticcheck/SA1012`](https://staticcheck.dev/docs/checks/#SA1012) | A nil context.Context is being passed to a function, consider using context.TODO instead |  | ✓ | ✓ |
| [`staticcheck/SA1013`](https://staticcheck.dev/docs/checks/#SA1013) | io.Seeker.Seek is being called with the whence constant as the first argument, but it should be the second | ✓ | ✓ | ✓ |
| [`staticcheck/SA1014`](https://staticcheck.dev/docs/checks/#SA1014) | Non-pointer value passed to Unmarshal or Decode | ✓ | ✓ |  |
| [`staticcheck/SA1015`](https://staticcheck.dev/docs/checks/#SA1015) | Using time.Tick in a way that will leak. Consider using time.NewTicker, and only use time.Tick in tests, commands and endless functions | ✓ | ✓ |  |
| [`staticcheck/SA1016`](https://staticcheck.dev/docs/checks/#SA1016) | Trapping a signal that cannot be trapped | ✓ | ✓ | ✓ |
| [`staticcheck/SA1017`](https://staticcheck.dev/docs/checks/#SA1017) | Channels used with os/signal.Notify should be buffered | ✓ | ✓ |  |
| [`staticcheck/SA1018`](https://staticcheck.dev/docs/checks/#SA1018) | strings.Replace called with n == 0, which does nothing | ✓ | ✓ |  |
| [`staticcheck/SA1019`](https://staticcheck.dev/docs/checks/#SA1019) | Using a deprecated function, variable, constant or field |  | ✓ |  |
| [`staticcheck/SA1020`](https://staticcheck.dev/docs/checks/#SA1020) | Using an invalid host:port pair with a net.Listen-related function | ✓ | ✓ |  |
| [`staticcheck/SA1021`](https://staticcheck.dev/docs/checks/#SA1021) | Using bytes.Equal to compare two net.IP | ✓ | ✓ |  |
| [`staticcheck/SA1023`](https://staticcheck.dev/docs/checks/#SA1023) | Modifying the buffer in an io.Writer implementation | ✓ | ✓ |  |
| [`staticcheck/SA1024`](https://staticcheck.dev/docs/checks/#SA1024) | A string cutset contains duplicate characters |  | ✓ |  |
| [`staticcheck/SA1025`](https://staticcheck.dev/docs/checks/#SA1025) | It is not possible to use (\*time.Timer).Reset's return value correctly | ✓ | ✓ |  |
| [`staticcheck/SA1026`](https://staticcheck.dev/docs/checks/#SA1026) | Cannot marshal channels or functions | ✓ | ✓ |  |
| [`staticcheck/SA1027`](https://staticcheck.dev/docs/checks/#SA1027) | Atomic access to 64-bit variable must be 64-bit aligned | ✓ | ✓ |  |
| [`staticcheck/SA1028`](https://staticcheck.dev/docs/checks/#SA1028) | sort.Slice can only be used on slices | ✓ | ✓ |  |
| [`staticcheck/SA1029`](https://staticcheck.dev/docs/checks/#SA1029) | Inappropriate key in call to context.WithValue |  | ✓ |  |
| [`staticcheck/SA1030`](https://staticcheck.dev/docs/checks/#SA1030) | Invalid argument in call to a strconv function | ✓ | ✓ |  |
| [`staticcheck/SA1031`](https://staticcheck.dev/docs/checks/#SA1031) | Overlapping byte slices passed to an encoder | ✓ | ✓ |  |
| [`staticcheck/SA1032`](https://staticcheck.dev/docs/checks/#SA1032) | Wrong order of arguments to errors.Is | ✓ | ✓ |  |
| [`staticcheck/SA2000`](https://staticcheck.dev/docs/checks/#SA2000) | (\*sync.WaitGroup).Add called inside the goroutine, leading to a race condition | ✓ | ✓ |  |
| [`staticcheck/SA2001`](https://staticcheck.dev/docs/checks/#SA2001) | Empty critical section, did you mean to defer the unlock? |  | ✓ |  |
| [`staticcheck/SA2002`](https://staticcheck.dev/docs/checks/#SA2002) | Called testing.T.FailNow or SkipNow in a goroutine, which isn't allowed | ✓ | ✓ |  |
| [`staticcheck/SA2003`](https://staticcheck.dev/docs/checks/#SA2003) | Deferred Lock right after locking, likely meant to defer Unlock instead | ✓ | ✓ |  |
| [`staticcheck/SA3000`](https://staticcheck.dev/docs/checks/#SA3000) | TestMain doesn't call os.Exit, hiding test failures | ✓ | ✓ |  |
| [`staticcheck/SA3001`](https://staticcheck.dev/docs/checks/#SA3001) | Assigning to b.N in benchmarks distorts the results | ✓ | ✓ |  |
| [`staticcheck/SA4000`](https://staticcheck.dev/docs/checks/#SA4000) | Binary operator has identical expressions on both sides |  | ✓ |  |
| [`staticcheck/SA4001`](https://staticcheck.dev/docs/checks/#SA4001) | &\*x gets simplified to x, it does not copy x |  | ✓ |  |
| [`staticcheck/SA4003`](https://staticcheck.dev/docs/checks/#SA4003) | Comparing unsigned values against negative values is pointless |  | ✓ |  |
| [`staticcheck/SA4004`](https://staticcheck.dev/docs/checks/#SA4004) | The loop exits unconditionally after one iteration |  | ✓ |  |
| [`staticcheck/SA4005`](https://staticcheck.dev/docs/checks/#SA4005) | Field assignment that will never be observed. Did you mean to use a pointer receiver? | ✓ | ✓ |  |
| [`staticcheck/SA4006`](https://staticcheck.dev/docs/checks/#SA4006) | A value assigned to a variable is never read before being overwritten. Forgotten error check or dead code? |  | ✓ |  |
| [`staticcheck/SA4008`](https://staticcheck.dev/docs/checks/#SA4008) | The variable in the loop condition never changes, are you incrementing the wrong variable? | ✓ | ✓ |  |
| [`staticcheck/SA4009`](https://staticcheck.dev/docs/checks/#SA4009) | A function argument is overwritten before its first use |  | ✓ |  |
| [`staticcheck/SA4010`](https://staticcheck.dev/docs/checks/#SA4010) | The result of append will never be observed anywhere | ✓ not in tests | ✓ |  |
| [`staticcheck/SA4011`](https://staticcheck.dev/docs/checks/#SA4011) | Break statement with no effect. Did you mean to break out of an outer loop? |  | ✓ |  |
| [`staticcheck/SA4012`](https://staticcheck.dev/docs/checks/#SA4012) | Comparing a value against NaN even though no value is equal to NaN | ✓ | ✓ |  |
| [`staticcheck/SA4013`](https://staticcheck.dev/docs/checks/#SA4013) | Negating a boolean twice (!!b) is the same as writing b. This is either redundant, or a typo. | ✓ | ✓ | ✓ |
| [`staticcheck/SA4014`](https://staticcheck.dev/docs/checks/#SA4014) | An if/else if chain has repeated conditions and no side-effects; if the condition didn't match the first time, it won't match the second time, either | ✓ | ✓ |  |
| [`staticcheck/SA4015`](https://staticcheck.dev/docs/checks/#SA4015) | Calling functions like math.Ceil on floats converted from integers doesn't do anything useful | ✓ | ✓ |  |
| [`staticcheck/SA4016`](https://staticcheck.dev/docs/checks/#SA4016) | Certain bitwise operations, such as x ^ 0, do not do anything useful | ✓ | ✓ |  |
| [`staticcheck/SA4017`](https://staticcheck.dev/docs/checks/#SA4017) | Discarding the return values of a function without side effects, making the call pointless |  | ✓ |  |
| [`staticcheck/SA4018`](https://staticcheck.dev/docs/checks/#SA4018) | Self-assignment of variables | ✓ | ✓ |  |
| [`staticcheck/SA4019`](https://staticcheck.dev/docs/checks/#SA4019) | Multiple, identical build constraints in the same file | ✓ | ✓ |  |
| [`staticcheck/SA4020`](https://staticcheck.dev/docs/checks/#SA4020) | Unreachable case clause in a type switch | ✓ | ✓ |  |
| [`staticcheck/SA4021`](https://staticcheck.dev/docs/checks/#SA4021) | 'x = append(y)' is equivalent to 'x = y' | ✓ | ✓ |  |
| [`staticcheck/SA4022`](https://staticcheck.dev/docs/checks/#SA4022) | Comparing the address of a variable against nil | ✓ | ✓ |  |
| [`staticcheck/SA4023`](https://staticcheck.dev/docs/checks/#SA4023) | Impossible comparison of interface value with untyped nil |  | ✓ |  |
| [`staticcheck/SA4024`](https://staticcheck.dev/docs/checks/#SA4024) | Checking for impossible return value from a builtin function | ✓ | ✓ |  |
| [`staticcheck/SA4025`](https://staticcheck.dev/docs/checks/#SA4025) | Integer division of literals that results in zero | ✓ | ✓ |  |
| [`staticcheck/SA4026`](https://staticcheck.dev/docs/checks/#SA4026) | Go constants cannot express negative zero | ✓ | ✓ | ✓ |
| [`staticcheck/SA4027`](https://staticcheck.dev/docs/checks/#SA4027) | (\*net/url.URL).Query returns a copy, modifying it doesn't change the URL | ✓ | ✓ |  |
| [`staticcheck/SA4028`](https://staticcheck.dev/docs/checks/#SA4028) | x % 1 is always zero | ✓ | ✓ |  |
| [`staticcheck/SA4029`](https://staticcheck.dev/docs/checks/#SA4029) | Ineffective attempt at sorting slice | ✓ | ✓ | ✓ |
| [`staticcheck/SA4030`](https://staticcheck.dev/docs/checks/#SA4030) | Ineffective attempt at generating random number | ✓ | ✓ |  |
| [`staticcheck/SA4031`](https://staticcheck.dev/docs/checks/#SA4031) | Checking never-nil value against nil | ✓ | ✓ |  |
| [`staticcheck/SA4032`](https://staticcheck.dev/docs/checks/#SA4032) | Comparing runtime.GOOS or runtime.GOARCH against impossible value | ✓ | ✓ |  |
| [`staticcheck/SA5000`](https://staticcheck.dev/docs/checks/#SA5000) | Assignment to nil map | ✓ | ✓ |  |
| [`staticcheck/SA5001`](https://staticcheck.dev/docs/checks/#SA5001) | Deferring Close before checking for a possible error |  | ✓ |  |
| [`staticcheck/SA5002`](https://staticcheck.dev/docs/checks/#SA5002) | The empty for loop ('for {}') spins and can block the scheduler |  | ✓ |  |
| [`staticcheck/SA5003`](https://staticcheck.dev/docs/checks/#SA5003) | Defers in infinite loops will never execute | ✓ | ✓ |  |
| [`staticcheck/SA5004`](https://staticcheck.dev/docs/checks/#SA5004) | 'for { select { ...' with an empty default branch spins | ✓ | ✓ | ✓ |
| [`staticcheck/SA5005`](https://staticcheck.dev/docs/checks/#SA5005) | The finalizer references the finalized object, preventing garbage collection | ✓ | ✓ |  |
| [`staticcheck/SA5007`](https://staticcheck.dev/docs/checks/#SA5007) | Infinite recursive call | ✓ | ✓ |  |
| [`staticcheck/SA5008`](https://staticcheck.dev/docs/checks/#SA5008) | Invalid struct tag |  | ✓ |  |
| [`staticcheck/SA5009`](https://staticcheck.dev/docs/checks/#SA5009) | Invalid Printf call | ✓ | ✓ |  |
| [`staticcheck/SA5010`](https://staticcheck.dev/docs/checks/#SA5010) | Impossible type assertion | ✓ | ✓ |  |
| [`staticcheck/SA5012`](https://staticcheck.dev/docs/checks/#SA5012) | Passing odd-sized slice to function expecting even size | ✓ | ✓ |  |
| [`staticcheck/SA6000`](https://staticcheck.dev/docs/checks/#SA6000) | Using regexp.Match or related in a loop, should use regexp.Compile | ✓ not in tests | ✓ |  |
| [`staticcheck/SA6001`](https://staticcheck.dev/docs/checks/#SA6001) | Missing an optimization opportunity when indexing maps by byte slices | ✓ | ✓ |  |
| [`staticcheck/SA6002`](https://staticcheck.dev/docs/checks/#SA6002) | Storing non-pointer values in sync.Pool allocates memory |  | ✓ |  |
| [`staticcheck/SA6003`](https://staticcheck.dev/docs/checks/#SA6003) | Converting a string to a slice of runes before ranging over it | ✓ | ✓ |  |
| [`staticcheck/SA6005`](https://staticcheck.dev/docs/checks/#SA6005) | Inefficient string comparison with strings.ToLower or strings.ToUpper |  | ✓ | ✓ |
| [`staticcheck/SA6006`](https://staticcheck.dev/docs/checks/#SA6006) | Using io.WriteString to write \[]byte | ✓ | ✓ |  |
| [`staticcheck/SA9001`](https://staticcheck.dev/docs/checks/#SA9001) | Defers in range loops may not run when you expect them to |  | ✓ |  |
| [`staticcheck/SA9002`](https://staticcheck.dev/docs/checks/#SA9002) | Using a non-octal os.FileMode that looks like it was meant to be in octal. | ✓ | ✓ | ✓ |
| [`staticcheck/SA9003`](https://staticcheck.dev/docs/checks/#SA9003) | Empty body in an if or else branch |  | ✓ |  |
| [`staticcheck/SA9004`](https://staticcheck.dev/docs/checks/#SA9004) | Only the first constant has an explicit type |  | ✓ | ✓ |
| [`staticcheck/SA9005`](https://staticcheck.dev/docs/checks/#SA9005) | Trying to marshal a struct with no public fields nor custom marshaling | ✓ | ✓ |  |
| [`staticcheck/SA9006`](https://staticcheck.dev/docs/checks/#SA9006) | Dubious bit shifting of a fixed size integer value | ✓ | ✓ |  |
| [`staticcheck/SA9007`](https://staticcheck.dev/docs/checks/#SA9007) | Deleting a directory that shouldn't be deleted | ✓ | ✓ |  |
| [`staticcheck/SA9008`](https://staticcheck.dev/docs/checks/#SA9008) | else branch of a type assertion is probably not reading the right value | ✓ | ✓ |  |
| [`staticcheck/SA9009`](https://staticcheck.dev/docs/checks/#SA9009) | Ineffectual Go compiler directive | ✓ | ✓ |  |
| [`staticcheck/SA9010`](https://staticcheck.dev/docs/checks/#SA9010) | Returned function should be called in defer | ✓ | ✓ |  |
| [`staticcheck/ST1000`](https://staticcheck.dev/docs/checks/#ST1000) | Incorrect or missing package comment |  |  |  |
| [`staticcheck/ST1001`](https://staticcheck.dev/docs/checks/#ST1001) | Dot imports are discouraged |  | ✓ |  |
| [`staticcheck/ST1003`](https://staticcheck.dev/docs/checks/#ST1003) | Poorly chosen identifier |  |  |  |
| [`staticcheck/ST1005`](https://staticcheck.dev/docs/checks/#ST1005) | Incorrectly formatted error string |  | ✓ |  |
| [`staticcheck/ST1006`](https://staticcheck.dev/docs/checks/#ST1006) | Poorly chosen receiver name |  | ✓ |  |
| [`staticcheck/ST1008`](https://staticcheck.dev/docs/checks/#ST1008) | A function's error value should be its last return value | ✓ not in tests | ✓ |  |
| [`staticcheck/ST1011`](https://staticcheck.dev/docs/checks/#ST1011) | Poorly chosen name for variable of type time.Duration |  | ✓ |  |
| [`staticcheck/ST1012`](https://staticcheck.dev/docs/checks/#ST1012) | Poorly chosen name for error variable |  | ✓ |  |
| [`staticcheck/ST1013`](https://staticcheck.dev/docs/checks/#ST1013) | Should use constants for HTTP error codes, not magic numbers |  | ✓ | ✓ |
| [`staticcheck/ST1015`](https://staticcheck.dev/docs/checks/#ST1015) | A switch's default case should be the first or last case |  | ✓ |  |
| [`staticcheck/ST1016`](https://staticcheck.dev/docs/checks/#ST1016) | Use consistent method receiver names |  |  |  |
| [`staticcheck/ST1017`](https://staticcheck.dev/docs/checks/#ST1017) | Don't use Yoda conditions |  | ✓ | ✓ |
| [`staticcheck/ST1018`](https://staticcheck.dev/docs/checks/#ST1018) | Avoid zero-width and control characters in string literals |  | ✓ | ✓ |
| [`staticcheck/ST1019`](https://staticcheck.dev/docs/checks/#ST1019) | Importing the same package multiple times | ✓ | ✓ |  |
| [`staticcheck/ST1020`](https://staticcheck.dev/docs/checks/#ST1020) | The documentation of an exported function should start with the function's name |  |  |  |
| [`staticcheck/ST1021`](https://staticcheck.dev/docs/checks/#ST1021) | The documentation of an exported type should start with type's name |  |  |  |
| [`staticcheck/ST1022`](https://staticcheck.dev/docs/checks/#ST1022) | The documentation of an exported variable or constant should start with variable's name |  |  |  |
| [`staticcheck/ST1023`](https://staticcheck.dev/docs/checks/#) | Redundant type in variable declaration |  | ✓ | ✓ |
| [`staticcheck/S1000`](https://staticcheck.dev/docs/checks/#S1000) | Use plain channel send or receive instead of single-case select | ✓ | ✓ |  |
| [`staticcheck/S1001`](https://staticcheck.dev/docs/checks/#S1001) | Replace for loop with call to copy | ✓ | ✓ | ✓ |
| [`staticcheck/S1002`](https://staticcheck.dev/docs/checks/#S1002) | Omit comparison with boolean constant |  | ✓ | ✓ |
| [`staticcheck/S1003`](https://staticcheck.dev/docs/checks/#S1003) | Replace call to strings.Index with strings.Contains | ✓ | ✓ | ✓ |
| [`staticcheck/S1004`](https://staticcheck.dev/docs/checks/#S1004) | Replace call to bytes.Compare with bytes.Equal |  | ✓ | ✓ |
| [`staticcheck/S1005`](https://staticcheck.dev/docs/checks/#S1005) | Drop unnecessary use of the blank identifier | ✓ | ✓ | ✓ |
| [`staticcheck/S1006`](https://staticcheck.dev/docs/checks/#S1006) | Use 'for { ... }' for infinite loops |  | ✓ |  |
| [`staticcheck/S1007`](https://staticcheck.dev/docs/checks/#S1007) | Simplify regular expression by using raw string literal | ✓ | ✓ |  |
| [`staticcheck/S1008`](https://staticcheck.dev/docs/checks/#S1008) | Simplify returning boolean expression |  | ✓ |  |
| [`staticcheck/S1009`](https://staticcheck.dev/docs/checks/#S1009) | Omit redundant nil check on slices, maps, and channels | ✓ | ✓ |  |
| [`staticcheck/S1010`](https://staticcheck.dev/docs/checks/#S1010) | Omit default slice index | ✓ | ✓ | ✓ |
| [`staticcheck/S1011`](https://staticcheck.dev/docs/checks/#S1011) | Use a single append to concatenate two slices | ✓ | ✓ | ✓ |
| [`staticcheck/S1012`](https://staticcheck.dev/docs/checks/#S1012) | Replace time.Now().Sub(x) with time.Since(x) | ✓ | ✓ | ✓ |
| [`staticcheck/S1016`](https://staticcheck.dev/docs/checks/#S1016) | Use a type conversion instead of manually copying struct fields |  | ✓ | ✓ |
| [`staticcheck/S1017`](https://staticcheck.dev/docs/checks/#S1017) | Replace manual trimming with strings.TrimPrefix | ✓ | ✓ |  |
| [`staticcheck/S1018`](https://staticcheck.dev/docs/checks/#S1018) | Use 'copy' for sliding elements | ✓ | ✓ | ✓ |
| [`staticcheck/S1019`](https://staticcheck.dev/docs/checks/#S1019) | Simplify 'make' call by omitting redundant arguments | ✓ | ✓ |  |
| [`staticcheck/S1020`](https://staticcheck.dev/docs/checks/#S1020) | Omit redundant nil check in type assertion | ✓ | ✓ |  |
| [`staticcheck/S1021`](https://staticcheck.dev/docs/checks/#S1021) | Merge variable declaration and assignment |  | ✓ | ✓ |
| [`staticcheck/S1023`](https://staticcheck.dev/docs/checks/#S1023) | Omit redundant control flow |  | ✓ |  |
| [`staticcheck/S1024`](https://staticcheck.dev/docs/checks/#S1024) | Replace x.Sub(time.Now()) with time.Until(x) | ✓ | ✓ | ✓ |
| [`staticcheck/S1025`](https://staticcheck.dev/docs/checks/#S1025) | Don't use fmt.Sprintf("%s", x) unnecessarily | ✓ | ✓ | ✓ |
| [`staticcheck/S1028`](https://staticcheck.dev/docs/checks/#S1028) | Simplify error construction with fmt.Errorf | ✓ | ✓ | ✓ |
| [`staticcheck/S1029`](https://staticcheck.dev/docs/checks/#S1029) | Range over the string directly | ✓ | ✓ |  |
| [`staticcheck/S1030`](https://staticcheck.dev/docs/checks/#S1030) | Use bytes.Buffer.String or bytes.Buffer.Bytes |  | ✓ | ✓ |
| [`staticcheck/S1031`](https://staticcheck.dev/docs/checks/#S1031) | Omit redundant nil check around loop | ✓ | ✓ |  |
| [`staticcheck/S1032`](https://staticcheck.dev/docs/checks/#S1032) | Use sort.Ints(x), sort.Float64s(x), and sort.Strings(x) | ✓ | ✓ |  |
| [`staticcheck/S1033`](https://staticcheck.dev/docs/checks/#S1033) | Unnecessary guard around call to 'delete' | ✓ | ✓ | ✓ |
| [`staticcheck/S1034`](https://staticcheck.dev/docs/checks/#S1034) | Use result of type assertion to simplify cases |  | ✓ | ✓ |
| [`staticcheck/S1035`](https://staticcheck.dev/docs/checks/#S1035) | Redundant call to net/http.CanonicalHeaderKey in method call on net/http.Header | ✓ | ✓ | ✓ |
| [`staticcheck/S1036`](https://staticcheck.dev/docs/checks/#S1036) | Unnecessary guard around map access | ✓ | ✓ | ✓ |
| [`staticcheck/S1037`](https://staticcheck.dev/docs/checks/#S1037) | Elaborate way of sleeping | ✓ | ✓ | ✓ |
| [`staticcheck/S1038`](https://staticcheck.dev/docs/checks/#S1038) | Unnecessarily complex way of printing formatted string | ✓ | ✓ |  |
| [`staticcheck/S1039`](https://staticcheck.dev/docs/checks/#S1039) | Unnecessary use of fmt.Sprint | ✓ | ✓ | ✓ |
| [`staticcheck/S1040`](https://staticcheck.dev/docs/checks/#S1040) | Type assertion to current type | ✓ not in tests | ✓ |  |
| [`staticcheck/QF1001`](https://staticcheck.dev/docs/checks/#QF1001) | Apply De Morgan's law |  | ✓ | ✓ |
| [`staticcheck/QF1002`](https://staticcheck.dev/docs/checks/#QF1002) | Convert untagged switch to tagged switch |  | ✓ | ✓ |
| [`staticcheck/QF1003`](https://staticcheck.dev/docs/checks/#QF1003) | Convert if/else-if chain to tagged switch |  | ✓ | ✓ |
| [`staticcheck/QF1004`](https://staticcheck.dev/docs/checks/#QF1004) | Use strings.ReplaceAll instead of strings.Replace with n == -1 |  | ✓ | ✓ |
| [`staticcheck/QF1005`](https://staticcheck.dev/docs/checks/#QF1005) | Expand call to math.Pow |  | ✓ | ✓ |
| [`staticcheck/QF1006`](https://staticcheck.dev/docs/checks/#QF1006) | Lift if+break into loop condition |  | ✓ | ✓ |
| [`staticcheck/QF1007`](https://staticcheck.dev/docs/checks/#QF1007) | Merge conditional assignment into variable declaration |  | ✓ | ✓ |
| [`staticcheck/QF1008`](https://staticcheck.dev/docs/checks/#QF1008) | Omit embedded fields from selector expression |  | ✓ | ✓ |
| [`staticcheck/QF1009`](https://staticcheck.dev/docs/checks/#QF1009) | Use time.Time.Equal instead of == operator |  | ✓ | ✓ |
| [`staticcheck/QF1010`](https://staticcheck.dev/docs/checks/#QF1010) | Convert slice of bytes to string when printing it |  | ✓ | ✓ |
| [`staticcheck/QF1011`](https://staticcheck.dev/docs/checks/#) | Omit redundant type from variable declaration |  | ✓ | ✓ |
| [`staticcheck/QF1012`](https://staticcheck.dev/docs/checks/#QF1012) | Use fmt.Fprintf(x, ...) instead of x.Write(fmt.Sprintf(...)) |  | ✓ | ✓ |

## testifylint

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `testifylint/float-compare` | testifylint: float-compare checker |  | ✓ |  |
| `testifylint/bool-compare` | testifylint: bool-compare checker |  | ✓ | ✓ |
| `testifylint/empty` | testifylint: empty checker |  | ✓ | ✓ |
| `testifylint/negative-positive` | testifylint: negative-positive checker |  | ✓ | ✓ |
| `testifylint/compares` | testifylint: compares checker |  | ✓ | ✓ |
| `testifylint/contains` | testifylint: contains checker |  | ✓ | ✓ |
| `testifylint/error-nil` | testifylint: error-nil checker |  | ✓ | ✓ |
| `testifylint/nil-compare` | testifylint: nil-compare checker |  | ✓ | ✓ |
| `testifylint/error-is-as` | testifylint: error-is-as checker |  | ✓ | ✓ |
| `testifylint/encoded-compare` | testifylint: encoded-compare checker |  | ✓ | ✓ |
| `testifylint/expected-actual` | testifylint: expected-actual checker |  | ✓ | ✓ |
| `testifylint/len` | testifylint: len checker |  | ✓ | ✓ |
| `testifylint/equal-values` | testifylint: equal-values checker |  | ✓ | ✓ |
| `testifylint/regexp` | testifylint: regexp checker |  | ✓ | ✓ |
| `testifylint/suite-extra-assert-call` | testifylint: suite-extra-assert-call checker |  | ✓ | ✓ |
| `testifylint/suite-dont-use-pkg` | testifylint: suite-dont-use-pkg checker |  | ✓ | ✓ |
| `testifylint/useless-assert` | testifylint: useless-assert checker |  | ✓ |  |
| `testifylint/formatter` | testifylint: formatter checker |  | ✓ | ✓ |
| `testifylint/blank-import` | testifylint: blank-import checker |  | ✓ |  |
| `testifylint/go-require` | testifylint: go-require checker |  | ✓ |  |
| `testifylint/require-error` | testifylint: require-error checker |  | ✓ |  |
| `testifylint/suite-broken-parallel` | testifylint: suite-broken-parallel checker |  | ✓ | ✓ |
| `testifylint/suite-method-signature` | testifylint: suite-method-signature checker |  | ✓ |  |
| `testifylint/suite-subtest-run` | testifylint: suite-subtest-run checker |  | ✓ |  |
| `testifylint/suite-thelper` | testifylint: suite-thelper checker |  |  | ✓ |

## thelper

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `thelper/t_begin` | test helpers: begin check for t |  | ✓ |  |
| `thelper/t_first` | test helpers: first check for t |  | ✓ |  |
| `thelper/t_name` | test helpers: name check for t |  | ✓ |  |
| `thelper/f_begin` | test helpers: begin check for f |  | ✓ |  |
| `thelper/f_first` | test helpers: first check for f |  | ✓ |  |
| `thelper/f_name` | test helpers: name check for f |  | ✓ |  |
| `thelper/b_begin` | test helpers: begin check for b |  | ✓ |  |
| `thelper/b_first` | test helpers: first check for b |  | ✓ |  |
| `thelper/b_name` | test helpers: name check for b |  | ✓ |  |
| `thelper/tb_begin` | test helpers: begin check for tb |  | ✓ |  |
| `thelper/tb_first` | test helpers: first check for tb |  | ✓ |  |
| `thelper/tb_name` | test helpers: name check for tb |  | ✓ |  |

## unqueryvet

| Rule | What it reports | `recommended` | `golyze:<linter>` | Fix |
|---|---|:-:|:-:|:-:|
| `unqueryvet/select-star` | Report SELECT \* in SQL strings and SQL builders. |  | ✓ |  |
| `unqueryvet/n1-queries` | Report database queries that run inside loops. |  |  |  |
| `unqueryvet/sql-injection` | Report queries built from unsanitized input. |  |  |  |
| `unqueryvet/tx-leaks` | Report transactions that are not committed or rolled back. |  |  |  |
