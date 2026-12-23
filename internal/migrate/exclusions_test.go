package migrate_test

import (
	"bytes"
	"flag"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/txtar"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

var update = flag.Bool("update", false, "write what testdata/exclusions expects from the conversion")

// TestExclusions converts the configuration of each archive next to its files
// and compares golyze.yaml and the messages with the archive's. These files
// are the only tests that spell the messages out; `go test ./internal/migrate
// -run TestExclusions -update` writes them.
func TestExclusions(t *testing.T) {
	names, err := filepath.Glob("testdata/exclusions/*.txtar")
	if err != nil || len(names) == 0 {
		t.Fatalf("no archives: %v", err)
	}
	for _, name := range names {
		t.Run(strings.TrimSuffix(filepath.Base(name), ".txtar"), func(t *testing.T) {
			ar, err := txtar.ParseFile(name)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			dir := t.TempDir()
			var in []txtar.File
			var cfg string
			golyze := "golyze.yaml" // an archive can have it in a directory
			for _, f := range ar.Files {
				if path.Base(f.Name) == "golyze.yaml" {
					golyze = f.Name
				}
				if f.Name == golyze || f.Name == "messages" {
					want[f.Name] = string(f.Data)
					continue
				}
				in = append(in, f)
				p := filepath.Join(dir, filepath.FromSlash(f.Name))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, f.Data, 0o644); err != nil {
					t.Fatal(err)
				}
				if filepath.Base(p) == ".golangci.yml" {
					cfg = p
				}
			}
			g, err := migrate.Read(cfg)
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, filepath.FromSlash(golyze))
			res, err := migrate.Convert(g, migrate.Options{ConfigDir: filepath.Dir(cfg), OutDir: filepath.Dir(out)})
			if err != nil {
				t.Fatal(err)
			}
			var messages bytes.Buffer
			for _, l := range notes(res, false) {
				messages.WriteString("not converted: " + l + "\n")
			}
			for _, l := range notes(res, true) {
				messages.WriteString("please check: " + l + "\n")
			}
			if *update {
				ar.Files = append(in, txtar.File{Name: golyze, Data: res.YAML}, txtar.File{Name: "messages", Data: messages.Bytes()})
				if err := os.WriteFile(name, txtar.Format(ar), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if got := string(res.YAML); got != want[golyze] {
				t.Errorf("golyze.yaml:\n%s\nwant:\n%s", got, want[golyze])
			}
			if got := messages.String(); got != want["messages"] {
				t.Errorf("messages:\n%s\nwant:\n%s", got, want["messages"])
			}
			if err := os.WriteFile(out, res.YAML, 0o644); err != nil {
				t.Fatal(err)
			}
			c, err := config.Load(out, engine.Presets)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := engine.Checks(c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// notes are the texts of the notes on what was, or was not, converted.
func notes(res *migrate.Result, converted bool) []string {
	var out []string
	for _, n := range res.Notes {
		if n.Converted == converted {
			out = append(out, n.Text)
		}
	}
	return out
}
