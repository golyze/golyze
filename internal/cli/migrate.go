package cli

import (
	"flag"
	"fmt"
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
// (stdout with -o -) and prints what it did not convert.
func setupMigrate(fs *flag.FlagSet) runFunc {
	in := fs.String("config", ".golangci.yml", "golangci-lint configuration to read")
	out := fs.String("o", "golyze.yaml", "file to write; - for stdout")
	return func(inv invocation) int {
		stdout, stderr := inv.stdout, inv.stderr
		data, err := os.ReadFile(*in)
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		g, err := migrate.Parse(data)
		if err == nil {
			var res *migrate.Result
			var o migrate.Options
			if o, err = migrateOptions(*in, *out); err == nil {
				res, err = migrate.Convert(g, o)
			}
			if err == nil {
				if *out == "-" {
					_, err = stdout.Write(res.YAML)
				} else {
					err = os.WriteFile(*out, res.YAML, 0o644)
				}
				for _, line := range res.Report {
					fmt.Fprintln(stderr, "golyze: not converted:", line)
				}
			}
		}
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		return 0
	}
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
