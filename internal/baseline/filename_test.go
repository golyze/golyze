package baseline

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPathIn(t *testing.T) {
	const composed, decomposed = "caf\u00e9.go", "cafe\u0301.go"
	module := t.TempDir()
	dir := filepath.Join(module, "lib")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e := Entry{Dir: "lib", Decl: "F"}.In(filepath.Join(dir, decomposed))
	if e.File != composed || (Entry{Dir: "lib", Decl: OfFile(decomposed)}).FileName() != composed {
		t.Errorf("the entry has the file %+q, want %+q", e.File, composed)
	}
	if got := e.PathIn(module); got != filepath.Join(dir, composed) {
		t.Errorf("without the file: %+q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, decomposed), []byte("package lib\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.PathIn(module); got != filepath.Join(dir, decomposed) {
		t.Errorf("%+q is not the name that the directory has", got)
	}
	if !ReadSource(module, "lib").Has(e) {
		t.Error("the code does not have the declaration")
	}
	if got := (Entry{Dir: "lib", Decl: "F"}).PathIn(module); got != filepath.Join(dir, "_.go") {
		t.Errorf("an entry without a file: %s", got)
	}
}
