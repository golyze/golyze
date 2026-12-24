package engine

import (
	"errors"
	"fmt"

	"github.com/golyze/golyze/internal/pattern"
)

// checkNames fails on a name in an enabled pattern rule, or in its options in
// golyze.yaml, that is a mistyping of one in the standard library.
func (s *scope) checkNames() error {
	var errs []error
	for _, chk := range s.checks {
		r := s.local.patterns[chk]
		if r == nil || len(r.Where) == 0 {
			continue
		}
		judge := func(place, name string) {
			if wrong := pattern.Mistyped(name); wrong != "" {
				errs = append(errs, fmt.Errorf("%s: %s: object %q matches nothing: %s", place, chk.ID(), name, wrong))
			}
		}
		for _, n := range r.Names() {
			judge(fmt.Sprintf("%s:%d", r.File, n.Line), n.Name)
		}
		entries, _ := s.entries(s.configs, chk)
		for _, e := range entries {
			for _, option := range r.ObjectOptions() {
				value, _ := r.Options[option].Convert(e.Options[option])
				names, _ := value.([]string)
				for _, name := range names {
					judge(e.place(), name)
				}
			}
		}
	}
	return errors.Join(errs...)
}
