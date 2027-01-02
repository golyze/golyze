package load

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// overlay is the file that -overlay in GOFLAGS names.
type overlay struct {
	flag, file string
	// replace maps the files to the ones whose text go takes for theirs, or to ""
	// when go takes them for deleted.
	replace map[string]string
}

// overlayIn reads the overlay that the GOFLAGS of a go command in dir name. What it
// cannot read is left out: the go command fails then.
func overlayIn(dir, goFlags string) overlay {
	var o overlay
	for _, f := range SplitGoFlags(goFlags) {
		if name, value, _ := strings.Cut(f, "="); strings.TrimLeft(name, "-") == "overlay" {
			o.flag, o.file = f, value
		}
	}
	if o.file == "" {
		return o
	}
	abs := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		return filepath.Clean(path)
	}
	o.file = abs(o.file)
	data, err := os.ReadFile(o.file)
	if err != nil {
		return o
	}
	var read struct{ Replace map[string]string }
	if json.Unmarshal(data, &read) != nil {
		return o
	}
	o.replace = map[string]string{}
	for path, with := range read.Replace {
		if with != "" {
			with = abs(with)
		}
		o.replace[abs(path)] = with
	}
	return o
}

// files are those that the go command reads for o.
func (o overlay) files() []string {
	if o.file == "" {
		return nil
	}
	files := []string{o.file}
	for _, path := range slices.Sorted(maps.Keys(o.replace)) {
		if with := o.replace[path]; with != "" {
			files = append(files, with)
		}
	}
	return files
}

// refuseOverlay fails when -overlay in GOFLAGS gives a file of g another text, or the
// only one: golyze reads the disk, so it would check code that go does not build.
func (g *Graph) refuseOverlay(o Options) error {
	dir, err := goCwd(o)
	if err != nil {
		return err
	}
	over := overlayIn(dir, g.GoEnv["GOFLAGS"])
	for _, p := range g.Packages {
		for _, f := range slices.Concat(p.Sources, p.OtherFiles) {
			if over.replace[f] != "" {
				return fmt.Errorf("GOFLAGS has %s, which replaces %s; golyze reads only the files on disk and cannot lint this build", over.flag, f)
			}
		}
	}
	return nil
}
