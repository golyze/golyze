package upstream

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/golyze/golyze/internal/gone"
)

// ruleDefaults is the key of GolangciLint.Defaults for which rules are on.
const ruleDefaults = "rules"

// problems collects what is wrong, each a sentence that names the record or
// the file and says what to change.
type problems []string

func (p *problems) add(format string, args ...any) { *p = append(*p, fmt.Sprintf(format, args...)) }

// CheckLinters compares the records of the linters with the code.
func (r *Records) CheckLinters(code Code) []string {
	var p problems
	for _, name := range slices.Sorted(maps.Keys(code.Linters)) {
		if _, ok := r.Linters[name]; !ok {
			p.add("the linter %s has no record: add it under linters in %s, with %s",
				name, LintersFile, r.suggestion(code.Linters[name]))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Linters)) {
		c, ok := code.Linters[name]
		if !ok {
			p.add("%s: golyze has no linter %s: remove its record", LintersFile, name)
			continue
		}
		r.checkLinter(&p, name, c)
	}

	for _, m := range slices.Sorted(maps.Keys(r.Libraries)) {
		isCopy := slices.ContainsFunc(slices.Collect(maps.Values(r.Copies)), func(c Copy) bool { return c.Module.Module == m })
		if !isCopy && !slices.Contains(code.Modules, m) {
			p.add("%s: no linter uses the library %s: remove it", LintersFile, m)
		}
		if r.Libraries[m] == "" {
			p.add("%s: the library %s does not say what it is used for", LintersFile, m)
		}
	}
	referred := map[string]bool{}
	for _, l := range code.Linters {
		for _, m := range l.Modules {
			referred[m] = true
		}
	}
	for _, m := range code.Modules {
		if !referred[m] && r.Libraries[m] == "" {
			p.add("internal/linters imports %s, which no linter refers to: add it to libraries in %s, with what it is used for", m, LintersFile)
		}
	}
	recorded := r.modules()
	for _, name := range slices.Sorted(maps.Keys(r.Copies)) {
		if m := r.Copies[name].Module.Module; !recorded[m] && r.Libraries[m] == "" {
			p.add("%s: %s is a copy of %s, which %s does not name: add it to modules of the linter it belongs to, or to libraries", CopiesFile, name, m, LintersFile)
		}
	}
	return p
}

// modules are the modules that a linter's record names.
func (r *Records) modules() map[string]bool {
	out := map[string]bool{}
	for _, l := range r.Linters {
		for _, m := range l.Modules {
			out[m] = true
		}
	}
	return out
}

func (r *Records) suggestion(c LinterCode) string {
	var from []string
	for _, m := range c.Modules {
		if r.Libraries[m] == "" {
			from = append(from, m)
		}
	}
	if len(from) == 0 {
		return "its upstream in modules, the files it follows in golangci-lint, or own when it is golyze's own"
	}
	return "modules: [" + strings.Join(from, ", ") + "]"
}

