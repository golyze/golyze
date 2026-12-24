package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"path/filepath"
	"strings"
	"sync"

	"github.com/OpenPeeDeeP/depguard/v2"
	"golang.org/x/tools/go/analysis"
)

func init() { register(depguardLinter()) }

var (
	depguardSettings depguard.LinterSettings
	depguardCompiled = depguardCompile()
)

// depguardCompile compiles the settings on the first use of the result: with
// no rules it allows the standard library only, and expanding `$gostd` runs
// `go list`.
func depguardCompile() func() (*analysis.Analyzer, error) {
	return sync.OnceValues(func() (*analysis.Analyzer, error) {
		ua := depguard.NewUncompiledAnalyzer(&depguardSettings)
		if err := ua.Compile(); err != nil {
			return nil, fmt.Errorf("depguard: %w", err)
		}
		return ua.Analyzer, nil
	})
}

var depguardAnalyzer = &analysis.Analyzer{
	Name: "depguard",
	Doc:  "Go linter that checks if package imports are in a list of acceptable packages",
	Run: func(pass *analysis.Pass) (any, error) {
		a, err := depguardCompiled()
		if err != nil {
			return nil, err
		}
		// depguard matches the name that a position gives.
		for _, f := range pass.Files {
			name := Place(pass.Fset.PositionFor(f.Pos(), true).Filename)
			view := *pass
			view.Files, view.Fset = []*ast.File{f}, token.NewFileSet()
			view.Fset.AddFile(name, int(f.FileStart), int(f.FileEnd-f.FileStart))
			if _, err := a.Run(&view); err != nil {
				return nil, err
			}
		}
		return nil, nil
	},
}

func depguardLinter() *Linter {
	l := &Linter{Name: "depguard", Recommended: false}
	l.Checks = []*Check{{
		Name: "import-not-allowed", Analyzer: depguardAnalyzer, Default: true,
		Doc: "Report imports that are not in a list of acceptable packages.",
	}}
	l.Declare = sameOptions(l, func() []Option {
		o := parsedOption("rules", MapType, map[string]any{}, &depguardSettings, func(v any) (depguard.LinterSettings, error) {
			rules, err := mapOpt(v)
			if err != nil {
				return nil, err
			}
			return depguardRules(rules)
		})
		o.Resolve = depguardResolve
		return []Option{o}
	})
	l.Apply = func() error {
		depguardCompiled = depguardCompile()
		return nil
	}
	return l
}

// depguardResolve makes the file globs of the rules absolute, as depguard
// matches them with absolute names. What is not of the expected shape stays for
// depguardRules to reject.
func depguardResolve(v any, dir string) any {
	rules, err := mapOpt(v)
	if err != nil {
		return v
	}
	out := maps.Clone(rules)
	for name, rule := range rules {
		fields, err := mapOpt(rule)
		if err != nil {
			continue
		}
		var files []string
		if fields["files"] == nil || setOptions(name, map[string]any{"files": fields["files"]}, map[string]any{"files": &files}) != nil {
			continue
		}
		globs := make([]any, len(files))
		for i, f := range files {
			globs[i] = depguardGlob(f, dir)
		}
		fields = maps.Clone(fields)
		fields["files"] = globs
		out[name] = fields
	}
	return out
}

func depguardGlob(glob, dir string) string {
	glob, not := strings.CutPrefix(glob, "!")
	quote := func(dir string) string { return globMeta.Replace(filepath.ToSlash(dir)) }
	base := quote(dir)
	glob = strings.NewReplacer("${base-path}", base, "${config-path}", base).Replace(glob)
	if glob != "" && !matchesAbsolute(glob) {
		glob = strings.TrimPrefix(glob, "./")
		for strings.HasPrefix(glob, "../") {
			glob, dir = glob[len("../"):], filepath.Dir(dir)
		}
		glob = strings.TrimSuffix(quote(dir), "/") + "/" + glob
	}
	if not {
		return "!" + glob
	}
	return glob
}

// matchesAbsolute reports whether a glob can match an absolute name as it is.
// Those that start with $ are depguard's own, $all and $test.
func matchesAbsolute(glob string) bool {
	if !strings.HasPrefix(glob, "{") {
		return strings.HasPrefix(glob, "**") || strings.HasPrefix(glob, "$") || filepath.IsAbs(glob)
	}
	depth, start := 0, 1
	for i, c := range glob {
		switch c {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 || depth == 1 && c == ',' {
			if !matchesAbsolute(glob[start:i]) {
				return false
			}
			start = i + 1
		}
		if depth == 0 {
			break
		}
	}
	return true
}

var globMeta = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "{", `\{`, "}", `\}`)

// depguardRules maps golangci-lint's `rules` setting, a map from rule name
// to list-mode, files, allow and a deny list of pkg and desc entries.
func depguardRules(rules map[string]any) (depguard.LinterSettings, error) {
	settings := depguard.LinterSettings{}
	for name, v := range rules {
		fields, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", name, err)
		}
		list := &depguard.List{Deny: map[string]string{}}
		var files []string
		rest := maps.Clone(fields)
		delete(rest, "deny")
		if err := setOptions("rule "+name, rest, map[string]any{
			"list-mode": &list.ListMode, "files": &files, "allow": &list.Allow,
		}); err != nil {
			return nil, err
		}
		deny, ok := fields["deny"].([]any)
		if _, set := fields["deny"]; set && !ok {
			return nil, fmt.Errorf("rule %q: deny: want a list", name)
		}
		list.Files = append(list.Files, files...)
		for _, d := range deny {
			entry, err := mapOpt(d)
			if err != nil {
				return nil, fmt.Errorf("rule %q: deny entry: %w", name, err)
			}
			var pkg, desc string
			if err := setOptions("rule "+name+" deny", entry, map[string]any{"pkg": &pkg, "desc": &desc}); err != nil {
				return nil, err
			}
			list.Deny[pkg] = desc
		}
		settings[name] = list
	}
	return settings, nil
}
