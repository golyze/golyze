package driver

import (
	"bytes"
	"go/ast"
	"go/token"
	"reflect"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/check"
)

// depTier says how a facts analyzer runs on a dependency outside the
// standard library, whose facts are otherwise bundled.
type depTier int

const (
	// depBodies: the facts need every function body, so dependencies are
	// checked in full. The default, which keeps facts exact for analyzers
	// golyze knows nothing about, such as Go rules.
	depBodies depTier = iota
	// depDecl: the facts come from declarations, or from bodies a syntactic
	// test finds before type checking (see needsBodies).
	depDecl
	// depSkip: the facts need bodies. Dependencies in the main module get
	// them another way (bodyfacts.go), and those in other modules go without:
	// analyzing every body costs several times guff's whole run on large
	// repositories (design.md, "Facts and dependency packages"). That another
	// analyzer needs the bodies does not change it (see exactCopies).
	depSkip
)

// depTiers goes by an analyzer's fact type. A repository's Go rule can have
// the name of one of these analyzers, but not its fact type. Some are not built
// in: they serve a repository that adds the published analyzer.
var depTiers = map[string]depTier{
	"honnef.co/go/tools/analysis/facts/deprecated.IsDeprecated":             depDecl,
	"github.com/nishanths/exhaustive/passes/enumerated.isEnumeratedFact":    depDecl,
	"github.com/nishanths/exhaustive/internal/passes/finder.isTypeDecl":     depDecl,
	"github.com/alecthomas/go-check-sumtype.sumTypeFact":                    depDecl,
	"dev.gaijin.team/go/exhaustruct/v5/internal/directive.Fact":             depDecl,
	"golang.org/x/tools/go/analysis/passes/inline.goFixInlineFuncFact":      depDecl,
	"golang.org/x/tools/go/analysis/passes/modernize.newLike":               depDecl,
	"github.com/kkHAIKE/contextcheck.ctxFact":                               depBodies,
	"github.com/golyze/golyze/internal/third_party/xtools/printf.isWrapper": depSkip,
	"golang.org/x/tools/go/analysis/passes/ctrlflow.noReturn":               depSkip,
	"honnef.co/go/tools/analysis/facts/purity.IsPure":                       depSkip,
	"honnef.co/go/tools/analysis/facts/nilness.nilnessFact":                 depSkip,
	"honnef.co/go/tools/staticcheck/sa5012.evenElements":                    depSkip,
	"golang.org/x/tools/go/analysis/passes/findcall.foundFact":              depSkip,
}

// factType names the type of an analyzer's first fact, by which golyze knows
// the analyzer.
func factType(a *analysis.Analyzer) string {
	t := reflect.TypeOf(a.FactTypes[0])
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.PkgPath() + "." + t.Name()
}

// KnownFacts reports whether golyze knows the analyzer whose facts a exports,
// whatever a's name. It holds for an analyzer without facts.
func KnownFacts(a *analysis.Analyzer) bool {
	if len(a.FactTypes) == 0 {
		return true
	}
	_, ok := depTiers[factType(a)]
	return ok
}

// depPlan is how non-standard dependencies without cached facts are checked
// and which analyzers run on them.
type depPlan struct {
	mode check.Mode
	run  []*analysis.Analyzer
	// inline and newexpr say whether needsBodies looks for their candidates.
	inline, newexpr bool
	// bodyOnly are the analyzers that find nothing in a unit needsBodies
	// left at ModeDecl: inline and newexpr, and what only they require
	// (inspect, typeindex). Skipping them there saves the inspector, which
	// sizes its event slice by the file's extent, bodies included.
	bodyOnly map[*analysis.Analyzer]bool
	// markers are texts one of which a dependency's source holds whenever
	// a ModeDecl analyzer can find something in it; nil when an analyzer
	// has no such text. A dependency without any is checked at ModeAPI and
	// its analyzers are skipped: they would export no facts.
	markers [][]byte
}

// depMarkers are the texts each ModeDecl analyzer's facts start from, by
// the analyzer's name: depTiers let only golyze's own through.
var depMarkers = map[string]string{
	"fact_deprecated": "Deprecated:",
	"inline":          "//go:fix inline",
	"newexpr":         "return &",

	"exhaustructdirectives": "exhaustruct:",
}

// factless reports whether no source file holds any of the plan's markers.
func (p depPlan) factless(srcs [][]byte) bool {
	if p.markers == nil {
		return false
	}
	for _, src := range srcs {
		for _, m := range p.markers {
			if bytes.Contains(src, m) {
				return false
			}
		}
	}
	return true
}

func planDeps(x *exactCopies, withFacts []*analysis.Analyzer) depPlan {
	var bodies, decl []*analysis.Analyzer
	for _, a := range withFacts {
		if len(a.FactTypes) == 0 {
			continue
		}
		switch x.tier(a) {
		case depBodies:
			bodies = append(bodies, a)
		case depDecl:
			decl = append(decl, a)
		}
	}
	if len(bodies) > 0 {
		return depPlan{mode: check.ModeFull, run: x.closure(append(bodies, decl...))}
	}
	if len(decl) == 0 {
		return depPlan{mode: check.ModeAPI}
	}
	p := depPlan{mode: check.ModeDecl, run: Closure(decl), bodyOnly: map[*analysis.Analyzer]bool{}}
	var byBody, other []*analysis.Analyzer
	for _, a := range decl {
		m, ok := depMarkers[a.Name]
		if !ok {
			p.markers = nil
			break
		}
		p.markers = append(p.markers, []byte(m))
	}
	for _, a := range decl {
		p.inline = p.inline || a.Name == "inline"
		p.newexpr = p.newexpr || a.Name == "newexpr"
		if a.Name == "inline" || a.Name == "newexpr" {
			byBody = append(byBody, a)
		} else {
			other = append(other, a)
		}
	}
	for _, a := range Closure(byBody) {
		p.bodyOnly[a] = true
	}
	for _, a := range Closure(other) {
		delete(p.bodyOnly, a)
	}
	return p
}

// declOnly reports whether every analyzer of run with facts is one that
// golyze knows to take them from declarations.
func declOnly(x *exactCopies, run []*analysis.Analyzer) bool {
	for _, a := range run {
		if len(a.FactTypes) > 0 && (!KnownFacts(a) || x.tier(a) != depDecl) {
			return false
		}
	}
	return true
}

// needsBodies reports whether a parsed ModeDecl unit holds a function whose
// facts come from its body: one marked `//go:fix inline` for inline, or one
// of the form `func f(x T) *T { return &x }` for newexpr. Such a unit is
// checked in full instead.
func (p depPlan) needsBodies(u *check.Unit) bool {
	for _, f := range u.Files {
		if p.inline {
			for _, cg := range f.Comments {
				for _, c := range cg.List {
					if strings.HasPrefix(c.Text, "//go:fix inline") {
						return true
					}
				}
			}
		}
		if p.newexpr {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && newLike(fd) {
					return true
				}
			}
		}
	}
	return false
}

func newLike(fd *ast.FuncDecl) bool {
	if fd.Body == nil || len(fd.Body.List) != 1 {
		return false
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	u, ok := ret.Results[0].(*ast.UnaryExpr)
	if !ok || u.Op != token.AND {
		return false
	}
	id, ok := u.X.(*ast.Ident)
	if !ok {
		return false
	}
	params := fd.Type.Params.List
	return len(params) == 1 && len(params[0].Names) == 1 && params[0].Names[0].Name == id.Name
}
