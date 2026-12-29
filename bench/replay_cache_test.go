package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Every edit ends in the state of HEAD, so a cache kept from one edit to the
// next has the result of the next one before it is timed.
func TestReplayTimesAStateThatTheCacheLacks(t *testing.T) {
	dir := t.TempDir()
	w := Workdir(filepath.Join(dir, "work"))
	r := Repo{Name: "r"}
	c := &Corpus{}
	repo := w.repo(r)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	// It keeps a name for each state of the two files, as a cache does, and
	// logs whether it knew the state.
	bin, log := filepath.Join(dir, "golyze"), filepath.Join(dir, "log")
	script := `#!/bin/sh
state=$(cat a.go b.go | cksum | tr -d ' ')
if [ -e "$GOLYZE_CACHE/$state" ]; then echo known; else echo new; fi >> "` + log + `"
: > "$GOLYZE_CACHE/$state"
echo '{"Issues":[]}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var edits []replayEdit
	for _, name := range []string{"a.go", "b.go"} {
		e := replayEdit{Commit: "0123456789", File: name, Kind: kindBody, before: []byte("package r // before\n"), after: []byte("package r\n")}
		if err := os.WriteFile(filepath.Join(repo, name), e.after, 0o644); err != nil {
			t.Fatal(err)
		}
		edits = append(edits, e)
	}
	warm := runOpts{cache: filepath.Join(dir, "cache"), gocache: filepath.Join(dir, "gocache")}
	for _, e := range edits {
		if _, err := replayOne(c, w, r, linter{name: "golyze", bin: bin}, e, filepath.Join(repo, e.File), warm, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := "new\nnew\nnew\nnew\n"; string(got) != want {
		t.Errorf("the states were %q, want %q", got, want)
	}
}
