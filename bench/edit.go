package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// generatedHeader is the marker `go generate` tools write, per
// https://go.dev/s/generatedcode.
var generatedHeader = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

// editTarget picks the non-generated file of the repository's own package
// that most other own packages import: an edit there invalidates the most.
func editTarget(pkgs []listedPackage) (string, error) {
	importers := map[string]int{}
	own := map[string]listedPackage{}
	for _, p := range pkgs {
		if p.isVariant() || p.DepOnly || p.Standard {
			continue
		}
		own[p.ImportPath] = p
	}
	for _, p := range own {
		for _, imp := range p.Imports {
			if _, ok := own[imp]; ok {
				importers[imp]++
			}
		}
	}
	paths := make([]string, 0, len(own))
	for ip, p := range own {
		if len(p.GoFiles) > 0 {
			paths = append(paths, ip)
		}
	}
	slices.SortFunc(paths, func(a, b string) int {
		if d := importers[b] - importers[a]; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for _, ip := range paths {
		p := own[ip]
		files := slices.Clone(p.GoFiles)
		slices.Sort(files)
		for _, f := range files {
			path := filepath.Join(p.Dir, f)
			src, err := os.ReadFile(path)
			if err != nil {
				return "", err
			}
			if !generatedHeader.Match(src) {
				return path, nil
			}
		}
	}
	return "", fmt.Errorf("no editable file among %d own packages", len(own))
}

// appendComment adds a comment at the end of the file. No declaration moves.
func appendComment(src []byte, nonce string) []byte {
	out := slices.Clone(src)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, "// golyze-bench "+nonce+"\n"...)
}

// insertMiddle adds a comment line above the first top-level declaration in
// the second half of the file and its doc comment, shifting the position of
// every later declaration. Directly above the declaration, the line would be a
// part of the doc comment. When that ends in a paragraph like "Since: 2.8",
// golyze rightly checks the importers again, unlike after any other shift.
func insertMiddle(src []byte, nonce string) []byte {
	lines := strings.SplitAfter(string(src), "\n")
	at := -1
	for i := len(lines) / 2; i < len(lines); i++ {
		if isTopLevelDecl(lines[i]) {
			at = i
			break
		}
	}
	if at < 0 {
		for i, l := range lines {
			if strings.HasPrefix(l, "package ") {
				at = i + 1
				break
			}
		}
	}
	if at < 0 {
		return appendComment(src, nonce)
	}
	for at > 0 && strings.HasPrefix(lines[at-1], "//") {
		at--
	}
	out := slices.Concat(lines[:at], []string{"// golyze-bench " + nonce + "\n", "\n"}, lines[at:])
	return []byte(strings.Join(out, ""))
}

func isTopLevelDecl(line string) bool {
	for _, kw := range []string{"func ", "type ", "var ", "const "} {
		if strings.HasPrefix(line, kw) {
			return true
		}
	}
	return false
}

// addExportedFunc appends a documented exported function, named after the
// nonce so that each edit gives the package a new API.
func addExportedFunc(src []byte, nonce string) []byte {
	name := "GolyzeBench" + strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return r
		}
		return -1
	}, nonce)
	out := slices.Clone(src)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, "\n// "+name+" is a golyze bench edit.\nfunc "+name+"(x int) int { return x + 1 }\n"...)
}

// saveFile writes data to path the way Claude Code and many editors save:
// to a temporary file in the same directory, renamed over path. The rename
// changes the directory's modification time, which an in-place write does
// not, and a linter's cache sees that.
func saveFile(path string, data []byte) error {
	tmp := path + ".golyze-bench-save"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
