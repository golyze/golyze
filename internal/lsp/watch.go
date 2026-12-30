package lsp

import (
	"cmp"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// An editor watches `**` below its workspace folders, and reports a directory
// that is renamed or deleted as one event for it. So narrowing by name is left to
// the server.
const everything = "**"

// watcher asks for the changes below base that pattern matches.
type watcher struct{ base, pattern string }

// reads is what a check of a module reads, as far as that tells what a change on
// disk concerns.
type reads struct {
	// files are the configuration files, go.mod and go.work, and a Go or assembly
	// file of each package directory, also of the other modules that go takes
	// from directories, by paths without symbolic links.
	files []string
	// watchers cover them. Those outside of the workspace folders are asked for,
	// since the client watches nothing else there.
	watchers []watcher
}

// readsOf returns what a check of the module in dir reads.
func readsOf(dir string) reads {
	var r reads
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return r
	}
	configs, _ := configurations(dir)
	for file := range configs {
		r.files = append(r.files, file)
		beside := filepath.Dir(file)
		r.watchers = append(r.watchers, watcher{beside, "*"})
		if records := filepath.Join(beside, recordDir); isDir(records) {
			r.watchers = append(r.watchers, watcher{records, everything})
		}
	}
	if work := load.WorkFile(root); work != "" {
		work = pathname.Resolved(work)
		r.files = append(r.files, work)
		r.watchers = append(r.watchers, watcher{filepath.Dir(work), "*"})
	}
	modules, replaced := modulesFor(root)
	modules = slices.AppendSeq(append(modules, root), maps.Values(replaced))
	slices.Sort(modules)
	modules = slices.Compact(modules)
	for _, module := range modules {
		// Also of a module that is not trusted: the walk reads its go.mod, where a
		// link to a device or a pipe would never end.
		if _, err := readFile(filepath.Join(module, "go.mod")); err != nil {
			r.watchers = append(r.watchers, watcher{module, everything})
			continue
		}
		r.watchers = append(r.watchers, watcher{module, everything})
		r.files = append(r.files, filepath.Join(module, "go.mod"))
		last := ""
		_ = load.WalkListed(module, module, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && isCode(path) && filepath.Dir(path) != last {
				last = filepath.Dir(path)
				r.files = append(r.files, path)
			}
			return nil
		})
	}
	return r
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// watch asks the client to report changes on disk in the workspace.
func (s *server) watch() {
	if s.watches {
		s.register("watch", []any{map[string]any{"globPattern": everything}})
	}
}

// watchOutside asks for the changes that the watchers cover outside of the
// workspace folders, together with those of earlier checks: what a check read can
// be read again, such as a .golyze.yaml that was deleted.
func (s *server) watchOutside(watchers []watcher) {
	if !s.watches || !s.relative {
		return
	}
	for _, w := range watchers {
		if !slices.ContainsFunc(s.folders, func(folder string) bool { return pathname.Within(folder, w.base) }) {
			s.outside[w] = true
		}
	}
	// A client can fail on what is not there, so that is asked for once it is.
	var there []watcher
	for w := range s.outside {
		if isDir(w.base) {
			there = append(there, w)
		}
	}
	slices.SortFunc(there, func(a, b watcher) int {
		return cmp.Or(strings.Compare(a.base, b.base), strings.Compare(a.pattern, b.pattern))
	})
	if slices.Equal(there, s.registered) {
		return
	}
	if len(s.registered) > 0 {
		s.write(map[string]any{"id": "unwatch" + strconv.Itoa(s.registrations), "method": "client/unregisterCapability", "params": map[string]any{
			// The protocol spells it so.
			"unregisterations": []any{map[string]any{"id": "outside" + strconv.Itoa(s.registrations), "method": "workspace/didChangeWatchedFiles"}},
		}})
	}
	s.registered = there
	if len(there) == 0 {
		return
	}
	var options []any
	for _, w := range there {
		options = append(options, map[string]any{"globPattern": map[string]any{"baseUri": uriOf(w.base), "pattern": w.pattern}})
	}
	s.registrations++
	s.register("outside"+strconv.Itoa(s.registrations), options)
}

func (s *server) register(id string, watchers []any) {
	s.write(map[string]any{"id": id, "method": "client/registerCapability", "params": map[string]any{
		"registrations": []any{map[string]any{
			"id": id, "method": "workspace/didChangeWatchedFiles", "registerOptions": map[string]any{"watchers": watchers},
		}},
	}})
}

// matters reports whether a change of the file can change findings by its name
// alone. A file that extends names can have any name, of which the YAML ones
// count.
func matters(path string) bool {
	switch filepath.Base(path) {
	case "go.mod", "go.work", config.FileName, recordDir:
		return true
	}
	return isGo(path) || report.IsAssembly(path) || strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") ||
		strings.Contains(path, "/"+recordDir+"/")
}

// affected returns the files that an event about path stands for: the file, or
// those below a directory, which a change of the directory changes too.
func (s *server) affected(path string) []string {
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		var out []string
		if matters(path) {
			out = append(out, path)
		}
		// What was below a directory that is gone is known from the last checks.
		at := pathname.Resolved(path)
		for _, m := range s.modules {
			for _, file := range m.reads {
				if rel, ok := pathname.Below(at, file); ok && rel != "." {
					out = append(out, filepath.Join(path, rel))
				}
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	case info.IsDir():
		return filesBelow(path)
	case matters(path):
		return []string{path}
	}
	return nil
}

// filesBelow returns the files of a directory that matter, of its Go and assembly
// files one per directory, which stands for the others. It leaves out what go
// does, such as hidden directories, except .golyze.
func filesBelow(dir string) []string {
	skipped := func(name string) bool { return name != recordDir && load.SkippedDir(name) }
	root := load.ModuleRoot(filepath.Dir(dir))
	if rel, err := filepath.Rel(root, dir); root != "" && err == nil {
		for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
			if name != "." && skipped(name) {
				return nil
			}
		}
	}
	var out []string
	last := ""
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir():
			if path != dir && skipped(d.Name()) {
				return fs.SkipDir
			}
		case isCode(path):
			if filepath.Dir(path) != last {
				last = filepath.Dir(path)
				out = append(out, path)
			}
		case matters(path):
			out = append(out, path)
		}
		return nil
	})
	return out
}
