package doctest

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/licensecheck"
)

const (
	updateLicenses = "go test ./internal/doctest -run TestThirdPartyLicenses -update"
	golyzeModule   = "github.com/golyze/golyze"
	copiesDir      = "internal/third_party"
)

// allowedLicenses are the licenses, by their names in licensecheck, of code
// that may be distributed as part of a GPL-3.0-only program.
var allowedLicenses = map[string]bool{
	"Apache-2.0":       true,
	"BSD-2-Clause":     true,
	"BSD-3-Clause":     true,
	"GPL-3.0":          true,
	"GPL-3.0-or-later": true,
	"MIT":              true,
	"MPL-2.0":          true,
	"Unlicense":        true,
}

// readLicenses are license files that licensecheck does not know and a person
// has read, by the SHA-256 of their text, so that a changed text is read again.
var readLicenses = map[string]string{
	"01c266bced4a434da0051174d6bee16a4c82cf634e2679b6155d40d75012390f": "go-check-sumtype's COPYING, which offers the UNLICENSE and LICENSE-MIT next to it",
}

// component is a module or a copy whose code is in the golyze binary.
type component struct {
	name    string
	files   []licenseFile
	sources []string // Go files, read only for a notice under MPL-2.0
}

type licenseFile struct {
	path string // under the component's directory, with slashes
	text string
}

func TestThirdPartyLicenses(t *testing.T) {
	modules, err := linkedModules()
	if err != nil {
		t.Fatal(err)
	}
	copies, err := copiedCode()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range slices.Concat(modules, copies) {
		for _, problem := range c.problems() {
			t.Error(problem)
		}
	}
	if t.Failed() {
		return
	}

	path := filepath.Join(root, "docs", "third-party-licenses.md")
	want := licensesPage(modules, copies)
	if *update {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatalf("docs/third-party-licenses.md is missing. Write it and commit it:\n\t%s", updateLicenses)
	}
	if string(got) != want {
		listed := listedNames(string(got))
		for _, c := range slices.Concat(modules, copies) {
			if !listed[c.name] {
				t.Errorf("%s is not in docs/third-party-licenses.md", c.name)
			}
			delete(listed, c.name)
		}
		for _, name := range slices.Sorted(maps.Keys(listed)) {
			t.Errorf("%s is in docs/third-party-licenses.md, but golyze no longer contains it", name)
		}
		t.Errorf("docs/third-party-licenses.md does not match the code golyze contains. Write it again and commit it:\n\t%s", updateLicenses)
	}
}

func TestLicenseProblems(t *testing.T) {
	// licensecheck takes these addresses for the licenses.
	const (
		agpl = "https://www.gnu.org/licenses/agpl.txt\n"
		mit  = "https://www.opensource.org/licenses/mit\n"
		mpl  = "https://opensource.org/licenses/mpl-2.0\n"
	)
	secondary := filepath.Join(t.TempDir(), "secondary.go")
	write(t, secondary, "// This Source Code Form is \"Incompatible With Secondary Licenses\", as\n// defined by the Mozilla Public License, v. 2.0.\n\npackage p\n")
	plain := filepath.Join(t.TempDir(), "plain.go")
	write(t, plain, "package p\n")
	for _, tt := range []struct {
		name    string
		files   []licenseFile
		sources []string
		want    string // "" for no problem
	}{
		{name: "allowed", files: []licenseFile{{"LICENSE", mit}}},
		{name: "notice", files: []licenseFile{{"LICENSE", mit}, {"NOTICE", "This product includes software."}}},
		{name: "disallowed", files: []licenseFile{{"LICENSE", agpl}}, want: "AGPL-3.0"},
		{name: "disallowed beside allowed", files: []licenseFile{{"LICENSE", mit}, {"sub/LICENSE", agpl}}, want: "sub/LICENSE"},
		{name: "unknown", files: []licenseFile{{"LICENSE", "You may use this on Sundays."}}, want: "cannot tell"},
		{name: "mostly unknown", files: []licenseFile{{"LICENSE", mit + strings.Repeat("You may use this on Sundays. ", 100)}}, want: "cannot tell"},
		{name: "no file", want: "no license file"},
		{name: "only a notice", files: []licenseFile{{"NOTICE", "This product includes software."}}, want: "no license file"},
		{name: "MPL", files: []licenseFile{{"LICENSE", mpl}}, sources: []string{plain}},
		{name: "MPL without secondary licenses", files: []licenseFile{{"LICENSE", mpl}}, sources: []string{plain, secondary}, want: "secondary.go"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Join(component{name: "example.com/dep", files: tt.files, sources: tt.sources}.problems(), "\n")
			if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if got != "" && !strings.Contains(got, "example.com/dep") {
				t.Errorf("%q does not name the dependency", got)
			}
		})
	}
}

