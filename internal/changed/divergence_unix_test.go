//go:build unix

package changed

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCodeOfAChangeBesideANamedPipe(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "package p\n"})
	r.run("checkout", "-q", "-b", "topic")
	r.run("checkout", "-q", "main")
	r.write(map[string]string{"b.go": "package p\n"})
	r.commit()
	ref := r.reference("main")
	r.run("checkout", "-q", "topic")
	for _, name := range []string{"pipe", "pipe.go"} {
		if err := syscall.Mkfifo(filepath.Join(r.Root, name), 0o644); err != nil {
			t.Skip(err)
		}
	}
	d := &divergence{repo: r.Repo, ref: ref}
	if !d.sides() {
		t.Fatal("no fork", d.err)
	}
	done := make(chan bool, 1)
	go func() { done <- d.changeHad(code{in: wholeFile("a.go")}) }()
	select {
	case had := <-done:
		if !had || d.err != nil {
			t.Errorf("a.go is not in the change: %v", d.err)
		}
	case <-time.After(10 * time.Second):
		t.Error("still waiting after 10s")
	}
}
