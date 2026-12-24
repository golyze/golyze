package baseline

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/escape"
)

const (
	// dirName holds everything golyze commits, at the module root.
	dirName      = ".golyze"
	baselineDir  = "baseline"
	approvalsDir = "approvals"
	// snapshotName has an extension so that it is no package's directory.
	snapshotName = "snapshot.yaml"
	configDir    = "config"
	summaryName  = "summary.yaml"
	extension    = ".yaml"
	// most is for a number in a file, so that no sum overflows, after which a
	// negative number would allow anything, and for the sums.
	most = 1_000_000
)

// document is a snapshot or an approval file. A key it does not know is an
// error: an approval that is passed over would look like none.
type document struct {
	// Violations maps entries to their number: in a snapshot all that are
	// allowed, in an approval file those it adds or, below zero, takes away.
	Violations map[string]int `yaml:"violations"`
	// Suppressions does so for the comments that name the rule of the entry.
	Suppressions map[string]int `yaml:"suppressions"`
	// Summaries are configurations that are accepted as they are, by the path of
	// the golyze.yaml from the module's root. Config has what is accepted of one
	// besides, by configEntry: the lowest level of a rule, or that files are
	// ignored or the golyze.yaml is gone.
	Summaries map[string]config.Summary `yaml:"summaries"`
	Config    map[string]string         `yaml:"config"`
	// Rules has what is accepted of what the rules in the same directory detect: a
	// hash, by the key of a RulePart.
	Rules map[string]hashes `yaml:"rules"`
	// Renames has the new ID of each rule that was renamed.
	Renames Renames `yaml:"renames"`
	// At and Reason tell whoever reviews an approval where the code is, and
	// why it stays.
	At     string `yaml:"at"`
	Reason string `yaml:"reason"`
}

// Record is the baseline of one module.
type Record struct {
	// Files, Dirs and Absent are what the record was read from, and the
	// places where more of it would be.
	Files  []File
	Dirs   []Dir
	Absent []string
	// Around are the other records that cover the module, see LookAround.
	Around []*Record

	root string
	// snapshots is how many of Files `golyze baseline compact` writes, before
	// the approval files.
	snapshots int
	Counts
	configurations
	// reasons has those that the approval files with a place give for the
	// suppressions of an entry.
	reasons map[Entry][]string
	// gone is what Gone returns.
	gone    map[string]string
	renames Renames
}

// File is a file of a record as it was read.
type File struct {
	Path string
	Info fs.FileInfo // from before it was read
	Data []byte
}

// Dir is a directory of a record, as it was before its entries were read.
type Dir struct {
	Path string
	Info fs.FileInfo
}

// Load reads the baseline of the module in root. A module without one has an
// empty record.
func Load(root string) (*Record, error) { return loadWith(root, (*Record).unclear) }

// LoadLevels reads what Load does, but also a record that a rename left unclear, for
// the levels of the built-in rules in it. That the change made it clear since does not
// tell which rule had the rest at the time.
func LoadLevels(root string) (*Record, error) {
	return loadWith(root, func(*Record, []string, []content) error { return nil })
}

