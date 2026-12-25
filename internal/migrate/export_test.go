package migrate

import "github.com/golyze/golyze/internal/engine"

// Rewrite plans the comments for a golyze.yaml, of which enabled are the rules
// that are on in some file.
func Rewrite(yaml []byte, enabled map[string]bool, lint func(Lint) (*engine.Result, error)) (*Comments, error) {
	m, err := newMatcher(Exclusions{}, "")
	if err != nil {
		return nil, err
	}
	c := &checker{Matcher: m, before: map[place][]found{}, undo: map[claim]string{}}
	r, err := lint(Lint{YAML: yaml, HonorForeign: true})
	if err != nil {
		return nil, err
	}
	comments, _, err := c.rewriteComments(&Result{YAML: yaml, enabled: enabled}, r, lint)
	return comments, err
}

var UsePresets = usePresets

var LeftOut = leftOut

var KeptEmpty = keptEmpty
