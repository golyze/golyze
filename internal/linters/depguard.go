package linters

import (
	"fmt"
	"maps"
	"os"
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
		return a.Run(pass)
	},
}

func depguardLinter() *Linter {
	l := &Linter{Name: "depguard", Recommended: false}
	l.Checks = []*Check{{
		Name: "import-not-allowed", Analyzer: depguardAnalyzer, Default: true,
		Doc: "Report imports that are not in a list of acceptable packages.",
	}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{parsedOption("rules", MapType, map[string]any{}, &depguardSettings, func(v any) (depguard.LinterSettings, error) {
			rules, err := mapOpt(v)
			if err != nil {
				return nil, err
			}
			return depguardRules(rules)
		})}
	})
	l.Apply = func() error {
		depguardCompiled = depguardCompile()
		return nil
	}
	return l
}

// depguardRules maps golangci-lint's `rules` setting, a map from rule name
// to list-mode, files, allow and a deny list of pkg and desc entries.
func depguardRules(rules map[string]any) (depguard.LinterSettings, error) {
	cwd, _ := os.Getwd()
	placeholders := strings.NewReplacer("${base-path}", cwd, "${config-path}", cwd)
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
		for _, f := range files {
			list.Files = append(list.Files, placeholders.Replace(f))
		}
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
