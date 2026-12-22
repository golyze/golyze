package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	_ "unsafe" // for go:linkname

	"github.com/sonatard/noctx"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/analysis/passes/shadow"
	"golang.org/x/tools/go/ast/inspector"
	"honnef.co/go/tools/knowledge"
	"honnef.co/go/tools/staticcheck/sa1019"
)

// The options in this file have no counterpart in golangci-lint: they name
// the code whose findings to leave out, where golangci-lint matches messages
// with regular expressions. The migration turns such expressions into them.

// ignoreOption adds to an upstream analyzer an option that lists what not to
// report. ignored tells whether an entry of the list covers a diagnostic.
func ignoreOption(name string, a *analysis.Analyzer, ignored func(list []string, pass *analysis.Pass, d analysis.Diagnostic) bool) Option {
	var list []string
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		if len(list) == 0 {
			return run(pass)
		}
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			if !ignored(list, pass, d) {
				pass.Report(d)
			}
		}
		return run(&p)
	}
	return option(name, &list)
}

// ignoreSymbols leaves out deprecated symbols and packages by the names that
// SA1019's messages give them.
var ignoreSymbols = ignoreOption("ignore-symbols", sa1019.Analyzer, func(list []string, _ *analysis.Pass, d analysis.Diagnostic) bool {
	name, _, _ := strings.Cut(d.Message, " is deprecated: ")
	name, _, _ = strings.Cut(name, " has been deprecated since ")
	return slices.ContainsFunc(list, func(entry string) bool { return NamesSymbol(entry, name) })
})

// NamesSymbol reports whether an entry of SA1019's ignore-symbols covers a
// name in its messages: the entry is the name, or the import path of the
// package that a symbol belongs to, as in example.com/p for example.com/p.F
// and (*example.com/p.T).M.
func NamesSymbol(entry, name string) bool {
	if entry == name {
		return true
	}
	symbol, ok := strings.CutPrefix(strings.TrimLeft(name, "(*"), entry+".")
	if !ok {
		return false
	}
	// Otherwise, entry can be only the start of the import path, as
	// gopkg.in/yaml is of gopkg.in/yaml.v3.
	symbol, _, _ = strings.Cut(symbol, ")")
	symbol, _, _ = strings.Cut(symbol, "[")
	if strings.ContainsAny(symbol, "./") {
		return false
	}
	return token.IsExported(symbol) || strings.HasPrefix(name, "(")
}

// StdDeprecations gives, for each deprecated symbol and package of the
// standard library, SA1019's message about it up to the text of its doc
// comment.
func StdDeprecations() map[string]string {
	out := map[string]string{}
	version := func(v string) string { return "Go " + strings.TrimPrefix(v, "go") }
	for name, d := range knowledge.StdlibDeprecations {
		msg := name + " has been deprecated since " + version(d.DeprecatedSince)
		switch d.AlternativeAvailableSince {
		case knowledge.DeprecatedNeverUse:
			msg += " because it shouldn't be used"
		case d.DeprecatedSince, knowledge.DeprecatedUseNoLonger:
		default:
			msg += " and an alternative has been available since " + version(d.AlternativeAvailableSince)
		}
		out[name] = msg + ": "
	}
	return out
}

// ignoreFunctions leaves out calls by the function's full name, which noctx's
// messages start with.
var ignoreFunctions = ignoreOption("ignore-functions", noctx.Analyzer, func(list []string, _ *analysis.Pass, d analysis.Diagnostic) bool {
	name, _, _ := strings.Cut(d.Message, " ")
	return slices.Contains(list, name)
})

//go:linkname noctxMessages github.com/sonatard/noctx.ngFuncMessages
var noctxMessages map[string]string

// NoctxMessages gives noctx's message about each function it reports.
func NoctxMessages() map[string]string {
	out := map[string]string{}
	for name, msg := range noctxMessages {
		out[name] = name + " " + msg
	}
	return out
}

