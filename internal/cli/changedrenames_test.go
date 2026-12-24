package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

// Several renames of one change happened at once, though the keys lead on.
func TestRenamesThatAConfigurationSees(t *testing.T) {
	const shift, swap, more = "x:y y:z", "x:y y:x", "x:y y:x a:c"
	for _, tc := range []struct{ renames, names, want string }{
		{"x:z", "z", "x:z"},
		{"x:z", "x z", "x:x"},
		{shift, "y z", "x:y y:y"},
		{shift, "y", "x:y y:y"},
		{shift, "z", "y:z"},
		{swap, "x y", "x:x y:y"},
		{swap, "x", "x:x y:x"},
		{more, "c", "a:c"},
	} {
		text := "rules:\n"
		for name := range strings.FieldsSeq(tc.names) {
			text += "  local/" + name + ": error\n"
		}
		module(t, map[string]string{"golyze.yaml": text, ".golyze/rules/r.yaml": noExit})
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		r := &renamedRules{options: engine.Options{Dir: dir, Configs: config.Nearest(engine.Presets)}}
		for one := range strings.FieldsSeq(tc.renames) {
			old, to, _ := strings.Cut(one, ":")
			r.rules = append(r.rules, changed.RenamedRule{Dir: filepath.Join(dir, ".golyze", "rules"), Old: old, New: to})
		}
		want := baseline.Renames{}
		for one := range strings.FieldsSeq(tc.want) {
			old, to, _ := strings.Cut(one, ":")
			want["golyze.yaml:local/"+old] = "local/" + to
		}
		got, err := r.seenBy(baseline.Renames{}, dir, filepath.Join(dir, "golyze.yaml"))
		if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%+v: %v, error %v", tc, got, err)
		}
		if all := (baseline.Renames{}).With(got); len(all) != len(got) {
			t.Errorf("%+v: %v leads back", tc, got)
		}
	}
}
