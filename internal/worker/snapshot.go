package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// The go command reads a file once for the key of its build cache and again to compile
// it. A file that is saved in between gives its cache the new text under the key of the
// old one, for every later build. So it compiles copies of what golyze has read, which
// nobody edits.

const (
	// snapshotDir has the copies, each below it with the whole path of the original.
	snapshotDir = "golyze-rules"
	overlayFile = "overlay.json" // tells the go command of them
)

// writeSnapshot writes the copies to dir, where the build runs.
func (in *inputs) writeSnapshot(dir string) error {
	replace := map[string]string{}
	for name, from := range in.compiled {
		to := filepath.Join(dir, snapshotDir, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, in.text[from], 0o644); err != nil {
			return err
		}
		replace[name] = to
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, overlayFile), overlay, 0o644)
}

// originals puts the paths of the originals in the place of those of the copies in what
// the go command says of a build in dir.
func (in *inputs) originals(said, dir string) string {
	const slash = string(filepath.Separator)
	copies := filepath.Join(dir, snapshotDir)
	pairs := []string{copies + slash, slash}
	// The compiler has names from the directory of the package.
	from := map[string]bool{dir: true}
	for name := range in.compiled {
		from[filepath.Dir(name)] = true
	}
	for d := range from {
		if rel, err := filepath.Rel(d, copies); err == nil {
			pairs = append(pairs, rel+slash, slash)
		}
	}
	return strings.NewReplacer(pairs...).Replace(said)
}
