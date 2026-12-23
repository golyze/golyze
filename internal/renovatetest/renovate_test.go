// Package renovatetest checks renovate.json5 against go.mod.
package renovatetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/scanner"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

const root = "../.."

type packageRule struct {
	MatchManagers     []string
	MatchFileNames    []string
	MatchPackageNames []string
	MatchUpdateTypes  []string
	Enabled           *bool
}

// An update of a module that go.mod replaces with a copy would change the
// version and leave the code as it is, so Renovate must leave out exactly
// those modules, and the go.mod files inside the copies.
func TestRenovateLeavesOutCopies(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(root, "renovate.json5"))
	if err != nil {
		t.Fatal(err)
	}
	problems, err := check(mod, config)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

func TestCheckNamesWhatToChange(t *testing.T) {
	const config = `{
  // A comment with a "quote" and a trailing comma,
  "packageRules": [
    { "matchManagers": ["gomod"], "matchPackageNames": ["example.com/copied"], "enabled": false },
    { "matchManagers": ["gomod"], "matchPackageNames": ["example.com/both"], "matchUpdateTypes": ["major"], "enabled": false },
    { "matchFileNames": ["**/testdata/**", "third_party/**"], "enabled": false },
  ],
}`
	const (
		copied = "replace example.com/copied => ./third_party/copied\n"
		both   = "require example.com/both v1.0.0\nrequire example.com/both/v2 v2.0.0\n"
	)
	for _, tc := range []struct {
		name, goMod, config string
		want                []string
	}{
		{"in step", copied + both, config, nil},
		{"new copy", copied + both + "replace example.com/new => ./third_party/new", config,
			[]string{"go.mod replaces example.com/new with a copy: add it"}},
		{"copy removed", both, config, []string{"leaves out example.com/copied, which go.mod does not replace"}},
		{"copy elsewhere", both + "replace example.com/copied => ./copies/copied", config, []string{"updates copies/copied/go.mod"}},
		{"replaced with another module", copied + both + "replace example.com/fork => example.com/ours v1.0.0", config, nil},
		{"new pair of major versions", copied + both + "require example.com/pair/v4 v4.0.0\nrequire example.com/pair/v5 v5.0.0", config,
			[]string{"requires both example.com/pair/v4 and its next major version"}},
		{"next major version removed", copied + "require example.com/both v1.0.0", config, []string{"leaves out major updates of example.com/both"}},
		{"rule for other managers", copied + both, strings.ReplaceAll(config, `["gomod"], "matchPackageNames": ["example.com/copied"]`, `["npm"], "matchPackageNames": ["example.com/copied"]`),
			[]string{"go.mod replaces example.com/copied with a copy: add it"}},
		{"rule with another matcher", copied + both, strings.ReplaceAll(config, `"matchPackageNames": ["example.com/copied"]`, `"matchPackageNames": ["example.com/copied"], "matchCurrentVersion": "<1"`),
			[]string{"go.mod replaces example.com/copied with a copy: add it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := check([]byte("module example.com/m\n"+tc.goMod+"\n"), []byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(got, tc.want, strings.Contains) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// check returns what to change in renovate.json5 for it to leave out exactly the
// copies in goMod, and the major updates to a version that goMod already requires.
func check(goMod, renovate []byte) ([]string, error) {
	mod, err := modfile.Parse("go.mod", goMod, nil)
	if err != nil {
		return nil, err
	}
	data, err := standardJSON(string(renovate))
	if err != nil {
		return nil, fmt.Errorf("renovate.json5: %w", err)
	}
	var config struct{ PackageRules []json.RawMessage }
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("renovate.json5: %w", err)
	}

	var modules, majors, files []string
	for _, raw := range config.PackageRules {
		var r packageRule
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&r) != nil || r.Enabled == nil || *r.Enabled {
			continue // a rule with another matcher leaves out only some updates
		}
		gomod := slices.Equal(r.MatchManagers, []string{"gomod"})
		switch {
		case gomod && len(r.MatchFileNames) == 0 && len(r.MatchUpdateTypes) == 0:
			modules = append(modules, r.MatchPackageNames...)
		case gomod && len(r.MatchFileNames) == 0 && slices.Equal(r.MatchUpdateTypes, []string{"major"}):
			majors = append(majors, r.MatchPackageNames...)
		case len(r.MatchManagers) == 0 && len(r.MatchPackageNames) == 0 && len(r.MatchUpdateTypes) == 0:
			files = append(files, r.MatchFileNames...)
		}
	}
	var copied, problems []string
	for _, r := range mod.Replace {
		if r.New.Version != "" {
			continue // replaced with another module, not with a copy in this repository
		}
		copied = append(copied, r.Old.Path)
		if !slices.Contains(modules, r.Old.Path) {
			problems = append(problems, fmt.Sprintf("go.mod replaces %s with a copy: add it to the modules that renovate.json5 leaves out", r.Old.Path))
		}
		file := path.Join(r.New.Path, "go.mod")
		if !slices.ContainsFunc(files, func(glob string) bool { return under(glob, file) }) {
			problems = append(problems, fmt.Sprintf("renovate.json5 updates %s, which belongs to a copy: add its directory to matchFileNames as dir/**", file))
		}
	}
	for _, m := range modules {
		if !slices.Contains(copied, m) {
			problems = append(problems, fmt.Sprintf("renovate.json5 leaves out %s, which go.mod does not replace with a copy: remove it, or nothing updates the module", m))
		}
	}

	required := map[string]bool{}
	for _, r := range mod.Require {
		required[r.Mod.Path] = true
	}
	for _, r := range mod.Require {
		if !r.Indirect && required[nextMajor(r.Mod.Path)] && !slices.Contains(majors, r.Mod.Path) {
			problems = append(problems, fmt.Sprintf("go.mod requires both %s and its next major version: add %[1]s to the modules without major updates in renovate.json5", r.Mod.Path))
		}
	}
	for _, m := range majors {
		if !required[m] || !required[nextMajor(m)] {
			problems = append(problems, fmt.Sprintf("renovate.json5 leaves out major updates of %s, whose next major version go.mod does not require: remove it, or nothing proposes that version", m))
		}
	}
	return problems, nil
}

// nextMajor returns the module path of the next major version, or "" when the
// path does not follow Go's major version suffixes.
func nextMajor(modulePath string) string {
	prefix, major, ok := module.SplitPathVersion(modulePath)
	if !ok || strings.HasPrefix(major, ".") {
		return ""
	}
	if major == "" {
		return prefix + "/v2"
	}
	n, err := strconv.Atoi(strings.TrimPrefix(major, "/v"))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s/v%d", prefix, n+1)
}

// under reports whether glob is a directory followed by /** that holds file.
func under(glob, file string) bool {
	dir, ok := strings.CutSuffix(glob, "/**")
	return ok && strings.HasPrefix(file, dir+"/")
}

// standardJSON drops the comments and trailing commas of JSON5. Its other
// extensions, such as single quotes, stay in the result, where the JSON
// decoder rejects them.
func standardJSON(src string) ([]byte, error) {
	var s scanner.Scanner
	s.Init(strings.NewReader(src))
	s.Mode = scanner.ScanIdents | scanner.ScanFloats | scanner.ScanStrings | scanner.ScanComments | scanner.SkipComments
	var err error
	s.Error = func(s *scanner.Scanner, msg string) {
		if err == nil {
			err = fmt.Errorf("%s: %s", s.Pos(), msg)
		}
	}
	var out strings.Builder
	comma := false
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		if comma && tok != ']' && tok != '}' {
			out.WriteByte(',')
		}
		if comma = tok == ','; !comma {
			out.WriteString(s.TokenText())
		}
	}
	return []byte(out.String()), err
}
