package cli

import (
	"flag"
	"io"
)

// Command is one golyze command, for checking its documentation.
type Command struct {
	Name  string
	Flags *flag.FlagSet
}

// Commands lists the commands of the usage message.
func Commands() []Command {
	var out []Command
	for _, c := range commands {
		if c.hidden {
			continue
		}
		fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		c.setup(fs)
		out = append(out, Command{Name: c.name, Flags: fs})
	}
	return out
}