func loadWith(root string, unclear func(r *Record, paths []string, contents []content) error) (*Record, error) {
	r := &Record{root: root, Counts: Counts{map[Entry]int{}, map[Entry]int{}}, configurations: newConfigurations(), reasons: map[Entry][]string{}, renames: Renames{}}
	snapshots, approvals := filepath.Join(root, dirName, baselineDir), filepath.Join(root, dirName, approvalsDir)
	var files []string
	if err := r.list(snapshots, true, func(name string) bool { return name == snapshotName }, &files); err != nil {
		return nil, printable(err)
	}
	if err := r.list(filepath.Dir(r.summaryPath()), false, func(name string) bool { return name == summaryName }, &files); err != nil {
		return nil, printable(err)
	}
	r.snapshots = len(files)
	if err := r.list(approvals, false, func(name string) bool {
		return filepath.Ext(name) == extension && !strings.HasPrefix(name, ".")
	}, &files); err != nil {
		return nil, printable(err)
	}
	if len(r.Dirs) > 0 {
		if err := InPlace(root); err != nil {
			return nil, printable(err)
		}
	}
	// Each package has a snapshot, so a large module has hundreds.
	r.Files = make([]File, len(files))
	contents, errs := make([]content, len(files)), make([]error, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, path := range files {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			var err error
			if r.Files[i], contents[i], err = read(path); err == nil && i < r.snapshots {
				if path == r.summaryPath() {
					err = contents[i].checkSummary()
				} else {
					err = contents[i].checkSnapshot(filepath.Dir(path), snapshots)
				}
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", escape.Text(path), err)
			}
		})
	}
	wg.Wait()
	all := r.sections()
	for i, in := range contents {
		for j, s := range in.sections() {
			for e, n := range s.of {
				all[j].of[e] += n
			}
		}
		r.add(in.configurations)
		if in.reason != "" {
			for e := range in.Suppressions {
				r.reasons[e] = append(r.reasons[e], in.reason)
			}
		}
		if err := r.renames.add(in.renames); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", escape.Text(files[i]), printable(err)))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return r, err // the renames may lead nowhere
	}
	if err := unclear(r, files, contents); err != nil {
		return r, printable(err)
	}
	r.Rename(r.renames)
	r.findGone()
	for _, s := range all {
		for _, e := range slices.SortedFunc(maps.Keys(s.of), compare) {
			// golyze would write it into one file, and could not read that.
			if n := s.of[e]; n < -most || n > most {
				errs = append(errs, fmt.Errorf("%s: together, the files have the number %d for %q, and at most %d is allowed", escape.Text(filepath.Join(root, dirName)), n, e, most))
			}
		}
	}
	return r, errors.Join(errs...)
}

// InPlace returns an error when golyze would write the record of the module in
// root somewhere else, through a symbolic link.
func InPlace(root string) error {
	dir := filepath.Join(root, dirName)
	if info, err := os.Lstat(dir); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return linkError(dir)
	}
	return nil
}

func linkError(path string) error {
	return fmt.Errorf("%s: golyze keeps the baseline in directories and regular files, and this is neither, such as a symbolic link", escape.Text(path))
}

// list adds the files of dir that want names to files. A symbolic link is an
// error: git can commit one that leads out of the repository, where golyze would
// then write and remove files.
func (r *Record) list(dir string, below bool, want func(name string) bool, files *[]string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		r.Absent = append(r.Absent, dir)
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return linkError(dir)
	}
	in, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	r.Dirs = append(r.Dirs, Dir{dir, info})
	for _, e := range in {
		path := filepath.Join(dir, e.Name())
		switch {
		case escape.Needed(e.Name()):
			return fmt.Errorf("%s: the name has a character that cannot be printed", path)
		case !e.IsDir() && !e.Type().IsRegular():
			return linkError(path)
		case !e.IsDir() && want(e.Name()):
			*files = append(*files, path)
		// Skipped, an approval would look as if nobody had approved.
		case !e.IsDir() && filepath.Ext(e.Name()) == ".yml" && want(strings.TrimSuffix(e.Name(), ".yml")+extension):
			return fmt.Errorf("%s: golyze reads only %s files; rename it", path, extension)
		case e.IsDir() && below:
			if err := r.list(path, below, want, files); err != nil {
				return err
			}
		}
	}
	return nil
}

// content is what a file of a record says.
type content struct {
	Counts
	configurations
	reason  string // if the file approves one place
	renames Renames
}

func read(path string) (f File, c content, err error) {
	f.Path = path
	if f.Info, err = os.Stat(path); err != nil {
		return f, c, errors.Unwrap(err)
	}
	if f.Data, err = os.ReadFile(path); err != nil {
		return f, c, errors.Unwrap(err)
	}
	doc, err := parse(f.Data)
	if err != nil {
		return f, c, err
	}
	if c.Violations, err = readEntries(doc.Violations); err != nil {
		return f, c, err
	}
	if c.Suppressions, err = readEntries(doc.Suppressions); err != nil {
		return f, c, err
	}
	if doc.At != "" {
		c.reason = doc.Reason
	}
	if err := readRenames(doc.Renames); err != nil {
		return f, c, err
	}
	c.renames = doc.Renames
	c.configurations, err = readConfigurations(doc)
	return f, c, err
}

