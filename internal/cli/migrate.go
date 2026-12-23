package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
	"github.com/golyze/golyze/internal/report"
)

var migrateCommand = command{
	name:  "migrate golangci-lint",
	usage: "golyze migrate golangci-lint [--dry-run] [-config .golangci.yml] [-o golyze.yaml]",
	setup: setupMigrate,
}

// setupMigrate is `golyze migrate golangci-lint`: it writes golyze.yaml
// (stdout with -o -) and prints what it did not convert as it was. With
// --dry-run it writes nothing, and prints and exits as `golyze run` would with
// that golyze.yaml.
func setupMigrate(fs *flag.FlagSet) runFunc {
	in := fs.String("config", "", "golangci-lint configuration to read; the default is .golangci.yml or .golangci.yaml")
	out := fs.String("o", "golyze.yaml", "file to write, which must not exist; - for stdout")
	dryRun := fs.Bool("dry-run", false, "write nothing, and report what golyze finds with the converted configuration")
	maxDiag := fs.Int("max-diagnostics", 20, "with --dry-run, cap for the findings listed when a coding agent runs golyze (0: no cap)")
	return func(inv invocation) int {
		dir, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(inv.stderr, "golyze:", err)
			return 3
		}
		if *out != "-" && !*dryRun {
			// create checks again; this is before the work.
			if _, err := os.Lstat(*out); err == nil {
				fmt.Fprintln(inv.stderr, "golyze:", existsError(*out))
				return 2
			}
		}
		res, err := convert(dir, *in, *out)
		if err != nil {
			fmt.Fprintln(inv.stderr, "golyze:", err)
			return 2
		}
		r := migrationReport{Checked: res, rel: relativeTo(dir)}
		if *dryRun {
			r.write(inv.stdout, func() {
				if agentDetected() {
					report.WriteAgent(inv.stdout, res.Other, r.rel, *maxDiag)
				} else {
					report.WriteText(inv.stdout, res.Other, r.rel)
				}
			})
			fmt.Fprintln(inv.stdout, "Nothing was written.")
			return r.exitCode(inv.stderr)
		}
		if *out == "-" {
			_, err = inv.stdout.Write(res.YAML)
		} else {
			err = create(*out, res.YAML)
		}
		if err != nil {
			fmt.Fprintln(inv.stderr, "golyze:", err)
			return 2
		}
		r.write(inv.stderr, nil)
		if *out != "-" {
			fmt.Fprintf(inv.stderr, "Wrote %s.\n", *out)
		}
		// The findings are no failure of the conversion; code that could not be
		// linted leaves it unconfirmed.
		if r.exitCode(inv.stderr) > 1 {
			return 3
		}
		return 0
	}
}

func convert(dir, in, out string) (*migrate.Checked, error) {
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
		out = "golyze.yaml"
	}
	if out, err = filepath.Abs(out); err != nil {
		return nil, err
	}
	cfgDir, err := filepath.Abs(filepath.Dir(in))
	if err != nil {
		return nil, err
	}
	return migrate.Check(g, migrate.Options{ConfigDir: cfgDir, OutDir: filepath.Dir(out)}, func(yaml []byte, disregard ...string) (*engine.Result, error) {
		cfg, err := config.Parse(out, yaml, engine.Presets)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		return engine.Run(engine.Options{Dir: dir, Config: cfg, CacheDir: cache.DefaultDir(), Disregard: disregard})
	})
}

func existsError(path string) error {
	return fmt.Errorf("%s already exists and was left as it is; write to another file with -o, or write nothing with --dry-run", path)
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
	return errors.Join(err, f.Close())
}
