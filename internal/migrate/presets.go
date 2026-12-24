package migrate

import (
	"maps"

	"github.com/golyze/golyze/internal/linters"
)

// usePresets replaces entries of rules by presets of linters where that makes
// the file shorter: a preset takes a line, and so does each rule that it turns
// on and golangci-lint did not. The rules in effect stay the same.
func usePresets(rules map[string]any) (extends []string, rest map[string]any) {
	rest = maps.Clone(rules)
	for _, l := range linters.All() {
		if l.Name == "golyze" {
			continue
		}
		name, ids, saved := "", []string(nil), 0
		for _, p := range []struct {
			name string
			all  bool
		}{{"golyze:" + l.Name, false}, {"golyze:" + l.Name + "/all", true}} {
			has, lines := presetIDs(l, p.all), -1
			for _, id := range has {
				if v, ok := rules[id]; !ok {
					lines--
				} else if v == "error" {
					lines++
				}
			}
			if lines > saved {
				name, ids, saved = p.name, has, lines
			}
		}
		if saved == 0 {
			continue
		}
		extends = append(extends, name)
		for _, id := range ids {
			if v, ok := rules[id]; !ok {
				rest[id] = "off"
			} else if v == "error" {
				delete(rest, id)
			}
		}
	}
	return extends, rest
}

func presetIDs(l *linters.Linter, all bool) []string {
	var ids []string
	for _, c := range l.Checks {
		if (all || c.Default) && !c.AlwaysOn {
			ids = append(ids, c.ID())
		}
	}
	return ids
}