// problems says why the component may not be part of golyze, and what to do.
func (c component) problems() []string {
	var out []string
	remove := fmt.Sprintf("remove the dependency (go mod why -m %s shows what needs it)", c.name)
	if strings.HasPrefix(c.name, copiesDir) {
		remove = "remove the copy"
	}
	licensed := false
	for _, f := range c.files {
		if f.notice() {
			continue
		}
		licensed = true
		ids, known := f.licenses()
		if !known {
			out = append(out, fmt.Sprintf("%s: licensecheck cannot tell the license in %s. Read it. If GPL-3.0-only code can be distributed with it, add its SHA-256, %s, to readLicenses in internal/doctest/licenses_test.go. Otherwise, %s.", c.name, f.path, f.sum(), remove))
		}
		for _, id := range ids {
			if !allowedLicenses[id] {
				out = append(out, fmt.Sprintf("%s: %s has the license %s, which golyze does not allow yet. If GPL-3.0-only code can be distributed with that license, add it to allowedLicenses in internal/doctest/licenses_test.go. Otherwise, %s.", c.name, f.path, id, remove))
			}
		}
		if !slices.Contains(ids, "MPL-2.0") {
			continue
		}
		for _, path := range c.sources {
			src, err := os.ReadFile(path)
			if err != nil {
				out = append(out, fmt.Sprintf("%s: %v", c.name, err))
			} else if bytes.Contains(src, []byte("Incompatible With Secondary Licenses")) {
				out = append(out, fmt.Sprintf("%s: %s says that its MPL-2.0 code cannot be combined with the GPL, so %s.", c.name, path, remove))
			}
		}
	}
	if !licensed {
		out = append(out, fmt.Sprintf("%s has no license file, so nothing shows that golyze may distribute it. Ask upstream to add one, or %s.", c.name, remove))
	}
	return out
}

func (f licenseFile) notice() bool {
	return strings.Contains(strings.ToLower(filepath.Base(f.path)), "notice")
}

func (f licenseFile) sum() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(f.text)))
}

// licenses returns the licenses in the file, and whether they are all it holds.
func (f licenseFile) licenses() (ids []string, known bool) {
	if readLicenses[f.sum()] != "" {
		return nil, true
	}
	found := licensecheck.Scan([]byte(f.text))
	for _, m := range found.Match {
		if !slices.Contains(ids, m.ID) {
			ids = append(ids, m.ID)
		}
	}
	// pkg.go.dev asks for the same share. What is left over in the files of
	// today is a heading, a copyright line or a sentence of introduction.
	return ids, len(ids) > 0 && found.Percent >= 75
}

// linkedModules returns the standard library and the modules that cmd/golyze
// links on any of the systems golyze is for.
func linkedModules() ([]component, error) {
	type pkg struct {
		Dir      string
		GoFiles  []string
		CgoFiles []string
		Module   *struct{ Path, Dir string }
	}
	systems := []string{"darwin", "linux", "windows"}
	lists := make([][]pkg, len(systems))
	errs := make([]error, len(systems))
	var wg sync.WaitGroup
	for i, goos := range systems {
		wg.Go(func() {
			out, err := goCommand([]string{"GOOS=" + goos}, "list", "-deps", "-json=Dir,GoFiles,CgoFiles,Module", "./cmd/golyze")
			if err != nil {
				errs[i] = err
				return
			}
			for dec := json.NewDecoder(bytes.NewReader(out)); ; {
				var p pkg
				if err := dec.Decode(&p); errors.Is(err, io.EOF) {
					return
				} else if err != nil {
					errs[i] = err
					return
				}
				lists[i] = append(lists[i], p)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	goroot, err := goCommand(nil, "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	std := component{name: "Go standard library"}
	if err := std.read(strings.TrimSpace(string(goroot)), "."); err != nil {
		return nil, err
	}
	byName := map[string]*component{}
	seen := map[string]bool{}
	for _, p := range slices.Concat(lists...) {
		if p.Module == nil || p.Module.Path == golyzeModule || strings.HasPrefix(p.Module.Path, golyzeModule+"/") {
			continue
		}
		c := byName[p.Module.Path]
		if c == nil {
			c = &component{name: p.Module.Path}
			byName[c.name] = c
		}
		for _, name := range slices.Concat(p.GoFiles, p.CgoFiles) {
			if path := filepath.Join(p.Dir, name); !seen[path] {
				seen[path] = true
				c.sources = append(c.sources, path)
			}
		}
		// A package can have a license of its own, in addition to its module's.
		for dir := p.Dir; !seen[dir]; dir = filepath.Dir(dir) {
			seen[dir] = true
			rel, err := filepath.Rel(p.Module.Dir, dir)
			if err != nil {
				return nil, err
			}
			if err := c.read(p.Module.Dir, rel); err != nil {
				return nil, err
			}
			if rel == "." {
				break
			}
		}
	}
	return append([]component{std}, sorted(byName)...), nil
}

// copiedCode returns the copies of other projects' code in the repository.
func copiedCode() ([]component, error) {
	dirs, err := os.ReadDir(filepath.Join(root, copiesDir))
	if err != nil {
		return nil, err
	}
	byName := map[string]*component{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		c := &component{name: copiesDir + "/" + d.Name()}
		dir := filepath.Join(root, copiesDir, d.Name())
		err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() {
				if filepath.Ext(path) == ".go" {
					c.sources = append(c.sources, path)
				}
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			return c.read(dir, rel)
		})
		if err != nil {
			return nil, err
		}
		byName[c.name] = c
	}
	return sorted(byName), nil
}

func sorted(byName map[string]*component) []component {
	var out []component
	for _, c := range byName {
		slices.SortFunc(c.files, func(a, b licenseFile) int { return cmp.Compare(a.path, b.path) })
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b component) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.name, b.name))
	})
	return out
}

