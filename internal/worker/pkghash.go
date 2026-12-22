package worker

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// writePkgHashes writes, for every package of the rule modules, a hash of
// its Go files and those of the packages of the modules it imports; the
// empty path holds a hash of the go.mod and go.sum files. Prototype.
func writePkgHashes(out string, dirs, mods []string) error {
	own, imports := map[string]string{}, map[string][]string{}
	var rest strings.Builder
	for i, root := range dirs {
		for _, f := range []string{"go.mod", "go.sum"} {
			b, _ := os.ReadFile(filepath.Join(root, f))
			fmt.Fprintf(&rest, "%x", sha256.Sum256(b))
		}
		var h = map[string][]string{}
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			ip := mods[i]
			if rel != "." {
				ip += "/" + filepath.ToSlash(rel)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h[ip] = append(h[ip], fmt.Sprintf("%s %x", p, sha256.Sum256(b)))
			if f, err := parser.ParseFile(token.NewFileSet(), p, b, parser.ImportsOnly); err == nil {
				for _, s := range f.Imports {
					v, _ := strconv.Unquote(s.Path.Value)
					imports[ip] = append(imports[ip], v)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		for ip, fs := range h {
			slices.Sort(fs)
			own[ip] = strings.Join(fs, "\n")
		}
	}
	res := map[string]string{"": rest.String()}
	for ip := range own {
		seen := map[string]bool{}
		var walk func(string)
		walk = func(p string) {
			if seen[p] || own[p] == "" {
				return
			}
			seen[p] = true
			if os.Getenv("GOLYZE_EXP_BREAK") == "closure" {
				return
			}
			for _, d := range imports[p] {
				walk(d)
			}
		}
		walk(ip)
		var ps []string
		for p := range seen {
			ps = append(ps, own[p])
		}
		slices.Sort(ps)
		res[ip] = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(ps, "\n"))))
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return os.WriteFile(out, b, 0o644)
}
