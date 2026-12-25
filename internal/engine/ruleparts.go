package engine

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/pattern"
)

// RuleReader reads what the repository's own rules detect, each part of it once.
type RuleReader struct {
	// homes are the directories of the modules that have a Go rule, by its ID.
	homes  map[string][]string
	hashes map[string]string // by the file, or the directory, that they are of
}

// NewRuleReader returns one that takes every Go module that a configuration sees
// for the home of a Go rule.
func NewRuleReader() *RuleReader { return &RuleReader{hashes: map[string]string{}} }

// RuleReader returns one that knows the Go rules that the golyzes of the run have.
func (r *Result) RuleReader() *RuleReader { return readerFor(r.golyzes) }

func readerFor(others []golyzeWith) *RuleReader {
	out := NewRuleReader()
	out.homes = map[string][]string{}
	for _, g := range append([]golyzeWith{{Dirs: GoRuleModules, Rules: GoRuleNames(), Counts: GoRuleCounts}}, others...) {
		names := g.Rules
		for i, n := range g.Counts {
			if i >= len(g.Dirs) || n > len(names) {
				break
			}
			for _, name := range names[:n] {
				id := "local/" + name
				if !slices.Contains(out.homes[id], g.Dirs[i]) {
					out.homes[id] = append(out.homes[id], g.Dirs[i])
				}
			}
			names = names[n:]
		}
	}
	return out
}

// At returns a reader for another state of the repository, which has a directory
// of this one at another place.
func (rr *RuleReader) At(place func(dir string) string) *RuleReader {
	out := NewRuleReader()
	out.homes = map[string][]string{}
	for id, dirs := range rr.homes {
		for _, dir := range dirs {
			out.homes[id] = append(out.homes[id], place(dir))
		}
	}
	return out
}

func (rr *RuleReader) once(key string, hash func() string) string {
	h, ok := rr.hashes[key]
	if !ok {
		h = hash()
		rr.hashes[key] = h
	}
	return h
}

// patternRule returns the hash of a pattern rule, or "" without the file.
func (rr *RuleReader) patternRule(file string) string {
	return rr.once(file, func() string {
		f := detects.Read(file)
		if f.Info == nil {
			return ""
		}
		return detects.Pattern(f.Data)
	})
}

// goRules returns the hash of the Go rules in a directory, or "" without any.
func (rr *RuleReader) goRules(dir string) string {
	if len(goModules([]string{dir})) == 0 {
		return ""
	}
	return rr.once(dir, func() string {
		return detects.ReadGoModule(dir).Hash
	})
}

// goRules names the Go rules in a directory. They count as one, since golyze cannot
// tell which of them a function is for.
const goRules = "local/*.go"

// rulePart is a part of what a repository's own rule detects: the file of a pattern
// rule, the module that Go rules are in, or a premise that a configuration file gives
// a rule.
type rulePart struct {
	Hash string // see package detects
	// Rule is the ID of the rule.
	Rule string
	// Go: it is the module of the rule, and Guess: it is one of several modules, and
	// golyze does not know which of them has the rule.
	Go, Guess bool
	// Premise is the name of the configuration file with the premise.
	Premise string
	// File and Line are where it is written.
	File string
	Line int
}

// key names the part under a configuration, where the rule has this ID.
func (p rulePart) key(id string) string {
	if p.Go {
		return goRules
	}
	return p.Premise + ":" + id
}

// partsOf lists what the rules of the repository detect that a configuration has
// at warning or error, for some files at least. from is the directory that relative
// paths in it start at. Each Go rule repeats the part that they all share.
func (rr *RuleReader) partsOf(from string, c *config.Config) []rulePart {
	abs := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(from, path)
		}
		return path
	}
	var dirs []string
	for _, dir := range c.RuleDirs {
		dirs = append(dirs, abs(dir))
	}
	files := map[string]string{}
	for _, file := range pattern.Files(dirs) {
		files["local/"+strings.TrimSuffix(filepath.Base(file), ".yaml")] = file
	}
	mods := goModules(dirs)
	var out []rulePart
	for _, id := range requiredRules(c) {
		if file, ok := files[id]; ok {
			out = append(out, rulePart{Hash: rr.patternRule(file), Rule: id, File: file, Line: 1})
		} else {
			homes := slices.DeleteFunc(slices.Clone(mods), func(m string) bool { return !slices.Contains(rr.homes[id], m) })
			guess := len(homes) == 0
			if guess {
				homes = mods
			}
			for _, m := range homes {
				out = append(out, rulePart{Go: true, Hash: rr.goRules(m), Rule: id, File: filepath.Join(m, "go.mod"), Line: 1, Guess: guess})
			}
		}
		r := c.Rules[id]
		file := abs(r.Source)
		if r.Premise != nil {
			out = append(out, rulePart{
				Premise: filepath.Base(file), Hash: detects.Premise(r.Premise),
				Rule: id, File: file, Line: r.Line,
			})
		}
	}
	return out
}

// requiredRules lists the repository's own rules that a configuration has at warning
// or error somewhere.
func requiredRules(c *config.Config) []string {
	var out []string
	add := func(rules map[string]config.Rule) {
		for id, r := range rules {
			if r.Level >= config.Warning && strings.HasPrefix(id, "local/") {
				out = append(out, id)
			}
		}
	}
	add(c.Rules)
	for _, o := range c.Overrides {
		add(o.Rules)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// stampRecord notes what a record was read from. stamped tells of the directories
// that have a stamp already.
func (m *manifest) stampRecord(r *baseline.Record, stamped func(dir string) bool) {
	for _, d := range r.Dirs {
		m.RecordDirs = append(m.RecordDirs, newDirStamp(d.Path, d.Info))
	}
	for _, f := range r.Files {
		m.RecordFiles = append(m.RecordFiles, stampOf(f.Path, f.Info, f.Data))
	}
	for _, path := range r.Absent {
		// Its directory's stamp shows one that appears.
		if !stamped(filepath.Dir(path)) {
			m.RecordFiles = append(m.RecordFiles, fileStamp{Path: path, Size: noFile})
		}
	}
}

func stampOf(path string, info fs.FileInfo, data []byte) fileStamp {
	st := newFileStamp(path, info)
	st.Hash = contentHash(data)
	return st
}
