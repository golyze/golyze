// Package st1005 is a copy of honnef.co/go/tools/stylecheck/st1005 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package st1005

import (
	"go/constant"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	upstream "honnef.co/go/tools/stylecheck/st1005"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/buildir"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"

	"golang.org/x/tools/go/analysis"
)

func init() {
	callcheck.Want("errors.New", "fmt.Errorf")
	upstream.Analyzer.Requires = append(upstream.Analyzer.Requires, callcheck.Index)
	upstream.Analyzer.Run = run
}

func run(pass *analysis.Pass) (any, error) {
	objNames := map[*ir.Package]map[string]bool{}
	irpkg := buildir.Pkg(pass)
	objNames[irpkg] = map[string]bool{}
	for _, m := range irpkg.Members {
		if typ, ok := m.(*ir.Type); ok {
			objNames[irpkg][typ.Name()] = true
		}
	}
	for _, fn := range buildir.SrcFuncs(pass) {
		objNames[fn.Package()][fn.Name()] = true
	}

	// golyze: only the functions that call errors.New or fmt.Errorf.
	for _, fn := range callcheck.Callers(pass, "errors.New", "fmt.Errorf") {
		if code.IsInTest(pass, fn) {
			// We don't care about malformed error messages in tests;
			// they're usually for direct human consumption, not part
			// of an API
			continue
		}
		for _, block := range fn.Blocks {
		instrLoop:
			for _, ins := range block.Instrs {
				call, ok := ins.(*ir.Call)
				if !ok {
					continue
				}
				if !irutil.IsCallToAny(call.Common(), "errors.New", "fmt.Errorf") {
					continue
				}

				k, ok := call.Common().Args[0].(*ir.Const)
				if !ok {
					continue
				}

				s := constant.StringVal(k.Value)
				if len(s) == 0 {
					continue
				}
				switch s[len(s)-1] {
				case '.', ':', '!', '\n':
					report.Report(pass, call, "error strings should not end with punctuation or newlines")
				}
				before, _, ok0 := strings.Cut(s, " ")
				if !ok0 {
					// single word error message, probably not a real
					// error but something used in tests or during
					// debugging
					continue
				}
				word := before
				first, n := utf8.DecodeRuneInString(word)
				if !unicode.IsUpper(first) {
					continue
				}
				for _, c := range word[n:] {
					if unicode.IsUpper(c) || unicode.IsDigit(c) {
						// Word is probably an initialism or multi-word function name. Digits cover elliptic curves like
						// P384.
						continue instrLoop
					}
				}

				if strings.ContainsRune(word, '(') {
					// Might be a function call
					continue instrLoop
				}
				word = strings.TrimRightFunc(word, func(r rune) bool { return unicode.IsPunct(r) })
				if objNames[fn.Package()][word] {
					// Word is probably the name of a function or type in this package
					continue
				}
				// First word in error starts with a capital
				// letter, and the word doesn't contain any other
				// capitals, making it unlikely to be an
				// initialism or multi-word function name.
				//
				// It could still be a proper noun, though.

				report.Report(pass, call, "error strings should not be capitalized")
			}
		}
	}
	return nil, nil
}
