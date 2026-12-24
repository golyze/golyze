package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
	"github.com/golyze/golyze/internal/report"
)

var migrateCommand = command{
	name:  "migrate golangci-lint",
	usage: "golyze migrate golangci-lint [--dry-run] [--config .golangci.yml] [--output golyze.yaml]",
	setup: setupMigrate,
}

// setupMigrate is `golyze migrate golangci-lint`: it writes golyze.yaml,
// rewrites the suppression comments of golangci-lint and its linters, prints
// what it did not convert as it was, and records the findings that remain in
// the baseline. A file that golyze run does not read is all it writes, and
// --output - prints it. With --dry-run it writes nothing, and exits as
// `golyze run` would without that baseline.
func setupMigrate(fs *flag.FlagSet) runFunc {
	in := fs.String("config", "", "golangci-lint configuration to read; the default is .golangci.yml or .golangci.yaml")
	out := new(string)
	fs.StringVar(out, "output", config.FileName, "file to write, which must not exist; - for stdout. Unless golyze run reads it as the golyze.yaml here, nothing else is written")
	fs.StringVar(out, "o", config.FileName, "short for --output")
	dryRun := fs.Bool("dry-run", false, "write nothing, and report what golyze finds with the converted configuration")
	maxDiag := fs.Int("max-diagnostics", 20, "cap for the findings listed when a coding agent runs golyze (0: no cap)")
	return func(inv invocation) int {
		dir, err := os.Getwd()
		if err != nil {
			printError(inv.stderr, err)
			return 2
		}
		if *out != "-" && !*dryRun {
			// create checks again; this is before the work.
			if _, err := os.Lstat(*out); err == nil {
				printError(inv.stderr, existsError(*out))
				return 2
			}
		}
		stdout := *out == "-"
		// What golyze run does not read must not change what it reports.
		path, records := *out, false
		if !stdout {
			path, records = outputFile(dir, *out)
		}
		converted := path
		if records {
			// The file system can take another spelling for golyze.yaml.
			converted = filepath.Join(filepath.Dir(path), config.FileName)
		}
		res, err := convert(dir, *in, converted, !records)
		if err != nil {
			printError(inv.stderr, err)
			return 2
		}
		r := migrationReport{Checked: res, rel: relativeTo(dir), dryRun: *dryRun, records: records}
		if !records && !stdout {
			r.unread = r.rel(path)
			// It would apply to the code there in the migration too.
			r.inTheWay = !*dryRun && isConfigFile(path) && inTree(dir, path)
		}
		if res.Lint != nil {
			if r.covered, err = coveredModules(res.Lint.ModuleDirs); err != nil {
				fmt.Fprintf(inv.stderr, "golyze: %s; nothing was written\n", printableLines(err.Error(), "  "))
				return 2
			}
		}
		listOther := func(w io.Writer) func() {
			if !*dryRun && stdout {
				return nil // golyze run will list them
			}
			return func() {
				other := slices.Clone(res.Other)
				for i := range other {
					other[i].Pos = r.pos(other[i].Pos)
				}
				if agentDetected() {
					report.WriteAgent(w, other, r.rel, *maxDiag)
				} else {
					report.WriteText(w, other, r.rel)
				}
			}
		}
		if *dryRun {
			r.write(inv.stdout, listOther(inv.stdout))
			r.writeUnread(inv.stdout, dir, *in)
			fmt.Fprintln(inv.stdout, "Nothing was written.")
			return r.exitCode(inv.stderr)
		}
		var written []string
		if r.records && res.Lint != nil {
			if err := canRecord(res.Lint.ModuleDirs); err != nil {
				fmt.Fprintf(inv.stderr, "golyze: %s; nothing was written\n", printableLines(err.Error(), "  "))
				return 2
			}
		}
		if stdout {
			_, err = inv.stdout.Write(res.YAML)
		} else {
			written, err = writeMigration(path, res)
		}
		if err != nil {
			printError(inv.stderr, err)
			for _, path := range written {
				fmt.Fprintf(inv.stderr, "Wrote %s.\n", r.rel(path))
			}
			return 2
		}
		r.write(inv.stderr, listOther(inv.stderr))
		for _, path := range written {
			fmt.Fprintf(inv.stderr, "Wrote %s.\n", r.rel(path))
		}
		r.writeUnread(inv.stderr, dir, *in)
		// The findings are no failure of the conversion; code that could not be
		// linted leaves it unconfirmed.
		if r.exitCode(inv.stderr) == 2 {
			return 2
		}
		if r.records {
			if err := recordMigrated(dir, inv.stderr); err != nil {
				printError(inv.stderr, err)
				return 2
			}
		}
		return 0
	}
}