// ignoreNames leaves out the variables with these names.
var ignoreNames = ignoreOption("ignore-names", shadow.Analyzer, func(list []string, pass *analysis.Pass, d analysis.Diagnostic) bool {
	in := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	c, ok := in.Root().FindByPos(d.Pos, d.End)
	if !ok {
		return false
	}
	id, ok := c.Node().(*ast.Ident)
	return ok && slices.Contains(list, id.Name)
})

// conversion is a pair of basic integer types.
type conversion struct{ from, to types.BasicKind }

// ignoredConversions are the ones G115 leaves out.
var ignoredConversions map[conversion]bool

// intTypes are the integer types by name. byte and rune are here under the
// kind of uint8 and int32: gosec prints whichever name it met first in the
// package.
var intTypes = func() map[string]types.BasicKind {
	out := map[string]types.BasicKind{}
	for _, t := range slices.Concat(types.Typ, []*types.Basic{
		types.Universe.Lookup("byte").Type().(*types.Basic),
		types.Universe.Lookup("rune").Type().(*types.Basic),
	}) {
		if t.Info()&types.IsInteger != 0 && t.Info()&types.IsUntyped == 0 {
			out[t.Name()] = t.Kind()
		}
	}
	return out
}()

func parseConversion(s string) (conversion, error) {
	from, to, _ := strings.Cut(s, "->")
	f, okFrom := intTypes[strings.TrimSpace(from)]
	t, okTo := intTypes[strings.TrimSpace(to)]
	if !okFrom || !okTo {
		return conversion{}, fmt.Errorf(`%q is invalid, want two integer types, as in "int -> uint8"`, s)
	}
	return conversion{f, t}, nil
}

func parseConversions(v any) (map[conversion]bool, error) {
	list, err := stringList(v)
	if err != nil {
		return nil, err
	}
	out := map[conversion]bool{}
	for _, s := range list {
		c, err := parseConversion(s)
		if err != nil {
			return nil, err
		}
		out[c] = true
	}
	return out, nil
}

// conversionMessage is what gosec says about a conversion, which is all its
// issue holds of it.
const conversionMessage = "integer overflow conversion "

func ignoresConversion(what string) bool {
	if len(ignoredConversions) == 0 {
		return false
	}
	pair, ok := strings.CutPrefix(what, conversionMessage)
	if !ok {
		return false
	}
	c, err := parseConversion(pair)
	return err == nil && ignoredConversions[c]
}

// ConversionMessages gives G115's messages about each conversion that can
// overflow, by its entry in ignore-conversions; one with a byte or a rune has
// several.
func ConversionMessages() map[string][]string {
	names := map[types.BasicKind][]string{}
	for _, name := range slices.Sorted(maps.Keys(intTypes)) {
		names[intTypes[name]] = append(names[intTypes[name]], name)
	}
	out := map[string][]string{}
	for from := range names {
		for to := range names {
			if !canOverflow(from, to) {
				continue
			}
			entry := types.Typ[from].Name() + " -> " + types.Typ[to].Name()
			for _, a := range names[from] {
				for _, b := range names[to] {
					out[entry] = append(out[entry], "G115: "+conversionMessage+a+" -> "+b)
				}
			}
		}
	}
	return out
}

// canOverflow is gosec's rule, which takes int, uint and uintptr for 64 bits
// wide and leaves out conversions between them.
func canOverflow(from, to types.BasicKind) bool {
	word := func(k types.BasicKind) bool { return k == types.Int || k == types.Uint || k == types.Uintptr }
	signed := func(k types.BasicKind) bool { return types.Typ[k].Info()&types.IsUnsigned == 0 }
	size := func(k types.BasicKind) int64 { return types.SizesFor("gc", "amd64").Sizeof(types.Typ[k]) }
	switch {
	case word(from) && word(to):
		return false
	case signed(from) == signed(to):
		return size(from) > size(to)
	}
	return signed(from) || size(from) >= size(to)
}
