package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/load"
)

// loadWholeRecord is baseline.Load for a command about the record itself, in dir. A file
// of the record that a sparse checkout leaves out is an error: read as none, the command
// would write a record without it.
func loadWholeRecord(dir, module string) (*baseline.Record, error) {
	if repo, err := changed.OpenForBase(module); err == nil { // or there is no git
		if err := recordCheckedOut(repo, dir, module); err != nil {
			return nil, err
		}
	}
	return baseline.Load(module)
}

// recordCheckedOut returns an error when the working tree leaves out a file of the record
// of a module. dir is where golyze runs.
func recordCheckedOut(repo *changed.Repo, dir, module string) error {
	files, top, err := repo.RecordLeftOut(module)
	if err != nil || len(files) == 0 {
		return err
	}
	git := escape.NewCommand("git")
	if at := relativeTo(dir)(repo.Root); at != "." {
		git = git.Flag("-C", at)
	}
	git = git.Words("sparse-checkout", "add").Paths(top)
	what := shownFrom(dir)(files[0])
	if n := len(files) - 1; n > 0 {
		what += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Errorf("git has %s, which the working tree leaves out, as in a sparse checkout, so the recorded findings are not known here: run %s", what, git)
}

// writeRecordLeftOut says so when the working tree leaves out the record that can have
// findings which the run reports or, with --new, calls not covered. It looks at the working
// tree first: to find the modules of thousands of findings took 3 of the 42ms of a run.
func (r *running) writeRecordLeftOut(w io.Writer) {
	if !changed.MayLeaveOut(r.dir) {
		return
	}
	var modules, dirs []string
	if r.cmp != nil {
		for _, l := range r.cmp.unrecorded {
			modules = append(modules, l.module)
		}
	} else {
		for _, is := range r.res.Issues {
			if is.Level != config.Shadow.String() && is.Linter != "typecheck" {
				// Place can be empty: a run without a record does not need it.
				dirs = append(dirs, filepath.Dir(is.Written().Filename))
			}
		}
	}
	slices.Sort(dirs)
	for _, dir := range slices.Compact(dirs) {
		modules = append(modules, load.ModuleRoot(dir))
	}
	slices.Sort(modules)
	modules = slices.Compact(modules)
	for _, module := range modules {
		if repo, err := changed.Open(module); err == nil {
			if err := recordCheckedOut(repo, r.dir, module); err != nil {
				printError(w, err)
			}
		}
	}
}
