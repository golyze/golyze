package upstream

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/golyze/golyze/internal/scheduled"
)

// GolangciCheck compares golangci-lint with the revision that golyze was
// reviewed against, which linters.yaml and bench/corpus.json pin.
type GolangciCheck struct {
	Records *Records
	// To is the version to look at, as a query of the go command.
	To string
	// Build is the file that `bench aligned` wrote, or "" to say nothing about
	// whether the pinned revision builds with golyze's versions of the linters.
	Build string
}

const golangciKey = "golangci-lint"

// Run returns the report. What could not be looked at is in Report.Failed.
func (k GolangciCheck) Run() *scheduled.Report {
	report := &scheduled.Report{Check: "golangci-lint", Subject: "changes of golangci-lint"}
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()

	s := golangciState{records: k.Records, To: k.To}
	err := k.look(ctx, &s)
	if err != nil {
		report.Failed = append(report.Failed, scheduled.Failure{Key: golangciKey, Error: err.Error()})
	}
	// Without the comparison, an open issue keeps the changes that it has.
	if s.Compared && (len(s.Changes) > 0 || s.Broken != "") {
		s.Incomplete = err != nil
		report.Issues = append(report.Issues, s.issue())
	}
	return report
}

// golangciState is what is known about golangci-lint.
type golangciState struct {
	records *Records
	// To is the version query, and Latest what it stands for.
	To      string
	Latest  Release
	Release Release // the latest release
	// Commit is that of Latest, if the proxy tells it.
	Commit  string
	URL     string // shows the difference, or ""
	Changes []golangciChange
	// Broken is why the pinned revision does not build with golyze's versions of
	// the linters, or "".
	Broken     string
	Compared   bool // Changes are known
	Incomplete bool // something else is not
}

// golangciChange is something that golyze follows, or has an exception for.
type golangciChange struct {
	// Item names what changed, as in Records.GolangciExceptions.
	Item string
	// Linters are those that it belongs to; none means several or all.
	Linters []string
	Text    string // Markdown on one line
	Diff    string // of code
}

func (k GolangciCheck) look(ctx context.Context, s *golangciState) error {
	var errs []error
	var err error
	if s.Broken, err = readBuild(k.Build); err != nil {
		errs = append(errs, err)
	}
	pinned := k.Records.GolangciLint
	if s.Release, err = Latest(ctx, pinned.Module); err != nil {
		errs = append(errs, fmt.Errorf("latest release: %w", err))
	}
	if s.Latest, err = query(ctx, pinned.Module, k.To); err != nil {
		return errors.Join(append(errs, fmt.Errorf("latest version: %w", err))...)
	}

	need := map[Module]bool{pinned: true, s.Latest.Module: true}
	for _, e := range k.Records.GolangciExceptions {
		if semver.Compare(e.Version, pinned.Version) > 0 {
			need[Module{pinned.Module, e.Version}] = true
		}
	}
	var sources map[Module]Source
	if err := retry(ctx, func() (err error) {
		sources, err = fetch(ctx, slices.Collect(maps.Keys(need))...)
		return err
	}); err != nil {
		return errors.Join(append(errs, err)...)
	}
	s.Commit = sources[s.Latest.Module].Origin.Hash
	s.URL = compareURL(sources[pinned], sources[s.Latest.Module])

	var unread []error
	versions := map[string]*Golangci{}
	for m, src := range sources {
		if versions[m.Version], err = ReadGolangci(src); err != nil {
			unread = append(unread, err)
		}
	}
	if len(unread) > 0 {
		return errors.Join(append(errs, unread...)...)
	}
	if s.Changes, err = k.Records.golangciChanges(versions, s.Latest.Version); err != nil {
		errs = append(errs, err)
	}
	s.Compared = err == nil
	return errors.Join(errs...)
}

// Errors of the compiler, and those of the network in the same form.
var (
	compileError = regexp.MustCompile(`\.go:\d+:\d+: `)
	networkError = regexp.MustCompile(`dial tcp|: Get "http|reading https?://|i/o timeout|TLS handshake timeout|Client\.Timeout|connection re(set|fused)`)
)

