package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/migrate"
)

var migrateCommand = command{
	name:  "migrate golangci-lint",
	usage: "golyze migrate golangci-lint [-config .golangci.yml] [-o golyze.yaml]",
	setup: setupMigrate,
}

// setupMigrate is `golyze migrate golangci-lint`: it writes golyze.yaml
// (stdout with -o -) and prints what it did not convert as it was.
func setupMigrate(fs *flag.FlagSet) runFunc {
	in := fs.String("config", "", "golangci-lint configuration to read; the default is .golangci.yml or .golangci.yaml")
	out := fs.String("o", "golyze.yaml", "file to write, which must not exist; - for stdout")
	return func(inv invocation) int {
		res, err := convert(*in, *out)
		if err == nil {
			if *out == "-" {
				_, err = inv.stdout.Write(res.YAML)
			} else {
				err = create(*out, res.YAML)
			}
		}
		if err != nil {
			fmt.Fprintln(inv.stderr, "golyze:", err)
			return 2
		}
		for _, line := range res.Report {
			fmt.Fprintln(inv.stderr, "golyze: not converted:", line)
		}
		for _, line := range res.Check {
			fmt.Fprintln(inv.stderr, "golyze: converted, please check:", line)
		}
		return 0
	}
}

func convert(in, out string) (*migrate.Result, error) {
	if out != "-" {
		// create checks again; this is before the work.
		if _, err := os.Lstat(out); err == nil {
			return nil, existsError(out)
		}
	}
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
	o, err := migrateOptions(in, out)
	if err != nil {
		return nil, err
	}
	return migrate.Convert(g, o)
}

func existsError(path string) error {
	return fmt.Errorf("%s already exists and was left as it is; write to another file with -o", path)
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

func migrateOptions(in, out string) (migrate.Options, error) {
	cfgDir, err := filepath.Abs(filepath.Dir(in))
	if err != nil {
		return migrate.Options{}, err
	}
	outDir := "."
	if out != "-" {
		outDir = filepath.Dir(out)
	}
	outDir, err = filepath.Abs(outDir)
	return migrate.Options{ConfigDir: cfgDir, OutDir: outDir}, err
}
