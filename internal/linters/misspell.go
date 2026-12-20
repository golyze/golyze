package linters

import (
	"fmt"
	"go/token"
	"strings"
	"sync"
	"unicode"

	"github.com/golangci/misspell"
	"golang.org/x/tools/go/analysis"
)

func init() { register(misspellLinter()) }

type misspellSettings struct {
	mode, locale string
	extraWords   []any
	ignoreRules  []string
}

var (
	misspellOpts     misspellSettings
	misspellReplacer *misspell.Replacer
	misspellOnce     sync.Once
	misspellErr      error
)

func newMisspellReplacer(s misspellSettings) (*misspell.Replacer, error) {
	r := &misspell.Replacer{Replacements: misspell.DictMain}
	switch strings.ToUpper(s.locale) {
	case "":
	case "US":
		r.AddRuleList(misspell.DictAmerican)
	case "UK", "GB":
		r.AddRuleList(misspell.DictBritish)
	default:
		return nil, fmt.Errorf("unknown locale: %q", s.locale)
	}
	var extra []string
	for _, w := range s.extraWords {
		m, err := mapOpt(w)
		if err != nil {
			return nil, fmt.Errorf("extra-words: %w", err)
		}
		typo, _ := m["typo"].(string)
		fix, _ := m["correction"].(string)
		if typo == "" || fix == "" {
			return nil, fmt.Errorf("typo (%q) and correction (%q) fields should not be empty", typo, fix)
		}
		for _, word := range []string{typo, fix} {
			if strings.ContainsFunc(word, func(r rune) bool { return !unicode.IsLetter(r) }) {
				return nil, fmt.Errorf("the word %q in extra-words should only contain letters", word)
			}
		}
		extra = append(extra, strings.ToLower(typo), strings.ToLower(fix))
	}
	if len(extra) > 0 {
		r.AddRuleList(extra)
	}
	if len(s.ignoreRules) != 0 {
		r.RemoveRule(s.ignoreRules)
	}
	r.Compile()
	return r, nil
}

var misspellAnalyzer = &analysis.Analyzer{
	Name: "misspell",
	Doc:  "Finds commonly misspelled English words",
	Run: func(pass *analysis.Pass) (any, error) {
		misspellOnce.Do(func() { misspellReplacer, misspellErr = newMisspellReplacer(misspellOpts) })
		if misspellErr != nil {
			return nil, misspellErr
		}
		replace := misspellReplacer.Replace
		if strings.ToLower(misspellOpts.mode) == "restricted" {
			replace = misspellReplacer.ReplaceGo
		}
		for _, file := range pass.Files {
			if _, ok := goSourceFile(pass, file); !ok {
				continue
			}
			// The unadjusted file, so cgo files are read as they are on disk.
			content, err := pass.ReadFile(pass.Fset.PositionFor(file.Pos(), false).Filename)
			if err != nil {
				return nil, fmt.Errorf("can't get file contents: %w", err)
			}
			f := pass.Fset.File(file.Pos())
			_, diffs := replace(string(content))
			for _, d := range diffs {
				start := f.LineStart(d.Line) + token.Pos(d.Column)
				pass.Report(analysis.Diagnostic{
					Pos:     start,
					End:     start + token.Pos(len(d.Original)),
					Message: fmt.Sprintf("%#q is a misspelling of %#q", d.Original, d.Corrected),
				})
			}
		}
		return nil, nil
	},
}

func misspellLinter() *Linter {
	l := &Linter{Name: "misspell"}
	l.Checks = []*Check{{Name: "misspelling", Analyzer: misspellAnalyzer, Default: true, Doc: "Find commonly misspelled English words."}}
	l.Configure = func(opts map[string]map[string]any) error {
		s := &misspellOpts
		rest := map[string]map[string]any{}
		for name, o := range opts {
			rest[name] = map[string]any{}
			for k, v := range o {
				if k != "extra-words" {
					rest[name][k] = v
					continue
				}
				list, ok := v.([]any)
				if !ok {
					return fmt.Errorf("misspell/%s: option %q: want a list", name, k)
				}
				s.extraWords = list
			}
		}
		err := textCheckOptions(l, rest, map[string]map[string]any{"misspelling": {
			"mode": &s.mode, "locale": &s.locale, "ignore-rules": &s.ignoreRules,
		}})
		misspellOnce = sync.Once{}
		return err
	}
	return l
}
