// Command compare finds out what an update of a linter changes for golyze's
// users: the options, flags and rules that upstream added or removed, and what
// golyze finds. See "Update a linter" in CONTRIBUTING.md.
//
//	compare plan -base <checkout> -out <dir>
//	compare lint -rules <names> [packages]
//	compare report -plan <dir> -results <dir> [-json <file>]
//	compare nightly -plan <dir> -results <dir> -repos <names> -base <commit> -out <dir>
//
// plan runs in a checkout of the head commit. lint, which `go run ./bench
// findings` calls, runs in the module to lint, once with the program built from
// each commit. report judges the comparison for a pull request, and nightly
// writes it for a scheduled check of main.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "compare:", printable(err.Error()))
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("name a command: plan, lint, report or nightly")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "plan":
		base := fs.String("base", "", "checkout of the base commit")
		out := fs.String("out", "", "directory for plan.json and the upstream test code")
		if err := parse(fs, args[1:], base, out); err != nil {
			return err
		}
		return writePlan(*base, ".", *out)
	case "lint":
		names := fs.String("rules", "", "comma-separated rules to turn on, or linters for all of their rules")
		if err := parse(fs, args[1:], names); err != nil {
			return err
		}
		return lint(strings.Split(*names, ","), fs.Args(), stdout)
	case "report":
		plan := fs.String("plan", "", "what plan wrote")
		results := fs.String("results", "", "what bench findings wrote")
		jsonFile := fs.String("json", "", "file for the result, with every finding")
		if err := parse(fs, args[1:], plan, results); err != nil {
			return err
		}
		return report(*plan, *results, *jsonFile, stdout)
	case "nightly":
		var o nightlyOpts
		fs.StringVar(&o.plan, "plan", "", "what plan wrote")
		fs.StringVar(&o.results, "results", "", "what bench findings wrote")
		fs.StringVar(&o.base, "base", "", "the base commit")
		fs.StringVar(&o.out, "out", "", "directory for report.json, result.json and settled")
		repos := fs.String("repos", "", "comma-separated repositories that should have results")
		if err := parse(fs, args[1:], &o.plan, &o.results, &o.base, &o.out); err != nil {
			return err
		}
		o.repos = strings.FieldsFunc(*repos, func(r rune) bool { return r == ',' })
		return nightly(o, stdout)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// parse fails when one of the required flags is missing.
func parse(fs *flag.FlagSet, args []string, required ...*string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	for _, v := range required {
		if *v == "" {
			return fmt.Errorf("%s needs all of its flags: %w", fs.Name(), flag.ErrHelp)
		}
	}
	return nil
}

func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// printable keeps text of the linted code from starting a line, which GitHub
// could take for a command to the job, and from holding an escape sequence.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return unicode.ReplacementChar
		}
		return r
	}, s)
	return strings.ReplaceAll(s, "\n", "\n| ")
}
