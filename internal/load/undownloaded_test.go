package load

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/mod/module"
)

func TestUndownloaded(t *testing.T) {
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cache, "example.com", "there@v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(path, version string) module.Version { return module.Version{Path: path, Version: version} }
	in := ModuleInputs{
		Modules: []LocalModule{{Path: "example.com/dir", Dir: filepath.Join(cache, "dir")}, {Path: "example.com/here", Dir: t.TempDir()}},
		Required: []module.Version{
			at("example.com/dep", "v1.2.0"), at("example.com/dep", "v1.10.0"), at("example.com/dep/sub", "v1.0.0"), at("example.com/there", "v1.0.0"),
			at("example.com/dir", "v1.0.0"), at("example.com/forked", "v1.0.0"), at("example.com/old", "v1.0.0"),
		},
		Replaced: []Replacement{
			{at("example.com/dir", ""), at("../dir", "")},
			{at("example.com/here", ""), at("../here", "")},
			{at("example.com/forked", ""), at("example.com/fork", "v1.1.0")},
			{at("example.com/old", "v0.9.0"), at("example.com/there", "v1.0.0")},
		},
	}
	if err := os.WriteFile(filepath.Join(in.Modules[1].Dir, "go.mod"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const off = "module lookup disabled by GOPROXY=off"
	for _, tc := range []struct{ path, why, want string }{
		{"example.com/dep", off, "example.com/dep@v1.10.0"},
		{"example.com/dep/p", off, "example.com/dep@v1.10.0"},
		{"example.com/dep/sub/p", off, "example.com/dep/sub@v1.0.0"},
		{"example.com/dependent", off, ""},
		{"example.com/there/p", "module example.com/there@v1.0.0 found, but does not contain package example.com/there/p", ""},
		{"example.com/forked", off, "example.com/fork@v1.1.0"},
		{"example.com/old", off, "example.com/old@v1.0.0"},
		{"example.com/forked", "example.com/forked@v1.0.0 (replaced by example.com/fork@v1.1.0): " + off, "example.com/fork@v1.1.0"},
		{"example.com/dir", "example.com/dir@v1.0.0: replacement directory ../dir does not exist", "../dir"},
		{"example.com/dir/p", "example.com/dir@v1.0.0 (replaced by ../dir): reading ../dir/go.mod: no such file", "../dir"},
		{"example.com/here", "example.com/here@v1.0.0 (replaced by ../here): parsing ../here/go.mod: syntax error", ""},
		{"example.com/dep", "example.com/dep@v1.2.0: " + off, "example.com/dep@v1.2.0"},
		{"example.com/there", "example.com/other@v1.0.0: " + off, "example.com/other@v1.0.0"},
		{"example.com/dep", "missing go.sum entry for module providing package example.com/dep", ""},
		{"example.com/dep", "cannot find module providing package example.com/dep: import lookup disabled by -mod=vendor", ""},
		{"example.com/none", "no required module provides package example.com/none; to add it:", ""},
	} {
		p := &Package{PkgPath: tc.path, Errors: []string{tc.why}}
		if got := p.undownloadedFrom(in, ModCache(cache)); got != tc.want {
			t.Errorf("%s, %s: %q, want %q", tc.path, tc.why, got, tc.want)
		}
	}

	// A run without the go.mod file of a version that no package is taken from is not kept.
	p := &Package{PkgPath: "example.com/there", Errors: []string{"example.com/there@v0.9.0: " + off}, undownloaded: "example.com/there@v0.9.0"}
	g := &Graph{Packages: []*Package{p}, GoEnv: map[string]string{"GOMODCACHE": cache}}
	if got := g.NotDownloaded(in); got != p.undownloaded {
		t.Errorf("NotDownloaded: %q, want %q", got, p.undownloaded)
	}
}
