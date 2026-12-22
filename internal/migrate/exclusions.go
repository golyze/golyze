package migrate

import (
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/linters"
)

// off is the level off, written without the quotes the encoder gives the
// string for YAML 1.1's sake.
type off struct{}

func (off) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "off"}, nil
}

// override is an entry of `overrides` that turns rules off.
type override struct {
	files []string
	ids   []string
}

func (o override) MarshalYAML() (any, error) {
	rules := map[string]any{}
	for _, id := range o.ids {
		rules[id] = off{}
	}
	return overrideEntry{o.files, rules}, nil
}

type overrideEntry struct {
	Files []string       `yaml:"files"`
	Rules map[string]any `yaml:"rules"`
}

// exclusions converts `linters.exclusions`.
type exclusions struct {
	// rules are the converted rules by ID; an exclusion for every file
	// changes them.
	rules map[string]any
	paths *pathGlobs
	// dropped reports what was not converted, and check what was but is not
	// the same or not confirmed.
	dropped, check func(format string, args ...any)

	ignores   []string
	overrides []override
	ignored   []ignoredIn
}

// outside is why a path that has no globs hides nothing.
const outside = "is not below the directory of golyze.yaml, so golyze reports nothing there"

func (e *exclusions) convert(ex Exclusions) error {
	if err := e.addPaths(ex); err != nil {
		return err
	}
	for _, r := range ex.Rules {
		if err := e.addRule(r); err != nil {
			return fmt.Errorf("linters.exclusions.rules: %s: %w", r.describe(), err)
		}
	}
	for _, p := range ex.Presets {
		if err := e.addPreset(p); err != nil {
			return err
		}
	}
	return nil
}

func (e *exclusions) enabled(id string) bool {
	v, ok := e.rules[id]
	return ok && v != any(off{})
}

func (e *exclusions) addPaths(ex Exclusions) error {
	const paths, except = "linters.exclusions.paths", "linters.exclusions.paths-except"
	// Everything outside the paths-except is excluded, so without one of
	// them more would be.
	keep, all := []string{"**"}, true
	for _, p := range ex.PathsExcept {
		s, ok, err := e.paths.translate(p, true)
		if err != nil {
			return fmt.Errorf("%s: %w", except, err)
		}
		if !ok {
			e.dropped("%s: no glob is the same as %q, so none of the list was converted and every path is linted", except, p)
			all = false
			break
		}
		if s.unseen && len(s.globs) > 0 {
			e.check("%s: %q matches no Go file here, so nothing confirms its globs", except, p)
		}
		for _, g := range s.globs {
			keep = append(keep, "!"+g)
		}
	}
	if len(ex.PathsExcept) > 0 && all {
		e.ignores = append(e.ignores, keep...)
	}
	// These follow the globs with "!", so the same glob again is no repetition.
	first := len(e.ignores)
	var never []string
	for _, p := range ex.Paths {
		s, ok, err := e.paths.translate(p, false)
		switch {
		case err != nil:
			return fmt.Errorf("%s: %w", paths, err)
		case !ok:
			e.dropped("%s: no glob is the same as %q; its files are linted", paths, p)
		case s.never:
			never = append(never, fmt.Sprintf("%q", p))
		case len(s.globs) == 0:
			e.dropped("%s: %q "+outside, paths, p)
		default:
			if s.unseen {
				e.check("%s: %q matches no Go file here, so nothing confirms its globs", paths, p)
			}
			for _, g := range s.globs {
				if !slices.Contains(e.ignores[first:], g) {
					e.ignores = append(e.ignores, g)
				}
			}
		}
	}
	if len(never) > 0 {
		e.dropped("%s: %s can match no Go file, because a path ends with the file's name; golangci-lint excludes nothing for them either", paths, strings.Join(never, ", "))
	}
	return nil
}

