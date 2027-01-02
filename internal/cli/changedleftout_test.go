package cli

import (
	"fmt"
	"os"
	"testing"
)

// A finding moved only when its old code is gone, not when the build leaves out
// the file that still has it.
func TestRunChangedCopyOfCodeThatTheBuildLeavesOut(t *testing.T) {
	const (
		tag     = "//go:build never\n\n"
		copied  = "import \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
		renamed = "import \"errors\"\n\nfunc G() {\n\terrors.New(\"a\")\n}\n"
	)
	left := func(name string) string {
		return "not checked: " + name + " (excluded by its build constraints)\n"
	}
	const (
		added = "b/b.go:6 govet/unusedresult\n"
		one   = "1 new since HEAD (1 existing not shown)\n"
		moved = "0 new since HEAD (2 existing not shown)\n"
	)
	for _, test := range []struct {
		name    string
		changes map[string]string
		removed bool // a/a.go
		code    int
		want    string
		args    []string
	}{
		{"copy, original left out by a constraint", map[string]string{"a/a.go": tag + "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, false, 1, added + left("a/a.go") + one, nil},
		{"copy, original left out by its name", map[string]string{"a/a_plan9.go": "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, true, 1, added + left("a/a_plan9.go") + one, nil},
		{"original outside the targets", map[string]string{"a/a.go": tag + "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, false, 1, added + "1 new since HEAD (0 existing not shown)\n", []string{"./b"}},
		{"copy under another name, original renamed with it", map[string]string{"a/a.go": tag + "package a\n\n" + renamed, "b/b.go": "package b\n\n" + renamed}, false, 1, added + left("a/a.go") + one, nil},
		{"moved, original deleted", map[string]string{"b/b.go": "package b\n\n" + copied}, true, 0, moved, nil},
		{"moved, original left out by a constraint", map[string]string{"a/a.go": tag + "package a\n", "b/b.go": "package b\n\n" + copied}, false, 0, left("a/a.go") + moved, nil},
		{"moved, the rest left out by its name", map[string]string{"a/a_plan9.go": "package a\n", "b/b.go": "package b\n\n" + copied}, true, 0, left("a/a_plan9.go") + moved, nil},
		{"one for each platform", map[string]string{"a/a.go": tag + "package a\n\n" + copied, "a/other.go": "//go:build !never\n\npackage a\n\n" + copied}, false, 0, left("a/a.go") + moved, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"a/doc.go": "package a\n", "a/a.go": "package a\n\n" + copied, "b/doc.go": "package b\n"})
			commitAll(t)
			put(t, test.changes)
			if test.removed {
				if err := os.Remove("a/a.go"); err != nil {
					t.Fatal(err)
				}
			}
			wantSinceHead(t, test.code, test.want, test.args...)
		})
	}

	// A declaration that another platform already had says nothing of this one.
	t.Run("moved, another platform has the name", func(t *testing.T) {
		changedRepo(t)
		const other = "//go:build never\n\npackage a\n\n"
		put(t, map[string]string{"a/doc.go": "package a\n", "a/a.go": "package a\n\n" + copied, "a/other.go": other + copied, "b/doc.go": "package b\n"})
		commitAll(t)
		put(t, map[string]string{"a/a.go": "package a\n", "a/other.go": other + copied + "\nvar X int\n", "b/b.go": "package b\n\n" + copied})
		wantSinceHead(t, 0, left("a/other.go")+moved)
	})

	// The names of these declarations have the file, which a split changes.
	for name, decls := range map[string]struct {
		file        string
		rules, code string
		existing    int // with that of changedRepo, when it has the rule
	}{
		"init split by platform":   {"a@x.go", "govet/unusedresult", "import \"errors\"\n\nfunc init() {\n\terrors.New(\"a\")\n}\n", 2},
		"import split by platform": {"a.go", "staticcheck/ST1001", "import . \"strings\"\n\nfunc F() string { return ToUpper(\"x\") }\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{".golyze.yaml": "rules:\n  " + decls.rules + ": error\n", "a/doc.go": "package a\n", "a/" + decls.file: "package a\n\n" + decls.code})
			commitAll(t)
			put(t, map[string]string{"a/" + decls.file: tag + "package a\n\n" + decls.code, "a/other.go": "//go:build !never\n\npackage a\n\n" + decls.code})
			wantSinceHead(t, 0, left("a/"+decls.file)+fmt.Sprintf("0 new since HEAD (%d existing not shown)\n", decls.existing))
		})
	}

	// A finding outside all declarations is in the file as long as its line is.
	for _, test := range []struct {
		name, original string
		code           int
		want           string
	}{
		{"copied import", tag + "package a\n\nimport . \"strings\"\n\nfunc F() string { return ToUpper(\"x\") }\n", 1, "b/b.go:3:8: ST1001: should not use dot imports (staticcheck/ST1001)\n" + left("a/a.go") + "1 new since HEAD (0 existing not shown)\n"},
		{"moved import", tag + "package a\n", 0, left("a/a.go") + "0 new since HEAD (1 existing not shown)\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			changedRepo(t)
			const imports = "import . \"strings\"\n\nfunc F() string { return ToUpper(\"x\") }\n"
			put(t, map[string]string{".golyze.yaml": "rules:\n  staticcheck/ST1001: error\n", "a/doc.go": "package a\n", "a/a.go": "package a\n\n" + imports, "b/doc.go": "package b\n"})
			commitAll(t)
			put(t, map[string]string{"a/a.go": test.original, "b/b.go": "package b\n\n" + imports})
			wantSinceHead(t, test.code, test.want)
		})
	}
}

// A comment that covers its file covers other code in another one, also in the
// same package.
func TestRunChangedCopyOfCodeThatTheBuildLeavesOutWholeFileComment(t *testing.T) {
	changedRepo(t)
	const comment = "//lint:file-ignore U1000 why\n\npackage a\n"
	put(t, map[string]string{"a/a.go": comment, "a/b.go": "package a\n"})
	commitAll(t)
	put(t, map[string]string{"a/a.go": "package a\n", "a/b.go": comment})
	wantSinceHead(t, 1, "a/b.go:1 golyze/foreign-suppression\n1 new since HEAD (1 existing not shown)\n")
}

// A run drops the findings of a generated file, so its code did not move either.
func TestRunChangedCopyOfCodeThatBecomesGenerated(t *testing.T) {
	const (
		header = "// Code generated by x. DO NOT EDIT.\n\n"
		copied = "import \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
		added  = "b/b.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n"
		moved  = "0 new since HEAD (2 existing not shown)\n"
	)
	for _, test := range []struct {
		name    string
		changes map[string]string
		removed bool // a/a.go
		code    int
		want    string
	}{
		{"copy", map[string]string{"a/a.go": header + "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, false, 1, added},
		{"copy, original renamed", map[string]string{"a/a_gen.go": header + "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, true, 1, added},
		{"copy, original also left out", map[string]string{"a/a.go": header + "//go:build never\n\npackage a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, false, 1, added},
		{"moved", map[string]string{"a/a.go": header + "package a\n", "b/b.go": "package b\n\n" + copied}, false, 0, moved},
	} {
		t.Run(test.name, func(t *testing.T) {
			changedRepo(t)
			// git would take a copy in a new file for the renamed original.
			put(t, map[string]string{"a/doc.go": "package a\n", "a/a.go": "package a\n\n" + copied, "b/b.go": "package b\n"})
			commitAll(t)
			put(t, test.changes)
			if test.removed {
				if err := os.Remove("a/a.go"); err != nil {
					t.Fatal(err)
				}
			}
			wantSinceHead(t, test.code, test.want)
		})
	}
}

// Code in a directory that the module no longer has did not move either.
func TestRunChangedCopyOfCodeThatLeavesTheModule(t *testing.T) {
	const (
		copied = "import \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
		more   = "\nfunc G() {}\n"
		mod    = "module example.com/m/a\n\ngo 1.25\n"
		added  = "b/b.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n"
		moved  = "0 new since HEAD (2 existing not shown)\n"
	)
	for _, test := range []struct {
		name    string
		changes map[string]string
		code    int
		want    string
	}{
		{"copy", map[string]string{"a/go.mod": mod, "b/b.go": "package b\n\n" + copied}, 1, added},
		{"copy, the original's file edited", map[string]string{"a/go.mod": mod, "a/a.go": "package a\n\n" + copied + more, "b/b.go": "package b\n\n" + copied}, 1, added},
		{"copy, the directory ignored", map[string]string{"go.mod": goMod + "\nignore ./a\n", "b/b.go": "package b\n\n" + copied}, 1, added},
		{"moved", map[string]string{"a/go.mod": mod, "a/a.go": "package a\n" + more, "b/b.go": "package b\n\n" + copied}, 0, moved},
		{"moved, with a copy in testdata", map[string]string{"a/go.mod": mod, "a/a.go": "package a\n" + more, "a/testdata/a.go": "package a\n\n" + copied, "b/b.go": "package b\n\n" + copied}, 0, moved},
	} {
		t.Run(test.name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"a/a.go": "package a\n\n" + copied, "b/b.go": "package b\n"})
			commitAll(t)
			put(t, test.changes)
			wantSinceHead(t, test.code, test.want)
		})
	}
}
