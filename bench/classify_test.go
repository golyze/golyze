package main

import (
	"strings"
	"testing"
)

func TestClassifyEdit(t *testing.T) {
	const base = `package p

import "fmt"

// Doc.
func Exported(a int) int { return a }

func helper() { fmt.Println() }

type T struct {
	A int
	b string
}

func (t *T) Method() {}
func (t *T) method() {}

type u struct{ x int }

var V = 1
const c = 2
`
	tests := []struct {
		name, path, after, want string
	}{
		{"test file", "x_test.go", base + "\nfunc TestX() {}\n", kindTest},
		{"comment appended", "x.go", base + "// more\n", kindComment},
		{"doc comment edited", "x.go", replace(base, "// Doc.", "// New doc."), kindComment},
		{"whitespace only", "x.go", replace(base, "return a }", "return a  }"), kindComment},
		{"body of exported func", "x.go", replace(base, "return a }", "return a + 1 }"), kindBody},
		{"body of unexported func", "x.go", replace(base, "fmt.Println()", "fmt.Println(1)"), kindBody},
		{"body of method", "x.go", replace(base, "func (t *T) Method() {}", "func (t *T) Method() { _ = t }"), kindBody},
		{"func literal body in var", "x.go", replace(base, "var V = 1", "var V = func() { _ = 1 }"), kindAPI},
		{"exported func added", "x.go", base + "\nfunc New() {}\n", kindAPI},
		{"exported func removed", "x.go", replace(base, "// Doc.\nfunc Exported(a int) int { return a }\n", ""), kindAPI},
		{"signature changed", "x.go", replace(base, "Exported(a int) int", "Exported(a string) int"), kindAPI},
		{"unexported field changed", "x.go", replace(base, "b string", "b []byte"), kindAPI},
		{"unexported field added", "x.go", replace(base, "b string", "b string\n\tc int"), kindAPI},
		{"embedded type added", "x.go", replace(base, "A int", "A int\n\tfmt.Stringer"), kindAPI},
		{"exported var value", "x.go", replace(base, "var V = 1", "var V = 2"), kindAPI},
		{"exported method signature", "x.go", replace(base, "Method() {}", "Method(x int) {}"), kindAPI},
		{"exported method on unexported type", "x.go", base + "\nfunc (u) Name() {}\n", kindAPI},
		{"unexported method added", "x.go", base + "\nfunc (t *T) other() {}\n", kindUnexported},
		{"unexported func added", "x.go", base + "\nfunc other() {}\n", kindUnexported},
		{"unexported func signature", "x.go", replace(base, "func helper()", "func helper(x int)"), kindUnexported},
		{"unexported type changed", "x.go", replace(base, "x int", "x string"), kindUnexported},
		{"unexported const value", "x.go", replace(base, "const c = 2", "const c = 3"), kindUnexported},
		{"import added", "x.go", replace(base, `import "fmt"`, "import (\n\t\"fmt\"\n\t\"os\"\n)"), kindUnexported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := classifyEdit(tt.path, []byte(base), []byte(tt.after))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestClassifyEditRejectsBrokenSource(t *testing.T) {
	if _, err := classifyEdit("x.go", []byte("package p\n"), []byte("package p\nfunc (")); err == nil {
		t.Error("want an error for source that does not parse")
	}
}

func replace(s, old, new string) string {
	if !strings.Contains(s, old) {
		panic("test input does not contain " + old)
	}
	return strings.Replace(s, old, new, 1)
}
