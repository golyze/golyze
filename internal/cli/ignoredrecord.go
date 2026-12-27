package cli

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/escape"
)

// writeIgnoredRecord names the files of the records, by module, that git leaves
// out of a commit. Each module is asked in its own repository, since git refuses
// a path in another one, such as a submodule. dir is where golyze runs.
func writeIgnoredRecord(w io.Writer, dir string, written map[string][]string) {
	// git names the .gitignore without the links on the way there, so the other
	// paths are named without them too.
	resolved := func(p string) string {
		if real, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(real, filepath.Base(p))
		}
		return p
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	from := relativeTo(dir)
	rel := func(p string) string { return escape.Text(from(resolved(p))) }
	for _, module := range slices.Sorted(maps.Keys(written)) {
		repo, err := changed.Open(module)
		if err != nil {
			continue // not in git
		}
		ignored, err := repo.Ignored(written[module])
		if err != nil {
			continue
		}
		var patterns []changed.Ignored // without paths, in the order found
		files := map[changed.Ignored][]string{}
		for _, i := range ignored {
			p := changed.Ignored{Source: i.Source, Pattern: i.Pattern, Line: i.Line}
			if files[p] == nil {
				patterns = append(patterns, p)
			}
			files[p] = append(files[p], rel(i.Path))
		}
		for _, p := range patterns {
			by := fmt.Sprintf("by the pattern %s in %s:%d", escape.Text(p.Pattern), rel(p.Source), p.Line)
			const then = "golyze run reports the recorded findings on other machines, such as in CI."
			if names := files[p]; len(names) == 1 {
				fmt.Fprintf(w, "git ignores %s, %s, so it will not be committed. Without it, %s\n", names[0], by, then)
			} else {
				fmt.Fprintf(w, "git ignores these files of the record, %s, so they will not be committed. Without them, %s\n  %s\n", by, then, strings.Join(names, "\n  "))
			}
		}
	}
}
