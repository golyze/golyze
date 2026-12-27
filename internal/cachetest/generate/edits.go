package main

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cachetest"
)

// editsOf makes the edits for every file and directory of files, a list for each.
func editsOf(files cachetest.Files) [][]cachetest.Edit {
	dirs := map[string]bool{".": true}
	for name := range files {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	edits := [][]cachetest.Edit{addWorkspace()}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		edits = append(edits, editsOfDir(files, dir))
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if path.Dir(name) == dir {
				edits = append(edits, editsOfFile(name, files[name]))
			}
		}
	}
	return edits
}

// workspace is a go.work for the directory above the module. Adding it and
// taking it back is one of the edits; the others need it to be there.
const workspace = "go 1.27\n\nuse ./m\n\nreplace example.com/lib => ./lib\n"

func addWorkspace() []cachetest.Edit {
	return []cachetest.Edit{
		{Name: "add go.work", Write: cachetest.Files{"go.work": workspace}},
		{Name: "add go.work with lib2", Write: cachetest.Files{"go.work": strings.Replace(workspace, "./lib", "./lib2", 1)}},
		{Name: "add m/go.work with lib2", Write: cachetest.Files{"m/go.work": "go 1.27\n\nuse .\n\nreplace example.com/lib => ../lib2\n"}},
	}
}

const finding = "\n\nimport \"strings\"\n\nfunc Added() string { return strings.Title(\"x\") }\n"

func editsOfDir(files cachetest.Files, dir string) []cachetest.Edit {
	var edits []cachetest.Edit
	add := func(name, content string) {
		if dir != "." {
			name = dir + "/" + name
		}
		edits = append(edits, cachetest.Edit{Name: "add " + name, Write: cachetest.Files{name: content}})
	}
	pkg := "added"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if path.Dir(name) == dir && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			pkg = packageOf(files[name])
			if strings.Contains(files[name], "type T struct{ E }") {
				add("added_method.go", cachetest.Closer(pkg))
			}
		}
	}
	add("added.go", "package "+pkg+finding)
	add("added_test.go", "package "+pkg+"_test"+finding)
	add("added_never.go", "//go:build never\n\npackage "+pkg+finding)
	add("added/added.go", "package added"+finding)
	add("testdata/added/added.go", "package added"+finding)
	add("go.mod/", "")
	add(".git/", "")
	add(".golyze.yaml", "rules: {}\n")
	add("go.mod", "module example.com/added\n\ngo 1.27\n")
	add("vendor/modules.txt", "# example.com/lib v0.0.0\n")
	return slices.DeleteFunc(edits, func(e cachetest.Edit) bool {
		for name := range e.Write {
			if _, ok := files[strings.TrimSuffix(name, "/")]; ok || name == cachetest.Main+"/.golyze.yaml" {
				return true
			}
		}
		return false
	})
}

var (
	declaration = regexp.MustCompile(`(?m)^(func|type|var|const) `)
	library     = regexp.MustCompile(`\.\.?/lib\b`)
	field       = regexp.MustCompile(`(?m)^(\t[A-Z]\w* +\w+)$`)
)

func editsOfFile(name, content string) []cachetest.Edit {
	renamed := path.Join(path.Dir(name), "renamed_"+path.Base(name))
	edits := []cachetest.Edit{
		{Name: "delete " + name, Remove: []string{name}},
		{Name: "rename " + name, Remove: []string{name}, Write: cachetest.Files{renamed: content}},
	}
	change := func(what, to string) {
		if to != content {
			edits = append(edits, cachetest.Edit{Name: what + " " + name, Write: cachetest.Files{name: to}})
		}
	}
	if path.Ext(name) != ".go" {
		change("empty", "")
		change("append a line to", content+"\n")
		change("name lib2 in", library.ReplaceAllString(content, "${0}2"))
		change("set another Go version in", strings.Replace(content, "go 1.27", "go 1.21", 1))
		return edits
	}
	clause := "package " + packageOf(content)
	change("add a syntax error to", content+"\nfunc Broken(\n")
	change("add a type error to", content+"\nvar _ = missing\n")
	change("leave only the package clause of", clause+"\n")
	change("rename the package of", strings.Replace(content, clause, clause+"2", 1))
	change("add a build constraint to", "//go:build never\n\n"+content)
	change("prepend a comment to", "// Edited.\n\n"+content)
	change("add a function to", content+"\nfunc Added() {}\n")
	change("add a method to", content+"\nfunc (T) Added() {}\n")
	change("add an import to", strings.Replace(content, clause+"\n", clause+"\n\nimport _ \"example.com/lib\"\n", 1))
	change("deprecate all in", declaration.ReplaceAllString(content, "// Deprecated: use another.\n$1 "))
	change("unexport the types of", strings.ReplaceAll(content, "type ", "type x"))
	change("make fields optional in", field.ReplaceAllString(content, "$1 //exhaustruct:optional"))
	change("ignore findings in", strings.Replace(content, clause, "//golyze:ignore-file staticcheck/SA1019 -- no\n"+clause, 1))
	return edits
}

func packageOf(content string) string {
	_, rest, _ := strings.Cut("\n"+content, "\npackage ")
	name, _, _ := strings.Cut(rest, "\n")
	return name
}
