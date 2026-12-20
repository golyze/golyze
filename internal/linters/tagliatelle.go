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
	defaultRules := map[string]string{"json": "camel", "yaml": "camel", "header": "header"}
	cfg := tagliatelle.Config{Base: tagliatelle.Base{Rules: maps.Clone(defaultRules)}}
	d := newDelegate("tagliatelle", nil, func() (*analysis.Analyzer, error) { return tagliatelle.New(cfg), nil })
	l := &Linter{Name: "tagliatelle"}
	l.Checks = []*Check{{Name: "tag-case", Analyzer: d.Analyzer, Default: true, Doc: "Report struct tag names that do not follow the configured case."}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := configureChecks(l, opts, func(c *Check, o map[string]any) error {
			for k, v := range o {
				if k != "case" {
					return unknownOption(k, "%s: unknown option %q", c.ID(), k)
				}
				co, err := mapOpt(v)
				if err != nil {
					return fmt.Errorf("%s: option %q: %w", c.ID(), k, err)
				}
				for ck, cv := range co {
					if ck != "overrides" {
						continue
					}
					list, ok := cv.([]any)
					if !ok {
						return fmt.Errorf("%s: option %q: overrides: want a list", c.ID(), k)
					}
					for _, item := range list {
						im, err := mapOpt(item)
						if err != nil {
							return fmt.Errorf("%s: option %q: overrides: %w", c.ID(), k, err)
						}
						var ov tagliatelle.Overrides
						rest := map[string]any{}
						for ik, iv := range im {
							if ik == "pkg" {
								if ov.Package, err = stringOpt(iv); err != nil {
									return fmt.Errorf("%s: option %q: overrides: pkg: %w", c.ID(), k, err)
								}
								continue
							}
							rest[ik] = iv
						}
						if err := tagliatelleBase(c.ID(), rest, &ov.Base); err != nil {
							return err
						}
						cfg.Overrides = append(cfg.Overrides, ov)
					}
				}
				rest := map[string]any{}
				for ck, cv := range co {
					if ck != "overrides" {
						rest[ck] = cv
					}
				}
				var base tagliatelle.Base
				if err := tagliatelleBase(c.ID(), rest, &base); err != nil {
					return err
				}
				maps.Copy(cfg.Rules, base.Rules)
				cfg.ExtendedRules = base.ExtendedRules
				cfg.UseFieldName = base.UseFieldName
				cfg.IgnoredFields = base.IgnoredFields
			}
			return nil
		})
		if err != nil {
			return err
		}
		return d.rebuild()
	}
	return l
}