func readEntries(numbers map[string]int) (map[Entry]int, error) {
	entries := make(map[Entry]int, len(numbers))
	for _, key := range slices.Sorted(maps.Keys(numbers)) {
		e, err := ParseEntry(key)
		if err != nil {
			return nil, err
		}
		n := numbers[key]
		if n < -most || n > most {
			return nil, fmt.Errorf("%q has the number %d, and at most %d is allowed", e, n, most)
		}
		entries[e] = n
	}
	return entries, nil
}

// checkSummary and checkSnapshot report what `golyze baseline compact` never
// writes.
func (c content) checkSummary() error {
	if !c.empty() || len(c.renames) > 0 {
		return errors.New("this file is only for configurations")
	}
	return nil
}

func (c content) checkSnapshot(dir, snapshots string) error {
	if len(c.summaries)+len(c.accepted)+len(c.rules)+len(c.renames) > 0 {
		return fmt.Errorf("a snapshot has no configurations; they are in %s/%s", configDir, summaryName)
	}
	return errors.Join(checkEntries(dir, snapshots, c.Violations), checkEntries(dir, snapshots, c.Suppressions))
}

func checkEntries(dir, snapshots string, entries map[Entry]int) error {
	pkg, err := filepath.Rel(snapshots, dir)
	if err != nil {
		return err
	}
	for _, e := range slices.SortedFunc(maps.Keys(entries), compare) {
		if e.Dir != filepath.ToSlash(pkg) {
			return fmt.Errorf("%q is not of the package %s", e, filepath.ToSlash(pkg))
		}
		if entries[e] < 1 {
			return fmt.Errorf("%q has the number %d, and an entry has at least 1", e, entries[e])
		}
	}
	return nil
}

// unknownField is what yaml says of a key that is not in document.
var unknownField = regexp.MustCompile(`(?s)^(line \d+: field )(.*) not found in type (?:baseline\.document|config\.\w+)$`)

func parse(data []byte) (document, error) {
	var doc document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(&doc)
	if errors.Is(err, io.EOF) {
		return doc, errors.New("the file is empty")
	}
	// The decoder puts what is in the file into its errors, and joins them by lines.
	if te, ok := errors.AsType[*yaml.TypeError](err); ok {
		for i, s := range te.Errors {
			if m := unknownField.FindStringSubmatch(s); m != nil {
				s = m[1] + strconv.Quote(m[2]) + " is unknown to this version of golyze"
			}
			te.Errors[i] = escape.Text(s)
		}
		return doc, te
	}
	if err != nil {
		return doc, printable(err)
	}
	if err := dec.Decode(new(document)); !errors.Is(err, io.EOF) {
		return doc, errors.New("more than one YAML document")
	}
	return doc, nil
}

// Empty reports whether the record allows nothing.
func (r *Record) Empty() bool { return r.empty() && len(r.summaries)+len(r.accepted)+len(r.rules) == 0 }

// Allowed is the number of violations that the record allows for an entry.
func (r *Record) Allowed(e Entry) int { return r.Violations[e] }

// ApprovedFor returns the reasons that the approval files give for single ones of
// the suppressions of an entry.
func (r *Record) ApprovedFor(e Entry) []string { return r.reasons[e] }

// Grown is how many more violations of each rule the record allows in total
// than old did. A move adds nothing to it, whatever becomes of the old entry.
// What an entry lost is not taken off as far as gone has as many violations of
// it that the code no longer has: those left no room.
func (r *Record) Grown(old *Record, gone map[Entry]int) map[string]int {
	out := map[string]int{}
	for e, n := range r.Violations {
		out[e.Rule] += n
	}
	for e, n := range old.Violations {
		out[e.Rule] -= n
		if lost := n - r.Violations[e]; lost > 0 {
			out[e.Rule] += min(lost, gone[e])
		}
	}
	return out
}

// Above returns what each entry has beyond the record, given the numbers in
// the code.
func (r *Record) Above(found Counts) Counts {
	above := func(found, allowed map[Entry]int) map[Entry]int {
		out := map[Entry]int{}
		for e, n := range found {
			if more := n - allowed[e]; more > 0 {
				out[e] = more
			}
		}
		return out
	}
	return Counts{above(found.Violations, r.Violations), above(found.Suppressions, r.Suppressions)}
}

