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

// The go command says the same about each of these lines.
func TestWrongGoDebug(t *testing.T) {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	o := Options{GoRoot: strings.TrimSpace(string(goroot)), Toolchain: "go1.27.4"}
	for _, tt := range []struct{ key, value, want string }{
		{"panicnil", "1", ""},
		{"panic nil", "1", "key contains space"},
		{"panicnil\tx", "1", "key contains space"},
		{"panicnil", "1 // why", "value contains space"},
		{"panicnil", "1\t2", "value contains space"},
		{"panic,nil", "1", "key contains comma"},
		{"panicnil", "1,2", "value contains comma"},
		{"default", "1.21", "value for default= must be goVERSION"},
		{"default", "gox", "value for default= must be goVERSION"},
		{"default", "go1.21", ""},
		{"default", "go1.27.4", ""},
		{"default", "go1.28", "default=go1.28 too new (toolchain is go1.27.4)"},
		{"", "1", `unknown //go:debug setting ""`},
		{"gotypesalias", "1", ""},
		{"gotypesalias", "0", `removed GODEBUG "gotypesalias" set to old value "0" (https://go.dev/doc/godebug#go-127)`},
	} {
		if got := wrongGoDebug(o, tt.key, tt.value); got != tt.want {
			t.Errorf("//go:debug %s=%s: %q, want %q", tt.key, tt.value, got, tt.want)
		}
	}
}
