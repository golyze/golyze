package linters

import (
	"fmt"
	"strings"

	"github.com/MirrexOne/unqueryvet"
	uqconfig "github.com/MirrexOne/unqueryvet/pkg/config"
	"golang.org/x/tools/go/analysis"
)

func init() { register(unqueryvetLinter()) }

type unqueryvetOptions struct {
	sqlBuilders, aliasedWildcard, stringConcat, formatStrings, stringBuilder, subqueries bool
	allowedPatterns, ignoredFunctions, allow                                              []string
	builders                                                                              uqconfig.SQLBuildersConfig
	customRules                                                                           []uqconfig.CustomRule
}

// settings builds upstream's settings for one check: the detectors of the
// other checks are off.
func (o *unqueryvetOptions) settings(n1, sqli, tx bool) uqconfig.UnqueryvetSettings {
	cfg := uqconfig.DefaultSettings()
	cfg.CheckSQLBuilders = o.sqlBuilders
	cfg.CheckAliasedWildcard = o.aliasedWildcard
	cfg.CheckStringConcat = o.stringConcat
	cfg.CheckFormatStrings = o.formatStrings
	cfg.CheckStringBuilder = o.stringBuilder
	cfg.CheckSubqueries = o.subqueries
	cfg.N1DetectionEnabled = n1
	cfg.SQLInjectionDetectionEnabled = sqli
	cfg.TxLeakDetectionEnabled = tx
	cfg.IgnoredFunctions = o.ignoredFunctions
	if len(o.allow) > 0 {
		cfg.Allow = o.allow
	}
	if len(o.allowedPatterns) > 0 {
		cfg.AllowedPatterns = o.allowedPatterns
	}
	cfg.SQLBuilders = o.builders
	if !n1 && !sqli && !tx {
		cfg.CustomRules = o.customRules
	}
	return cfg
}

func unqueryvetLinter() *Linter {
	opts := &unqueryvetOptions{
		sqlBuilders: true, aliasedWildcard: true, stringConcat: true, formatStrings: true, stringBuilder: true, subqueries: true,
		builders: uqconfig.SQLBuildersConfig{Squirrel: true, GORM: true, SQLx: true, Ent: true, PGX: true, Bun: true, SQLBoiler: true, Jet: true},
	}
	// The other detectors report "[severity] message"; select-star never does.
	bracketed := func(d analysis.Diagnostic) bool { return strings.HasPrefix(d.Message, "[") }
	modes := []struct {
		name, doc string
		def       bool
		n1, sqli  bool
		tx        bool
	}{
		{"select-star", "Report SELECT * in SQL strings and SQL builders.", true, false, false, false},
		{"n1-queries", "Report database queries that run inside loops.", false, true, false, false},
		{"sql-injection", "Report queries built from unsanitized input.", false, false, true, false},
		{"tx-leaks", "Report transactions that are not committed or rolled back.", false, false, false, true},
	}
	l := &Linter{Name: "unqueryvet", Message: func(_ *Check, msg string) string { return msg }}
	delegates := map[string]*delegate{}
	for _, m := range modes {
		var keep func(analysis.Diagnostic) bool
		if m.name != "select-star" {
			keep = bracketed
		}
		d := newDelegate("unqueryvet/"+m.name, keep, func() (*analysis.Analyzer, error) {
			cfg := opts.settings(m.n1, m.sqli, m.tx)
			return unqueryvet.NewWithConfig(&cfg), nil
		})
		delegates[m.name] = d
		l.Checks = append(l.Checks, &Check{Name: m.name, Analyzer: d.Analyzer, Default: m.def, Doc: m.doc})
	}
	l.Configure = func(opts2 map[string]map[string]any) error {
		err := configureChecks(l, opts2, func(c *Check, o map[string]any) error {
			if c.Name != "select-star" {
				return setOptions(c.ID(), o, map[string]any{})
			}
			rest := map[string]any{}
			for k, v := range o {
				switch k {
				case "sql-builders":
					m, err := mapOpt(v)
					if err != nil {
						return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
					}
					dst := map[string]*bool{
						"squirrel": &opts.builders.Squirrel, "gorm": &opts.builders.GORM, "sqlx": &opts.builders.SQLx,
						"ent": &opts.builders.Ent, "pgx": &opts.builders.PGX, "bun": &opts.builders.Bun,
						"sqlboiler": &opts.builders.SQLBoiler, "jet": &opts.builders.Jet,
					}
					for bk, bv := range m {
						p, ok := dst[bk]
						if !ok {
							return fmt.Errorf("%s: option %q: unknown builder %q", c.ID(), k, bk)
						}
						b, err := boolOpt(bv)
						if err != nil {
							return fmt.Errorf("%s: option %q.%s: %v", c.ID(), k, bk, err)
						}
						*p = b
					}
				case "custom-rules":
					rules, err := unqueryvetCustomRules(v)
					if err != nil {
						return fmt.Errorf("%s: option %q: %v", c.ID(), k, err)
					}
					opts.customRules = rules
				default:
					rest[k] = v
				}
			}
			return setOptions(c.ID(), rest, map[string]any{
				"check-sql-builders":     &opts.sqlBuilders,
				"allowed-patterns":       &opts.allowedPatterns,
				"ignored-functions":      &opts.ignoredFunctions,
				"check-aliased-wildcard": &opts.aliasedWildcard,
				"check-string-concat":    &opts.stringConcat,
				"check-format-strings":   &opts.formatStrings,
				"check-string-builder":   &opts.stringBuilder,
				"check-subqueries":       &opts.subqueries,
				"allow":                  &opts.allow,
			})
		})
		if err != nil {
			return err
		}
		for _, d := range delegates {
			if err := d.rebuild(); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

func unqueryvetCustomRules(v any) ([]uqconfig.CustomRule, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("want a list")
	}
	var rules []uqconfig.CustomRule
	for _, item := range list {
		m, err := mapOpt(item)
		if err != nil {
			return nil, err
		}
		// The rule's severity is fixed and its fix is not applied.
		r := uqconfig.CustomRule{Severity: "error"}
		for k, v := range m {
			switch k {
			case "id":
				r.ID, err = stringOpt(v)
			case "pattern":
				r.Pattern, err = stringOpt(v)
			case "patterns":
				r.Patterns, err = stringList(v)
			case "when":
				r.When, err = stringOpt(v)
			case "message":
				r.Message, err = stringOpt(v)
			case "action":
				r.Action, err = stringOpt(v)
			case "fix":
			default:
				err = fmt.Errorf("unknown key %q", k)
			}
			if err != nil {
				return nil, fmt.Errorf("custom rule %q: %v", k, err)
			}
		}
		rules = append(rules, r)
	}
	return rules, nil
}