// Fits returns an error when a file with these changes, or the record with it,
// would have an entry or a number that Load refuses.
func (r *Record) Fits(changes Counts) error {
	had := r.sections()
	for i, s := range changes.sections() {
		for _, e := range slices.SortedFunc(maps.Keys(s.of), compare) {
			if _, err := ParseEntry(e.String()); err != nil {
				return err
			}
			if n := s.of[e]; n < -most || n > most {
				return fmt.Errorf("%q would have the number %d in the new file, and at most %d is allowed", e, n, most)
			}
			if n := had[i].of[e] + s.of[e]; n < -most || n > most {
				return fmt.Errorf("%q would have the number %d, and at most %d is allowed", e, n, most)
			}
		}
	}
	return nil
}

// Approve adds a file to the module in root that allows more, and accepts the
// configurations, by their paths from there, of which nil is one that is gone, and
// what the rules there detect, by the key of a RulePart. It returns the file's path.
func Approve(root string, more Counts, configs map[string]*config.Summary, rules map[string]string) (string, error) {
	var data []byte
	if what := more.kinds(); what != "" {
		data = format(strings.ToUpper(what[:1])+what[1:]+" that `golyze baseline record` found in the code and allows.\n# <package directory>:<declaration>:<rule>: how many more", more)
	}
	if len(configs) > 0 {
		data = append(data, "# Configurations that `golyze baseline record` found and accepts.\n"...)
		doc := document{Summaries: map[string]config.Summary{}, Config: map[string]string{}}
		for name, s := range configs {
			if s == nil {
				doc.Config[name] = removed
			} else {
				doc.Summaries[name] = *s
			}
		}
		more, err := formatConfigurations(doc)
		if err != nil {
			return "", err
		}
		data = append(data, more...)
	}
	if len(rules) > 0 {
		data = append(data, "# What the rules here detect, as `golyze baseline record` found it.\n"+writeRules(each(rules))...)
	}
	if _, err := parse(data); err != nil {
		return "", err
	}
	return create(root, data)
}

// ApproveSuppression adds a file to the module in root that allows one more
// suppression of an entry. at says where it is, and reason why it stays.
func ApproveSuppression(root string, e Entry, at, reason string) (string, error) {
	data := format("A suppression that `golyze approve` allows.\n# <package directory>:<declaration>:<rule>: how many more", Counts{Suppressions: map[Entry]int{e: 1}})
	data = fmt.Appendf(data, "at: %s\nreason: %s\n", strconv.Quote(at), strconv.Quote(reason))
	if _, err := parse(data); err != nil {
		return "", err
	}
	return create(root, data)
}

// format writes a document that parse reads, one entry a line.
func format(comment string, counts Counts) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n", comment)
	for _, s := range counts.sections() {
		if len(s.of) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", s.name)
		for _, e := range slices.SortedFunc(maps.Keys(s.of), compare) {
			fmt.Fprintf(&b, "  %s: %d\n", strconv.Quote(e.String()), s.of[e])
		}
	}
	return b.Bytes()
}

// newPath is that of a new file under sub. Its name is random, so that two branches
// that each add one never conflict. No check sees the names on other branches: of
// 10,000 names with 48 bits, two are the same with a probability of 1 in 5 million.
func newPath(root, sub string) string {
	id := make([]byte, 6)
	_, _ = rand.Read(id) // never fails
	return namedPath(root, sub, id)
}

func namedPath(root, sub string, id []byte) string {
	return filepath.Join(root, dirName, sub, hex.EncodeToString(id)+extension)
}

// create writes a new approval file.
func create(root string, data []byte) (_ string, err error) {
	defer func() {
		if err != nil {
			err = printable(err)
		}
	}()
	if err := InPlace(root); err != nil {
		return "", err
	}
	doc, err := parse(data)
	if err != nil {
		return "", err
	}
	if err := renamedAway(root, doc); err != nil {
		return "", err
	}
	return createIn(root, approvalsDir, data)
}

// createIn writes a new file under a directory of the .golyze of root.
func createIn(root, sub string, data []byte) (string, error) {
	if err := InPlace(root); err != nil {
		return "", err
	}
	dir := filepath.Join(root, dirName, sub)
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return "", linkError(dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for {
		path := newPath(root, sub)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			return "", errors.Join(err, os.Remove(path))
		}
		return path, nil
	}
}
