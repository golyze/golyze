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

	"github.com/golyze/golyze/internal/escape"
)

const (
	// dirName holds everything golyze commits, at the module root.
	dirName      = ".golyze"
	baselineDir  = "baseline"
	approvalsDir = "approvals"
	// snapshotName has an extension so that it is no package's directory.
	snapshotName = "snapshot.yaml"
	extension    = ".yaml"
	// most is for a number in a file, so that no sum overflows, after which a
	// negative number would allow anything, and for the sums.
	most = 1_000_000
)

// document is a snapshot or a file in approvalsDir. A key it does not know is an
// error: a file that is passed over would look like none.
type document struct {
	// Violations maps entries to their number: in a snapshot all that are
	// allowed, in the other files those that it adds or, below zero, takes away.
	Violations map[string]int `yaml:"violations"`
}

// What the files of an older golyze can have besides: a directory, and the
// sections of a file.
const oldConfigDir = "config"

var oldSections = []string{"suppressions", "summaries", "config", "rules", "renames", "at", "reason"}

// OldError tells of a record that an older golyze wrote, in a form that is not read
// any more.
type OldError struct{ root, what string }

func (e *OldError) Error() string {
	in := func(name string) string { return escape.Text(filepath.Join(e.root, dirName, name)) }
	return fmt.Sprintf("%s, which golyze no longer reads: delete %s, %s and %s, and record the violations again with golyze baseline record", e.what, in(approvalsDir), in(baselineDir), in(oldConfigDir))
}

// Counts are the numbers of violations, by entry.
type Counts map[Entry]int

// Total returns the sum.
func (c Counts) Total() int {
	n := 0
	for _, m := range c {
		n += m
	}
	return n
}

// Record is the baseline of one module.
type Record struct {
	// Files, Dirs and Absent are what the record was read from, and the
	// places where more of it would be.
	Files  []File
	Dirs   []Dir
	Absent []string
	// Violations are the allowed ones.
	Violations Counts

	root string
	// snapshots is how many of Files `golyze baseline compact` writes, before
	// the others.
	snapshots int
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
// empty record. An OldError tells that the record is in a form of before.
func Load(root string) (*Record, error) {
	r := &Record{root: root, Violations: Counts{}}
	snapshots, approvals, old := filepath.Join(root, dirName, baselineDir), filepath.Join(root, dirName, approvalsDir), filepath.Join(root, dirName, oldConfigDir)
	if _, err := os.Lstat(old); err == nil {
		return nil, &OldError{root, escape.Text(old) + " is from an older version of golyze"}
	}
	r.Absent = append(r.Absent, old)
	var files []string
	if err := r.list(snapshots, true, func(name string) bool { return name == snapshotName }, &files); err != nil {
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
	contents, errs := make([]Counts, len(files)), make([]error, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, path := range files {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			var err error
			if r.Files[i], contents[i], err = read(path); err == nil && i < r.snapshots {
				err = checkSnapshot(filepath.Dir(path), snapshots, contents[i])
			}
			if section, ok := errors.AsType[oldSection](err); ok {
				errs[i] = &OldError{root, fmt.Sprintf("%s has %q, from an older version of golyze", escape.Text(path), string(section))}
			} else if err != nil {
				errs[i] = fmt.Errorf("%s: %w", escape.Text(path), err)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if old, ok := errors.AsType[*OldError](err); ok {
			return nil, old // the same for every file
		}
	}
	for _, in := range contents {
		for e, n := range in {
			r.Violations[e] += n
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, e := range slices.SortedFunc(maps.Keys(r.Violations), compare) {
		// golyze would write it into one file, and could not read that.
		if n := r.Violations[e]; n < -most || n > most {
			errs = append(errs, fmt.Errorf("%s: together, the files have the number %d for %q, and at most %d is allowed", escape.Text(filepath.Join(root, dirName)), n, e, most))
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
		// Skipped, a file would look as if nothing were recorded.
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

func read(path string) (f File, violations Counts, err error) {
	f.Path = path
	if f.Info, err = os.Stat(path); err != nil {
		return f, nil, errors.Unwrap(err)
	}
	if f.Data, err = os.ReadFile(path); err != nil {
		return f, nil, errors.Unwrap(err)
	}
	doc, err := parse(f.Data)
	if err != nil {
		return f, nil, err
	}
	violations, err = readEntries(doc.Violations)
	return f, violations, err
}

func readEntries(numbers map[string]int) (Counts, error) {
	entries := make(Counts, len(numbers))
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

// checkSnapshot reports what `golyze baseline compact` never writes.
func checkSnapshot(dir, snapshots string, entries Counts) error {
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

// oldSection is one of oldSections in a file.
type oldSection string

func (s oldSection) Error() string { return string(s) }

// unknownField is what yaml says of a key that is not in document.
var unknownField = regexp.MustCompile(`(?s)^(line \d+: field )(.*) not found in type baseline\.document$`)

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
				if slices.Contains(oldSections, m[2]) {
					return doc, oldSection(m[2])
				}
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
func (r *Record) Empty() bool { return len(r.Violations) == 0 }

// Grown is how many more violations of each rule the record allows in total
// than old did. A move adds nothing to it, whatever becomes of the old entry.
// What an entry lost is not taken off as far as gone has as many violations of
// it that the code no longer has: those left no room.
func (r *Record) Grown(old *Record, gone Counts) map[string]int {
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
	out := Counts{}
	for e, n := range found {
		if more := n - r.Violations[e]; more > 0 {
			out[e] = more
		}
	}
	return out
}

// Fits returns an error when a file with these changes, or the record with it,
// would have an entry or a number that Load refuses.
func (r *Record) Fits(changes Counts) error {
	for _, e := range slices.SortedFunc(maps.Keys(changes), compare) {
		if _, err := ParseEntry(e.String()); err != nil {
			return err
		}
		if n := changes[e]; n < -most || n > most {
			return fmt.Errorf("%q would have the number %d in the new file, and at most %d is allowed", e, n, most)
		}
		if n := r.Violations[e] + changes[e]; n < -most || n > most {
			return fmt.Errorf("%q would have the number %d, and at most %d is allowed", e, n, most)
		}
	}
	return nil
}

// Add adds a file to the module in root that allows more violations, and returns
// its path.
func Add(root string, more Counts) (string, error) {
	return create(root, format("Violations that `golyze baseline record` found in the code.\n# <package directory>:<declaration>:<rule>: how many more", more))
}

// format writes a document that parse reads, one entry a line.
func format(comment string, violations Counts) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\nviolations:\n", comment)
	for _, e := range slices.SortedFunc(maps.Keys(violations), compare) {
		fmt.Fprintf(&b, "  %s: %d\n", strconv.Quote(e.String()), violations[e])
	}
	return b.Bytes()
}

// newPath is that of a new file under sub. Its name is random, so that two branches
// that each add one never conflict. No check sees the names on other branches: of
// 10,000 names with 48 bits, two are the same with a probability of 1 in 5 million.
func newPath(root, sub string) string {
	id := make([]byte, 6)
	_, _ = rand.Read(id) // never fails
	return filepath.Join(root, dirName, sub, hex.EncodeToString(id)+extension)
}

// create writes a new file that is added to the snapshots.
func create(root string, data []byte) (string, error) {
	path, err := "", InPlace(root)
	if err == nil {
		_, err = parse(data)
	}
	if err == nil {
		path, err = createIn(root, approvalsDir, data)
	}
	if err != nil {
		return "", printable(err)
	}
	return path, nil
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
