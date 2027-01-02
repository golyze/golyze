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
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/yamldoc"
)

const (
	// dirName holds everything golyze commits, at the module root.
	dirName     = ".golyze"
	baselineDir = "baseline"
	extension   = ".yaml"
	// most is for a number in a file, so that no sum overflows, after which a
	// negative number would allow anything.
	most = 1_000_000
)

// oldDirs are where an older golyze put what this one does not read.
var oldDirs = []string{"approvals", "config"}

// oldSections are the keys that a file of an older golyze can have at its top.
var oldSections = []string{"violations", "suppressions", "summaries", "config", "rules", "renames", "at", "reason"}

// OldError tells of a record that an older golyze wrote, in a form that is not read
// any more.
type OldError struct{ root, what string }

func (e *OldError) Error() string {
	var dirs []string
	for _, name := range append([]string{baselineDir}, oldDirs...) {
		if path := filepath.Join(e.root, dirName, name); exists(path) {
			dirs = append(dirs, escape.Text(path))
		}
	}
	return fmt.Sprintf("%s is from an older version of golyze: delete %s, and run golyze baseline update", e.what, strings.Join(dirs, " and "))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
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
	// Conflicts are the files in the conflict of a merge, for LoadInConflict.
	// Violations has none of their rules until Resolve.
	Conflicts []string

	root string
}

// File is the file of a rule as it was read.
type File struct {
	Path, Rule string
	Info       fs.FileInfo // from before it was read
	Data       []byte
	conflict   bool
}

// Dir is a directory of a record, as it was before its entries were read.
type Dir struct {
	Path string
	Info fs.FileInfo
}

// Load reads the baseline of the module in root. A module without one has an
// empty record. An OldError tells that the record is in a form of before.
func Load(root string) (*Record, error) {
	r, err := loadFiles(root)
	if err != nil {
		return nil, err
	}
	return r, r.parse()
}

// LoadInConflict is Load while files of the record are in conflict: those with
// conflict markers, and unmerged ones by their names from Path, with slashes, which
// can be gone.
func LoadInConflict(root string, unmerged []string) (*Record, error) {
	r, err := loadFiles(root)
	if err != nil {
		return nil, err
	}
	for _, name := range unmerged {
		if isRead(path.Base(name)) {
			r.Conflicts = append(r.Conflicts, filepath.Join(Path(root), filepath.FromSlash(name)))
		}
	}
	for i := range r.Files {
		f := &r.Files[i]
		if hasConflict(f.Data) && !slices.Contains(r.Conflicts, f.Path) {
			r.Conflicts = append(r.Conflicts, f.Path)
		}
		f.conflict = slices.Contains(r.Conflicts, f.Path)
	}
	slices.Sort(r.Conflicts)
	return r, r.parse()
}

// Resolve takes the numbers of the files in conflict from another record of the
// module, that of the code before the change.
func (r *Record) Resolve(before Counts) error {
	for _, path := range r.Conflicts {
		rule, err := r.RuleOf(path)
		if err != nil {
			return fmt.Errorf("%s: %w", escape.Text(path), err)
		}
		maps.Copy(r.Violations, entriesOf(before, rule))
	}
	return nil
}

