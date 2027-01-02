// Package cli implements golyze's command line.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/lettercase"
	"github.com/golyze/golyze/internal/memory"
)

// command is one golyze command, declared in a file of its own.
type command struct {
	// name is the words that select the command, such as "rule new".
	name  string
	usage string
	// about is the line about the command in the output of golyze --help.
	about string
	// hidden leaves the command out of the usage message.
	hidden bool
	// server: the command runs until its client ends it.
	server bool
	// minArgs and maxArgs bound the arguments that are not flags.
	minArgs, maxArgs int
	// takesPaths: they name files, which the command gets from targetPaths.
	takesPaths bool
	// scoped: without paths, they stand for the whole module, or for all of the
	// workspace above its modules.
	scoped bool
	// setup declares the command's flags on fs and returns what runs once
	// they are parsed.
	setup func(fs *flag.FlagSet) runFunc
}

// runFunc runs a command and returns the exit code.
type runFunc func(inv invocation) int

// invocation is what one run of a command was given.
type invocation struct {
	// args are the arguments that are not flags.
	args []string
	// workspace: there were none, and args are all modules of the workspace.
	workspace bool
	// flags are the others, with their values.
	flags []string
	// line is everything after the command's name, flags included, for
	// handing the command on to another golyze.
	line           []string
	stdout, stderr io.Writer
}

const anyArgs = int(^uint(0) >> 1)

// commands lists every command, in the order the usage message names them.
var commands = []command{
	runCommand,
	initCommand,
	explainCommand,
	configShowCommand,
	configSchemaCommand,
	ruleListCommand,
	ruleNewCommand,
	ruleAddCommand,
	ruleRenameCommand,
	ruleSampleCommand,
	ruleHeldCommand,
	ruleStatsCommand,
	ruleDemoteCommand,
	baselineUpdateCommand, // before the one whose name it starts with
	baselineCommand,
	feedbackCommand,
	skillListCommand,
	skillGetCommand,
	lspCommand,
	versionCommand,
	findingsCommand,
	passCommand,
	lspCheckCommand,
	fixedCommand,
	stdFactsCommand,
	typeDiffCommand,
}

// Main runs golyze and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		var names []string
		for _, c := range commands {
			first, _, _ := strings.Cut(c.name, " ")
			if !c.hidden && !slices.Contains(names, first) {
				names = append(names, first)
			}
		}
		fmt.Fprintf(stderr, "usage: golyze <command>\n\ncommands: %s\n", strings.Join(names, ", "))
		return 2
	}
	if args[0] == "help" {
		// golyze help run is golyze run --help.
		args = append(slices.Clone(args[1:]), "--help")
	}
	if isHelp(args[0]) {
		printCommands(stdout, "")
		return 0
	}
	if args[0] == "--version" {
		args = append([]string{"version"}, args[1:]...)
	}
	if c, rest := find(args); c != nil {
		spellDirectory()
		return c.execute(rest, stdout, stderr)
	}
	if len(args) == 2 && isHelp(args[1]) && printCommands(stdout, args[0]) {
		return 0
	}
	return unknown(args, stderr)
}

// spellDirectory names the working directory as the disk does, for every process that
// golyze starts too: a shell keeps the letter case that the user typed.
func spellDirectory() {
	dir, err := os.Getwd()
	if err != nil {
		return // the command says so
	}
	if real := lettercase.OnDisk(dir); real != dir && os.Chdir(real) == nil {
		_ = os.Setenv("PWD", real)
	}
}

func isHelp(arg string) bool { return arg == "--help" || arg == "-help" || arg == "-h" }

// printCommands lists the commands whose first word is group, or all of them. It
// reports whether there is one.
func printCommands(w io.Writer, group string) bool {
	var lines []string
	for _, c := range commands {
		if first, rest, _ := strings.Cut(c.name, " "); !c.hidden && (group == "" || first == group && rest != "") {
			lines = append(lines, fmt.Sprintf("  %-16s  %s", c.name, c.about))
		}
	}
	if len(lines) == 0 {
		return false
	}
	if group != "" {
		group += " "
	}
	fmt.Fprintf(w, "usage: golyze %s<command> [flags] [arguments]\n\n%s\n\ngolyze %[1]s<command> --help prints the flags of a command.\n", group, strings.Join(lines, "\n"))
	return true
}

