package linters

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/julz/importas"
)

func init() { register(importasLinter()) }

func importasLinter() *Linter {
	l := &Linter{Name: "importas"}
	l.Checks = []*Check{{
		Name: "import-alias", Analyzer: importas.Analyzer, Default: true,
		Doc: "Enforce consistent import aliases.",
	}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			id := "importas/" + name
			var noUnaliased, noExtraAliases bool
			rest := maps.Clone(o)
			delete(rest, "alias")
			if err := setOptions(id, rest, map[string]any{"no-unaliased": &noUnaliased, "no-extra-aliases": &noExtraAliases}); err != nil {
				return err
			}
			aliases, ok := o["alias"].([]any)
			if _, set := o["alias"]; set && !ok {
				return fmt.Errorf("%s: option \"alias\": want a list", id)
			}
			flags := importas.Analyzer.Flags
			if err := flags.Set("no-unaliased", strconv.FormatBool(noUnaliased)); err != nil {
				return err
			}
			if err := flags.Set("no-extra-aliases", strconv.FormatBool(noExtraAliases)); err != nil {
				return err
			}
			byPkg, byAlias := map[string]string{}, map[string]string{}
			for _, a := range aliases {
				entry, err := mapOpt(a)
				if err != nil {
					return fmt.Errorf("%s: option \"alias\": %v", id, err)
				}
				var pkg, alias string
				if err := setOptions(id+" alias", entry, map[string]any{"pkg": &pkg, "alias": &alias}); err != nil {
					return err
				}
				if pkg == "" {
					return fmt.Errorf("%s: an alias has no pkg (alias %q)", id, alias)
				}
				if prev, ok := byPkg[pkg]; ok {
					return fmt.Errorf("%s: multiple aliases for the same package %s: %q and %q", id, pkg, prev, alias)
				}
				byPkg[pkg] = alias
				// A replacement pattern may be shared by several packages.
				if prev, ok := byAlias[alias]; ok && alias != "" && !strings.Contains(alias, "$") {
					return fmt.Errorf("%s: multiple packages with the same alias %q: %s and %s", id, alias, prev, pkg)
				}
				byAlias[alias] = pkg
				if err := flags.Set("alias", pkg+":"+alias); err != nil {
					return fmt.Errorf("%s: %w", id, err)
				}
			}
		}
		return nil
	}
	return l
}
