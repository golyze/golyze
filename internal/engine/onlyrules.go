package engine

import (
	"path/filepath"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// within is Options.Within for a run with these build tags, with which go lists
// the directories of the patterns.
func (o Options) within(tags []string) *Targets {
	if o.Within == nil {
		return nil
	}
	w := *o.Within
	w.Tags, w.dirs = tags, nil
	return &w
}

// ruleLevels returns, for each of Options.Rules, the highest level that it has
// in the files that the run reports on. A rule has no entry when there is no
// such file.
func ruleLevels(o Options, t *targets, s *scope, roots []*load.Package, tags []string) (map[string]config.Level, error) {
	within := o.within(tags)
	out := map[string]config.Level{}
	for _, p := range roots {
		c, files := s.files[p], p.Sources
		for _, id := range o.Rules {
			chk, err := s.find(c, id)
			if err != nil {
				chk = nil // the caller tells an unknown ID from a rule that is off
			}
			names := files
			if chk != nil && chk.GoMod && !t.partial[p] && p.Module != nil && p.Module.Main && p.Module.Dir != "" {
				names = append([]string{filepath.Join(p.Module.Dir, "go.mod")}, files...)
			}
			for _, name := range names {
				c := s.of(name, p) // go.mod can have another one
				if c.Ignored(name) || t.partial[p] && !t.isNamed(name) {
					continue
				}
				if within != nil {
					ok, err := within.CoversFile(name)
					if err != nil {
						return nil, err
					}
					if !ok {
						continue
					}
				}
				level := c.LevelFor(id, name)
				if id == syntaxRule || id == typecheckRule || chk != nil && chk.AlwaysOn {
					level = config.Error
				}
				out[id] = max(out[id], level)
			}
		}
	}
	return out, nil
}
