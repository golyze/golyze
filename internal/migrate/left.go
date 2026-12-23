package migrate

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// LeftComments are the suppression comments of other tools that are in the Go
// files after the migration, also in those that this build leaves out.
type LeftComments struct {
	Count int
	// First is where one of them stands in the files before the migration.
	First token.Position
}

// foreignRule is golyze/foreign-suppression as it will be in the files that the
// written golyze.yaml is for.
type foreignRule struct {
	path    string // of the written file
	configs *config.Lookup
	root    string // where the files are
	// others are the comments that other golyze.yaml files report, with the
	// level there.
	others map[place]string
}

func newForeignRule(o Options, yaml []byte) (*foreignRule, error) {
	r := &foreignRule{others: map[place]string{}, path: filepath.Join(o.OutDir, config.FileName), root: cmp.Or(o.LintDir, o.OutDir)}
	below := inside(o.OutDir, r.root)
	if below {
		r.root = o.OutDir
	}
	if below && !o.Renamed {
		r.configs = config.NearestWith(r.path, yaml, engine.Presets)
		return r, nil
	}
	c, err := config.Parse(r.path, yaml, engine.Presets)
	if err != nil {
		return nil, err
	}
	r.configs = config.Every(c)
	return r, nil
}

// in returns the configuration of a file, and the entry of the rule there with
// what it allows. It is false where the rule reports nothing.
func (r *foreignRule) in(path string) (c *config.Config, rule config.Rule, allowed []string, ok bool) {
	c, err := r.configs.In(filepath.Dir(path))
	if err != nil {
		return nil, rule, nil, false // golyze run reports it
	}
	rule, _ = c.RuleFor(linters.ForeignSuppression, path)
	if rule.Level == config.Off || c.Ignored(path) {
		return nil, rule, nil, false
	}
	allowed, err = linters.AllowedForeign(rule.Options)
	return c, rule, allowed, err == nil
}

// comments finds the comments that the rule reports, and returns those that the
// entry of the written golyze.yaml is for: not those below another golyze.yaml
// that does not extend it, or that has an entry of its own. It looks at all files
// below the directory of golyze.yaml, since a run in any module there reads it, or
// below the one that was linted when golyze.yaml is not above that. planned has
// the new contents of files.
func (r *foreignRule) comments(planned *Comments) (LeftComments, error) {
	var left LeftComments
	// WalkDir does not go into a root that is a symbolic link.
	real, err := filepath.EvalSymlinks(r.root)
	if err != nil {
		return left, err
	}
	err = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			if path == real {
				return err
			}
			return nil // no package either
		case d.IsDir():
			if path != real && skippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		case !isGoFile(d.Name()):
			return nil
		}
		rel, err := filepath.Rel(real, path)
		if err != nil {
			return err
		}
		path = filepath.Join(r.root, rel)
		c, rule, allowed, ok := r.in(path)
		if !ok {
			return nil
		}
		var src []byte
		if planned != nil {
			src = planned.Files[path]
		}
		if src == nil {
			if src, err = os.ReadFile(path); err != nil {
				return nil // such as a link that leads nowhere
			}
		}
		tags := engine.ForeignGosecTags(c, path)
		if !suppress.MayHoldForeign(src) && len(tags) == 1 {
			return nil
		}
		fset := token.NewFileSet()
		// Another build can have comments in code that does not parse.
		f, _ := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil || ast.IsGenerated(f) {
			return nil
		}
		for _, c := range suppress.ForeignComments(f, tags...) {
			if _, reported := c.Except(allowed); !reported {
				continue
			}
			at := fset.PositionFor(c.Comment.Pos(), false)
			if rule.Source != r.path {
				r.others[place{linters.ForeignSuppression, path, at.Line, at.Column}] = rule.Level.String()
				continue
			}
			if left.Count++; left.Count > 1 {
				continue
			}
			left.First = at
			if planned != nil && planned.lines[path].toOld != nil {
				left.First.Line = lineIn(planned.lines[path].toOld, left.First.Line)
			}
		}
		return nil
	})
	return left, err
}

// results returns what a run finds with the rule at a level where the entry
// decides it, and as other golyze.yaml files have it in theirs. comments has found
// those.
func (r *foreignRule) results(of *engine.Result, level config.Level) *engine.Result {
	out := *of
	for _, list := range []*[]report.Issue{&out.Issues, &out.All} {
		*list = slices.DeleteFunc(slices.Clone(*list), func(is report.Issue) bool {
			return is.Rule == linters.ForeignSuppression && !r.decides(is) && r.others[placeOf(is)] == ""
		})
		for i, is := range *list {
			if is.Rule == linters.ForeignSuppression {
				(*list)[i].Level = cmp.Or(r.others[placeOf(is)], level.String())
			}
		}
	}
	return &out
}

// decides reports whether the entry of the written golyze.yaml is for a finding.
func (r *foreignRule) decides(is report.Issue) bool {
	_, rule, _, ok := r.in(is.Pos.Filename)
	return ok && rule.Source == r.path
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// hiddenName: go list skips files and directories with such a name.
func hiddenName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func skippedDir(name string) bool { return name == "vendor" || name == "testdata" || hiddenName(name) }

func isGoFile(name string) bool { return strings.HasSuffix(name, ".go") && !hiddenName(name) }
