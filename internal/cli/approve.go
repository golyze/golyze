package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

var approveCommand = command{
	name:    "approve",
	usage:   "golyze approve '<entry>' --reason \"...\" [--config FILE]",
	about:   "Approve a new suppression comment or a weaker configuration",
	minArgs: 1,
	maxArgs: 1,
	setup:   setupApprove,
}

// setupApprove is `golyze approve`: it allows, in a new file, one more
// suppression of an entry that has one that is not approved, or one change: to a
// rule of the repository, or one that makes a configuration weaker.
func setupApprove(fs *flag.FlagSet) runFunc {
	reason := fs.String("reason", "", "why the finding or the change stays, for whoever reviews the approval")
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		if strings.TrimSpace(*reason) == "" {
			return fail(fmt.Errorf("say with --reason why it should stay"))
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		if key := inv.args[0]; isRuleKey(key) {
			path, err := approveRule(dir, key, *reason)
			if err != nil {
				return fail(err)
			}
			fmt.Fprintf(inv.stdout, "approved %s in %s\n", key, relativeTo(dir)(path))
			return 0
		}
		if name := inv.args[0]; isConfigEntry(name, *cfgPath) {
			module, err := baseline.ModuleRoot(dir)
			if err != nil {
				return fail(err)
			}
			lookup, err := configs(*cfgPath)
			if err != nil {
				return fail(err)
			}
			paths, err := approveConfig(engine.Options{Dir: dir, Config: lookup.Every(), Configs: lookup}, module, name, *reason)
			if err != nil {
				return fail(err)
			}
			fmt.Fprintf(inv.stdout, "approved %s in %s\n", name, relativeTo(dir)(paths[0]))
			for _, path := range paths[1:] {
				fmt.Fprintf(inv.stdout, "recorded rules that it uses in %s\n", relativeTo(dir)(path))
			}
			return 0
		}
		entry, err := baseline.ParseEntry(inv.args[0])
		if err != nil {
			return fail(err)
		}
		module, err := baseline.ModuleRoot(dir)
		if err != nil {
			return fail(err)
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		pkg := filepath.Join(module, filepath.FromSlash(entry.Dir))
		if code, failed := lintWithGoRules(lookup, pkg, "approve", inv.line, inv.stderr); failed {
			return code
		}
		// Whatever the level of golyze/new-suppression: another configuration, such
		// as that of a CI job, can have it on.
		found, err := findUnrecorded(engine.Options{Dir: dir, Patterns: []string{strings.TrimSuffix(below(dir, pkg), "/...")}, Config: lookup.Every(), Configs: lookup, Warn: inv.stderr}, inv.stderr)
		if err != nil {
			return fail(err)
		}
		record, err := baseline.Load(module)
		if err != nil {
			return fail(err)
		}
		var places, meant []string // meant are those whose comment has the reason
		for _, s := range found.Suppressions {
			// go can spell the directory without its symbolic links.
			at, e, ok := found.EntryOfSuppression(s)
			if !ok || e != entry || !sameFile(at, module) {
				continue
			}
			name, err := filepath.Rel(at, s.Pos.Filename)
			if err != nil {
				return fail(err)
			}
			place := fmt.Sprintf("%s:%d", filepath.ToSlash(name), s.Pos.Line)
			places = append(places, place)
			if s.Reason == strings.TrimSpace(*reason) {
				meant = append(meant, place)
			}
		}
		unapproved := len(places) - record.Suppressions[entry]
		switch {
		case len(places) == 0:
			err = fmt.Errorf("there is no suppression of %s in %s of %s, so there is nothing to approve", entry.Rule, entry.Decl, entry.Dir)
			if slices.ContainsFunc(found.Issues, func(is report.Issue) bool { return is.Rule == "golyze/syntax" }) {
				err = fmt.Errorf("%w; the package has a syntax error, and golyze reads no comment of such a file", err)
			}
		case unapproved < 1:
			err = fmt.Errorf("%s of %q in the code, and the baseline allows %d, so there is nothing to approve", count(len(places), "suppression"), entry, record.Suppressions[entry])
		default:
			err = record.Fits(baseline.Counts{Suppressions: map[baseline.Entry]int{entry: 1}})
		}
		if err != nil {
			return fail(err)
		}
		path, err := baseline.ApproveSuppression(module, entry, placeOfNext(slices.Compact(places), slices.Compact(meant), slices.Contains(record.ApprovedFor(entry), *reason), record.Suppressions[entry] == 0), *reason)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(inv.stdout, "approved %s in %s\n", entry, relativeTo(dir)(path))
		if unapproved > 1 {
			more := "1 more suppression of this entry is"
			if unapproved > 2 {
				more = fmt.Sprintf("%d more suppressions of this entry are", unapproved-1)
			}
			fmt.Fprintf(inv.stdout, "%s not approved yet\n", more)
		}
		return 0
	}
}

// placeOfNext says for the reviewer where the suppression to approve is: at the
// comment with the reason given, one of meant, as far as that tells. It does not
// when an approval had the same reason, so it names all that it can be then. The
// place in that approval is no help, since lines move.
func placeOfNext(places, meant []string, reasonUsed, noneApproved bool) string {
	switch {
	case len(meant) > 0 && (noneApproved || len(meant) == 1 && !reasonUsed):
		return meant[0]
	case len(meant) > 1:
		places = meant
	}
	if len(places) == 1 {
		return places[0]
	}
	return "one of " + strings.Join(places, ", ")
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}