// writeMigration writes golyze.yaml and then the Go files, and returns the paths
// of those it wrote. It writes nothing when golyze.yaml exists or a Go file
// cannot be written or has changed since it was read; the paths it returns with
// an error are those of files that it could not put back.
//
// An interrupt does not stop it halfway, which would leave some files rewritten.
func writeMigration(out string, res *migrate.Checked) ([]string, error) {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	staged := &migrate.Staged{}
	if res.Comments != nil {
		var err error
		if staged, err = res.Comments.Stage(); err != nil {
			return nil, fmt.Errorf("%w; nothing was written", err)
		}
	}
	if err := create(out, res.YAML); err != nil {
		staged.Discard()
		return nil, err
	}
	files, err := staged.Commit()
	if err != nil && len(files) == 0 && os.Remove(out) == nil {
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	return append([]string{out}, files...), err
}

// outputFile is where --output puts the file, and whether golyze run takes it
// for the golyze.yaml of the files in dir: it is in dir, or above with none
// between. One below dir is read for some packages only, so it does not count.
// The file system decides: filepath.Dir would fold `link/..` as text.
func outputFile(dir, out string) (path string, read bool) {
	parent, name := filepath.Split(out)
	if !filepath.IsAbs(parent) {
		parent = dir + string(filepath.Separator) + parent
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return out, false // writing it fails
	}
	target, err := os.Stat(parent)
	if err != nil {
		return out, false
	}
	shadowed := false
	for at := dir; ; at = filepath.Dir(at) {
		if info, err := os.Stat(at); err == nil && os.SameFile(info, target) {
			// Spelled as dir is, which the paths of the packages follow.
			path = filepath.Join(at, name)
			return path, isConfigFile(path) && !shadowed
		}
		shadowed = shadowed || config.Exists(filepath.Join(at, config.FileName))
		if filepath.Dir(at) == at {
			return filepath.Join(parent, name), false
		}
	}
}

// isConfigFile reports whether golyze takes the file at path for the
// golyze.yaml of its directory.
func isConfigFile(path string) bool {
	name := filepath.Base(path)
	return name == config.FileName || strings.EqualFold(name, config.FileName) && foldsCase(filepath.Dir(path))
}

// inTree reports whether the file at path is in dir or below it, however the
// two are spelled.
func inTree(dir, path string) bool {
	top, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for at := filepath.Dir(path); ; at = filepath.Dir(at) {
		if info, err := os.Stat(at); err == nil && os.SameFile(info, top) {
			return true
		}
		if filepath.Dir(at) == at {
			return false
		}
	}
}

// foldsCase reports whether the file system takes names in dir that differ in
// case for one. It asks about a name that is there, so that a dry run writes
// nothing, and about one further up when dir has none with a letter.
func foldsCase(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		other := strings.ToUpper(e.Name())
		if other == e.Name() {
			other = strings.ToLower(e.Name())
		}
		if other == e.Name() {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		same, err := os.Lstat(filepath.Join(dir, other))
		return err == nil && os.SameFile(info, same)
	}
	parent := filepath.Dir(dir)
	return parent != dir && foldsCase(parent)
}

func convert(dir, in, out string, keep bool) (*migrate.Checked, error) {
	if in == "" {
		var err error
		if in, err = migrate.Find("."); err != nil {
			return nil, err
		}
	}
	g, err := migrate.Read(in)
	if err != nil {
		return nil, err
	}
	if out == "-" {
		out = config.FileName
	}
	if out, err = filepath.Abs(out); err != nil {
		return nil, err
	}
	cfgDir, err := filepath.Abs(filepath.Dir(in))
	if err != nil {
		return nil, err
	}
	lintDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return migrate.Check(g, migrate.Options{ConfigDir: cfgDir, OutDir: filepath.Dir(out), Renamed: filepath.Base(out) != config.FileName, LintDir: lintDir, KeepComments: keep}, func(l migrate.Lint) (*engine.Result, error) {
		cfg, err := config.Parse(out, l.YAML, engine.Presets)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		return engine.Run(engine.Options{Dir: dir, Config: cfg, CacheDir: cache.DefaultDir(), HonorForeign: l.HonorForeign, Overlay: l.Overlay})
	})
}

func existsError(path string) error {
	return fmt.Errorf("%s already exists and was left as it is; write to another file with --output, or write nothing with --dry-run", path)
}

// create writes a file that must not exist.
func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return existsError(path)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
