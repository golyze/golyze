package cli

import (
	"strings"
	"testing"
)

// An old finding that the change suppressed is still there, so it does not stand for one that
// the change added.
func TestRunChangedWithSuppressedFindings(t *testing.T) {
	const (
		ignore = "//golyze:ignore govet/unusedresult why\n"
		call   = "\terrors.New(\"a\")\n"
	)
	file := func(funcs ...string) string {
		return "package lib\n\nimport \"errors\"\n\n" + strings.Join(funcs, "\n")
	}
	in := func(name, body string) string { return "func " + name + "() {\n" + body + "}\n" }
	trailing := func(line string) string { return strings.TrimSuffix(line, "\n") + " " + ignore }
	for name, test := range map[string]struct {
		before, after string
		code          int
		want          string
	}{
		"copied to another function": {
			before: file(in("Old", call)),
			after:  file(in("Old", "\t"+ignore+call), in("New", call)),
			code:   1,
			want:   "lib/a.go:11 govet/unusedresult\nnew suppression: lib/a.go:6: " + ignore + "1 new since HEAD (0 existing not shown)\n",
		},
		"another one above it": {
			before: file(in("Old", call)),
			after:  file(in("Old", "\terrors.New(\"b\")\n"+trailing(call))),
			code:   1,
			want:   "lib/a.go:6 govet/unusedresult\nnew suppression: lib/a.go:7: " + ignore + "1 new since HEAD (0 existing not shown)\n",
		},
		"by a comment about the file": {
			before: file(in("Old", call)),
			after:  strings.Replace(ignore, "ignore", "ignore-file", 1) + "\n" + file(in("Old", call)),
			want:   "new suppression: lib/a.go:1: " + strings.Replace(ignore, "ignore", "ignore-file", 1) + "0 new since HEAD (0 existing not shown)\n",
		},
		"a comment that went to the other one": {
			before: file(in("Old", trailing(call)+"\terrors.New(\"b\")\n")),
			after:  file(in("Old", call+trailing("\terrors.New(\"b\")\n"))),
			code:   1,
			want:   "lib/a.go:6 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n",
		},
		"a comment of another tool": {
			before: file(in("Old", "\t_ = errors.New(\"a\") //nolint\n")),
			after:  file(in("Old", "\t//golyze:ignore golyze/foreign-suppression why\n\t_ = errors.New(\"a\") //nolint\n\t_ = errors.New(\"b\") //nolint\n")),
			code:   1,
			want:   "lib/a.go:8 golyze/foreign-suppression\nnew suppression: lib/a.go:6: //golyze:ignore golyze/foreign-suppression why\n1 new since HEAD (0 existing not shown)\n",
		},
		// Of two that are alike, each stays what it was.
		"both lines edited": {
			before: file(in("Old", trailing(call)+call)),
			after:  file(in("Old", "\terrors.New(\"b\")\n"+trailing("\terrors.New(\"c\")\n"))),
			want:   "0 new since HEAD (1 existing not shown)\n",
		},
		"the suppressed one removed": {
			before: file(in("Old", trailing(call)+"\tprint()\n"+call)),
			after:  file(in("Old", "\tprint()\n"+call)),
			want:   "0 new since HEAD (1 existing not shown)\n",
		},
		"the comment removed with the other one": {
			before: file(in("Old", trailing(call)+"\tprint()\n"+call)),
			after:  file(in("Old", call+"\tprint()\n")),
			want:   "0 new since HEAD (1 existing not shown)\n",
		},
		"the comment removed": {
			before: file(in("Old", trailing(call)+"\tprint()\n"+call)),
			after:  file(in("Old", call+"\tprint()\n"+call)),
			code:   1,
			want:   "lib/a.go:6 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n", "lib/a.go": test.before})
			commitAll(t)
			put(t, map[string]string{"lib/a.go": test.after})
			wantSinceHead(t, test.code, test.want)
			wantSinceHead(t, test.code, test.want) // from the cache
		})
	}
}

// A suppressed finding that stays one is the same as before, and stands for no other one.
// The code of Gone goes to another file, where only its text tells.
func TestRunChangedBesideASuppressedFinding(t *testing.T) {
	const (
		head = "package lib\n\nimport \"errors\"\n\n"
		kept = head + "func Old() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult why\n}\n"
	)
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": "package lib\n\nfunc Load() {}\n", "lib/a.go": kept + "\nfunc Gone() {\n\terrors.New(\"a\")\n}\n"})
	commitAll(t)
	put(t, map[string]string{"lib/a.go": kept, "lib/b.go": head + "func New(n int) {\n\tprint(n)\n\tprint(n + 1)\n\terrors.New(\"a\")\n\tprint(n + 2)\n}\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
}

// The baseline counts by declaration, so golyze run passes when the finding that it has was
// suppressed and another one came. The comparison is what tells.
func TestBaselineDoesNotTakeAFindingForASuppressedOne(t *testing.T) {
	changedRepo(t)
	const old = "package lib\n\nimport \"errors\"\n\nfunc Load() {\n\terrors.New(\"a\")\n}\n"
	put(t, map[string]string{"lib/lib.go": old})
	commitAll(t)
	wantExit(t, 0, "baseline", "update", "--base=HEAD")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(old, "\terrors", "\terrors.New(\"b\")\n\t//golyze:ignore govet/unusedresult why\n\terrors", 1)})
	wantExit(t, 0, "run")
	wantSinceHead(t, 1, "lib/lib.go:6 govet/unusedresult\nnew suppression: lib/lib.go:7: //golyze:ignore govet/unusedresult why\n1 new since HEAD (0 existing not shown)\n")
	wantExit(t, 1, "baseline", "update", "--base=HEAD")
}

func wantExit(t *testing.T, want int, args ...string) {
	t.Helper()
	if code, stdout, stderr := run(args...); code != want {
		t.Errorf("golyze %s: exit %d, want %d\n%s%s", strings.Join(args, " "), code, want, stdout, stderr)
	}
}
