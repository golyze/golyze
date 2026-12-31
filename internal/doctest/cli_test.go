package doctest

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cli"
)

var (
	// commandRow is a row of the table of commands, whose first cell can be a link.
	commandRow = regexp.MustCompile("(?m)^\\| \\[?`golyze ([^`]+)`.*$")
	// flagRow is a row of a table of flags: the name, its value and the text.
	flagRow = regexp.MustCompile("(?m)^\\| `--?([a-z][a-z-]*)([^`]*)` \\| (.*) \\|$")
	// defaultOf is how the text of a flag gives its default.
	defaultOf = regexp.MustCompile("[Tt]he default is `?([^`, ]+?)`?[., ]")
)

// developerFlags are for work on golyze itself, so the pages leave them out.
var developerFlags = []string{"cpuprofile", "memprofile", "trace"}

func TestCommandLinePage(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root, "docs", "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, c := range cli.Commands() {
		page, err := os.ReadFile(filepath.Join(root, "docs", pageOf(c.Name)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		pages[c.Name] = string(page)
	}
	for _, p := range commandLineProblems(string(data), pages, cli.Commands()) {
		t.Error(p)
	}
}

// pageOf is the file in docs about a command. One without flags may have none.
func pageOf(command string) string {
	return "cli-" + strings.ReplaceAll(command, " ", "-") + ".md"
}

// commandLineProblems compares the table of commands in docs/cli.md, and the
// flags on the page of each command, with the commands golyze has. The pages are
// written by hand, because their rows have links and explanations that the help
// of a flag has no place for.
func commandLineProblems(index string, pages map[string]string, commands []cli.Command) []string {
	var problems []string
	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	listed := map[string]bool{}
	for _, row := range commandRow.FindAllStringSubmatch(index, -1) {
		name := commandOf(row[1], commands)
		planned := strings.Contains(row[0], "(planned)")
		switch {
		case name == "" && !planned:
			report("docs/cli.md: golyze does not have the command of the row `golyze %s`. Remove the row, or mark it as *(planned)*", row[1])
		case name != "" && planned:
			report("docs/cli.md: `golyze %s` works, so remove *(planned)* from its row", name)
		}
		listed[name] = true
	}
	for _, c := range commands {
		if !listed[c.Name] {
			report("docs/cli.md: the table of commands has no row for `golyze %s`", c.Name)
		}
		page := pages[c.Name]
		if page != "" && !strings.Contains(index, "`]("+pageOf(c.Name)+")") {
			report("docs/cli.md: the row of `golyze %s` does not link to %s", c.Name, pageOf(c.Name))
		}
		for _, p := range flagProblems(page, c.Flags) {
			report("docs/%s: %s", pageOf(c.Name), p)
		}
	}
	return problems
}

// commandOf returns the command that a row is about, which is the longest whose
// name it starts with, since the name of one command can start another's.
func commandOf(row string, commands []cli.Command) string {
	name := ""
	for _, c := range commands {
		if len(c.Name) > len(name) && strings.HasPrefix(row+" ", c.Name+" ") {
			name = c.Name
		}
	}
	return name
}

// flagProblems compares the flags of a command with its page. A flag that
// has no row must at least be mentioned there.
func flagProblems(page string, flags *flag.FlagSet) []string {
	var problems []string
	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	rows := map[string][]string{}
	for _, row := range flagRow.FindAllStringSubmatch(page, -1) {
		rows[row[1]] = row
	}
	flags.VisitAll(func(f *flag.Flag) {
		row, ok := rows[f.Name]
		delete(rows, f.Name)
		if !ok {
			mentioned := regexp.MustCompile(`(^|[^\w-])--?` + regexp.QuoteMeta(f.Name) + `($|[^\w-])`).MatchString(page)
			if !mentioned && !slices.Contains(developerFlags, f.Name) {
				report("it does not mention --%s (%s)", f.Name, f.Usage)
			}
			return
		}
		b, _ := f.Value.(interface{ IsBoolFlag() bool })
		if takesValue := b == nil || !b.IsBoolFlag(); takesValue != strings.HasPrefix(row[2], " ") {
			report("the row of --%s is wrong about whether a value follows it", f.Name)
		}
		// The zero value of a flag means that something else decides, which the
		// text explains.
		if m := defaultOf.FindStringSubmatch(row[3] + " "); f.DefValue != "" && f.DefValue != "0" && f.DefValue != "false" &&
			(m == nil || m[1] != f.DefValue) && !strings.Contains(row[3], "instead of `"+f.DefValue+"`") {
			report("the row of --%s does not say `The default is %s`", f.Name, f.DefValue)
		}
	})
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		report("it has no flag --%s, which has a row", name)
	}
	return problems
}

func TestCommandLineProblems(t *testing.T) {
	type pages struct{ index, run string }
	page := func(commands, flags string) pages {
		return pages{"| Command | What it does |\n|---|---|\n" + commands, "| Flag | Meaning |\n|---|---|\n" + flags}
	}
	const (
		run  = "| [`golyze run [files]`](cli-run.md) | Lint |\n"
		sub  = "| [`golyze run all`](#x) | Lint all |\n"
		max  = "| `--max N` | Cap. The default is 20, and `0` removes it |\n"
		fast = "| `--fast` | Skip the slow rules |\n"
	)
	flags := func(declare func(*flag.FlagSet)) *flag.FlagSet {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		declare(fs)
		return fs
	}
	commands := []cli.Command{
		{Name: "run", Flags: flags(func(fs *flag.FlagSet) {
			fs.Int("max", 20, "cap")
			fs.Bool("fast", false, "skip")
			fs.String("trace", "", "trace")
		})},
		{Name: "run all", Flags: flags(func(*flag.FlagSet) {})},
	}
	for name, c := range map[string]struct {
		page pages
		want string
	}{
		"equal":                {page(run+sub, max+fast), ""},
		"a planned command":    {page(run+sub+"| `golyze lsp` | Serve an editor *(planned)* |\n", max+fast), ""},
		"a flag in the text":   {page(run+sub, max+"\nWith `--fast`, it skips the slow rules.\n"), ""},
		"a flag is missing":    {page(run+sub, max), "does not mention --fast"},
		"no such command":      {page(run+sub+"| `golyze lsp` | Serve an editor |\n", max+fast), "does not have the command"},
		"planned but works":    {page(run+"| `golyze run all` | Lint all *(planned)* |\n", max+fast), "remove *(planned)*"},
		"a command is missing": {page(run, max+fast), "no row for `golyze run all`"},
		"no link to the page":  {page("| `golyze run [files]` | Lint |\n"+sub, max+fast), "does not link to cli-run.md"},
		"no such flag":         {page(run+sub, max+fast+"| `--slow` | Wait |\n"), "no flag --slow"},
		"another default":      {page(run+sub, strings.Replace(max, "20", "50", 1)+fast), "The default is 20"},
		"a value is missing":   {page(run+sub, strings.Replace(max, " N", "", 1)+fast), "whether a value follows"},
		"a value too many":     {page(run+sub, max+strings.Replace(fast, "fast", "fast N", 1)), "whether a value follows"},
	} {
		t.Run(name, func(t *testing.T) {
			got := commandLineProblems(c.page.index, map[string]string{"run": c.page.run}, commands)
			if c.want == "" && len(got) > 0 || c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
				t.Errorf("got %q, want one with %q", got, c.want)
			}
		})
	}
}