func (r *Records) checkLinter(p *problems, name string, c LinterCode) {
	l := r.Linters[name]
	at := fmt.Sprintf("%s: linters.%s", LintersFile, name)
	switch follows := len(l.Modules) > 0 || len(l.GolangciLint.Files) > 0; {
	case !follows && l.Own == "":
		p.add("%s names no upstream: add %s", at, r.suggestion(c))
	case l.Own != "" && (follows || len(l.GolangciLint.Defaults) > 0 || len(l.GolangciLint.Fixed) > 0):
		p.add("%s has own and an upstream: remove own, or the upstream if the linter is golyze's own", at)
	}
	for _, m := range c.Modules {
		if r.Libraries[m] == "" && !slices.Contains(l.Modules, m) {
			p.add("%s does not name %s, which the linter uses: add it to modules, or to libraries when no rule or option of golyze comes from it", at, m)
		}
	}
	for _, m := range l.Modules {
		if !slices.Contains(c.Modules, m) {
			p.add("%s names %s, which the linter does not use: remove it from modules", at, m)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(l.GolangciLint.Defaults)) {
		if key != ruleDefaults && !slices.Contains(c.Options, key) && !slices.Contains(c.Flags, key) {
			p.add("%s: the linter has no option or flag %s: remove it from defaults", at, key)
		}
		if l.GolangciLint.Defaults[key] == "" {
			p.add("%s: the default of %s does not say what it is and what the linter has", at, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(l.GolangciLint.Fixed)) {
		if l.GolangciLint.Fixed[key] == "" {
			p.add("%s: fixed.%s does not say what golangci-lint sets and what the linter has", at, key)
		}
	}
	for _, flag := range c.Changed {
		if l.GolangciLint.Defaults[flag] == "" && l.GolangciLint.Fixed[flag] == "" {
			p.add("%s: golyze sets the linter's flag %s to another default: add it to golangci-lint.defaults, or to fixed when golangci-lint has no option for it, with both values", at, flag)
		}
	}
}

// CheckMissingLinters compares the linters of golangci-lint, without its
// formatters, with those of golyze. The one other exception is a linter that
// golyze removed and internal/gone says what to use instead of, such as
// nolintlint. An exception in linters.yaml does not excuse a linter.
func (r *Records) CheckMissingLinters(g *Golangci, code Code) []string {
	var p problems
	for _, name := range slices.Sorted(maps.Keys(g.Linters)) {
		if _, has := code.Linters[name]; !has && gone.All.Linters[name].Instead == "" {
			p.add("golyze has no linter %s of golangci-lint %s: add it (only formatters, and a linter that internal/gone records as removed with what to use instead, may be missing)", name, g.src.Version)
		}
	}
	return p
}

// CheckGolangciLint compares the records with golangci-lint's code at the
// recorded version. pinned is the commit that bench/corpus.json compares
// golyze with.
func (r *Records) CheckGolangciLint(src Source, pinned string) []string {
	var p problems
	commit := src.Origin.Hash
	if commit == "" {
		commit, _ = module.PseudoVersionRev(src.Version)
	}
	if commit == "" || !strings.HasPrefix(pinned, commit) {
		p.add("%s: golangci-lint is recorded at %s, commit %q, and bench/corpus.json pins %s: record the version of the pinned commit, which `go list -m %s@%s` prints",
			LintersFile, src.Version, commit, pinned, src.Path, pinned)
	}
	checkFiles := func(at string, files []string) {
		for _, f := range files {
			if info, err := os.Stat(filepath.Join(src.Dir, filepath.FromSlash(f))); err != nil || !info.Mode().IsRegular() {
				p.add("%s: %s: golangci-lint %s has no file %s: correct the path or remove it", LintersFile, at, src.Version, f)
			}
		}
	}
	shared := slices.Sorted(maps.Keys(r.GolangciFiles))
	checkFiles("golangci-lint.files", shared)
	for _, f := range shared {
		if r.GolangciFiles[f] == "" {
			p.add("%s: golangci-lint.files does not say what golyze has of %s", LintersFile, f)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Linters)) {
		checkFiles("linters."+name, r.Linters[name].GolangciLint.Files)
	}
	return p
}

// Modules lists what CheckCopies, CheckGolangciLint and CheckGolangciItems need
// of Fetch.
func (r *Records) Modules() []Module {
	set := map[Module]bool{r.GolangciLint: true}
	for _, e := range r.GolangciExceptions {
		if semver.IsValid(e.Version) { // CheckGolangciItems says so otherwise
			set[Module{r.GolangciLint.Module, e.Version}] = true
		}
	}
	for _, c := range r.Copies {
		set[c.Module] = true
	}
	return slices.SortedFunc(maps.Keys(set), func(a, b Module) int {
		return strings.Compare(a.Module+a.Version, b.Module+b.Version)
	})
}

// CheckGoMod compares the versions in go.mod with the copies that replace
// modules.
func (r *Records) CheckGoMod(root string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}
	required := map[string]string{}
	for _, req := range mod.Require {
		required[req.Mod.Path] = req.Mod.Version
	}
	var p problems
	for _, rep := range mod.Replace {
		from := rep.Old.Path
		name, ok := strings.CutPrefix(path.Clean(rep.New.Path), CopiesDir+"/")
		c, recorded := r.Copies[name]
		switch {
		case !ok:
			p.add("go.mod replaces %s with %s, which is not a copy in %s: no record says what golyze uses", from, rep.New.Path, CopiesDir)
		case !recorded:
			p.add("go.mod replaces %s with %s, which has no record: add %s under copies in %s", from, rep.New.Path, name, CopiesFile)
		case c.Module.Module != from:
			p.add("go.mod replaces %s with %s, which %s records as a copy of %s", from, rep.New.Path, CopiesFile, c.Module.Module)
		case c.Version != required[from]:
			p.add("go.mod requires %s %s, and %s is a copy of %s: update the copy and its record in %s, or set go.mod back. The number in go.mod alone changes nothing",
				from, required[from], path.Join(CopiesDir, name), c.Version, CopiesFile)
		}
	}
	return p, nil
}

// CheckCopies compares the records of the copies with the files in CopiesDir
// and with the upstream code.
func (r *Records) CheckCopies(root string, sources map[Module]Source) ([]string, error) {
	var p problems
	entries, err := os.ReadDir(filepath.Join(root, CopiesDir))
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() {
			p.add("%s/%s belongs to no copy: move it to the directory of one", CopiesDir, name)
			continue
		}
		present[name] = true
		c, ok := r.Copies[name]
		if !ok {
			p.add("%s/%s has no record: add %s under copies in %s, with module, version, and the files that golyze changed or added", CopiesDir, name, name, CopiesFile)
			continue
		}
		if err := checkCopy(&p, root, name, c, sources[c.Module]); err != nil {
			return nil, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Copies)) {
		if !present[name] {
			p.add("%s: %s/%s does not exist: remove the record %s", CopiesFile, CopiesDir, name, name)
		}
	}
	return p, nil
}

func checkCopy(p *problems, root, name string, c Copy, src Source) error {
	at := fmt.Sprintf("%s: copies.%s", CopiesFile, name)
	if src.Dir == "" {
		return fmt.Errorf("%s: %s %s was not fetched", at, c.Module.Module, c.Version)
	}
	if c.Reviewed != nil {
		if semver.Compare(c.Reviewed.Version, c.Version) <= 0 {
			p.add("%s: reviewed.version %q is not after the copied version %s: remove reviewed", at, c.Reviewed.Version, c.Version)
		}
		if c.Reviewed.Reason == "" {
			p.add("%s: reviewed has no reason: say why the changes up to %s do not matter", at, c.Reviewed.Version)
		}
	}

	for _, id := range slices.Sorted(maps.Keys(c.Vulnerabilities)) {
		if c.Vulnerabilities[id] == "" {
			p.add("%s: vulnerabilities.%s has no reason: say why it does not matter for the copy", at, id)
		}
	}

	dir := filepath.Join(root, CopiesDir, name)
	files, err := filesIn(dir)
	if err != nil {
		return err
	}
	for _, f := range slices.Sorted(maps.Keys(files)) {
		if err := checkFile(p, at, dir, f, c, src); err != nil {
			return err
		}
	}
	for _, listed := range []struct {
		field string
		files []string
	}{
		{"files", slices.Sorted(maps.Keys(c.Files))},
		{"own", slices.Sorted(maps.Keys(c.Own))},
	} {
		for _, f := range listed.files {
			if !files[f] {
				p.add("%s: %s/%s/%s does not exist: remove it from %s", at, CopiesDir, name, f, listed.field)
			}
		}
	}
	for _, f := range slices.Sorted(maps.Keys(c.Outside)) {
		file := c.Outside[f]
		switch _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); {
		case errors.Is(err, fs.ErrNotExist):
			p.add("%s: %s does not exist: remove it from outside", at, f)
			continue
		case err != nil:
			return err
		}
		if strings.HasPrefix(f, CopiesDir+"/") {
			p.add("%s: %s is in %s: move it from outside to files of its copy", at, f, CopiesDir)
		}
		if len(file.From) == 0 || file.Change == "" {
			p.add("%s: outside.%s does not say which upstream files it holds something of (from) and what (change)", at, f)
		}
		for _, from := range file.From {
			switch _, err := os.Stat(filepath.Join(src.Dir, filepath.FromSlash(from))); {
			case errors.Is(err, fs.ErrNotExist):
				p.add("%s: outside.%s: %s %s has no file %s: correct from", at, f, src.Path, src.Version, from)
			case err != nil:
				return err
			}
		}
	}
	return nil
}