// loadFiles reads the files of a record without what is in them.
func loadFiles(root string) (*Record, error) {
	r := &Record{root: root, Violations: Counts{}}
	for _, name := range oldDirs {
		var files []string
		dir := filepath.Join(root, dirName, name)
		if err := r.list(dir, false, func(string) bool { return true }, &files); err != nil {
			return nil, printable(err)
		}
		if len(files) > 0 {
			return nil, &OldError{root, escape.Text(dir)}
		}
	}
	var files []string
	if err := r.list(Path(root), true, isRead, &files); err != nil {
		return nil, printable(err)
	}
	if len(r.Dirs) > 0 {
		if err := InPlace(root); err != nil {
			return nil, printable(err)
		}
	}
	r.Files = make([]File, len(files))
	errs := make([]error, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, path := range files {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			r.Files[i], errs[i] = read(path)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return r, nil
}

// At returns the record that a module in root had with these files, by their names
// from Path, with slashes.
func At(root string, files map[string][]byte) (*Record, error) {
	r := &Record{root: root, Violations: Counts{}}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if isRead(path.Base(name)) {
			r.Files = append(r.Files, File{Path: filepath.Join(Path(root), filepath.FromSlash(name)), Data: files[name]})
		}
	}
	return r, r.parse()
}

// isRead reports whether golyze reads a file below .golyze by its name. Editors and
// systems leave others there, such as the ._printf.yaml of macOS.
func isRead(name string) bool {
	return filepath.Ext(name) == extension && !strings.HasPrefix(name, ".")
}

// Path returns the directory with the record of the module in root.
func Path(root string) string { return filepath.Join(root, dirName, baselineDir) }

// parse reads the entries out of Files.
func (r *Record) parse() error {
	var errs []error
	for i := range r.Files {
		f := &r.Files[i]
		var entries Counts
		var err error
		if !f.conflict {
			entries, err = parse(f.Data)
		}
		if _, ok := errors.AsType[oldSection](err); ok {
			return &OldError{r.root, escape.Text(f.Path)}
		}
		if conflict := errors.Is(err, errConflict); conflict || err == nil {
			f.Rule, err = r.RuleOf(f.Path)
			if conflict && err == nil {
				err = ConflictOf(f.Rule)
			}
		}
		if err != nil {
			errs = append(errs, &fileError{escape.Text(f.Path), err})
			continue
		}
		for e, n := range entries {
			e.Rule = f.Rule
			r.Violations[e] = n
		}
	}
	return errors.Join(errs...)
}

// RuleOf returns the rule that a file is about.
func (r *Record) RuleOf(file string) (string, error) {
	rel, err := filepath.Rel(Path(r.root), file)
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(filepath.ToSlash(rel), extension)
	if linter, check, _ := strings.Cut(id, "/"); linter == "" || check == "" {
		return "", errors.New("the name is no rule ID, such as govet/printf.yaml")
	}
	return id, nil
}

// FileOf returns the file of a rule, which need not be there.
func (r *Record) FileOf(rule string) string {
	return filepath.Join(Path(r.root), filepath.FromSlash(rule)+extension)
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

func read(path string) (f File, err error) {
	f.Path = path
	if f.Info, err = os.Stat(path); err == nil {
		f.Data, err = os.ReadFile(path)
	}
	if err != nil {
		return f, fmt.Errorf("%s: %w", escape.Text(path), errors.Unwrap(err))
	}
	return f, nil
}

// oldSection is one of oldSections in a file.
type oldSection string

func (s oldSection) Error() string { return string(s) }

var errConflict = errors.New("the file has the conflict of a merge")

// HowToResolveUnknown is what resolves the conflict in the file of a rule that this
// golyze does not have.
const HowToResolveUnknown = "use a version that has it, or, if golyze removed the rule, remove the file with git rm"

// ConflictOf returns the error for a file of a rule that is in the conflict of a merge.
func ConflictOf(rule string) error {
	if _, err := linters.Lookup(rule); err != nil && !IsLocal(rule) {
		return fmt.Errorf("%w, and this golyze has no such rule: %s", errConflict, HowToResolveUnknown)
	}
	return &ConflictError{}
}

// ConflictError is that of a conflict which golyze baseline update resolves.
type ConflictError struct {
	base string // for --base
}

func (e *ConflictError) Error() string {
	command := UpdateCommand()
	if e.base != "" {
		command = command.Set("--base", e.base)
	}
	return fmt.Sprintf("%v: run %s in its module without paths or --rules, which resolves it", errConflict, command.Raw())
}

// fileError names the file of an error. The text of fmt.Errorf would not have what
// ResolveWith changes.
type fileError struct {
	path string
	err  error
}

func (e *fileError) Error() string { return e.path + ": " + e.err.Error() }
func (e *fileError) Unwrap() error { return e.err }

// ResolveWith gives the command in each ConflictError of err a --base.
func ResolveWith(err error, base string) {
	switch e := err.(type) {
	case *ConflictError:
		e.base = base
	case interface{ Unwrap() error }:
		ResolveWith(e.Unwrap(), base)
	case interface{ Unwrap() []error }:
		for _, err := range e.Unwrap() {
			ResolveWith(err, base)
		}
	}
}

// IsLocal reports whether a rule that does not exist is gone for good. The rules of the
// repository are in the same commit as the record. One of golyze itself can also be of
// a newer version, whose record this one must not lose.
func IsLocal(rule string) bool { return strings.HasPrefix(rule, "local/") }

func hasConflict(data []byte) bool {
	return bytes.HasPrefix(data, []byte("<<<<<<< ")) || bytes.Contains(data, []byte("\n<<<<<<< "))
}

// parse reads the file of a rule. Its entries have no rule.
func parse(data []byte) (Counts, error) {
	if hasConflict(data) {
		return nil, errConflict
	}
	dec := yamldoc.NewDecoder(data)
	doc, err := dec.Tree()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("the file is empty")
	}
	if err != nil {
		return nil, printable(err)
	}
	if _, err := dec.Tree(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one YAML document")
	}
	if top := doc.Content[0]; top.Kind == yaml.MappingNode {
		for i := 0; i < len(top.Content); i += 2 {
			if key := top.Content[i].Value; slices.Contains(oldSections, key) {
				return nil, oldSection(key)
			}
		}
	}
	var numbers map[string]int
	if err := doc.Decode(&numbers); err != nil {
		// The decoder puts what is in the file into its errors, and joins them by lines.
		if te, ok := errors.AsType[*yaml.TypeError](err); ok {
			for i, s := range te.Errors {
				te.Errors[i] = escape.Text(s)
			}
			return nil, te
		}
		return nil, printable(err)
	}
	entries := make(Counts, len(numbers))
	for _, key := range slices.Sorted(maps.Keys(numbers)) {
		e, err := parseKey(key)
		if err != nil {
			return nil, err
		}
		n := numbers[key]
		if n < 1 || n > most {
			return nil, fmt.Errorf(`"%s" has the number %d, and it must be from 1 to %d`, escape.Text(e.String()), n, most)
		}
		entries[e] = n
	}
	return entries, nil
}

// Empty reports whether the record allows nothing.
func (r *Record) Empty() bool { return len(r.Violations) == 0 }

// Totals returns the number of violations of each rule.
func (c Counts) Totals() map[string]int {
	out := map[string]int{}
	for e, n := range c {
		out[e.Rule] += n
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

// format writes the file of a rule, one entry a line.
func format(violations Counts) []byte {
	var b bytes.Buffer
	for _, e := range slices.SortedFunc(maps.Keys(violations), compare) {
		b.WriteString(Line(e, violations[e]) + "\n")
	}
	return b.Bytes()
}

// longestKey is how many characters a key can have in YAML without a ? in front.
const longestKey = 1024

// Line returns the line of an entry in the file of its rule. One with a very long name
// takes two, since YAML has no form for it on one.
func Line(e Entry, n int) string {
	e.Rule = ""
	key := strconv.Quote(e.String())
	if utf8.RuneCountInString(key) > longestKey {
		return fmt.Sprintf("? %s\n: %d", key, n)
	}
	return fmt.Sprintf("%s: %d", key, n)
}

// createIn writes a new file with a random name under a directory of the .golyze of root.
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
		// The name is random, so that two branches that each add a file never conflict.
		// No check sees the names on other branches: of 10,000 names with 48 bits, two
		// are the same with a probability of 1 in 5 million.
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
