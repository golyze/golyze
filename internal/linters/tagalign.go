package linters

import (
	"github.com/4meepo/tagalign"
	"golang.org/x/tools/go/analysis"
)

func init() { register(tagalignLinter()) }

type tagalignSettings struct {
	align, sort, strict bool
	order               []string
}

func (s tagalignSettings) analyzer() *analysis.Analyzer {
	options := []tagalign.Option{tagalign.WithAlign(s.align)}
	if s.sort || len(s.order) > 0 {
		options = append(options, tagalign.WithSort(s.order...))
	}
	// Strict style applies only when align and sort are both on.
	if s.strict && s.align && s.sort {
		options = append(options, tagalign.WithStrictStyle())
	}
	return tagalign.NewAnalyzer(options...)
}

func tagalignLinter() *Linter {
	cfg := tagalignSettings{align: true, sort: true}
	d := newDelegate("tagalign", nil, func() (*analysis.Analyzer, error) { return cfg.analyzer(), nil })
	l := &Linter{Name: "tagalign"}
	l.Checks = []*Check{{Name: "tag-alignment", Analyzer: d.Analyzer, Default: true, Doc: "Report struct tags that are not aligned or sorted."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("align", &cfg.align), option("sort", &cfg.sort),
			option("order", &cfg.order), option("strict", &cfg.strict),
		}
	})
	l.Apply = d.rebuild
	return l
}
