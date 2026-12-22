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
	allowedPatterns, ignoredFunctions, allow                                             []string
	builders                                                                             uqconfig.SQLBuildersConfig
	customRules                                                                          []uqconfig.CustomRule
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
	l.Declare = func() map[string][]Option {
		return map[string][]Option{"select-star": {
			option("check-sql-builders", &opts.sqlBuilders),
			option("allowed-patterns", &opts.allowedPatterns),
			option("ignored-functions", &opts.ignoredFunctions),
			option("check-aliased-wildcard", &opts.aliasedWildcard),
			option("check-string-concat", &opts.stringConcat),
			option("check-format-strings", &opts.formatStrings),
			option("check-string-builder", &opts.stringBuilder),
			option("check-subqueries", &opts.subqueries),
			option("allow", &opts.allow),
			unqueryvetBuilders(&opts.builders),
			parsedOption("custom-rules", ListType, []any{}, &opts.customRules, unqueryvetCustomRules),
		}}
	}
	l.Apply = func() error {
		for _, d := range delegates {
			if err := d.rebuild(); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

// unqueryvetBuilders declares the `sql-builders` option: a map that turns the
// checks of single SQL builders on and off.
func unqueryvetBuilders(b *uqconfig.SQLBuildersConfig) Option {
	fields := func(b *uqconfig.SQLBuildersConfig) map[string]*bool {
		return map[string]*bool{
			"squirrel": &b.Squirrel, "gorm": &b.GORM, "sqlx": &b.SQLx, "ent": &b.Ent,
			"pgx": &b.PGX, "bun": &b.Bun, "sqlboiler": &b.SQLBoiler, "jet": &b.Jet,
		}
	}
	initial, def := *b, map[string]any{}
	for name, on := range fields(b) {
		def[name] = *on
	}
	return parsedOption("sql-builders", MapType, def, b, func(v any) (uqconfig.SQLBuildersConfig, error) {
		set := initial
		m, err := mapOpt(v)
		if err != nil {
			return set, err
		}
		for name, on := range m {
			p, ok := fields(&set)[name]
			if !ok {
				return set, fmt.Errorf("unknown builder %q", name)
			}
			if *p, err = boolOpt(on); err != nil {
				return set, fmt.Errorf("%s: %w", name, err)
			}
		}
		return set, nil
	})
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
				return nil, fmt.Errorf("custom rule %q: %w", k, err)
			}
		}
		rules = append(rules, r)
	}
	return rules, nil
}