func (e *exclusions) addRule(r ExclusionRule) error {
	dropped := func(format string, args ...any) {
		e.dropped("linters.exclusions.rules: %s: "+format, append([]any{r.describe()}, args...)...)
	}
	if len(r.Linters) == 0 && r.Text == "" && r.Source == "" {
		dropped("golangci-lint takes no rule with only a path")
		return nil
	}
	var names []string
	for _, n := range r.Linters {
		switch c := linters.Canonical(n); {
		case c != n:
			dropped("golangci-lint reports the issues of %s as %s, so the rule hides none of them", n, c)
		case n == "typecheck":
			dropped("golyze always reports code that does not compile")
		default:
			names = append(names, n)
		}
	}
	if len(r.Linters) > 0 && len(names) == 0 {
		return nil
	}
	of := func(c *linters.Check) bool { return len(names) == 0 || slices.Contains(names, c.Linter.Name) }
	named, values, rest := of, map[string]selection{}, false
	if r.Text != "" {
		m, err := matchText(r.Text, of)
		if err != nil {
			return err
		}
		named, values, rest = func(c *linters.Check) bool { return of(c) && m.covers(c) }, m.values, m.rest
	}
	var ids []string
	runs, covered, left, some := false, false, false, false
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			on := e.enabled(c.ID())
			_, option := values[c.ID()]
			switch {
			case !of(c):
			case named(c):
				covered = true
				if on {
					ids = append(ids, c.ID())
				}
			case option:
				covered = true
				some = some || on
				left = left || on
			default:
				left = left || on
			}
			runs = runs || of(c) && on
		}
	}
	rest = rest && left
	switch {
	case !runs || covered && len(ids) == 0 && !some && !rest:
		dropped("no rule it names is still on, so it hides nothing more")
		return nil
	case r.Source != "":
		dropped("golyze cannot exclude by source text; the rules stay on")
		return nil
	case !covered:
		how := ""
		if strings.Contains(r.Text, "deprecated") || strings.Contains(r.Text, "SA1019") {
			how = "; ignore-symbols of staticcheck/SA1019 takes full names, such as google.golang.org/grpc.Dial"
		}
		dropped("the text neither matches every message of a rule nor names what an option can ignore; the rules stay on" + how)
		return nil
	case rest && some:
		dropped("only the part that names what an option can ignore, or matches every message of a rule, was converted; other messages it matches are still reported")
	case rest:
		dropped("golyze turns off only the rules whose every message the text matches; other messages it matches are still reported")
	}
	files, everywhere, ok, err := e.files(r, dropped)
	if err != nil || !ok {
		return err
	}
	for _, o := range ignoreOptions {
		s, ok := values[o.id]
		if !ok || !e.enabled(o.id) {
			continue
		}
		for _, n := range s.notes {
			e.check("linters.exclusions.rules: %s: became %s of %s; %s", r.describe(), o.name, o.id, n)
		}
		if everywhere {
			e.appendOption(o.id, o.name, s.values)
		} else {
			e.ignored = append(e.ignored, ignoredIn{files, o, s.values})
		}
	}
	if !everywhere {
		if len(ids) > 0 {
			e.overrides = append(e.overrides, override{files, ids})
		}
		return nil
	}
	for _, id := range ids {
		// These report in go.mod, which a path for every Go file leaves out.
		if strings.HasPrefix(id, "gomoddirectives/") && !slices.Contains(files, "**") {
			continue
		}
		e.rules[id] = off{}
	}
	return nil
}