// readBuild returns why the pinned golangci-lint does not build. A build that
// failed for another reason than the code is an error.
func readBuild(name string) (broken string, err error) {
	if name == "" {
		return "", nil
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("the build of the pinned golangci-lint: %w", err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" || compileError.MatchString(text) && !networkError.MatchString(text) {
		return text, nil
	}
	return "", fmt.Errorf("the build of the pinned golangci-lint: %s", text)
}

// golangciChanges compares the version latest with the pinned one, or for an
// item with an exception, with the version that the exception is about.
func (r *Records) golangciChanges(versions map[string]*Golangci, latest string) ([]golangciChange, error) {
	d := golangciDiff{records: r, versions: versions, latest: versions[latest], to: latest}
	d.linters()
	d.settings()
	if err := d.files(); err != nil {
		return nil, err
	}
	slices.SortFunc(d.out, func(a, b golangciChange) int {
		return cmp.Or(
			// What belongs to no single linter comes last.
			cmp.Compare(min(len(b.Linters), 1), min(len(a.Linters), 1)),
			slices.Compare(a.Linters, b.Linters),
			cmp.Compare(kindOrder(a.Item), kindOrder(b.Item)),
			cmp.Compare(a.Item, b.Item),
		)
	})
	return d.out, nil
}

func kindOrder(item string) int {
	kind, _, _ := strings.Cut(item, " ")
	return slices.Index([]string{"linter", "setting", "file"}, kind)
}

type golangciDiff struct {
	records  *Records
	versions map[string]*Golangci
	latest   *Golangci
	to       string // the version of latest
	out      []golangciChange
}

// since returns the code to compare an item with, or nil when it is not older
// than latest. The exception of a linter also covers its settings and files.
func (d *golangciDiff) since(item string, linters ...string) *Golangci {
	version := d.records.GolangciLint.Version
	later := func(v string) {
		if semver.Compare(v, version) > 0 {
			version = v
		}
	}
	later(d.records.GolangciExceptions[item].Version)
	// A file of several linters needs the exception of each.
	if len(linters) > 0 {
		all := slices.MinFunc(linters, func(a, b string) int {
			return semver.Compare(d.records.GolangciExceptions["linter "+a].Version, d.records.GolangciExceptions["linter "+b].Version)
		})
		later(d.records.GolangciExceptions["linter "+all].Version)
	}
	if semver.Compare(version, d.to) >= 0 {
		return nil
	}
	return d.versions[version]
}

func (d *golangciDiff) add(item string, linters []string, format string, args ...any) {
	d.out = append(d.out, golangciChange{Item: item, Linters: linters, Text: fmt.Sprintf(format, args...)})
}

// union returns the keys of the maps, sorted.
func union[T any](maps ...map[string]T) []string {
	var out []string
	for _, m := range maps {
		for k := range m {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (d *golangciDiff) all(keys func(g *Golangci) []string) []string {
	set := map[string]bool{}
	for _, g := range d.versions {
		for _, k := range keys(g) {
			set[k] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

func (d *golangciDiff) linters() {
	code := scheduled.Code
	for _, name := range d.all(func(g *Golangci) []string { return union(g.Linters) }) {
		item := "linter " + name
		since := d.since(item)
		if since == nil {
			continue
		}
		before, had := since.Linters[name]
		after, has := d.latest.Linters[name]
		switch {
		case !had && has:
			text := "New linter"
			if len(after.Traits) > 0 {
				text += ", declared with " + codes(after.Traits)
			}
			if own := settingsOf(d.latest, name); len(own) > 0 {
				text += ". Its settings: " + codes(own)
			}
			d.add(item, []string{name}, "%s", text)
		case had && !has:
			d.add(item, []string{name}, "Removed")
		case had:
			var parts []string
			if added := missingFrom(before.Traits, after.Traits); len(added) > 0 {
				parts = append(parts, "now declared with "+codes(added))
			}
			if gone := missingFrom(after.Traits, before.Traits); len(gone) > 0 {
				parts = append(parts, "no longer declared with "+codes(gone))
			}
			if before.Package != after.Package {
				parts = append(parts, "now in "+code(after.Package))
			}
			if len(parts) > 0 {
				d.add(item, []string{name}, "%s", capital(strings.Join(parts, ", ")))
			}
		}
	}
}

func (d *golangciDiff) settings() {
	code := scheduled.Code
	for _, name := range d.all(func(g *Golangci) []string { return union(g.Settings) }) {
		linter, _, _ := strings.Cut(name, ".")
		item := "setting " + name
		since := d.since(item, linter)
		if since == nil {
			continue
		}
		_, hadLinter := since.Linters[linter]
		_, hasLinter := d.latest.Linters[linter]
		if hadLinter != hasLinter {
			continue // the new or removed linter stands for them
		}
		before, had := since.Settings[name]
		after, has := d.latest.Settings[name]
		value := func(v string) string { return code(cmp.Or(v, "the zero value")) }
		switch {
		case !had && has:
			text := "New, of type " + code(after.Type)
			if after.Default != "" {
				text += ", default " + code(after.Default)
			}
			if len(after.Values) > 0 {
				text += ", accepts " + codes(after.Values)
			}
			d.add(item, []string{linter}, "%s", text)
		case had && !has:
			d.add(item, []string{linter}, "Removed. It was of type %s", code(before.Type))
		case had:
			var parts []string
			if before.Type != after.Type {
				parts = append(parts, fmt.Sprintf("the type went from %s to %s", code(before.Type), code(after.Type)))
			}
			if before.Default != after.Default {
				parts = append(parts, fmt.Sprintf("the default went from %s to %s", value(before.Default), value(after.Default)))
			}
			switch added, gone := missingFrom(before.Values, after.Values), missingFrom(after.Values, before.Values); {
			case len(before.Values) == 0 && len(added) > 0:
				parts = append(parts, "now accepts only "+codes(added))
			case len(after.Values) == 0 && len(gone) > 0:
				parts = append(parts, "no longer lists the values it accepts")
			default:
				if len(added) > 0 {
					parts = append(parts, "now accepts "+codes(added))
				}
				if len(gone) > 0 {
					parts = append(parts, "no longer accepts "+codes(gone))
				}
			}
			if len(parts) > 0 {
				d.add(item, []string{linter}, "%s", capital(strings.Join(parts, ", ")))
			}
		}
	}
}

// files compares the code that passes settings and defaults to the linters that
// golyze has, and the files that the records say golyze has its own version of.
func (d *golangciDiff) files() error {
	owners := map[string]map[string]bool{} // by file; none for a shared one
	own := func(file string, linters ...string) {
		if owners[file] == nil {
			owners[file] = map[string]bool{}
		}
		for _, l := range linters {
			owners[file][l] = true
		}
	}
	for name, l := range d.records.Linters {
		for _, f := range l.GolangciLint.Files {
			own(f, name)
		}
	}
	for _, g := range d.versions {
		for name, l := range g.Linters {
			if _, ok := d.records.Linters[name]; !ok {
				continue
			}
			files, err := g.goFiles(l.Package, true)
			if err != nil {
				return err
			}
			for _, f := range files {
				own(f, name)
			}
		}
		helpers, err := g.goFiles(golangciHelpers, true)
		if err != nil {
			return err
		}
		for _, f := range helpers {
			owners[f] = map[string]bool{}
		}
	}
	files, err := d.registry()
	if err != nil {
		return err
	}
	for _, f := range files {
		owners[f] = map[string]bool{}
	}
	for f := range d.records.GolangciFiles {
		owners[f] = map[string]bool{}
	}

	for _, file := range slices.Sorted(maps.Keys(owners)) {
		linters := slices.Sorted(maps.Keys(owners[file]))
		if err := d.file(file, linters); err != nil {
			return err
		}
	}
	return nil
}

// registry lists the file with the list of linters, and those beside it that the
// pinned version does not have, without those for plugins.
func (d *golangciDiff) registry() ([]string, error) {
	known, err := d.versions[d.records.GolangciLint.Version].goFiles(golangciRegistry, false)
	if err != nil {
		return nil, err
	}
	files, err := d.latest.goFiles(golangciRegistry, false)
	return slices.DeleteFunc(files, func(f string) bool {
		return f != golangciBuilder && (slices.Contains(known, f) || strings.HasPrefix(f, golangciPlugins))
	}), err
}

func (d *golangciDiff) file(file string, linters []string) error {
	item := "file " + file
	since := d.since(item, linters...)
	if since == nil {
		return nil
	}
	before, err := since.decls(file)
	if err != nil {
		return err
	}
	after, err := d.latest.decls(file)
	if err != nil {
		return err
	}
	what := ""
	if has := d.records.GolangciFiles[file]; has != "" {
		what = ". golyze: " + has
	}
	switch {
	case before == nil && after == nil:
		return nil
	case after == nil:
		d.add(item, linters, "Removed or moved%s", what)
		return nil
	}
	var changed []string
	var diff strings.Builder
	for _, name := range union(before, after) {
		if sameTokens(before[name], after[name]) {
			continue
		}
		changed = append(changed, name)
		if before != nil {
			fmt.Fprintf(&diff, "@@ %s @@\n%s", name, diffText(before[name], after[name]))
		}
	}
	if len(changed) == 0 {
		return nil
	}
	verb := "Changed: "
	if before == nil {
		verb = "New file, with "
		if path.Dir(file) == golangciRegistry {
			what = cmp.Or(what, ". It can have linters that are not in the list in "+scheduled.Code(golangciBuilder))
		}
	}
	d.add(item, linters, "%s%s%s", verb, codes(changed), what)
	d.out[len(d.out)-1].Diff = diff.String()
	return nil
}

// sameTokens reports whether two pieces of code differ in the layout at most.
func sameTokens(a, b string) bool { return a == b || slices.Equal(tokens(a), tokens(b)) }

func tokens(code string) []string {
	src := []byte(code)
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	var out []string
	for {
		_, tok, lit := s.Scan()
		switch {
		case tok == token.EOF:
			return out
		case tok == token.SEMICOLON: // most are only ends of lines
		case slices.Contains([]token.Token{token.RPAREN, token.RBRACK, token.RBRACE}, tok) && len(out) > 0 && out[len(out)-1] == ",":
			out[len(out)-1] = tok.String() // the comma only ends the line
		case tok.IsLiteral():
			out = append(out, lit)
		default:
			out = append(out, tok.String())
		}
	}
}

// settingsOf lists the settings of a linter, without its name.
func settingsOf(g *Golangci, linter string) []string {
	var out []string
	for _, name := range union(g.Settings) {
		if s, ok := strings.CutPrefix(name, linter+"."); ok {
			out = append(out, s)
		}
	}
	return out
}

// missingFrom returns what b has and a has not.
func missingFrom(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(b), func(s string) bool { return slices.Contains(a, s) })
}

func codes(texts []string) string {
	var out []string
	for _, t := range texts[:min(len(texts), maxListed)] {
		out = append(out, scheduled.Code(t))
	}
	if len(texts) > maxListed {
		out = append(out, fmt.Sprintf("%d more", len(texts)-maxListed))
	}
	return strings.Join(out, ", ")
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// CheckGolangciItems compares golyze's linters and the exceptions with
// golangci-lint at the pinned version and at those of the exceptions.
func (r *Records) CheckGolangciItems(versions map[string]*Golangci) []string {
	var p problems
	pinned := versions[r.GolangciLint.Version]
	for _, name := range slices.Sorted(maps.Keys(r.Linters)) {
		_, excepted := r.GolangciExceptions["linter "+name]
		if r.Linters[name].Own == "" && !pinned.has("linter", name) && !excepted {
			p.add("golangci-lint %s has no linter %s, or it was not found in the code: add `linter %s` to golangci-lint.exceptions in %s if golyze keeps it", r.GolangciLint.Version, name, name, LintersFile)
		}
	}
	for _, item := range slices.Sorted(maps.Keys(r.GolangciExceptions)) {
		e := r.GolangciExceptions[item]
		at := fmt.Sprintf("%s: golangci-lint.exceptions.%s", LintersFile, item)
		if e.Reason == "" {
			p.add("%s has no reason: say why golyze does not follow it", at)
		}
		looked := versions[e.Version]
		if looked == nil {
			p.add("%s has no version that can be read: set the one you looked at, as `go list -m %s@<commit>` prints it", at, r.GolangciLint.Module)
			continue
		}
		settled := semver.Compare(e.Version, r.GolangciLint.Version) <= 0
		kind, name, _ := strings.Cut(item, " ")
		_, kept := r.Linters[name] // which golangci-lint can have removed
		switch {
		case kindOrder(item) < 0 || path.Clean(name) != name:
			p.add("%s is not `linter <name>`, `setting <linter>.<key>` or `file <path>`", at)
		case kind == "linter" && kept:
		case !pinned.has(kind, name) && (settled || !looked.has(kind, name)):
			p.add("%s: golangci-lint has no %s at the pinned version: remove the exception, or correct its name", at, item)
		// Tests can need a linter or a setting that golyze leaves out. Nothing
		// else reads a file.
		case kind == "file" && settled:
			p.add("%s is about a change from before the pinned version: remove it", at)
		}
	}
	return p
}

func (g *Golangci) has(kind, name string) bool {
	switch kind {
	case "linter":
		_, ok := g.Linters[name]
		return ok
	case "setting":
		_, ok := g.Settings[name]
		return ok
	}
	info, err := os.Stat(filepath.Join(g.src.Dir, filepath.FromSlash(name)))
	return err == nil && info.Mode().IsRegular()
}
