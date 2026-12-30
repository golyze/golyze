package engine

import (
	"os"
	"path/filepath"

	"github.com/golyze/golyze/internal/pathname"
)

// RelativeTo makes a path relative to dir where that is shorter. When dir is
// below a symbolic link, the system can take a path with .. for another file.
func RelativeTo(dir string) func(string) string {
	return func(p string) string {
		r, err := filepath.Rel(dir, p)
		if err != nil || len(r) >= len(p) {
			return p
		}
		if !filepath.IsLocal(r) && pathname.Real(dir) != dir {
			// filepath.Join would resolve the .. by text, as Rel did.
			info, err := os.Stat(p)
			if err != nil || !pathname.Is(dir+string(filepath.Separator)+r, info) {
				return p
			}
		}
		return r
	}
}