var licenseName = regexp.MustCompile(`(?i)licen[cs]e|copying|copyright|notice|third[-_]?party`)

// read adds the license files directly in rel, a directory under dir.
func (c *component) read(dir, rel string) error {
	entries, err := os.ReadDir(filepath.Join(dir, rel))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) == ".go" || !licenseName.MatchString(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, rel, e.Name()))
		if err != nil {
			return err
		}
		path := filepath.ToSlash(filepath.Join(rel, e.Name()))
		c.files = append(c.files, licenseFile{path, strings.ReplaceAll(string(data), "\r\n", "\n")})
	}
	return nil
}

func goCommand(env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, stderr.Bytes())
	}
	return out, nil
}

const licensesIntro = `# Third-party licenses

golyze is licensed under [GPL-3.0-only](../LICENSE). It contains the code of other projects, which stays under their own licenses. This page lists that code with its license texts and notices. ` + "`go.mod`" + ` has the versions of the modules, and [copies.yaml](../internal/upstream/copies.yaml) those of the copies.

`

// licensesPage is the text of docs/third-party-licenses.md. Versions are left
// out so that an update of a dependency does not change the page.
func licensesPage(modules, copies []component) string {
	var out strings.Builder
	fmt.Fprintf(&out, "<!-- Generated, do not edit: %s -->\n\n", updateLicenses)
	out.WriteString(licensesIntro)
	out.WriteString("## Modules\n\nWhat `cmd/golyze` links on Linux, macOS and Windows.\n\n| Module | License |\n|---|---|\n")
	for _, c := range modules {
		fmt.Fprintf(&out, "| %s | %s |\n", c.name, c.licenses())
	}
	out.WriteString("\n## Copies in the repository\n\nThe README.md or GOLYZE.md of each copy names its origin and what golyze changed.\n\n| Copy | License |\n|---|---|\n")
	for _, c := range copies {
		fmt.Fprintf(&out, "| [%s](../%[1]s) | %s |\n", c.name, c.licenses())
	}

	out.WriteString("\n## Texts\n\nEach text follows the files that hold it.\n")
	type held struct {
		text string
		by   []string
	}
	var texts []*held
	// Many files hold the same words with other line breaks.
	byWords := map[string]*held{}
	for _, c := range slices.Concat(modules, copies) {
		for _, f := range c.files {
			words := strings.Join(strings.Fields(f.text), " ")
			if byWords[words] == nil {
				byWords[words] = &held{text: strings.Trim(f.text, "\n")}
				texts = append(texts, byWords[words])
			}
			byWords[words].by = append(byWords[words].by, c.name+": "+f.path)
		}
	}
	for _, h := range texts {
		out.WriteString("\n")
		for _, holder := range h.by {
			fmt.Fprintf(&out, "- %s\n", holder)
		}
		fmt.Fprintf(&out, "\n```text\n%s\n```\n", h.text)
	}
	return out.String()
}

func (c component) licenses() string {
	var all []string
	for _, f := range c.files {
		if f.notice() {
			continue
		}
		ids, _ := f.licenses()
		all = append(all, ids...)
	}
	// The text of the GPL ends with an example notice that says "or later".
	if slices.Contains(all, "GPL-3.0") {
		all = slices.DeleteFunc(all, func(id string) bool { return id == "GPL-3.0-or-later" })
	}
	slices.Sort(all)
	return strings.Join(slices.Compact(all), ", ")
}

var listedRow = regexp.MustCompile(`(?m)^\| \[?([^]|]+?)(?:\]\([^)]*\))? \| [^|]+ \|$`)

// listedNames returns the components in the tables of the page.
func listedNames(page string) map[string]bool {
	names := map[string]bool{}
	for _, m := range listedRow.FindAllStringSubmatch(page, -1) {
		if m[1] != "Module" && m[1] != "Copy" {
			names[m[1]] = true
		}
	}
	return names
}
