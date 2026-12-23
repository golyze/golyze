package cli

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

var configSchemaCommand = command{
	name:  "config schema",
	usage: "golyze config schema",
	setup: func(*flag.FlagSet) runFunc { return configSchema },
}

// configSchema prints the JSON Schema of golyze.yaml for the rules built into
// this golyze. It reads nothing of the repository.
func configSchema(inv invocation) int {
	presets, rules := []string{"golyze:recommended"}, []config.SchemaRule{}
	for _, l := range linters.All() {
		// The repository's rules, when something has registered them.
		if l.Name == "local" {
			continue
		}
		presets = append(presets, "golyze:"+l.Name, "golyze:"+l.Name+"/all")
		for _, c := range l.Checks {
			// golyze.yaml cannot name a rule that is always on.
			if !c.AlwaysOn {
				rules = append(rules, schemaRule(c))
			}
		}
	}
	enc := json.NewEncoder(inv.stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(config.Schema(presets, rules)); err != nil {
		fmt.Fprintln(inv.stderr, "golyze:", err)
		return 3
	}
	return 0
}

func schemaRule(c *linters.Check) config.SchemaRule {
	r := config.SchemaRule{ID: c.ID(), Doc: c.Doc, Fixable: c.Fixable, Options: map[string]any{}, OptionPatterns: map[string]any{}}
	for _, o := range c.Options() {
		r.Options[o.Name] = o.Schema()
		if p := o.NamePattern(); p != "" {
			r.OptionPatterns[p] = o.Schema()
		}
	}
	return r
}
