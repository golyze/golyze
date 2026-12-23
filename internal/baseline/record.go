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

// document is a snapshot or an approval file. A key it does not know is an
// error: an approval that is passed over would look like none.
type document struct {
	// Violations maps entries to their number: in a snapshot all that are
	// allowed, in an approval file those it adds or, below zero, takes away.
	Violations map[string]int `yaml:"violations"`
}

// Record is the baseline of one module.
type Record struct {
	// Files, Dirs and Absent are what the record was read from, and the
	// places where more of it would be.
	Files  []File
	Dirs   []Dir
	Absent []string

	root string
	// snapshots is how many of Files are, before the approval files.
	snapshots  int
	violations map[Entry]int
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
func Load(root string) (*Record, error) {
	r := &Record{root: root, violations: map[Entry]int{}}
	snapshots, approvals := filepath.Join(root, dirName, baselineDir), filepath.Join(root, dirName, approvalsDir)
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
	entries, errs := make([]map[Entry]int, len(files)), make([]error, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, path := range files {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			var err error
			if r.Files[i], entries[i], err = read(path); err == nil && i < r.snapshots {
				err = checkSnapshot(filepath.Dir(path), snapshots, entries[i])
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", escape(path), err)
			}
		})
	}
	wg.Wait()
	for _, in := range entries {
		for e, n := range in {
			r.violations[e] += n
		}
	}
	for _, e := range slices.SortedFunc(maps.Keys(r.violations), compare) {
		// golyze would write it into one file, and could not read that.
		if n := r.violations[e]; n < -most || n > most {
			errs = append(errs, fmt.Errorf("%s: together, the files have the number %d for %q, and at most %d is allowed", escape(filepath.Join(root, dirName)), n, e, most))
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
	return fmt.Errorf("%s: golyze keeps the baseline in directories and regular files, and this is neither, such as a symbolic link", escape(path))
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
		case strings.ContainsFunc(e.Name(), unprintable):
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

func read(path string) (File, map[Entry]int, error) {
	f := File{Path: path}
	var err error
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
	entries := make(map[Entry]int, len(doc.Violations))
	for _, key := range slices.Sorted(maps.Keys(doc.Violations)) {
		e, err := ParseEntry(key)
		if err != nil {
			return f, nil, err
		}
		n := doc.Violations[key]
		if n < -most || n > most {
			return f, nil, fmt.Errorf("%q has the number %d, and at most %d is allowed", e, n, most)
		}
		entries[e] = n
	}
	return f, entries, nil
}

// checkSnapshot reports what `golyze baseline compact` never writes.
func checkSnapshot(dir, snapshots string, entries map[Entry]int) error {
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
				s = m[1] + strconv.Quote(m[2]) + " is unknown to this version of golyze"
			}
			te.Errors[i] = escape(s)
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
func (r *Record) Empty() bool { return len(r.violations) == 0 }

// Allowed is the number of violations that the record allows for an entry.
func (r *Record) Allowed(e Entry) int { return r.violations[e] }

// Grown is how many more violations of each rule the record allows in total
// than old did. A move adds nothing to it, whatever becomes of the old entry.
// What an entry lost is not taken off as far as gone has as many violations of
// it that the code no longer has: those left no room.
func (r *Record) Grown(old *Record, gone map[Entry]int) map[string]int {
	out := map[string]int{}
	for e, n := range r.violations {
		out[e.Rule] += n
	}
	for e, n := range old.violations {
		out[e.Rule] -= n
		if lost := n - r.violations[e]; lost > 0 {
			out[e.Rule] += min(lost, gone[e])
		}
	}
	return out
}

// Above returns what each entry has beyond the record, given the numbers in
// the code.
func (r *Record) Above(violations map[Entry]int) map[Entry]int {
	out := map[Entry]int{}
	for e, n := range violations {
		if more := n - r.Allowed(e); more > 0 {
			out[e] = more
		}
	}
	return out
}

// Fits returns an error when a file with these changes, or the record with it,
// would have a number that Load refuses.
func (r *Record) Fits(changes map[Entry]int) error {
	for _, e := range slices.SortedFunc(maps.Keys(changes), compare) {
		if n := changes[e]; n < -most || n > most {
			return fmt.Errorf("%q would have the number %d in the new file, and at most %d is allowed", e, n, most)
		}
		if n := r.Allowed(e) + changes[e]; n < -most || n > most {
			return fmt.Errorf("%q would have the number %d, and at most %d is allowed", e, n, most)
		}
	}
	return nil
}

// Approve adds a file to the module in root that allows more violations, and
// returns its path.
func Approve(root string, violations map[Entry]int) (string, error) {
	return create(root, format("Violations that `golyze baseline record` found in the code and allows.\n# <package directory>:<declaration>:<rule>: how many more", violations))
}

// format writes a document that parse reads, one entry a line.
func format(comment string, violations map[Entry]int) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\nviolations:\n", comment)
	for _, e := range slices.SortedFunc(maps.Keys(violations), compare) {
		fmt.Fprintf(&b, "  %s: %d\n", strconv.Quote(e.String()), violations[e])
	}
	return b.Bytes()
}

// create writes a new approval file with a random name, so that two branches that each
// add one never conflict. No check sees the names on other branches: of 10,000
// names with 48 bits, two are the same with a probability of 1 in 5 million.
func create(root string, data []byte) (_ string, err error) {
	defer func() {
		if err != nil {
			err = printable(err)
		}
	}()
	if err := InPlace(root); err != nil {
		return "", err
	}
	dir := filepath.Join(root, dirName, approvalsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for {
		id := make([]byte, 6)
		_, _ = rand.Read(id) // never fails
		path := filepath.Join(dir, hex.EncodeToString(id)+extension)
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