// files are the globs of the files a rule is about; everywhere means every
// file. Not ok means that the rule cannot be converted or hides nothing,
// which it has reported.
func (e *exclusions) files(r ExclusionRule, dropped func(string, ...any)) (files []string, everywhere, ok bool, err error) {
	const unconfirmed = "linters.exclusions.rules: %s: no Go file here matches %q, so nothing confirms its globs"
	files, everywhere = []string{"**"}, true
	if r.Path != "" {
		s, ok, err := e.paths.translate(r.Path, false)
		if err != nil || !ok {
			if err == nil {
				dropped("no glob is the same as the path; the rules stay on")
			}
			return nil, false, false, err
		}
		if s.never {
			dropped("the path can match no Go file, because a path ends with the file's name; golangci-lint excludes nothing for it either")
			return nil, false, false, nil
		}
		if len(s.globs) == 0 {
			dropped("the path " + outside)
			return nil, false, false, nil
		}
		if s.unseen {
			e.check(unconfirmed, r.describe(), r.Path)
		}
		files, everywhere = s.globs, s.everyGo
	}
	if r.PathExcept != "" {
		s, ok, err := e.paths.translate(r.PathExcept, true)
		if err != nil || !ok {
			if err == nil {
				dropped("no glob is the same as the path; the rules stay on")
			}
			return nil, false, false, err
		}
		if s.everyGo {
			dropped("path-except matches every Go file, so the rule hides nothing")
			return nil, false, false, nil
		}
		if len(s.globs) == 0 {
			return files, everywhere, true, nil
		}
		if s.unseen {
			e.check(unconfirmed, r.describe(), r.PathExcept)
		}
		files, everywhere = slices.Clone(files), false
		for _, g := range s.globs {
			files = append(files, "!"+g)
		}
	}
	return files, everywhere, true, nil
}

// textMatch is what the text of an exclusion matches.
type textMatch struct {
	// whole match the start of the messages they match, whatever follows.
	whole []*regexp.Regexp
	all   map[string]bool // more rules it matches every message of
	// values are what it matches of other rules, by rule ID.
	values map[string]selection
	// rest: it can match messages of the other checks given as well.
	rest bool
}

// covers says whether the text matches every message of a check, which takes
// one that names the check, matches anything, or matches all that the check
// can say.
func (m *textMatch) covers(c *linters.Check) bool {
	return m.all[c.ID()] || slices.ContainsFunc(m.whole, func(re *regexp.Regexp) bool { return re.MatchString(c.TextPrefix()) })
}

// matchText finds what an expression matches among the messages of the checks
// that of accepts.
func matchText(expr string, of func(*linters.Check) bool) (*textMatch, error) {
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, err
	}
	var checks []*linters.Check
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if of(c) {
				checks = append(checks, c)
			}
		}
	}
	m := &textMatch{all: map[string]bool{}, values: map[string]selection{}}
	list, ok := alternatives(parsed.Simplify())
	if !ok {
		m.rest = true
		list = []alternative{{src: expr}}
	}
	for _, alt := range list {
		re, err := syntax.Parse(alt.src, syntax.Perl)
		if err != nil {
			return nil, err
		}
		named := false
		if whole := everyContinuation(re); whole != nil {
			m.whole = append(m.whole, whole)
			for _, c := range checks {
				if whole.MatchString(c.TextPrefix()) {
					named = true
					// A word, such as exported, is in other messages too.
					m.rest = m.rest || commonWord.MatchString(whole.FindString(c.TextPrefix()))
				}
			}
		}
		if !named && ok {
			named = m.addOptions(alt, checks)
		}
		m.rest = m.rest || !named
	}
	maps.DeleteFunc(m.values, func(id string, _ selection) bool {
		return slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.ID() == id && m.covers(c) })
	})
	return m, nil
}

// appendNew appends the elements that list does not hold yet.
func appendNew(list, more []string) []string {
	for _, s := range more {
		if !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

// addOptions adds what an alternative matches that options can ignore, and
// reports false when it finds nothing.
func (m *textMatch) addOptions(alt alternative, checks []*linters.Check) bool {
	found := false
	for _, o := range ignoreOptions {
		if !slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.ID() == o.id }) {
			continue
		}
		about := func(mark string) bool { return strings.Contains(alt.text, mark) }
		if len(checks) > 1 && !slices.ContainsFunc(o.marks, about) {
			continue
		}
		s := o.selects(alt)
		switch {
		case s.all:
			m.all[o.id] = true
		case len(s.values) > 0:
			v := m.values[o.id]
			v.values, v.notes = appendNew(v.values, s.values), appendNew(v.notes, s.notes)
			m.values[o.id] = v
		default:
			continue
		}
		found = true
	}
	return found
}

var commonWord = regexp.MustCompile(`^[a-z]+$`)

