package linters

import (
	"fmt"
	"maps"
	"strings"

	"github.com/ldez/tagliatelle"
	"golang.org/x/tools/go/analysis"
)

func init() { register(tagliatelleLinter()) }

// tagliatelleBase decodes the option map shared by `case` and each of its
// overrides.
func tagliatelleBase(id string, o map[string]any, dst *tagliatelle.Base) error {
	for k, v := range o {
		var err error
		switch k {
		case "rules":
			var m map[string]any
			if m, err = mapOpt(v); err != nil {
				break
			}
			rules := map[string]string{}
			for name, c := range m {
				if rules[name], err = stringOpt(c); err != nil {
					break
				}
			}
			dst.Rules = rules
		case "extended-rules":
			dst.ExtendedRules, err = tagliatelleExtendedRules(v)
		case "use-field-name":
			dst.UseFieldName, err = boolOpt(v)
		case "ignored-fields":
			dst.IgnoredFields, err = stringList(v)
		case "ignore":
			dst.Ignore, err = boolOpt(v)
		default:
			return unknownOption(k, "%s: unknown option %q", id, k)
		}
		if err != nil {
			return fmt.Errorf("%s: option %q: %w", id, k, err)
		}
	}
	return nil
}

func tagliatelleExtendedRules(v any) (map[string]tagliatelle.ExtendedRule, error) {
	m, err := mapOpt(v)
	if err != nil {
		return nil, err
	}
	out := make(map[string]tagliatelle.ExtendedRule, len(m))
	for name, r := range m {
		rm, err := mapOpt(r)
		if err != nil {
			return nil, err
		}
		var rule tagliatelle.ExtendedRule
		for k, v := range rm {
			switch k {
			case "case":
				rule.Case, err = stringOpt(v)
			case "extra-initialisms":
				rule.ExtraInitialisms, err = boolOpt(v)
			case "initialism-overrides":
				var im map[string]any
				if im, err = mapOpt(v); err != nil {
					break
				}
				rule.InitialismOverrides = make(map[string]bool, len(im))
				for ik, iv := range im {
					var b bool
					if b, err = boolOpt(iv); err != nil {
						break
					}
					rule.InitialismOverrides[strings.ToUpper(ik)] = b
				}
			default:
				err = fmt.Errorf("unknown key %q", k)
			}
			if err != nil {
				return nil, fmt.Errorf("extended rule %q: %w", name, err)
			}
		}
		out[name] = rule
	}
	return out, nil
}

func tagliatelleLinter() *Linter {
	cfg := tagliatelle.Config{Base: tagliatelle.Base{Rules: maps.Clone(tagliatelleRules)}}
	d := newDelegate("tagliatelle", nil, func() (*analysis.Analyzer, error) { return tagliatelle.New(cfg), nil })
	l := &Linter{Name: "tagliatelle"}
	l.Checks = []*Check{{Name: "tag-case", Analyzer: d.Analyzer, Default: true, Doc: "Report struct tag names that do not follow the configured case."}}
	l.Declare = sameOptions(l, func() []Option {
		rules := map[string]any{}
		for tag, c := range tagliatelleRules {
			rules[tag] = c
		}
		return []Option{parsedOption("case", MapType, map[string]any{"rules": rules}, &cfg, tagliatelleCase)}
	})
	l.Apply = d.rebuild
	return l
}

var tagliatelleRules = map[string]string{"json": "camel", "yaml": "camel", "header": "header"}

// tagliatelleCase reads the `case` option. Its rules add to the default ones.
func tagliatelleCase(v any) (tagliatelle.Config, error) {
	cfg := tagliatelle.Config{Base: tagliatelle.Base{Rules: maps.Clone(tagliatelleRules)}}
	settings, err := mapOpt(v)
	if err != nil {
		return cfg, err
	}
	rest := maps.Clone(settings)
	if v, ok := rest["overrides"]; ok {
		delete(rest, "overrides")
		list, err := listOpt(v)
		if err != nil {
			return cfg, fmt.Errorf("overrides: %w", err)
		}
		for _, item := range list {
			m, err := mapOpt(item)
			if err != nil {
				return cfg, fmt.Errorf("overrides: %w", err)
			}
			var o tagliatelle.Overrides
			fields := maps.Clone(m)
			if pkg, ok := fields["pkg"]; ok {
				delete(fields, "pkg")
				if o.Package, err = stringOpt(pkg); err != nil {
					return cfg, fmt.Errorf("overrides: pkg: %w", err)
				}
			}
			if err := tagliatelleBase("overrides", fields, &o.Base); err != nil {
				return cfg, err
			}
			cfg.Overrides = append(cfg.Overrides, o)
		}
	}
	var base tagliatelle.Base
	if err := tagliatelleBase("case", rest, &base); err != nil {
		return cfg, err
	}
	maps.Copy(cfg.Rules, base.Rules)
	cfg.ExtendedRules = base.ExtendedRules
	cfg.UseFieldName = base.UseFieldName
	cfg.IgnoredFields = base.IgnoredFields
	return cfg, nil
}
