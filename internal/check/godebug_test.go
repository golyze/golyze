package check

import (
	"go/parser"
	"go/token"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// The table of the installed Go reads as expected. When a release changes its form,
// readGoDebugs has to follow, or golyze no longer knows any setting.
func TestGoDebugsOfInstalledGo(t *testing.T) {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	got := goDebugsOf(strings.TrimSpace(string(goroot)))
	if got == nil {
		t.Fatal("the table cannot be read")
	}
	if !got.known["panicnil"] || got.known["gotypesalias"] {
		t.Errorf("known: %v", got.known)
	}
	for name, want := range map[string]removedGoDebug{
		"gotypesalias":   {in: "27", old: []string{"0"}, judgesValue: true},
		"asynctimerchan": {in: "27", old: []string{"1", "2"}, judgesValue: true},
	} {
		if !reflect.DeepEqual(got.removed[name], want) {
			t.Errorf("%s: %+v, want %+v", name, got.removed[name], want)
		}
	}
}

// Go 1.26 refuses a removed setting whatever its value is.
func TestReadGoDebugs(t *testing.T) {
	const all = "package godebugs\n\nvar All = []Info{{Name: \"a\", Package: \"b\"}}\n"
	for src, want := range map[string]*goDebugs{
		all: {map[string]bool{"a": true}, map[string]removedGoDebug{}},
		all + "var Removed = []RemovedInfo{{Name: \"c\", Removed: 24}}\n": {map[string]bool{"a": true}, map[string]removedGoDebug{"c": {in: "24"}}},
		all + "var Removed = []RemovedInfo{removed(\"c\")}\n":             nil,
		"package godebugs\n": nil,
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "table.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := readGoDebugs(f); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", src, got, want)
		}
	}
}