// everyContinuation returns an expression that, if it matches the start of a
// text, means that re matches the text whatever follows, or nil when re looks
// at how the text ends.
func everyContinuation(re *syntax.Regexp) *regexp.Regexp {
	if hasOp(re, syntax.OpEndText, syntax.OpEndLine, syntax.OpNoWordBoundary) {
		return nil
	}
	// Something always follows, so a last . or .+ needs nothing.
	last := re
	for last.Op == syntax.OpConcat || last.Op == syntax.OpCapture {
		last = last.Sub[len(last.Sub)-1]
	}
	any := func(re *syntax.Regexp) bool { return re.Op == syntax.OpAnyChar || re.Op == syntax.OpAnyCharNotNL }
	if any(last) || last.Op == syntax.OpPlus && any(last.Sub[0]) {
		*last = syntax.Regexp{Op: syntax.OpEmptyMatch}
	}
	return regexp.MustCompile(re.String())
}

func hasOp(re *syntax.Regexp, ops ...syntax.Op) bool {
	return slices.Contains(ops, re.Op) || slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return hasOp(sub, ops...) })
}

// presetChange is a rule that a golangci-lint exclusion preset hides.
type presetChange struct {
	id string
	// more is what turning the rule off hides and the preset does not.
	more string
}

// presetChanges are golangci-lint's exclusion presets, without the options
// addPreset sets.
var presetChanges = map[string][]presetChange{
	"comments": {
		{id: "staticcheck/ST1000"}, {id: "staticcheck/ST1020"}, {id: "staticcheck/ST1021"}, {id: "staticcheck/ST1022"},
		{id: "revive/package-comments", more: "a package comment detached from its package clause"},
	},
	"std-error-handling": nil,
	"common-false-positives": {
		{id: "gosec/G103"},
		{id: "gosec/G204", more: "a subprocess launched with tainted input or arguments"},
		{id: "gosec/G304"},
	},
	"legacy": {
		{id: "govet/stdmethods"},
		{id: "govet/unsafeptr", more: "a misuse of reflect.SliceHeader or reflect.StringHeader"},
		{id: "staticcheck/SA4011"}, {id: "gosec/G104"}, {id: "gosec/G301"}, {id: "gosec/G302"}, {id: "gosec/G307"},
	},
}

func (e *exclusions) addPreset(name string) error {
	changes, ok := presetChanges[name]
	if !ok {
		return fmt.Errorf("linters.exclusions.presets: unknown preset %q", name)
	}
	for _, c := range changes {
		if !e.enabled(c.id) || otherMode(c.id, e.options(c.id)) {
			continue
		}
		e.rules[c.id] = off{}
		if c.more != "" {
			e.check("linters.exclusions.presets: %s: %s is off, which also hides %s", name, c.id, c.more)
		}
	}
	switch name {
	case "comments":
		if e.appendOption("revive/exported", "arguments", reviveNoComments) {
			e.check("linters.exclusions.presets: %s: revive/exported no longer checks comments, which also hides several exported names in one declaration", name)
		}
	case "std-error-handling":
		if e.appendOption("errcheck/unchecked-error", "exclude-functions", stdErrorHandling) {
			e.check("linters.exclusions.presets: %s: errcheck's exclude-functions lists the functions of the standard library; Close, Flush and the like of other packages, and methods called on os.Stdout and os.Stderr, are still reported", name)
		}
	}
	return nil
}

// otherMode reports whether the rule is one of gosec's about file modes and
// expects another mode than the one in the messages the legacy preset
// excludes. gosec reads a configured mode only from a string.
func otherMode(id string, opts map[string]any) bool {
	modes, ok := map[string]struct{ def, excluded int64 }{
		"gosec/G301": {0o750, 0o750},
		"gosec/G302": {0o600, 0o600},
		"gosec/G307": {0o666, 0o600},
	}[id]
	if !ok {
		return false
	}
	mode := modes.def
	config, _ := opts["config"].(map[string]any)
	for k, v := range config {
		if s, ok := v.(string); ok && strings.EqualFold("gosec/"+k, id) {
			if m, err := strconv.ParseInt(s, 0, 64); err == nil {
				mode = m
			}
		}
	}
	return mode != modes.excluded
}

