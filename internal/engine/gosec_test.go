package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// cgo's output and generated code say in //line directives which file and line
// they come from. In the output of cgo, only gosec's analyzers on SSA report, so
// G401 does not.
func TestGosecFollowsLineDirectives(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: { gosec/G115: error, gosec/G401: error }\n",
		"cgo.go": `package m

// int one(int x) { return x; }
import "C"

import "crypto/md5"

func F(n int) C.int {
	_ = md5.New()
	return C.one(C.int(n)) + C.int(int32(n))
}

func G(n int) int32 { return int32(n) } // #nosec G115 -- checked

func H() {}
`,
		"directives.go": `package m

import "crypto/md5"

//line directives.go:100
func A() { _ = md5.New() }

//line other.go:7:1
func B() {
	_ = md5.New()
}
`,
		"other.go": "package m\n",
	})
	want := []string{
		"cgo.go:10:20 gosec/G115 G115: integer overflow conversion int -> int32",
		"cgo.go:13:35 gosec/G115 G115: integer overflow conversion int -> int32",
		"directives.go:100:0 gosec/G401 G401: Use of weak cryptographic primitive",
		"other.go:8:6 gosec/G401 G401: Use of weak cryptographic primitive",
	}
	got, _ := lintTree(t, dir, "")
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, HonorForeign: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, is := range res.Issues {
		if filepath.Base(is.Pos.Filename) == "cgo.go" && is.Pos.Line == 13 {
			t.Errorf("#nosec does not hide %s at line 13 of a file that imports C", is.Rule)
		}
	}
	if len(res.Issues) != len(want)-1 {
		t.Errorf("%d findings with #nosec honored, want %d", len(res.Issues), len(want)-1)
	}
}

func TestGosecHMACComparison(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: { gosec/G409: error }\n",
		"a.go": `package m

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

func digest(key, msg []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(msg)
	return h.Sum(nil)
}

func Bytes(key, msg, sig []byte) bool { return bytes.Equal(digest(key, msg), sig) }

func Text(key, msg []byte, sig string) bool { return hex.EncodeToString(digest(key, msg)) == sig }

func Constant(key, msg, sig []byte) bool { return hmac.Equal(digest(key, msg), sig) }

func Other(a, b []byte) bool { return bytes.Equal(a, b) }
`,
	})
	const text = "gosec/G409 G409: Comparison of an HMAC digest is not constant-time (use hmac.Equal instead)"
	want := []string{"a.go:16:59 " + text, "a.go:18:91 " + text}
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
