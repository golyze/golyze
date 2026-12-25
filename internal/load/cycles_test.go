package load

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestRefuseCycles(t *testing.T) {
	// Packages with an upper-case name are targets.
	for name, tc := range map[string]struct {
		imports string
		want    map[string]string
	}{
		"none":                     {"A: b c; b: c; c:", nil},
		"itself":                   {"A: A", map[string]string{"A>A": "A A"}},
		"three":                    {"A: B; B: C; C: A d; d:", map[string]string{"A>B": "A B C A", "B>C": "B C A B", "C>A": "C A B C"}},
		"two that share a package": {"A: B C; B: A; C: A", map[string]string{"A>B": "A B A", "B>A": "B A B", "A>C": "A C A", "C>A": "C A C"}},
		// b, which imports B, puts the others on longer cycles too.
		"the shortest": {"A: B; B: C b; C: D; D: b; b: B", map[string]string{"B>b": "B b B", "b>B": "b B b"}},
		"no target":    {"A: b; B: A; b: c; c: d; d: c", map[string]string{"A>b": "c d c", "c>d": "c d c", "d>c": "d c d"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := &Graph{ByID: map[string]*Package{}}
			lines := strings.Split(tc.imports, ";")
			for _, line := range lines {
				id, _, _ := strings.Cut(strings.TrimSpace(line), ":")
				g.ByID[id] = &Package{ID: id, PkgPath: id, Target: id < "a", ImportMap: map[string]string{}}
				g.Packages = append(g.Packages, g.ByID[id])
			}
			for i, line := range lines {
				_, imports, _ := strings.Cut(line, ":")
				p := g.Packages[i]
				p.SrcImports = strings.Fields(imports)
				for _, d := range p.SrcImports {
					p.ImportMap[d] = d
					p.Imports = append(p.Imports, g.ByID[d])
				}
			}
			slices.Reverse(g.Packages)
			refuseCycles(g)

			got := map[string]string{}
			listed := map[*Package]bool{}
			for _, p := range g.Packages {
				for _, d := range p.Imports {
					if !listed[d] {
						t.Errorf("%s comes before %s, which it imports", p.ID, d.ID)
					}
				}
				listed[p] = true
				for path, why := range p.Refused {
					got[p.ID+">"+path] = strings.ReplaceAll(strings.TrimPrefix(why, "import cycle not allowed: "), " imports ", " ")
				}
				if len(p.Imports)+len(p.Refused) != len(p.SrcImports) {
					t.Errorf("%s imports %v, with %v refused, of %v", p.ID, p.Imports, p.Refused, p.SrcImports)
				}
			}
			if len(listed) != len(lines) || !maps.Equal(got, tc.want) {
				t.Errorf("%d packages, refused %v, want %v", len(listed), got, tc.want)
			}
		})
	}
}

// One import at the bottom of a large module can put all of it on cycles.
func TestRefuseCyclesOfManyPackages(t *testing.T) {
	const n = 3000
	g := &Graph{ByID: map[string]*Package{}}
	for i := range n {
		id := fmt.Sprint(i)
		p := &Package{ID: id, PkgPath: id, Target: true, ImportMap: map[string]string{}}
		for _, d := range []int{i - 1, i - 2, i / 2, i / 3} {
			if d >= 0 && d < i && !slices.Contains(p.Imports, g.Packages[d]) {
				p.Imports = append(p.Imports, g.Packages[d])
			}
		}
		g.ByID[id] = p
		g.Packages = append(g.Packages, p)
	}

	g.Packages[0].Imports = []*Package{g.Packages[n-1]}
	for _, p := range g.Packages {
		for _, d := range p.Imports {
			p.SrcImports = append(p.SrcImports, d.ID)
			p.ImportMap[d.ID] = d.ID
		}
	}
	refuseCycles(g)
	refused := 0
	for _, p := range g.Packages {
		refused += len(p.Refused)
	}
	if len(g.ByID["0"].Refused) != 1 || refused > 10 {
		t.Errorf("refused %d imports", refused)
	}
}