func (e *exclusions) options(id string) map[string]any {
	v, _ := e.rules[id].(map[string]any)
	opts, _ := v["options"].(map[string]any)
	return opts
}

// appendOption adds values to a list option of a rule that is on.
func (e *exclusions) appendOption(id, name string, values []string) bool {
	if !e.enabled(id) {
		return false
	}
	e.rules[id] = e.withValues(id, name, values)
	return true
}

// withValues is the entry of a rule with values added to a list option.
func (e *exclusions) withValues(id, name string, values []string) map[string]any {
	// The checks of a linter can share one map of options.
	opts := maps.Clone(e.options(id))
	if opts == nil {
		opts = map[string]any{}
	}
	var list []any
	switch v := opts[name].(type) {
	case []any:
		list = slices.Clone(v)
	case string:
		list = []any{v}
	}
	for _, v := range values {
		if !slices.Contains(list, any(v)) {
			list = append(list, v)
		}
	}
	opts[name] = list
	return map[string]any{"level": "error", "options": opts}
}

// ignoredIn is what an exclusion with a path makes an option ignore.
type ignoredIn struct {
	files  []string
	option ignoreOption
	values []string
}

// ignoredByFiles returns the overrides that set options. Of the overrides
// that match a file, only the last one decides, so files that are part of
// others come later and repeat what those ignore.
func (e *exclusions) ignoredByFiles() []overrideEntry {
	var in []ignoredIn
	for _, x := range e.ignored {
		off := func(o override) bool { return slices.Contains(o.ids, x.option.id) && within(x.files, o.files) }
		if e.enabled(x.option.id) && !slices.ContainsFunc(e.overrides, off) {
			in = append(in, x)
		}
	}
	var blocks [][]string
	for _, x := range in {
		if !slices.ContainsFunc(blocks, func(files []string) bool { return slices.Equal(files, x.files) }) {
			blocks = append(blocks, x.files)
		}
	}
	around := func(files []string) (n int) {
		for _, b := range blocks {
			if within(files, b) {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(blocks, func(a, b []string) int { return around(a) - around(b) })
	var out []overrideEntry
	for i, files := range blocks {
		rules := map[string]any{}
		for _, o := range ignoreOptions {
			var values []string
			here := false
			for _, x := range in {
				if x.option.id == o.id && within(files, x.files) {
					values = append(values, x.values...)
					here = here || slices.Equal(files, x.files)
				}
			}
			if !here {
				continue
			}
			rules[o.id] = e.withValues(o.id, o.name, values)
			for _, other := range blocks[:i] {
				set := func(x ignoredIn) bool { return x.option.id == o.id && slices.Equal(x.files, other) }
				if slices.ContainsFunc(in, set) && !within(files, other) && e.paths.overlap(files, other) {
					e.check("linters.exclusions.rules: files that both %q and %q match follow the latter, so %s of %s lacks there what the former ignores", other, files, o.name, o.id)
				}
			}
		}
		out = append(out, overrideEntry{files, rules})
	}
	return out
}

// merged returns the overrides with one entry for the same files and one for
// the same rules, without rules that are off everywhere.
func (e *exclusions) merged() []override {
	var byFiles, out []override
	for _, o := range e.overrides {
		o.ids = slices.DeleteFunc(slices.Clone(o.ids), func(id string) bool { return !e.enabled(id) })
		if len(o.ids) == 0 {
			continue
		}
		i := slices.IndexFunc(byFiles, func(b override) bool { return slices.Equal(b.files, o.files) })
		if i < 0 {
			byFiles = append(byFiles, o)
			continue
		}
		byFiles[i].ids = append(byFiles[i].ids, o.ids...)
	}
	negated := func(o override) bool {
		return slices.ContainsFunc(o.files, func(g string) bool { return g[0] == '!' })
	}
	for _, o := range byFiles {
		slices.Sort(o.ids)
		o.ids = slices.Compact(o.ids)
		// A glob with "!" would take files out of the other entry as well.
		i := slices.IndexFunc(out, func(b override) bool {
			return slices.Equal(b.ids, o.ids) && !negated(b) && !negated(o)
		})
		if i < 0 {
			out = append(out, o)
			continue
		}
		for _, g := range o.files {
			if !slices.Contains(out[i].files, g) {
				out[i].files = append(slices.Clip(out[i].files), g)
			}
		}
	}
	return out
}

// reviveNoComments are the arguments of revive's exported rule that leave its
// other check, of names that repeat the package's.
var reviveNoComments = []string{
	"disableChecksOnConstants", "disableChecksOnFunctions", "disableChecksOnMethods", "disableChecksOnTypes", "disableChecksOnVariables",
}

// stdErrorHandling are the standard library's functions that return an error
// and that the preset std-error-handling names: os.Remove, os.RemoveAll,
// os.Setenv, os.Unsetenv, and those ending in Close, Flush, Print, Printf or
// Println. (io.Closer).Close stands for every interface that embeds it.
var stdErrorHandling = []string{
	"(*archive/tar.Writer).Close",
	"(*archive/tar.Writer).Flush",
	"(*archive/zip.ReadCloser).Close",
	"(*archive/zip.Writer).Close",
	"(*archive/zip.Writer).Flush",
	"(*bufio.Writer).Flush",
	"(*compress/flate.Writer).Close",
	"(*compress/flate.Writer).Flush",
	"(*compress/gzip.Reader).Close",
	"(*compress/gzip.Writer).Close",
	"(*compress/gzip.Writer).Flush",
	"(*compress/lzw.Reader).Close",
	"(*compress/lzw.Writer).Close",
	"(*compress/zlib.Writer).Close",
	"(*compress/zlib.Writer).Flush",
	"(*crypto/tls.Conn).Close",
	"(*crypto/tls.QUICConn).Close",
	"(*database/sql.Conn).Close",
	"(*database/sql.DB).Close",
	"(*database/sql.Rows).Close",
	"(*database/sql.Stmt).Close",
	"(*debug/elf.File).Close",
	"(*debug/macho.FatFile).Close",
	"(*debug/macho.File).Close",
	"(*debug/pe.File).Close",
	"(*debug/plan9obj.File).Close",
	"(*encoding/xml.Encoder).Close",
	"(*encoding/xml.Encoder).Flush",
	"(*go/printer.Config).Fprint",
	"(*io.PipeReader).Close",
	"(*io.PipeWriter).Close",
	"(*log/syslog.Writer).Close",
	"(*mime/multipart.Part).Close",
	"(*mime/multipart.Writer).Close",
	"(*mime/quotedprintable.Writer).Close",
	"(*net.TCPListener).Close",
	"(*net.UnixListener).Close",
	"(*net.conn).Close",
	"(*net/http.ClientConn).Close",
	"(*net/http.ResponseController).Flush",
	"(*net/http.Server).Close",
	"(*net/http/httputil.ClientConn).Close",
	"(*net/http/httputil.ServerConn).Close",
	"(*net/rpc.Client).Close",
	"(*net/smtp.Client).Close",
	"(*net/textproto.Conn).Close",
	"(*os.File).Close",
	"(*os.Root).Close",
	"(*text/tabwriter.Writer).Flush",
	"(crypto/cipher.StreamWriter).Close",
	"(database/sql/driver.Conn).Close",
	"(database/sql/driver.Rows).Close",
	"(database/sql/driver.Stmt).Close",
	"(io.Closer).Close",
	"(io/fs.File).Close",
	"(net.Conn).Close",
	"(net.Listener).Close",
	"(net.PacketConn).Close",
	"(net/rpc.ClientCodec).Close",
	"(net/rpc.ServerCodec).Close",
	"fmt.Fprint",
	"fmt.Fprintf",
	"fmt.Fprintln",
	"fmt.Print",
	"fmt.Printf",
	"fmt.Println",
	"go/ast.Fprint",
	"go/ast.Print",
	"go/printer.Fprint",
	"os.Remove",
	"os.RemoveAll",
	"os.Setenv",
	"os.Unsetenv",
	"syscall.Close",
}
