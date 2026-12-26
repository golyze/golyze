package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/upstream/findings"
)

// related starts the text of a place that a finding refers to. golyze reports
// such a place as a finding of its own, the others as a part of the finding.
const related = "(related information) "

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
		found = append(found, findings.Finding{Rule: rule, File: p.Location.File, Line: p.Location.Line, Text: strings.TrimSpace(p.Message)})
		for _, r := range p.Related {
			found = append(found, findings.Finding{Rule: rule, File: r.Location.File, Line: r.Location.Line, Text: related + strings.TrimSpace(r.Message)})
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
	add := func(rule, posn, text string) error {
		file, line, err := splitPosn(posn)
		found = append(found, findings.Finding{Rule: rule, File: file, Line: line, Text: text})
		return err
	}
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
					err := add(analyzer, d.Posn, strings.TrimSpace(d.Message))
					for _, r := range d.Related {
						err = cmp.Or(err, add(analyzer, r.Posn, related+strings.TrimSpace(r.Message)))
					}
					if err != nil {
						return nil, fmt.Errorf("go vet: %s of %s: %w", analyzer, pkg, err)
					}
				}
			}
		}
	}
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
