<!-- Generated, do not edit: go test ./internal/doctest -run TestRulesPage -update -->

# Rules

These are the rules built into golyze on `main`. For the version you have installed, `golyze rule list` lists the rules, and [`golyze explain <rule>`](cli-explain.md) prints the options of one and its level.

- **Preset:** `recommended` is `golyze:recommended`, whose rules also apply without a `.golyze.yaml`, and `modern` is `golyze:modern`. See [Presets](configuration.md#presets). A rule without one is off until its ID is in `rules`.
- **Fix:** the rule can offer a [fix](fixes.md).

Linters with several rules: [golyze](#golyze), [govet](#govet), [modernize](#modernize), [staticcheck](#staticcheck). The others are under [Linters with one rule](#linters-with-one-rule).

## Linters with one rule

| Rule | What it reports | Preset | Fix |
|---|---|---|:-:|
| `exptostd/exp-to-std` | Detects functions from golang.org/x/exp/ that can be replaced by std functions. |  | ✓ |
| `nilnesserr/nilness-error` | Reports constructs that checks for err != nil, but returns a different nil value error. |  |  |
| `unused/unused-object` | checks for unused constants, variables, functions and types |  |  |

## golyze

| Rule | What it reports | Preset | Fix |
|---|---|---|:-:|
| `golyze/invalid-suppression` | Report a mistake in a //golyze:ignore comment. Always an error; .golyze.yaml cannot set it. |  |  |
| `golyze/suppression-reason` | Report a //golyze:ignore comment without a reason. | [recommended](recommended-rules.md#golyzesuppression-reason) |  |
| `golyze/unused-suppression` | Report a rule ID in a //golyze:ignore comment that suppressed nothing. |  | ✓ |
| `golyze/foreign-suppression` | Report a suppression comment of another tool, such as //nolint or #nosec. | [recommended](recommended-rules.md#golyzeforeign-suppression) |  |
| `golyze/lost-write` | Report a change to a copy of a struct that nothing reads. |  |  |
| `golyze/scanner-err-in-loop` | Report Scanner.Err checked only inside the Scan loop. | [recommended](recommended-rules.md#golyzescanner-err-in-loop) |  |
| `golyze/json-trailing-input` | Report Decoder.More used to find input after a JSON value. | [recommended](recommended-rules.md#golyzejson-trailing-input) |  |

## govet

| Rule | What it reports | Preset | Fix |
|---|---|---|:-:|
| [`govet/appends`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/appends) | check for missing values after append | [recommended](recommended-rules.md#govetappends) |  |
| [`govet/asmdecl`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/asmdecl) | report mismatches between assembly files and Go declarations | [recommended](recommended-rules.md#govetasmdecl) |  |
| [`govet/assign`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/assign) | check for useless assignments | [recommended](recommended-rules.md#govetassign) | ✓ |
| [`govet/atomic`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/atomic) | check for common mistakes using the sync/atomic package |  |  |
| [`govet/atomicalign`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/atomicalign) | check for non-64-bits-aligned arguments to sync/atomic functions |  |  |
| [`govet/bools`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/bools) | check for common mistakes involving boolean operators |  |  |
| [`govet/buildtag`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/buildtag) | check //go:build and // +build directives |  |  |
| [`govet/cgocall`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/cgocall) | detect some violations of the cgo pointer passing rules | [recommended](recommended-rules.md#govetcgocall) |  |
| [`govet/composites`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/composite) | check for unkeyed composite literals |  | ✓ |
| [`govet/copylocks`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/copylock) | check for locks erroneously passed by value |  |  |
| [`govet/deepequalerrors`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/deepequalerrors) | check for calls of reflect.DeepEqual on error values |  |  |
| [`govet/defers`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/defers) | report common mistakes in defer statements | [recommended](recommended-rules.md#govetdefers) |  |
| [`govet/directive`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/directive) | check Go toolchain directives such as //go:debug |  |  |
| [`govet/errorsas`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/errorsas) | report passing non-pointer or non-error values to errors.As |  |  |
| [`govet/fieldalignment`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/fieldalignment) | find structs that would use less memory if their fields were sorted |  | ✓ |
| [`govet/findcall`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/findcall) | find calls to a particular function |  | ✓ |
| [`govet/framepointer`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/framepointer) | report assembly that clobbers the frame pointer before saving it | [recommended](recommended-rules.md#govetframepointer) |  |
| [`govet/hostport`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/hostport) | check format of addresses passed to net.Dial | modern | ✓ |
| [`govet/httpmux`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/httpmux) | report using Go 1.22 enhanced ServeMux patterns in older Go versions |  |  |
| [`govet/httpresponse`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/httpresponse) | check for mistakes using HTTP responses | [recommended](recommended-rules.md#govethttpresponse) |  |
| [`govet/ifaceassert`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/ifaceassert) | detect impossible interface-to-interface type assertions |  |  |
| [`govet/inline`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/inline) | apply fixes based on 'go:fix inline' comment directives | modern | ✓ |
| [`govet/loopclosure`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/loopclosure) | check references to loop variables from within nested functions |  |  |
| [`govet/lostcancel`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/lostcancel) | check cancel func returned by context.WithCancel is called |  |  |
| [`govet/nilfunc`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/nilfunc) | check for useless comparisons between functions and nil |  |  |
| [`govet/nilness`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/nilness) | check for redundant or impossible nil comparisons |  |  |
| [`govet/printf`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/printf) | check consistency of Printf format strings and arguments |  | ✓ |
| [`govet/reflectvaluecompare`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/reflectvaluecompare) | check for comparing reflect.Value values with == or reflect.DeepEqual |  |  |
| [`govet/shadow`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/shadow) | check for possible unintended shadowing of variables |  |  |
| [`govet/shift`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/shift) | check for shifts that equal or exceed the width of the integer |  |  |
| [`govet/sigchanyzer`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sigchanyzer) | check for unbuffered channel of os.Signal | [recommended](recommended-rules.md#govetsigchanyzer) | ✓ |
| [`govet/slog`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/slog) | check for invalid structured logging calls |  |  |
| [`govet/sortslice`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sortslice) | check the argument type of sort.Slice | [recommended](recommended-rules.md#govetsortslice) | ✓ |
| [`govet/sqlrowserr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/sqlrowserr) | report failure to check sql.Rows.Err |  |  |
| [`govet/stdmethods`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stdmethods) | check signature of methods of well-known interfaces |  |  |
| [`govet/stdversion`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stdversion) | report uses of too-new standard library symbols |  |  |
| [`govet/stringintconv`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/stringintconv) | check for string(int) conversions |  | ✓ |
| [`govet/structtag`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/structtag) | check that struct field tags conform to reflect.StructTag.Get |  |  |
| [`govet/testinggoroutine`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/testinggoroutine) | report calls to (\*testing.T).Fatal from goroutines started by a test |  |  |
| [`govet/tests`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/tests) | check for common mistaken usages of tests and examples |  |  |
| [`govet/timeformat`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/timeformat) | check for calls of (time.Time).Format or time.Parse with 2006-02-01 |  | ✓ |
| [`govet/unmarshal`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unmarshal) | report passing non-pointer or non-interface values to unmarshal | [recommended](recommended-rules.md#govetunmarshal) |  |
| [`govet/unreachable`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unreachable) | check for unreachable code |  | ✓ |
| [`govet/unsafeptr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unsafeptr) | check for invalid conversions of uintptr to unsafe.Pointer |  |  |
| [`govet/unusedresult`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unusedresult) | check for unused results of calls to some functions |  |  |
| [`govet/unusedwrite`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/unusedwrite) | checks for unused writes |  |  |
| [`govet/waitgroup`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/waitgroup) | check for misuses of sync.WaitGroup |  |  |

## modernize

| Rule | What it reports | Preset | Fix |
|---|---|---|:-:|
| [`modernize/any`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_any) | replace interface{} with any | modern | ✓ |
| [`modernize/atomictypes`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_atomictypes) | replace basic types in sync/atomic calls with atomic types | modern | ✓ |
| [`modernize/embedlit`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_embedlit) | simplify references to embedded fields in composite literals | modern | ✓ |
| [`modernize/errorsastype`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_errorsastype) | replace errors.As with errors.AsType\[T] | modern | ✓ |
| [`modernize/forvar`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_forvar) | remove redundant re-declaration of loop variables | modern | ✓ |
| [`modernize/importcomment`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_importcomment) | remove obsolete comments specifying canonical import path |  | ✓ |
| [`modernize/mapsloop`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_mapsloop) | replace explicit loops over maps with calls to maps package | modern | ✓ |
| [`modernize/minmax`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_minmax) | replace if/else statements with calls to min or max | modern | ✓ |
| [`modernize/newexpr`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_newexpr) | simplify code by using go1.26's new(expr) | modern | ✓ |
| [`modernize/plusbuild`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_plusbuild) | remove obsolete //+build comments | modern | ✓ |
| [`modernize/rangeint`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_rangeint) | replace 3-clause for loops with for-range over integers | modern | ✓ |
| [`modernize/reflecttypeassert`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_reflecttypeassert) | replace v.Interface().(T) with reflect.TypeAssert\[T](v) |  | ✓ |
| [`modernize/reflecttypefor`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_reflecttypefor) | replace reflect.TypeOf(x) with TypeFor\[T]() | modern | ✓ |
| [`modernize/slicesbackward`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicesbackward) | replace backward loops over slices with slices.Backward | modern | ✓ |
| [`modernize/slicesclip`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicesclip) | replace three-index slice expressions with slices.Clip |  | ✓ |
| [`modernize/slicescontains`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicescontains) | replace loops with slices.Contains or slices.ContainsFunc | modern | ✓ |
| [`modernize/slicessort`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_slicessort) | replace sort.Slice with slices.Sort for basic types | modern | ✓ |
| [`modernize/stditerators`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stditerators) | use iterators instead of Len/At-style APIs | modern | ✓ |
| [`modernize/stringscut`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringscut) | replace strings.Index etc. with strings.Cut | modern | ✓ |
| [`modernize/stringscutprefix`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringscutprefix) | replace HasPrefix/TrimPrefix with CutPrefix | modern | ✓ |
| [`modernize/stringsseq`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringsseq) | replace ranging over Split/Fields with SplitSeq/FieldsSeq | modern | ✓ |
| [`modernize/stringsbuilder`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_stringsbuilder) | replace += with strings.Builder | modern | ✓ |
| [`modernize/testingcontext`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_testingcontext) | replace context.WithCancel with t.Context in tests | modern | ✓ |
| [`modernize/unsafefuncs`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_unsafefuncs) | replace unsafe pointer arithmetic with function calls | modern | ✓ |
| [`modernize/waitgroupgo`](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize#hdr-Analyzer_waitgroupgo) | replace wg.Add(1)/go/wg.Done() with wg.Go | modern | ✓ |

## staticcheck

| Rule | What it reports | Preset | Fix |
|---|---|---|:-:|
| [`staticcheck/SA1000`](https://staticcheck.dev/docs/checks/#SA1000) | Invalid regular expression | [recommended](recommended-rules.md#staticchecksa1000), not in tests |  |
| [`staticcheck/SA1001`](https://staticcheck.dev/docs/checks/#SA1001) | Invalid template | [recommended](recommended-rules.md#staticchecksa1001) |  |
| [`staticcheck/SA1002`](https://staticcheck.dev/docs/checks/#SA1002) | Invalid format in time.Parse | [recommended](recommended-rules.md#staticchecksa1002) |  |
| [`staticcheck/SA1003`](https://staticcheck.dev/docs/checks/#SA1003) | Unsupported argument to functions in encoding/binary |  |  |
| [`staticcheck/SA1004`](https://staticcheck.dev/docs/checks/#SA1004) | Suspiciously small untyped constant in time.Sleep | [recommended](recommended-rules.md#staticchecksa1004) | ✓ |
| [`staticcheck/SA1005`](https://staticcheck.dev/docs/checks/#SA1005) | Invalid first argument to exec.Command | [recommended](recommended-rules.md#staticchecksa1005) |  |
| [`staticcheck/SA1006`](https://staticcheck.dev/docs/checks/#SA1006) | Printf with dynamic first argument and no further arguments |  | ✓ |
| [`staticcheck/SA1007`](https://staticcheck.dev/docs/checks/#SA1007) | Invalid URL in net/url.Parse | [recommended](recommended-rules.md#staticchecksa1007) |  |
| [`staticcheck/SA1008`](https://staticcheck.dev/docs/checks/#SA1008) | Non-canonical key in http.Header map |  | ✓ |
| [`staticcheck/SA1010`](https://staticcheck.dev/docs/checks/#SA1010) | (\*regexp.Regexp).FindAll called with n == 0, which will always return zero results | [recommended](recommended-rules.md#staticchecksa1010) |  |
| [`staticcheck/SA1011`](https://staticcheck.dev/docs/checks/#SA1011) | Various methods in the 'strings' package expect valid UTF-8, but invalid input is provided | [recommended](recommended-rules.md#staticchecksa1011), not in tests |  |
| [`staticcheck/SA1012`](https://staticcheck.dev/docs/checks/#SA1012) | A nil context.Context is being passed to a function, consider using context.TODO instead |  | ✓ |
| [`staticcheck/SA1013`](https://staticcheck.dev/docs/checks/#SA1013) | io.Seeker.Seek is being called with the whence constant as the first argument, but it should be the second | [recommended](recommended-rules.md#staticchecksa1013) | ✓ |
| [`staticcheck/SA1014`](https://staticcheck.dev/docs/checks/#SA1014) | Non-pointer value passed to Unmarshal or Decode |  |  |
| [`staticcheck/SA1015`](https://staticcheck.dev/docs/checks/#SA1015) | Using time.Tick in a way that will leak. Consider using time.NewTicker, and only use time.Tick in tests, commands and endless functions |  |  |
| [`staticcheck/SA1016`](https://staticcheck.dev/docs/checks/#SA1016) | Trapping a signal that cannot be trapped | [recommended](recommended-rules.md#staticchecksa1016) | ✓ |
| [`staticcheck/SA1017`](https://staticcheck.dev/docs/checks/#SA1017) | Channels used with os/signal.Notify should be buffered |  |  |
| [`staticcheck/SA1018`](https://staticcheck.dev/docs/checks/#SA1018) | strings.Replace called with n == 0, which does nothing | [recommended](recommended-rules.md#staticchecksa1018) |  |
| [`staticcheck/SA1019`](https://staticcheck.dev/docs/checks/#SA1019) | Using a deprecated function, variable, constant or field |  |  |
| [`staticcheck/SA1020`](https://staticcheck.dev/docs/checks/#SA1020) | Using an invalid host:port pair with a net.Listen-related function | [recommended](recommended-rules.md#staticchecksa1020) |  |
| [`staticcheck/SA1021`](https://staticcheck.dev/docs/checks/#SA1021) | Using bytes.Equal to compare two net.IP |  |  |
| [`staticcheck/SA1023`](https://staticcheck.dev/docs/checks/#SA1023) | Modifying the buffer in an io.Writer implementation | [recommended](recommended-rules.md#staticchecksa1023) |  |
| [`staticcheck/SA1024`](https://staticcheck.dev/docs/checks/#SA1024) | A string cutset contains duplicate characters |  |  |
| [`staticcheck/SA1025`](https://staticcheck.dev/docs/checks/#SA1025) | It is not possible to use (\*time.Timer).Reset's return value correctly | [recommended](recommended-rules.md#staticchecksa1025) |  |
| [`staticcheck/SA1026`](https://staticcheck.dev/docs/checks/#SA1026) | Cannot marshal channels or functions |  |  |
| [`staticcheck/SA1027`](https://staticcheck.dev/docs/checks/#SA1027) | Atomic access to 64-bit variable must be 64-bit aligned |  |  |
| [`staticcheck/SA1028`](https://staticcheck.dev/docs/checks/#SA1028) | sort.Slice can only be used on slices |  |  |
| [`staticcheck/SA1029`](https://staticcheck.dev/docs/checks/#SA1029) | Inappropriate key in call to context.WithValue |  |  |
| [`staticcheck/SA1030`](https://staticcheck.dev/docs/checks/#SA1030) | Invalid argument in call to a strconv function | [recommended](recommended-rules.md#staticchecksa1030), not in tests |  |
| [`staticcheck/SA1031`](https://staticcheck.dev/docs/checks/#SA1031) | Overlapping byte slices passed to an encoder | [recommended](recommended-rules.md#staticchecksa1031) |  |
| [`staticcheck/SA1032`](https://staticcheck.dev/docs/checks/#SA1032) | Wrong order of arguments to errors.Is |  |  |
| [`staticcheck/SA2000`](https://staticcheck.dev/docs/checks/#SA2000) | (\*sync.WaitGroup).Add called inside the goroutine, leading to a race condition |  |  |
| [`staticcheck/SA2001`](https://staticcheck.dev/docs/checks/#SA2001) | Empty critical section, did you mean to defer the unlock? |  |  |
| [`staticcheck/SA2002`](https://staticcheck.dev/docs/checks/#SA2002) | Called testing.T.FailNow or SkipNow in a goroutine, which isn't allowed |  |  |
| [`staticcheck/SA2003`](https://staticcheck.dev/docs/checks/#SA2003) | Deferred Lock right after locking, likely meant to defer Unlock instead | [recommended](recommended-rules.md#staticchecksa2003) |  |
| [`staticcheck/SA3000`](https://staticcheck.dev/docs/checks/#SA3000) | TestMain doesn't call os.Exit, hiding test failures |  |  |
| [`staticcheck/SA3001`](https://staticcheck.dev/docs/checks/#SA3001) | Assigning to b.N in benchmarks distorts the results | [recommended](recommended-rules.md#staticchecksa3001) |  |
| [`staticcheck/SA4000`](https://staticcheck.dev/docs/checks/#SA4000) | Binary operator has identical expressions on both sides |  |  |
| [`staticcheck/SA4001`](https://staticcheck.dev/docs/checks/#SA4001) | &\*x gets simplified to x, it does not copy x |  |  |
| [`staticcheck/SA4003`](https://staticcheck.dev/docs/checks/#SA4003) | Comparing unsigned values against negative values is pointless |  |  |
| [`staticcheck/SA4004`](https://staticcheck.dev/docs/checks/#SA4004) | The loop exits unconditionally after one iteration |  |  |
| [`staticcheck/SA4005`](https://staticcheck.dev/docs/checks/#SA4005) | Field assignment that will never be observed. Did you mean to use a pointer receiver? | [recommended](recommended-rules.md#staticchecksa4005) |  |
| [`staticcheck/SA4006`](https://staticcheck.dev/docs/checks/#SA4006) | A value assigned to a variable is never read before being overwritten. Forgotten error check or dead code? |  |  |
| [`staticcheck/SA4008`](https://staticcheck.dev/docs/checks/#SA4008) | The variable in the loop condition never changes, are you incrementing the wrong variable? | [recommended](recommended-rules.md#staticchecksa4008) |  |
| [`staticcheck/SA4009`](https://staticcheck.dev/docs/checks/#SA4009) | A function argument is overwritten before its first use |  |  |
| [`staticcheck/SA4010`](https://staticcheck.dev/docs/checks/#SA4010) | The result of append will never be observed anywhere |  |  |
| [`staticcheck/SA4011`](https://staticcheck.dev/docs/checks/#SA4011) | Break statement with no effect. Did you mean to break out of an outer loop? |  |  |
| [`staticcheck/SA4012`](https://staticcheck.dev/docs/checks/#SA4012) | Comparing a value against NaN even though no value is equal to NaN | [recommended](recommended-rules.md#staticchecksa4012), not in tests |  |
| [`staticcheck/SA4013`](https://staticcheck.dev/docs/checks/#SA4013) | Negating a boolean twice (!!b) is the same as writing b. This is either redundant, or a typo. | [recommended](recommended-rules.md#staticchecksa4013) | ✓ |
| [`staticcheck/SA4014`](https://staticcheck.dev/docs/checks/#SA4014) | An if/else if chain has repeated conditions and no side-effects; if the condition didn't match the first time, it won't match the second time, either | [recommended](recommended-rules.md#staticchecksa4014) |  |
| [`staticcheck/SA4015`](https://staticcheck.dev/docs/checks/#SA4015) | Calling functions like math.Ceil on floats converted from integers doesn't do anything useful | [recommended](recommended-rules.md#staticchecksa4015) |  |
| [`staticcheck/SA4016`](https://staticcheck.dev/docs/checks/#SA4016) | Certain bitwise operations, such as x ^ 0, do not do anything useful |  |  |
| [`staticcheck/SA4017`](https://staticcheck.dev/docs/checks/#SA4017) | Discarding the return values of a function without side effects, making the call pointless | [recommended](recommended-rules.md#staticchecksa4017), not in tests |  |
| [`staticcheck/SA4018`](https://staticcheck.dev/docs/checks/#SA4018) | Self-assignment of variables |  |  |
| [`staticcheck/SA4019`](https://staticcheck.dev/docs/checks/#SA4019) | Multiple, identical build constraints in the same file |  |  |
| [`staticcheck/SA4020`](https://staticcheck.dev/docs/checks/#SA4020) | Unreachable case clause in a type switch | [recommended](recommended-rules.md#staticchecksa4020) |  |
| [`staticcheck/SA4021`](https://staticcheck.dev/docs/checks/#SA4021) | 'x = append(y)' is equivalent to 'x = y' |  |  |
| [`staticcheck/SA4022`](https://staticcheck.dev/docs/checks/#SA4022) | Comparing the address of a variable against nil | [recommended](recommended-rules.md#staticchecksa4022) |  |
| [`staticcheck/SA4023`](https://staticcheck.dev/docs/checks/#SA4023) | Impossible comparison of interface value with untyped nil |  |  |
| [`staticcheck/SA4024`](https://staticcheck.dev/docs/checks/#SA4024) | Checking for impossible return value from a builtin function | [recommended](recommended-rules.md#staticchecksa4024) |  |
| [`staticcheck/SA4025`](https://staticcheck.dev/docs/checks/#SA4025) | Integer division of literals that results in zero |  |  |
| [`staticcheck/SA4026`](https://staticcheck.dev/docs/checks/#SA4026) | Go constants cannot express negative zero |  | ✓ |
| [`staticcheck/SA4027`](https://staticcheck.dev/docs/checks/#SA4027) | (\*net/url.URL).Query returns a copy, modifying it doesn't change the URL | [recommended](recommended-rules.md#staticchecksa4027) |  |
| [`staticcheck/SA4028`](https://staticcheck.dev/docs/checks/#SA4028) | x % 1 is always zero | [recommended](recommended-rules.md#staticchecksa4028), not in tests |  |
| [`staticcheck/SA4029`](https://staticcheck.dev/docs/checks/#SA4029) | Ineffective attempt at sorting slice | [recommended](recommended-rules.md#staticchecksa4029) | ✓ |
| [`staticcheck/SA4030`](https://staticcheck.dev/docs/checks/#SA4030) | Ineffective attempt at generating random number | [recommended](recommended-rules.md#staticchecksa4030) |  |
| [`staticcheck/SA4031`](https://staticcheck.dev/docs/checks/#SA4031) | Checking never-nil value against nil |  |  |
| [`staticcheck/SA4032`](https://staticcheck.dev/docs/checks/#SA4032) | Comparing runtime.GOOS or runtime.GOARCH against impossible value |  |  |
| [`staticcheck/SA5000`](https://staticcheck.dev/docs/checks/#SA5000) | Assignment to nil map | [recommended](recommended-rules.md#staticchecksa5000) |  |
| [`staticcheck/SA5001`](https://staticcheck.dev/docs/checks/#SA5001) | Deferring Close before checking for a possible error |  |  |
| [`staticcheck/SA5002`](https://staticcheck.dev/docs/checks/#SA5002) | The empty for loop ('for {}') spins and can block the scheduler |  |  |
| [`staticcheck/SA5003`](https://staticcheck.dev/docs/checks/#SA5003) | Defers in infinite loops will never execute | [recommended](recommended-rules.md#staticchecksa5003) |  |
| [`staticcheck/SA5004`](https://staticcheck.dev/docs/checks/#SA5004) | 'for { select { ...' with an empty default branch spins |  | ✓ |
| [`staticcheck/SA5005`](https://staticcheck.dev/docs/checks/#SA5005) | The finalizer references the finalized object, preventing garbage collection | [recommended](recommended-rules.md#staticchecksa5005) |  |
| [`staticcheck/SA5007`](https://staticcheck.dev/docs/checks/#SA5007) | Infinite recursive call | [recommended](recommended-rules.md#staticchecksa5007) |  |
| [`staticcheck/SA5008`](https://staticcheck.dev/docs/checks/#SA5008) | Invalid struct tag |  |  |
| [`staticcheck/SA5009`](https://staticcheck.dev/docs/checks/#SA5009) | Invalid Printf call |  |  |
| [`staticcheck/SA5010`](https://staticcheck.dev/docs/checks/#SA5010) | Impossible type assertion |  |  |
| [`staticcheck/SA5012`](https://staticcheck.dev/docs/checks/#SA5012) | Passing odd-sized slice to function expecting even size |  |  |
| [`staticcheck/SA6000`](https://staticcheck.dev/docs/checks/#SA6000) | Using regexp.Match or related in a loop, should use regexp.Compile |  |  |
| [`staticcheck/SA6001`](https://staticcheck.dev/docs/checks/#SA6001) | Missing an optimization opportunity when indexing maps by byte slices |  |  |
| [`staticcheck/SA6002`](https://staticcheck.dev/docs/checks/#SA6002) | Storing non-pointer values in sync.Pool allocates memory |  |  |
| [`staticcheck/SA6003`](https://staticcheck.dev/docs/checks/#SA6003) | Converting a string to a slice of runes before ranging over it |  |  |
| [`staticcheck/SA6005`](https://staticcheck.dev/docs/checks/#SA6005) | Inefficient string comparison with strings.ToLower or strings.ToUpper |  | ✓ |
| [`staticcheck/SA6006`](https://staticcheck.dev/docs/checks/#SA6006) | Using io.WriteString to write \[]byte |  |  |
| [`staticcheck/SA9001`](https://staticcheck.dev/docs/checks/#SA9001) | Defers in range loops may not run when you expect them to |  |  |
| [`staticcheck/SA9002`](https://staticcheck.dev/docs/checks/#SA9002) | Using a non-octal os.FileMode that looks like it was meant to be in octal. |  | ✓ |
| [`staticcheck/SA9003`](https://staticcheck.dev/docs/checks/#SA9003) | Empty body in an if or else branch |  |  |
| [`staticcheck/SA9004`](https://staticcheck.dev/docs/checks/#SA9004) | Only the first constant has an explicit type |  | ✓ |
| [`staticcheck/SA9005`](https://staticcheck.dev/docs/checks/#SA9005) | Trying to marshal a struct with no public fields nor custom marshaling |  |  |
| [`staticcheck/SA9006`](https://staticcheck.dev/docs/checks/#SA9006) | Dubious bit shifting of a fixed size integer value |  |  |
| [`staticcheck/SA9007`](https://staticcheck.dev/docs/checks/#SA9007) | Deleting a directory that shouldn't be deleted |  |  |
| [`staticcheck/SA9008`](https://staticcheck.dev/docs/checks/#SA9008) | else branch of a type assertion is probably not reading the right value | [recommended](recommended-rules.md#staticchecksa9008) |  |
| [`staticcheck/SA9009`](https://staticcheck.dev/docs/checks/#SA9009) | Ineffectual Go compiler directive |  |  |
| [`staticcheck/SA9010`](https://staticcheck.dev/docs/checks/#SA9010) | Returned function should be called in defer | [recommended](recommended-rules.md#staticchecksa9010) |  |
| [`staticcheck/ST1000`](https://staticcheck.dev/docs/checks/#ST1000) | Incorrect or missing package comment |  |  |
| [`staticcheck/ST1001`](https://staticcheck.dev/docs/checks/#ST1001) | Dot imports are discouraged |  |  |
| [`staticcheck/ST1003`](https://staticcheck.dev/docs/checks/#ST1003) | Poorly chosen identifier |  |  |
| [`staticcheck/ST1005`](https://staticcheck.dev/docs/checks/#ST1005) | Incorrectly formatted error string |  |  |
| [`staticcheck/ST1006`](https://staticcheck.dev/docs/checks/#ST1006) | Poorly chosen receiver name |  |  |
| [`staticcheck/ST1008`](https://staticcheck.dev/docs/checks/#ST1008) | A function's error value should be its last return value |  |  |
| [`staticcheck/ST1011`](https://staticcheck.dev/docs/checks/#ST1011) | Poorly chosen name for variable of type time.Duration |  |  |
| [`staticcheck/ST1012`](https://staticcheck.dev/docs/checks/#ST1012) | Poorly chosen name for error variable |  |  |
| [`staticcheck/ST1013`](https://staticcheck.dev/docs/checks/#ST1013) | Should use constants for HTTP error codes, not magic numbers |  | ✓ |
| [`staticcheck/ST1015`](https://staticcheck.dev/docs/checks/#ST1015) | A switch's default case should be the first or last case |  |  |
| [`staticcheck/ST1016`](https://staticcheck.dev/docs/checks/#ST1016) | Use consistent method receiver names |  |  |
| [`staticcheck/ST1017`](https://staticcheck.dev/docs/checks/#ST1017) | Don't use Yoda conditions |  | ✓ |
| [`staticcheck/ST1018`](https://staticcheck.dev/docs/checks/#ST1018) | Avoid zero-width and control characters in string literals |  | ✓ |
| [`staticcheck/ST1019`](https://staticcheck.dev/docs/checks/#ST1019) | Importing the same package multiple times |  |  |
| [`staticcheck/ST1020`](https://staticcheck.dev/docs/checks/#ST1020) | The documentation of an exported function should start with the function's name |  |  |
| [`staticcheck/ST1021`](https://staticcheck.dev/docs/checks/#ST1021) | The documentation of an exported type should start with type's name |  |  |
| [`staticcheck/ST1022`](https://staticcheck.dev/docs/checks/#ST1022) | The documentation of an exported variable or constant should start with variable's name |  |  |
| [`staticcheck/ST1023`](https://staticcheck.dev/docs/checks/#) | Redundant type in variable declaration |  | ✓ |
| [`staticcheck/S1000`](https://staticcheck.dev/docs/checks/#S1000) | Use plain channel send or receive instead of single-case select |  |  |
| [`staticcheck/S1001`](https://staticcheck.dev/docs/checks/#S1001) | Replace for loop with call to copy |  | ✓ |
| [`staticcheck/S1002`](https://staticcheck.dev/docs/checks/#S1002) | Omit comparison with boolean constant |  | ✓ |
| [`staticcheck/S1003`](https://staticcheck.dev/docs/checks/#S1003) | Replace call to strings.Index with strings.Contains |  | ✓ |
| [`staticcheck/S1004`](https://staticcheck.dev/docs/checks/#S1004) | Replace call to bytes.Compare with bytes.Equal |  | ✓ |
| [`staticcheck/S1005`](https://staticcheck.dev/docs/checks/#S1005) | Drop unnecessary use of the blank identifier |  | ✓ |
| [`staticcheck/S1006`](https://staticcheck.dev/docs/checks/#S1006) | Use 'for { ... }' for infinite loops |  |  |
| [`staticcheck/S1007`](https://staticcheck.dev/docs/checks/#S1007) | Simplify regular expression by using raw string literal |  |  |
| [`staticcheck/S1008`](https://staticcheck.dev/docs/checks/#S1008) | Simplify returning boolean expression |  |  |
| [`staticcheck/S1009`](https://staticcheck.dev/docs/checks/#S1009) | Omit redundant nil check on slices, maps, and channels |  |  |
| [`staticcheck/S1010`](https://staticcheck.dev/docs/checks/#S1010) | Omit default slice index |  | ✓ |
| [`staticcheck/S1011`](https://staticcheck.dev/docs/checks/#S1011) | Use a single append to concatenate two slices |  | ✓ |
| [`staticcheck/S1012`](https://staticcheck.dev/docs/checks/#S1012) | Replace time.Now().Sub(x) with time.Since(x) |  | ✓ |
| [`staticcheck/S1016`](https://staticcheck.dev/docs/checks/#S1016) | Use a type conversion instead of manually copying struct fields |  | ✓ |
| [`staticcheck/S1017`](https://staticcheck.dev/docs/checks/#S1017) | Replace manual trimming with strings.TrimPrefix |  |  |
| [`staticcheck/S1018`](https://staticcheck.dev/docs/checks/#S1018) | Use 'copy' for sliding elements |  | ✓ |
| [`staticcheck/S1019`](https://staticcheck.dev/docs/checks/#S1019) | Simplify 'make' call by omitting redundant arguments |  |  |
| [`staticcheck/S1020`](https://staticcheck.dev/docs/checks/#S1020) | Omit redundant nil check in type assertion |  |  |
| [`staticcheck/S1021`](https://staticcheck.dev/docs/checks/#S1021) | Merge variable declaration and assignment |  | ✓ |
| [`staticcheck/S1023`](https://staticcheck.dev/docs/checks/#S1023) | Omit redundant control flow |  |  |
| [`staticcheck/S1024`](https://staticcheck.dev/docs/checks/#S1024) | Replace x.Sub(time.Now()) with time.Until(x) |  | ✓ |
| [`staticcheck/S1025`](https://staticcheck.dev/docs/checks/#S1025) | Don't use fmt.Sprintf("%s", x) unnecessarily |  | ✓ |
| [`staticcheck/S1028`](https://staticcheck.dev/docs/checks/#S1028) | Simplify error construction with fmt.Errorf |  | ✓ |
| [`staticcheck/S1029`](https://staticcheck.dev/docs/checks/#S1029) | Range over the string directly |  |  |
| [`staticcheck/S1030`](https://staticcheck.dev/docs/checks/#S1030) | Use bytes.Buffer.String or bytes.Buffer.Bytes |  | ✓ |
| [`staticcheck/S1031`](https://staticcheck.dev/docs/checks/#S1031) | Omit redundant nil check around loop |  |  |
| [`staticcheck/S1032`](https://staticcheck.dev/docs/checks/#S1032) | Use sort.Ints(x), sort.Float64s(x), and sort.Strings(x) |  |  |
| [`staticcheck/S1033`](https://staticcheck.dev/docs/checks/#S1033) | Unnecessary guard around call to 'delete' |  | ✓ |
| [`staticcheck/S1034`](https://staticcheck.dev/docs/checks/#S1034) | Use result of type assertion to simplify cases |  | ✓ |
| [`staticcheck/S1035`](https://staticcheck.dev/docs/checks/#S1035) | Redundant call to net/http.CanonicalHeaderKey in method call on net/http.Header |  | ✓ |
| [`staticcheck/S1036`](https://staticcheck.dev/docs/checks/#S1036) | Unnecessary guard around map access |  | ✓ |
| [`staticcheck/S1037`](https://staticcheck.dev/docs/checks/#S1037) | Elaborate way of sleeping |  | ✓ |
| [`staticcheck/S1038`](https://staticcheck.dev/docs/checks/#S1038) | Unnecessarily complex way of printing formatted string |  |  |
| [`staticcheck/S1039`](https://staticcheck.dev/docs/checks/#S1039) | Unnecessary use of fmt.Sprint |  | ✓ |
| [`staticcheck/S1040`](https://staticcheck.dev/docs/checks/#S1040) | Type assertion to current type |  |  |
| [`staticcheck/QF1001`](https://staticcheck.dev/docs/checks/#QF1001) | Apply De Morgan's law |  | ✓ |
| [`staticcheck/QF1002`](https://staticcheck.dev/docs/checks/#QF1002) | Convert untagged switch to tagged switch |  | ✓ |
| [`staticcheck/QF1003`](https://staticcheck.dev/docs/checks/#QF1003) | Convert if/else-if chain to tagged switch |  | ✓ |
| [`staticcheck/QF1004`](https://staticcheck.dev/docs/checks/#QF1004) | Use strings.ReplaceAll instead of strings.Replace with n == -1 |  | ✓ |
| [`staticcheck/QF1005`](https://staticcheck.dev/docs/checks/#QF1005) | Expand call to math.Pow |  | ✓ |
| [`staticcheck/QF1006`](https://staticcheck.dev/docs/checks/#QF1006) | Lift if+break into loop condition |  | ✓ |
| [`staticcheck/QF1007`](https://staticcheck.dev/docs/checks/#QF1007) | Merge conditional assignment into variable declaration |  | ✓ |
| [`staticcheck/QF1008`](https://staticcheck.dev/docs/checks/#QF1008) | Omit embedded fields from selector expression |  | ✓ |
| [`staticcheck/QF1009`](https://staticcheck.dev/docs/checks/#QF1009) | Use time.Time.Equal instead of == operator |  | ✓ |
| [`staticcheck/QF1010`](https://staticcheck.dev/docs/checks/#QF1010) | Convert slice of bytes to string when printing it |  | ✓ |
| [`staticcheck/QF1011`](https://staticcheck.dev/docs/checks/#) | Omit redundant type from variable declaration |  | ✓ |
| [`staticcheck/QF1012`](https://staticcheck.dev/docs/checks/#QF1012) | Use fmt.Fprintf(x, ...) instead of x.Write(fmt.Sprintf(...)) |  | ✓ |