// filesIn returns the files under dir, by their path from it.
func filesIn(dir string) (map[string]bool, error) {
	files := map[string]bool{}
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = true
		return nil
	})
	return files, err
}

// sameFile reports whether two files have the same content. One that does not
// exist counts as empty.
func sameFile(a, b string) (bool, error) {
	var data [2][]byte
	for i, name := range []string{a, b} {
		var err error
		if data[i], err = os.ReadFile(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return bytes.Equal(data[0], data[1]), nil
}

func checkFile(p *problems, at, dir, name string, c Copy, src Source) error {
	file, listed := c.Files[name]
	if why, own := c.Own[name]; own {
		if listed {
			p.add("%s: %s is both in files and in own", at, name)
		}
		if why == "" {
			p.add("%s: own.%s does not say what the file is", at, name)
		}
		return nil
	}
	version := src.Path + " " + src.Version
	record := fmt.Sprintf("copies.%s of %s", filepath.Base(dir), CopiesFile)
	here := path.Join(CopiesDir, filepath.Base(dir), name)
	if listed && file.Change == "" && (len(file.From) == 0 || slices.Equal(file.From, []string{name})) {
		p.add("%s: files.%s says nothing: add what golyze changed (change) or the path upstream (from), or remove it", at, name)
	}

	copied, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return err
	}
	identical := false
	from := c.Upstream(name)
	for _, f := range from {
		original, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(f)))
		switch {
		case errors.Is(err, fs.ErrNotExist) && len(file.From) == 0:
			p.add("%s is not in %s: add %s to files in %s, with the upstream files it comes from (from) and what golyze changed (change), or to own when golyze wrote it", here, version, name, record)
			return nil
		case errors.Is(err, fs.ErrNotExist):
			p.add("%s: files.%s: %s has no file %s: correct from", at, name, version, f)
			return nil
		case err != nil:
			return err
		}
		identical = len(from) == 1 && bytes.Equal(copied, original)
	}
	switch {
	case file.Change == "" && !identical:
		p.add("%s differs from %s of %s: add %s to files in %s, with what golyze changed (change), or restore the upstream file", here, strings.Join(from, ", "), version, name, record)
	case file.Change != "" && identical:
		p.add("%s is identical to %s of %s: remove its change from files in %s", here, strings.Join(from, ", "), version, record)
	}
	return nil
}
