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
	misspellReplacer = compileMisspell()
)

// compileMisspell compiles the word lists on the first use of the result.
func compileMisspell() func() (*misspell.Replacer, error) {
	return sync.OnceValues(func() (*misspell.Replacer, error) { return newMisspellReplacer(misspellOpts) })
}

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
		r, err := misspellReplacer()
		if err != nil {
			return nil, err
		}
		replace := r.Replace
		if strings.ToLower(misspellOpts.mode) == "restricted" {
			replace = r.ReplaceGo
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
	l.Declare = sameOptions(l, func() []Option {
		s := &misspellOpts
		return []Option{
			option("mode", &s.mode), option("locale", &s.locale), option("ignore-rules", &s.ignoreRules),
			parsedOption("extra-words", ListType, []any{}, &s.extraWords, listOpt),
		}
	})
	l.Apply = func() error {
		misspellReplacer = compileMisspell()
		return nil
	}
	return l
}