// find returns the command that args name, and what follows its name.
func find(args []string) (*command, []string) {
	for i, c := range commands {
		words := strings.Fields(c.name)
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			return &commands[i], args[len(words):]
		}
	}
	return nil, nil
}

// IsServer reports whether args start a process that stays, for which the
// settings of a short run do not fit.
func IsServer(args []string) bool {
	c, _ := find(args)
	return c != nil && c.server
}

func (c command) execute(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage:", c.usage)
		if c.scoped {
			fmt.Fprintln(fs.Output(), "Without paths, it covers the whole module from any directory in it, with every flag. For the current directory and below, pass ./...")
		}
		fs.PrintDefaults()
	}
	run := c.setup(fs)
	// The flag package prints the usage by itself, before it says that it was asked to.
	usage := fs.Usage
	fs.Usage = func() {}
	flags, targets, err := parse(fs, args)
	fs.Usage = usage
	if errors.Is(err, flag.ErrHelp) {
		fs.SetOutput(stdout)
		fs.Usage()
		return 0
	}
	if err != nil {
		fs.Usage()
		return 2
	}
	if len(targets) < c.minArgs || len(targets) > c.maxArgs {
		fs.Usage()
		return 2
	}
	var workspace bool
	if c.takesPaths {
		if dir, err := os.Getwd(); err == nil {
			targets = targetPaths(dir, targets)
			if c.scoped && len(targets) == 0 {
				targets = wholeWorkspace(dir)
				workspace = len(targets) > 0
			}
		}
	}
	code := run(invocation{args: targets, workspace: workspace, flags: flags, line: args, stdout: stdout, stderr: stderr})
	if !c.hidden && !c.server {
		memory.Say(stderr)
	}
	return code
}

// parse parses the flags wherever they are among args and returns them, with their
// values, and the other arguments, which FlagSet.Parse alone stops at. After "--"
// everything is an argument, and so are "-" and "-:6".
func parse(fs *flag.FlagSet, args []string) (flags, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		// "-:6" is a line of stdin; no flag name starts with a colon.
		if len(a) < 2 || a[0] != '-' || a[1] == ':' {
			rest = append(rest, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		f := fs.Lookup(name)
		if f == nil || i+1 == len(args) {
			continue
		}
		if !isBool(f) {
			i++
			flags = append(flags, args[i])
		} else if v, ok := f.Value.(optionalValue); ok && !strings.HasPrefix(args[i+1], "-") {
			v.followedBy(args[i+1])
		}
	}
	return flags, rest, fs.Parse(flags)
}

// optionalValue is a flag that takes a value only after "=", and learns the
// argument after it, which may have been meant as the value.
type optionalValue interface{ followedBy(arg string) }

// isBool reports whether f takes no value from the next argument, as the flag
// package decides it.
func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// unknown says what to do about arguments that name no command.
func unknown(args []string, stderr io.Writer) int {
	var usages []string
	for _, c := range commands {
		if strings.HasPrefix(c.name, args[0]+" ") {
			usages = append(usages, c.usage)
		}
	}
	switch {
	case len(usages) > 0 && len(args) > 1 && !strings.HasPrefix(args[1], "-"):
		fmt.Fprintf(stderr, "golyze: unknown %s command %q\n", args[0], args[1])
	case len(usages) > 0:
		fmt.Fprintln(stderr, "usage:", strings.Join(usages, " | "))
	case args[0] == "check" || args[0] == "lint":
		fmt.Fprintf(stderr, "golyze: there is no %q command; use `golyze run` to lint\n", args[0])
	case args[0] == "rules":
		fmt.Fprintf(stderr, "golyze: there is no %q command; use `golyze rule list` to list the rules\n", args[0])
	default:
		fmt.Fprintf(stderr, "golyze: unknown command %q; use `golyze run` to lint\n", args[0])
	}
	return 2
}
