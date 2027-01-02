package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/upstream/findings"
)

// related starts the text of a place that a finding refers to, which the
// comparison takes for a finding of its own.
const related = "(related information) "

// withRelated adds a finding for a place that f refers to. A place in another file
// is at f, since a finding belongs to one file. One on the line of f is left out, as
// golyze does.
func withRelated(found []findings.Finding, f findings.Finding, file string, line int, text string) []findings.Finding {
	if file == f.File {
		if line == f.Line {
			return found
		}
		f.Line = line
	}
	f.Text = related + strings.TrimSpace(text)
	return append(found, f)
}

// readStaticcheck reads what staticcheck -f json printed. Its files are
// absolute, and the rules have golyze's names.
func readStaticcheck(out []byte) ([]findings.Finding, error) {
	type location struct {
		File string
		Line int
	}
	var found []findings.Finding
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p struct {
			Code, Message string
			Location      location
			Related       []struct {
				Location location
				Message  string
			}
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return found, nil
		} else if err != nil {
			return nil, fmt.Errorf("staticcheck: unreadable JSON: %w", err)
		}
		rule := "staticcheck/" + p.Code
		switch p.Code {
		case "U1000":
			rule = "unused/unused-object"
		case "compile", "config":
			return nil, fmt.Errorf("staticcheck: %s:%d: %s", p.Location.File, p.Location.Line, p.Message)
		}
		f := findings.Finding{Rule: rule, File: p.Location.File, Line: p.Location.Line, Text: strings.TrimSpace(p.Message)}
		found = append(found, f)
		for _, r := range p.Related {
			found = withRelated(found, f, r.Location.File, r.Location.Line, r.Message)
		}
	}
}

// readVet reads what go vet -json printed: an object for each package, with the
// findings by analyzer. The rule of a finding is the name of the analyzer.
func readVet(out []byte) ([]findings.Finding, error) {
	type diagnostic struct {
		Posn, Message string
		Related       []struct{ Posn, Message string }
	}
	var found []findings.Finding
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var packages map[string]map[string]json.RawMessage
		if err := dec.Decode(&packages); errors.Is(err, io.EOF) {
			return found, nil
		} else if err != nil {
			return nil, fmt.Errorf("go vet: unreadable JSON: %w", err)
		}
		for _, pkg := range slices.Sorted(maps.Keys(packages)) {
			for _, analyzer := range slices.Sorted(maps.Keys(packages[pkg])) {
				raw := packages[pkg][analyzer]
				var ds []diagnostic
				if err := json.Unmarshal(raw, &ds); err != nil {
					return nil, fmt.Errorf("go vet: %s of %s: %s", analyzer, pkg, raw) // an error in place of the list
				}
				for _, d := range ds {
					file, line, err := splitPosn(d.Posn)
					f := findings.Finding{Rule: analyzer, File: file, Line: line, Text: strings.TrimSpace(d.Message)}
					found = append(found, f)
					for _, r := range d.Related {
						file, line, relErr := splitPosn(r.Posn)
						err = cmp.Or(err, relErr)
						found = withRelated(found, f, file, line, r.Message)
					}
					if err != nil {
						return nil, fmt.Errorf("go vet: %s of %s: %w", analyzer, pkg, err)
					}
				}
			}
		}
	}
}

// readRun reads what golyze run prints as JSON about the code in dir.
func readRun(dir string, out []byte, rules []string) (findings.Output, error) {
	var run struct {
		Issues []struct {
			Rule, Text string
			Pos        struct {
				Filename string
				Line     int
			}
		}
	}
	if err := json.Unmarshal(out, &run); err != nil {
		return findings.Output{}, fmt.Errorf("golyze: unreadable JSON: %w", err)
	}
	found := findings.Output{Rules: rules}
	for _, is := range run.Issues {
		file, err := filepath.Rel(dir, is.Pos.Filename)
		if err != nil {
			return findings.Output{}, err
		}
		if !slices.Contains(rules, is.Rule) {
			found.Untyped = append(found.Untyped, file)
			continue
		}
		found.Findings = append(found.Findings, findings.Finding{Rule: is.Rule, File: filepath.ToSlash(file), Line: is.Pos.Line, Text: is.Text})
	}
	return found, nil
}

// splitPosn splits file:line:column or file:line.
func splitPosn(posn string) (string, int, error) {
	rest, last, _ := strings.CutLast(posn, ":")
	if file, line, ok := strings.CutLast(rest, ":"); ok {
		if n, err := strconv.Atoi(line); err == nil {
			return file, n, nil
		}
	}
	n, err := strconv.Atoi(last)
	if err != nil {
		return "", 0, fmt.Errorf("no position: %q", posn)
	}
	return rest, n, nil
}
