package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/golyze/golyze/internal/skill"
)

var skillListCommand = command{
	name:  "skill list",
	usage: "golyze skill list",
	about: "List the instructions for agents",
	setup: func(*flag.FlagSet) runFunc { return skillList },
}

var skillGetCommand = command{
	name:    "skill get",
	usage:   "golyze skill get <name>",
	about:   "Print instructions for agents",
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return skillGet },
}

func skillList(inv invocation) int {
	skills, err := skill.All()
	if err != nil {
		printError(inv.stderr, err)
		return 2
	}
	for _, s := range skills {
		fmt.Fprintf(inv.stdout, "%s\t%s\n", s.Name, s.Description)
	}
	return 0
}

func skillGet(inv invocation) int {
	skills, err := skill.All()
	if err != nil {
		printError(inv.stderr, err)
		return 2
	}
	var names []string
	for _, s := range skills {
		if s.Name == inv.args[0] {
			fmt.Fprint(inv.stdout, s.Text)
			return 0
		}
		names = append(names, s.Name)
	}
	printError(inv.stderr, fmt.Errorf("unknown skill %q; the skills are: %s", inv.args[0], strings.Join(names, ", ")))
	return 2
}
