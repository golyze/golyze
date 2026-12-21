package deprecated

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
)

type IsDeprecated struct{ Msg string }

func (*IsDeprecated) AFact()           {}
func (d *IsDeprecated) String() string { return "Deprecated: " + d.Msg }

// Result holds the deprecation facts the pass sees. It collects them on
// first use: only checks of root packages ask, and collecting every fact of
// every dependency for each package was most of the analyzer's time
// (golyze).
type Result struct {
	once     sync.Once
	objFacts func() []analysis.ObjectFact
	pkgFacts func() []analysis.PackageFact
	objects  map[types.Object]*IsDeprecated
	packages map[*types.Package]*IsDeprecated
}

func (r *Result) collect() {
	r.once.Do(func() {
		r.objects = map[types.Object]*IsDeprecated{}
		r.packages = map[*types.Package]*IsDeprecated{}
		for _, fact := range r.objFacts() {
			r.objects[fact.Object] = fact.Fact.(*IsDeprecated)
		}
		for _, fact := range r.pkgFacts() {
			r.packages[fact.Package] = fact.Fact.(*IsDeprecated)
		}
	})
}

// Object returns obj's deprecation, if it is deprecated.
func (r *Result) Object(obj types.Object) (*IsDeprecated, bool) {
	r.collect()
	d, ok := r.objects[obj]
	return d, ok
}

// Package returns pkg's deprecation, if it is deprecated.
func (r *Result) Package(pkg *types.Package) (*IsDeprecated, bool) {
	r.collect()
	d, ok := r.packages[pkg]
	return d, ok
}

var Analyzer = &analysis.Analyzer{
	Name:       "fact_deprecated",
	Doc:        "Mark deprecated objects",
	Run:        deprecated,
	FactTypes:  []analysis.Fact{(*IsDeprecated)(nil)},
	ResultType: reflect.TypeFor[*Result](),
}

func deprecated(pass *analysis.Pass) (any, error) {
	var names []*ast.Ident

	extractDeprecatedMessage := func(docs []*ast.CommentGroup) string {
		for _, doc := range docs {
			if doc == nil {
				continue
			}
			parts := strings.SplitSeq(doc.Text(), "\n\n")
			for part := range parts {
				if !strings.HasPrefix(part, "Deprecated: ") {
					continue
				}
				alt := part[len("Deprecated: "):]
				alt = strings.Replace(alt, "\n", " ", -1)
				return alt
			}
		}
		return ""
	}

	doDocs := func(names []*ast.Ident, docs []*ast.CommentGroup) {
		alt := extractDeprecatedMessage(docs)
		if alt == "" {
			return
		}

		for _, name := range names {
			obj := pass.TypesInfo.ObjectOf(name)
			pass.ExportObjectFact(obj, &IsDeprecated{alt})
		}
	}

	var docs []*ast.CommentGroup
	for _, f := range pass.Files {
		docs = append(docs, f.Doc)
	}
	if alt := extractDeprecatedMessage(docs); alt != "" {
		// Don't mark package syscall as deprecated, even though
		// it is. A lot of people still use it for simple
		// constants like SIGKILL, and I am not comfortable
		// telling them to use x/sys for that.
		if pass.Pkg.Path() != "syscall" {
			pass.ExportPackageFact(&IsDeprecated{alt})
		}
	}

	docs = docs[:0]
	for _, f := range pass.Files {
		fn := func(node ast.Node) bool {
			if node == nil {
				return true
			}
			var ret bool
			switch node := node.(type) {
			case *ast.GenDecl:
				switch node.Tok {
				case token.TYPE, token.CONST, token.VAR:
					docs = append(docs, node.Doc)
					for i := range node.Specs {
						switch n := node.Specs[i].(type) {
						case *ast.ValueSpec:
							names = append(names, n.Names...)
						case *ast.TypeSpec:
							names = append(names, n.Name)
						}
					}
					ret = true
				default:
					return false
				}
			case *ast.FuncDecl:
				docs = append(docs, node.Doc)
				names = []*ast.Ident{node.Name}
				ret = false
			case *ast.TypeSpec:
				docs = append(docs, node.Doc)
				names = []*ast.Ident{node.Name}
				ret = true
			case *ast.ValueSpec:
				docs = append(docs, node.Doc)
				names = node.Names
				ret = false
			case *ast.File:
				return true
			case *ast.StructType:
				for _, field := range node.Fields.List {
					doDocs(field.Names, []*ast.CommentGroup{field.Doc})
				}
				return false
			case *ast.InterfaceType:
				for _, field := range node.Methods.List {
					doDocs(field.Names, []*ast.CommentGroup{field.Doc})
				}
				return false
			default:
				return false
			}
			if len(names) == 0 || len(docs) == 0 {
				return ret
			}
			doDocs(names, docs)

			docs = docs[:0]
			names = nil
			return ret
		}
		ast.Inspect(f, fn)
	}

	return &Result{objFacts: pass.AllObjectFacts, pkgFacts: pass.AllPackageFacts}, nil
}
