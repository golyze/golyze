package linters

import (
	"fmt"
	"strings"
	_ "unsafe" // for go:linkname

	"github.com/julz/importas"
)

func init() { register(importasLinter()) }

// The analyzer compiles the aliases into its unexported configuration on
// first use and never again, and offers no other way to undo that.
//
//go:linkname importasConfig github.com/julz/importas.config
var importasConfig *importas.Config

func importasLinter() *Linter {
	var aliases []importasAlias
	l := &Linter{Name: "importas"}
	l.Checks = []*Check{{
		Name: "import-alias", Analyzer: importas.Analyzer, Default: true,
		Doc: "Enforce consistent import aliases.",
	}}
	l.Declare = sameOptions(l, func() []Option {
		return append(boolFlagOptions(&importas.Analyzer.Flags, map[string]string{
			"no-unaliased": "no-unaliased", "no-extra-aliases": "no-extra-aliases",
		}), parsedOption("alias", ListType, []any{}, &aliases, importasAliases))
	})
	l.Apply = func() error {
		importasConfig.RequiredAlias, importasConfig.Rules = nil, nil
		for _, a := range aliases {
			if err := importas.Analyzer.Flags.Set("alias", a.pkg+":"+a.alias); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

type importasAlias struct{ pkg, alias string }

// importasAliases reads the `alias` option: a list of pkg and alias entries.
func importasAliases(v any) ([]importasAlias, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	var out []importasAlias
	byPkg, byAlias := map[string]string{}, map[string]string{}
	for _, e := range list {
		entry, err := mapOpt(e)
		if err != nil {
			return nil, err
		}
		var a importasAlias
		if err := setOptions("entry", entry, map[string]any{"pkg": &a.pkg, "alias": &a.alias}); err != nil {
			return nil, err
		}
		if a.pkg == "" {
			return nil, fmt.Errorf("an alias has no pkg (alias %q)", a.alias)
		}
		if prev, ok := byPkg[a.pkg]; ok {
			return nil, fmt.Errorf("multiple aliases for the same package %s: %q and %q", a.pkg, prev, a.alias)
		}
		byPkg[a.pkg] = a.alias
		// A replacement pattern may be shared by several packages.
		if prev, ok := byAlias[a.alias]; ok && a.alias != "" && !strings.Contains(a.alias, "$") {
			return nil, fmt.Errorf("multiple packages with the same alias %q: %s and %s", a.alias, prev, a.pkg)
		}
		byAlias[a.alias] = a.pkg
		out = append(out, a)
	}
	return out, nil
}
