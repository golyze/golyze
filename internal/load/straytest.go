package load

import (
	"cmp"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// StrayTest is a test file for which go refuses the package, since it has the package
// name of another one.
type StrayTest struct {
	File       string
	Name, Want string
}

// foundPackages is go's error for a directory with several package names.
var foundPackages = regexp.MustCompile(`^found packages \S+ \((.+)\) and \S+ \((.+)\) in `)

// withoutTests sets Untested and StrayTest. Where the tests are linted, the error is
// one at the file.
func (p *Package) withoutTests(edited map[string]string) {
	p.Untested = p.Target && p.ForTest == ""
	if !p.Untested || len(p.Errors) == 0 || len(p.Sources) == 0 {
		return
	}
	names := foundPackages.FindStringSubmatch(p.Errors[0])
	if names == nil {
		return
	}
	clause := func(file string) string { return packageClause(cmp.Or(edited[file], file)) }
	// go names the directory after its first file, which can be the test.
	want := clause(p.Sources[0])
	if want == "" {
		return
	}
	for _, name := range names[1:] {
		file := filepath.Join(p.Dir, name)
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		switch is := clause(file); {
		case is == "" || is == want || is == want+"_test":
		case strings.HasSuffix(is, "_test"):
			p.StrayTest = &StrayTest{file, is, want + "_test"}
			return
		default:
			p.StrayTest = &StrayTest{file, is, want}
			return
		}
	}
}

// UnreadTests returns the test files that the run does not read, though go refuses the
// package when one has another package name.
func (p *Package) UnreadTests() []string {
	if !p.Untested {
		return nil
	}
	entries, _ := os.ReadDir(p.Dir)
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && !EndlessGoFile(p.Dir, e) {
			out = append(out, filepath.Join(p.Dir, name))
		}
	}
	return out
}

// AcceptsTest reports whether a file with the text of one of UnreadTests is no reason for
// go to refuse the package, which it does not refuse now.
func (p *Package) AcceptsTest(text string) bool {
	name := packageClause(text)
	return p.Untested && len(p.Errors) == 0 && name != "" && (name == p.Name || name == p.Name+"_test")
}

// packageClause is the package name in a file, or "".
func packageClause(file string) string {
	f, _ := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly)
	if f == nil || f.Name == nil {
		return ""
	}
	return f.Name.Name
}
